package config

import (
	"fmt"
	"os"
	"strings"
)

// WebUI 为每次生成的 frpc.toml 配一个本地 webServer，用于 GUI 轮询状态。
type WebUI struct {
	Port     int
	User     string
	Password string
}

// writeCommon 写 frpc 顶部公共段：服务器 + 鉴权 + transport 透传 + webServer。
func writeCommon(b *strings.Builder, s ServerConf, w WebUI) {
	b.WriteString(fmt.Sprintf("serverAddr = %q\nserverPort = %d\n", s.ServerAddr, s.ServerPort))
	// 常驻进程扛服务端掉线/重启：登录失败只重试不退出（GUI 关窗/CLI Ctrl+C 照常杀进程）。
	b.WriteString("loginFailExit = false\n")
	// 关掉 frpc 日志颜色码：Windows GUI 日志窗是纯文本 Edit，直接显示 ANSI 转义序列会乱码。
	b.WriteString("log.disablePrintColor = true\n")
	if s.Token != "" {
		b.WriteString(fmt.Sprintf("auth.token = %q\n", s.Token))
	}
	tlsSet := false
	for _, line := range s.Extra {
		b.WriteString(line + "\n")
		if strings.HasPrefix(line, "transport.tls.enable") {
			tlsSet = true
		}
	}
	if !tlsSet {
		b.WriteString(fmt.Sprintf("transport.tls.enable = %v\n", s.TLSEnable))
	}
	if s.NatHoleStunServer != "" {
		b.WriteString(fmt.Sprintf("natHoleStunServer = %q\n", s.NatHoleStunServer))
	}
	b.WriteString("\n[webServer]\n")
	b.WriteString(fmt.Sprintf("addr = %q\nport = %d\nuser = %q\npassword = %q\n",
		"127.0.0.1", w.Port, w.User, w.Password))
}

// ShareDest 受控端一个目标：一组 STCP+XTCP 共用密钥与本地目标。
type ShareDest struct {
	StcpName  string
	XtcpName  string // 可为空：NAT 不适合打洞时只建 STCP
	SecretKey string
	LocalIP   string
	LocalPort int
}

// FrpcTomlShareMulti 生成受控端多目标配置：每个目标一组 STCP+XTCP，共用一个 frpc 进程。
func FrpcTomlShareMulti(s ServerConf, dests []ShareDest, w WebUI) string {
	var b strings.Builder
	writeCommon(&b, s, w)
	for _, d := range dests {
		b.WriteString("\n[[proxies]]\n")
		b.WriteString(fmt.Sprintf("name = %q\ntype = %q\nsecretKey = %q\nlocalIP = %q\nlocalPort = %d\n",
			d.StcpName, "stcp", d.SecretKey, d.LocalIP, d.LocalPort))
		if d.XtcpName != "" {
			b.WriteString("\n[[proxies]]\n")
			b.WriteString(fmt.Sprintf("name = %q\ntype = %q\nsecretKey = %q\nlocalIP = %q\nlocalPort = %d\n",
				d.XtcpName, "xtcp", d.SecretKey, d.LocalIP, d.LocalPort))
		}
	}
	return b.String()
}

// VisitEntry 控制端一个连接：STCP visitor（保底中转）+ XTCP visitor（P2P 优先）。
type VisitEntry struct {
	StcpVisitor string
	XtcpVisitor string
	StcpServer  string
	XtcpServer  string
	SecretKey   string
	BindAddr    string
	StcpPort    int
	XtcpAddr    string
	XtcpPort    int
}

// FrpcTomlVisitMulti 生成控制端多连接配置：每个分享码一对 visitor，共用一个 frpc 进程。
func FrpcTomlVisitMulti(s ServerConf, entries []VisitEntry, w WebUI) string {
	var b strings.Builder
	writeCommon(&b, s, w)
	for _, e := range entries {
		b.WriteString("\n[[visitors]]\n")
		b.WriteString(fmt.Sprintf("name = %q\ntype = %q\nserverName = %q\nsecretKey = %q\nbindAddr = %q\nbindPort = %d\n",
			e.StcpVisitor, "stcp", e.StcpServer, e.SecretKey, e.BindAddr, e.StcpPort))
		if e.XtcpVisitor != "" && e.XtcpServer != "" && e.XtcpPort != 0 {
			addr := e.XtcpAddr
			if addr == "" {
				addr = e.BindAddr
			}
			b.WriteString("\n[[visitors]]\n")
			b.WriteString(fmt.Sprintf("name = %q\ntype = %q\nserverName = %q\nsecretKey = %q\nbindAddr = %q\nbindPort = %d\n",
				e.XtcpVisitor, "xtcp", e.XtcpServer, e.SecretKey, addr, e.XtcpPort))
		}
	}
	return b.String()
}

// WriteFile 写 frpc.toml 到工作目录。
func WriteFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0600)
}
