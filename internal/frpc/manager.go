package frpc

import (
	"bufio"
	"easyxtcp/internal/i18n"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// VisitorPair is one connection on the controlling side: STCP visitor (relay) and/or XTCP visitor (P2P).
// Either side may be empty for single-protocol dests (empty Name/BindAddr = no STCP, empty XtcpName/XtcpBind = no XTCP).
type VisitorPair struct {
	Name     string // STCP visitor, e.g. stcp_xxx_visitor
	BindAddr string // STCP local listen address, e.g. 127.0.0.1:6000
	XtcpName string // XTCP visitor, e.g. xtcp_xxx_visitor
	XtcpBind string // XTCP local listen address, e.g. 127.0.0.1:6001
}

// Manager manages one frpc child process and config path, with optional webServer status queries.
type Manager struct {
	BinPath  string
	ConfPath string
	WebAddr  string // e.g. 127.0.0.1:7400
	WebUser  string
	WebPass  string
	// Set in visitor mode (controlling side, multiple connections allowed), used for status queries
	// (frp's /api/status only returns proxies).
	Pairs []VisitorPair
	// TargetOf maps runtime proxy/visitor names to the peer target display
	// (host:port); status tables show targets instead of generated names.
	// Missing entries fall back to the name itself, so nil is fine.
	TargetOf map[string]string

	cmd   *exec.Cmd
	OnLog func(line string)
	// ShowAPILog controls whether the access logs of our own webServer polling are surfaced (http request/response [/api/...]).
	// Default false: these lines are all produced by our 5-second status polling, they flood the screen and carry no information;
	// CLI --debug sets it to true for troubleshooting.
	ShowAPILog bool
	// RawLogOnly forwards logs without extracting login or visitor tunnel state.
	// Used by the Custom GUI instance, which displays logs but does no status recognition.
	RawLogOnly bool
	running    atomic.Bool
	loggedIn   atomic.Bool
	// visitorErr holds errors caught in the frpc log for a specific visitor (key is the visitor name),
	// for table display; pump writes, the queries read, expires after 3 minutes.
	// visitorOk holds hole-punching successes from the frpc log; a later error clears them,
	// so the row always reflects the newest thing frpc said.
	visitorLogMu sync.Mutex
	visitorErr   map[string]visitorErrEntry
	visitorOk    map[string]time.Time
}

// visitorErrEntry is one visitor error and the time it was caught.
type visitorErrEntry struct {
	msg string
	at  time.Time
}

// FindBinary looks for frpc in priority order:
// 1. the directory of this program 2. the current working directory 3. system PATH.
// Only the last step failing prompts the user to download frpc.
func FindBinary() (string, error) {
	names := []string{"frpc"}
	if runtime.GOOS == "windows" {
		names = []string{"frpc.exe"}
	}
	dirs := []string{}
	seen := map[string]bool{}
	addDir := func(d string) {
		if d == "" || seen[d] {
			return
		}
		seen[d] = true
		dirs = append(dirs, d)
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		addDir(filepath.Dir(exe))
	}
	if cwd, err := os.Getwd(); err == nil {
		addDir(cwd)
	}
	for _, d := range dirs {
		for _, n := range names {
			p := filepath.Join(d, n)
			if st, err := os.Stat(p); err == nil && !st.IsDir() && isExecutable(p, st) {
				return p, nil
			}
		}
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", errors.New(i18n.T("frpc binary not found (searched program directory, current directory and PATH). Put frpc (frpc.exe on Windows) next to this program or into PATH, or download it from https://github.com/fatedier/frp/releases"))
}

// isExecutable reports whether path is runnable: on Windows existence is enough,
// on Unix at least one execute bit must be set, otherwise keep searching instead of
// failing later with a permission error.
func isExecutable(path string, st os.FileInfo) bool {
	if runtime.GOOS == "windows" {
		return true
	}
	if st.Mode()&0o111 != 0 {
		return true
	}
	// Stat follows symlinks already; a non-executable file is skipped so that a
	// usable copy later in the search order (e.g. in PATH) can still be found.
	_ = path
	return false
}

// Start launches frpc -c ConfPath.
func (m *Manager) Start() error {
	if m.running.Load() {
		return errors.New(i18n.T("frpc is already running"))
	}
	bin := m.BinPath
	if bin == "" {
		var err error
		bin, err = FindBinary()
		if err != nil {
			return err
		}
		m.BinPath = bin
	}
	cmd := exec.Command(bin, "-c", m.ConfPath)
	hideWindow(cmd) // on Windows, do not pop up an frpc console window
	// Own the pipes instead of StdoutPipe/StderrPipe: Wait closes StdoutPipe's
	// read ends when the process exits, racing the pumps and dropping the
	// child's last lines — exactly the fatal error lines of a fast exit
	// (e.g. webServer bind failure). With our own *os.File ends, Wait leaves
	// the pipes alone and the pumps drain everything until EOF on child exit.
	outR, outW, err := os.Pipe()
	if err != nil {
		return err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = outR.Close()
		_ = outW.Close()
		return err
	}
	cmd.Stdout = outW
	cmd.Stderr = errW
	m.cmd = cmd
	if err := cmd.Start(); err != nil {
		_ = outR.Close()
		_ = outW.Close()
		_ = errR.Close()
		_ = errW.Close()
		return err
	}
	_ = outW.Close() // parent drops its copies; child exit closes its own -> EOF
	_ = errW.Close()
	m.running.Store(true)
	m.clearVisitorState() // new process, old state is void
	done := make(chan struct{}, 2)
	go func() {
		m.pump(outR)
		done <- struct{}{}
	}()
	go func() {
		m.pump(errR)
		done <- struct{}{}
	}()
	go func() {
		waitErr := cmd.Wait()
		// Drain before signalling: pumps hit EOF once the dead child's
		// write ends close, so every buffered line has been delivered.
		// The timeout only fires if a grandchild inherits the pipes and
		// holds them open past the child's exit.
		for i := 0; i < 2; i++ {
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				_ = outR.Close()
				_ = errR.Close()
			}
		}
		if m.cmd != cmd {
			return // superseded by a newer Start; its state is not ours to clear
		}
		// Surface a spontaneous exit (still marked running: Stop clears the
		// flag first) before flipping Running, so the reason lands in the
		// log ahead of any watcher reacting to the state change.
		if waitErr != nil && m.running.Load() && m.OnLog != nil {
			m.OnLog(fmt.Sprintf("[frpc exited] %v", waitErr))
		}
		m.running.Store(false)
		m.loggedIn.Store(false)
	}()
	return nil
}

func (m *Manager) pump(r io.Reader) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if !m.RawLogOnly {
			// Extract login state from the frpc log: GUI/CLI status display does not rely on the API alone.
			if strings.Contains(line, "login to server success") {
				m.loggedIn.Store(true)
			} else if strings.Contains(line, "login to the server failed") ||
				strings.Contains(line, "login to server failed") {
				m.loggedIn.Store(false)
			}
			m.recordVisitorState(line)
		}
		if !m.ShowAPILog && isSelfPollNoise(line) {
			continue
		}
		if m.OnLog != nil {
			m.OnLog(line)
		}
	}
}

