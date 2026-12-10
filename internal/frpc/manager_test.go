package frpc

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"xfrp/internal/i18n"
)

func init() {
	i18n.SetEnglish(false)
}

func TestEnglishStrings(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)
	if got := (PairState{Name: "a", StcpReady: true, StcpOK: true, BindAddr: "x"}).StcpRowText(); got != "● Connected" {
		t.Fatalf("en stcp: %q", got)
	}
	if got := (ProxyState{Name: "s", Status: "running"}).RowText(); got != "● Running" {
		t.Fatalf("en proxy: %q", got)
	}
	if got := RecommendFor(nil); got != "Not running" {
		t.Fatalf("en recommend: %q", got)
	}
	m := &Manager{}
	if got := m.loginText(); got != "Not logged in" {
		t.Fatalf("en login: %q", got)
	}
}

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

// testManagerWithWeb 搭一个桩 webServer：okNames 的 visitor config 返回 200，其余 404。
func testManagerWithWeb(t *testing.T, pairs []VisitorPair, okNames ...string) *Manager {
	t.Helper()
	ok := map[string]bool{}
	for _, n := range okNames {
		ok[n] = true
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/visitor/"), "/config")
		if ok[name] {
			w.WriteHeader(200)
			_, _ = w.Write([]byte("{}"))
			return
		}
		w.WriteHeader(404)
	}))
	t.Cleanup(srv.Close)
	return &Manager{WebAddr: strings.TrimPrefix(srv.URL, "http://"), Pairs: pairs}
}

func TestRecommendPrefersP2PWhenReachable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("无本地监听条件")
	}
	defer ln.Close()
	m := testManagerWithWeb(t, []VisitorPair{
		{Name: "stcp_aa_visitor", BindAddr: "127.0.0.1:6000", XtcpName: "xtcp_aa_visitor", XtcpBind: ln.Addr().String()},
		{Name: "stcp_bb_visitor", BindAddr: "127.0.0.1:6002", XtcpName: "xtcp_bb_visitor", XtcpBind: "127.0.0.1:1"},
	}, "stcp_aa_visitor", "xtcp_aa_visitor", "stcp_bb_visitor")
	s := m.Recommend()
	if !strings.Contains(s, "P2P "+ln.Addr().String()+" 优先") {
		t.Fatalf("P2P 可达应推荐 P2P：%s", s)
	}
	if !strings.Contains(s, "stcp_bb_visitor：中转 127.0.0.1:6002") {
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

func TestPairStates(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("无本地监听条件")
	}
	defer ln.Close()
	m := testManagerWithWeb(t, []VisitorPair{
		{Name: "stcp_aa_visitor", BindAddr: ln.Addr().String(), XtcpName: "xtcp_aa_visitor", XtcpBind: "127.0.0.1:1"},
		{Name: "stcp_missing_visitor", BindAddr: "127.0.0.1:1"},
	}, "stcp_aa_visitor", "xtcp_aa_visitor")
	states := m.PairStates()
	if len(states) != 2 {
		t.Fatalf("expected 2 states: %+v", states)
	}
	if !states[0].StcpReady || !states[0].StcpOK {
		t.Fatalf("pair0 stcp should be ready+ok: %+v", states[0])
	}
	if !states[0].XtcpReady || states[0].XtcpOK {
		t.Fatalf("pair0 xtcp config ok but port dead: %+v", states[0])
	}
	if states[1].StcpReady {
		t.Fatalf("missing visitor should not be ready: %+v", states[1])
	}
}

func TestPairStateRowText(t *testing.T) {
	full := PairState{Name: "a", BindAddr: "x", StcpReady: true, StcpOK: true,
		XtcpName: "xn", XtcpBind: "y", XtcpReady: true, XtcpOK: true}
	if got := full.StcpRowText(); got != "● 可连接" {
		t.Fatalf("stcp: %q", got)
	}
	if got := full.XtcpRowText(); got != "● 直连可用" {
		t.Fatalf("xtcp: %q", got)
	}
	if got := (PairState{}).StcpRowText(); got != "× 未就绪" {
		t.Fatalf("not ready: %q", got)
	}
	half := PairState{Name: "a", StcpReady: true, StcpOK: true, XtcpName: "xn", XtcpBind: "y", XtcpReady: true}
	if got := half.XtcpRowText(); got != "○ 打洞中" {
		t.Fatalf("punching: %q", got)
	}
	if got := (ProxyState{Name: "s", Status: "running"}).RowText(); got != "● 运行中" {
		t.Fatalf("proxy running: %q", got)
	}
	if got := (ProxyState{Name: "s", Status: "error", Err: "boom"}).RowText(); got != "× boom" {
		t.Fatalf("proxy err: %q", got)
	}
}

