package config

import (
	"os"
	"path/filepath"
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
}
