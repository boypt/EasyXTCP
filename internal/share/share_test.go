package share

import "testing"

func TestEncodeDecodeRoundtrip(t *testing.T) {
	in := ShareInfo{V: 1, Addr: "frps.example.com", Port: 7000, Name: RandomProxyName(), Key: RandomSecret()}
	code := in.Encode()
	out, err := Decode(code)
	if err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("roundtrip mismatch: %+v vs %+v", out, in)
	}
	if len(in.Name) < 6 || len(in.Key) != 24 {
		t.Fatalf("random format unexpected: %+v", in)
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "xxx", "xfrp1.!!!!", "xfrp1.e30="} {
		if _, err := Decode(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}
