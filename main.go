// Command easyxtcp provides remote port mapping for local services through STCP/XTCP tunnels.
// Usage:
//
//	easyxtcp share --target 127.0.0.1:3389,192.168.1.10:22 [--p2p] [--relay]  # host side: generate share code (multiple targets, comma-separated; XTCP by default)
//	easyxtcp visit [--code easyxtcp5.xxx] --bind 127.0.0.1:6000 [--p2p-bind 127.0.0.1:6001]  # client side: prompts for the code when --code is omitted; one code for multiple connections, ports +2 in order, probe one by one and pick one
//	host and client are aliases of share and visit respectively, kept for direct command-line startup.
//
// With no arguments it opens the Windows GUI or prints CLI usage on Linux.
package main

import (
	"bufio"
	"easyxtcp/internal/i18n"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"easyxtcp/internal/config"
	"easyxtcp/internal/frpc"
	"easyxtcp/internal/share"
	"golang.org/x/term"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "share", "host":
			cmdShare(os.Args[2:])
			return
		case "visit", "client":
			cmdVisit(os.Args[2:])
			return
		case "gui":
			runGui(guiConfigPath(os.Args[1:]))
			return
		case "-h", "--help", "help":
			if len(os.Args) > 2 {
				switch os.Args[2] {
				case "share", "host":
					cmdShare([]string{"-h"})
					return
				case "visit", "client":
					cmdVisit([]string{"-h"})
					return
				}
			}
			writeUsage(os.Stdout)
			return
		default:
			if isTomlConfigPath(os.Args[1]) {
				runGui(os.Args[1])
				return
			}
			fmt.Fprintf(os.Stderr, i18n.T("unknown subcommand: %s")+"\n\n", os.Args[1])
			writeUsage(os.Stderr)
			os.Exit(2)
		}
	}
	// Windows double-click with no arguments: enter the GUI; Linux shows CLI usage.
	runGui("")
}

// guiConfigPath accepts an optional TOML path after the explicit "gui" command.
func guiConfigPath(args []string) string {
	if len(args) > 0 && isTomlConfigPath(args[0]) {
		return args[0]
	}
	return ""
}

func isTomlConfigPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".toml")
}

// writeUsage prints the command-line synopsis (used by -h/--help/help and
// unknown-subcommand errors; per-subcommand flags are documented by each
// subcommand's own -h).
func writeUsage(w io.Writer) {
	fmt.Fprintln(w, i18n.Tf(`EasyXTCP v%s - remote port mapping over STCP/XTCP tunnels.

Usage:
  easyxtcp share --target 127.0.0.1:3389[,192.168.1.10:22] [--ttl 24h] [--relay] [--p2p] [--debug] [--log-lines N]   host side (alias: host)
  easyxtcp visit [--code easyxtcp5.xxx] --bind 127.0.0.1:6000 [--p2p-bind ...] [--listen 127.0.0.1] [--debug] [--log-lines N]   client side (alias: client)
  easyxtcp gui [config.toml]              open the GUI (Windows), optionally with a custom frpc config
  easyxtcp help [share|visit|gui]         this text

With no arguments, opens the GUI on Windows and prints this help on Linux.
Without --code, visit prompts for the share code.`, version))
}

// resolveShareProtos maps the --p2p/--relay flags to the protocols a share run creates.
// The flags are independent: --relay adds STCP, --p2p adds XTCP, both together add both,
// and neither given defaults to XTCP only (P2P).
func resolveShareProtos(p2p, relay bool) (useStcp, useXtcp bool) {
	return relay, p2p || !relay
}

