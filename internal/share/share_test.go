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
	// V5 drops the frps origin: Addr/Port come back empty.
	in.Addr, in.Port = "", 0
	in.V, out.V = 5, 5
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

func TestDecodeLegacyV4Code(t *testing.T) {
	// A genuine V4 code (embedded frps origin, named dests) under the pre-V5 prefix.
	v4 := `{"v":4,"addr":"frps.example.com","port":7000,"user":"alice-3f9a2c1b","key":"k","dests":[{"name":"stcp_127.0.0.1:3389","xname":"xtcp_127.0.0.1:3389"}]}`
	code := "easyxtcp1." + base64.RawURLEncoding.EncodeToString([]byte(v4))
	out, err := Decode(code)
	if err != nil {
		t.Fatalf("legacy V4 code should remain readable: %v", err)
	}
	if out.V != 4 || out.Addr != "frps.example.com" || out.Port != 7000 || out.Dests[0].Display() != "127.0.0.1:3389" {
		t.Fatalf("unexpected V4 decode: %+v", out)
	}
}

func TestDecodeV5WireFormat(t *testing.T) {
	// V5 on the wire: short fields, [mask, target] dests, no frps origin.
	v5 := `{"v":5,"u":"alice-3f9a2c1b","k":"secret","d":[[3,"127.0.0.1:3389"],[1,"192.168.1.10:22"],[2,"10.0.0.1:3306"]]}`
	code := "easyxtcp5." + base64.RawURLEncoding.EncodeToString([]byte(v5))
	out, err := Decode(code)
	if err != nil {
		t.Fatal(err)
	}
	want := []ShareDestInfo{
		{Name: "stcp_127.0.0.1:3389", XName: "xtcp_127.0.0.1:3389"},
		{Name: "stcp_192.168.1.10:22"},
		{XName: "xtcp_10.0.0.1:3306"},
	}
	if out.V != 5 || out.Addr != "" || out.Port != 0 || !reflect.DeepEqual(out.Dests, want) {
		t.Fatalf("unexpected V5 decode: %+v", out)
	}
	// Encoding produces the same compact shape (no addr/port keys at all).
	enc := ShareInfo{Addr: "frps.example.com", Port: 7000, User: "alice-3f9a2c1b", Key: "secret", Dests: want}.Encode()
	if !strings.HasPrefix(enc, "easyxtcp5.") {
		t.Fatalf("V5 code should carry the easyxtcp5. prefix: %s", enc)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(enc, "easyxtcp5."))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "addr") || strings.Contains(string(raw), "frps.example.com") {
		t.Fatalf("V5 code must not embed the frps origin: %s", raw)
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
	// 旧版结构不再接受: unsupported version on the wire.
	v1 := `{"v":1,"addr":"frps.example.com","port":7000}`
	badCode := "easyxtcp1." + base64.RawURLEncoding.EncodeToString([]byte(v1))
	if _, err := Decode(badCode); err == nil {
		t.Fatal("legacy single-dest code should be rejected")
	}
	// V5: invalid protocol masks and empty targets are rejected.
	for _, badV5 := range []string{
		`{"v":5,"u":"alice","k":"k","d":[[0,"127.0.0.1:3389"]]}`,
		`{"v":5,"u":"alice","k":"k","d":[[4,"127.0.0.1:3389"]]}`,
		`{"v":5,"u":"alice","k":"k","d":[[3,""]]}`,
		`{"v":5,"u":"","k":"k","d":[[3,"127.0.0.1:3389"]]}`,
		`{"v":5,"u":"alice","k":"k","d":[]}`,
	} {
		code := "easyxtcp1." + base64.RawURLEncoding.EncodeToString([]byte(badV5))
		if _, err := Decode(code); err == nil {
			t.Fatalf("invalid V5 code should be rejected: %s", badV5)
		}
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
