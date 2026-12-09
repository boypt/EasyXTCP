//go:build windows

package main

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/ui"
	"github.com/rodrigocfd/windigo/win"
	"xfrp/internal/config"
	"xfrp/internal/frpc"
	"xfrp/internal/share"
)

// guiShareDest 受控端页一个目的地：目标 + 一组 STCP/XTCP + 分享码。
type guiShareDest struct {
	target string
	lip    string
	lport  int
	stcp   string
	xtcp   string
	secret string
	code   string
}

// guiVisitEntry 控制端页一个连接：分享码解出的信息 + 分配的一对本地端口。
type guiVisitEntry struct {
	code        string
	name        string // STCP proxy 名（列表显示）
	xtcpName    string // 可为空（V1 纯 STCP）
	key         string
	addr        string
	port        int
	stcpBind    string
	xtcpBind    string // 可为空
	stcpVisitor string
	xtcpVisitor string // 可为空
}

func (d *guiShareDest) shareInfo(srv config.ServerConf) share.ShareInfo {
	return share.ShareInfo{V: 2, Addr: srv.ServerAddr, Port: srv.ServerPort, Name: d.stcp, XName: d.xtcp, Key: d.secret}
}

// Windows 原生 GUI（windigo）：Tab 分页隔离受控端/控制端。
// 受控端页可添加多个目的地，共用一个 frpc 进程（一个 toml，多组 proxies）。
// 服务器只有 server.toml 里的一台；关闭窗口即停止转发（WmClose 里 Stop + 销毁窗口，不驻留后台）。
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
			Size(ui.Dpi(640, 550)),
	)

	mgr := &frpc.Manager{}
	var closed atomic.Bool
	var role string // "" | "share" | "visit"：单 frpc 进程一次只跑一种角色
	var dests []guiShareDest
	var visits []guiVisitEntry
	var txtLog *ui.Edit
	var lblStatus *ui.Static

	mgr.OnLog = func(line string) { txtLog.SetText(line) }
	setStatus := func(s string) { lblStatus.Hwnd().SetWindowText("状态: " + s) }

	// 关闭窗口即停转发并退出：必须显式销毁窗口，
	// 否则注册 WmClose 后 windigo 不再走 DefWindowProc，X 会点不动。
	wnd.On().WmClose(func() {
		closed.Store(true)
		mgr.Stop()
		_ = wnd.Hwnd().DestroyWindow()
	})

	stopAll := func() {
		mgr.Stop()
		mgr.Pairs = nil
		role = ""
		setStatus("已停止")
	}

	setTitle := func() {
		wnd.Hwnd().SetWindowText(fmt.Sprintf("xfrp 包装终端 - %s:%d", srv.ServerAddr, srv.ServerPort))
	}

	// ===== Tab 分页：受控端 / 控制端 =====
	tabs := ui.NewTab(wnd, ui.OptsTab().Position(ui.Dpi(10, 10)).Size(ui.Dpi(610, 380)).Titles("受控端", "控制端"))
	sharePage := tabs.Item(0).Child()
	visitPage := tabs.Item(1).Child()

	// ===== 受控端页：多目的地列表 =====
	ui.NewStatic(sharePage, ui.OptsStatic().Text("目标地址").Position(ui.Dpi(20, 22)))
	txtTarget := ui.NewEdit(sharePage, ui.OptsEdit().Position(ui.Dpi(100, 20)).Width(ui.DpiX(150)).Text("127.0.0.1"))

	ui.NewStatic(sharePage, ui.OptsStatic().Text("目标端口").Position(ui.Dpi(270, 22)))
	txtTargetPort := ui.NewEdit(sharePage, ui.OptsEdit().Position(ui.Dpi(350, 20)).Width(ui.DpiX(70)).Text("3389"))

	btnAdd := ui.NewButton(sharePage, ui.OptsButton().Text("添加目的地").Position(ui.Dpi(440, 18)))

	lvDests := ui.NewListView(sharePage, ui.OptsListView().
		Position(ui.Dpi(20, 52)).Size(ui.Dpi(570, 150)).
		CtrlExStyle(co.LVS_EX_FULLROWSELECT|co.LVS_EX_GRIDLINES))
	// 注意：列必须在控件 HWND 建好后加（即用户能点到按钮时），
	// 否则零句柄 SendMessage 返回 (0,nil)，AddCol 静默丢失，
	// 之后第一个 AddItem 必 panic（windigo 失败即 panic），进程直接消失。
	// 不要在 RunAsMain 之前调 AddCol/AddItem。
	destColsAdded := false
	ensureDestCols := func() {
		if destColsAdded {
			return
		}
		lvDests.AddCol("目标", 180)
		lvDests.AddCol("STCP", 190)
		lvDests.AddCol("XTCP", 190)
		destColsAdded = true
	}

	btnDel := ui.NewButton(sharePage, ui.OptsButton().Text("删除所选").Position(ui.Dpi(20, 208)))
	btnShareStart := ui.NewButton(sharePage, ui.OptsButton().Text("生成并启动").Position(ui.Dpi(140, 208)))
	btnShareStop := ui.NewButton(sharePage, ui.OptsButton().Text("停止").Position(ui.Dpi(280, 208)))

	ui.NewStatic(sharePage, ui.OptsStatic().Text("选中目的地的分享码（复制发给控制端）").Position(ui.Dpi(20, 244)))
	txtShareCode := ui.NewEdit(sharePage, ui.OptsEdit().
		Position(ui.Dpi(20, 264)).Width(ui.DpiX(570)).Height(ui.DpiY(72)).
		CtrlStyle(co.ES_MULTILINE|co.ES_AUTOVSCROLL|co.ES_READONLY).
		WndStyle(co.WS_CHILD|co.WS_VISIBLE|co.WS_TABSTOP|co.WS_GROUP|co.WS_VSCROLL|co.WS_BORDER))

	// ===== 控制端页：多个连接（每个分享码一对本地端口）=====
	ui.NewStatic(visitPage, ui.OptsStatic().Text("分享码").Position(ui.Dpi(20, 22)))
	txtCode := ui.NewEdit(visitPage, ui.OptsEdit().Position(ui.Dpi(100, 20)).Width(ui.DpiX(380)))
	btnAddVisit := ui.NewButton(visitPage, ui.OptsButton().Text("添加连接").Position(ui.Dpi(495, 18)))

	ui.NewStatic(visitPage, ui.OptsStatic().Text("本地监听端口").Position(ui.Dpi(20, 56)))
	txtBind := ui.NewEdit(visitPage, ui.OptsEdit().Position(ui.Dpi(130, 54)).Width(ui.DpiX(80)).Text("6000"))

	ui.NewStatic(visitPage, ui.OptsStatic().Text("P2P监听端口").Position(ui.Dpi(250, 56)))
	txtP2P := ui.NewEdit(visitPage, ui.OptsEdit().Position(ui.Dpi(340, 54)).Width(ui.DpiX(80)).Text("6001"))

	lvVisits := ui.NewListView(visitPage, ui.OptsListView().
		Position(ui.Dpi(20, 86)).Size(ui.Dpi(570, 105)).
		CtrlExStyle(co.LVS_EX_FULLROWSELECT|co.LVS_EX_GRIDLINES))
	// 列延迟到首次添加时建，原因见 lvDests 处注释。
	visitColsAdded := false
	ensureVisitCols := func() {
		if visitColsAdded {
			return
		}
		lvVisits.AddCol("分享名", 200)
		lvVisits.AddCol("STCP监听", 170)
		lvVisits.AddCol("XTCP监听", 170)
		visitColsAdded = true
	}

	btnDelVisit := ui.NewButton(visitPage, ui.OptsButton().Text("删除所选").Position(ui.Dpi(20, 198)))
	btnConnect := ui.NewButton(visitPage, ui.OptsButton().Text("连接全部").Position(ui.Dpi(140, 198)))
	btnVisitStop := ui.NewButton(visitPage, ui.OptsButton().Text("停止").Position(ui.Dpi(280, 198)))
	ui.NewStatic(visitPage, ui.OptsStatic().Text("每个分享码占一对本地端口；添加后端口自动+2。连接后逐个探测 P2P。").Position(ui.Dpi(20, 232)))

	ui.NewStatic(visitPage, ui.OptsStatic().Text("选中连接的映射（配置 ↔ 本地端口）").Position(ui.Dpi(20, 254)))
	txtVisitMap := ui.NewEdit(visitPage, ui.OptsEdit().
		Position(ui.Dpi(20, 272)).Width(ui.DpiX(570)).Height(ui.DpiY(68)).
		CtrlStyle(co.ES_MULTILINE|co.ES_AUTOVSCROLL|co.ES_READONLY).
		WndStyle(co.WS_CHILD|co.WS_VISIBLE|co.WS_TABSTOP|co.WS_GROUP|co.WS_VSCROLL|co.WS_BORDER))

	// ===== 主窗口底部：配置 / 状态 / 日志 =====
	btnConfig := ui.NewButton(wnd, ui.OptsButton().Text("服务器配置").Position(ui.Dpi(10, 400)))
	btnStatus := ui.NewButton(wnd, ui.OptsButton().Text("刷新状态").Position(ui.Dpi(150, 400)))

	lblStatus = ui.NewStatic(wnd, ui.OptsStatic().Text("就绪").Position(ui.Dpi(10, 436)))
	txtLog = ui.NewEdit(wnd, ui.OptsEdit().Position(ui.Dpi(10, 460)).Width(ui.DpiX(610)))

	btnAdd.On().BnClicked(func() {
		if role == "share" {
			wnd.Hwnd().MessageBox("受控端运行中，请先停止再增删目的地。", "xfrp", co.MB_ICONWARNING)
			return
		}
		host := strings.TrimSpace(txtTarget.Text())
		if host == "" {
			wnd.Hwnd().MessageBox("目标地址不能为空", "xfrp", co.MB_ICONWARNING)
			return
		}
		port, err := strconv.Atoi(strings.TrimSpace(txtTargetPort.Text()))
		if err != nil || port < 1 || port > 65535 {
			wnd.Hwnd().MessageBox("目标端口应为 1-65535", "xfrp", co.MB_ICONWARNING)
			return
		}
		target := fmt.Sprintf("%s:%d", host, port)
		for _, d := range dests {
			if d.target == target {
				wnd.Hwnd().MessageBox("该目的地已在列表中", "xfrp", co.MB_ICONWARNING)
				return
			}
		}
		stcp, xtcp := share.RandomProxyPair()
		d := guiShareDest{target: target, lip: host, lport: port, stcp: stcp, xtcp: xtcp, secret: share.RandomSecret()}
		d.code = d.shareInfo(srv).Encode()
		dests = append(dests, d)
		ensureDestCols()
		lvDests.AddItem(target, stcp, xtcp)
		setStatus(fmt.Sprintf("已添加 %s（共 %d 个），点“生成并启动”生效", target, len(dests)))
	})

	lvDests.On().LvnItemChanged(func(_ *win.NMLISTVIEW) {
		if closed.Load() {
			return
		}
		sel := lvDests.SelectedItems()
		if len(sel) == 0 {
			return
		}
		if i := sel[0].Index(); i >= 0 && i < len(dests) {
			txtShareCode.SetText(dests[i].code)
		}
	})

	// visitMapText 把选中连接的“配置 ↔ 本地端口”映射拼成多行文本。
	visitMapText := func(v guiVisitEntry) string {
		var b strings.Builder
		b.WriteString("分享名：" + v.name + "\n")
		b.WriteString(fmt.Sprintf("指向服务器：%s:%d\n", v.addr, v.port))
		b.WriteString("STCP 中转监听：" + v.stcpBind + " → 对端目标\n")
		if v.xtcpBind != "" {
			b.WriteString("XTCP 直连监听：" + v.xtcpBind + "（打洞成功后优先用）\n")
		} else {
			b.WriteString("XTCP 直连监听：—（旧分享码，仅 STCP）\n")
		}
		b.WriteString("分享码：" + v.code)
		return b.String()
	}

	lvVisits.On().LvnItemChanged(func(_ *win.NMLISTVIEW) {
		if closed.Load() {
			return
		}
		sel := lvVisits.SelectedItems()
		if len(sel) == 0 {
			return
		}
		if i := sel[0].Index(); i >= 0 && i < len(visits) {
			txtVisitMap.SetText(visitMapText(visits[i]))
		}
	})

	btnDel.On().BnClicked(func() {
		if role == "share" {
			wnd.Hwnd().MessageBox("受控端运行中，请先停止再增删目的地。", "xfrp", co.MB_ICONWARNING)
			return
		}
		sel := lvDests.SelectedItems()
		if len(sel) == 0 {
			wnd.Hwnd().MessageBox("请先在列表中选中一个目的地", "xfrp", co.MB_ICONWARNING)
			return
		}
		i := sel[0].Index()
		sel[0].Delete()
		dests = append(dests[:i], dests[i+1:]...)
		txtShareCode.SetText("")
		setStatus(fmt.Sprintf("已删除，剩余 %d 个", len(dests)))
	})

	btnShareStart.On().BnClicked(func() {
		if role != "" {
			wnd.Hwnd().MessageBox("请先停止当前转发再启动", "xfrp", co.MB_ICONWARNING)
			return
		}
		if len(dests) == 0 {
			wnd.Hwnd().MessageBox("请先添加至少一个目的地", "xfrp", co.MB_ICONWARNING)
			return
		}
		sd := make([]config.ShareDest, 0, len(dests))
		for _, d := range dests {
			sd = append(sd, config.ShareDest{StcpName: d.stcp, XtcpName: d.xtcp, SecretKey: d.secret, LocalIP: d.lip, LocalPort: d.lport})
		}
		web := config.WebUI{Port: 7400, User: "admin", Password: share.RandomPassword()}
		if err := config.WriteFile("frpc-share.toml", config.FrpcTomlShareMulti(srv, sd, web)); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		mgr.ConfPath = "frpc-share.toml"
		mgr.WebAddr, mgr.WebUser, mgr.WebPass = "127.0.0.1:7400", web.User, web.Password
		mgr.Pairs = nil
		if err := mgr.Start(); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		role = "share"
		setStatus(fmt.Sprintf("受控端运行中 %d 个目的地", len(dests)))
	})

	btnShareStop.On().BnClicked(func() { stopAll() })

	btnAddVisit.On().BnClicked(func() {
		if role != "" {
			wnd.Hwnd().MessageBox("请先停止当前转发再增删连接。", "xfrp", co.MB_ICONWARNING)
			return
		}
		info, err := share.Decode(txtCode.Text())
		if err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONWARNING)
			return
		}
		for _, v := range visits {
			if v.name == info.Name {
				wnd.Hwnd().MessageBox("该分享码已在列表中", "xfrp", co.MB_ICONWARNING)
				return
			}
		}
		bindPort, err := strconv.Atoi(strings.TrimSpace(txtBind.Text()))
		if err != nil || bindPort < 1 || bindPort > 65535 {
			wnd.Hwnd().MessageBox("本地监听端口应为 1-65535", "xfrp", co.MB_ICONWARNING)
			return
		}
		stcpBind := "127.0.0.1:" + strconv.Itoa(bindPort)
		xtcpBind := ""
		p2pPort := 0
		if info.XName != "" {
			p2pPort, err = strconv.Atoi(strings.TrimSpace(txtP2P.Text()))
			if err != nil || p2pPort < 1 || p2pPort > 65535 {
				wnd.Hwnd().MessageBox("P2P监听端口应为 1-65535", "xfrp", co.MB_ICONWARNING)
				return
			}
			if p2pPort == bindPort {
				wnd.Hwnd().MessageBox("P2P 端口不能与本地监听端口相同", "xfrp", co.MB_ICONWARNING)
				return
			}
			xtcpBind = "127.0.0.1:" + strconv.Itoa(p2pPort)
		}
		for _, v := range visits {
			if v.stcpBind == stcpBind || (xtcpBind != "" && (v.stcpBind == xtcpBind || v.xtcpBind == xtcpBind || v.xtcpBind == stcpBind)) {
				wnd.Hwnd().MessageBox("端口与已有连接冲突，请换一对空闲端口", "xfrp", co.MB_ICONWARNING)
				return
			}
		}
		e := guiVisitEntry{code: strings.TrimSpace(txtCode.Text()), name: info.Name, xtcpName: info.XName,
			key: info.Key, addr: info.Addr, port: info.Port,
			stcpBind: stcpBind, xtcpBind: xtcpBind,
			stcpVisitor: info.Name + "_visitor"}
		if info.XName != "" {
			e.xtcpVisitor = info.XName + "_visitor"
		}
		visits = append(visits, e)
		ensureVisitCols()
		xShow := xtcpBind
		if xShow == "" {
			xShow = "—"
		}
		lvVisits.AddItem(info.Name, stcpBind, xShow)
		txtCode.SetText("")
		// 下一组端口自动+2，可手动改。
		txtBind.SetText(strconv.Itoa(bindPort + 2))
		if p2pPort != 0 {
			txtP2P.SetText(strconv.Itoa(p2pPort + 2))
		}
		setStatus(fmt.Sprintf("已添加 %s（共 %d 个），点“连接全部”生效", info.Name, len(visits)))
	})

	btnDelVisit.On().BnClicked(func() {
		if role != "" {
			wnd.Hwnd().MessageBox("请先停止当前转发再增删连接。", "xfrp", co.MB_ICONWARNING)
			return
		}
		sel := lvVisits.SelectedItems()
		if len(sel) == 0 {
			wnd.Hwnd().MessageBox("请先在列表中选中一个连接", "xfrp", co.MB_ICONWARNING)
			return
		}
		i := sel[0].Index()
		sel[0].Delete()
		visits = append(visits[:i], visits[i+1:]...)
		txtVisitMap.SetText("")
		setStatus(fmt.Sprintf("已删除，剩余 %d 个", len(visits)))
	})

	btnConnect.On().BnClicked(func() {
		if role != "" {
			wnd.Hwnd().MessageBox("请先停止当前转发再连接", "xfrp", co.MB_ICONWARNING)
			return
		}
		if len(visits) == 0 {
			wnd.Hwnd().MessageBox("请先添加至少一个分享码", "xfrp", co.MB_ICONWARNING)
			return
		}
		// 一个 frpc 只能连一台 frps：多个分享码须同源。
		srv2 := srv
		srv2.ServerAddr, srv2.ServerPort = visits[0].addr, visits[0].port
		for _, v := range visits[1:] {
			if v.addr != srv2.ServerAddr || v.port != srv2.ServerPort {
				wnd.Hwnd().MessageBox("多个分享码须来自同一台 frps 服务器", "xfrp", co.MB_ICONWARNING)
				return
			}
		}
		web := config.WebUI{Port: 7401, User: "admin", Password: share.RandomPassword()}
		entries := make([]config.VisitEntry, 0, len(visits))
		pairs := make([]frpc.VisitorPair, 0, len(visits))
		for _, v := range visits {
			bindHost, bindPort := splitHostPort(v.stcpBind)
			e := config.VisitEntry{StcpVisitor: v.stcpVisitor, XtcpVisitor: v.xtcpVisitor,
				StcpServer: v.name, XtcpServer: v.xtcpName, SecretKey: v.key,
				BindAddr: bindHost, StcpPort: bindPort}
			if v.xtcpBind != "" {
				xHost, xPort := splitHostPort(v.xtcpBind)
				e.XtcpAddr, e.XtcpPort = xHost, xPort
			}
			entries = append(entries, e)
			pairs = append(pairs, frpc.VisitorPair{Name: v.stcpVisitor, BindAddr: v.stcpBind, XtcpName: v.xtcpVisitor, XtcpBind: v.xtcpBind})
		}
		if err := config.WriteFile("frpc-visitor.toml", config.FrpcTomlVisitMulti(srv2, entries, web)); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		mgr.ConfPath = "frpc-visitor.toml"
		mgr.WebAddr, mgr.WebUser, mgr.WebPass = "127.0.0.1:7401", web.User, web.Password
		mgr.Pairs = pairs
		if err := mgr.Start(); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		role = "visit"
		setStatus(fmt.Sprintf("控制端运行中 %d 个连接，正在逐个探测P2P…", len(pairs)))
		// 后台逐个探测 XTCP 打洞：等登录后多次实拨，出结果后弹窗建议二选一。
		go func(m *frpc.Manager, n int) {
			if !m.WaitLogin(15 * time.Second) {
				if closed.Load() {
					return
				}
				setStatus("frpc 未登录，XTCP 探测延后；先用 STCP 中转地址。")
				return
			}
			var wg sync.WaitGroup
			for i := 0; i < n; i++ {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					for j := 0; j < 10; j++ {
						if m.ProbePairXtcp(idx, 2*time.Second) {
							return
						}
						time.Sleep(2 * time.Second)
					}
				}(i)
			}
			wg.Wait()
			if closed.Load() {
				return
			}
			rec := m.Recommend()
			setStatus(rec)
			wnd.Hwnd().MessageBox(rec, "xfrp 打洞结果", co.MB_ICONINFORMATION)
		}(mgr, len(pairs))
	})

	btnVisitStop.On().BnClicked(func() { stopAll() })

	btnConfig.On().BnClicked(func() {
		if openServerConfigEditor(wnd, &srv, &srvPath) {
			setTitle()
			// 服务器变了，已添加目的地的分享码重编（名字密钥不变，只换 frps 地址/端口）。
			for i := range dests {
				dests[i].code = dests[i].shareInfo(srv).Encode()
			}
			if sel := lvDests.SelectedItems(); len(sel) > 0 {
				if idx := sel[0].Index(); idx >= 0 && idx < len(dests) {
					txtShareCode.SetText(dests[idx].code)
				}
			}
			setStatus("服务器配置已保存到 " + srvPath)
		}
	})

	btnStatus.On().BnClicked(func() {
		if role == "" {
			setStatus("未运行")
			return
		}
		st, err := mgr.QueryStatus()
		if err != nil {
			setStatus("未知: " + err.Error())
			return
		}
		if len(st) > 500 {
			st = st[:500] + "..."
		}
		setStatus(st)
	})

	wnd.RunAsMain()
}
