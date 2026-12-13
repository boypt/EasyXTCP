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

func TestParseFrpcEntriesLooseShapes(t *testing.T) {
	// Single-table [proxies] and legacy named sections are not the
	// [[proxies]] shape, but they must still produce display rows.
	raw := `
[common]
serverAddr = "frps.example"
serverPort = 7000
token = "do-not-show"

[ssh]
type = "tcp"
localPort = 22
remotePort = 6000

[proxies]
name = "web"
type = "tcp"
localPort = 8080
`
	entries, err := ParseFrpcEntries(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("got %d entries, want 3: %#v", len(entries), entries)
	}
	// proxies/visitors rows come first, other sections follow in key order.
	if got := entries[0]; got.Role != "Proxy" || got.Name != "web" || got.DestLocal != "127.0.0.1:8080" {
		t.Fatalf("unexpected single-table proxy: %#v", got)
	}
	if got := entries[1]; got.Role != "common" || got.Name != "common" || got.DestLocal != "frps.example:7000" {
		t.Fatalf("unexpected common section: %#v", got)
	}
	if got := entries[2]; got.Role != "ssh" || got.Name != "ssh" || got.Type != "tcp" ||
		got.DestLocal != "127.0.0.1:22" || !strings.Contains(got.Summary, "remotePort=6000") {
		t.Fatalf("unexpected legacy section: %#v", got)
	}
	for _, e := range entries {
		if strings.Contains(e.Summary, "do-not-show") {
			t.Fatalf("entry summary exposed token: %#v", e)
		}
	}
}

func TestParseFrpcEntriesOtherShapes(t *testing.T) {
	// Array tables of any other name, and configs with no sections at all,
	// parse without error (display is best-effort; frpc judges semantics).
	entries, err := ParseFrpcEntries("[[customs]]\nname = \"a\"\ntype = \"tcp\"\nlocalPort = 9000\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Role != "customs" || entries[0].Name != "a" || entries[0].DestLocal != "127.0.0.1:9000" {
		t.Fatalf("unexpected array-table entry: %#v", entries)
	}
	for _, raw := range []string{"", "serverAddr = \"h\"\nserverPort = 7000\n", "proxies = 123\n"} {
		entries, err := ParseFrpcEntries(raw)
		if err != nil {
			t.Fatalf("raw %q: %v", raw, err)
		}
		if len(entries) != 0 {
			t.Fatalf("raw %q: got %d entries, want 0: %#v", raw, len(entries), entries)
		}
	}
}

func TestParseFrpcEntriesInvalidToml(t *testing.T) {
	if _, err := ParseFrpcEntries("[[proxies]\nname ="); err == nil {
		t.Fatal("expected invalid TOML error")
	}
}
