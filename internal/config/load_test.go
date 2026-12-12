package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadServer(t *testing.T) {
	dir := t.TempDir()
	content := "# 注释行\nserverAddr = \"frps.example.com\"\nserverPort = 7000\ntoken = \"abc\" # 行尾注释\ntlsEnable = false\n"
	if err := os.WriteFile(filepath.Join(dir, "server.toml"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	// 解析函数直接测试（LoadServer 读的是 cwd，不在此改 cwd，用 parse 入口覆盖）
	s, err := parseServerToml(content)
	if err != nil {
		t.Fatal(err)
	}
	if s.ServerAddr != "frps.example.com" || s.ServerPort != 7000 || s.Token != "abc" || s.TLSEnable {
		t.Fatalf("parse mismatch: %+v", s)
	}
	if _, err := parseServerToml("serverAddr = \"x\"\n"); err == nil {
		t.Fatal("缺少 serverPort 应报错")
	}
	// transport.* 透传
	s2, err := parseServerToml("serverAddr = \"x\"\nserverPort = 1\ntransport.tls.enable = true\ntransport.tls.serverName = \"a.com\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(s2.Extra) != 2 || s2.Extra[1] != `transport.tls.serverName = "a.com"` {
		t.Fatalf("extra passthrough mismatch: %+v", s2.Extra)
	}
	// 引号内的 # 是值的一部分；数组值透传为一行点号键
	s3, err := parseServerToml("serverAddr = \"x\"\nserverPort = 1\ntoken = \"a#b\"\ntransport.list = [\"a\", \"b\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	if s3.Token != "a#b" {
		t.Fatalf("quoted # should stay in token: %+v", s3)
	}
	// auth.token 折叠进 Token（并覆盖 token）
	s4, err := parseServerToml("serverAddr = \"x\"\nserverPort = 1\ntoken = \"old\"\nauth.token = \"tok2\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if s4.Token != "tok2" || len(s4.Extra) != 0 {
		t.Fatalf("auth.token should fold into Token: %+v", s4)
	}
	foundList := false
	for _, line := range s3.Extra {
		if strings.HasPrefix(line, "transport.list = [") && strings.Contains(line, `"b"`) {
			foundList = true
		}
	}
	if !foundList {
		t.Fatalf("array passthrough mismatch: %+v", s3.Extra)
	}
	// 严格 TOML：重复键、引号端口都应报错（旧手写解析会放行）
	if _, err := parseServerToml("serverAddr = \"x\"\nserverPort = 1\nserverPort = 2\n"); err == nil {
		t.Fatal("duplicate key should fail")
	}
	if _, err := parseServerToml("serverAddr = \"x\"\nserverPort = \"7000\"\n"); err == nil {
		t.Fatal("quoted port should fail")
	}
}
