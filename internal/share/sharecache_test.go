package share

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLoadOrCreateGroupSecretReuse(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	s1, reused, err := LoadOrCreateGroupSecret(time.Hour)
	if err != nil || reused || s1 == "" {
		t.Fatalf("first call should create: secret=%q reused=%v err=%v", s1, reused, err)
	}
	path := GroupCacheFilePath()
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("cache file should be 0600: %v %v", st, err)
	}
	s2, reused, err := LoadOrCreateGroupSecret(time.Hour)
	if err != nil || !reused || s2 != s1 {
		t.Fatalf("second call within TTL should reuse: %q vs %q reused=%v err=%v", s1, s2, reused, err)
	}
	s3, reused, err := LoadOrCreateGroupSecret(0)
	if err != nil || reused || s3 == s1 {
		t.Fatalf("ttl=0 should force rotation: reused=%v err=%v", reused, err)
	}
	s4, reused, err := LoadOrCreateGroupSecret(time.Hour)
	if err != nil || !reused || s4 != s3 {
		t.Fatalf("after rotation the new secret should be reused: reused=%v err=%v", reused, err)
	}
}

func TestLoadOrCreateGroupSecretCorruptCache(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	if err := os.WriteFile(GroupCacheFilePath(), []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if s, _, err := LoadOrCreateGroupSecret(time.Hour); err != nil || s == "" {
		t.Fatalf("corrupt cache should rebuild: %q %v", s, err)
	}
}

func TestGroupCacheFilePathFlatInTempDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	p := GroupCacheFilePath()
	if want := filepath.Join(tmp, "xfrp-share-alice.cache"); p != want {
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

func TestGroupCacheIsolatesUsers(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	sAlice, _, err := LoadOrCreateGroupSecret(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("USER", "bob")
	sBob, reused, err := LoadOrCreateGroupSecret(time.Hour)
	if err != nil || reused || sBob == "" || sBob == sAlice {
		t.Fatalf("different users must have different group keys: alice=%q bob=%q reused=%v err=%v", sAlice, sBob, reused, err)
	}
}
