package main

import "testing"

func TestParseTargetList(t *testing.T) {
	got, err := parseTargetList("127.0.0.1:3389, 192.168.1.10:22")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].String() != "127.0.0.1:3389" || got[1].String() != "192.168.1.10:22" {
		t.Fatalf("parse mismatch: %+v", got)
	}
	// 去重去空
	got, err = parseTargetList(" 127.0.0.1:3389 ,,127.0.0.1:3389,")
	if err != nil || len(got) != 1 {
		t.Fatalf("should dedupe/skip empty: %+v err=%v", got, err)
	}
	for _, bad := range []string{"", "  , ", "noport", "127.0.0.1:0", "127.0.0.1:99999", "127.0.0.1:abc", ":3389"} {
		if _, err := parseTargetList(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}
