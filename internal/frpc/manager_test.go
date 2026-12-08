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

func TestProbeTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("无本地监听条件")
	}
	defer ln.Close()
	if !ProbeTCP(ln.Addr().String(), 2*time.Second) {
		t.Fatal("监听中的端口应探测成功")
	}
	if ProbeTCP("127.0.0.1:1", time.Second) {
		t.Fatal("无监听的端口应探测失败")
	}
	if ProbeTCP("", time.Second) {
		t.Fatal("空地址应探测失败")
	}
}

func TestRecommendPrefersP2PWhenReachable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("无本地监听条件")
	}
	defer ln.Close()
	m := &Manager{BindAddr: "127.0.0.1:6000", XtcpBind: ln.Addr().String()}
	if s := m.Recommend(); !strings.Contains(s, "优先使用") || !strings.Contains(s, ln.Addr().String()) {
		t.Fatalf("P2P 可达应推荐 P2P：%s", s)
	}
	m2 := &Manager{BindAddr: "127.0.0.1:6000", XtcpBind: "127.0.0.1:1"}
	if s := m2.Recommend(); !strings.Contains(s, "STCP") || !strings.Contains(s, "127.0.0.1:6000") {
		t.Fatalf("P2P 不可达应推荐 STCP：%s", s)
	}
}

func TestWaitLoginTimeout(t *testing.T) {
	m := &Manager{}
	if m.WaitLogin(100 * time.Millisecond) {
		t.Fatal("未登录时 WaitLogin 应超时返回 false")
	}
	m.loggedIn.Store(true)
	if !m.WaitLogin(100 * time.Millisecond) {
		t.Fatal("已登录时 WaitLogin 应立即返回 true")
	}
}
