package share

import (
	"reflect"
	"testing"
)

func TestEncodeDecodeRoundtrip(t *testing.T) {
	in := ShareInfo{Addr: "frps.example.com", Port: 7000, Dests: []ShareDestInfo{
		{Name: "stcp_aaaa1111", XName: "xtcp_aaaa1111", Key: RandomSecret()},
		{Name: "stcp_bbbb2222", XName: "xtcp_bbbb2222", Key: RandomSecret()},
	}}
	code := in.Encode()
	out, err := Decode(code)
	if err != nil {
		t.Fatal(err)
	}
	in.V, out.V = 3, 3
	if !reflect.DeepEqual(out, in) {
		t.Fatalf("roundtrip mismatch: %+v vs %+v", out, in)
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "xxx", "xfrp1.!!!!", "xfrp1.e30="} {
		if _, err := Decode(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
	// 旧版单目的地结构不再接受
	legacy := ShareInfo{V: 1, Addr: "frps.example.com", Port: 7000}
	if _, err := Decode(legacy.Encode()); err == nil {
		t.Fatal("legacy single-dest code should be rejected")
	}
}

func TestProxyPairSharesSuffix(t *testing.T) {
	s, x := RandomProxyPair()
	if len(s) < 6 || len(x) < 6 {
		t.Fatalf("pair too short: %q %q", s, x)
	}
	// 同后缀：去掉前缀后相等
	if s[len("stcp_"):] != x[len("xtcp_"):] {
		t.Fatalf("pair should share suffix: %q %q", s, x)
	}
}