func cmdShare(args []string) {
	fs := flag.NewFlagSet("share", flag.ExitOnError)
	target := fs.String("target", "127.0.0.1:3389", i18n.T("Host target host:port, comma-separated for multiple"))
	ttlStr := fs.String("ttl", "24h", i18n.T("Share-key reuse TTL (e.g. 24h; 0 forces rotation)"))
	relayFlag := fs.Bool("relay", false, i18n.T("Add STCP (relay via frps) proxy"))
	p2pFlag := fs.Bool("p2p", false, i18n.T("Add XTCP (P2P direct) proxy"))
	debug := fs.Bool("debug", false, i18n.T("Show full frpc logs (default: distilled status only)"))
	logLines := fs.Int("log-lines", defaultFrpcLogLines, i18n.T("Number of recent frpc log lines in the interactive dashboard (0 disables; ignored with --debug)"))
	_ = fs.Parse(args)
	if err := validateLogLines(*logLines); err != nil {
		fatal(err)
	}

	dests, err := parseTargetList(*target)
	if err != nil {
		fatal(err)
	}
	srv := loadServer()
	ttl, err := time.ParseDuration(*ttlStr)
	if err != nil {
		fatal(fmt.Errorf(i18n.T("Invalid ttl (e.g. 24h, 30m, 0): %v"), err))
	}
	// One identity for the whole code: the frp user is derived from this device + OS user (stable
	// across rotation; random-suffix fallback when no machine id is readable), the shared key is
	// random and reused while the group cache has not expired, so re-sharing yields the same code.
	// Force key rotation: --ttl 0, or delete the group cache file under the system temp directory.
	user, secret, reused, err := share.LoadOrCreateGroupIdentity(ttl)
	if err != nil {
		fatal(err)
	}

	useStcp, useXtcp := resolveShareProtos(*p2pFlag, *relayFlag)
	sd := make([]config.ProxyDest, 0, len(dests))
	infos := make([]share.ShareDestInfo, 0, len(dests))
	targetOf := make(map[string]string, 2*len(dests))
	for i, d := range dests {
		stcpName, xtcpName := share.ProxyPairFor(d.String())
		if !useStcp {
			stcpName = ""
		}
		if !useXtcp {
			xtcpName = ""
		}
		sd = append(sd, config.ProxyDest{StcpName: stcpName, XtcpName: xtcpName, SecretKey: secret, LocalIP: d.host, LocalPort: d.port})
		infos = append(infos, share.ShareDestInfo{Name: stcpName, XName: xtcpName})
		if stcpName != "" {
			targetOf[stcpName] = d.String()
		}
		if xtcpName != "" {
			targetOf[xtcpName] = d.String()
		}
		reuseMark := ""
		if reused {
			reuseMark = i18n.T(" (key reused, code unchanged)")
		}
		switch {
		case useStcp && useXtcp:
			fmt.Printf(i18n.T("--- Target %d: %s (STCP %s / XTCP %s)%s\n"), i+1, d.String(), stcpName, xtcpName, reuseMark)
		case useStcp:
			fmt.Printf(i18n.T("--- Target %d: %s (STCP %s)%s\n"), i+1, d.String(), stcpName, reuseMark)
		default:
			fmt.Printf(i18n.T("--- Target %d: %s (XTCP %s)%s\n"), i+1, d.String(), xtcpName, reuseMark)
		}
	}

	// Per-process config name: concurrent instances in one directory must not overwrite
	// each other's file before their frpc has read it (and exit cleanup removes only its own).
	confPath := fmt.Sprintf("frpc-proxy-%d.toml", os.Getpid())
	prep := func(attempt int) (config.WebUI, []frpc.VisitorPair, map[string]string, error) {
		port, err := freeWebPort()
		if err != nil {
			return config.WebUI{}, nil, nil, err
		}
		web := config.WebUI{Port: port, User: "admin", Password: share.RandomPassword()}
		if err := config.WriteFile(confPath, config.FrpcTomlProxyMulti(srv, user, sd, web)); err != nil {
			return config.WebUI{}, nil, nil, err
		}
		return web, nil, targetOf, nil
	}
	code := share.ShareInfo{User: user, Key: secret, Dests: infos}.Encode()

	fmt.Println(styleTitle.Render(i18n.T("=== Share config ready ===")))
	fmt.Println(i18n.T("frpc config:"), confPath)
	fmt.Println(i18n.T("Host user: ") + user)
	if reused {
		fmt.Println(i18n.T("Group key reused: this code is identical, no client update needed."))
	} else {
		fmt.Println(i18n.T("Send this share code to the client (paste once for all targets):"))
	}
	fmt.Println()
	fmt.Println(code)
	fmt.Println()
	runFrpcLoop(confPath, prep, *debug, *logLines)
}

// targetAddr is one share target on the host side.
type targetAddr struct {
	host string
	port int
}

func (t targetAddr) String() string { return fmt.Sprintf("%s:%d", t.host, t.port) }

