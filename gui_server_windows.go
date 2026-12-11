//go:build windows

package main

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"easyxtcp/internal/i18n"

	"easyxtcp/internal/config"
	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/ui"
	"github.com/rodrigocfd/windigo/win"
)

// staticBg makes text labels under parent use the given background color (must match the parent window background).
// Do not use DefWindowProc's default white background, avoiding white blocks on the gray background; it must paint opaquely —
// the parent window carries WS_CLIPCHILDREN and erasing clips child control areas, so transparent labels smear when switching tabs (learned the hard way).
func staticBg(parent ui.Parent, brush win.HBRUSH) {
	parent.On().WmCtlColorStatic(func(p ui.WmCtlColor) win.HBRUSH {
		_, _ = p.Hdc().SetBkMode(co.BKMODE_TRANSPARENT)
		return brush
	})
}

// grayPage paints a Tab child page gray: the page container is created internally by windigo (its class brush cannot be changed),
// so paint it COLOR_BTNFACE via the erase message, matching the main window; label brushes switch to gray in sync (staticBg).
// The handler only runs on messages, so registering it before RunAsMain is fine.
func grayPage(page *ui.Control) {
	page.On().WmEraseBkgnd(func(p ui.WmEraseBkgnd) int {
		if rc, err := page.Hwnd().GetClientRect(); err == nil {
			_ = p.Hdc().FillRect(&rc, win.HBRUSH(co.COLOR_BTNFACE+1))
		}
		return 1 // already erased, skip the default white erase
	})
	staticBg(page, win.HBRUSH(co.COLOR_BTNFACE+1))
}

// serverForm is the server config form control group (shared by the Modal editor and the first-run guide).
type serverForm struct {
	addr   *ui.Edit
	port   *ui.Edit
	portUp *ui.UpDown
	token  *ui.Edit
	tls    *ui.CheckBox
	stun   *ui.Edit
	extras *ui.Edit
}

// buildServerForm lays controls out on parent starting from y coordinate y0: address/port/Token/TLS toggle/STUN/passthrough lines.
// Returns the form and the starting y coordinate available for subsequent controls.
func buildServerForm(parent ui.Parent, cur config.ServerConf, y0 int) (*serverForm, int) {
	y := y0
	newRow := func(label, def string, width int) *ui.Edit {
		ui.NewStatic(parent, ui.OptsStatic().Text(label).Position(ui.Dpi(10, y+2)))
		// Control HWNDs are only created when the parent window is: initial values must be passed through opts.Text,
		// calling SetText before ShowModal/RunAsMain hits a null handle and is lost.
		e := ui.NewEdit(parent, ui.OptsEdit().Position(ui.Dpi(140, y)).Width(ui.DpiX(width)).Text(def))
		y += 32
		return e
	}

	f := &serverForm{}
	f.addr = newRow(i18n.T("Server address"), cur.ServerAddr, 300)
	// Server port gets an UpDown buddy: narrower Edit so the spinner fits on the same row.
	// The UpDown must be created immediately after its buddy Edit (AUTOBUDDY takes the previous control in Z-order).
	// No UDS_SETBUDDYINT: the system would locale-format the buddy ("7,100"); stepping is manual instead.
	ui.NewStatic(parent, ui.OptsStatic().Text(i18n.T("Server port")).Position(ui.Dpi(10, y+2)))
	f.port = ui.NewEdit(parent, ui.OptsEdit().Position(ui.Dpi(140, y)).Width(ui.DpiX(270)).Text(portText(cur.ServerPort)))
	portOpts := ui.OptsUpDown().Position(ui.Dpi(410, y)).Height(ui.DpiY(23)).Range(1, 65535).WndStyle(co.WS_CHILD | co.WS_VISIBLE | co.WS_TABSTOP)
	portOpts.CtrlStyle(co.UDS_AUTOBUDDY | co.UDS_ALIGNRIGHT | co.UDS_ARROWKEYS | co.UDS_HOTTRACK)
	if cur.ServerPort >= 1 && cur.ServerPort <= 65535 {
		portOpts.Value(cur.ServerPort)
	}
	f.portUp = ui.NewUpDown(parent, portOpts)
	attachPortSpinner(f.portUp, f.port)
	y += 32
	// Token goes in a password box.
	ui.NewStatic(parent, ui.OptsStatic().Text(i18n.T("Token (optional)")).Position(ui.Dpi(10, y+2)))
	f.token = ui.NewEdit(parent, ui.OptsEdit().Position(ui.Dpi(140, y)).Width(ui.DpiX(300)).Text(cur.Token).
		CtrlStyle(co.ES_PASSWORD|co.ES_AUTOHSCROLL|co.ES_NOHIDESEL))
	y += 32

	ui.NewStatic(parent, ui.OptsStatic().Text(i18n.T("Options")).Position(ui.Dpi(10, y+4)))
	check := co.BST_UNCHECKED
	if config.EffectiveTLS(cur) {
		check = co.BST_CHECKED
	}
	f.tls = ui.NewCheckBox(parent, ui.OptsCheckBox().Text(i18n.T("Enable TLS (match frps)")).Position(ui.Dpi(140, y)).State(check))
	y += 32

	f.stun = newRow(i18n.T("STUN (optional)"), cur.NatHoleStunServer, 300)

	ui.NewStatic(parent, ui.OptsStatic().Text(i18n.T("Extra transport lines")).Position(ui.Dpi(10, y+2)))
	ui.NewStatic(parent, ui.OptsStatic().Text(i18n.T("(one per line)")).Position(ui.Dpi(10, y+20)))
	f.extras = ui.NewEdit(parent, ui.OptsEdit().
		Position(ui.Dpi(140, y)).Width(ui.DpiX(300)).Height(ui.DpiY(76)).
		Text(strings.Join(cur.Extra, "\r\n")).
		CtrlStyle(co.ES_MULTILINE|co.ES_AUTOVSCROLL|co.ES_WANTRETURN).
		WndStyle(co.WS_CHILD|co.WS_VISIBLE|co.WS_TABSTOP|co.WS_GROUP|co.WS_VSCROLL|co.WS_BORDER))
	y += 84

	return f, y
}