// visitorErrNameRe matches the [xxx_visitor] name in the log. Names carry the peer
// target (stcp_/xtcp_ prefix + host:port), so dots and colons must be in the class.
var visitorErrNameRe = regexp.MustCompile(`\[([A-Za-z0-9_.\-:]+_visitor)\]`)

// visitorErrKeywords are error keywords (matched lowercase): only a hit is recorded as a tunnel error,
// ordinary informational lines (including start visitor success) are unaffected.
// Coverage against frp's client log templates (fatedier/frp client/visitor/*, client/proxy/*):
//   - dial/start errors: dialRawVisitorConn/wrapVisitorConn/newVisitorConn/open tunnel/get tunnel connection/
//     transfer connection/init tunnel session/new visitor/start errors, open tunnel timeout,
//     custom listener doesn't exist, auth/secret/unauthorized, connection refused/reset —
//     every one of these templates literally contains "error", "timeout", "failed", "auth" or "refused"/"reset".
//   - hole-punching failures: make hole error, nathole precheck/prepare/exchange info error — all contain "error".
//     Deliberately NOT matched: progress/attempt lines (makeNatHole/nathole prepare/exchange start,
//     try to start/transfer) and normal closes ("join connections closed") — transient or non-error,
//     mapping them would only add flicker and false red.
var visitorErrKeywords = []string{"doesn't exist", "not exist", "timeout", "error", "failed", "failure", "refused", "reset"}

