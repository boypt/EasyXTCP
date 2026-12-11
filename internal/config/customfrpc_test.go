package config

import (
	"strings"
	"testing"
)

func TestParseFrpcEntries(t *testing.T) {
	raw := `
serverAddr = "frps.example"

[[proxies]]
name = "web"
type = "tcp"
localIP = "127.0.0.1"
localPort = 8080
remotePort = 18080
secretKey = "do-not-show"

[[proxies]]
name = "share"
type = "sudp"
localPort = 9000
customDomains = ["a.example", "b.example"]

[[visitors]]
name = "web_visitor"
type = "stcp"
serverName = "web"
serverUser = "alice"
bindAddr = "127.0.0.1"
bindPort = 6000
secretKey = "also-secret"
`
	entries, err := ParseFrpcEntries(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("got %d entries, want 3: %#v", len(entries), entries)
	}
	proxy := entries[0]
	if proxy.Role != "Proxy" || proxy.Name != "web" || proxy.Type != "tcp" ||
		proxy.DestLocal != "127.0.0.1:8080" || !strings.Contains(proxy.Summary, "remotePort=18080") {
		t.Fatalf("unexpected proxy entry: %#v", proxy)
	}
	if strings.Contains(proxy.Summary, "localIP") || strings.Contains(proxy.Summary, "localPort") {
		t.Fatalf("proxy destination fields should be outside Summary: %q", proxy.Summary)
	}
	if strings.Contains(entries[0].Summary, "do-not-show") {
		t.Fatal("proxy summary exposed secretKey")
	}
	if got := entries[1]; got.Role != "Proxy" || got.Type != "sudp" ||
		got.DestLocal != "127.0.0.1:9000" || !strings.Contains(got.Summary, "a.example,b.example") {
		t.Fatalf("unexpected sudp entry: %#v", got)
	}
	visitor := entries[2]
	if visitor.Role != "Visitor" || visitor.Name != "web_visitor" || visitor.Type != "stcp" ||
		visitor.DestLocal != "127.0.0.1:6000" || !strings.Contains(visitor.Summary, "serverName=web") {
		t.Fatalf("unexpected visitor entry: %#v", visitor)
	}
	if strings.Contains(visitor.Summary, "bindAddr") || strings.Contains(visitor.Summary, "bindPort") {
		t.Fatalf("visitor bind fields should be outside Summary: %q", visitor.Summary)
	}
	if strings.Contains(entries[2].Summary, "also-secret") {
		t.Fatal("visitor summary exposed secretKey")
	}
}

func TestParseFrpcEntriesInvalidToml(t *testing.T) {
	if _, err := ParseFrpcEntries("[[proxies]\nname ="); err == nil {
		t.Fatal("expected invalid TOML error")
	}
}
