package main

import (
	"strings"
	"testing"

	"xfrp/internal/i18n"
)

func init() {
	i18n.SetEnglish(false)
}

func TestSummarizeStatusEnglish(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)
	raw := `{"stcp":[{"name":"stcp_a","type":"stcp","status":"running","err":""}]}`
	if got := summarizeStatus(raw); got != "stcp_a: running" {
		t.Fatalf("en status: %q", got)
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
