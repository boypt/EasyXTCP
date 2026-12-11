package config

import (
	"easyxtcp/internal/i18n"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// LoadServer reads server.toml from the program's current working directory (falling back to the program's own directory).
//
//	serverAddr = "frps.example.com"
//	serverPort = 7000
//	token = "xxx"                        # optional, omit it when there is no auth
//	tlsEnable = true                     # optional; the form below is preferred
//	transport.tls.enable = true          # transport.* is passed through verbatim into frpc.toml
//	transport.tls.serverName = "xxx.com"
//	transport.wireProtocol = "v2"
//	natHoleStunServer = "stun.xxx:3478"  # optional; used for XTCP hole punching, frp default when unset
func LoadServer() (ServerConf, error) {
	s, _, err := LoadServerWithPath()
	return s, err
}

func parseServerToml(raw string) (ServerConf, error) {
	s := ServerConf{TLSEnable: true} // TLS enabled by default
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if i := strings.Index(line, "#"); i >= 0 {
			// strip trailing comments (# inside quotes is very rare; simplified here)
			line = strings.TrimSpace(line[:i])
		}
		kv := strings.SplitN(line, "=", 2)
		if len(kv) != 2 {
			continue // ignore lines such as section headers
		}
		key := strings.TrimSpace(kv[0])
		val := strings.TrimSpace(kv[1])
		if key == "auth.token" {
			key = "token"
		}
		switch key {
		case "serverAddr", "token":
			v, err := unquote(val)
			if err != nil {
				return s, fmt.Errorf(i18n.T("server.toml: failed to parse %s: %v"), key, err)
			}
			if key == "serverAddr" {
				s.ServerAddr = v
			} else {
				s.Token = v
			}
			seen[key] = true
		case "serverPort":
			n, err := strconv.Atoi(strings.Trim(val, `"`))
			if err != nil {
				return s, errors.New(i18n.T("server.toml: serverPort must be a number"))
			}
			s.ServerPort = n
			seen[key] = true
		case "tlsEnable":
			b, err := strconv.ParseBool(val)
			if err != nil {
				return s, errors.New(i18n.T("server.toml: tlsEnable must be true/false"))
			}
			s.TLSEnable = b
		case "natHoleStunServer", "natHoleStunServer ":
			v, err := unquote(val)
			if err != nil {
				// host:port may omit quotes, fall back to the bare value
				v = strings.Trim(val, `"`)
			}
			s.NatHoleStunServer = v
		default:
			// dotted keys such as transport.* are passed through verbatim (normalized after removing trailing comments).
			if strings.Contains(key, ".") {
				s.Extra = append(s.Extra, fmt.Sprintf("%s = %s", key, val))
			}
		}
	}
	if !seen["serverAddr"] || !seen["serverPort"] {
		return s, errors.New(i18n.T("server.toml missing required serverAddr / serverPort"))
	}
	if s.ServerAddr == "" {
		return s, errors.New(i18n.T("server.toml: serverAddr is empty, set the frps address"))
	}
	if s.ServerPort < 1 || s.ServerPort > 65535 {
		return s, errors.New(i18n.T("server.toml: serverPort must be 1-65535"))
	}
	s.Name = "default"
	return s, nil
}

func unquote(v string) (string, error) {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		return v[1 : len(v)-1], nil
	}
	return "", fmt.Errorf(i18n.T("string must be quoted: %s"), v)
}
