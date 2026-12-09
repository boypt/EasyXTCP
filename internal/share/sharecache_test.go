package share

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLoadOrCreateSecretReuse(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, CacheFileName)
	s1, reused, err := LoadOrCreateSecret(path, "127.0.0.1:3389", time.Hour)
	if err != nil || reused || s1 == "" {
		t.Fatalf("first call should create: secret=%q reused=%v err=%v", s1, reused, err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("cache file should be 0600: %v %v", st, err)
	}
	s2, reused, err := LoadOrCreateSecret(path, "127.0.0.1:3389", time.Hour)
	if err != nil || !reused || s2 != s1 {
		t.Fatalf("second call within TTL should reuse: %q vs %q reused=%v err=%v", s1, s2, reused, err)
	}
	s3, reused, err := LoadOrCreateSecret(path, "127.0.0.1:3389", 0)
	if err != nil || reused || s3 == s1 {
		t.Fatalf("ttl=0 should force rotation: reused=%v err=%v", reused, err)
	}
	s4, reused, err := LoadOrCreateSecret(path, "127.0.0.1:3389", time.Hour)
	if err != nil || !reused || s4 != s3 {
		t.Fatalf("after rotation the new secret should be reused: reused=%v err=%v", reused, err)
	}
}

func TestLoadOrCreateSecretCorruptCache(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, CacheFileName)
	if err := os.WriteFile(path, []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if s, _, err := LoadOrCreateSecret(path, "127.0.0.1:3389", time.Hour); err != nil || s == "" {
		t.Fatalf("corrupt cache should rebuild: %q %v", s, err)
	}
}

func TestCacheFilePathFlatInTempDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	p := CacheFilePath("stcp_abcdef01")
	if want := filepath.Join(tmp, "xfrp-share-alice-stcp_abcdef01.cache"); p != want {
		t.Fatalf("cache should be a flat user+connection file in temp dir: got %q want %q", p, want)
	}
}

func TestCacheFilePathUserFallback(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "")
	t.Setenv("USERNAME", "")
	p := CacheFilePath("stcp_abcdef01")
	base := filepath.Base(p)
	if !strings.Contains(base, "stcp_abcdef01") || !strings.HasSuffix(base, ".cache") {
		t.Fatalf("cache name should carry connection hash: got %q", base)
	}
	if !strings.Contains(base, "uid"+strconv.Itoa(os.Getuid())) {
		t.Fatalf("cache name should fall back to uid without username: got %q", base)
	}
	if filepath.Dir(p) != tmp {
		t.Fatalf("cache should live directly in temp dir: got %q", p)
	}
}

func TestCacheFilePathMigratesLegacy(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	xdg := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", xdg)
	legacy := filepath.Join(xdg, "xfrp", CacheFileName)
	if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
		t.Fatal(err)
	}
	lf := legacyCacheFile{Entries: map[string]cacheEntry{
		"127.0.0.1:3389": {Secret: "s3cr3t", CreatedAt: time.Now()},
	}}
	if err := os.WriteFile(legacy, []byte(mustMarshal(lf)), 0600); err != nil {
		t.Fatal(err)
	}
	p := CacheFilePath("stcp_abcdef01")
	s, reused, err := LoadOrCreateSecret(p, "127.0.0.1:3389", time.Hour)
	if err != nil || !reused || s != "s3cr3t" {
		t.Fatalf("migrated secret should be reused: %q reused=%v err=%v", s, reused, err)
	}
}
