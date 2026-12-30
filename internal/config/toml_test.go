package config

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// Strings needing TOML escapes (quote, backslash, newline, control chars)
// must survive generation: Go %q would emit illegal \x escapes, the TOML
// encoder emits \uXXXX/\n that frpc (and our own parser) can read back.
func TestTomlGenerationSpecialChars(t *testing.T) {
	token := "a\"b\\c\nd\te\x01f"
	secret := "s\"e\\c\tr\x01et"
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, Token: token, TLSEnable: true}
	web := WebUI{Port: 7400, User: "admin", Password: "pw"}
	out := FrpcTomlProxyMulti(srv, "alice", []ProxyDest{
		{StcpName: "stcp_x", XtcpName: "xtcp_x", SecretKey: secret, LocalIP: "127.0.0.1", LocalPort: 3389},
	}, web)
	var cfg struct {
		Auth struct {
			Token string `toml:"token"`
		} `toml:"auth"`
		Proxies []struct {
			SecretKey string `toml:"secretKey"`
		} `toml:"proxies"`
	}
	if _, err := toml.Decode(out, &cfg); err != nil {
		t.Fatalf("generated toml does not re-parse: %v\n%s", err, out)
	}
	if cfg.Auth.Token != token {
		t.Fatalf("auth.token mismatch: %q", cfg.Auth.Token)
	}
	if len(cfg.Proxies) != 2 || cfg.Proxies[0].SecretKey != secret || cfg.Proxies[1].SecretKey != secret {
		t.Fatalf("secretKey mismatch: %+v", cfg.Proxies)
	}
}

func TestTomlGeneration(t *testing.T) {
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, Token: "tok", TLSEnable: true}
	web := WebUI{Port: 7400, User: "admin", Password: "pw"}
	proxy := FrpcTomlProxyMulti(srv, "alice", []ProxyDest{
		{StcpName: "stcp_x", XtcpName: "xtcp_x", SecretKey: "key123", LocalIP: "127.0.0.1", LocalPort: 3389},
	}, web)
	for _, want := range []string{`user = "alice"`, `type = "stcp"`, `type = "xtcp"`, `name = "stcp_x"`, "localPort = 3389", "port = 7400", `auth.token = "tok"`, `log.disablePrintColor = true`, `loginFailExit = false`} {
		if !strings.Contains(proxy, want) {
			t.Fatalf("proxy toml missing %q:\n%s", want, proxy)
		}
	}
	vis := FrpcTomlVisitMulti(srv, "alice", []VisitEntry{
		{StcpVisitor: "stcp_x_visitor", XtcpVisitor: "xtcp_x_visitor", StcpServer: "stcp_x", XtcpServer: "xtcp_x",
			SecretKey: "key123", BindAddr: "127.0.0.1", StcpPort: 6000, XtcpAddr: "127.0.0.1", XtcpPort: 6001},
	}, web)
	for _, want := range []string{`user = "alice"`, `[[visitors]]`, `serverName = "stcp_x"`, `serverName = "xtcp_x"`, "bindPort = 6000", "bindPort = 6001"} {
		if !strings.Contains(vis, want) {
			t.Fatalf("visitor toml missing %q:\n%s", want, vis)
		}
	}
	// transport 透传：server.toml 的 transport.tls.enable 优先，不再重复写默认值
	srv2 := srv
	srv2.Extra = []string{`transport.tls.enable = true`, `transport.tls.serverName = "a.com"`}
	out := FrpcTomlProxyMulti(srv2, "alice", []ProxyDest{
		{StcpName: "n", XtcpName: "m", SecretKey: "k", LocalIP: "127.0.0.1", LocalPort: 1},
	}, web)
	if strings.Count(out, "transport.tls.enable") != 1 || !strings.Contains(out, `transport.tls.serverName = "a.com"`) {
		t.Fatalf("extra passthrough failed:\n%s", out)
	}
	// natHoleStunServer 透传
	srv3 := srv
	srv3.NatHoleStunServer = "stun.example.com:3478"
	out3 := FrpcTomlProxyMulti(srv3, "alice", []ProxyDest{
		{StcpName: "a", XtcpName: "b", SecretKey: "k", LocalIP: "127.0.0.1", LocalPort: 1},
	}, web)
	if !strings.Contains(out3, `natHoleStunServer = "stun.example.com:3478"`) {
		t.Fatalf("natHoleStunServer passthrough failed:\n%s", out3)
	}
}

