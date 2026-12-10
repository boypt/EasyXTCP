// Command xfrp: frpc 的包装终端。
// 用法：
//
//	xfrp share --target 127.0.0.1:3389,192.168.1.10:22  # 受控端：生成 STCP+XTCP + 分享码（多目标逗号分隔）
//	xfrp visit --code xfrp1.xxx --bind 127.0.0.1:6000 [--p2p-bind 127.0.0.1:6001]  # 控制端：一码多连接，端口顺序+2，逐个探测二选一
//
// 无参数时进入交互式菜单（linux 主要使用方式）。
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"xfrp/internal/i18n"

	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"
	"xfrp/internal/config"
	"xfrp/internal/frpc"
	"xfrp/internal/share"
)

// CLI 显示样式（管道/重定向时 lipgloss 自动退化为纯文本；分享码本身保持纯文本方便复制）。
var (
	styleTitle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	styleProbe = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	styleDim   = lipgloss.NewStyle().Faint(true)
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "share":
			cmdShare(os.Args[2:])
			return
		case "visit":
			cmdVisit(os.Args[2:])
			return
		case "gui":
			runGui()
			return
		}
	}
	// Windows 双击无参数：进 GUI；Linux 无参数：交互式 CLI。
	runGui()
}

func cmdShare(args []string) {
	fs := flag.NewFlagSet("share", flag.ExitOnError)
	target := fs.String("target", "127.0.0.1:3389", i18n.T("受控端目标地址 host:port，多个用逗号分隔", "Host target host:port, comma-separated for multiple"))
	ttlStr := fs.String("ttl", "24h", i18n.T("同目标分享密钥复用有效期（如 24h；0 强制换新）", "Share-key reuse TTL per target (e.g. 24h; 0 forces rotation)"))
	debug := fs.Bool("debug", false, i18n.T("显示 frpc 完整运行日志（默认只显示提炼后的状态）", "Show full frpc logs (default: distilled status only)"))
	_ = fs.Parse(args)

	dests, err := parseTargetList(*target)
	if err != nil {
		fatal(err)
	}
	srv := loadServer()
	ttl, err := time.ParseDuration(*ttlStr)
	if err != nil {
		fatal(fmt.Errorf(i18n.T("ttl 格式无效（如 24h、30m、0）：%v", "Invalid ttl (e.g. 24h, 30m, 0): %v"), err))
	}
	// NAT 预检：本机不适合打洞（HardNAT）时只建 STCP。
	fmt.Println(styleDim.Render(i18n.T("正在检测本机 NAT 类型（nathole discover）…", "Detecting local NAT type (nathole discover)…")))
	p2pOK, natNote := checkNAT(srv)
	fmt.Println(styleDim.Render(natNote))
	// 同目标 TTL 内沿用密钥：重分享得同一段分享码，控制端不用换码。
	// 强制换新：--ttl 0，或删系统临时目录下的缓存文件（重启系统清空临时目录后也会换新）。
	local := share.LocalAddrFor(srv.ServerAddr, srv.ServerPort)

	sd := make([]config.ShareDest, 0, len(dests))
	infos := make([]share.ShareDestInfo, 0, len(dests))
	allReused := true
	for i, d := range dests {
		stcpName, xtcpName := share.ProxyPairFor(local, d.String())
		if !p2pOK {
			xtcpName = ""
		}
		secret, reused, err := share.LoadOrCreateSecret(share.CacheFilePath(stcpName), d.String(), ttl)
		if err != nil {
			fatal(err)
		}
		if !reused {
			allReused = false
		}
		sd = append(sd, config.ShareDest{StcpName: stcpName, XtcpName: xtcpName, SecretKey: secret, LocalIP: d.host, LocalPort: d.port})
		infos = append(infos, share.ShareDestInfo{Name: stcpName, XName: xtcpName, Key: secret, Target: d.String()})
		xtcpShow := xtcpName
		if xtcpShow == "" {
			xtcpShow = i18n.T("未启用", "disabled")
		}
		reuseMark := ""
		if reused {
			reuseMark = i18n.T("（密钥沿用，分享码不变）", " (key reused, code unchanged)")
		}
		fmt.Printf(i18n.T("--- 目标 %d: %s（STCP %s / XTCP %s）%s\n", "--- Target %d: %s (STCP %s / XTCP %s)%s\n"), i+1, d.String(), stcpName, xtcpShow, reuseMark)
	}

	web := config.WebUI{Port: freeWebPort(), User: "admin", Password: share.RandomPassword()}
	toml := config.FrpcTomlShareMulti(srv, sd, web)
	confPath := "frpc-share.toml"
	if err := config.WriteFile(confPath, toml); err != nil {
		fatal(err)
	}
	code := share.ShareInfo{Addr: srv.ServerAddr, Port: srv.ServerPort, User: share.HostUser(), Dests: infos}.Encode()

	fmt.Println(styleTitle.Render(i18n.T("=== 受控端配置已生成 ===", "=== Share config ready ===")))
	fmt.Println(i18n.T("frpc 配置:", "frpc config:"), confPath)
	if allReused {
		fmt.Println(i18n.T("全部目标均沿用未过期密钥：下面这段分享码与之前一致，控制端无需更换。", "All targets reuse unexpired keys: this code is identical, no client update needed."))
	} else {
		fmt.Println(i18n.T("请把下面这一段分享码发给控制端（一次贴入全部目标）：", "Send this share code to the client (paste once for all targets):"))
	}
	fmt.Println()
	fmt.Println(code)
	fmt.Println()
	runFrpcLoop(confPath, web, nil, *debug)
}