// parseTargetList parses a comma-separated host:port list, dropping duplicates and empty entries.
func parseTargetList(s string) ([]targetAddr, error) {
	var out []targetAddr
	seen := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		h, p, err := net.SplitHostPort(part)
		if err != nil {
			return nil, fmt.Errorf(i18n.T("Address format: host:port, e.g. 127.0.0.1:3389 (%v)"), err)
		}
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf(i18n.T("Invalid port: %s"), p)
		}
		t := targetAddr{host: strings.TrimSpace(h), port: port}
		if t.host == "" {
			return nil, fmt.Errorf(i18n.T("Address cannot be empty: %s"), part)
		}
		if seen[t.String()] {
			continue
		}
		seen[t.String()] = true
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, errors.New(i18n.T("No valid target. Use --target host:port (comma-separated for multiple)"))
	}
	return out, nil
}

func cmdVisit(args []string) {
	fs := flag.NewFlagSet("visit", flag.ExitOnError)
	code := fs.String("code", "", i18n.T("Share code from the host (optional; prompted when omitted, one code covers all targets)"))
	bind := fs.String("bind", "127.0.0.1:6000", i18n.T("First connection STCP relay listen host:port, later connections auto +2"))
	p2pBind := fs.String("p2p-bind", "", i18n.T("First connection XTCP direct listen host:port (default bind port+1, or another free port; later connections auto +2)"))
	listen := fs.String("listen", "127.0.0.1", i18n.T("Local listen IP (global; --bind/--p2p-bind host overrides it, 0.0.0.0 for all interfaces)"))
	debug := fs.Bool("debug", false, i18n.T("Show full frpc logs (default: distilled status only)"))
	logLines := fs.Int("log-lines", defaultFrpcLogLines, i18n.T("Number of recent frpc log lines in the interactive dashboard (0 disables; ignored with --debug)"))
	_ = fs.Parse(args)
	if err := validateLogLines(*logLines); err != nil {
		fatal(err)
	}
	explicit := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	// Validate the listen flags before prompting, so a bad --bind/--listen fails fast instead of after the user pastes a code.
	bindHost, bindPort, p2pHost, p2pPort, err := resolveVisitListen(*listen, *bind, *p2pBind, explicit["bind"], explicit["p2p-bind"])
	if err != nil {
		fatal(err)
	}
	// --code is optional: omitted means prompt on stdin for the share code (scripted use can still pass --code or pipe a line).
	shareCode, err := resolveVisitCode(*code, bufio.NewReader(os.Stdin), os.Stdout)
	if err != nil {
		fatal(err)
	}
	info, err := share.Decode(shareCode)
	if err != nil {
		fatal(err)
	}
	entries := info.Dests
	srv := loadServer()
	// V5 codes carry no frps origin: use the local server.toml as-is.
	// Legacy V4 codes embed their own address/port; trust the code (same frps instance).
	if info.Addr != "" {
		srv.ServerAddr = info.Addr
		srv.ServerPort = info.Port
	}

	// Per-process config name: concurrent instances in one directory must not overwrite
	// each other's file before their frpc has read it (and exit cleanup removes only its own).
	confPath := fmt.Sprintf("frpc-visitor-%d.toml", os.Getpid())
	// prep (re)allocates ports and rewrites the config for each startup attempt: runFrpcLoop
	// calls it again with fresh ports when frpc dies during startup (bind race between
	// instances), so allocation state resets every call. Connection lines print only once.
	prep := func(attempt int) (config.WebUI, []frpc.VisitorPair, map[string]string, error) {
		port, err := freeWebPort()
		if err != nil {
			return config.WebUI{}, nil, nil, err
		}
		web := config.WebUI{Port: port, User: "admin", Password: share.RandomPassword()}
		// Auto-increment allocation (same idea as the GUI): take the first free
		// port at or after each cursor, so occupied binds are skipped instead of
		// failing later at frpc startup. Cursors advance past each assigned block,
		// preserving the +1 STCP/XTCP pairing and +2 per-connection rhythm.
		usedBinds := map[string]bool{}
		var allocErr error
		takeFreePort := func(host string, start int) (string, int) {
			for p := start; p <= 65535; p++ {
				key := net.JoinHostPort(host, strconv.Itoa(p))
				if !usedBinds[key] && isPortFree(host, p) {
					usedBinds[key] = true
					return key, p
				}
			}
			allocErr = errors.New(i18n.T("No free ports available from the start port"))
			return "", 0
		}
		visitEntries := make([]config.VisitEntry, 0, len(entries))
		pairs := make([]frpc.VisitorPair, 0, len(entries))
		stcpCursor, xtcpCursor := bindPort, p2pPort
		announced := map[string]bool{} // protocol slots whose requested start was already reported
		for i, e := range entries {
			// Allocate only the slots the dest actually carries (single-protocol dests).
			ve := config.VisitEntry{ServerUser: info.User, SecretKey: info.Key, BindAddr: bindHost}
			stcpBind, stcpPort := "", 0
			if e.Name != "" {
				want := net.JoinHostPort(bindHost, strconv.Itoa(stcpCursor))
				stcpBind, stcpPort = takeFreePort(bindHost, stcpCursor)
				if allocErr == nil && stcpBind != want && !announced["stcp"] {
					announced["stcp"] = true
					fmt.Printf(i18n.T("Requested listen %s was busy, using %s instead\n"), want, stcpBind)
				}
				ve.StcpVisitor = e.Name + "_visitor"
				ve.StcpServer = e.Name
				ve.StcpPort = stcpPort
				stcpCursor = stcpPort + 1
			}
			xBind, xPort := "", 0
			if e.XName != "" {
				want := net.JoinHostPort(p2pHost, strconv.Itoa(xtcpCursor))
				xBind, xPort = takeFreePort(p2pHost, xtcpCursor)
				if allocErr == nil && xBind != want && !announced["xtcp"] {
					announced["xtcp"] = true
					fmt.Printf(i18n.T("Requested listen %s was busy, using %s instead\n"), want, xBind)
				}
				ve.XtcpVisitor = e.XName + "_visitor"
				ve.XtcpServer = e.XName
				ve.XtcpAddr, ve.XtcpPort = p2pHost, xPort
				xtcpCursor = xPort + 1
			}
			if allocErr != nil {
				return config.WebUI{}, nil, nil, allocErr
			}
			if xPort+1 > stcpCursor {
				stcpCursor = xPort + 1
			}
			visitEntries = append(visitEntries, ve)
			pairs = append(pairs, frpc.VisitorPair{Name: ve.StcpVisitor, BindAddr: stcpBind, XtcpName: ve.XtcpVisitor, XtcpBind: xBind})
			if attempt == 1 {
				if stcpBind != "" {
					fmt.Printf(i18n.T("--- Connection %d: peer %s (user %s) STCP %s"), i+1, e.Display(), userShow(info.User), stcpBind)
					if xBind != "" {
						fmt.Printf(i18n.T("; XTCP %s"), xBind)
					} else {
						fmt.Print(i18n.T(" (STCP only on peer)"))
					}
				} else {
					fmt.Printf(i18n.T("--- Connection %d: peer %s (user %s) XTCP %s"), i+1, e.Display(), userShow(info.User), xBind)
					fmt.Print(i18n.T(" (XTCP only on peer)"))
				}
				fmt.Println()
			}
		}
		targetOfVisit := make(map[string]string, 2*len(visitEntries))
		for i, ve := range visitEntries {
			disp := entries[i].Display()
			if ve.StcpVisitor != "" {
				targetOfVisit[ve.StcpVisitor] = disp
			}
			if ve.XtcpVisitor != "" {
				targetOfVisit[ve.XtcpVisitor] = disp
			}
		}
		if attempt == 1 {
			fmt.Println(styleTitle.Render(i18n.T("=== Client config ready ===")))
			fmt.Println(i18n.T("frpc config:"), confPath)
			fmt.Println(styleDim.Render(i18n.T("Probing NAT for each connection…")))
		}
		// Pure visiting omits the process top-level user: each visitor carries its explicit
		// serverUser (info.User), so the top-level field would only anchor one code's user.
		if err := config.WriteFile(confPath, config.FrpcTomlVisitMulti(srv, "", visitEntries, web)); err != nil {
			return config.WebUI{}, nil, nil, err
		}
		return web, pairs, targetOfVisit, nil
	}
	runFrpcLoop(confPath, prep, *debug, *logLines)
}

