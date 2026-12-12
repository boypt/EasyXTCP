package config

import (
	"easyxtcp/internal/i18n"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ServerTomlPaths returns the server.toml lookup paths in priority order: current working directory → program directory.
func ServerTomlPaths() []string {
	paths := []string{filepath.Join(".", "server.toml")}
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(exe), "server.toml"))
	}
	return paths
}

// LoadServerWithPath reads server.toml and returns the path of the file that actually matched.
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
	return ServerConf{}, "", fmt.Errorf(i18n.T("server.toml not found (searched: %s). Put it in the working directory, see server.toml.example: %v"),
		strings.Join(ServerTomlPaths(), i18n.TID("path.list.separator", ", ")), firstErr)
}

// ParseServerToml parses server.toml text (so the config UI can validate user input before writing to disk).
func ParseServerToml(raw string) (ServerConf, error) { return parseServerToml(raw) }

// BlankTemplate blank config template: generated at startup when the file is missing, users just fill in the comments to use it.
func BlankTemplate() string {
	if i18n.En {
		return `# EasyXTCP server config: fill in your frps info and save as server.toml next to easyxtcp.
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
	return `# EasyXTCP 服务器配置：填入你的 frps 信息后保存（文件名为 server.toml，与 easyxtcp 运行目录同级）。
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

// EnsureServerToml ensures server.toml exists: generates a blank template in the current directory when the file is missing.
// Returns (the actual matched path, whether a template was newly created, error).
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

// FormatServer serializes the config into server.toml text (fields + Extra passthrough lines + optional STUN).
func FormatServer(s ServerConf) string {
	var b strings.Builder
	b.WriteString(i18n.T("# EasyXTCP server config (can be generated in the Server settings UI, editable by hand)\n"))
	b.WriteString(fmt.Sprintf("serverAddr = %s\nserverPort = %d\n", tomlQuote(s.ServerAddr), s.ServerPort))
	if s.Token != "" {
		b.WriteString(fmt.Sprintf("token = %s\n", tomlQuote(s.Token)))
	}
	hasTLS := false
	for _, line := range s.Extra {
		b.WriteString(line + "\n")
		if strings.HasPrefix(line, "transport.tls.enable =") {
			hasTLS = true
		}
	}
	if !hasTLS {
		b.WriteString(fmt.Sprintf("transport.tls.enable = %v\n", s.TLSEnable))
	}
	if s.NatHoleStunServer != "" {
		b.WriteString(fmt.Sprintf("natHoleStunServer = %s\n", tomlQuote(s.NatHoleStunServer)))
	}
	return b.String()
}

// EffectiveTLS the effective TLS switch that the UI checkbox should display:
// if Extra contains a transport.tls.enable line, it wins; otherwise TLSEnable is used.
func EffectiveTLS(s ServerConf) bool {
	for _, line := range s.Extra {
		if strings.HasPrefix(line, "transport.tls.enable =") {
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

// ApplyTLS writes the checkbox value from the UI back: if Extra contains that line, change its value; otherwise record it into TLSEnable.
func ApplyTLS(s *ServerConf, enabled bool) {
	for i, line := range s.Extra {
		if strings.HasPrefix(line, "transport.tls.enable =") {
			s.Extra[i] = fmt.Sprintf("transport.tls.enable = %v", enabled)
			return
		}
	}
	s.TLSEnable = enabled
}