// targetAddr 受控端一个分享目标。
type targetAddr struct {
	host string
	port int
}

func (t targetAddr) String() string { return fmt.Sprintf("%s:%d", t.host, t.port) }

// parseTargetList 解析逗号分隔的 host:port 列表，自动去重去空。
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
			return nil, fmt.Errorf(i18n.T("地址格式应为 host:port，如 127.0.0.1:3389（%v）", "Address format: host:port, e.g. 127.0.0.1:3389 (%v)"), err)
		}
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf(i18n.T("端口无效: %s", "Invalid port: %s"), p)
		}
		t := targetAddr{host: strings.TrimSpace(h), port: port}
		if t.host == "" {
			return nil, fmt.Errorf(i18n.T("地址不能为空: %s", "Address cannot be empty: %s"), part)
		}
		if seen[t.String()] {
			continue
		}
		seen[t.String()] = true
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, errors.New(i18n.T("未指定有效目标，用 --target host:port（多个用逗号分隔）", "No valid target. Use --target host:port (comma-separated for multiple)"))
	}
	return out, nil
}

func cmdVisit(args []string) {
	fs := flag.NewFlagSet("visit", flag.ExitOnError)
	code := fs.String("code", "", i18n.T("受控端给出的分享码（必填，一码含全部目标）", "Share code from the host (required, one code covers all targets)"))
	bind := fs.String("bind", "127.0.0.1:6000", i18n.T("首个连接的 STCP 中转监听 host:port，后续连接端口自动 +2", "First connection STCP relay listen host:port, later connections auto +2"))
	p2pBind := fs.String("p2p-bind", "", i18n.T("首个连接的 XTCP 直连监听 host:port（默认取 bind 端口+1，占用则另找空闲端口；后续连接自动 +2）", "First connection XTCP direct listen host:port (default bind port+1, or another free port; later connections auto +2)"))
	debug := fs.Bool("debug", false, i18n.T("显示 frpc 完整运行日志（默认只显示提炼后的状态）", "Show full frpc logs (default: distilled status only)"))
	_ = fs.Parse(args)
	if *code == "" {
		fatal(errors.New(i18n.T("缺少 --code，请贴入受控端生成的分享码", "Missing --code. Paste the share code from the host")))
	}
	info, err := share.Decode(*code)
	if err != nil {
		fatal(err)
	}
	entries := info.Dests
	bindHost, bindPort := splitHostPort(*bind)
	p2pHost, p2pPort := bindHost, bindPort+1
	if *p2pBind != "" {
		p2pHost, p2pPort = splitHostPort(*p2pBind)
	} else if !isPortFree(bindHost, bindPort+1) {
		free := defaultP2PBind(bindHost, bindPort)
		p2pHost, p2pPort = splitHostPort(free)
	}
	srv := loadServer()
	// 分享码自带 frps 地址/端口；若与内置不一致，优先信任分享码（同一套 frps）。
	srv.ServerAddr = info.Addr
	srv.ServerPort = info.Port

	web := config.WebUI{Port: freeWebPort(), User: "admin", Password: share.RandomPassword()}
	visitEntries := make([]config.VisitEntry, 0, len(entries))
	pairs := make([]frpc.VisitorPair, 0, len(entries))
	for i, e := range entries {
		stcpPort := bindPort + 2*i
		stcpBind := net.JoinHostPort(bindHost, strconv.Itoa(stcpPort))
		stcpVisitor := e.Name + "_visitor"
		ve := config.VisitEntry{StcpVisitor: stcpVisitor, StcpServer: e.Name, SecretKey: e.Key,
			BindAddr: bindHost, StcpPort: stcpPort}
		xBind := ""
		if e.XName != "" {
			xPort := p2pPort + 2*i
			xBind = net.JoinHostPort(p2pHost, strconv.Itoa(xPort))
			ve.XtcpVisitor = e.XName + "_visitor"
			ve.XtcpServer = e.XName
			ve.XtcpAddr, ve.XtcpPort = p2pHost, xPort
		}
		visitEntries = append(visitEntries, ve)
		pairs = append(pairs, frpc.VisitorPair{Name: stcpVisitor, BindAddr: stcpBind, XtcpName: ve.XtcpVisitor, XtcpBind: xBind})
		fmt.Printf(i18n.T("--- 连接 %d: 对端 %s（用户 %s）STCP %s", "--- Connection %d: peer %s (user %s) STCP %s"), i+1, e.Display(), userShow(info.User), stcpBind)
		if xBind != "" {
			fmt.Printf(i18n.T("；XTCP %s", "; XTCP %s"), xBind)
		} else {
			fmt.Print(i18n.T("（对端仅 STCP）", " (STCP only on peer)"))
		}
		fmt.Println()
	}
	toml := config.FrpcTomlVisitMulti(srv, visitEntries, web)
	confPath := "frpc-visitor.toml"
	if err := config.WriteFile(confPath, toml); err != nil {
		fatal(err)
	}
	fmt.Println(styleTitle.Render(i18n.T("=== 控制端配置已生成 ===", "=== Client config ready ===")))
	fmt.Println(i18n.T("frpc 配置:", "frpc config:"), confPath)
	fmt.Println(styleDim.Render(i18n.T("正在探测各连接打洞结果…", "Probing NAT for each connection…")))
	runFrpcLoop(confPath, web, pairs, *debug)
}

