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
	d := newDashModel(m)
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
	if len(rows) != 4 {
		t.Fatalf("got %d rows, want 4 (STCP+XTCP per connection)", len(rows))
	}
	// First pair: target shown (not the proxy name), STCP row first.
	if rows[0][1] != "127.0.0.1:3389" || rows[0][2] != "STCP" || rows[0][0] != "127.0.0.1:6000" {
		t.Fatalf("STCP row wrong: %v", rows[0])
	}
	if rows[1][1] != "127.0.0.1:3389" || rows[1][2] != "XTCP" || rows[1][0] != "127.0.0.1:6001" {
		t.Fatalf("XTCP row wrong: %v", rows[1])
	}
	// STCP-only connection still takes a placeholder XTCP row.
	if rows[3][2] != "XTCP" || rows[3][0] != "—" {
		t.Fatalf("STCP-only XTCP row wrong: %v", rows[3])
	}
}

// XTCP-only connection: STCP row is a placeholder, target resolved via the XTCP name.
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
	d := newDashModel(m)
	rows := d.tbl.Rows()
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2 (STCP placeholder + XTCP)", len(rows))
	}
	if rows[0][2] != "STCP" || rows[0][0] != "—" || rows[0][1] != "127.0.0.1:3389" {
		t.Fatalf("XTCP-only STCP placeholder row wrong: %v", rows[0])
	}
	if rows[1][2] != "XTCP" || rows[1][0] != "127.0.0.1:6001" {
		t.Fatalf("XTCP-only XTCP row wrong: %v", rows[1])
	}
}

// Without a TargetOf entry the row falls back to the proxy name.
func TestClientDashboardTargetFallback(t *testing.T) {
	i18n.SetEnglish(true)
	defer i18n.SetEnglish(false)
	m := &frpc.Manager{
		Pairs: []frpc.VisitorPair{{Name: "stcp_zzz_visitor", BindAddr: "127.0.0.1:6100"}},
	}
	d := newDashModel(m)
	rows := d.tbl.Rows()
	if len(rows) != 2 || rows[0][1] != "stcp_zzz_visitor" {
		t.Fatalf("fallback row wrong: %v", rows)
	}
}
