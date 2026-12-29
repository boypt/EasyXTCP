package frpc

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"easyxtcp/internal/i18n"
)

func init() {
	i18n.SetEnglish(false)
}

func TestEnglishStrings(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)
	if got := (PairState{Name: "a", StcpReady: true, BindAddr: "x"}).StcpRowText(); got != "● Configured" {
		t.Fatalf("en stcp: %q", got)
	}
	if got := (PairState{Name: "a", StcpReady: true, StcpErr: "Peer missing"}).StcpRowText(); got != "× Peer missing" {
		t.Fatalf("en stcp err: %q", got)
	}
	if got := (ProxyState{Name: "s", Status: "running"}).RowText(); got != "● Running" {
		t.Fatalf("en proxy: %q", got)
	}
	if got := ProbeSummaryFor(nil); got != "Not running" {
		t.Fatalf("en probe summary: %q", got)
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

func TestRawLogOnlyDoesNotTrackState(t *testing.T) {
	var got []string
	m := &Manager{
		RawLogOnly: true,
		OnLog:      func(line string) { got = append(got, line) },
	}
	line := "[client/service.go] login to server success, get run id [abc]"
	m.pump(strings.NewReader(line + "\n"))
	if m.LoggedIn() {
		t.Fatal("RawLogOnly should not parse login state")
	}
	if len(got) != 1 || got[0] != line {
		t.Fatalf("RawLogOnly should forward the original log line: %#v", got)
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

func TestProbeTunnelDead(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("无本地监听条件")
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close() // 接通秒关：模拟隧道不通（对端不存在）
		}
	}()
	if got := ProbeTunnel(ln.Addr().String(), 2*time.Second); got != ProbeDead {
		t.Fatalf("秒关的端口应判隧道不通，got %v", got)
	}
	if ProbeTCP(ln.Addr().String(), 2*time.Second) {
		t.Fatal("秒关的端口 ProbeTCP 应为 false")
	}
}

func TestProbeTunnelAliveWithData(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("无本地监听条件")
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("banner"))
			c.Close()
		}
	}()
	if got := ProbeTunnel(ln.Addr().String(), 2*time.Second); got != ProbeAlive {
		t.Fatalf("有数据的端口应判可用，got %v", got)
	}
	if got := ProbeTunnel("", time.Second); got != ProbeUnready {
		t.Fatalf("空地址应判未就绪，got %v", got)
	}
	if got := ProbeTunnel("127.0.0.1:1", time.Second); got != ProbeUnready {
		t.Fatalf("无监听应判未就绪，got %v", got)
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

func TestProbeSummaryReportsConfiguredProtocolsIndependently(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)

	// All binds are ephemeral listeners, never fixed ports: ProbeSummary really
	// dials them, and a leftover service on a fixed port could affect the result.
	listen := func() net.Listener {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Skip("无本地监听条件")
		}
		t.Cleanup(func() { ln.Close() })
		return ln
	}
	ln := listen()     // pair0 XTCP probe
	stcp0 := listen()  // pair0 STCP probe
	stcp1 := listen()  // pair1 relay probe
	deadLn := listen() // pair1 XTCP probe: closed before probing
	deadAddr := deadLn.Addr().String()
	deadLn.Close()
	m := testManagerWithWeb(t, []VisitorPair{
		{Name: "stcp_aa_visitor", BindAddr: stcp0.Addr().String(), XtcpName: "xtcp_aa_visitor", XtcpBind: ln.Addr().String()},
		{Name: "stcp_bb_visitor", BindAddr: stcp1.Addr().String(), XtcpName: "xtcp_bb_visitor", XtcpBind: deadAddr},
	}, "stcp_aa_visitor", "xtcp_aa_visitor", "stcp_bb_visitor", "xtcp_bb_visitor")
	m.pump(strings.NewReader("[xtcp_aa_visitor] establishing nat hole connection successful\n"))
	s := m.ProbeSummary()
	if !strings.Contains(s, "P2P probe confirmed via "+ln.Addr().String()) {
		t.Fatalf("P2P probe should be reported as confirmed when logged and reachable: %s", s)
	}
	if !strings.Contains(s, "Relay probe confirmed via "+stcp0.Addr().String()) ||
		!strings.Contains(s, "Relay probe confirmed via "+stcp1.Addr().String()) {
		t.Fatalf("each configured relay should be reported independently: %s", s)
	}
	if !strings.Contains(s, "P2P probe not confirmed via "+deadAddr) {
		t.Fatalf("unconfirmed P2P should not imply a relay fallback: %s", s)
	}
	if strings.Contains(s, "first") || strings.Contains(s, "preferred") {
		t.Fatalf("probe summary must not choose a preferred protocol: %s", s)
	}
	if !m.ProbePairXtcp(0, 20*time.Millisecond) {
		t.Fatal("logged successful XTCP tunnel should pass its local probe")
	}
	if m.ProbePairXtcp(1, time.Second) {
		t.Fatal("closed XTCP listener should fail its local probe")
	}
	if m.ProbePairXtcp(9, time.Second) {
		t.Fatal("out-of-range pair should fail")
	}
}

