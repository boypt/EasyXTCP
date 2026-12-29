//go:build !windows

package main

import (
	"strings"
	"testing"

	"easyxtcp/internal/frpc"
	"easyxtcp/internal/i18n"
)

// The client dashboard lists one row per protocol (STCP + XTCP), like the GUI
// client table, with the listen address in its own column.
func TestClientDashboardPerProtocolRows(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)

	m := &frpc.Manager{
		Pairs: []frpc.VisitorPair{
			{Name: "stcp_aaa_visitor", BindAddr: "127.0.0.1:6000", XtcpName: "xtcp_aaa_visitor", XtcpBind: "127.0.0.1:6001"},
			{Name: "stcp_bbb_visitor", BindAddr: "127.0.0.1:6002"},
		},
		TargetOf: map[string]string{
			"stcp_aaa_visitor": "127.0.0.1:3389",
			"xtcp_aaa_visitor": "127.0.0.1:3389",
			"stcp_bbb_visitor": "127.0.0.1:3390",
		},
	}
	d := newDashModel(m, nil, defaultFrpcLogLines)
	if !d.ctrl {
		t.Fatal("expected client (ctrl) dashboard with pairs")
	}
	view := d.tbl.View()
	for _, want := range []string{"Target", "Proto", "Listen", "Status"} {
		if !strings.Contains(view, want) {
			t.Fatalf("header %q missing in dashboard:\n%s", want, view)
		}
	}
	rows := d.tbl.Rows()
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3 (dual pair + STCP-only pair, one row per present protocol)", len(rows))
	}
	// First pair: target shown (not the proxy name), STCP row first.
	if rows[0][1] != "127.0.0.1:3389" || rows[0][2] != "STCP" || rows[0][0] != "127.0.0.1:6000" {
		t.Fatalf("STCP row wrong: %v", rows[0])
	}
	if rows[1][1] != "127.0.0.1:3389" || rows[1][2] != "XTCP" || rows[1][0] != "127.0.0.1:6001" {
		t.Fatalf("XTCP row wrong: %v", rows[1])
	}
	// STCP-only connection takes only its STCP row (no XTCP placeholder).
	if rows[2][2] != "STCP" || rows[2][0] != "127.0.0.1:6002" || rows[2][1] != "127.0.0.1:3390" {
		t.Fatalf("STCP-only row wrong: %v", rows[2])
	}
}

// XTCP-only connection: only the XTCP row, target resolved via the XTCP name.
func TestClientDashboardXtcpOnlyRows(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)

	m := &frpc.Manager{
		Pairs: []frpc.VisitorPair{
			{XtcpName: "xtcp_aaa_visitor", XtcpBind: "127.0.0.1:6001"},
		},
		TargetOf: map[string]string{
			"xtcp_aaa_visitor": "127.0.0.1:3389",
		},
	}
	d := newDashModel(m, nil, defaultFrpcLogLines)
	rows := d.tbl.Rows()
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1 (XTCP only)", len(rows))
	}
	if rows[0][2] != "XTCP" || rows[0][0] != "127.0.0.1:6001" || rows[0][1] != "127.0.0.1:3389" {
		t.Fatalf("XTCP-only row wrong: %v", rows[0])
	}
}

// Without a TargetOf entry the row falls back to the proxy name.
func TestClientDashboardTargetFallback(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)
	m := &frpc.Manager{
		Pairs: []frpc.VisitorPair{{Name: "stcp_zzz_visitor", BindAddr: "127.0.0.1:6100"}},
	}
	d := newDashModel(m, nil, defaultFrpcLogLines)
	rows := d.tbl.Rows()
	if len(rows) != 1 || rows[0][1] != "stcp_zzz_visitor" {
		t.Fatalf("fallback row wrong: %v", rows)
	}
}

