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

// FrpcTomlSTCP 生成受控端配置：STCP proxy + webServer（旧单协议，保留兼容）。
func FrpcTomlSTCP(s ServerConf, proxyName, secretKey, localIP string, localPort int, w WebUI) string {
	return FrpcTomlShareDual(s, proxyName, "", secretKey, localIP, localPort, w)
}

// ShareDest 受控端一个目的地：一组 STCP+XTCP 共用密钥与本地目标。
type ShareDest struct {
	StcpName  string
	XtcpName  string // 可为空，为空时只生成 STCP（兼容单协议）
	SecretKey string
	LocalIP   string
	LocalPort int
}

// FrpcTomlShareMulti 生成受控端多目的地配置：每个目的地一组 STCP+XTCP，共用一个 frpc 进程。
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

// FrpcTomlShareDual 生成受控端双协议配置：STCP proxy（保底中转）+ XTCP proxy（P2P 优先）。
// xtcpName 为空时只生成 STCP（兼容 V1 分享码）。
func FrpcTomlShareDual(s ServerConf, stcpName, xtcpName, secretKey, localIP string, localPort int, w WebUI) string {
	return FrpcTomlShareMulti(s, []ShareDest{{
		StcpName: stcpName, XtcpName: xtcpName, SecretKey: secretKey, LocalIP: localIP, LocalPort: localPort,
	}}, w)
}

// FrpcTomlVisitor 生成控制端配置：STCP visitor + webServer（旧单协议，保留兼容）。
func FrpcTomlVisitor(s ServerConf, visitorName, serverName, secretKey, bindAddr string, bindPort int, w WebUI) string {
	return FrpcTomlVisitDual(s, visitorName, "", serverName, "", secretKey, bindAddr, bindPort, "", 0, w)
}

// VisitEntry 控制端一个连接：STCP visitor（保底中转）+ 可选 XTCP visitor（P2P 优先）。
type VisitEntry struct {
	StcpVisitor string
	XtcpVisitor string // 可为空，为空时只建 STCP（兼容 V1 分享码）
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

// FrpcTomlVisitDual 生成控制端双协议配置：STCP visitor（保底中转）+ XTCP visitor（P2P 优先）。
// xtcp 相关为空/0 时只生成 STCP（兼容 V1 分享码）。
func FrpcTomlVisitDual(s ServerConf, stcpVisitor, xtcpVisitor, stcpServer, xtcpServer, secretKey, bindAddr string, stcpBindPort int, xtcpBindAddr string, xtcpBindPort int, w WebUI) string {
	return FrpcTomlVisitMulti(s, []VisitEntry{{
		StcpVisitor: stcpVisitor, XtcpVisitor: xtcpVisitor, StcpServer: stcpServer, XtcpServer: xtcpServer,
		SecretKey: secretKey, BindAddr: bindAddr, StcpPort: stcpBindPort, XtcpAddr: xtcpBindAddr, XtcpPort: xtcpBindPort,
	}}, w)
}

// WriteFile 写 frpc.toml 到工作目录。
func WriteFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0600)
}