// Success is frpc's own hole-punching report, matched by the single word "successful"
// (covers "successful," and "successfully": wording varies by frpc version).
// Unlike errors it has no expiry of its own: once recorded it stays until an error supersedes it
// or a restart clears it, because frpc only logs establishment once while a quiet-but-alive
// tunnel logs nothing at all.
// "unsuccessful" is explicitly excluded (it is a failure, handled as an error below).

// recordVisitorState extracts per-visitor tunnel state from the frpc log (for table display).
// Latest event wins and the two states are mutually exclusive: an error shadows success while
// unexpired, a fresh success clears a previously recorded error, and a fresh error clears a
// previously recorded success — the row always reflects the newest thing frpc said.
// Called on the pump thread.
func (m *Manager) recordVisitorState(line string) {
	name := visitorErrNameRe.FindStringSubmatch(line)
	if len(name) < 2 {
		return
	}
	m.visitorLogMu.Lock()
	defer m.visitorLogMu.Unlock()
	recordErr := func() {
		if m.visitorErr == nil {
			m.visitorErr = map[string]visitorErrEntry{}
		}
		// Also drop expired entries so the map does not grow.
		for k, e := range m.visitorErr {
			if time.Since(e.at) > visitorErrTTL {
				delete(m.visitorErr, k)
			}
		}
		m.visitorErr[name[1]] = visitorErrEntry{msg: line, at: time.Now()}
		delete(m.visitorOk, name[1]) // superseded: the tunnel is down now, not connected
	}
	low := strings.ToLower(line)
	for _, kw := range visitorErrKeywords {
		if strings.Contains(low, kw) {
			recordErr()
			return
		}
	}
	// Success is matched by the single word "successful" (covers "successful," and "successfully",
	// since frpc wording varies by version); "unsuccessful" is a failure, never a success.
	// A fresh success clears the old error: frpc says the tunnel is up again.
	if strings.Contains(low, "successful") && !strings.Contains(low, "unsuccessful") {
		if m.visitorOk == nil {
			m.visitorOk = map[string]time.Time{}
		}
		m.visitorOk[name[1]] = time.Now()
		delete(m.visitorErr, name[1])
		return
	}
	if strings.Contains(low, "unsuccessful") {
		recordErr()
	}
}

// visitorErrFor returns the unexpired raw error for a visitor, or "" when there is none.
func (m *Manager) visitorErrFor(name string) (string, bool) {
	m.visitorLogMu.Lock()
	defer m.visitorLogMu.Unlock()
	e, ok := m.visitorErr[name]
	if !ok || time.Since(e.at) > visitorErrTTL {
		return "", false
	}
	return e.msg, true
}

// visitorOkFor reports whether frpc has logged a hole-punching success for the visitor
// that no later error (or restart) has superseded.
func (m *Manager) visitorOkFor(name string) bool {
	m.visitorLogMu.Lock()
	defer m.visitorLogMu.Unlock()
	_, ok := m.visitorOk[name]
	return ok
}