func TestProxyStates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/status" {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write([]byte(`{"stcp":[{"name":"stcp_b","status":"running"},{"name":"stcp_a","status":"error","err":"boom"}],"xtcp":[{"name":"xtcp_a","status":"running"}]}`))
	}))
	t.Cleanup(srv.Close)
	m := &Manager{WebAddr: strings.TrimPrefix(srv.URL, "http://")}
	states, err := m.ProxyStates()
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 3 || states[0].Name != "stcp_a" || states[2].Name != "xtcp_a" {
		t.Fatalf("should flatten+sort by name: %+v", states)
	}
	if states[0].Err != "boom" {
		t.Fatalf("err should be kept: %+v", states[0])
	}
}

func TestPumpFiltersSelfPollNoise(t *testing.T) {
	raw := "\x1b[1;34m2026-12-10 16:47:29.156 [I] [http/middleware.go:35] http request: [/api/status]\x1b[0m\n" +
		"2026-12-10 16:47:29.159 [I] [http/middleware.go:38] http response [/api/status]: code [200]\n" +
		"2026-12-10 16:47:29.165 [I] [http/middleware.go:35] http request: [/api/visitor/foo/config]\n" +
		"2026-12-10 16:47:29.165 [W] [http/handler.go:44] http response [/api/visitor/foo/config]: error: visitor \"foo\" not found\n" +
		"2026-12-10 16:47:17.514 [I] [client/service.go:292] admin server listen on 127.0.0.1:17601\n"
	var got []string
	m := &Manager{OnLog: func(line string) { got = append(got, line) }}
	m.pump(strings.NewReader(raw))
	if len(got) != 1 || !strings.Contains(got[0], "admin server listen") {
		t.Fatalf("should keep only non-API lines: %#v", got)
	}
	if m.LoggedIn() {
		t.Fatalf("noise lines must not affect login tracking")
	}
	// ShowAPILog=true 时全透出（CLI --debug 排障用）。
	got = nil
	m.ShowAPILog = true
	m.pump(strings.NewReader(raw))
	if len(got) != 5 {
		t.Fatalf("ShowAPILog should pass everything: %#v", got)
	}
	// 登录态提取不受过滤影响。
	m2 := &Manager{}
	m2.pump(strings.NewReader("2026-12-10 [I] login to server success\n"))
	if !m2.LoggedIn() {
		t.Fatalf("login success should be tracked")
	}
}

func TestReload(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/reload" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(""))
	}))
	t.Cleanup(okSrv.Close)
	m := &Manager{WebAddr: strings.TrimPrefix(okSrv.URL, "http://")}
	if err := m.Reload(); err != nil {
		t.Fatalf("reload should succeed: %v", err)
	}
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"Code":400,"Msg":"invalid argument"}`))
	}))
	t.Cleanup(badSrv.Close)
	m2 := &Manager{WebAddr: strings.TrimPrefix(badSrv.URL, "http://")}
	if err := m2.Reload(); err == nil || !strings.Contains(err.Error(), "invalid argument") {
		t.Fatalf("reload should surface server message: %v", err)
	}
	m3 := &Manager{WebAddr: "127.0.0.1:1"}
	if err := m3.Reload(); err == nil {
		t.Fatalf("reload on dead server should fail")
	}
}

func TestStripANSI(t *testing.T) {
	in := "\x1b[1;34m2026-12-09 [I] hello\x1b[0m"
	if got := StripANSI(in); got != "2026-12-09 [I] hello" {
		t.Fatalf("ansi not stripped: %q", got)
	}
	if got := StripANSI("plain line"); got != "plain line" {
		t.Fatalf("plain line changed: %q", got)
	}
}

func TestWaitReady(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(srv.Close)
	m := &Manager{WebAddr: strings.TrimPrefix(srv.URL, "http://")}
	if !m.WaitReady(3 * time.Second) {
		t.Fatal("webServer 可达时 WaitReady 应返回 true")
	}
	dead := &Manager{WebAddr: "127.0.0.1:1"}
	if dead.WaitReady(300 * time.Millisecond) {
		t.Fatal("webServer 不可达时 WaitReady 应超时返回 false")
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
