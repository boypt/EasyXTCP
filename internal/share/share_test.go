package share

import "testing"

func TestEncodeDecodeRoundtrip(t *testing.T) {
	in := ShareInfo{V: 2, Addr: "frps.example.com", Port: 7000, Name: "stcp_abcd1234", XName: "xtcp_abcd1234", Key: RandomSecret()}
	code := in.Encode()
	out, err := Decode(code)
	if err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("roundtrip mismatch: %+v vs %+v", out, in)
	}
	if len(in.Key) != 24 {
		t.Fatalf("random format unexpected: %+v", in)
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

func TestDecodeV1BackwardCompat(t *testing.T) {
	// V1 旧分享码（无 xname）仍可解出，XName 为空即纯 STCP。
	v1 := ShareInfo{V: 1, Addr: "frps.example.com", Port: 7000, Name: RandomProxyName(), Key: RandomSecret()}
	out, err := Decode(v1.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if out.XName != "" {
		t.Fatalf("v1 decode should leave XName empty: %+v", out)
	}
	if out.V != 1 {
		t.Fatalf("v1 version should stay 1: %+v", out)
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "xxx", "xfrp1.!!!!", "xfrp1.e30="} {
		if _, err := Decode(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}
