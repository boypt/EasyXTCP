package frpc

import (
	"strings"
	"testing"
)

const sampleDiscover = `STUN server: stun.example.net:3478
Your NAT type is: EasyNAT
Behavior is: BehaviorNoChange
External address is: [203.0.113.10:40000 203.0.113.10:40000]
Local address is: 0.0.0.0:40000
Public Network: false
`

func TestParseDiscoverOutput(t *testing.T) {
	info, err := ParseDiscoverOutput(sampleDiscover)
	if err != nil {
		t.Fatal(err)
	}
	if info.Type != "EasyNAT" || info.Behavior != "BehaviorNoChange" || info.Public {
		t.Fatalf("parse mismatch: %+v", info)
	}
	if _, err := ParseDiscoverOutput("discover error: wait response from stun server timeout\n"); err == nil {
		t.Fatal("timeout output should fail parsing")
	}
	pub, err := ParseDiscoverOutput(strings.Replace(sampleDiscover, "Public Network: false", "Public Network: true", 1))
	if err != nil || !pub.Public {
		t.Fatalf("public network should parse: %+v %v", pub, err)
	}
}

func TestSuitableForP2P(t *testing.T) {
	cases := []struct {
		info NATInfo
		want bool
	}{
		{NATInfo{Type: "EasyNAT", Behavior: "BehaviorNoChange"}, true},
		{NATInfo{Type: "HardNAT", Behavior: "BehaviorPortChanged"}, false},
		{NATInfo{Type: "HardNAT", Behavior: "BehaviorIPChanged"}, false},
		{NATInfo{Type: "HardNAT", Behavior: "BehaviorBothChanged"}, false},
		{NATInfo{Type: "EasyNAT", Behavior: "BehaviorNoChange", Public: true}, true},
	}
	for _, c := range cases {
		if got := SuitableForP2P(c.info); got != c.want {
			t.Fatalf("%+v should be %v", c.info, c.want)
		}
	}
}
