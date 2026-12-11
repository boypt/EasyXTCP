package share

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLoadOrCreateGroupIdentityReuse(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	u1, s1, reused, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil || reused || u1 == "" || s1 == "" {
		t.Fatalf("first call should create: user=%q secret=%q reused=%v err=%v", u1, s1, reused, err)
	}
	if !strings.HasPrefix(u1, "alice-") || len(u1) != len("alice-")+8 {
		t.Fatalf("user should be os-user plus 8-hex random suffix: got %q", u1)
	}
	if strings.Contains(u1, ".") {
		t.Fatalf("user must not contain dots (confusing with the user.proxy separator on frps): got %q", u1)
	}
	path := GroupCacheFilePath()
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("cache file should be 0600: %v %v", st, err)
	}
	u2, s2, reused, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil || !reused || u2 != u1 || s2 != s1 {
		t.Fatalf("second call within TTL should reuse identity: %q/%q vs %q/%q reused=%v err=%v", u1, s1, u2, s2, reused, err)
	}
	u3, s3, reused, err := LoadOrCreateGroupIdentity(0)
	if err != nil || reused || u3 == u1 || s3 == s1 {
		t.Fatalf("ttl=0 should rotate both user and secret: reused=%v err=%v", reused, err)
	}
}

func TestLoadOrCreateGroupIdentityCorruptCache(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	if err := os.WriteFile(GroupCacheFilePath(), []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if u, s, _, err := LoadOrCreateGroupIdentity(time.Hour); err != nil || u == "" || s == "" {
		t.Fatalf("corrupt cache should rebuild: %q %q %v", u, s, err)
	}
}

func TestLoadOrCreateGroupIdentityMigratesLegacyCache(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	legacyPath := filepath.Join(tmp, "xfrp-share-alice.cache")
	legacy := GroupIdentity{
		User:      "alice-0123abcd",
		Secret:    "legacy-secret",
		CreatedAt: time.Now(),
	}
	if err := os.WriteFile(legacyPath, []byte(mustMarshal(legacy)), 0600); err != nil {
		t.Fatal(err)
	}

	user, secret, reused, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil || !reused || user != legacy.User || secret != legacy.Secret {
		t.Fatalf("legacy cache should be reused: user=%q secret=%q reused=%v err=%v", user, secret, reused, err)
	}
	if _, err := os.Stat(GroupCacheFilePath()); err != nil {
		t.Fatalf("legacy cache should be copied to the EasyXTCP path: %v", err)
	}
}

func TestGroupCacheFilePathFlatInTempDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	p := GroupCacheFilePath()
	if want := filepath.Join(tmp, "easyxtcp-share-alice.cache"); p != want {
		t.Fatalf("group cache should be a flat per-user file in temp dir: got %q want %q", p, want)
	}
}

func TestGroupCacheFilePathUserFallback(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "")
	t.Setenv("USERNAME", "")
	p := GroupCacheFilePath()
	base := filepath.Base(p)
	if !strings.HasSuffix(base, ".cache") || !strings.Contains(base, "uid"+strconv.Itoa(os.Getuid())) {
		t.Fatalf("cache name should fall back to uid without username: got %q", base)
	}
	if filepath.Dir(p) != tmp {
		t.Fatalf("cache should live directly in temp dir: got %q", p)
	}
}

func TestGroupIdentityIsolatesUsers(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	uAlice, sAlice, _, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("USER", "bob")
	uBob, sBob, reused, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil || reused || uBob == "" || sBob == "" || uBob == uAlice || sBob == sAlice {
		t.Fatalf("different users must have different identities: alice=%q/%q bob=%q/%q reused=%v err=%v",
			uAlice, sAlice, uBob, sBob, reused, err)
	}
}

func TestGroupIdentityDotsBecomeDashes(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "a.b")
	u, _, _, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(u, "a-b-") || strings.Contains(u, ".") {
		t.Fatalf("dots in the OS user name should become dashes in the frp user: got %q", u)
	}
}
