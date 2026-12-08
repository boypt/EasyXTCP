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
type ShareInfo struct {
	V    int    `json:"v"`    // 版本，当前 1
	Addr string `json:"addr"` // frps 地址
	Port int    `json:"port"` // frps 端口
	Name string `json:"name"` // STCP proxy 名称
	Key  string `json:"key"`  // secretKey
}

// Encode 序列化为一段可分享文本（xfrp1.<base64>）。
func (s ShareInfo) Encode() string {
	raw, _ := json.Marshal(s)
	return "xfrp1." + base64.RawURLEncoding.EncodeToString(raw)
}

// Decode 解析分享文本。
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

// RandomSecret 生成随机 secretKey（24 字符）。
func RandomSecret() string {
	return randomString(24, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789")
}

// RandomPassword 生成本地 webServer 密码。
func RandomPassword() string {
	return randomString(16, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789")
}