// clearVisitorState clears recorded log state: after start/stop or a successful hot reload the old state is meaningless, new lines will be recorded again.
func (m *Manager) clearVisitorState() {
	m.visitorLogMu.Lock()
	m.visitorErr = nil
	m.visitorOk = nil
	m.visitorLogMu.Unlock()
}

// shortVisitorErr maps the raw error to a short table label.
func shortVisitorErr(raw string) string {
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "doesn't exist") || strings.Contains(low, "not exist"):
		return i18n.T("Peer missing")
	case strings.Contains(low, "auth") || strings.Contains(low, "secret") || strings.Contains(low, "unauthorized"):
		return i18n.T("Auth failed")
	case strings.Contains(low, "timeout"):
		return i18n.T("Timeout")
	default:
		return i18n.T("Tunnel error")
	}
}

// isSelfPollNoise reports whether a webServer access log line was produced by our own status polling.
// frpc's http middleware logs two lines per API access (http request/response [/api/...]),
// and we poll /api/status plus each visitor config every 5 seconds, so the log window would drown in 200 lines.
// The webServer is only exposed locally and only we call it, so [/api/] lines are all our own noise;
// every other line (including [W] errors) is always kept.
func isSelfPollNoise(line string) bool {
	return strings.Contains(line, "http request: [/api/") ||
		strings.Contains(line, "http response [/api/")
}

// Stop terminates frpc.
func (m *Manager) Stop() {
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Kill()
	}
	m.running.Store(false)
	m.loggedIn.Store(false)
}

// Running reports whether it is running.
func (m *Manager) Running() bool { return m.running.Load() }

// LoggedIn reports whether we have logged in to frps (judged from the frpc log).
func (m *Manager) LoggedIn() bool { return m.loggedIn.Load() }

// QueryStatus calls frpc's built-in webServer API and returns a human-readable status summary.
// Controlled side (proxies): GET /api/status has structured runtime status;
// controlling side (visitors): frp provides no visitor runtime status API, so we only check whether
// /api/visitor/{name}/config exists (state API facts only, no up/down judgement), plus tunnel state
// from the frpc log (errors valid for 3 minutes, hole-punching success until superseded).
// XTCP hole-punching dial probes run in the background via ProbeSummary, results only go to the status bar text.
// On failure it returns err and the caller displays "status unknown"; the tunnel itself is unaffected.
func (m *Manager) QueryStatus() (string, error) {
	if m.WebAddr == "" {
		return "", errors.New(i18n.T("webServer not configured"))
	}
	if len(m.Pairs) == 0 {
		if body, err := m.get("/api/status"); err == nil {
			if s := strings.TrimSpace(body); s != "" && s != "{}" && s != "null" {
				return s, nil
			}
		}
		if m.LoggedIn() {
			return i18n.T("Logged in. Waiting for peer."), nil
		}
		return "", fmt.Errorf(i18n.T("Unknown status (%s)"), m.loginText())
	}
	// Controlling side: for each connection only check whether the visitor config exists (API facts only, no up/down judgement),
	// plus tunnel state from the frpc log (errors valid for 3 minutes, hole-punching success until superseded).
	states := m.PairStates()
	parts := []string{}
	for _, st := range states {
		if st.Name != "" { // STCP-less (P2P-only) connections carry no STCP part at all
			if !st.StcpReady {
				return "", fmt.Errorf(i18n.T("visitor %q not ready (%s)"), st.Name, m.loginText())
			}
			s := i18n.Tf("STCP %q configured, local %s", st.Name, st.BindAddr)
			if st.StcpErr != "" {
				s += i18n.T(" (") + st.StcpErr + i18n.T(")")
			}
			parts = append(parts, s)
		}
		if st.XtcpName != "" {
			if !st.XtcpReady {
				parts = append(parts, i18n.Tf("XTCP visitor %q not ready", st.XtcpName))
			} else if st.XtcpLive && st.XtcpErr == "" {
				parts = append(parts, i18n.Tf("XTCP/P2P %q connected, local %s", st.XtcpName, st.XtcpBind))
			} else {
				x := i18n.Tf("XTCP/P2P %q configured, local %s", st.XtcpName, st.XtcpBind)
				if st.XtcpErr != "" {
					x += i18n.T(" (") + st.XtcpErr + i18n.T(")")
				}
				parts = append(parts, x)
			}
		}
	}
	return strings.Join(parts, i18n.T("; ")) + i18n.TID("status.suffix.separator", ", ") + m.loginText(), nil
}