// resolveVisitCode returns the visitor share code: the --code value when given (trimmed, no prompt),
// otherwise it prompts on out and reads pasted lines from r until a valid code arrives. Blank lines and
// invalid pastes reprompt (the decode error is shown first); EOF with nothing valid entered returns an
// error instead of hanging, so piped/closed stdin fails cleanly while a piped valid line still works.
func resolveVisitCode(flagCode string, r *bufio.Reader, out io.Writer) (string, error) {
	if code := strings.TrimSpace(flagCode); code != "" {
		return code, nil
	}
	var lastErr error
	for {
		fmt.Fprint(out, i18n.T("Paste share code: "))
		line, readErr := r.ReadString('\n')
		code := strings.TrimSpace(line)
		if code == "" {
			if readErr != nil {
				if lastErr != nil {
					return "", lastErr
				}
				return "", errors.New(i18n.T("No share code entered. Pass --code or paste the share code from the host"))
			}
			continue
		}
		if _, err := share.Decode(code); err != nil {
			if readErr != nil {
				return "", err
			}
			fmt.Fprintln(out, err)
			lastErr = err
			continue
		}
		return code, nil
	}
}

// runFrpcLoop starts frpc and polls the webServer API to reflect connection status; Ctrl+C exits.
// prep (re)allocates ports and rewrites confPath for each startup attempt and returns the
// attempt's web credentials, visitor pairs (client side only: frp has no visitor runtime
// status API, so Manager judges by "visitor config exists + local listen port connectable +
// login state from logs") and proxy/visitor-name→target display map.
// If frpc dies during startup (bind race with a concurrently starting instance), the attempt
// retries with fresh ports instead of leaving a zombie that only reports "unreachable".
// The generated confPath is removed on every exit path of this process (its own file only).
func runFrpcLoop(confPath string, prep func(attempt int) (config.WebUI, []frpc.VisitorPair, map[string]string, error), debug bool, logLines int) {
	cleanup := func() { _ = os.Remove(confPath) }
	defer cleanup()
	var logTail *frpcLogTail
	if !debug && logLines > 0 && runtime.GOOS != "windows" && term.IsTerminal(int(os.Stdout.Fd())) {
		// Capture before Start so the dashboard includes startup/login messages
		// emitted while the CLI waits for frpc and probes the tunnel.
		logTail = newFrpcLogTail(logLines)
	}
	const maxStartAttempts = 3
	var m *frpc.Manager
	var pairs []frpc.VisitorPair
	for attempt := 1; ; attempt++ {
		web, attemptPairs, targets, err := prep(attempt)
		if err != nil {
			cleanup()
			fatal(err)
		}
		pairs = attemptPairs
		m = &frpc.Manager{
			ConfPath: confPath,
			TargetOf: targets,
			WebAddr:  "127.0.0.1:" + strconv.Itoa(web.Port),
			WebUser:  web.User,
			WebPass:  web.Password,
			Pairs:    pairs,
			// Only debug exposes the webServer's self-poll access logs; by default the flooding 200 lines are filtered.
			ShowAPILog: debug,
		}
		if debug {
			m.OnLog = func(line string) { fmt.Println("[frpc]", line) }
		} else if logTail != nil {
			m.OnLog = logTail.add
		}
		if attempt == 1 {
			fmt.Println(styleTitle.Render(fmt.Sprintf("EasyXTCP v%s", version)))
			fmt.Println(styleDim.Render(i18n.T("Starting frpc…")))
		}
		if err := m.Start(); err != nil {
			if attempt < maxStartAttempts {
				fmt.Println(styleDim.Render(i18n.Tf("frpc exited during startup, retrying with fresh ports (%d/%d)…", attempt+1, maxStartAttempts)))
				continue
			}
			cleanup()
			fatal(err)
		}
		// Cold-start gate: wait until the webServer is reachable before probing/dashboard/polling,
		// failing fast when the child dies so a lost bind race retries instead of hanging 15s.
		ready := false
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
			if m.WaitReady(300 * time.Millisecond) {
				ready = true
				break
			}
			if !m.Running() {
				break
			}
		}
		if ready {
			break
		}
		if !m.Running() && attempt < maxStartAttempts {
			fmt.Println(styleDim.Render(i18n.Tf("frpc exited during startup, retrying with fresh ports (%d/%d)…", attempt+1, maxStartAttempts)))
			m.Stop()
			continue
		}
		fmt.Println(styleDim.Render(i18n.T("frpc admin API unreachable, will retry.")))
		break
	}
	defer m.Stop()
	fmt.Println(styleDim.Render(i18n.T("frpc started. Status refreshes every 5s. Ctrl+C to quit.")))
	// On a TTY and not in debug, enter the Bubble Tea dashboard: one row per target, multi-line refresh in place.
	if maybeDashboard(m, debug, logTail, logLines) {
		return
	}
	if len(pairs) > 0 {
		fmt.Println(i18n.T("[Probe] ") + probeConfiguredTunnels(m))
	}
	// Ctrl+C/TERM: finish the line, stop frpc, remove our generated config, then exit
	// (otherwise frpc becomes an orphan process; os.Exit bypasses the deferred cleanup).
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		fmt.Println()
		m.Stop()
		cleanup()
		os.Exit(0)
	}()
	// Under a pipe/debug keep line-by-line output (avoid \r polluting logs).
	inline := term.IsTerminal(int(os.Stdout.Fd())) && !debug
	for {
		time.Sleep(5 * time.Second)
		st, err := m.QueryStatus()
		if err != nil {
			printStatus(inline, i18n.T("Unknown (webServer unreachable): ")+err.Error())
			continue
		}
		printStatus(inline, summarizeStatus(st))
	}
}