func TestTomlProxyMulti(t *testing.T) {
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, TLSEnable: true}
	web := WebUI{Port: 7400, User: "admin", Password: "pw"}
	dests := []ProxyDest{
		{StcpName: "stcp_aa", XtcpName: "xtcp_aa", SecretKey: "k1", LocalIP: "127.0.0.1", LocalPort: 3389},
		{StcpName: "stcp_bb", XtcpName: "xtcp_bb", SecretKey: "k1", LocalIP: "127.0.0.1", LocalPort: 22},
	}
	out := FrpcTomlProxyMulti(srv, "alice", dests, web)
	if strings.Count(out, "[[proxies]]") != 4 {
		t.Fatalf("two dests should yield 4 proxies:\n%s", out)
	}
	for _, want := range []string{`name = "stcp_aa"`, `name = "xtcp_aa"`, "localPort = 3389",
		`name = "stcp_bb"`, `name = "xtcp_bb"`, "localPort = 22", `secretKey = "k1"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("multi proxy toml missing %q:\n%s", want, out)
		}
	}
	// 同一分享码内密钥相同：k2 不应出现
	if strings.Contains(out, `secretKey = "k2"`) {
		t.Fatalf("shared key should be identical across dests:\n%s", out)
	}
	// 主机代理放行任意用户（密钥才是凭证），跨用户同机才能成立
	if strings.Count(out, `allowUsers = ["*"]`) != 4 {
		t.Fatalf("every proxy should allow all users:\n%s", out)
	}
}

func TestTomlProxyMultiStcpOnly(t *testing.T) {
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, TLSEnable: true}
	web := WebUI{Port: 7400, User: "admin", Password: "pw"}
	out := FrpcTomlProxyMulti(srv, "alice", []ProxyDest{
		{StcpName: "stcp_aa", XtcpName: "xtcp_aa", SecretKey: "k1", LocalIP: "127.0.0.1", LocalPort: 3389},
		{StcpName: "stcp_bb", XtcpName: "", SecretKey: "k1", LocalIP: "127.0.0.1", LocalPort: 22},
	}, web)
	if strings.Count(out, "[[proxies]]") != 3 {
		t.Fatalf("xtcp-empty dest should yield single proxy:\n%s", out)
	}
}

func TestTomlProxyMultiXtcpOnly(t *testing.T) {
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, TLSEnable: true}
	web := WebUI{Port: 7400, User: "admin", Password: "pw"}
	out := FrpcTomlProxyMulti(srv, "alice", []ProxyDest{
		{StcpName: "stcp_aa", XtcpName: "xtcp_aa", SecretKey: "k1", LocalIP: "127.0.0.1", LocalPort: 3389},
		{StcpName: "", XtcpName: "xtcp_bb", SecretKey: "k1", LocalIP: "127.0.0.1", LocalPort: 22},
	}, web)
	if strings.Count(out, "[[proxies]]") != 3 {
		t.Fatalf("dual + xtcp-only dests should yield 3 proxies:\n%s", out)
	}
	if strings.Contains(out, `name = ""`) || !strings.Contains(out, `name = "xtcp_bb"`) {
		t.Fatalf("xtcp-only toml wrong:\n%s", out)
	}
}

func TestTomlVisitMultiXtcpOnly(t *testing.T) {
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, TLSEnable: true}
	web := WebUI{Port: 7401, User: "admin", Password: "pw"}
	out := FrpcTomlVisitMulti(srv, "alice", []VisitEntry{
		{XtcpVisitor: "xtcp_aa_visitor", XtcpServer: "xtcp_aa", ServerUser: "bob", SecretKey: "k1",
			XtcpAddr: "127.0.0.1", XtcpPort: 6001},
	}, web)
	if strings.Count(out, "[[visitors]]") != 1 || strings.Contains(out, `"stcp"`) {
		t.Fatalf("xtcp-empty-stcp entry should yield single xtcp visitor:\n%s", out)
	}
	if !strings.Contains(out, `bindPort = 6001`) {
		t.Fatalf("xtcp-only visitor bind missing:\n%s", out)
	}
}

func TestTomlVisitMultiStcpOnly(t *testing.T) {
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, TLSEnable: true}
	web := WebUI{Port: 7401, User: "admin", Password: "pw"}
	out := FrpcTomlVisitMulti(srv, "alice", []VisitEntry{
		{StcpVisitor: "stcp_aa_visitor", StcpServer: "stcp_aa", ServerUser: "bob", SecretKey: "k1",
			BindAddr: "127.0.0.1", StcpPort: 6000},
	}, web)
	if strings.Count(out, "[[visitors]]") != 1 || strings.Contains(out, `"xtcp"`) {
		t.Fatalf("xtcp-empty entry should yield single stcp visitor:\n%s", out)
	}
	if !strings.Contains(out, `serverUser = "bob"`) {
		t.Fatalf("visitor should carry explicit serverUser:\n%s", out)
	}
}

func TestTomlVisitMulti(t *testing.T) {
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, TLSEnable: true}
	web := WebUI{Port: 7401, User: "admin", Password: "pw"}
	entries := []VisitEntry{
		{StcpVisitor: "stcp_aa_visitor", XtcpVisitor: "xtcp_aa_visitor", StcpServer: "stcp_aa", XtcpServer: "xtcp_aa", ServerUser: "bob",
			SecretKey: "k1", BindAddr: "127.0.0.1", StcpPort: 6000, XtcpAddr: "127.0.0.1", XtcpPort: 6001},
		{StcpVisitor: "stcp_bb_visitor", XtcpVisitor: "xtcp_bb_visitor", StcpServer: "stcp_bb", XtcpServer: "xtcp_bb", ServerUser: "bob",
			SecretKey: "k1", BindAddr: "127.0.0.1", StcpPort: 6002, XtcpAddr: "127.0.0.1", XtcpPort: 6003},
	}
	out := FrpcTomlVisitMulti(srv, "alice", entries, web)
	if strings.Count(out, "[[visitors]]") != 4 {
		t.Fatalf("two entries should yield 4 visitors:\n%s", out)
	}
	for _, want := range []string{`user = "alice"`, `serverUser = "bob"`, `name = "stcp_aa_visitor"`, `name = "xtcp_aa_visitor"`, "bindPort = 6000", "bindPort = 6001",
		`name = "stcp_bb_visitor"`, `name = "xtcp_bb_visitor"`, "bindPort = 6002", "bindPort = 6003", `secretKey = "k1"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("multi visit toml missing %q:\n%s", want, out)
		}
	}
}