func TestProbeSummaryReportsP2POnlyAndUnconfirmed(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)

	got := ProbeSummaryFor([]PairState{{
		XtcpName:  "xtcp_only_visitor",
		XtcpBind:  "127.0.0.1:6001",
		XtcpReady: true,
	}})
	if !strings.Contains(got, "P2P probe not confirmed via 127.0.0.1:6001") {
		t.Fatalf("P2P-only mode should report its own probe result: %s", got)
	}
	if strings.Contains(got, "Relay") {
		t.Fatalf("P2P-only mode must not suggest relay fallback: %s", got)
	}
}

func TestProbePairXtcpRequiresFrpcHolePunchSuccess(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no local listener")
	}
	defer ln.Close()
	m := &Manager{Pairs: []VisitorPair{{
		XtcpName: "xtcp_only_visitor",
		XtcpBind: ln.Addr().String(),
	}}}
	if m.ProbePairXtcp(0, 20*time.Millisecond) {
		t.Fatal("an idle XTCP visitor listener must not count without frpc hole-punch success")
	}
}

func TestPairStates(t *testing.T) {
	// 只校验 API 配置存在与否，不实拨（表格展示只用 Ready）。
	m := testManagerWithWeb(t, []VisitorPair{
		{Name: "stcp_aa_visitor", BindAddr: "127.0.0.1:6000", XtcpName: "xtcp_aa_visitor", XtcpBind: "127.0.0.1:6001"},
		{Name: "stcp_missing_visitor", BindAddr: "127.0.0.1:6002"},
	}, "stcp_aa_visitor", "xtcp_aa_visitor")
	states := m.PairStates()
	if len(states) != 2 {
		t.Fatalf("expected 2 states: %+v", states)
	}
	if !states[0].StcpReady || !states[0].XtcpReady {
		t.Fatalf("pair0 should be ready: %+v", states[0])
	}
	if states[0].StcpOK || states[0].XtcpOK {
		t.Fatalf("PairStates must not probe (OK stays false): %+v", states[0])
	}
	if states[1].StcpReady {
		t.Fatalf("missing visitor should not be ready: %+v", states[1])
	}
}

// P2P-only pair (no STCP side): states and summary skip the STCP part entirely.
func TestPairStatesXtcpOnly(t *testing.T) {
	m := testManagerWithWeb(t, []VisitorPair{
		{XtcpName: "xtcp_aa_visitor", XtcpBind: "127.0.0.1:6001"},
	}, "xtcp_aa_visitor")
	states := m.PairStates()
	if len(states) != 1 || states[0].Name != "" || states[0].StcpReady || !states[0].XtcpReady {
		t.Fatalf("xtcp-only pair state wrong: %+v", states)
	}
	s, err := m.QueryStatus()
	if err != nil {
		t.Fatalf("xtcp-only QueryStatus should not error: %v", err)
	}
	if !strings.Contains(s, "xtcp_aa_visitor") || strings.Contains(s, "STCP") {
		t.Fatalf("xtcp-only summary wrong: %s", s)
	}
}

