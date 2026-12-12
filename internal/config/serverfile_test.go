package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormatParseRoundtrip(t *testing.T) {
	in := ServerConf{
		ServerAddr: "frps.example.com", ServerPort: 7100, Token: "tok123",
		TLSEnable:         true,
		NatHoleStunServer: "stun.example.com:3478",
		Extra:             []string{`transport.tls.serverName = "frps.example.com"`, `transport.wireProtocol = "v2"`},
	}
	out, err := ParseServerToml(FormatServer(in))
	if err != nil {
		t.Fatalf("roundtrip parse failed: %v\n%s", err, FormatServer(in))
	}
	if out.ServerAddr != in.ServerAddr || out.ServerPort != in.ServerPort || out.Token != in.Token ||
		out.NatHoleStunServer != in.NatHoleStunServer || !EffectiveTLS(out) {
		t.Fatalf("roundtrip mismatch:\nin: %+v\nout: %+v", in, out)
	}
	for _, want := range in.Extra {
		found := false
		for _, got := range out.Extra {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("extra line lost: %q\nout: %+v", want, out)
		}
	}
	// 无 Extra 时 TLSEnable=false 应落盘为 transport.tls.enable=false 并解析回来（有效值）
	in2 := ServerConf{ServerAddr: "x", ServerPort: 1, TLSEnable: false}
	out2, err := ParseServerToml(FormatServer(in2))
	if err != nil {
		t.Fatal(err)
	}
	if EffectiveTLS(out2) {
		t.Fatalf("tlsEnable=false should roundtrip: %+v", out2)
	}
}

// FormatServer must emit valid TOML for values needing escapes, so the
// strict parser can read its own output back unchanged.
func TestFormatServerSpecialCharsRoundtrip(t *testing.T) {
	in := ServerConf{
		ServerAddr:        "frps.example.com",
		ServerPort:        7100,
		Token:             "a\"b\\c\nd\te\x01f\x7f",
		TLSEnable:         true,
		NatHoleStunServer: "stun\\example.com:3478",
	}
	out, err := ParseServerToml(FormatServer(in))
	if err != nil {
		t.Fatalf("roundtrip parse failed: %v\n%s", err, FormatServer(in))
	}
	if out.Token != in.Token || out.NatHoleStunServer != in.NatHoleStunServer || out.ServerAddr != in.ServerAddr {
		t.Fatalf("roundtrip mismatch:\nin: %+v\nout: %+v", in, out)
	}
}

func TestEffectiveApplyTLS(t *testing.T) {
	s := ServerConf{TLSEnable: true, Extra: []string{"transport.tls.enable = false"}}
	if EffectiveTLS(s) {
		t.Fatal("Extra 行应优先于 TLSEnable")
	}
	ApplyTLS(&s, true)
	if !EffectiveTLS(s) || len(s.Extra) != 1 {
		t.Fatalf("ApplyTLS 应改行值而非追加: %+v", s)
	}
	plain := ServerConf{TLSEnable: true}
	ApplyTLS(&plain, false)
	if plain.TLSEnable || len(plain.Extra) != 0 {
		t.Fatalf("无 Extra 行时 ApplyTLS 应记入 TLSEnable: %+v", plain)
	}
}

func TestBlankTemplateNeedsFilling(t *testing.T) {
	// 空白模板解析应因 serverAddr 为空而报错，提示用户填入
	if _, err := ParseServerToml(BlankTemplate()); err == nil {
		t.Fatal("blank template should fail validation until filled")
	} else if !strings.Contains(err.Error(), "serverAddr") {
		t.Fatalf("error should mention serverAddr: %v", err)
	}
	for _, bad := range []string{
		"serverAddr = \"x\"\nserverPort = 0\n",
		"serverAddr = \"x\"\nserverPort = 99999\n",
	} {
		if _, err := ParseServerToml(bad); err == nil {
			t.Fatalf("invalid port should fail: %q", bad)
		}
	}
}

func TestEnsureServerToml(t *testing.T) {
	dir := t.TempDir()
	cwd, _ := os.Getwd()
	defer os.Chdir(cwd)
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	path, created, err := EnsureServerToml()
	if err != nil || !created {
		t.Fatalf("should create blank template: path=%q created=%v err=%v", path, created, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "server.toml")); err != nil {
		t.Fatalf("template file missing: %v", err)
	}
	// 已存在时不再覆盖（写入标记后应返回 created=false）
	if err := os.WriteFile(filepath.Join(dir, "server.toml"), []byte("serverAddr = \"a\"\nserverPort = 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, created, err := EnsureServerToml(); err != nil || created {
		t.Fatalf("existing file must not be overwritten: created=%v err=%v", created, err)
	}
}
