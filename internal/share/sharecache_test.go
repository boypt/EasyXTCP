package share

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeMachineID installs a fake machine id provider; the returned setter
// changes the id seen by subsequent calls (pointer kept in the closure).
func fakeMachineID(t *testing.T, id string) func(string) {
	t.Helper()
	cur := id
	set := func(s string) { cur = s }
	orig := readMachineID
	readMachineID = func() string { return cur }
	t.Cleanup(func() { readMachineID = orig })
	return set
}

func readCachedIdentity(t *testing.T, path string) GroupIdentity {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var e GroupIdentity
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatalf("bad cache file: %v", err)
	}
	return e
}

func TestLoadOrCreateGroupIdentityReuse(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	fakeMachineID(t, "test-machine-id-1")
	u1, s1, reused, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil || reused || u1 == "" || s1 == "" {
		t.Fatalf("first call should create: user=%q secret=%q reused=%v err=%v", u1, s1, reused, err)
	}
	if !strings.HasPrefix(u1, "alice-") || len(u1) != len("alice-")+16 {
		t.Fatalf("user should be os-user plus 16-hex device-hash suffix: got %q", u1)
	}
	if strings.Contains(u1, ".") {
		t.Fatalf("user must not contain dots (confusing with the user.proxy separator on frps): got %q", u1)
	}
	if strings.Contains(u1, "test-machine-id-1") {
		t.Fatalf("user must not expose the raw machine id: got %q", u1)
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
	if err != nil || reused || u3 != u1 || s3 == s1 {
		t.Fatalf("ttl=0 should rotate the secret only, user stays device-stable: u=%q/%q s=%q/%q reused=%v err=%v", u1, u3, s1, s3, reused, err)
	}
}

func TestDeviceUserStableAcrossCacheDeletion(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	fakeMachineID(t, "test-machine-id-1")
	u1, s1, _, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(GroupCacheFilePath()); err != nil {
		t.Fatal(err)
	}
	u2, s2, reused, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil || reused || u2 != u1 || s2 == s1 {
		t.Fatalf("deleted cache should rebuild with same device user, new secret: %q/%q vs %q/%q reused=%v err=%v", u1, u2, s1, s2, reused, err)
	}
}

func TestDeviceUserChangesWithMachineID(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	set := fakeMachineID(t, "machine-a")
	u1, _, _, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	set("machine-b")
	u2, _, _, err := LoadOrCreateGroupIdentity(0)
	if err != nil || u2 == u1 {
		t.Fatalf("different machine id should derive a different user: %q vs %q err=%v", u1, u2, err)
	}
}

func TestGroupIdentityMigratesRandomUserImmediately(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	fakeMachineID(t, "test-machine-id-1")
	created := time.Now().Add(-time.Hour)
	seed := GroupIdentity{User: "alice-0123abcd", Secret: "kept-secret", CreatedAt: created}
	if err := os.WriteFile(GroupCacheFilePath(), []byte(mustMarshal(seed)), 0600); err != nil {
		t.Fatal(err)
	}
	u, s, reused, err := LoadOrCreateGroupIdentity(24 * time.Hour)
	if err != nil || !reused || s != "kept-secret" {
		t.Fatalf("valid secret should be kept: user=%q secret=%q reused=%v err=%v", u, s, reused, err)
	}
	if u == seed.User || !strings.HasPrefix(u, "alice-") || len(u) != len("alice-")+16 {
		t.Fatalf("user should switch to the device-derived form immediately: got %q", u)
	}
	stored := readCachedIdentity(t, GroupCacheFilePath())
	if stored.User != u || stored.Secret != seed.Secret || !stored.CreatedAt.Equal(created) {
		t.Fatalf("cache should persist migrated user with secret+CreatedAt untouched: %+v", stored)
	}
}

func TestGroupIdentityFallbackWithoutMachineID(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	fakeMachineID(t, "")
	u1, s1, _, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil || !strings.HasPrefix(u1, "alice-") || len(u1) != len("alice-")+8 {
		t.Fatalf("fallback user should be os-user plus 8-hex random suffix: got %q err=%v", u1, err)
	}
	u2, s2, reused, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil || !reused || u2 != u1 || s2 != s1 {
		t.Fatalf("fallback should reuse cached identity within TTL: %q/%q vs %q/%q reused=%v err=%v", u1, u2, s1, s2, reused, err)
	}
	u3, s3, reused, err := LoadOrCreateGroupIdentity(0)
	if err != nil || reused || u3 == u1 || s3 == s1 {
		t.Fatalf("fallback ttl=0 should rotate both user and secret: reused=%v err=%v", reused, err)
	}
}

func TestLoadOrCreateGroupIdentityCorruptCache(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("USER", "alice")
	fakeMachineID(t, "test-machine-id-1")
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
	fakeMachineID(t, "test-machine-id-1")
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
	// Secret carries over; the user switches to the device-derived form immediately.
	if err != nil || !reused || secret != legacy.Secret || user == legacy.User || !strings.HasPrefix(user, "alice-") {
		t.Fatalf("legacy cache should be reused with migrated user: user=%q secret=%q reused=%v err=%v", user, secret, reused, err)
	}
	if _, err := os.Stat(GroupCacheFilePath()); err != nil {
		t.Fatalf("legacy cache should be copied to the EasyXTCP path: %v", err)
	}
	if stored := readCachedIdentity(t, GroupCacheFilePath()); stored.User != user || stored.Secret != legacy.Secret {
		t.Fatalf("copied cache should hold migrated user + legacy secret: %+v", stored)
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
	fakeMachineID(t, "test-machine-id-1")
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
	fakeMachineID(t, "test-machine-id-1")
	u, _, _, err := LoadOrCreateGroupIdentity(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(u, "a-b-") || len(u) != len("a-b-")+16 || strings.Contains(u, ".") {
		t.Fatalf("dots in the OS user name should become dashes in the frp user: got %q", u)
	}
}