func TestPairStatesReportsLoggedErrors(t *testing.T) {
	m := testManagerWithWeb(t, []VisitorPair{
		{Name: "stcp_v_visitor", BindAddr: "127.0.0.1:6000", XtcpName: "xtcp_v_visitor", XtcpBind: "127.0.0.1:6001"},
	}, "stcp_v_visitor", "xtcp_v_visitor")
	if states := m.PairStates(); states[0].StcpErr != "" || states[0].XtcpErr != "" {
		t.Fatalf("no errors expected yet: %+v", states[0])
	}
	// frpc 日志刷出针对性报错后，表格应展示出来；成功行与无关行不受影响。
	m.pump(strings.NewReader("2026-12-10 [W] [visitor/stcp.go:70] [abc] [stcp_v_visitor] dialRawVisitorConn error: custom listener for [stcp_v] doesn't exist\n"))
	m.pump(strings.NewReader("2026-12-10 [I] [visitor/visitor_manager.go:135] [abc] start visitor success\n2026-12-10 [I] something else happened\n"))
	states := m.PairStates()
	if len(states) != 1 {
		t.Fatalf("expected 1 state: %+v", states)
	}
	if got := states[0].StcpErr; got != "对端不存在" {
		t.Fatalf("stcp err = %q, want 对端不存在", got)
	}
	if states[0].XtcpErr != "" {
		t.Fatalf("xtcp should have no error: %+v", states[0])
	}
	if got := states[0].StcpRowText(); got != "× 对端不存在" {
		t.Fatalf("stcp row = %q", got)
	}
}

func TestPairStatesReportsLoggedErrorsWithTargetNames(t *testing.T) {
	// 新命名把目标写进代理名（含点和冒号）：日志报错必须能关联到对应行。
	m := testManagerWithWeb(t, []VisitorPair{
		{Name: "stcp_127.0.0.1:18851_visitor", BindAddr: "127.0.0.1:6000", XtcpName: "xtcp_127.0.0.1:18851_visitor", XtcpBind: "127.0.0.1:6001"},
	}, "stcp_127.0.0.1:18851_visitor", "xtcp_127.0.0.1:18851_visitor")
	m.pump(strings.NewReader("2026-12-11 [W] [stcp_127.0.0.1:18851_visitor] dialRawVisitorConn error: custom listener for [stcp_127.0.0.1:18851] doesn't exist\n"))
	states := m.PairStates()
	if len(states) != 1 {
		t.Fatalf("expected 1 state: %+v", states)
	}
	if got := states[0].StcpErr; got != "对端不存在" {
		t.Fatalf("stcp err = %q, want 对端不存在", got)
	}
	if states[0].XtcpErr != "" {
		t.Fatalf("xtcp should have no error: %+v", states[0])
	}
}

