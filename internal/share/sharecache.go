package share

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultShareTTL is the default validity for reusing the group key.
const DefaultShareTTL = 24 * time.Hour

// CacheFileName is the legacy single-file cache name (no longer used, kept for reference).
const CacheFileName = "xfrp-share.cache"

type cacheEntry struct {
	Secret    string    `json:"secret"`
	CreatedAt time.Time `json:"createdAt"`
}

// GroupCacheFilePath is the cache path of the whole-code share key: a single file under the system
// temp directory (Linux /tmp, Windows %TEMP%) named by the frp user (e.g. xfrp-share-alice.cache).
// Every target in one share code shares this one key, so the code stays short; the file is reused
// while unexpired, and deleting + re-adding a target keeps the key.
// The user name further isolates users on the same machine (non-file-name characters
// such as the backslash of Windows domain accounts become underscores). The user name is read from environment variables (USER/USERNAME),
// falling back to uid when unreadable, so it is never empty.
// It also cleans up zombie files older than 30 days along the way (including stale per-target files from older versions).
func GroupCacheFilePath() string {
	base := "xfrp-share-" + cacheUserTag() + ".cache"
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

// LoadOrCreateGroupSecret gets the share key of the whole code: reuse it while the group cache file
// has not expired (the share code stays the same), otherwise generate a new random key and write it back.
// ttl<=0 forces a new key. No migration from older per-target caches: V4 codes need a fresh shared key anyway.
func LoadOrCreateGroupSecret(ttl time.Duration) (secret string, reused bool, err error) {
	path := GroupCacheFilePath()
	if ttl > 0 {
		if raw, rerr := os.ReadFile(path); rerr == nil {
			var e cacheEntry
			if json.Unmarshal(raw, &e) == nil && e.Secret != "" && time.Since(e.CreatedAt) < ttl {
				return e.Secret, true, nil
			}
		}
	}
	secret = RandomSecret()
	if werr := os.WriteFile(path, []byte(mustMarshal(cacheEntry{Secret: secret, CreatedAt: time.Now()})), 0600); werr != nil {
		return "", false, werr
	}
	return secret, false, nil
}

func mustMarshal(v any) string {
	raw, _ := json.MarshalIndent(v, "", "  ")
	return string(raw)
}
