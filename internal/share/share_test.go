package share

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

func TestEncodeDecodeRoundtrip(t *testing.T) {
	in := ShareInfo{Addr: "frps.example.com", Port: 7000, User: "alice", Key: RandomSecret(), Dests: []ShareDestInfo{
		{Name: "stcp_aaaa1111", XName: "xtcp_aaaa1111", Target: "127.0.0.1:3389"},
		{Name: "stcp_bbbb2222", XName: "xtcp_bbbb2222", Target: "192.168.1.10:22"},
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
		t.Fatalf("Display should prefer target: %q", out.Dests[0].Display())
	}
}

func TestDecodeToleratesMissingDisplayFields(t *testing.T) {
	// target 缺失时展示回退代理名。
	oldJSON := `{"v":4,"addr":"frps.example.com","port":7000,"user":"alice","key":"k","dests":[{"name":"stcp_x","xname":"xtcp_x"}]}`
	code := "xfrp1." + base64.RawURLEncoding.EncodeToString([]byte(oldJSON))
	out, err := Decode(code)
	if err != nil {
		t.Fatal(err)
	}
	if out.Dests[0].Display() != "stcp_x" {
		t.Fatalf("Display should fall back to name: %q", out.Dests[0].Display())
	}
	if out.User != "alice" || out.Key != "k" {
		t.Fatalf("user/key should decode: %+v", out)
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "xxx", "xfrp1.!!!!", "xfrp1.e30="} {
		if _, err := Decode(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
	// 缺 user/key 的旧结构不再接受
	for _, oldJSON := range []string{
		`{"v":4,"addr":"frps.example.com","port":7000,"dests":[{"name":"stcp_x","xname":"xtcp_x","key":"k"}]}`,
		`{"v":3,"addr":"frps.example.com","port":7000,"user":"alice","dests":[{"name":"stcp_x","xname":"xtcp_x","key":"k"}]}`,
		`{"v":4,"addr":"frps.example.com","port":7000,"user":"alice","dests":[{"name":"stcp_x"}]}`,
	} {
		code := "xfrp1." + base64.RawURLEncoding.EncodeToString([]byte(oldJSON))
		if _, err := Decode(code); err == nil {
			t.Fatalf("legacy code should be rejected: %s", oldJSON)
		}
	}
	// 旧版单目标结构不再接受
	legacy := ShareInfo{V: 1, Addr: "frps.example.com", Port: 7000}
	if _, err := Decode(legacy.Encode()); err == nil {
		t.Fatal("legacy single-dest code should be rejected")
	}
}

func TestProxyPairForDeterministic(t *testing.T) {
	s1, x1 := ProxyPairFor("192.168.1.5", "127.0.0.1:3389")
	s2, x2 := ProxyPairFor("192.168.1.5", "127.0.0.1:3389")
	if s1 != s2 || x1 != x2 {
		t.Fatalf("same input should give same names: %q %q vs %q %q", s1, x1, s2, x2)
	}
	if s1[len("stcp_"):] != x1[len("xtcp_"):] {
		t.Fatalf("pair should share suffix: %q %q", s1, x1)
	}
	if len(s1) != len("stcp_")+8 {
		t.Fatalf("suffix should be 8 chars: %q", s1)
	}
	for _, c := range s1[len("stcp_"):] {
		if !strings.ContainsRune("0123456789abcdef", c) {
			t.Fatalf("suffix should be lowercase hex: %q", s1)
		}
	}
	s3, _ := ProxyPairFor("192.168.1.5", "127.0.0.1:3390")
	if s3 == s1 {
		t.Fatal("different target should give different names")
	}
	s4, _ := ProxyPairFor("192.168.1.6", "127.0.0.1:3389")
	if s4 == s1 {
		t.Fatal("different local addr should give different names")
	}
	if ip := LocalAddrFor("127.0.0.1", 1); ip == "" {
		t.Fatal("LocalAddrFor should never return empty")
	}
}
