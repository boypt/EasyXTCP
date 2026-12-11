package config

import (
	"fmt"
	"net"
	"strings"

	"github.com/BurntSushi/toml"
)

// FrpcEntry is one proxy or visitor table in a user-provided frpc config.
type FrpcEntry struct {
	Role      string
	Name      string
	Type      string
	DestLocal string
	Summary   string
}

// ParseFrpcEntries extracts the proxies and visitors without imposing
// EasyXTCP's generated-config schema on a user's frpc config.
func ParseFrpcEntries(raw string) ([]FrpcEntry, error) {
	var cfg struct {
		Proxies  []map[string]interface{} `toml:"proxies"`
		Visitors []map[string]interface{} `toml:"visitors"`
	}
	if _, err := toml.Decode(raw, &cfg); err != nil {
		return nil, err
	}

	entries := make([]FrpcEntry, 0, len(cfg.Proxies)+len(cfg.Visitors))
	for _, proxy := range cfg.Proxies {
		entries = append(entries, frpcEntry("Proxy", proxy))
	}
	for _, visitor := range cfg.Visitors {
		entries = append(entries, frpcEntry("Visitor", visitor))
	}
	return entries, nil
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