// PairState is the live state of a single connection on the controlling side (for per-row display in the CLI dashboard).
// Table display uses only Ready (API: whether the visitor config exists), Err (frpc log error, valid for 3 minutes)
// and Live (frpc log hole-punching success, cleared by a later error or a restart);
// StcpOK/XtcpOK are filled only by the background protocol probes and used for the status summary, forbidden in the table display layer.
type PairState struct {
	Name      string
	BindAddr  string
	StcpReady bool   // visitor config exists
	StcpOK    bool   // usable per the background real dial (forbidden in the display layer)
	StcpErr   string // tunnel error from the frpc log (short label, "" means none)
	XtcpName  string
	XtcpBind  string
	XtcpReady bool
	XtcpOK    bool // usable per the background real dial (forbidden in the display layer)
	XtcpErr   string
	XtcpLive  bool // hole punching reported successful by frpc itself (log-based, display-safe)
}

// visitorErrTTL is how long a logged error is displayed: if the tunnel is broken, every connection keeps re-logging the error;
// when nobody connects it expires and falls back to "configured" (never assert liveness we have not seen).
const visitorErrTTL = 3 * time.Minute

// PairStates checks whether the visitor config exists for each connection and attaches the tunnel errors from the frpc log.
// It only reads the API + in-memory flags, no real dialing (zero-wait table refresh).
func (m *Manager) PairStates() []PairState {
	out := make([]PairState, len(m.Pairs))
	for i, p := range m.Pairs {
		out[i] = PairState{Name: p.Name, BindAddr: p.BindAddr, XtcpName: p.XtcpName, XtcpBind: p.XtcpBind}
		if p.Name != "" {
			if _, err := m.get("/api/visitor/" + p.Name + "/config"); err == nil {
				out[i].StcpReady = true
			}
			if msg, ok := m.visitorErrFor(p.Name); ok {
				out[i].StcpErr = shortVisitorErr(msg)
			}
		}
		if p.XtcpName != "" {
			if _, err := m.get("/api/visitor/" + p.XtcpName + "/config"); err == nil {
				out[i].XtcpReady = true
			}
			if msg, ok := m.visitorErrFor(p.XtcpName); ok {
				out[i].XtcpErr = shortVisitorErr(msg)
			}
			if m.visitorOkFor(p.XtcpName) {
				out[i].XtcpLive = true
			}
		}
	}
	return out
}

// StcpRowText is the status cell of the STCP row for one connection: config + logged errors, no liveness probing.
func (s PairState) StcpRowText() string {
	if !s.StcpReady {
		return i18n.T("× Not ready")
	}
	if s.StcpErr != "" {
		return "× " + s.StcpErr
	}
	return i18n.T("● Configured")
}

// XtcpRowText is the status cell of the XTCP row for one connection: config exists, frpc-reported
// hole-punching success, then logged errors; latest event wins and clears the other.
// Hole punching dial probes run in the background, results only go to the status bar text.
func (s PairState) XtcpRowText() string {
	if !s.XtcpReady {
		return i18n.T("× Not ready")
	}
	if s.XtcpErr != "" {
		return "× " + s.XtcpErr
	}
	if s.XtcpLive {
		return i18n.T("● P2P connected")
	}
	return i18n.T("● Configured")
}

// RowText is the status cell of a single proxy (for the controlled-side table).
func (p ProxyState) RowText() string {
	if p.Status == "running" {
		return i18n.T("● Running")
	}
	if p.Err != "" {
		return "× " + p.Err
	}
	if p.Status != "" {
		return "○ " + p.Status
	}
	return i18n.T("○ Waiting")
}

