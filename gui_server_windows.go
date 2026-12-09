//go:build windows

package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/ui"
	"xfrp/internal/config"
)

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
	f.addr = newRow("服务器地址", cur.ServerAddr, 300)
	f.port = newRow("服务器端口", portText(cur.ServerPort), 300)
	f.token = newRow("Token(无鉴权留空)", cur.Token, 300)

	ui.NewStatic(parent, ui.OptsStatic().Text("连接开关").Position(ui.Dpi(10, y+4)))
	check := co.BST_UNCHECKED
	if config.EffectiveTLS(cur) {
		check = co.BST_CHECKED
	}
	f.tls = ui.NewCheckBox(parent, ui.OptsCheckBox().Text("启用 TLS(与 frps 保持一致)").Position(ui.Dpi(140, y)).State(check))
	y += 32

	f.stun = newRow("STUN(可空)", cur.NatHoleStunServer, 300)

	ui.NewStatic(parent, ui.OptsStatic().Text("透传行 transport.*").Position(ui.Dpi(10, y+2)))
	ui.NewStatic(parent, ui.OptsStatic().Text("(一行一条)").Position(ui.Dpi(10, y+20)))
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
		return s, fmt.Errorf("服务器地址不能为空")
	}
	p, err := strconv.Atoi(strings.TrimSpace(f.port.Text()))
	if err != nil || p < 1 || p > 65535 {
		return s, fmt.Errorf("服务器端口应为 1-65535")
	}
	s.ServerPort = p
	s.Token = strings.TrimSpace(f.token.Text())
	s.TLSEnable = true // 默认开，ApplyTLS 按勾选收敛
	config.ApplyTLS(&s, f.tls.IsChecked())
	s.NatHoleStunServer = strings.TrimSpace(f.stun.Text())
	if s.NatHoleStunServer != "" && !strings.Contains(s.NatHoleStunServer, ":") {
		return s, fmt.Errorf("STUN 格式应为 host:port")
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
	dlg := ui.NewModal(parent, ui.OptsModal().Title("frps 服务器配置").Size(ui.Dpi(470, 400)))

	form, y := buildServerForm(dlg, *pSrv, 12)
	btnSave := ui.NewButton(dlg, ui.OptsButton().Text("保存").Position(ui.Dpi(140, y)))
	btnCancel := ui.NewButton(dlg, ui.OptsButton().Text("取消").Position(ui.Dpi(260, y)))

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

// runServerSetup 首次启动引导：无 server.toml 时独立小窗口，先配好服务器再进主界面。
func runServerSetup() {
	wnd := ui.NewMain(
		ui.OptsMain().
			Title("xfrp 首次配置 frps 服务器").
			Center(true).
			Size(ui.Dpi(470, 470)),
	)

	ui.NewStatic(wnd, ui.OptsStatic().Text("未找到 server.toml，请填写 frps 服务器信息，保存后继续。").Position(ui.Dpi(10, 12)))
	form, y := buildServerForm(wnd, config.ServerConf{TLSEnable: true}, 40)
	btnSave := ui.NewButton(wnd, ui.OptsButton().Text("保存并继续").Position(ui.Dpi(140, y)))

	btnSave.On().BnClicked(func() {
		s, err := form.read()
		if err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONWARNING)
			return
		}
		if err := writeServerFile("server.toml", s); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		_ = wnd.Hwnd().DestroyWindow()
	})

	wnd.RunAsMain()
}