const defaultFrpcLogLines = 3

// frpcLogTail keeps the latest child-process log lines for the interactive CLI
// dashboard. Manager.pump calls OnLog from separate stdout/stderr goroutines.
type frpcLogTail struct {
	mu    sync.RWMutex
	lines []string
	limit int
}

func newFrpcLogTail(limit int) *frpcLogTail {
	return &frpcLogTail{limit: limit}
}

func (t *frpcLogTail) add(line string) {
	if t == nil || t.limit <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.lines) < t.limit {
		t.lines = append(t.lines, line)
		return
	}
	copy(t.lines, t.lines[1:])
	t.lines[len(t.lines)-1] = line
}

func (t *frpcLogTail) snapshot() []string {
	if t == nil {
		return nil
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return append([]string(nil), t.lines...)
}

func validateLogLines(n int) error {
	if n < 0 {
		return errors.New(i18n.T("--log-lines must be 0 or greater"))
	}
	return nil
}

// probeConfiguredTunnels probes configured XTCP visitors after login and reports each enabled protocol.
func probeConfiguredTunnels(m *frpc.Manager) string {
	if !m.WaitLogin(15 * time.Second) {
		return i18n.T("frpc not logged in yet; protocol probes deferred.")
	}
	// NAT punching takes time: up to about 20 seconds per connection, dialing the XTCP listen port every 2 seconds.
	for i, pair := range m.Pairs {
		if pair.XtcpName == "" || pair.XtcpBind == "" {
			continue
		}
		for j := 0; j < 10; j++ {
			if m.ProbePairXtcp(i, 2*time.Second) {
				break
			}
			time.Sleep(2 * time.Second)
		}
	}
	return m.ProbeSummary()
}

func isPortFree(host string, port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = l.Close()
	return true
}

// printStatus outputs a status line: when inline, carriage return + clear line to refresh in place; otherwise print line by line.
func printStatus(inline bool, text string) {
	if inline {
		fmt.Printf("\r\033[K"+i18n.T("[Status] ")+"%s", text)
		return
	}
	fmt.Println(i18n.T("[Status]"), text)
}

// apiProxyStatus is the runtime state of a single proxy in frpc /api/status (only necessary fields).
type apiProxyStatus struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Err    string `json:"err"`
}