// checkNAT 用 frpc 的 nathole discover 判断本机是否适合打洞。
// 返回（是否建 XTCP，结果说明）。找不到 frpc 二进制或检测失败时 fail-open 返回 true：
// STUN 本身会抖，不能让一次检测失败就砍掉 P2P 机会。
func checkNAT(srv config.ServerConf) (bool, string) {
	bin, err := frpc.FindBinary()
	if err != nil {
		return true, ""
	}
	stun := srv.NatHoleStunServer
	if stun == "" {
		stun = frpc.DefaultNATStunServer
	}
	info, err := frpc.DiscoverNAT(bin, stun, 30*time.Second)
	if err != nil {
		note := strings.TrimSpace(err.Error())
		if len(note) > 120 {
			note = note[:120] + "…"
		}
		return true, i18n.T("NAT 检测未完成，仍尝试双协议（", "NAT check incomplete, trying dual-protocol anyway (") + note + ")"
	}
	if frpc.SuitableForP2P(info) {
		return true, fmt.Sprintf(i18n.T("本机 NAT 类型 %s（%s），适合打洞", "Local NAT type %s (%s), good for punching"), info.Type, info.Behavior)
	}
	return false, fmt.Sprintf(i18n.T("本机 NAT 类型 %s（%s），打洞成功率低，仅启用 STCP 中转", "Local NAT type %s (%s), punching unlikely; STCP relay only"), info.Type, info.Behavior)
}

