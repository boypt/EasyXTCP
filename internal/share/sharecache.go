package share

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultShareTTL is the default validity for reusing the group secretKey.
const DefaultShareTTL = 24 * time.Hour

// CacheFileName is the legacy single-file cache name (no longer used, kept for reference).
const CacheFileName = "easyxtcp-share.cache"

// GroupCacheFilePath is the cache path of the whole-code share identity: a single file under the system
// temp directory (Linux /tmp, Windows %TEMP%) named by the frp user (e.g. easyxtcp-share-alice.cache).
// Every target in one share code shares this one key, so the code stays short; the file is reused
// while unexpired, and deleting + re-adding a target keeps the key.
// The user name further isolates users on the same machine (non-file-name characters
// such as the backslash of Windows domain accounts become underscores). The user name is read from environment variables (USER/USERNAME),
// falling back to uid when unreadable, so it is never empty.
// It also cleans up zombie files older than 30 days along the way (including stale per-target files from older versions).
func GroupCacheFilePath() string {
	base := "easyxtcp-share-" + cacheUserTag() + ".cache"
	for _, pattern := range []string{"easyxtcp-share-*.cache", "xfrp-share-*.cache"} {
		if matches, _ := filepath.Glob(filepath.Join(os.TempDir(), pattern)); matches != nil {
			for _, m := range matches {
				if st, err := os.Stat(m); err == nil && time.Since(st.ModTime()) > 30*24*time.Hour {
					_ = os.Remove(m)
				}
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

// GroupIdentity is the whole-code identity: the frp user plus the shared secretKey.
// The user is device-derived (see deviceUserTag) and survives cache deletion,
// TTL expiry and key rotation, so it has no lifetime of its own; only in
// fallback mode (no readable machine id) is it an 8-hex random suffix sharing
// the key's lifetime. CreatedAt anchors the secret's TTL only.
type GroupIdentity struct {
	User      string    `json:"user"`
	Secret    string    `json:"secret"`
	CreatedAt time.Time `json:"createdAt"`
}

// LoadOrCreateGroupIdentity gets the share identity of the whole code: reuse the cached key
// while unexpired (the share code stays the same), otherwise generate a new random key and write
// it back. The user is derived from the device (deviceUserTag) when a machine id is readable —
// stable across TTL expiry and rotation — and only falls back to a cached random suffix otherwise.
// ttl<=0 forces key rotation only (both, in fallback mode). A still-valid cached key whose stored
// user predates device derivation is migrated immediately: user switches, secret and CreatedAt
// stay, so already-issued codes keep working (host proxies allow any user).
func LoadOrCreateGroupIdentity(ttl time.Duration) (user, secret string, reused bool, err error) {
	path := GroupCacheFilePath()
	deviceUser := deviceUserTag()
	if ttl > 0 {
		for i, candidate := range []string{path, legacyGroupCacheFilePath(path)} {
			e, ok := readGroupIdentity(candidate, ttl)
			if ok {
				user = e.User
				if deviceUser != "" {
					user = deviceUser
				}
				if i == 1 || user != e.User {
					// Copy legacy credentials to the current file name, and/or
					// persist the migrated device user (secret unchanged).
					e.User = user
					if werr := os.WriteFile(path, []byte(mustMarshal(e)), 0600); werr != nil {
						return "", "", false, werr
					}
				}
				return user, e.Secret, true, nil
			}
		}
	}
	user = deviceUser
	if user == "" {
		user = strings.ReplaceAll(cacheUserTag(), ".", "-") + "-" + randomString(8, "0123456789abcdef")
	}
	secret = RandomSecret()
	if werr := os.WriteFile(path, []byte(mustMarshal(GroupIdentity{User: user, Secret: secret, CreatedAt: time.Now()})), 0600); werr != nil {
		return "", "", false, werr
	}
	return user, secret, false, nil
}

func legacyGroupCacheFilePath(path string) string {
	return filepath.Join(filepath.Dir(path), "xfrp-share-"+cacheUserTag()+".cache")
}

func readGroupIdentity(path string, ttl time.Duration) (GroupIdentity, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return GroupIdentity{}, false
	}
	var e GroupIdentity
	if json.Unmarshal(raw, &e) != nil || e.User == "" || e.Secret == "" || time.Since(e.CreatedAt) >= ttl {
		return GroupIdentity{}, false
	}
	return e, true
}

func mustMarshal(v any) string {
	raw, _ := json.MarshalIndent(v, "", "  ")
	return string(raw)
}
