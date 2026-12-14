package main

import (
	"bytes"
	"fmt"
	"net"
	"strings"
	"testing"

	"easyxtcp/internal/i18n"
)

func init() {
	i18n.SetEnglish(false)
}

func TestWriteUsageShowsVersion(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)
	var out bytes.Buffer
	writeUsage(&out)
	if !strings.Contains(out.String(), "EasyXTCP v"+version) {
		t.Fatalf("usage should include version %q: %s", version, out.String())
	}
}

func TestGuiConfigPath(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{args: []string{"config.toml"}, want: "config.toml"},
		{args: []string{"CONFIG.TOML"}, want: "CONFIG.TOML"},
		{args: []string{"not-a-config.txt"}, want: ""},
		{args: []string{"--help"}, want: ""},
		{args: nil, want: ""},
	} {
		if got := guiConfigPath(tc.args); got != tc.want {
			t.Errorf("guiConfigPath(%q) = %q, want %q", tc.args, got, tc.want)
		}
	}
	if !isTomlConfigPath(`C:\configs\frpc.toml`) {
		t.Fatal("expected Windows TOML path to be recognized")
	}
}

func TestFreeWebPortReturnsBindablePort(t *testing.T) {
	port := freeWebPort()
	if port <= 0 || port > 65535 {
		t.Fatalf("freeWebPort out of range: %d", port)
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Skipf("returned port %d already taken again: %v", port, err)
	}
	ln.Close()
}

func TestSummarizeStatusEnglish(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)
	raw := `{"stcp":[{"name":"stcp_a","type":"stcp","status":"running","err":""}]}`
	if got := summarizeStatus(raw); got != "stcp_a: running" {
		t.Fatalf("en status: %q", got)
	}
}

func TestResolveVisitListen(t *testing.T) {
	// Global --listen applies when --bind/--p2p-bind are untouched.
	bh, bp, ph, pp, err := resolveVisitListen("0.0.0.0", "127.0.0.1:6000", "", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if bh != "0.0.0.0" || bp != 6000 || ph != "0.0.0.0" || pp != 6001 {
		t.Fatalf("listen should apply globally: %s:%d / %s:%d", bh, bp, ph, pp)
	}
	// Explicit --bind host wins over --listen.
	bh, _, ph, _, err = resolveVisitListen("0.0.0.0", "192.168.1.5:7000", "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if bh != "192.168.1.5" || ph != "192.168.1.5" {
		t.Fatalf("explicit bind should win: %s / %s", bh, ph)
	}
	// Explicit --p2p-bind host wins for XTCP only.
	_, _, ph, pp, err = resolveVisitListen("0.0.0.0", "127.0.0.1:6000", "192.168.1.5:6001", false, true)
	if err != nil {
		t.Fatal(err)
	}
	if ph != "192.168.1.5" || pp != 6001 {
		t.Fatalf("explicit p2p-bind should win: %s:%d", ph, pp)
	}
	// Bad listen IP fails.
	if _, _, _, _, err := resolveVisitListen("nope", "127.0.0.1:6000", "", false, false); err == nil {
		t.Fatal("expected error for bad listen IP")
	}
	// Bad bind port fails.
	if _, _, _, _, err := resolveVisitListen("127.0.0.1", "127.0.0.1:0", "", true, false); err == nil {
		t.Fatal("expected error for bad bind port")
	}
}

func TestParseTargetList(t *testing.T) {
	got, err := parseTargetList("127.0.0.1:3389, 192.168.1.10:22")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].String() != "127.0.0.1:3389" || got[1].String() != "192.168.1.10:22" {
		t.Fatalf("parse mismatch: %+v", got)
	}
	// 去重去空
	got, err = parseTargetList(" 127.0.0.1:3389 ,,127.0.0.1:3389,")
	if err != nil || len(got) != 1 {
		t.Fatalf("should dedupe/skip empty: %+v err=%v", got, err)
	}
	for _, bad := range []string{"", "  , ", "noport", "127.0.0.1:0", "127.0.0.1:99999", "127.0.0.1:abc", ":3389"} {
		if _, err := parseTargetList(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestSummarizeStatus(t *testing.T) {
	// /api/status JSON 提炼为“名称: 运行态”逐条
	raw := `{"stcp":[{"name":"stcp_aa","type":"stcp","status":"running","err":"","local_addr":"127.0.0.1:3389"}],"xtcp":[{"name":"xtcp_aa","type":"xtcp","status":"running","err":""}]}`
	got := summarizeStatus(raw)
	for _, want := range []string{"stcp_aa: running", "xtcp_aa: running"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "local_addr") {
		t.Fatalf("should drop verbose fields: %q", got)
	}
	// 带错误时展示错误
	rawErr := `{"stcp":[{"name":"stcp_x","status":"error","err":"login failed"}]}`
	if got := summarizeStatus(rawErr); !strings.Contains(got, "stcp_x: error（login failed）") {
		t.Fatalf("should show err: %q", got)
	}
	// 非 JSON（控制端三合一文本）原样展示
	plain := `STCP "a_visitor" 运行中`
	if got := summarizeStatus(plain); got != plain {
		t.Fatalf("plain text should pass through: %q", got)
	}
}