// ProxyState is the runtime state of a single proxy on the controlled side (an /api/status entry).
type ProxyState struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Err    string `json:"err"`
}

// ProxyStates parses /api/status into a structured list (for per-row display in the CLI dashboard).
func (m *Manager) ProxyStates() ([]ProxyState, error) {
	body, err := m.get("/api/status")
	if err != nil {
		return nil, err
	}
	var mm map[string][]ProxyState
	if err := json.Unmarshal([]byte(strings.TrimSpace(body)), &mm); err != nil {
		return nil, err
	}
	var out []ProxyState
	for typ, list := range mm {
		for _, p := range list {
			if p.Name == "" {
				p.Name = typ
			}
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ProbeSummaryFor reports the result for each configured protocol independently.
// It does not choose a preferred protocol or imply a fallback.
func ProbeSummaryFor(states []PairState) string {
	if len(states) == 0 {
		return i18n.T("Not running")
	}
	lines := make([]string, 0, len(states))
	for _, s := range states {
		label := s.Name
		if label == "" {
			label = s.XtcpName
		}
		var results []string
		if s.XtcpName != "" {
			switch {
			case !s.XtcpReady:
				results = append(results, i18n.T("P2P visitor not ready"))
			case s.XtcpOK:
				results = append(results, i18n.Tf("P2P probe confirmed via %s", s.XtcpBind))
			default:
				results = append(results, i18n.Tf("P2P probe not confirmed via %s", s.XtcpBind))
			}
		}
		if s.Name != "" {
			switch {
			case !s.StcpReady:
				results = append(results, i18n.T("Relay visitor not ready"))
			case s.StcpOK:
				results = append(results, i18n.Tf("Relay probe confirmed via %s", s.BindAddr))
			default:
				results = append(results, i18n.Tf("Relay probe not confirmed via %s", s.BindAddr))
			}
		}
		if len(results) > 0 {
			lines = append(lines, label+": "+strings.Join(results, i18n.T("; ")))
		}
	}
	return strings.Join(lines, i18n.T("; "))
}

// WaitReady waits for frpc's built-in webServer to be reachable (a 200 from the management API counts as ready,
// independent of login state), avoiding connection errors from status queries during cold start. Returns false on timeout.
func (m *Manager) WaitReady(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := m.get("/api/status"); err == nil {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

// WaitLogin waits for a login success line in the frpc log; returns false on timeout.
func (m *Manager) WaitLogin(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if m.LoggedIn() {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return m.LoggedIn()
}

var ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")

// StripANSI strips ANSI color/control sequences from frpc logs (for plain-text GUI display).
func StripANSI(s string) string {
	return ansiRe.ReplaceAllString(s, "")
}

// ProbeResult is the conclusion of a real tunnel dial: a successful Dial alone does not count (as soon as the frpc local listener is up it accepts),
// the connection must stay up after being established for the tunnel to count as usable.
type ProbeResult int

const (
	ProbeUnready ProbeResult = iota // listener not even up (not configured / not logged in / process dead)
	ProbeDead                       // connects then closes immediately: tunnel is down (peer missing / wrong key / peer offline)
	ProbeAlive                      // connects and stays: tunnel is usable
)

// normalizeProbeAddr maps wildcard binds to loopback for liveness dials:
// frpc listens on all interfaces for 0.0.0.0/::, but dialing the wildcard
// itself is unreliable, so probe 127.0.0.1 on the same port instead.
// Display layers keep showing the real configured address.
func normalizeProbeAddr(addr string) string {
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if strings.TrimSpace(h) == "" || h == "0.0.0.0" || h == "::" {
		return net.JoinHostPort("127.0.0.1", p)
	}
	return addr
}

// ProbeTunnel really dials addr (e.g. 127.0.0.1:6001): Dial first, then read once connected —
// an immediate close (EOF/reset) means the tunnel is down, staying up (data or read timeout) means usable.
func ProbeTunnel(addr string, timeout time.Duration) ProbeResult {
	if addr == "" {
		return ProbeUnready
	}
	addr = normalizeProbeAddr(addr)
	c, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return ProbeUnready
	}
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	var one [1]byte
	n, err := c.Read(one[:])
	if n > 0 || isTimeout(err) {
		return ProbeAlive
	}
	return ProbeDead
}

func isTimeout(err error) bool {
	if err == nil {
		return false
	}
	if ne, ok := err.(net.Error); ok {
		return ne.Timeout()
	}
	return false
}

// ProbeTCP really dials addr and returns true only if the tunnel is usable. Boolean wrapper around the Alive semantics, for callers such as the hole punching loop.
func ProbeTCP(addr string, timeout time.Duration) bool {
	return ProbeTunnel(addr, timeout) == ProbeAlive
}

// ProbePairXtcp dials the XTCP listen port of connection i. It returns true only
// when frpc has logged a hole-punching success and the local tunnel probe stays up.
func (m *Manager) ProbePairXtcp(i int, timeout time.Duration) bool {
	if i < 0 || i >= len(m.Pairs) {
		return false
	}
	p := m.Pairs[i]
	if p.XtcpName == "" || p.XtcpBind == "" || !ProbeTCP(p.XtcpBind, timeout) {
		return false
	}
	return m.visitorOkFor(p.XtcpName)
}

// probeTimeout is the dial + read limit of one real tunnel dial. A dead tunnel closes immediately (measured at about 10ms),
// a live tunnel waits out the full limit; background probes run concurrently, so one probe should block at most this long.
const probeTimeout = 500 * time.Millisecond

// ProbeSummary probes each configured protocol independently and reports the
// results without choosing a preferred mode. XTCP requires both a frpc-reported
// hole-punching success and a local tunnel probe to avoid treating the idle
// visitor listener as a working tunnel.
func (m *Manager) ProbeSummary() string {
	states := m.PairStates()
	var wg sync.WaitGroup
	for i := range states {
		if states[i].StcpReady && states[i].BindAddr != "" {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				states[i].StcpOK = ProbeTunnel(states[i].BindAddr, probeTimeout) == ProbeAlive
			}(i)
		}
		if states[i].XtcpReady && states[i].XtcpBind != "" {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				probeOK := ProbeTunnel(states[i].XtcpBind, probeTimeout) == ProbeAlive
				states[i].XtcpOK = probeOK && m.visitorOkFor(states[i].XtcpName)
			}(i)
		}
	}
	wg.Wait()
	return ProbeSummaryFor(states)
}

func (m *Manager) loginText() string {
	if m.LoggedIn() {
		return i18n.T("Logged in")
	}
	return i18n.T("Not logged in")
}

// Reload hot-reloads: makes the running frpc re-read ConfPath (GET /api/reload).
// Adding/removing proxies/visitors does not restart the process or log in again; if the config is invalid frpc returns 400 and the original config keeps running.
func (m *Manager) Reload() error {
	if m.WebAddr == "" {
		return errors.New(i18n.T("webServer not configured"))
	}
	code, body, err := m.doGet("/api/reload", 5*time.Second)
	if err != nil {
		return err
	}
	if code >= 400 {
		if msg := strings.TrimSpace(string(body)); msg != "" {
			return errors.New(msg)
		}
		return fmt.Errorf("http %d", code)
	}
	m.clearVisitorState() // config applied, old state is void, new lines will be recorded again
	return nil
}

// get calls an API path on the webServer; only 200 counts as success.
func (m *Manager) get(path string) (string, error) {
	code, body, err := m.doGet(path, 2*time.Second)
	if err != nil {
		return "", err
	}
	if code >= 400 {
		return "", fmt.Errorf("http %d", code)
	}
	return string(body), nil
}
