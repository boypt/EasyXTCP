// Command xfrp: frpc 的包装终端。
// 用法：
//
//	xfrp share --target 127.0.0.1:3389,192.168.1.10:22  # 受控端：生成 STCP+XTCP + 分享码（多目标逗号分隔）
//	xfrp visit --code xfrp1.xxx --bind 127.0.0.1:6000 [--p2p-bind 127.0.0.1:6001]  # 控制端：生成双 visitor，探测后二选一
//
// 无参数时进入交互式菜单（linux 主要使用方式）。
package main

import (
	"bufio"
	"flag"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"xfrp/internal/config"
	"xfrp/internal/frpc"
	"xfrp/internal/share"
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
	target := fs.String("target", "127.0.0.1:3389", "受控端目标地址 host:port，多个用逗号分隔")
	_ = fs.Parse(args)

	dests, err := parseTargetList(*target)
	if err != nil {
		fatal(err)
	}
	srv := loadServer()

	sd := make([]config.ShareDest, 0, len(dests))
	type shareOut struct {
		target, stcp, xtcp, code string
	}
	outs := make([]shareOut, 0, len(dests))
	for _, d := range dests {
		stcpName, xtcpName := share.RandomProxyPair()
		secret := share.RandomSecret()
		sd = append(sd, config.ShareDest{StcpName: stcpName, XtcpName: xtcpName, SecretKey: secret, LocalIP: d.host, LocalPort: d.port})
		code := share.ShareInfo{V: 2, Addr: srv.ServerAddr, Port: srv.ServerPort, Name: stcpName, XName: xtcpName, Key: secret}.Encode()
		outs = append(outs, shareOut{target: d.String(), stcp: stcpName, xtcp: xtcpName, code: code})
	}

	web := config.WebUI{Port: freeWebPort(), User: "admin", Password: share.RandomPassword()}
	toml := config.FrpcTomlShareMulti(srv, sd, web)
	confPath := "frpc-share.toml"
	if err := config.WriteFile(confPath, toml); err != nil {
		fatal(err)
	}

	fmt.Println("=== 受控端配置已生成 ===")
	fmt.Println("frpc 配置:", confPath)
	for i, o := range outs {
		fmt.Printf("--- 目的地 %d: %s\n", i+1, o.target)
		fmt.Println("STCP 名称:", o.stcp)
		fmt.Println("XTCP 名称:", o.xtcp)
		fmt.Println("分享码:")
		fmt.Println(o.code)
	}
	fmt.Println("请把以上分享码逐个发给控制端添加。")
	fmt.Println()
	runFrpcLoop(confPath, web, nil)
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
			return nil, fmt.Errorf("地址格式应为 host:port，如 127.0.0.1:3389（%v）", err)
		}
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("端口无效: %s", p)
		}
		t := targetAddr{host: strings.TrimSpace(h), port: port}
		if t.host == "" {
			return nil, fmt.Errorf("地址不能为空: %s", part)
		}
		if seen[t.String()] {
			continue
		}
		seen[t.String()] = true
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("未指定有效目标，用 --target host:port（多个用逗号分隔）")
	}
	return out, nil
}

