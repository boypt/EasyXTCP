package config

import (
	"strings"
	"testing"
)

func TestTomlGeneration(t *testing.T) {
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, Token: "tok", TLSEnable: true}
	web := WebUI{Port: 7400, User: "admin", Password: "pw"}
	stcp := FrpcTomlSTCP(srv, "stcp_x", "key123", "127.0.0.1", 3389, web)
	for _, want := range []string{`type = "stcp"`, `name = "stcp_x"`, "localPort = 3389", "port = 7400", `auth.token = "tok"`} {
		if !strings.Contains(stcp, want) {
			t.Fatalf("stcp toml missing %q:\n%s", want, stcp)
		}
	}
	vis := FrpcTomlVisitor(srv, "stcp_x_visitor", "stcp_x", "key123", "127.0.0.1", 6000, web)
	for _, want := range []string{`[[visitors]]`, `serverName = "stcp_x"`, "bindPort = 6000"} {
		if !strings.Contains(vis, want) {
			t.Fatalf("visitor toml missing %q:\n%s", want, vis)
		}
	}
	// transport 透传：server.toml 的 transport.tls.enable 优先，不再重复写默认值
	srv2 := srv
	srv2.Extra = []string{`transport.tls.enable = true`, `transport.tls.serverName = "a.com"`}
	out := FrpcTomlSTCP(srv2, "n", "k", "127.0.0.1", 1, web)
	if strings.Count(out, "transport.tls.enable") != 1 || !strings.Contains(out, `transport.tls.serverName = "a.com"`) {
		t.Fatalf("extra passthrough failed:\n%s", out)
	}
}

func TestTomlDualShareVisit(t *testing.T) {
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, TLSEnable: true}
	web := WebUI{Port: 7400, User: "admin", Password: "pw"}
	dual := FrpcTomlShareDual(srv, "stcp_abcd", "xtcp_abcd", "key123", "127.0.0.1", 3389, web)
	for _, want := range []string{`name = "stcp_abcd"`, `type = "stcp"`, `name = "xtcp_abcd"`, `type = "xtcp"`} {
		if !strings.Contains(dual, want) {
			t.Fatalf("dual share toml missing %q:\n%s", want, dual)
		}
	}
	// 同一组共用密钥与目标
	if strings.Count(dual, `secretKey = "key123"`) != 2 || strings.Count(dual, "localPort = 3389") != 2 {
		t.Fatalf("dual share should reuse key/target twice:\n%s", dual)
	}
	vis := FrpcTomlVisitDual(srv, "stcp_abcd_visitor", "xtcp_abcd_visitor", "stcp_abcd", "xtcp_abcd", "key123", "127.0.0.1", 6000, "127.0.0.1", 6001, web)
	for _, want := range []string{`name = "stcp_abcd_visitor"`, `type = "stcp"`, `serverName = "stcp_abcd"`, "bindPort = 6000",
		`name = "xtcp_abcd_visitor"`, `type = "xtcp"`, `serverName = "xtcp_abcd"`, "bindPort = 6001"} {
		if !strings.Contains(vis, want) {
			t.Fatalf("dual visit toml missing %q:\n%s", want, vis)
		}
	}
	// 兼容：xtcp 为空时只生成 STCP
	single := FrpcTomlShareDual(srv, "stcp_x", "", "k", "127.0.0.1", 1, web)
	if strings.Contains(single, `"xtcp"`) || strings.Count(single, "[[proxies]]") != 1 {
		t.Fatalf("empty xtcp should yield single stcp proxy:\n%s", single)
	}
	// natHoleStunServer 透传
	srv3 := srv
	srv3.NatHoleStunServer = "stun.example.com:3478"
	out := FrpcTomlShareDual(srv3, "a", "b", "k", "127.0.0.1", 1, web)
	if !strings.Contains(out, `natHoleStunServer = "stun.example.com:3478"`) {
		t.Fatalf("natHoleStunServer passthrough failed:\n%s", out)
	}
}

func TestTomlVisitMulti(t *testing.T) {
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, TLSEnable: true}
	web := WebUI{Port: 7401, User: "admin", Password: "pw"}
	entries := []VisitEntry{
		{StcpVisitor: "stcp_aa_visitor", XtcpVisitor: "xtcp_aa_visitor", StcpServer: "stcp_aa", XtcpServer: "xtcp_aa",
			SecretKey: "k1", BindAddr: "127.0.0.1", StcpPort: 6000, XtcpAddr: "127.0.0.1", XtcpPort: 6001},
		{StcpVisitor: "stcp_bb_visitor", StcpServer: "stcp_bb",
			SecretKey: "k2", BindAddr: "127.0.0.1", StcpPort: 6002},
	}
	out := FrpcTomlVisitMulti(srv, entries, web)
	if strings.Count(out, "[[visitors]]") != 3 {
		t.Fatalf("two entries (one dual + one stcp-only) should yield 3 visitors:\n%s", out)
	}
	for _, want := range []string{`name = "stcp_aa_visitor"`, `name = "xtcp_aa_visitor"`, "bindPort = 6000", "bindPort = 6001",
		`name = "stcp_bb_visitor"`, "bindPort = 6002", `secretKey = "k2"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("multi visit toml missing %q:\n%s", want, out)
		}
	}
}

func TestTomlShareMulti(t *testing.T) {
	srv := ServerConf{Name: "t", ServerAddr: "1.2.3.4", ServerPort: 7000, TLSEnable: true}
	web := WebUI{Port: 7400, User: "admin", Password: "pw"}
	dests := []ShareDest{
		{StcpName: "stcp_aa", XtcpName: "xtcp_aa", SecretKey: "k1", LocalIP: "127.0.0.1", LocalPort: 3389},
		{StcpName: "stcp_bb", XtcpName: "xtcp_bb", SecretKey: "k2", LocalIP: "127.0.0.1", LocalPort: 22},
	}
	out := FrpcTomlShareMulti(srv, dests, web)
	if strings.Count(out, "[[proxies]]") != 4 {
		t.Fatalf("two dests should yield 4 proxies:\n%s", out)
	}
	for _, want := range []string{`name = "stcp_aa"`, `name = "xtcp_aa"`, "localPort = 3389",
		`name = "stcp_bb"`, `name = "xtcp_bb"`, "localPort = 22", `secretKey = "k1"`, `secretKey = "k2"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("multi share toml missing %q:\n%s", want, out)
		}
	}
}
