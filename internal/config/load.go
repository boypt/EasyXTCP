package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	paths := []string{filepath.Join(".", "server.toml")}
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(exe), "server.toml"))
	}
	var firstErr error
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		return parseServerToml(string(raw))
	}
	return ServerConf{}, fmt.Errorf("找不到 server.toml（已查找：%s），请把它放在程序运行的当前目录下，格式见 server.toml.example：%v",
		strings.Join(paths, "、"), firstErr)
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
				return s, fmt.Errorf("server.toml: %s 解析失败: %v", key, err)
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
				return s, fmt.Errorf("server.toml: serverPort 必须是数字")
			}
			s.ServerPort = n
			seen[key] = true
		case "tlsEnable":
			b, err := strconv.ParseBool(val)
			if err != nil {
				return s, fmt.Errorf("server.toml: tlsEnable 必须是 true/false")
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
		return s, fmt.Errorf("server.toml 缺少必填项 serverAddr / serverPort")
	}
	s.Name = "default"
	return s, nil
}

func unquote(v string) (string, error) {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		return v[1 : len(v)-1], nil
	}
	return "", fmt.Errorf("字符串需用引号包裹：%s", v)
}
