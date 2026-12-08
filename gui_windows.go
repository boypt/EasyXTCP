//go:build windows

package main

import (
	"fmt"
	"runtime"
	"strconv"
	"time"

	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/ui"
	"github.com/rodrigocfd/windigo/win"
	"xfrp/internal/config"
	"xfrp/internal/frpc"
	"xfrp/internal/share"
)

// Windows 原生 GUI（windigo）。界面保持简单：
// 上半填目标/分享码，下半按钮操作，底部状态栏显示 frpc 状态。
// 服务器只有 server.toml 里的一台；关闭窗口即停止转发（WmClose 里 Stop）。
func runGui() {
	runtime.LockOSThread()

	srv, srvPath, err := config.LoadServerWithPath()
	if err != nil {
		// 无初始 server.toml：先弹首次配置引导，配好后再进主界面。
		win.HWND(0).MessageBox("未找到 server.toml，请先配置 frps 服务器信息。", "xfrp 首次配置", co.MB_ICONINFORMATION)
		runServerSetup()
		var err2 error
		srv, srvPath, err2 = config.LoadServerWithPath()
		if err2 != nil {
			win.HWND(0).MessageBox(err2.Error(), "xfrp 启动失败", co.MB_ICONERROR)
			return
		}
	}

	wnd := ui.NewMain(
		ui.OptsMain().
			Title(fmt.Sprintf("xfrp 包装终端 - %s:%d", srv.ServerAddr, srv.ServerPort)).
			Center(true).
			Size(ui.Dpi(520, 400)),
	)

	ui.NewStatic(wnd, ui.OptsStatic().Text("目标地址").Position(ui.Dpi(10, 14)))
	txtTarget := ui.NewEdit(wnd, ui.OptsEdit().Position(ui.Dpi(90, 12)).Width(ui.DpiX(150)))
	txtTarget.SetText("127.0.0.1")

	ui.NewStatic(wnd, ui.OptsStatic().Text("目标端口").Position(ui.Dpi(260, 14)))
	txtTargetPort := ui.NewEdit(wnd, ui.OptsEdit().Position(ui.Dpi(330, 12)).Width(ui.DpiX(80)))
	txtTargetPort.SetText("3389")

	ui.NewStatic(wnd, ui.OptsStatic().Text("分享码").Position(ui.Dpi(10, 48)))
	txtCode := ui.NewEdit(wnd, ui.OptsEdit().Position(ui.Dpi(90, 46)).Width(ui.DpiX(400)))

	ui.NewStatic(wnd, ui.OptsStatic().Text("本地监听端口").Position(ui.Dpi(10, 82)))
	txtBind := ui.NewEdit(wnd, ui.OptsEdit().Position(ui.Dpi(90, 80)).Width(ui.DpiX(80)))
	txtBind.SetText("6000")

	ui.NewStatic(wnd, ui.OptsStatic().Text("P2P监听端口").Position(ui.Dpi(260, 82)))
	txtP2P := ui.NewEdit(wnd, ui.OptsEdit().Position(ui.Dpi(330, 80)).Width(ui.DpiX(80)))
	txtP2P.SetText("6001")

	btnShare := ui.NewButton(wnd, ui.OptsButton().Text("受控端:生成分享").Position(ui.Dpi(10, 120)))
	btnVisit := ui.NewButton(wnd, ui.OptsButton().Text("控制端:连接").Position(ui.Dpi(150, 120)))
	btnStop := ui.NewButton(wnd, ui.OptsButton().Text("停止").Position(ui.Dpi(290, 120)))
	btnStatus := ui.NewButton(wnd, ui.OptsButton().Text("刷新状态").Position(ui.Dpi(380, 120)))
	btnConfig := ui.NewButton(wnd, ui.OptsButton().Text("服务器配置").Position(ui.Dpi(10, 152)))

	lblStatus := ui.NewStatic(wnd, ui.OptsStatic().Text("就绪").Position(ui.Dpi(10, 186)))
	txtLog := ui.NewEdit(wnd, ui.OptsEdit().Position(ui.Dpi(10, 216)).Width(ui.DpiX(480)))

	mgr := &frpc.Manager{}
	mgr.OnLog = func(line string) { txtLog.SetText(line) }
	setStatus := func(s string) { lblStatus.Hwnd().SetWindowText("状态: " + s) }

	// 关闭窗口即停止转发，不驻留后台。
	wnd.On().WmClose(func() { mgr.Stop() })

	btnShare.On().BnClicked(func() {
		port, err := strconv.Atoi(txtTargetPort.Text())
		if err != nil {
			wnd.Hwnd().MessageBox("目标端口无效", "xfrp", co.MB_ICONWARNING)
			return
		}
		stcpName, xtcpName := share.RandomProxyPair()
		secret := share.RandomSecret()
		web := config.WebUI{Port: 7400, User: "admin", Password: share.RandomPassword()}
		toml := config.FrpcTomlShareDual(srv, stcpName, xtcpName, secret, txtTarget.Text(), port, web)
		if err := config.WriteFile("frpc-share.toml", toml); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		code := share.ShareInfo{V: 2, Addr: srv.ServerAddr, Port: srv.ServerPort, Name: stcpName, XName: xtcpName, Key: secret}.Encode()
		txtCode.SetText(code)
		mgr.ConfPath = "frpc-share.toml"
		mgr.WebAddr, mgr.WebUser, mgr.WebPass = "127.0.0.1:7400", web.User, web.Password
		mgr.VisitorName, mgr.BindAddr = "", ""
		mgr.XtcpVisitor, mgr.XtcpBind = "", ""
		if err := mgr.Start(); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		setStatus(fmt.Sprintf("受控端运行中 %s + %s", stcpName, xtcpName))
	})

	btnVisit.On().BnClicked(func() {
		info, err := share.Decode(txtCode.Text())
		if err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONWARNING)
			return
		}
		bindPort, err := strconv.Atoi(txtBind.Text())
		if err != nil {
			wnd.Hwnd().MessageBox("本地监听端口无效", "xfrp", co.MB_ICONWARNING)
			return
		}
		srv2 := srv
		// 分享码自带 frps 地址/端口；与 server.toml 同一台时两者一致，
		// 若不一致则信任分享码（同一套 frps）。
		srv2.ServerAddr, srv2.ServerPort = info.Addr, info.Port
		web := config.WebUI{Port: 7401, User: "admin", Password: share.RandomPassword()}
		stcpVisitor := info.Name + "_visitor"
		stcpBind := "127.0.0.1:" + strconv.Itoa(bindPort)
		var toml, xtcpVisitor, xtcpBind string
		if info.XName == "" {
			// V1 分享码：仅 STCP。
			toml = config.FrpcTomlVisitor(srv2, stcpVisitor, info.Name, info.Key, "127.0.0.1", bindPort, web)
		} else {
			p2pPort, err := strconv.Atoi(txtP2P.Text())
			if err != nil {
				wnd.Hwnd().MessageBox("P2P监听端口无效", "xfrp", co.MB_ICONWARNING)
				return
			}
			xtcpVisitor = info.XName + "_visitor"
			xtcpBind = "127.0.0.1:" + strconv.Itoa(p2pPort)
			toml = config.FrpcTomlVisitDual(srv2, stcpVisitor, xtcpVisitor, info.Name, info.XName, info.Key, "127.0.0.1", bindPort, "127.0.0.1", p2pPort, web)
		}
		if err := config.WriteFile("frpc-visitor.toml", toml); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		mgr.ConfPath = "frpc-visitor.toml"
		mgr.WebAddr, mgr.WebUser, mgr.WebPass = "127.0.0.1:7401", web.User, web.Password
		mgr.VisitorName = stcpVisitor
		mgr.BindAddr = stcpBind
		mgr.XtcpVisitor = xtcpVisitor
		mgr.XtcpBind = xtcpBind
		if err := mgr.Start(); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		if xtcpVisitor == "" {
			setStatus(fmt.Sprintf("控制端运行中，本地 %s（仅STCP）", stcpBind))
			return
		}
		setStatus(fmt.Sprintf("控制端运行中，正在探测P2P（%s）…", xtcpBind))
		// 后台探测 XTCP 打洞：等登录后多次实拨，出结果后弹窗建议二选一。
		go func(m *frpc.Manager, wndHwnd win.HWND, p2p, relay string) {
			if !m.WaitLogin(15 * time.Second) {
				setStatus("frpc 未登录，XTCP 探测延后；先用 STCP 中转 " + relay)
				return
			}
			for i := 0; i < 10; i++ {
				if m.ProbeXtcp(2 * time.Second) {
					break
				}
				time.Sleep(2 * time.Second)
			}
			rec := m.Recommend()
			setStatus(rec)
			wndHwnd.MessageBox(rec, "xfrp 打洞结果", co.MB_ICONINFORMATION)
		}(mgr, wnd.Hwnd(), xtcpBind, stcpBind)
	})

	btnStop.On().BnClicked(func() {
		mgr.Stop()
		setStatus("已停止")
	})

	btnConfig.On().BnClicked(func() {
		if openServerConfigEditor(wnd, &srv, &srvPath) {
			wnd.Hwnd().SetWindowText(fmt.Sprintf("xfrp 包装终端 - %s:%d", srv.ServerAddr, srv.ServerPort))
			setStatus("服务器配置已保存到 " + srvPath)
		}
	})

	btnStatus.On().BnClicked(func() {
		st, err := mgr.QueryStatus()
		if err != nil {
			setStatus("未知: " + err.Error())
			return
		}
		if len(st) > 200 {
			st = st[:200] + "..."
		}
		setStatus(st)
	})

	wnd.RunAsMain()
}
