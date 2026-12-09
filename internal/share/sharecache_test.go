package share

import (
	"os"
	"path/filepath"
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

func TestCacheFilePathUsesUserCacheDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	p := CacheFilePath()
	want := filepath.Join(dir, "xfrp", CacheFileName)
	if p != want {
		t.Fatalf("CacheFilePath should honor user cache dir: got %q want %q", p, want)
	}
	if st, err := os.Stat(filepath.Dir(p)); err != nil || !st.IsDir() {
		t.Fatalf("cache dir should exist: %v", err)
	}
}
