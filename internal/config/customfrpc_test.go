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
	if got := entries[0]; got.Role != "Proxy" || got.Name != "web" || got.Type != "tcp" ||
		!strings.Contains(got.Summary, "localPort=8080") || !strings.Contains(got.Summary, "remotePort=18080") {
		t.Fatalf("unexpected proxy entry: %#v", got)
	}
	if strings.Contains(entries[0].Summary, "do-not-show") {
		t.Fatal("proxy summary exposed secretKey")
	}
	if got := entries[1]; got.Role != "Proxy" || got.Type != "sudp" ||
		!strings.Contains(got.Summary, "a.example,b.example") {
		t.Fatalf("unexpected sudp entry: %#v", got)
	}
	if got := entries[2]; got.Role != "Visitor" || got.Name != "web_visitor" || got.Type != "stcp" ||
		!strings.Contains(got.Summary, "serverName=web") || !strings.Contains(got.Summary, "bindPort=6000") {
		t.Fatalf("unexpected visitor entry: %#v", got)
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
