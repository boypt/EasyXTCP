package share

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

// ShareDestInfo 分享码里一个目的地：STCP/XTCP 代理名 + 共用密钥。
type ShareDestInfo struct {
	Name  string `json:"name"`  // STCP proxy 名称
	XName string `json:"xname"` // XTCP proxy 名称
	Key   string `json:"key"`   // secretKey（STCP/XTCP 共用）
}

// ShareInfo 受控端生成、可供分享的配置信息。
// 控制端贴入后即可生成对应的 visitor。
// 一码多目的地（Dests），一次分享多个目标地址；不兼容旧版单目的地分享码。
type ShareInfo struct {
	V     int             `json:"v"`     // 版本，当前 3
	Addr  string          `json:"addr"`  // frps 地址
	Port  int             `json:"port"`  // frps 端口
	Dests []ShareDestInfo `json:"dests"` // 目的地列表
}

// Encode 序列化为一段可分享文本（xfrp1.<base64>）。
func (s ShareInfo) Encode() string {
	s.V = 3
	raw, _ := json.Marshal(s)
	return "xfrp1." + base64.RawURLEncoding.EncodeToString(raw)
}

// Decode 解析分享文本（仅 V3 一码多目的地）。
func Decode(code string) (ShareInfo, error) {
	var out ShareInfo
	code = strings.TrimSpace(code)
	code = strings.TrimPrefix(code, "xfrp1.")
	raw, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil {
		return out, fmt.Errorf("分享码格式错误: %w", err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("分享码内容错误: %w", err)
	}
	if out.Addr == "" || out.Port == 0 || len(out.Dests) == 0 {
		return out, fmt.Errorf("分享码字段缺失")
	}
	for i, d := range out.Dests {
		if d.Name == "" || d.XName == "" || d.Key == "" {
			return out, fmt.Errorf("分享码第 %d 个目的地字段缺失", i+1)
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

// RandomProxyPair 生成同后缀的一组 STCP/XTCP 代理名，便于日志对照。
func RandomProxyPair() (stcp, xtcp string) {
	suffix := randomString(8, "abcdefghijklmnopqrstuvwxyz0123456789")
	return "stcp_" + suffix, "xtcp_" + suffix
}

// RandomSecret 生成随机 secretKey（24 字符）。
func RandomSecret() string {
	return randomString(24, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789")
}

// RandomPassword 生成本地 webServer 密码。
func RandomPassword() string {
	return randomString(16, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789")
}