func TestTomlMerged(t *testing.T) {
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, TLSEnable: true}
	web := WebUI{Port: 7400, User: "admin", Password: "pw"}
	out := FrpcToml(srv, "alice",
		[]ProxyDest{{StcpName: "stcp_127.0.0.1:3389", XtcpName: "xtcp_127.0.0.1:3389", SecretKey: "k1", LocalIP: "127.0.0.1", LocalPort: 3389}},
		[]VisitEntry{{StcpVisitor: "stcp_bb_visitor", StcpServer: "stcp_bb", ServerUser: "bob",
			SecretKey: "k2", BindAddr: "127.0.0.1", StcpPort: 6000}},
		web)
	if strings.Count(out, `user = "alice"`) != 1 {
		t.Fatalf("merged toml should carry one top-level user:\n%s", out)
	}
	for _, want := range []string{`[[proxies]]`, `name = "stcp_127.0.0.1:3389"`, `allowUsers = ["*"]`,
		`[[visitors]]`, `name = "stcp_bb_visitor"`, `serverUser = "bob"`, `bindPort = 6000`} {
		if !strings.Contains(out, want) {
			t.Fatalf("merged toml missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "[webServer]") != 1 {
		t.Fatalf("merged toml should carry one webServer:\n%s", out)
	}
}