// summarizeStatus distills the status into the necessary information:
// /api/status JSON is shown entry by entry as "name: runtime state (error)";
// the client side's three-in-one text (non-JSON) is shown as-is (truncated if too long).
func summarizeStatus(raw string) string {
	raw = strings.TrimSpace(raw)
	var m map[string][]apiProxyStatus
	if err := json.Unmarshal([]byte(raw), &m); err == nil && len(m) > 0 {
		parts := []string{}
		for typ, list := range m {
			for _, p := range list {
				name := p.Name
				if name == "" {
					name = typ
				}
				st := p.Status
				if st == "" {
					st = i18n.T("unknown")
				}
				if p.Err != "" {
					st += i18n.T(" (") + p.Err + i18n.T(")")
				}
				parts = append(parts, name+": "+st)
			}
		}
		if len(parts) > 0 {
			sort.Strings(parts)
			return strings.Join(parts, i18n.T("; "))
		}
	}
	if len(raw) > 500 {
		return raw[:500] + "..."
	}
	return raw
}

func loadServer() config.ServerConf {
	// At startup, if there is no initial server.toml: generate a blank template and ask the user to fill it in (rather than failing and exiting).
	if path, created, err := config.EnsureServerToml(); err != nil {
		fatal(err)
	} else if created {
		fmt.Printf(i18n.T("server.toml not found, blank template created at %s.\n"), path)
		fmt.Println(i18n.T("Fill in the frps address/port/token per comments, then rerun."))
		os.Exit(1)
	}
	srv, err := config.LoadServer()
	if err != nil {
		fatal(err)
	}
	return srv
}

