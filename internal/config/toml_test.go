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
