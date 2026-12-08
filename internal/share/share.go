package share

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

// ShareInfo 受控端生成、可供分享的配置信息。
// 控制端贴入后即可生成对应的 visitor。
// V=1 为旧版（仅 STCP）；V=2 起每个目的地同时带 STCP + XTCP（一组密钥）。
type ShareInfo struct {
	V     int    `json:"v"`              // 版本，当前 2
	Addr  string `json:"addr"`           // frps 地址
	Port  int    `json:"port"`           // frps 端口
	Name  string `json:"name"`           // STCP proxy 名称
	XName string `json:"xname"`          // XTCP proxy 名称（V1 为空）
	Key   string `json:"key"`            // secretKey（STCP/XTCP 共用）
	XKey  string `json:"xkey,omitempty"` // 预留：XTCP 独立密钥（当前与 Key 相同，可为空）
}

// Encode 序列化为一段可分享文本（xfrp1.<base64>）。
func (s ShareInfo) Encode() string {
	raw, _ := json.Marshal(s)
	return "xfrp1." + base64.RawURLEncoding.EncodeToString(raw)
}

// Decode 解析分享文本（兼容 V1：只有 STCP；V2：STCP + XTCP）。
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
	if out.Name == "" || out.Key == "" || out.Addr == "" || out.Port == 0 {
		return out, fmt.Errorf("分享码字段缺失")
	}
	// V1 无版本号/无 XName 时视为纯 STCP 分享码，照常可用。
	if out.V == 0 {
		out.V = 1
	}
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

// RandomProxyName 根据目标生成随机代理名，如 stcp_a1b2c3d4。
func RandomProxyName() string {
	return "stcp_" + randomString(8, "abcdefghijklmnopqrstuvwxyz0123456789")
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
