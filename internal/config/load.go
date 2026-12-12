package config

import (
	"easyxtcp/internal/i18n"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// LoadServer reads server.toml from the program's current working directory (falling back to the program's own directory).
//
//	serverAddr = "frps.example.com"
//	serverPort = 7000
//	token = "xxx"                        # optional, omit it when there is no auth
//	tlsEnable = true                     # optional; the form below is preferred
//	transport.tls.enable = true          # transport.* is passed through into frpc.toml
//	transport.tls.serverName = "xxx.com"
//	transport.wireProtocol = "v2"
//	natHoleStunServer = "stun.xxx:3478"  # optional; used for XTCP hole punching, frp default when unset
func LoadServer() (ServerConf, error) {
	s, _, err := LoadServerWithPath()
	return s, err
}

// serverTomlFile mirrors the known server.toml keys. Everything else is
// generic passthrough (see flattenPassthrough).
type serverTomlFile struct {
	ServerAddr        string `toml:"serverAddr"`
	ServerPort        int    `toml:"serverPort"`
	Token             string `toml:"token"`
	TLSEnable         bool   `toml:"tlsEnable"`
	NatHoleStunServer string `toml:"natHoleStunServer"`
	Auth              struct {
		Token string `toml:"token"`
	} `toml:"auth"`
}

func parseServerToml(raw string) (ServerConf, error) {
	f := serverTomlFile{TLSEnable: true} // TLS enabled by default; an explicit tlsEnable overrides
	if _, err := toml.Decode(raw, &f); err != nil {
		return ServerConf{}, fmt.Errorf(i18n.T("server.toml: failed to parse: %v"), err)
	}
	// Second decode into a map to collect the passthrough keys generically.
	var all map[string]any
	if _, err := toml.Decode(raw, &all); err != nil {
		return ServerConf{}, fmt.Errorf(i18n.T("server.toml: failed to parse: %v"), err)
	}
	for _, k := range []string{"serverAddr", "serverPort", "token", "tlsEnable", "natHoleStunServer"} {
		delete(all, k)
	}
	// auth.token is folded into Token above; other auth.* keys pass through.
	if auth, ok := all["auth"].(map[string]any); ok {
		delete(auth, "token")
	}
	extra, err := flattenPassthrough(all)
	if err != nil {
		return ServerConf{}, fmt.Errorf(i18n.T("server.toml: failed to parse: %v"), err)
	}
	s := ServerConf{
		Name:              "default",
		ServerAddr:        f.ServerAddr,
		ServerPort:        f.ServerPort,
		Token:             f.Token,
		TLSEnable:         f.TLSEnable,
		NatHoleStunServer: f.NatHoleStunServer,
		Extra:             extra,
	}
	if f.Auth.Token != "" {
		s.Token = f.Auth.Token
	}
	if s.ServerAddr == "" {
		return s, errors.New(i18n.T("server.toml: serverAddr is empty, set the frps address"))
	}
	if s.ServerPort < 1 || s.ServerPort > 65535 {
		return s, errors.New(i18n.T("server.toml: serverPort must be 1-65535"))
	}
	return s, nil
}

// flattenPassthrough renders every remaining key as a canonical
// "key = value" line, sorted by dotted key. Values are re-encoded by the
// TOML encoder, not copied verbatim: quoting/spacing is normalized and
// comments and original order are not preserved (frpc only cares about the
// parsed values).
func flattenPassthrough(all map[string]any) ([]string, error) {
	var lines []string
	var walk func(prefix string, m map[string]any) error
	walk = func(prefix string, m map[string]any) error {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			key := k
			if prefix != "" {
				key = prefix + "." + k
			}
			if child, ok := m[k].(map[string]any); ok {
				if err := walk(key, child); err != nil {
					return err
				}
				continue
			}
			enc, err := encodeTomlLeaf(m[k])
			if err != nil {
				return err
			}
			lines = append(lines, key+" = "+enc)
		}
		return nil
	}
	if err := walk("", all); err != nil {
		return nil, err
	}
	return lines, nil
}

// encodeTomlLeaf encodes a single TOML value (without its key) via a
// throwaway single-key map, so strings get proper TOML quoting/escaping.
func encodeTomlLeaf(v any) (string, error) {
	// [[array-of-tables]] decodes to []map[string]any; encode it as an
	// inline-table array so it stays a single dotted line.
	if arr, ok := v.([]map[string]any); ok {
		list := make([]any, len(arr))
		for i := range arr {
			list[i] = arr[i]
		}
		v = list
	}
	b, err := toml.Marshal(map[string]any{"v": v})
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(strings.TrimSpace(string(b)), "v = "), nil
}

// tomlQuote renders s as a TOML basic string for generated configs. Unlike
// Go's %q (which emits \x/\a/\v escapes that are illegal in TOML), the TOML
// encoder escapes control characters as \uXXXX/\n/\t etc., so generated
// output always re-parses.
func tomlQuote(s string) string {
	enc, err := encodeTomlLeaf(s)
	if err != nil {
		return strconv.Quote(s) // unreachable for strings
	}
	return enc
}