func TestPairStatesReportsHolePunchSuccess(t *testing.T) {
	// frpc 自己的打洞成功行（含点和冒号的目标名）应该点亮 XTCP 行，而不是永远停在"已配置"。
	m := testManagerWithWeb(t, []VisitorPair{
		{Name: "stcp_172.16.192.160:22_visitor", BindAddr: "127.0.0.1:6000", XtcpName: "xtcp_172.16.192.160:22_visitor", XtcpBind: "127.0.0.1:6001"},
	}, "stcp_172.16.192.160:22_visitor", "xtcp_172.16.192.160:22_visitor")
	m.pump(strings.NewReader("2026-12-11 [I] [visitor/xtcp.go:312] [abc] [xtcp_172.16.192.160:22_visitor] establishing nat hole connection successful, sid [179696684869f1e91c94e3187], remoteAddr [172.16.192.224:60390]\n"))
	states := m.PairStates()
	if len(states) != 1 {
		t.Fatalf("expected 1 state: %+v", states)
	}
	if !states[0].XtcpLive {
		t.Fatalf("xtcp should be live after hole-punch success: %+v", states[0])
	}
	if got := states[0].XtcpRowText(); got != "● P2P 已连通" {
		t.Fatalf("xtcp row = %q, want ● P2P 已连通", got)
	}
	// 报错优先：隧道挂了必须盖掉成功态。
	m.pump(strings.NewReader("2026-12-11 [W] [xtcp_172.16.192.160:22_visitor] open tunnel timeout\n"))
	states = m.PairStates()
	if got := states[0].XtcpRowText(); got != "× 连接超时" {
		t.Fatalf("error should win over success: %q", got)
	}
	// 新成功盖掉旧报错：恢复必须立刻反映，不用等 3 分钟过期（措辞按词根匹配，successful/successfully 都算）。
	m.pump(strings.NewReader("2026-12-11 [I] [xtcp_172.16.192.160:22_visitor] hole punching successfully established\n"))
	states = m.PairStates()
	if !states[0].XtcpLive || states[0].XtcpErr != "" {
		t.Fatalf("fresh success should clear the old error: %+v", states[0])
	}
	if got := states[0].XtcpRowText(); got != "● P2P 已连通" {
		t.Fatalf("xtcp row = %q, want ● P2P 已连通", got)
	}
	// unsuccessful 是失败不是成功：只能记错不能点亮。
	m.pump(strings.NewReader("2026-12-11 [W] [xtcp_172.16.192.160:22_visitor] hole punching unsuccessful\n"))
	states = m.PairStates()
	if states[0].XtcpLive || states[0].XtcpErr == "" {
		t.Fatalf("unsuccessful must record an error, not success: %+v", states[0])
	}
	// 重启/热加载清掉日志态：成功态不该跨进程残留。
	m.clearVisitorState()
	if states := m.PairStates(); states[0].XtcpLive {
		t.Fatalf("clear should drop success: %+v", states[0])
	}
	// 裸 reset 行（无 error/timeout 等词）也要能抓到：如 connection reset by peer。
	m.pump(strings.NewReader("2026-12-11 [W] [xtcp_172.16.192.160:22_visitor] connection reset by peer\n"))
	if states := m.PairStates(); states[0].XtcpErr != "隧道异常" {
		t.Fatalf("bare reset should record tunnel error: %+v", states[0])
	}
	// 尝试/进度行刻意忽略（transfer 里没有关键字）：只看结果，不看过程，避免闪烁。
	m2 := testManagerWithWeb(t, []VisitorPair{
		{Name: "stcp_1_visitor", BindAddr: "127.0.0.1:6000", XtcpName: "xtcp_1_visitor", XtcpBind: "127.0.0.1:6001"},
	}, "stcp_1_visitor", "xtcp_1_visitor")
	m2.pump(strings.NewReader("2026-12-11 [I] [abc] [xtcp_1_visitor] try to transfer connection to visitor: 1.2.3.4:5678\n2026-12-11 [I] [abc] [xtcp_1_visitor] makeNatHole start\n"))
	if states := m2.PairStates(); states[0].XtcpErr != "" || states[0].XtcpLive {
		t.Fatalf("attempt/progress lines must not change state: %+v", states[0])
	}
}

func TestShortVisitorErr(t *testing.T) {
	for raw, want := range map[string]string{
		`[s_visitor] dialRawVisitorConn error: custom listener for [s] doesn't exist`: "对端不存在",
		`[x_visitor] nathole precheck error: xtcp server for [x] doesn't exist`:       "对端不存在",
		`[v_visitor] open tunnel timeout`:                                             "连接超时",
		`[v_visitor] authorization failed`:                                            "鉴权失败",
		`[v_visitor] dial error: connect: refused`:                                    "隧道异常",
	} {
		if got := shortVisitorErr(raw); got != want {
			t.Fatalf("shortVisitorErr(%q) = %q, want %q", raw, got, want)
		}
	}
	// 成功行与无关行不映射（调用方只在关键词命中时才调）。
	if got := shortVisitorErr("[v_visitor] start visitor success"); got != "隧道异常" {
		t.Fatalf("unexpected mapping: %q", got)
	}
}

