package share

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"xfrp/internal/i18n"
)

// ShareDestInfo 分享码里一个目标：STCP/XTCP 代理名 + 共用密钥。
// Name/XName 是隧道标识（visitor 的 serverName 必须与之对应，删不得）；
// Target 只做展示，让控制端一眼看出本地端口映射到哪个对端地址。
type ShareDestInfo struct {
	Name   string `json:"name"`   // STCP proxy 名称
	XName  string `json:"xname"`  // XTCP proxy 名称（NAT 不适合打洞时为空，即纯 STCP）
	Key    string `json:"key"`    // secretKey（STCP/XTCP 共用）
	Target string `json:"target"` // 受控端转发的地址 host:port（展示用，缺省回退 Name）
}

// Display 列表展示用名：优先 Target（对端地址），旧码缺省回退 Name。
func (d ShareDestInfo) Display() string {
	if d.Target != "" {
		return d.Target
	}
	return d.Name
}

// ShareInfo 受控端生成、可供分享的配置信息。
// 控制端贴入后即可生成对应的 visitor。
// 一码多目标（Dests），一次分享多个目标地址；不兼容旧版单目标分享码。
// V3 内加展示字段（Target/User）不升版：新老码互相可读，缺字段回退显示。
type ShareInfo struct {
	V     int             `json:"v"`     // 版本，当前 3
	Addr  string          `json:"addr"`  // frps 地址
	Port  int             `json:"port"`  // frps 端口
	User  string          `json:"user"`  // 受控端用户名（展示用，区分不同受控端）
	Dests []ShareDestInfo `json:"dests"` // 目标列表
}

// Encode 序列化为一段可分享文本（xfrp1.<base64>）。
func (s ShareInfo) Encode() string {
	s.V = 3
	raw, _ := json.Marshal(s)
	return "xfrp1." + base64.RawURLEncoding.EncodeToString(raw)
}

// Decode 解析分享文本（仅 V3 一码多目标）。
func Decode(code string) (ShareInfo, error) {
	var out ShareInfo
	code = strings.TrimSpace(code)
	code = strings.TrimPrefix(code, "xfrp1.")
	raw, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil {
		return out, fmt.Errorf(i18n.T("分享码格式错误: %w", "Bad share code: %w"), err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf(i18n.T("分享码内容错误: %w", "Invalid share code content: %w"), err)
	}
	if out.Addr == "" || out.Port == 0 || len(out.Dests) == 0 {
		return out, errors.New(i18n.T("分享码字段缺失", "Share code missing fields"))
	}
	for i, d := range out.Dests {
		// XName 可空：NAT 不适合打洞时受控端只建 STCP。
		if d.Name == "" || d.Key == "" {
			return out, fmt.Errorf(i18n.T("分享码第 %d 个目标字段缺失", "Share code target %d missing fields"), i+1)
		}
	}
	out.V = 3
	return out, nil
}

func randomString(n int, alphabet string) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// ProxyPairFor 按本机地址+目标生成确定性后缀（同机同目标重跑得同名），
// 截断 8 位 16 进制（与旧随机后缀等长，便于日志对照；不同目标碰巧撞名概率可忽略）。
func ProxyPairFor(local, target string) (stcp, xtcp string) {
	sum := sha256.Sum256([]byte(local + "|" + target))
	suffix := hex.EncodeToString(sum[:])[:8]
	return "stcp_" + suffix, "xtcp_" + suffix
}

// LocalAddrFor 取访问 frps 服务器时的本机出口 IP；
// 失败回退 hostname，再失败回退 "local"（只用于命名，不影响隧道）。
func LocalAddrFor(serverAddr string, serverPort int) string {
	if c, err := net.Dial("udp", net.JoinHostPort(serverAddr, strconv.Itoa(serverPort))); err == nil {
		if addr, ok := c.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
			ip := addr.IP.String()
			c.Close()
			if ip != "" {
				return ip
			}
		}
		c.Close()
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "local"
}

// RandomSecret 生成随机 secretKey（24 字符）。
func RandomSecret() string {
	return randomString(24, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789")
}

// RandomPassword 生成本地 webServer 密码。
func RandomPassword() string {
	return randomString(16, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789")
}

// HostUser 受控端用户标识（展示用）：环境用户名读不到则回退 uid，永不为空。
// 与缓存文件名后缀同源（cacheUserTag），两处显示一致。
func HostUser() string {
	return cacheUserTag()
}
