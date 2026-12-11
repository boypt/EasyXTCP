package config

import (
	"fmt"
	"strings"

	"github.com/BurntSushi/toml"
)

// FrpcEntry is one proxy or visitor table in a user-provided frpc config.
type FrpcEntry struct {
	Role    string
	Name    string
	Type    string
	Summary string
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

	// Keep the table useful across proxy types while deliberately omitting
	// credentials such as secretKey, token and passwords.
	keys := []string{
		"localIP", "localPort", "remotePort", "customDomains", "subdomain",
		"serverName", "serverUser", "bindAddr", "bindPort",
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
