package share

import (
	"encoding/json"
	"os"
	"time"
)

// DefaultShareTTL 同一目标密钥复用的默认有效期。
const DefaultShareTTL = 24 * time.Hour

// CacheFileName 分享密钥缓存文件名（与生成的 frpc-*.toml 放一起，不进版本库）。
const CacheFileName = "xfrp-share.cache"

type cacheEntry struct {
	Secret    string    `json:"secret"`
	CreatedAt time.Time `json:"createdAt"`
}

type cacheFile struct {
	Entries map[string]cacheEntry `json:"entries"`
}

// LoadOrCreateSecret 取目标的分享密钥：缓存内未过期则沿用（分享码不变），
// 否则生成新随机密钥并写回缓存。ttl<=0 时强制换新。
// 缓存文件损坏/缺失时重建，不报错（只影响复用）。
func LoadOrCreateSecret(path, target string, ttl time.Duration) (secret string, reused bool, err error) {
	cf := cacheFile{Entries: map[string]cacheEntry{}}
	if raw, rerr := os.ReadFile(path); rerr == nil {
		_ = json.Unmarshal(raw, &cf) // 坏了就当空缓存
		if cf.Entries == nil {
			cf.Entries = map[string]cacheEntry{}
		}
	}
	// 顺手清理 30 天前的僵尸条目
	for k, e := range cf.Entries {
		if time.Since(e.CreatedAt) > 30*24*time.Hour {
			delete(cf.Entries, k)
		}
	}
	if ttl > 0 {
		if e, ok := cf.Entries[target]; ok && e.Secret != "" && time.Since(e.CreatedAt) < ttl {
			return e.Secret, true, nil
		}
	}
	secret = RandomSecret()
	cf.Entries[target] = cacheEntry{Secret: secret, CreatedAt: time.Now()}
	if werr := os.WriteFile(path, []byte(mustMarshal(cf)), 0600); werr != nil {
		return "", false, werr
	}
	return secret, false, nil
}

func mustMarshal(v any) string {
	raw, _ := json.MarshalIndent(v, "", "  ")
	return string(raw)
}