// runFrpcLoop 启动 frpc 并轮询 webServer API 反映连接状态，Ctrl+C 退出。
// pairs 仅控制端传：frp 没有 visitor 运行状态接口，
// Manager 改用“visitor 配置存在 + 本地监听端口可连接 + 日志登录态”综合判定（多连接逐个）。
// 逐个等登录后探测打洞，给出 P2P/中转二选一建议。
func runFrpcLoop(confPath string, web config.WebUI, pairs []frpc.VisitorPair, debug bool) {
	m := &frpc.Manager{
		ConfPath: confPath,
		WebAddr:  "127.0.0.1:" + strconv.Itoa(web.Port),
		WebUser:  web.User,
		WebPass:  web.Password,
		Pairs:    pairs,
		// debug 才透出 webServer 自轮询的访问日志，默认过滤刷屏的 200 行。
		ShowAPILog: debug,
	}
	if debug {
		m.OnLog = func(line string) { fmt.Println("[frpc]", line) }
	}
	if err := m.Start(); err != nil {
		fatal(err)
	}
	defer m.Stop()
	fmt.Println(styleDim.Render(i18n.T("frpc 启动中…", "Starting frpc…")))
	// 冷启动门：等 webServer 可达再进探测/仪表盘/轮询，否则首屏必刷一次连接错误。
	if !m.WaitReady(15 * time.Second) {
		fmt.Println(styleDim.Render(i18n.T("frpc 管理接口暂不可达，稍后自动重试。", "frpc admin API unreachable, will retry.")))
	}
	fmt.Println(styleDim.Render(i18n.T("frpc 已启动，状态每 5 秒刷新，Ctrl+C 退出。", "frpc started. Status refreshes every 5s. Ctrl+C to quit.")))
	if len(pairs) > 0 {
		probeAndRecommend(m)
	}
	// TTY 且非 debug 时进 Bubble Tea 仪表盘：按目标分行、多行原地刷新。
	if maybeDashboard(m, debug) {
		return
	}
	// Ctrl+C/TERM：换行收尾并停 frpc 再退出（否则 frpc 变孤儿进程）。
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		fmt.Println()
		m.Stop()
		os.Exit(0)
	}()
	// 管道/debug 下保持逐行（避免 \r 污染日志）。
	inline := term.IsTerminal(int(os.Stdout.Fd())) && !debug
	for {
		time.Sleep(5 * time.Second)
		st, err := m.QueryStatus()
		if err != nil {
			printStatus(inline, i18n.T("未知（webServer 暂不可达）：", "Unknown (webServer unreachable): ")+err.Error())
			continue
		}
		printStatus(inline, summarizeStatus(st))
	}
}

