package share

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultShareTTL is the default validity for reusing a key for the same target.
const DefaultShareTTL = 24 * time.Hour

// CacheFileName is the legacy single-file cache name (now only read for migration, no longer written).
const CacheFileName = "xfrp-share.cache"

type cacheEntry struct {
	Secret    string    `json:"secret"`
	CreatedAt time.Time `json:"createdAt"`
}

// legacyCacheFile is the legacy single-file multi-target format (only read for migration).
type legacyCacheFile struct {
	Entries map[string]cacheEntry `json:"entries"`
}

// CacheFilePath is the cache path of a target's share key: a single file under the system temp directory
// (Linux /tmp, Windows %TEMP%) distinguished by "user name-connection name", one file per target
// (e.g. xfrp-share-alice-stcp_f5982f85.cache).
// The connection name (STCP proxy name) carries the hash suffix of the local egress IP and the target, so different machines
// and different targets never collide; the user name further isolates users on the same machine (non-file-name characters
// such as the backslash of Windows domain accounts become underscores). The user name is read from environment variables (USER/USERNAME),
// falling back to uid when unreadable, so it is never empty.
// It also cleans up zombie files older than 30 days along the way.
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

// cacheUserTag is the current user tag: environment variables first, falling back to uid when missing.
func cacheUserTag() string {
	if u := os.Getenv("USER"); u != "" {
		return sanitizeCacheTag(u)
	}
	if u := os.Getenv("USERNAME"); u != "" {
		return sanitizeCacheTag(u)
	}
	return "uid" + strconv.Itoa(os.Getuid())
}

// sanitizeCacheTag handles user names that may contain non-file-name characters (the backslash of Windows domain accounts, etc.):
// only safe characters are kept, the rest become underscores.
func sanitizeCacheTag(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '_' || r == '-' || r == '.' {
			return r
		}
		return '_'
	}, s)
}

// LoadOrCreateSecret gets the share key of a target: reuse it while the cache file has not expired (the share code stays the same),
// otherwise generate a new random key and write it back. ttl<=0 forces a new key.
// When the legacy single-file multi-target cache (user cache dir, current dir) holds an unexpired key for the target,
// it is migrated automatically (only when the new file does not exist yet; the old file is kept, it may still hold entries for other targets).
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

// migrateLegacy looks for an unexpired key of the target in the legacy cache; if found it writes it to the new path and returns true.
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
