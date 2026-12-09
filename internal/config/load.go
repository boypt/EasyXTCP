package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"xfrp/internal/i18n"
)

// LoadServer 从程序运行的当前目录（回退到程序所在目录）读取 server.toml。
//
//	serverAddr = "frps.example.com"
//	serverPort = 7000
//	token = "xxx"                        # 可选，无鉴权可不写
//	tlsEnable = true                     # 可选；更推荐下面这种写法
//	transport.tls.enable = true          # transport.* 原样透传进 frpc.toml
//	transport.tls.serverName = "xxx.com"
//	transport.wireProtocol = "v2"
//	natHoleStunServer = "stun.xxx:3478"  # 可选；XTCP 打洞用，不配用 frp 默认
func LoadServer() (ServerConf, error) {
	s, _, err := LoadServerWithPath()
	return s, err
}

func parseServerToml(raw string) (ServerConf, error) {
	s := ServerConf{TLSEnable: true} // 默认开 TLS
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if i := strings.Index(line, "#"); i >= 0 {
			// 去掉行尾注释（引号内的 # 极少见，此处简化处理）
			line = strings.TrimSpace(line[:i])
		}
		kv := strings.SplitN(line, "=", 2)
		if len(kv) != 2 {
			continue // 忽略 section 头等行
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
				return s, fmt.Errorf(i18n.T("server.toml: %s 解析失败: %v", "server.toml: failed to parse %s: %v"), key, err)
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
				return s, errors.New(i18n.T("server.toml: serverPort 必须是数字", "server.toml: serverPort must be a number"))
			}
			s.ServerPort = n
			seen[key] = true
		case "tlsEnable":
			b, err := strconv.ParseBool(val)
			if err != nil {
				return s, errors.New(i18n.T("server.toml: tlsEnable 必须是 true/false", "server.toml: tlsEnable must be true/false"))
			}
			s.TLSEnable = b
		case "natHoleStunServer", "natHoleStunServer ":
			v, err := unquote(val)
			if err != nil {
				// host:port 允许不加引号，退化为裸值
				v = strings.Trim(val, `"`)
			}
			s.NatHoleStunServer = v
		default:
			// transport.* 等 dotted key 原样透传（去掉行尾注释后规范化）。
			if strings.Contains(key, ".") {
				s.Extra = append(s.Extra, fmt.Sprintf("%s = %s", key, val))
			}
		}
	}
	if !seen["serverAddr"] || !seen["serverPort"] {
		return s, errors.New(i18n.T("server.toml 缺少必填项 serverAddr / serverPort", "server.toml missing required serverAddr / serverPort"))
	}
	if s.ServerAddr == "" {
		return s, errors.New(i18n.T("server.toml: serverAddr 为空，请填入 frps 地址", "server.toml: serverAddr is empty, set the frps address"))
	}
	if s.ServerPort < 1 || s.ServerPort > 65535 {
		return s, errors.New(i18n.T("server.toml: serverPort 应为 1-65535", "server.toml: serverPort must be 1-65535"))
	}
	s.Name = "default"
	return s, nil
}

func unquote(v string) (string, error) {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		return v[1 : len(v)-1], nil
	}
	return "", fmt.Errorf(i18n.T("字符串需用引号包裹：%s", "string must be quoted: %s"), v)
}