// probeAndRecommend 等登录后逐个实拨 XTCP 端口，按结果提示优先用 P2P 还是中转。
func probeAndRecommend(m *frpc.Manager) {
	if !m.WaitLogin(15 * time.Second) {
		fmt.Println(i18n.T("[探测] frpc 尚未登录服务器，XTCP 探测延后到状态轮询；先用 STCP 中转地址。", "[Probe] frpc not logged in yet. XTCP probing deferred; use STCP relay for now."))
		return
	}
	// NAT 打洞需要时间：每个连接最多约 20 秒，每 2 秒拨一次 XTCP 监听端口。
	for i := range m.Pairs {
		for j := 0; j < 10; j++ {
			if m.ProbePairXtcp(i, 2*time.Second) {
				break
			}
			time.Sleep(2 * time.Second)
		}
	}
	fmt.Println(styleProbe.Render(i18n.T("[探测] ", "[Probe] ") + m.Recommend()))
}

// defaultP2PBind 默认取 bind 端口+1；被占用则另找空闲端口。
func defaultP2PBind(host string, port int) string {
	if isPortFree(host, port+1) {
		return net.JoinHostPort(host, strconv.Itoa(port+1))
	}
	l, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return net.JoinHostPort(host, strconv.Itoa(port+1))
	}
	defer l.Close()
	return l.Addr().String()
}

func isPortFree(host string, port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = l.Close()
	return true
}

// printStatus 输出状态行：inline 时回车+清行原地刷新，否则逐行打印。
func printStatus(inline bool, text string) {
	if inline {
		fmt.Printf("\r\033[K"+i18n.T("[状态] ", "[Status] ")+"%s", text)
		return
	}
	fmt.Println(i18n.T("[状态]", "[Status]"), text)
}

// apiProxyStatus frpc /api/status 里单个 proxy 的运行态（只取必要字段）。
type apiProxyStatus struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Err    string `json:"err"`
}

// summarizeStatus 把状态提炼成必要信息：
// /api/status 的 JSON 按“名称: 运行态（错误）”逐条展示；
// 控制端三合一文本（非 JSON）原样展示（超长截断）。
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
					st = i18n.T("未知", "unknown")
				}
				if p.Err != "" {
					st += i18n.T("（", " (") + p.Err + i18n.T("）", ")")
				}
				parts = append(parts, name+": "+st)
			}
		}
		if len(parts) > 0 {
			sort.Strings(parts)
			return strings.Join(parts, i18n.T("；", "; "))
		}
	}
	if len(raw) > 500 {
		return raw[:500] + "..."
	}
	return raw
}

func loadServer() config.ServerConf {
	// 启动时若无初始 server.toml：生成空白模板并提示用户填入（不直接报错退出）。
	if path, created, err := config.EnsureServerToml(); err != nil {
		fatal(err)
	} else if created {
		fmt.Printf(i18n.T("未找到 server.toml，已在 %s 生成空白模板。\n", "server.toml not found, blank template created at %s.\n"), path)
		fmt.Println(i18n.T("请按注释填入 frps 地址/端口/token 后重新运行。", "Fill in the frps address/port/token per comments, then rerun."))
		os.Exit(1)
	}
	srv, err := config.LoadServer()
	if err != nil {
		fatal(err)
	}
	return srv
}

func splitHostPort(s string) (string, int) {
	h, p, err := net.SplitHostPort(s)
	if err != nil {
		fatal(fmt.Errorf(i18n.T("地址格式应为 host:port，如 127.0.0.1:3389（%v）", "Address format: host:port, e.g. 127.0.0.1:3389 (%v)"), err))
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		fatal(fmt.Errorf(i18n.T("端口无效: %s", "Invalid port: %s"), p))
	}
	return h, port
}

// userShow 用户展示：旧码无用户字段时显示 —。
func userShow(u string) string {
	if u == "" {
		return "—"
	}
	return u
}

func freeWebPort() int {
	// 找一个空闲本地端口给本次 frpc 的 webServer 用，避免与 7400 冲突。
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 7400
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func prompt(r *bufio.Reader, label string) string {
	fmt.Print(label)
	t, _ := r.ReadString('\n')
	return strings.TrimSpace(t)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, i18n.T("错误:", "Error:"), err)
	os.Exit(1)
}
