package share

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultShareTTL 同一目标密钥复用的默认有效期。
const DefaultShareTTL = 24 * time.Hour

// CacheFileName 旧版单文件缓存名（现仅用于迁移读取，不再写入）。
const CacheFileName = "xfrp-share.cache"

type cacheEntry struct {
	Secret    string    `json:"secret"`
	CreatedAt time.Time `json:"createdAt"`
}

// legacyCacheFile 旧版单文件多目标格式（仅用于迁移读取）。
type legacyCacheFile struct {
	Entries map[string]cacheEntry `json:"entries"`
}

// CacheFilePath 某目标分享密钥的缓存路径：系统临时目录（Linux /tmp，
// Windows %TEMP%）下以“用户名-连接名”区分的单文件，一目标一文件
// （如 xfrp-share-alice-stcp_f5982f85.cache）。
// 连接名（STCP 代理名）自带本机出口 IP 与目标的 hash 后缀，不同机器、
// 不同目标天然不撞；用户名再隔离同机多用户（Windows 域账号的反斜杠等
// 非文件名字符会转成下划线）。用户名从环境变量读取（USER/USERNAME），
// 读不到则回退 uid，保证永不为空。
// 另顺手清理 30 天前的僵尸文件。
func CacheFilePath(stcpName string) string {
	base := "xfrp-share-" + cacheUserTag() + "-" + stcpName + ".cache"
	if matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "xfrp-share-*.cache")); matches != nil {
		for _, m := range matches {
			if st, err := os.Stat(m); err == nil && time.Since(st.ModTime()) > 30*24*time.Hour {
				_ = os.Remove(m)
			}
		}
	}
	return filepath.Join(os.TempDir(), base)
}

// cacheUserTag 当前用户标识：环境变量优先，缺失回退 uid。
func cacheUserTag() string {
	if u := os.Getenv("USER"); u != "" {
		return sanitizeCacheTag(u)
	}
	if u := os.Getenv("USERNAME"); u != "" {
		return sanitizeCacheTag(u)
	}
	return "uid" + strconv.Itoa(os.Getuid())
}

// sanitizeCacheTag 用户名可能含非文件名字符（Windows 域账号的反斜杠等），
// 仅保留安全字符，其余转成下划线。
func sanitizeCacheTag(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '_' || r == '-' || r == '.' {
			return r
		}
		return '_'
	}, s)
}

// LoadOrCreateSecret 取目标的分享密钥：缓存文件未过期则沿用（分享码不变），
// 否则生成新随机密钥并写回。ttl<=0 时强制换新。
// 旧版单文件多目标缓存（用户缓存目录、当前目录）里有该目标未过期的密钥时
// 自动迁移（新文件尚不存在才迁；旧文件保留，里面可能还有别目标的条目）。
func LoadOrCreateSecret(path, target string, ttl time.Duration) (secret string, reused bool, err error) {
	if ttl > 0 {
		if raw, rerr := os.ReadFile(path); rerr == nil {
			var e cacheEntry
			if json.Unmarshal(raw, &e) == nil && e.Secret != "" && time.Since(e.CreatedAt) < ttl {
				return e.Secret, true, nil
			}
		}
		if _, nerr := os.Stat(path); os.IsNotExist(nerr) {
			if s, ok := migrateLegacy(path, target, ttl); ok {
				return s, true, nil
			}
		}
	}
	secret = RandomSecret()
	if werr := os.WriteFile(path, []byte(mustMarshal(cacheEntry{Secret: secret, CreatedAt: time.Now()})), 0600); werr != nil {
		return "", false, werr
	}
	return secret, false, nil
}

// migrateLegacy 从旧版缓存里找该目标未过期的密钥，找到则写入新路径并返回 true。
func migrateLegacy(path, target string, ttl time.Duration) (string, bool) {
	paths := []string{CacheFileName}
	if base, err := os.UserCacheDir(); err == nil && base != "" {
		paths = append([]string{filepath.Join(base, "xfrp", CacheFileName)}, paths...)
	}
	for _, p := range paths {
		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			continue
		}
		var lf legacyCacheFile
		if json.Unmarshal(raw, &lf) != nil || lf.Entries == nil {
			continue
		}
		if e, ok := lf.Entries[target]; ok && e.Secret != "" && time.Since(e.CreatedAt) < ttl {
			if werr := os.WriteFile(path, []byte(mustMarshal(e)), 0600); werr == nil {
				return e.Secret, true
			}
		}
	}
	return "", false
}

func mustMarshal(v any) string {
	raw, _ := json.MarshalIndent(v, "", "  ")
	return string(raw)
}