func TestDashboardDisplaysLatestThreeFrpcLogs(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)

	tail := newFrpcLogTail(defaultFrpcLogLines)
	for _, line := range []string{"old line", "login success", "visitor started", "tunnel established"} {
		tail.add(line)
	}
	d := newDashModel(&frpc.Manager{Pairs: []frpc.VisitorPair{{}}}, tail, defaultFrpcLogLines)
	d.width = 80

	view := d.View()
	var got []string
	for _, line := range strings.Split(view, "\n") {
		if strings.HasPrefix(line, "[frpc] ") {
			got = append(got, line)
		}
	}
	if len(got) != defaultFrpcLogLines {
		t.Fatalf("got %d visible log lines, want %d:\n%s", len(got), defaultFrpcLogLines, view)
	}
	for _, want := range []string{"login success", "visitor started", "tunnel established"} {
		if !strings.Contains(strings.Join(got, "\n"), want) {
			t.Errorf("latest frpc log %q missing from:\n%s", want, strings.Join(got, "\n"))
		}
	}
	if strings.Contains(strings.Join(got, "\n"), "old line") {
		t.Fatalf("stale log was not evicted:\n%s", strings.Join(got, "\n"))
	}
}

func TestDashboardSanitizesAndClipsFrpcLogs(t *testing.T) {
	tail := newFrpcLogTail(defaultFrpcLogLines)
	tail.add("\x1b[31mERROR\x1b[0m\tvery long frpc log line")
	d := newDashModel(&frpc.Manager{Pairs: []frpc.VisitorPair{{}}}, tail, defaultFrpcLogLines)
	d.width = 24

	view := d.View()
	for _, line := range strings.Split(view, "\n") {
		if !strings.HasPrefix(line, "[frpc] ") {
			continue
		}
		if strings.Contains(line, "\x1b") || strings.Contains(line, "\t") {
			t.Fatalf("log line contains unsanitized control characters: %q", line)
		}
		if got, max := len([]rune(line)), d.width; got > max {
			t.Fatalf("log line width is %d, want at most %d: %q", got, max, line)
		}
		return
	}
	t.Fatalf("frpc log line missing:\n%s", view)
}

func TestDashboardLogLineCountIsConfigurable(t *testing.T) {
	tail := newFrpcLogTail(2)
	for _, line := range []string{"older", "recent 1", "recent 2"} {
		tail.add(line)
	}
	d := newDashModel(&frpc.Manager{Pairs: []frpc.VisitorPair{{}}}, tail, 2)

	view := d.View()
	if strings.Contains(view, "older") {
		t.Fatalf("log tail should retain only the configured two newest lines:\n%s", view)
	}
	if strings.Count(view, "[frpc] ") != 2 {
		t.Fatalf("dashboard should render two log lines:\n%s", view)
	}

	hidden := newDashModel(&frpc.Manager{Pairs: []frpc.VisitorPair{{}}}, nil, 0)
	if strings.Contains(hidden.View(), "[frpc] ") {
		t.Fatalf("zero log-lines should hide the log area:\n%s", hidden.View())
	}
}

func TestDashboardDisplaysBeforeProbeCompletes(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)

	m := &frpc.Manager{Pairs: []frpc.VisitorPair{{
		XtcpName: "xtcp_aaa_visitor",
		XtcpBind: "127.0.0.1:6001",
	}}}
	d := newDashModel(m, nil, 0)
	if !d.probeRunning {
		t.Fatal("visit dashboard should start the probe asynchronously")
	}
	if view := d.View(); !strings.Contains(view, "[Probe] Probing configured tunnel(s)…") {
		t.Fatalf("dashboard should show probe progress immediately:\n%s", view)
	}

	updated, _ := d.Update(dashProbeResultMsg{result: "P2P probe confirmed via 127.0.0.1:6001"})
	view := updated.(dashModel).View()
	if strings.Contains(view, "Probing configured tunnel(s)…") ||
		!strings.Contains(view, "[Probe] P2P probe confirmed via 127.0.0.1:6001") {
		t.Fatalf("dashboard should replace progress with the asynchronous result:\n%s", view)
	}
}
