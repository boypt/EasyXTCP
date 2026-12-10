//go:build windows

package main

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"xfrp/internal/i18n"

	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/ui"
	"github.com/rodrigocfd/windigo/win"
	"xfrp/internal/config"
)

// staticBg 让 parent 下的文字标签用指定底色（须与父窗口底色一致）。
// 不用 DefWindowProc 默认白底，避免灰底上的白块；必须不透明绘制——
// 父窗口带 WS_CLIPCHILDREN，擦除会裁掉子控件区，透明标签切 Tab 必拖影（已踩坑）。
func staticBg(parent ui.Parent, brush win.HBRUSH) {
	parent.On().WmCtlColorStatic(func(p ui.WmCtlColor) win.HBRUSH {
		_, _ = p.Hdc().SetBkMode(co.BKMODE_TRANSPARENT)
		return brush
	})
}

// grayPage 把 Tab 子页刷成灰：页容器由 windigo 内部创建（改不了类刷），
// 用擦除消息刷成 COLOR_BTNFACE，跟主窗口统一；标签刷同步换灰（staticBg）。
// handler 在消息时才跑，RunAsMain 之前注册即可。
func grayPage(page *ui.Control) {
	page.On().WmEraseBkgnd(func(p ui.WmEraseBkgnd) int {
		if rc, err := page.Hwnd().GetClientRect(); err == nil {
			_, _ = p.Hdc().FillRect(&rc, win.HBRUSH(co.COLOR_BTNFACE+1))
		}
		return 1 // 已擦除，不再走默认白色擦除
	})
	staticBg(page, win.HBRUSH(co.COLOR_BTNFACE+1))
}

// serverForm 服务器配置表单控件组（Modal 编辑器与首次启动引导共用）。
type serverForm struct {
	addr   *ui.Edit
	port   *ui.Edit
	token  *ui.Edit
	tls    *ui.CheckBox
	stun   *ui.Edit
	extras *ui.Edit
}

// buildServerForm 在 parent 上从纵坐标 y0 起摆放：地址/端口/Token/TLS 开关/STUN/透传行。
// 返回表单与后续控件可用的起始纵坐标。
func buildServerForm(parent ui.Parent, cur config.ServerConf, y0 int) (*serverForm, int) {
	y := y0
	newRow := func(label, def string, width int) *ui.Edit {
		ui.NewStatic(parent, ui.OptsStatic().Text(label).Position(ui.Dpi(10, y+2)))
		// 控件 HWND 在父窗口创建时才生成：初值必须经 opts.Text 传入，
		// ShowModal/RunAsMain 之前调 SetText 会打在空句柄上而丢失。
		e := ui.NewEdit(parent, ui.OptsEdit().Position(ui.Dpi(140, y)).Width(ui.DpiX(width)).Text(def))
		y += 32
		return e
	}

	f := &serverForm{}
	f.addr = newRow(i18n.T("服务器地址", "Server address"), cur.ServerAddr, 300)
	f.port = newRow(i18n.T("服务器端口", "Server port"), portText(cur.ServerPort), 300)
	f.token = newRow(i18n.T("Token(无鉴权留空)", "Token (optional)"), cur.Token, 300)

	ui.NewStatic(parent, ui.OptsStatic().Text(i18n.T("连接开关", "Options")).Position(ui.Dpi(10, y+4)))
	check := co.BST_UNCHECKED
	if config.EffectiveTLS(cur) {
		check = co.BST_CHECKED
	}
	f.tls = ui.NewCheckBox(parent, ui.OptsCheckBox().Text(i18n.T("启用 TLS(与 frps 保持一致)", "Enable TLS (match frps)")).Position(ui.Dpi(140, y)).State(check))
	y += 32

	f.stun = newRow(i18n.T("STUN(可空)", "STUN (optional)"), cur.NatHoleStunServer, 300)

	ui.NewStatic(parent, ui.OptsStatic().Text(i18n.T("透传行 transport.*", "Extra transport lines")).Position(ui.Dpi(10, y+2)))
	ui.NewStatic(parent, ui.OptsStatic().Text(i18n.T("(一行一条)", "(one per line)")).Position(ui.Dpi(10, y+20)))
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

// read 校验并收敛表单输入为 ServerConf。
func (f *serverForm) read() (config.ServerConf, error) {
	var s config.ServerConf
	s.ServerAddr = strings.TrimSpace(f.addr.Text())
	if s.ServerAddr == "" {
		return s, errors.New(i18n.T("服务器地址不能为空", "Server address is required"))
	}
	p, err := strconv.Atoi(strings.TrimSpace(f.port.Text()))
	if err != nil || p < 1 || p > 65535 {
		return s, errors.New(i18n.T("服务器端口应为 1-65535", "Server port must be 1-65535"))
	}
	s.ServerPort = p
	s.Token = strings.TrimSpace(f.token.Text())
	s.TLSEnable = true // 默认开，ApplyTLS 按勾选收敛
	config.ApplyTLS(&s, f.tls.IsChecked())
	s.NatHoleStunServer = strings.TrimSpace(f.stun.Text())
	if s.NatHoleStunServer != "" && !strings.Contains(s.NatHoleStunServer, ":") {
		return s, errors.New(i18n.T("STUN 格式应为 host:port", "STUN format: host:port"))
	}
	for _, line := range strings.Split(strings.ReplaceAll(f.extras.Text(), "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			s.Extra = append(s.Extra, t)
		}
	}
	// 先整体校验一遍，拦截手写透传行的格式问题。
	if _, err := config.ParseServerToml(config.FormatServer(s)); err != nil {
		return s, err
	}
	return s, nil
}

// writeServerFile 校验后落盘 server.toml。
func writeServerFile(path string, s config.ServerConf) error {
	text := config.FormatServer(s)
	if _, err := config.ParseServerToml(text); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0600)
}

// openServerConfigEditor 打开服务器配置 Modal（父窗口需已创建），保存成功返回 true。
func openServerConfigEditor(parent ui.Parent, pSrv *config.ServerConf, pPath *string) bool {
	dlg := ui.NewModal(parent, ui.OptsModal().Title(i18n.T("frps 服务器配置", "frps Server Settings")).Size(ui.Dpi(470, 400)))
	staticBg(dlg, win.HBRUSH(co.COLOR_BTNFACE+1))

	form, y := buildServerForm(dlg, *pSrv, 12)
	btnSave := ui.NewButton(dlg, ui.OptsButton().Text(i18n.T("保存", "Save")).Position(ui.Dpi(140, y)))
	btnCancel := ui.NewButton(dlg, ui.OptsButton().Text(i18n.T("取消", "Cancel")).Position(ui.Dpi(260, y)))

	saved := false
	btnSave.On().BnClicked(func() {
		s, err := form.read()
		if err != nil {
			dlg.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONWARNING)
			return
		}
		path := *pPath
		if path == "" {
			path = "server.toml"
		}
		if err := writeServerFile(path, s); err != nil {
			dlg.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		*pSrv, *pPath = s, path
		saved = true
		// 经 WM_CLOSE 关闭：走 Modal 默认处理（恢复父窗口启用 + 销毁），
		// 直接 DestroyWindow 会跳过恢复，父窗口永久禁用、形如卡死。
		_, _ = dlg.Hwnd().SendMessage(co.WM_CLOSE, 0, 0)
	})
	btnCancel.On().BnClicked(func() {
		_, _ = dlg.Hwnd().SendMessage(co.WM_CLOSE, 0, 0)
	})

	dlg.ShowModal()
	return saved
}
