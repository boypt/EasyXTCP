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

func TestSummarizeBindCheck(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("无本地监听条件")
	}
	defer ln.Close()
	m := &Manager{}
	m.loggedIn.Store(true)
	if s := m.summarizeBind("STCP", "stcp_x_visitor", ln.Addr().String()); !strings.Contains(s, "可连接") {
		t.Fatalf("端口监听中应报可连接：%s", s)
	}
	if s := m.summarizeBind("STCP", "stcp_x_visitor", "127.0.0.1:1"); !strings.Contains(s, "暂不可连接") {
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
	m := &Manager{Pairs: []VisitorPair{
		{Name: "stcp_aa_visitor", BindAddr: "127.0.0.1:6000", XtcpName: "xtcp_aa_visitor", XtcpBind: ln.Addr().String()},
		{Name: "stcp_bb_visitor", BindAddr: "127.0.0.1:6002", XtcpName: "xtcp_bb_visitor", XtcpBind: "127.0.0.1:1"},
	}}
	s := m.Recommend()
	if !strings.Contains(s, "优先用 "+ln.Addr().String()) {
		t.Fatalf("P2P 可达应推荐 P2P：%s", s)
	}
	if !strings.Contains(s, "stcp_bb_visitor") || !strings.Contains(s, "127.0.0.1:6002") {
		t.Fatalf("P2P 不可达应推荐 STCP（多连接逐个给出）：%s", s)
	}
	if m.ProbePairXtcp(0, 2*time.Second) {
		t.Log("pair0 xtcp reachable as expected")
	}
	if m.ProbePairXtcp(1, time.Second) {
		t.Fatal("pair1 无监听应探测失败")
	}
	if m.ProbePairXtcp(9, time.Second) {
		t.Fatal("越界下标应探测失败")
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
