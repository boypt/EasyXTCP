// Command xfrp: frpc 的包装终端。
// 用法：
//
//	xfrp share --target 127.0.0.1:3389   # 受控端：生成 STCP + 分享码
//	xfrp visit --code xfrp1.xxx --bind 127.0.0.1:6000  # 控制端：生成 visitor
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
	target := fs.String("target", "127.0.0.1:3389", "受控端目标地址 host:port")
	_ = fs.Parse(args)

	host, port := splitHostPort(*target)
	srv := loadServer()
	proxyName := share.RandomProxyName()
	secret := share.RandomSecret()

	web := config.WebUI{Port: freeWebPort(), User: "admin", Password: share.RandomPassword()}
	toml := config.FrpcTomlSTCP(srv, proxyName, secret, host, port, web)
	confPath := "frpc-share.toml"
	if err := config.WriteFile(confPath, toml); err != nil {
		fatal(err)
	}
	code := share.ShareInfo{V: 1, Addr: srv.ServerAddr, Port: srv.ServerPort, Name: proxyName, Key: secret}.Encode()

	fmt.Println("=== 受控端配置已生成 ===")
	fmt.Println("frpc 配置:", confPath)
	fmt.Println("STCP 名称:", proxyName)
	fmt.Println("请把下面这段分享码发给控制端：")
	fmt.Println()
	fmt.Println(code)
	fmt.Println()
	runFrpcLoop(confPath, web, "", "")
}

func cmdVisit(args []string) {
	fs := flag.NewFlagSet("visit", flag.ExitOnError)
	code := fs.String("code", "", "受控端给出的分享码（必填）")
	bind := fs.String("bind", "127.0.0.1:6000", "本地监听地址 host:port")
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

	visitorName := info.Name + "_visitor"
	web := config.WebUI{Port: freeWebPort(), User: "admin", Password: share.RandomPassword()}
	toml := config.FrpcTomlVisitor(srv, visitorName, info.Name, info.Key, bindHost, bindPort, web)
	confPath := "frpc-visitor.toml"
	if err := config.WriteFile(confPath, toml); err != nil {
		fatal(err)
	}
	fmt.Println("=== 控制端配置已生成 ===")
	fmt.Println("frpc 配置:", confPath)
	fmt.Printf("已在 %s 监听，连接即转发到受控端目标。\n", *bind)
	runFrpcLoop(confPath, web, info.Name+"_visitor", *bind)
}

// runFrpcLoop 启动 frpc 并轮询 webServer API 反映连接状态，Ctrl+C 退出。
// visitorName/bindAddr 仅控制端传：frp 没有 visitor 运行状态接口，
// Manager 改用“visitor 配置存在 + 本地监听端口可连接 + 日志登录态”综合判定。
func runFrpcLoop(confPath string, web config.WebUI, visitorName, bindAddr string) {
	m := &frpc.Manager{
		ConfPath:    confPath,
		WebAddr:     "127.0.0.1:" + strconv.Itoa(web.Port),
		WebUser:     web.User,
		WebPass:     web.Password,
		VisitorName: visitorName,
		BindAddr:    bindAddr,
		OnLog:       func(line string) { fmt.Println("[frpc]", line) },
	}
	if err := m.Start(); err != nil {
		fatal(err)
	}
	defer m.Stop()
	fmt.Println("frpc 已启动，状态每 5 秒刷新，Ctrl+C 退出。")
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

func summarize(raw string) string {
	// API 原始 JSON 可能很长，CLI 只截断展示；GUI 可做结构化解析。
	raw = strings.TrimSpace(raw)
	if len(raw) > 500 {
		return raw[:500] + "..."
	}
	return raw
}

func loadServer() config.ServerConf {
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