func cmdVisit(args []string) {
	fs := flag.NewFlagSet("visit", flag.ExitOnError)
	code := fs.String("code", "", "受控端给出的分享码（必填）")
	bind := fs.String("bind", "127.0.0.1:6000", "STCP 中转本地监听 host:port")
	p2pBind := fs.String("p2p-bind", "", "XTCP 直连本地监听 host:port（默认取 bind 端口+1，占用则另找空闲端口）")
	_ = fs.Parse(args)
	if *code == "" {
		fatal(fmt.Errorf("缺少 --code，请贴入受控端生成的分享码"))
	}
	info, err := share.Decode(*code)
	if err != nil {
		fatal(err)
	}
	bindHost, bindPort := splitHostPort(*bind)
	srv := loadServer()
	// 分享码自带 frps 地址/端口；若与内置不一致，优先信任分享码（同一套 frps）。
	srv.ServerAddr = info.Addr
	srv.ServerPort = info.Port

	web := config.WebUI{Port: freeWebPort(), User: "admin", Password: share.RandomPassword()}
	var toml, stcpVisitor, stcpBind, xtcpVisitor, xtcpBind string
	if info.XName == "" {
		// V1 分享码：仅 STCP。
		stcpVisitor = info.Name + "_visitor"
		stcpBind = *bind
		toml = config.FrpcTomlVisitor(srv, stcpVisitor, info.Name, info.Key, bindHost, bindPort, web)
	} else {
		stcpVisitor = info.Name + "_visitor"
		xtcpVisitor = info.XName + "_visitor"
		stcpBind = *bind
		xtcpBind = *p2pBind
		if xtcpBind == "" {
			xtcpBind = defaultP2PBind(bindHost, bindPort)
		}
		xHost, xPort := splitHostPort(xtcpBind)
		toml = config.FrpcTomlVisitDual(srv, stcpVisitor, xtcpVisitor, info.Name, info.XName, info.Key, bindHost, bindPort, xHost, xPort, web)
	}
	confPath := "frpc-visitor.toml"
	if err := config.WriteFile(confPath, toml); err != nil {
		fatal(err)
	}
	fmt.Println("=== 控制端配置已生成 ===")
	fmt.Println("frpc 配置:", confPath)
	fmt.Printf("STCP 中转监听 %s；", stcpBind)
	if xtcpBind != "" {
		fmt.Printf("XTCP 直连监听 %s；正在探测打洞结果…\n", xtcpBind)
	} else {
		fmt.Println("(旧分享码，仅 STCP)")
	}
	runFrpcLoop(confPath, web, []frpc.VisitorPair{{Name: stcpVisitor, BindAddr: stcpBind, XtcpName: xtcpVisitor, XtcpBind: xtcpBind}})
}

// runFrpcLoop 启动 frpc 并轮询 webServer API 反映连接状态，Ctrl+C 退出。
// pairs 仅控制端传：frp 没有 visitor 运行状态接口，
// Manager 改用“visitor 配置存在 + 本地监听端口可连接 + 日志登录态”综合判定（多连接逐个）。
// 有 XTCP 的连接先等登录再探测打洞，给出 P2P/中转二选一建议。
func runFrpcLoop(confPath string, web config.WebUI, pairs []frpc.VisitorPair) {
	m := &frpc.Manager{
		ConfPath: confPath,
		WebAddr:  "127.0.0.1:" + strconv.Itoa(web.Port),
		WebUser:  web.User,
		WebPass:  web.Password,
		Pairs:    pairs,
		OnLog:    func(line string) { fmt.Println("[frpc]", line) },
	}
	if err := m.Start(); err != nil {
		fatal(err)
	}
	defer m.Stop()
	fmt.Println("frpc 已启动，状态每 5 秒刷新，Ctrl+C 退出。")
	if len(pairs) > 0 {
		probeAndRecommend(m)
	}
	for {
		time.Sleep(5 * time.Second)
		st, err := m.QueryStatus()
		if err != nil {
			fmt.Println("[状态] 未知（webServer 暂不可达）:", err)
			continue
		}
		fmt.Println("[状态]", summarize(st))
	}
}

// probeAndRecommend 等登录后逐个实拨 XTCP 端口，按结果提示优先用 P2P 还是中转。
func probeAndRecommend(m *frpc.Manager) {
	if !m.WaitLogin(15 * time.Second) {
		fmt.Println("[探测] frpc 尚未登录服务器，XTCP 探测延后到状态轮询；先用 STCP 中转地址。")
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
	fmt.Println("[探测]", m.Recommend())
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

func summarize(raw string) string {
	// API 原始 JSON 可能很长，CLI 只截断展示；GUI 可做结构化解析。
	raw = strings.TrimSpace(raw)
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
		fmt.Printf("未找到 server.toml，已在 %s 生成空白模板。\n", path)
		fmt.Println("请按注释填入 frps 地址/端口/token 后重新运行。")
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
		fatal(fmt.Errorf("地址格式应为 host:port，如 127.0.0.1:3389（%v）", err))
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		fatal(fmt.Errorf("端口无效: %s", p))
	}
	return h, port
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
	fmt.Fprintln(os.Stderr, "错误:", err)
	os.Exit(1)
}
