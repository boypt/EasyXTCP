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
	b.WriteString("\n[webServer]\n")
	b.WriteString(fmt.Sprintf("addr = %q\nport = %d\nuser = %q\npassword = %q\n",
		"127.0.0.1", w.Port, w.User, w.Password))
}

// FrpcTomlSTCP 生成受控端配置：STCP proxy + webServer。
func FrpcTomlSTCP(s ServerConf, proxyName, secretKey, localIP string, localPort int, w WebUI) string {
	var b strings.Builder
	writeCommon(&b, s, w)
	b.WriteString("\n[[proxies]]\n")
	b.WriteString(fmt.Sprintf("name = %q\ntype = %q\nsecretKey = %q\nlocalIP = %q\nlocalPort = %d\n",
		proxyName, "stcp", secretKey, localIP, localPort))
	return b.String()
}

// FrpcTomlVisitor 生成控制端配置：STCP visitor + webServer。
func FrpcTomlVisitor(s ServerConf, visitorName, serverName, secretKey, bindAddr string, bindPort int, w WebUI) string {
	var b strings.Builder
	writeCommon(&b, s, w)
	b.WriteString("\n[[visitors]]\n")
	b.WriteString(fmt.Sprintf("name = %q\ntype = %q\nserverName = %q\nsecretKey = %q\nbindAddr = %q\nbindPort = %d\n",
		visitorName, "stcp", serverName, secretKey, bindAddr, bindPort))
	return b.String()
}

// WriteFile 写 frpc.toml 到工作目录。
func WriteFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0600)
}