func TestPairStateRowText(t *testing.T) {
	full := PairState{Name: "a", BindAddr: "x", StcpReady: true,
		XtcpName: "xn", XtcpBind: "y", XtcpReady: true}
	if got := full.StcpRowText(); got != "● 已配置" {
		t.Fatalf("stcp: %q", got)
	}
	if got := full.XtcpRowText(); got != "● 已配置" {
		t.Fatalf("xtcp: %q", got)
	}
	if got := (PairState{}).StcpRowText(); got != "× 未就绪" {
		t.Fatalf("not ready: %q", got)
	}
	half := PairState{Name: "a", StcpReady: true, XtcpName: "xn", XtcpBind: "y", XtcpReady: true}
	if got := half.XtcpRowText(); got != "● 已配置" {
		t.Fatalf("xtcp configured: %q", got)
	}
	bad := PairState{Name: "a", StcpReady: true, StcpErr: "对端不存在",
		XtcpName: "xn", XtcpBind: "y", XtcpReady: true, XtcpErr: "连接超时"}
	if got := bad.StcpRowText(); got != "× 对端不存在" {
		t.Fatalf("stcp err: %q", got)
	}
	if got := bad.XtcpRowText(); got != "× 连接超时" {
		t.Fatalf("xtcp err: %q", got)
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

func TestFindBinarySearchesPATH(t *testing.T) {
	name := "frpc"
	if runtime.GOOS == "windows" {
		name = "frpc.exe"
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, name)
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	got, err := FindBinary()
	if err != nil {
		t.Fatalf("PATH 中的 frpc 应被找到：%v", err)
	}
	if !strings.HasSuffix(got, name) {
		t.Fatalf("找到的应为 frpc 二进制：%q", got)
	}
	if _, err := os.Stat(got); err != nil {
		t.Fatalf("找到的路径应存在：%v", err)
	}
}

func TestFindBinaryMissingHintsDownload(t *testing.T) {
	dir := t.TempDir() // 空目录，PATH 里没有 frpc 时才断言报错内容
	t.Setenv("PATH", dir)
	got, err := FindBinary()
	if err == nil {
		// 程序目录/当前目录已自带 frpc 时不强制报错，只确认能找到可用文件。
		if _, statErr := os.Stat(got); statErr != nil {
			t.Fatalf("找到的路径应存在：%v", statErr)
		}
		t.Skip("环境自带 frpc，跳过缺失提示断言")
	}
	if !strings.Contains(err.Error(), "github.com/fatedier/frp/releases") {
		t.Fatalf("缺失提示应给出下载地址：%v", err)
	}
}

// A child that exits immediately must still deliver every log line (the
// fatal tail is the whole diagnosis), followed by an exit line, all before
// Running flips to false.
func TestStartFastExitDeliversAllLines(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake frpc is a shell script")
	}
	script := filepath.Join(t.TempDir(), "fakefrpc")
	body := "#!/bin/sh\n" +
		"echo line1 start frpc service\n" +
		"echo line2 frpc service stopped\n" +
		"echo 'listen tcp 127.0.0.1:7400: bind: address already in use'\n" +
		"exit 1\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var lines []string
	m := &Manager{BinPath: script, ConfPath: "unused", OnLog: func(line string) {
		mu.Lock()
		lines = append(lines, line)
		mu.Unlock()
	}}
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && m.Running() {
		time.Sleep(10 * time.Millisecond)
	}
	if m.Running() {
		t.Fatal("manager still running after fast exit")
	}
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"line1 start", "service stopped", "bind: address already in use", "[frpc exited]"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in fast-exit lines: %q", want, joined)
		}
	}
}

// An intentional Stop kills the child but must not report a spontaneous
// exit line, and must not hang the drain waiting for pipe EOF.
func TestStopDoesNotReportExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake frpc is a shell script")
	}
	script := filepath.Join(t.TempDir(), "fakefrpc")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho started\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var lines []string
	m := &Manager{BinPath: script, ConfPath: "unused", OnLog: func(line string) {
		mu.Lock()
		lines = append(lines, line)
		mu.Unlock()
	}}
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	m.Stop()
	// Give the waiter goroutine ample time to (wrongly) emit an exit line.
	time.Sleep(500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(lines, "\n")
	if strings.Contains(joined, "[frpc exited]") {
		t.Fatalf("intentional stop must not report an exit: %q", joined)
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

func TestNormalizeProbeAddr(t *testing.T) {
	if got := normalizeProbeAddr("0.0.0.0:6001"); got != "127.0.0.1:6001" {
		t.Fatalf("wildcard should map to loopback: %q", got)
	}
	if got := normalizeProbeAddr("[::]:6001"); got != "127.0.0.1:6001" {
		t.Fatalf("ipv6 wildcard should map to loopback: %q", got)
	}
	if got := normalizeProbeAddr("192.168.1.5:6000"); got != "192.168.1.5:6000" {
		t.Fatalf("unicast must stay: %q", got)
	}
	if got := normalizeProbeAddr("not-an-addr"); got != "not-an-addr" {
		t.Fatalf("unparsable must pass through: %q", got)
	}
}