func portText(p int) string {
	if p == 0 {
		return ""
	}
	return strconv.Itoa(p)
}

// read validates and converges the form input into a ServerConf.
func (f *serverForm) read() (config.ServerConf, error) {
	var s config.ServerConf
	s.ServerAddr = strings.TrimSpace(f.addr.Text())
	if s.ServerAddr == "" {
		return s, errors.New(i18n.T("Server address is required"))
	}
	// The Edit text is authoritative (manual stepping keeps it raw digits).
	p, err := strconv.Atoi(digitsOnly(f.port.Text()))
	if err != nil || p < 1 || p > 65535 {
		return s, errors.New(i18n.T("Server port must be 1-65535"))
	}
	s.ServerPort = p
	s.Token = strings.TrimSpace(f.token.Text())
	s.TLSEnable = true // on by default; ApplyTLS converges it per the checkbox
	config.ApplyTLS(&s, f.tls.IsChecked())
	s.NatHoleStunServer = strings.TrimSpace(f.stun.Text())
	if s.NatHoleStunServer != "" && !strings.Contains(s.NatHoleStunServer, ":") {
		return s, errors.New(i18n.T("STUN format: host:port"))
	}
	for _, line := range strings.Split(strings.ReplaceAll(f.extras.Text(), "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			s.Extra = append(s.Extra, t)
		}
	}
	// Validate everything once up front, to catch format problems in hand-written passthrough lines.
	if _, err := config.ParseServerToml(config.FormatServer(s)); err != nil {
		return s, err
	}
	return s, nil
}

// writeServerFile validates and then writes server.toml to disk.
func writeServerFile(path string, s config.ServerConf) error {
	text := config.FormatServer(s)
	if _, err := config.ParseServerToml(text); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0600)
}

// openServerConfigEditor opens the server config Modal (the parent window must already exist); returns true on a successful save.
func openServerConfigEditor(parent ui.Parent, pSrv *config.ServerConf, pPath *string) bool {
	dlg := ui.NewModal(parent, ui.OptsModal().Title(i18n.T("frps Server Settings")).Size(ui.Dpi(470, 300)))
	staticBg(dlg, win.HBRUSH(co.COLOR_BTNFACE+1))

	form, y := buildServerForm(dlg, *pSrv, 12)
	btnSave := ui.NewButton(dlg, ui.OptsButton().Text(i18n.T("&Save")).Position(ui.Dpi(140, y)))
	btnCancel := ui.NewButton(dlg, ui.OptsButton().Text(i18n.T("&Cancel")).Position(ui.Dpi(260, y)))

	saved := false
	btnSave.On().BnClicked(func() {
		s, err := form.read()
		if err != nil {
			dlg.Hwnd().MessageBox(err.Error(), "EasyXTCP", co.MB_ICONWARNING)
			return
		}
		path := *pPath
		if path == "" {
			path = "server.toml"
		}
		if err := writeServerFile(path, s); err != nil {
			dlg.Hwnd().MessageBox(err.Error(), "EasyXTCP", co.MB_ICONERROR)
			return
		}
		*pSrv, *pPath = s, path
		saved = true
		// Close via WM_CLOSE: goes through the Modal default handling (restores parent window enable + destroys),
		// calling DestroyWindow directly skips the restore, leaving the parent permanently disabled and looking frozen.
		_, _ = dlg.Hwnd().SendMessage(co.WM_CLOSE, 0, 0)
	})
	btnCancel.On().BnClicked(func() {
		_, _ = dlg.Hwnd().SendMessage(co.WM_CLOSE, 0, 0)
	})

	dlg.ShowModal()
	return saved
}
