package frpc

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestLoginTracking(t *testing.T) {
	m := &Manager{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.pump(strings.NewReader("无关行\n[client/service.go] login to server success, get run id [abc]\n"))
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pump 没有在 EOF 后返回")
	}
	if !m.LoggedIn() {
		t.Fatal("应识别出已登录")
	}
	m2 := &Manager{}
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		m2.pump(strings.NewReader("login to the server failed: bad token\n"))
	}()
	<-done2
	if m2.LoggedIn() {
		t.Fatal("登录失败不应置为已登录")
	}
}

func TestVisitorSummaryBindCheck(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("无本地监听条件")
	}
	defer ln.Close()
	m := &Manager{VisitorName: "stcp_x_visitor", BindAddr: ln.Addr().String()}
	m.loggedIn.Store(true)
	if s := m.visitorSummary(); !strings.Contains(s, "可连接") || !strings.Contains(s, "已登录") {
		t.Fatalf("端口监听中应报可连接：%s", s)
	}
	m2 := &Manager{VisitorName: "stcp_x_visitor", BindAddr: "127.0.0.1:1"}
	if s := m2.visitorSummary(); !strings.Contains(s, "暂不可连接") {
		t.Fatalf("端口无监听应报不可连接：%s", s)
	}
}
