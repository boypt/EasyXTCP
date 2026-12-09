package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"xfrp/internal/i18n"
)

// ServerTomlPaths 按优先级返回 server.toml 查找路径：运行当前目录 → 程序所在目录。
func ServerTomlPaths() []string {
	paths := []string{filepath.Join(".", "server.toml")}
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(exe), "server.toml"))
	}
	return paths
}

// LoadServerWithPath 读取 server.toml，并返回实际命中的文件路径。
func LoadServerWithPath() (ServerConf, string, error) {
	var firstErr error
	for _, p := range ServerTomlPaths() {
		raw, err := os.ReadFile(p)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		s, err := parseServerToml(string(raw))
		if err != nil {
			return ServerConf{}, p, fmt.Errorf("%s: %v", p, err)
		}
		return s, p, nil
	}
	return ServerConf{}, "", fmt.Errorf(i18n.T("找不到 server.toml（已查找：%s），请把它放在程序运行的当前目录下，格式见 server.toml.example：%v",
		"server.toml not found (searched: %s). Put it in the working directory, see server.toml.example: %v"),
		strings.Join(ServerTomlPaths(), i18n.T("、", ", ")), firstErr)
}

// ParseServerToml 解析 server.toml 文本（供配置界面先校验用户输入再落盘）。
func ParseServerToml(raw string) (ServerConf, error) { return parseServerToml(raw) }

// BlankTemplate 空白配置模板：启动时缺文件则生成，用户按注释填入即可用。
func BlankTemplate() string {
	if i18n.En {
		return `# xfrp server config: fill in your frps info and save as server.toml next to xfrp.
serverAddr = ""
serverPort = 7000
# Fill in if auth is required, delete otherwise
token = ""
# TLS switch (match your frps)
transport.tls.enable = true
# Uncomment as needed:
# transport.tls.serverName = "frps.example.com"
# transport.wireProtocol = "v2"
# STUN server for XTCP hole punching; defaults to frp's stun.easyvoip.com:3478
# natHoleStunServer = "stun.xxx:3478"
`
	}
	return `# xfrp 服务器配置：填入你的 frps 信息后保存（文件名为 server.toml，与 xfrp 运行目录同级）。
serverAddr = ""
serverPort = 7000
# 有鉴权才填，无鉴权可删除本行
token = ""
# TLS 开关（与你的 frps 保持一致）
transport.tls.enable = true
# 以下按需取消注释：
# transport.tls.serverName = "frps.example.com"
# transport.wireProtocol = "v2"
# XTCP 打洞用 STUN 服务器，不写用 frp 默认 stun.easyvoip.com:3478
# natHoleStunServer = "stun.xxx:3478"
`
}

// EnsureServerToml 确保 server.toml 存在：缺文件时在当前目录生成空白模板。
// 返回 (命中的实际路径, 是否新建了模板, 错误)。
func EnsureServerToml() (string, bool, error) {
	for _, p := range ServerTomlPaths() {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, false, nil
		}
	}
	const target = "server.toml"
	if err := os.WriteFile(target, []byte(BlankTemplate()), 0600); err != nil {
		return "", false, err
	}
	return target, true, nil
}

// FormatServer 把配置序列化为 server.toml 文本（字段 + Extra 透传行 + 可选 STUN）。
func FormatServer(s ServerConf) string {
	var b strings.Builder
	b.WriteString(i18n.T("# xfrp 服务器配置（可由程序内“服务器配置”界面生成，可手动编辑）\n", "# xfrp server config (can be generated in the Server settings UI, editable by hand)\n"))
	b.WriteString(fmt.Sprintf("serverAddr = %q\nserverPort = %d\n", s.ServerAddr, s.ServerPort))
	if s.Token != "" {
		b.WriteString(fmt.Sprintf("token = %q\n", s.Token))
	}
	hasTLS := false
	for _, line := range s.Extra {
		b.WriteString(line + "\n")
		if strings.HasPrefix(line, "transport.tls.enable") {
			hasTLS = true
		}
	}
	if !hasTLS {
		b.WriteString(fmt.Sprintf("transport.tls.enable = %v\n", s.TLSEnable))
	}
	if s.NatHoleStunServer != "" {
		b.WriteString(fmt.Sprintf("natHoleStunServer = %q\n", s.NatHoleStunServer))
	}
	return b.String()
}

// EffectiveTLS 界面勾选框应显示的有效 TLS 开关：
// Extra 里若有 transport.tls.enable 行以它为准，否则用 TLSEnable。
func EffectiveTLS(s ServerConf) bool {
	for _, line := range s.Extra {
		if strings.HasPrefix(line, "transport.tls.enable") {
			kv := strings.SplitN(line, "=", 2)
			if len(kv) == 2 {
				if b, err := strconv.ParseBool(strings.Trim(strings.TrimSpace(kv[1]), `"`)); err == nil {
					return b
				}
			}
		}
	}
	return s.TLSEnable
}

// ApplyTLS 把界面勾选值写回：Extra 里有该行则改行值，否则记入 TLSEnable。
func ApplyTLS(s *ServerConf, enabled bool) {
	for i, line := range s.Extra {
		if strings.HasPrefix(line, "transport.tls.enable") {
			s.Extra[i] = fmt.Sprintf("transport.tls.enable = %v", enabled)
			return
		}
	}
	s.TLSEnable = enabled
}
