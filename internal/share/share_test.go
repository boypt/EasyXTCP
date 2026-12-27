package share

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

func TestEncodeDecodeRoundtrip(t *testing.T) {
	in := ShareInfo{Addr: "frps.example.com", Port: 7000, User: "alice-3f9a2c1b", Key: RandomSecret(), Dests: []ShareDestInfo{
		{Name: "stcp_127.0.0.1:3389", XName: "xtcp_127.0.0.1:3389"},
		{Name: "stcp_192.168.1.10:22", XName: "xtcp_192.168.1.10:22"},
	}}
	code := in.Encode()
	out, err := Decode(code)
	if err != nil {
		t.Fatal(err)
	}
	in.V, out.V = 4, 4
	if !reflect.DeepEqual(out, in) {
		t.Fatalf("roundtrip mismatch: %+v vs %+v", out, in)
	}
	if out.Dests[0].Display() != "127.0.0.1:3389" {
		t.Fatalf("Display should strip the protocol prefix: %q", out.Dests[0].Display())
	}
}

// Single-protocol dests: either slot may be empty; Display must still recover the target.
func TestEncodeDecodeSingleProtocol(t *testing.T) {
	in := ShareInfo{Addr: "frps.example.com", Port: 7000, User: "alice-3f9a2c1b", Key: RandomSecret(), Dests: []ShareDestInfo{
		{Name: "", XName: "xtcp_127.0.0.1:3389"},              // P2P only
		{Name: "stcp_192.168.1.10:22"},                        // relay only
		{Name: "stcp_10.0.0.1:22", XName: "xtcp_10.0.0.1:22"}, // dual
	}}
	out, err := Decode(in.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.Dests, in.Dests) {
		t.Fatalf("roundtrip mismatch: %+v vs %+v", out.Dests, in.Dests)
	}
	for i, want := range []string{"127.0.0.1:3389", "192.168.1.10:22", "10.0.0.1:22"} {
		if got := out.Dests[i].Display(); got != want {
			t.Fatalf("dest %d Display = %q, want %q", i, got, want)
		}
	}
}

func TestDecodeLegacyXfrpCode(t *testing.T) {
	info := ShareInfo{
		Addr: "frps.example.com",
		Port: 7000,
		User: "alice-3f9a2c1b",
		Key:  RandomSecret(),
		Dests: []ShareDestInfo{
			{Name: "stcp_127.0.0.1:3389", XName: "xtcp_127.0.0.1:3389"},
		},
	}
	code := strings.Replace(info.Encode(), "easyxtcp1.", "xfrp1.", 1)
	if _, err := Decode(code); err != nil {
		t.Fatalf("legacy xfrp code should remain readable: %v", err)
	}
}

func TestDisplayStripsPrefix(t *testing.T) {
	for name, want := range map[string]string{
		"stcp_127.0.0.1:3389": "127.0.0.1:3389",
		"xtcp_10.0.0.1:22":    "10.0.0.1:22",
		"stcp_stcp_foo:22":    "stcp_foo:22", // strips exactly one prefix
		"bare":                "bare",        // no prefix: as-is
	} {
		if got := (ShareDestInfo{Name: name}).Display(); got != want {
			t.Fatalf("Display(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "xxx", "easyxtcp1.!!!!", "easyxtcp1.e30="} {
		if _, err := Decode(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
	// 缺 user/key/目标名的旧结构不再接受
	for _, oldJSON := range []string{
		`{"v":4,"addr":"frps.example.com","port":7000,"dests":[{"name":"stcp_x","xname":"xtcp_x"}]}`,
		`{"v":4,"addr":"frps.example.com","port":7000,"user":"alice","key":"k","dests":[{"name":"","xname":""}]}`,
		`{"v":4,"addr":"frps.example.com","port":7000,"user":"alice","key":"k","dests":[]}`,
	} {
		code := "easyxtcp1." + base64.RawURLEncoding.EncodeToString([]byte(oldJSON))
		if _, err := Decode(code); err == nil {
			t.Fatalf("code without user/key/dest names should be rejected: %s", oldJSON)
		}
	}
	// 旧版结构不再接受
	legacy := ShareInfo{V: 1, Addr: "frps.example.com", Port: 7000}
	if _, err := Decode(legacy.Encode()); err == nil {
		t.Fatal("legacy single-dest code should be rejected")
	}
}

func TestProxyPairForTargetNames(t *testing.T) {
	s, x := ProxyPairFor("127.0.0.1:3389")
	if s != "stcp_127.0.0.1:3389" || x != "xtcp_127.0.0.1:3389" {
		t.Fatalf("names should be prefix + target: got %q %q", s, x)
	}
	s2, x2 := ProxyPairFor("127.0.0.1:3389")
	if s != s2 || x != x2 {
		t.Fatal("same target should give same names")
	}
	s3, _ := ProxyPairFor("127.0.0.1:3390")
	if s3 == s {
		t.Fatal("different targets should give different names")
	}
}
