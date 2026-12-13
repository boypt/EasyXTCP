package config

import (
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// FrpcEntry is one top-level table in a user-provided frpc config: a proxy or
// visitor entry, or any other section (legacy per-proxy sections included).
type FrpcEntry struct {
	Role      string
	Name      string
	Type      string
	DestLocal string
	Summary   string
}

// ParseFrpcEntries extracts display rows from a user frpc config without imposing
// EasyXTCP's generated-config schema on it. Only TOML syntax errors fail: shape
// variations — a single [proxies] table instead of [[proxies]], legacy named
// per-proxy sections, unrelated sections — still produce rows (or an empty list)
// with a nil error, so the GUI can show what it recognizes and start frpc with
// the original file untouched; frpc remains the authority on whether the
// config is semantically valid.
func ParseFrpcEntries(raw string) ([]FrpcEntry, error) {
	var top map[string]interface{}
	if _, err := toml.Decode(raw, &top); err != nil {
		return nil, err
	}

	entries := make([]FrpcEntry, 0, len(top))
	for _, proxy := range asTables(top["proxies"]) {
		entries = append(entries, frpcEntry("Proxy", proxy))
	}
	for _, visitor := range asTables(top["visitors"]) {
		entries = append(entries, frpcEntry("Visitor", visitor))
	}
	// Every other top-level table (legacy named sections, array tables of any
	// other name) becomes a row too, in sorted key order for a stable display.
	keys := make([]string, 0, len(top))
	for k := range top {
		if k != "proxies" && k != "visitors" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, table := range asTables(top[k]) {
			entries = append(entries, frpcEntry(k, table))
		}
	}
	return entries, nil
}

// asTables normalizes top-level table shapes to a list of tables: a single
// table is a one-element list, an array of tables keeps its order, and
// anything else (scalars, scalar arrays) yields no rows.
func asTables(v interface{}) []map[string]interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		return []map[string]interface{}{t}
	case []map[string]interface{}:
		return t
	case []interface{}:
		var out []map[string]interface{}
		for _, e := range t {
			if m, ok := e.(map[string]interface{}); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func frpcEntry(role string, values map[string]interface{}) FrpcEntry {
	entry := FrpcEntry{
		Role: role,
		Name: stringValue(values["name"]),
		Type: stringValue(values["type"]),
	}
	switch role {
	case "Proxy":
		entry.DestLocal = hostPort(values, "localIP", "localPort", "127.0.0.1")
	case "Visitor":
		entry.DestLocal = hostPort(values, "bindAddr", "bindPort", "127.0.0.1")
	default:
		// Generic sections have no name of their own in legacy layouts; the
		// section key (e.g. the legacy proxy name) is the display name.
		if entry.Name == "" {
			entry.Name = role
		}
		entry.DestLocal = genericDestLocal(values)
	}

	// Keep the table useful across proxy types while deliberately omitting
	// credentials such as secretKey, token and passwords.
	keys := []string{
		"remotePort", "customDomains", "subdomain",
		"serverName", "serverUser",
		"proxyName", "transport", "locations", "hostHeaderRewrite",
		"useEncryption", "useCompression",
	}
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		if value, ok := values[key]; ok {
			parts = append(parts, fmt.Sprintf("%s=%s", key, stringValue(value)))
		}
	}
	entry.Summary = strings.Join(parts, ", ")
	return entry
}

// genericDestLocal picks the most specific address a generic section carries:
// local target first, then visitor bind, then the server address ([common]).
func genericDestLocal(values map[string]interface{}) string {
	pairs := []struct{ hostKey, portKey, def string }{
		{"localIP", "localPort", "127.0.0.1"},
		{"bindAddr", "bindPort", "127.0.0.1"},
		{"serverAddr", "serverPort", ""},
	}
	for _, p := range pairs {
		host := stringValue(values[p.hostKey])
		port := stringValue(values[p.portKey])
		if host == "" && port == "" {
			continue
		}
		if host == "" {
			host = p.def
		}
		switch {
		case host != "" && port != "":
			return net.JoinHostPort(host, port)
		case host != "":
			return host
		default:
			return port
		}
	}
	return ""
}

func hostPort(values map[string]interface{}, hostKey, portKey, defaultHost string) string {
	host := stringValue(values[hostKey])
	if host == "" {
		host = defaultHost
	}
	port := stringValue(values[portKey])
	switch {
	case host != "" && port != "":
		return net.JoinHostPort(host, port)
	case host != "":
		return host
	default:
		return port
	}
}

func stringValue(value interface{}) string {
	switch v := value.(type) {
	case nil:
		return ""
	case []interface{}:
		items := make([]string, 0, len(v))
		for _, item := range v {
			items = append(items, fmt.Sprint(item))
		}
		return strings.Join(items, ",")
	default:
		return fmt.Sprint(v)
	}
}