// digitsOnly keeps ASCII digits: UpDown buddy text is locale-formatted and may
// contain thousand separators (e.g. "3,389"), which must not fail validation.
func digitsOnly(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

func splitHostPort(s string) (string, int) {
	h, p, err := net.SplitHostPort(s)
	if err != nil {
		fatal(fmt.Errorf(i18n.T("Address format: host:port, e.g. 127.0.0.1:3389 (%v)"), err))
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		fatal(fmt.Errorf(i18n.T("Invalid port: %s"), p))
	}
	return h, port
}

// parseListenIP validates a listen IP (empty means loopback default).
func parseListenIP(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "127.0.0.1", nil
	}
	if net.ParseIP(s) == nil {
		return "", fmt.Errorf(i18n.T("Invalid listen address: %s"), s)
	}
	return s, nil
}

// resolveVisitListen merges the global --listen with the per-connection
// --bind/--p2p-bind hosts: an explicitly passed --bind/--p2p-bind host wins,
// otherwise the global listen IP applies (XTCP falls back to the STCP host).
func resolveVisitListen(listen, bind, p2pBind string, bindExplicit, p2pExplicit bool) (bindHost string, bindPort int, p2pHost string, p2pPort int, err error) {
	listenIP, err := parseListenIP(listen)
	if err != nil {
		return "", 0, "", 0, err
	}
	bh, bp, err := parseHostPort(bind)
	if err != nil {
		return "", 0, "", 0, err
	}
	if !bindExplicit {
		bh = listenIP
	}
	p2pH, p2pP := bh, bp+1
	if p2pBind != "" {
		h, p, err := parseHostPort(p2pBind)
		if err != nil {
			return "", 0, "", 0, err
		}
		p2pH, p2pP = h, p
		if !p2pExplicit {
			p2pH = bh
		}
	} else if !p2pExplicit {
		p2pH = bh
	}
	return bh, bp, p2pH, p2pP, nil
}

// parseHostPort parses host:port without exiting (for resolveVisitListen).
func parseHostPort(s string) (string, int, error) {
	h, p, err := net.SplitHostPort(strings.TrimSpace(s))
	if err != nil {
		return "", 0, fmt.Errorf(i18n.T("Address format: host:port, e.g. 127.0.0.1:3389 (%v)"), err)
	}
	port, err := strconv.Atoi(p)
	if err != nil || port < 1 || port > 65535 || strings.TrimSpace(h) == "" {
		return "", 0, fmt.Errorf(i18n.T("Invalid port: %s"), p)
	}
	return strings.TrimSpace(h), port, nil
}

// userShow is the user display: show — when an old share code has no user field.
func userShow(u string) string {
	if u == "" {
		return "—"
	}
	return u
}

func freeWebPort() (int, error) {
	// Find a free local port for this run's frpc webServer, avoiding a conflict with 7400.
	// No fixed-port fallback: 7400 would collide with a second instance's webServer bind.
	var err error
	for i := 0; i < 3; i++ {
		var l net.Listener
		l, err = net.Listen("tcp", "127.0.0.1:0")
		if err == nil {
			port := l.Addr().(*net.TCPAddr).Port
			_ = l.Close()
			return port, nil
		}
	}
	return 0, fmt.Errorf(i18n.T("No free local port for frpc webServer: %w"), err)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, i18n.T("Error:"), err)
	os.Exit(1)
}
