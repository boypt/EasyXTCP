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
	"xfrp/internal/i18n"
	"xfrp/internal/share"
)

// guiShareDest 受控端页一个目标：目标 + 一组 STCP/XTCP + 密钥。
// 分享码为全部目标共用一个（V3），由 encodeShareCode 统一生成。
type guiShareDest struct {
	target string
	lip    string
	lport  int
	stcp   string
	xtcp   string
	secret string
}

// encodeShareCode 把全部目标打成一个分享码（V3，一码多目标）。
// withXtcp 为 false 时 XName 留空（NAT 不适合打洞，只建 STCP）。
func encodeShareCode(srv config.ServerConf, dests []guiShareDest, withXtcp bool) string {
	infos := make([]share.ShareDestInfo, 0, len(dests))
	for _, d := range dests {
		xname := d.xtcp
		if !withXtcp {
			xname = ""
		}
		infos = append(infos, share.ShareDestInfo{Name: d.stcp, XName: xname, Key: d.secret, Target: d.target})
	}
	return share.ShareInfo{Addr: srv.ServerAddr, Port: srv.ServerPort, User: share.HostUser(), Dests: infos}.Encode()
}

// guiVisitEntry 控制端页一个连接：分享码解出的信息 + 分配的一对本地端口。
type guiVisitEntry struct {
	code        string
	name        string // STCP proxy 名（隧道标识，建 visitor 用）
	xtcpName    string // 可为空（V1 纯 STCP）
	target      string // 对端目标地址（列表显示，旧码缺省回退 name）
	user        string // 受控端用户（列表显示）
	key         string
	addr        string
	port        int
	stcpBind    string
	xtcpBind    string // 可为空
	stcpVisitor string
	xtcpVisitor string // 可为空
}

// display 列表展示用名：优先对端目标地址，旧码回退代理名。
func (v guiVisitEntry) display() string {
	if v.target != "" {
		return v.target
	}
	return v.name
}

// mainTitle 主窗口标题：未配置时显示占位，避免空地址拼出奇怪标题。
func mainTitle(srv config.ServerConf, srvPath string) string {
	if srvPath == "" {
		return i18n.T("xfrp端口远程映射（未配置服务器）", "xfrp Port Mapper (server not configured)")
	}
	return fmt.Sprintf(i18n.T("xfrp端口远程映射 - %s:%d", "xfrp Port Mapper - %s:%d"), srv.ServerAddr, srv.ServerPort)
}

// ensureMainVisible 首次显示时把主窗口钳回主屏可见区。
// 背景：windigo 的 Center(true) 经 GetCursorPos→MonitorFromPoint→GetMonitorInfo 算居中，
// 在 Win7 个别机器（显示器信息取不到/多屏负坐标布局）上会得到负坐标，窗口飞出屏幕、
// 左上角只露出一角。主屏尺寸经 GetSystemMetrics 取（Win7 必可用）；钳位后标题栏可见可拖。
func ensureMainVisible(hWnd win.HWND) {
	rc, err := hWnd.GetWindowRect()
	if err != nil {
		return
	}
	w, h := rc.Right-rc.Left, rc.Bottom-rc.Top
	scrW := win.GetSystemMetrics(co.SM_CXSCREEN)
	scrH := win.GetSystemMetrics(co.SM_CYSCREEN)
	x, y := rc.Left, rc.Top
	if w >= scrW {
		x = 0
	} else if x < 0 || x+w > scrW {
		x = (scrW - w) / 2
	}
	if h >= scrH {
		y = 0
	} else if y < 0 || y+h > scrH {
		y = (scrH - h) / 2
	}
	if x == rc.Left && y == rc.Top {
		return
	}
	_ = hWnd.SetWindowPos(win.HWND(0), win.POINT{X: x, Y: y}, win.SIZE{},
		co.SWP_NOSIZE|co.SWP_NOZORDER|co.SWP_NOACTIVATE)
}

// Windows 原生 GUI（windigo）：Tab 分页隔离受控端/控制端。
// 受控端页可添加多个目标，共用一个 frpc 进程（一个 toml，多组 proxies）。
// 服务器只有 server.toml 里的一台；关闭窗口即停止转发（WmClose 里 Stop + 销毁窗口，不驻留后台）。
func runGui() {
	runtime.LockOSThread()

	// 先建主窗口（创建路径唯一，避免多 Main 窗口导致的渲染差异）；
	// 无初始 server.toml 时，主窗口首次显示后自动弹出配置框引导填写。
	var srv config.ServerConf
	var srvPath string
	needSetup := false
	if s, p, err := config.LoadServerWithPath(); err != nil {
		needSetup = true
	} else {
		srv, srvPath = s, p
	}

	wnd := ui.NewMain(
		ui.OptsMain().
			Title(mainTitle(srv, srvPath)).
			Center(true).
			Size(ui.Dpi(640, 616)),
	)

	mgr := &frpc.Manager{}
	var closed atomic.Bool
	var role string // "" | "share" | "visit"：单 frpc 进程一次只跑一种角色
	var dests []guiShareDest
	var visits []guiVisitEntry
	var lvDests *ui.ListView
	var lvVisits *ui.ListView
	var shareRunning atomic.Bool
	var visitRunning atomic.Bool
	var txtLog *ui.Edit
	var lblStatus *ui.Static
	var logLines []string
	// 日志窗上限：最近 300 行（按行从旧往新丢），内存有界。

	// appendLog 往日志窗追加一行（调用方保证在 UI 线程，已在 UiThread 内）。
	appendLog := func(line string) {
		logLines = append(logLines, line)
		if len(logLines) > 300 {
			logLines = logLines[len(logLines)-300:]
		}
		if txtLog.Hwnd() == 0 {
			return
		}
		txtLog.SetText(strings.Join(logLines, "\r\n"))
		txtLog.SetSelection(1<<30, 1<<30)
		_, _ = txtLog.Hwnd().SendMessage(co.EM_SCROLLCARET, 0, 0)
	}

	// 日志窗只读多行：累积保留最近 300 行（总量再卡 32KB），钉住末尾，
	// 不接受焦点（无光标）。
	// frpc 日志泵跑在工作线程，UI 更新经 UiThread 回到 UI 线程，并显式滚到底。
	mgr.OnLog = func(line string) {
		line = frpc.StripANSI(line)
		wnd.UiThread(func() { appendLog(line) })
	}
	// setStatus 写状态栏并同步记一笔到日志窗（翻阅可追溯）；统一经 UiThread 回 UI 线程。
	setStatus := func(s string) {
		wnd.UiThread(func() {
			lblStatus.Hwnd().SetWindowText(i18n.T("状态: ", "Status: ") + s)
			appendLog(i18n.T("[状态] ", "[Status] ") + s)
		})
	}

	// 关闭窗口即停转发并退出：必须显式销毁窗口，
	// 否则注册 WmClose 后 windigo 不再走 DefWindowProc，X 会点不动。
	wnd.On().WmClose(func() {
		closed.Store(true)
		mgr.Stop()
		_ = wnd.Hwnd().DestroyWindow()
	})

	stopAll := func() {
		shareRunning.Store(false)
		visitRunning.Store(false)
		mgr.Stop()
		mgr.Pairs = nil
		role = ""
		for _, lv := range []struct {
			lv        *ui.ListView
			statusCol int
		}{{lvDests, 3}, {lvVisits, 4}} {
			if lv.lv != nil && lv.lv.Hwnd() != 0 {
				for i := 0; i < lv.lv.ItemCount(); i++ {
					lv.lv.Item(i).SetText(lv.statusCol, "—")
				}
			}
		}
		setStatus(i18n.T("已停止", "Stopped"))
	}

	setTitle := func() {
		wnd.Hwnd().SetWindowText(mainTitle(srv, srvPath))
	}

	// ===== Tab 分页：受控端 / 控制端 =====
	tabs := ui.NewTab(wnd, ui.OptsTab().Position(ui.Dpi(10, 10)).Size(ui.Dpi(610, 380)).Titles(i18n.T("受控端", "Host"), i18n.T("控制端", "Client")))
	sharePage := tabs.Item(0).Child()
	visitPage := tabs.Item(1).Child()

	// ===== 受控端页：多目标列表 =====
	ui.NewStatic(sharePage, ui.OptsStatic().Text(i18n.T("目标地址", "Target")).Position(ui.Dpi(20, 22)))
	txtTarget := ui.NewEdit(sharePage, ui.OptsEdit().Position(ui.Dpi(100, 20)).Width(ui.DpiX(150)).Text("127.0.0.1"))

	ui.NewStatic(sharePage, ui.OptsStatic().Text(i18n.T("目标端口", "Port")).Position(ui.Dpi(270, 22)))
	txtTargetPort := ui.NewEdit(sharePage, ui.OptsEdit().Position(ui.Dpi(350, 20)).Width(ui.DpiX(70)).Text("3389"))

	btnAdd := ui.NewButton(sharePage, ui.OptsButton().Text(i18n.T("添加目标", "Add")).Position(ui.Dpi(440, 18)))

	lvDests = ui.NewListView(sharePage, ui.OptsListView().
		Position(ui.Dpi(20, 52)).Size(ui.Dpi(570, 150)).
		CtrlExStyle(co.LVS_EX_FULLROWSELECT|co.LVS_EX_GRIDLINES))
	// 注意：列必须在控件 HWND 建好后加（即用户能点到按钮时），
	// 否则零句柄 SendMessage 返回 (0,nil)，AddCol 静默丢失，
	// 之后第一个 AddItem 必 panic（windigo 失败即 panic），进程直接消失。
	// 不要在 RunAsMain 之前调 AddCol/AddItem。
	// fitLastCol 最后一列拉宽到填满列表客户区，吃掉尾部空白列。
	// 行数变化致垂直滚动条显隐时客户区宽度会变，每次增删行后调一次；
	// 客户区不够宽时不动，避免把列压没。
	fitLastCol := func(lv *ui.ListView, last int) {
		if lv.Hwnd() == 0 || lv.ColCount() <= last {
			return
		}
		rc, err := lv.Hwnd().GetClientRect()
		if err != nil {
			return
		}
		w := int(rc.Right)
		for i := 0; i < last; i++ {
			w -= lv.Col(i).Width()
		}
		if w < 60 {
			return
		}
		lv.Col(last).SetWidth(w)
	}

	destColsAdded := false
	ensureDestCols := func() {
		if destColsAdded || lvDests.Hwnd() == 0 {
			return
		}
		lvDests.AddCol(i18n.T("目标", "Target"), 200)
		lvDests.AddCol(i18n.T("协议", "Proto"), 70)
		lvDests.AddCol(i18n.T("代理名", "Proxy"), 180)
		lvDests.AddCol(i18n.T("状态", "Status"), 120)
		destColsAdded = true
		fitLastCol(lvDests, 3)
	}

	// rebuildShareList 按目标重建受控端表（一目标两行：STCP/XTCP）。
	rebuildShareList := func() {
		lvDests.DeleteAllItems()
		for _, d := range dests {
			lvDests.AddItem(d.target, "STCP", d.stcp, "—")
			lvDests.AddItem(d.target, "XTCP", d.xtcp, "—")
		}
		fitLastCol(lvDests, 3)
	}

	// refreshShareTable 按行刷受控端各代理运行态（调用方保证在 UI 线程）。
	refreshShareTable := func() {
		if lvDests.Hwnd() == 0 {
			return
		}
		byName := map[string]frpc.ProxyState{}
		if states, err := mgr.ProxyStates(); err == nil {
			for _, p := range states {
				byName[p.Name] = p
			}
		}
		for i, d := range dests {
			if ps, ok := byName[d.stcp]; ok && 2*i < lvDests.ItemCount() {
				lvDests.Item(2*i).SetText(3, ps.RowText())
			}
			if ps, ok := byName[d.xtcp]; ok && 2*i+1 < lvDests.ItemCount() {
				lvDests.Item(2*i+1).SetText(3, ps.RowText())
			}
		}
	}

	btnDel := ui.NewButton(sharePage, ui.OptsButton().Text(i18n.T("删除所选", "Delete")).Position(ui.Dpi(20, 208)))
	btnShareStart := ui.NewButton(sharePage, ui.OptsButton().Text(i18n.T("启动", "Start")).Position(ui.Dpi(140, 208)))
	btnShareStop := ui.NewButton(sharePage, ui.OptsButton().Text(i18n.T("停止", "Stop")).Position(ui.Dpi(502, 208)))

	ui.NewStatic(sharePage, ui.OptsStatic().Text(i18n.T("分享码", "Share code")).Position(ui.Dpi(20, 244)))
	txtShareCode := ui.NewEdit(sharePage, ui.OptsEdit().
		Position(ui.Dpi(20, 264)).Width(ui.DpiX(570)).Height(ui.DpiY(72)).
		CtrlStyle(co.ES_MULTILINE|co.ES_AUTOVSCROLL|co.ES_READONLY).
		WndStyle(co.WS_CHILD|co.WS_VISIBLE|co.WS_TABSTOP|co.WS_GROUP|co.WS_VSCROLL|co.WS_BORDER))

	// ===== 控制端页：多个连接（每个分享码一对本地端口）=====
	ui.NewStatic(visitPage, ui.OptsStatic().Text(i18n.T("分享码", "Share code")).Position(ui.Dpi(20, 22)))
	txtCode := ui.NewEdit(visitPage, ui.OptsEdit().Position(ui.Dpi(100, 20)).Width(ui.DpiX(380)))
	btnAddVisit := ui.NewButton(visitPage, ui.OptsButton().Text(i18n.T("添加连接", "Add")).Position(ui.Dpi(495, 18)))

	ui.NewStatic(visitPage, ui.OptsStatic().Text(i18n.T("本地监听端口", "Listen port")).Position(ui.Dpi(20, 56)))
	txtBind := ui.NewEdit(visitPage, ui.OptsEdit().Position(ui.Dpi(130, 54)).Width(ui.DpiX(80)).Text("6000"))

	lvVisits = ui.NewListView(visitPage, ui.OptsListView().
		Position(ui.Dpi(20, 86)).Size(ui.Dpi(570, 105)).
		CtrlExStyle(co.LVS_EX_FULLROWSELECT|co.LVS_EX_GRIDLINES))
	// 两页刷成灰跟主窗口统一（经典对话框底色），标签刷同步换灰：无白块，切 Tab 不拖影。
	grayPage(sharePage)
	grayPage(visitPage)
	// 列在窗口首次显示时建（HWND 已有效），添加按钮处的 ensure 调用保留作兜底。
	visitColsAdded := false
	ensureVisitCols := func() {
		if visitColsAdded || lvVisits.Hwnd() == 0 {
			return
		}
		lvVisits.AddCol(i18n.T("用户", "User"), 100)
		lvVisits.AddCol(i18n.T("连接", "Name"), 140)
		lvVisits.AddCol(i18n.T("协议", "Proto"), 60)
		lvVisits.AddCol(i18n.T("本地监听", "Listen"), 170)
		lvVisits.AddCol(i18n.T("状态", "Status"), 100)
		visitColsAdded = true
		fitLastCol(lvVisits, 4)
	}

	// 首次显示时初始化两表表头（此时各控件 HWND 已有效，空表也有列头），
	// 并自动弹出服务器配置框（无初始 server.toml 时）。
	// 注意 windigo 同一消息只执行最后注册的 handler，此 WmShowWindow 只注册一次。
	shownOnce := false
	wnd.On().WmShowWindow(func(p ui.WmShowWindow) {
		if !p.IsBeingShown() {
			return
		}
		if !shownOnce {
			shownOnce = true
			ensureDestCols()
			ensureVisitCols()
			// Win7 兜底：Center 的居中经 Monitor 取显示器工作区，个别机器取不到时
			// 会算出负坐标，窗口飞出屏幕（左上角只露一角）；先钳回主屏再弹配置框。
			ensureMainVisible(wnd.Hwnd())
		}
		if !needSetup {
			return
		}
		needSetup = false
		win.HWND(0).MessageBox(i18n.T("未找到 server.toml，请先配置 frps 服务器信息。", "server.toml not found. Please configure the frps server first."), i18n.T("xfrp 首次配置", "xfrp Setup"), co.MB_ICONINFORMATION)
		if openServerConfigEditor(wnd, &srv, &srvPath) {
			setTitle()
			setStatus(i18n.T("服务器配置已保存到 ", "Server config saved to ") + srvPath)
		}
	})

	// rebuildVisitList 按连接重建控制端表（一连接两行：STCP/XTCP）。
	rebuildVisitList := func() {
		lvVisits.DeleteAllItems()
		for _, v := range visits {
			lvVisits.AddItem(userShow(v.user), v.display(), "STCP", v.stcpBind, i18n.T("待连接", "Pending"))
			lvVisits.AddItem(userShow(v.user), v.display(), "XTCP", v.xtcpBind, i18n.T("待连接", "Pending"))
		}
		fitLastCol(lvVisits, 4)
	}

	// refreshVisitTable 按行刷控制端各协议运行态（调用方保证在 UI 线程）。
	refreshVisitTable := func() {
		if lvVisits.Hwnd() == 0 {
			return
		}
		states := mgr.PairStates()
		for i, st := range states {
			if 2*i < lvVisits.ItemCount() {
				lvVisits.Item(2*i).SetText(4, st.StcpRowText())
			}
			if 2*i+1 < lvVisits.ItemCount() {
				xState := "—"
				if st.XtcpName != "" {
					xState = st.XtcpRowText()
				}
				lvVisits.Item(2*i+1).SetText(4, xState)
			}
		}
	}

	btnDelVisit := ui.NewButton(visitPage, ui.OptsButton().Text(i18n.T("删除所选", "Delete")).Position(ui.Dpi(20, 198)))
	btnConnect := ui.NewButton(visitPage, ui.OptsButton().Text(i18n.T("启动", "Start")).Position(ui.Dpi(140, 198)))
	btnVisitStop := ui.NewButton(visitPage, ui.OptsButton().Text(i18n.T("停止", "Stop")).Position(ui.Dpi(502, 198)))

	ui.NewStatic(visitPage, ui.OptsStatic().Text(i18n.T("链接信息", "Links")).Position(ui.Dpi(20, 234)))
	txtVisitMap := ui.NewEdit(visitPage, ui.OptsEdit().
		Position(ui.Dpi(20, 252)).Width(ui.DpiX(570)).Height(ui.DpiY(68)).
		CtrlStyle(co.ES_MULTILINE|co.ES_AUTOVSCROLL|co.ES_READONLY).
		WndStyle(co.WS_CHILD|co.WS_VISIBLE|co.WS_TABSTOP|co.WS_GROUP|co.WS_VSCROLL|co.WS_BORDER))

	// ===== 主窗口底部：配置 / 状态 / 日志 =====
	btnConfig := ui.NewButton(wnd, ui.OptsButton().Text(i18n.T("服务器配置", "Config")).Position(ui.Dpi(10, 400)))
	btnStatus := ui.NewButton(wnd, ui.OptsButton().Text(i18n.T("刷新状态", "Refresh")).Position(ui.Dpi(150, 400)))

	lblStatus = ui.NewStatic(wnd, ui.OptsStatic().Text(i18n.T("就绪", "Ready")).Position(ui.Dpi(10, 580)).Size(ui.Dpi(610, 24)))
	// 状态栏文字常变：底色与主窗口一致的不透明刷（COLOR_BTNFACE），无白块也不拖影。
	wnd.On().WmCtlColorStatic(func(p ui.WmCtlColor) win.HBRUSH {
		_, _ = p.Hdc().SetBkMode(co.BKMODE_TRANSPARENT)
		return win.HBRUSH(co.COLOR_BTNFACE + 1)
	})
	// 日志窗：只读多行（约 8 行高），不进 Tab 顺序；得焦点立即弹回主窗口，故无光标。
	txtLog = ui.NewEdit(wnd, ui.OptsEdit().
		Position(ui.Dpi(10, 436)).Width(ui.DpiX(610)).Height(ui.DpiY(140)).
		CtrlStyle(co.ES_MULTILINE|co.ES_AUTOVSCROLL|co.ES_READONLY).
		WndStyle(co.WS_CHILD|co.WS_VISIBLE|co.WS_GROUP|co.WS_VSCROLL|co.WS_BORDER))
	txtLog.On().EnSetFocus(func() {
		_, _ = wnd.Hwnd().SetFocus()
	})

	// ===== 热加载支撑：frpc 进程常驻 GUI 生命周期，改配置只重写 toml + /api/reload =====
	// activeWeb 本次进程的 webServer 凭证：reload 不碰监听配置，
	// 运行中重写 toml 必须原样沿用，否则管理接口失联。
	var activeWeb config.WebUI
	// shareSrv/shareP2POK 本次受控端会话快照：热添加沿用（免重复 NAT 预检，
	// 分享码与隧道一致）；server.toml 运行中修改只影响下次启动。
	var shareSrv config.ServerConf
	var shareP2POK = true
	// visitSrv 本次控制端会话快照：热添加只允许同源分享码，换服必须先停。
	var visitSrv config.ServerConf

	// writeShareToml 按当前目标列表重写受控端 toml（服务端与 web 凭证沿用会话快照）。
	writeShareToml := func() error {
		sd := make([]config.ShareDest, 0, len(dests))
		for _, d := range dests {
			xname := d.xtcp
			if !shareP2POK {
				xname = ""
			}
			sd = append(sd, config.ShareDest{StcpName: d.stcp, XtcpName: xname, SecretKey: d.secret, LocalIP: d.lip, LocalPort: d.lport})
		}
		return config.WriteFile("frpc-share.toml", config.FrpcTomlShareMulti(shareSrv, sd, activeWeb))
	}

	// buildVisitData 按当前连接列表组装 toml 条目与运行态 pairs。
	buildVisitData := func() ([]config.VisitEntry, []frpc.VisitorPair) {
		entries := make([]config.VisitEntry, 0, len(visits))
		pairs := make([]frpc.VisitorPair, 0, len(visits))
		for _, v := range visits {
			bindHost, bindPort := splitHostPort(v.stcpBind)
			xHost, xPort := splitHostPort(v.xtcpBind)
			entries = append(entries, config.VisitEntry{StcpVisitor: v.stcpVisitor, XtcpVisitor: v.xtcpVisitor,
				StcpServer: v.name, XtcpServer: v.xtcpName, SecretKey: v.key,
				BindAddr: bindHost, StcpPort: bindPort, XtcpAddr: xHost, XtcpPort: xPort})
			pairs = append(pairs, frpc.VisitorPair{Name: v.stcpVisitor, BindAddr: v.stcpBind, XtcpName: v.xtcpVisitor, XtcpBind: v.xtcpBind})
		}
		return entries, pairs
	}

	// writeVisitFile 按当前连接列表重写控制端 toml（服务端由调用方传入快照）。
	writeVisitFile := func(s config.ServerConf) error {
		entries, _ := buildVisitData()
		return config.WriteFile("frpc-visitor.toml", config.FrpcTomlVisitMulti(s, entries, activeWeb))
	}

	// applyConfig 热应用当前 toml：进程活着就 reload，死了就拉起；
	// 都失败才返回 err（调用方回滚列表）。
	applyConfig := func() error {
		if mgr.Running() {
			if err := mgr.Reload(); err != nil {
				if mgr.Running() {
					return err
				}
				// 掉线间隙进程死了，转拉起。
			} else {
				return nil
			}
		}
		if err := mgr.Start(); err != nil {
			if mgr.Running() {
				return nil
			}
			return err
		}
		return nil
	}

	// probeVisitPairs 后台逐个探测 XTCP 打洞（base 起 n 个），结论只进状态栏+表格。
	probeVisitPairs := func(base, n int) {
		if !mgr.WaitLogin(15 * time.Second) {
			if closed.Load() {
				return
			}
			setStatus(i18n.T("frpc 未登录，XTCP 探测延后；先用 STCP 中转地址。", "frpc not logged in. XTCP probing deferred; use STCP relay for now."))
			return
		}
		var wg sync.WaitGroup
		for i := base; i < base+n; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				for j := 0; j < 10; j++ {
					if mgr.ProbePairXtcp(idx, 2*time.Second) {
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
		setStatus(mgr.Recommend())
	}

	btnAdd.On().BnClicked(func() {
		hotShare := role == "share"
		if role == "visit" {
			wnd.Hwnd().MessageBox(i18n.T("控制端运行中，请先停止再增删目标。", "Client is running. Stop it before adding/removing targets."), "xfrp", co.MB_ICONWARNING)
			return
		}
		host := strings.TrimSpace(txtTarget.Text())
		if host == "" {
			wnd.Hwnd().MessageBox(i18n.T("目标地址不能为空", "Target address cannot be empty"), "xfrp", co.MB_ICONWARNING)
			return
		}
		port, err := strconv.Atoi(strings.TrimSpace(txtTargetPort.Text()))
		if err != nil || port < 1 || port > 65535 {
			wnd.Hwnd().MessageBox(i18n.T("目标端口应为 1-65535", "Target port must be 1-65535"), "xfrp", co.MB_ICONWARNING)
			return
		}
		target := fmt.Sprintf("%s:%d", host, port)
		for _, d := range dests {
			if d.target == target {
				wnd.Hwnd().MessageBox(i18n.T("该目标已在列表中", "This target is already in the list"), "xfrp", co.MB_ICONWARNING)
				return
			}
		}
		stcp, xtcp := share.ProxyPairFor(share.LocalAddrFor(srv.ServerAddr, srv.ServerPort), target)
		secret, reused, err := share.LoadOrCreateSecret(share.CacheFilePath(stcp), target, share.DefaultShareTTL)
		if err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		dests = append(dests, guiShareDest{target: target, lip: host, lport: port, stcp: stcp, xtcp: xtcp, secret: secret})
		note := i18n.T("新密钥，分享码已更新", "New key, share code updated")
		if reused {
			note = i18n.T("密钥沿用，分享码不变", "Key reused, share code unchanged")
		}
		if hotShare {
			// 运行中热添加：重写 toml + reload，失败回滚列表。
			if err := writeShareToml(); err != nil {
				dests = dests[:len(dests)-1]
				wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
				return
			}
			if err := applyConfig(); err != nil {
				dests = dests[:len(dests)-1]
				rebuildShareList()
				_ = writeShareToml()
				txtShareCode.SetText(encodeShareCode(shareSrv, dests, shareP2POK))
				wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
				return
			}
			rebuildShareList()
			refreshShareTable()
			txtShareCode.SetText(encodeShareCode(shareSrv, dests, shareP2POK))
			setStatus(fmt.Sprintf(i18n.T("已添加 %s（共 %d 个），%s，已热加载生效", "Added %s (%d total). %s. Hot-reloaded."), target, len(dests), note))
			return
		}
		ensureDestCols()
		lvDests.AddItem(target, "STCP", stcp, "—")
		lvDests.AddItem(target, "XTCP", xtcp, "—")
		fitLastCol(lvDests, 3)
		txtShareCode.SetText(encodeShareCode(srv, dests, true))
		setStatus(fmt.Sprintf(i18n.T("已添加 %s（共 %d 个），%s，点“启动”生效", "Added %s (%d total). %s. Click Start to apply."), target, len(dests), note))
	})

	// visitMapText 把选中连接的“配置 ↔ 本地端口”映射拼成多行文本。
	visitMapText := func(v guiVisitEntry) string {
		var b strings.Builder
		b.WriteString(i18n.T("对端目标：", "Peer target: ") + v.display() + "\n")
		b.WriteString(i18n.T("受控端用户：", "Host user: ") + userShow(v.user) + "\n")
		b.WriteString(fmt.Sprintf(i18n.T("指向服务器：%s:%d\n", "Server: %s:%d\n"), v.addr, v.port))
		b.WriteString(i18n.T("STCP 中转监听：", "STCP relay: ") + v.stcpBind + " → " + i18n.T("对端目标", "target") + "\n")
		if v.xtcpBind != "" {
			b.WriteString(i18n.T("XTCP 直连监听：", "XTCP direct: ") + v.xtcpBind + i18n.T("（打洞成功后优先用）\n", " (preferred once punched)\n"))
		} else {
			b.WriteString(i18n.T("XTCP 直连监听：—（对端仅 STCP）", "XTCP direct: — (STCP only on peer)") + "\n")
		}
		b.WriteString(i18n.T("分享码：", "Share code: ") + v.code)
		return b.String()
	}

	// Ctrl+A 全选（列表原生不支持，全选后“删除所选”会删掉全部选中项）。
	selectAllOnCtrlA := func(lv *ui.ListView) {
		lv.On().LvnKeyDown(func(p *win.NMLVKEYDOWN) {
			if p.WVKey == co.VK_A && win.GetAsyncKeyState(co.VK_CONTROL)&0x8000 != 0 {
				lv.SelectAllItems(true)
			}
		})
	}
	selectAllOnCtrlA(lvDests)
	selectAllOnCtrlA(lvVisits)

	lvVisits.On().LvnItemChanged(func(_ *win.NMLISTVIEW) {
		if closed.Load() {
			return
		}
		sel := lvVisits.SelectedItems()
		if len(sel) == 0 {
			return
		}
		if i := sel[0].Index() / 2; i >= 0 && i < len(visits) {
			txtVisitMap.SetText(visitMapText(visits[i]))
		}
	})

	btnDel.On().BnClicked(func() {
		hotShare := role == "share"
		if role == "visit" {
			wnd.Hwnd().MessageBox(i18n.T("控制端运行中，请先停止再增删目标。", "Client is running. Stop it before adding/removing targets."), "xfrp", co.MB_ICONWARNING)
			return
		}
		sel := lvDests.SelectedItems()
		if len(sel) == 0 {
			wnd.Hwnd().MessageBox(i18n.T("请先在列表中选中目标（可多选/Ctrl+A 全选）", "Select target(s) in the list first (multi-select / Ctrl+A supported)"), "xfrp", co.MB_ICONWARNING)
			return
		}
		drop := map[int]bool{}
		for _, it := range sel {
			if i := it.Index() / 2; i >= 0 && i < len(dests) {
				drop[i] = true
			}
		}
		if len(drop) == 0 {
			return
		}
		kept := make([]guiShareDest, 0, len(dests))
		for i, d := range dests {
			if !drop[i] {
				kept = append(kept, d)
			}
		}
		oldDests := dests
		dests = kept
		codeSrv, codeP2P := srv, true
		if hotShare {
			codeSrv, codeP2P = shareSrv, shareP2POK
			if err := writeShareToml(); err != nil {
				dests = oldDests
				wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
				return
			}
			if err := applyConfig(); err != nil {
				dests = oldDests
				rebuildShareList()
				_ = writeShareToml()
				txtShareCode.SetText(encodeShareCode(shareSrv, dests, shareP2POK))
				wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
				return
			}
		}
		rebuildShareList()
		txtShareCode.SetText(encodeShareCode(codeSrv, dests, codeP2P))
		setStatus(fmt.Sprintf(i18n.T("已删除 %d 个，剩余 %d 个，分享码已更新", "Deleted %d, %d remaining. Share code updated."), len(drop), len(dests)))
	})

	btnShareStart.On().BnClicked(func() {
		if srvPath == "" {
			wnd.Hwnd().MessageBox(i18n.T("请先通过「服务器配置」填写 frps 服务器信息", "Please configure the frps server in Server settings first"), "xfrp", co.MB_ICONWARNING)
			return
		}
		if role != "" {
			wnd.Hwnd().MessageBox(i18n.T("请先停止当前转发再启动", "Please stop the current session first"), "xfrp", co.MB_ICONWARNING)
			return
		}
		if len(dests) == 0 {
			wnd.Hwnd().MessageBox(i18n.T("请先添加至少一个目标", "Add at least one target first"), "xfrp", co.MB_ICONWARNING)
			return
		}
		// NAT 预检：本机不适合打洞（HardNAT）时只建 STCP。
		setStatus(i18n.T("正在检测本机 NAT 类型…", "Detecting local NAT type…"))
		p2pOK, natNote := checkNAT(srv)
		// 会话快照：运行中热添加沿用，server.toml 运行中修改不影响本次隧道。
		shareSrv = srv
		shareP2POK = p2pOK
		activeWeb = config.WebUI{Port: 7400, User: "admin", Password: share.RandomPassword()}
		if err := writeShareToml(); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		mgr.ConfPath = "frpc-share.toml"
		mgr.WebAddr, mgr.WebUser, mgr.WebPass = "127.0.0.1:7400", activeWeb.User, activeWeb.Password
		mgr.Pairs = nil
		if err := mgr.Start(); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		role = "share"
		shareRunning.Store(true)
		// 码随配置走：STCP-only 启动时分享码同步去掉 XTCP。
		txtShareCode.SetText(encodeShareCode(srv, dests, p2pOK))
		setStatus(fmt.Sprintf(i18n.T("受控端运行中 %d 个目标。%s", "Host running with %d target(s). %s"), len(dests), natNote))
		refreshShareTable()
		go func() {
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					if closed.Load() || !shareRunning.Load() {
						return
					}
					wnd.UiThread(func() {
						if role == "share" {
							refreshShareTable()
						}
					})
				}
			}
		}()
	})

	btnShareStop.On().BnClicked(func() { stopAll() })

	btnAddVisit.On().BnClicked(func() {
		hotVisit := role == "visit"
		if role == "share" {
			wnd.Hwnd().MessageBox(i18n.T("受控端运行中，请先停止再增删连接。", "Host is running. Stop it before adding/removing connections."), "xfrp", co.MB_ICONWARNING)
			return
		}
		code := strings.TrimSpace(txtCode.Text())
		info, err := share.Decode(code)
		if err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONWARNING)
			return
		}
		if hotVisit && (info.Addr != visitSrv.ServerAddr || info.Port != visitSrv.ServerPort) {
			wnd.Hwnd().MessageBox(i18n.T("该分享码与运行中的 frps 不是同一台，请先停止当前转发", "This share code points to a different frps than the running session. Stop it first."), "xfrp", co.MB_ICONWARNING)
			return
		}
		// 一码多目标：一次拆成多行，每行按需占端口（STCP 必占，XTCP 有则占），
		// 从输入框的起始端口自增分配，占过的跳过，输入框同步推进到下一个。
		next, err := strconv.Atoi(strings.TrimSpace(txtBind.Text()))
		if err != nil || next < 1 || next > 65535 {
			wnd.Hwnd().MessageBox(i18n.T("本地监听端口应为 1-65535", "Local listen port must be 1-65535"), "xfrp", co.MB_ICONWARNING)
			return
		}
		dests := info.Dests
		used := map[string]bool{}
		for _, v := range visits {
			used[v.stcpBind] = true
			if v.xtcpBind != "" {
				used[v.xtcpBind] = true
			}
			for _, d := range dests {
				if v.name == d.Name {
					wnd.Hwnd().MessageBox(i18n.T("分享码中的 ", "Share code ")+d.Name+i18n.T(" 已在列表中", " is already in the list"), "xfrp", co.MB_ICONWARNING)
					return
				}
			}
		}
		// 先算好全部端口，再逐行添加（避免加一半失败）。
		type planned struct {
			d        share.ShareDestInfo
			stcpBind string
			xtcpBind string
		}
		alloc := func() string {
			for next <= 65535 {
				sb := "127.0.0.1:" + strconv.Itoa(next)
				next++
				if !used[sb] {
					used[sb] = true
					return sb
				}
			}
			return ""
		}
		plans := make([]planned, 0, len(dests))
		full := true
		for _, d := range dests {
			sb := alloc()
			xb := ""
			if d.XName != "" {
				xb = alloc()
			}
			if sb == "" || (d.XName != "" && xb == "") {
				full = false
				break
			}
			plans = append(plans, planned{d: d, stcpBind: sb, xtcpBind: xb})
		}
		if !full {
			wnd.Hwnd().MessageBox(i18n.T("起始端口之后无空闲端口可用", "No free ports available from the start port"), "xfrp", co.MB_ICONWARNING)
			return
		}
		ensureVisitCols()
		base := len(visits)
		for _, p := range plans {
			visits = append(visits, guiVisitEntry{code: code, name: p.d.Name, xtcpName: p.d.XName,
				target: p.d.Display(), user: info.User,
				key: p.d.Key, addr: info.Addr, port: info.Port,
				stcpBind: p.stcpBind, xtcpBind: p.xtcpBind,
				stcpVisitor: p.d.Name + "_visitor", xtcpVisitor: p.d.XName + "_visitor"})
			if hotVisit {
				continue
			}
			lvVisits.AddItem(userShow(info.User), p.d.Display(), "STCP", p.stcpBind, i18n.T("待连接", "Pending"))
			// STCP-only 连接也占一行 XTCP 位（内容为 —），保持“一连接两行”，行号才对得上。
			xShow, xState := "—", "—"
			if p.xtcpBind != "" {
				xShow, xState = p.xtcpBind, i18n.T("待连接", "Pending")
			}
			lvVisits.AddItem(userShow(info.User), p.d.Display(), "XTCP", xShow, xState)
		}
		fitLastCol(lvVisits, 4)
		txtCode.SetText("")
		if hotVisit {
			// 运行中热添加：重写 toml + reload，失败回滚列表。
			if err := writeVisitFile(visitSrv); err != nil {
				visits = visits[:base]
				wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
				return
			}
			if err := applyConfig(); err != nil {
				visits = visits[:base]
				rebuildVisitList()
				_ = writeVisitFile(visitSrv)
				txtVisitMap.SetText("")
				wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
				return
			}
			_, pairs := buildVisitData()
			mgr.Pairs = pairs
			rebuildVisitList()
			refreshVisitTable()
			go probeVisitPairs(base, len(plans))
			txtBind.SetText(strconv.Itoa(next))
			setStatus(fmt.Sprintf(i18n.T("已添加 %d 个连接（共 %d 个），已热加载生效", "Added %d connection(s) (%d total). Hot-reloaded."), len(plans), len(visits)))
			return
		}
		// 输入框推进到下一个端口，下次添加接着自增，可手动改。
		txtBind.SetText(strconv.Itoa(next))
		setStatus(fmt.Sprintf(i18n.T("已添加 %d 个连接（共 %d 个），点“启动”生效", "Added %d connection(s) (%d total). Click Start to apply."), len(plans), len(visits)))
	})

	btnDelVisit.On().BnClicked(func() {
		hotVisit := role == "visit"
		if role == "share" {
			wnd.Hwnd().MessageBox(i18n.T("受控端运行中，请先停止再增删连接。", "Host is running. Stop it before adding/removing connections."), "xfrp", co.MB_ICONWARNING)
			return
		}
		sel := lvVisits.SelectedItems()
		if len(sel) == 0 {
			wnd.Hwnd().MessageBox(i18n.T("请先在列表中选中连接（可多选/Ctrl+A 全选）", "Select connection(s) in the list first (multi-select / Ctrl+A supported)"), "xfrp", co.MB_ICONWARNING)
			return
		}
		drop := map[int]bool{}
		for _, it := range sel {
			if i := it.Index() / 2; i >= 0 && i < len(visits) {
				drop[i] = true
			}
		}
		if len(drop) == 0 {
			return
		}
		kept := make([]guiVisitEntry, 0, len(visits))
		for i, v := range visits {
			if !drop[i] {
				kept = append(kept, v)
			}
		}
		oldVisits := visits
		visits = kept
		if hotVisit {
			// 运行中热删除：重写 toml + reload，失败回滚列表。
			if err := writeVisitFile(visitSrv); err != nil {
				visits = oldVisits
				wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
				return
			}
			if err := applyConfig(); err != nil {
				visits = oldVisits
				rebuildVisitList()
				_ = writeVisitFile(visitSrv)
				wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
				return
			}
			_, pairs := buildVisitData()
			mgr.Pairs = pairs
		}
		rebuildVisitList()
		txtVisitMap.SetText("")
		setStatus(fmt.Sprintf(i18n.T("已删除 %d 个，剩余 %d 个", "Deleted %d, %d remaining"), len(drop), len(visits)))
	})

	btnConnect.On().BnClicked(func() {
		if srvPath == "" {
			wnd.Hwnd().MessageBox(i18n.T("请先通过「服务器配置」填写 frps 服务器信息", "Please configure the frps server in Server settings first"), "xfrp", co.MB_ICONWARNING)
			return
		}
		if role != "" {
			wnd.Hwnd().MessageBox(i18n.T("请先停止当前转发再启动", "Please stop the current session first"), "xfrp", co.MB_ICONWARNING)
			return
		}
		if len(visits) == 0 {
			wnd.Hwnd().MessageBox(i18n.T("请先添加至少一个分享码", "Add at least one share code first"), "xfrp", co.MB_ICONWARNING)
			return
		}
		// 一个 frpc 只能连一台 frps：多个分享码须同源。
		srv2 := srv
		srv2.ServerAddr, srv2.ServerPort = visits[0].addr, visits[0].port
		for _, v := range visits[1:] {
			if v.addr != srv2.ServerAddr || v.port != srv2.ServerPort {
				wnd.Hwnd().MessageBox(i18n.T("多个分享码须来自同一台 frps 服务器", "All share codes must come from the same frps server"), "xfrp", co.MB_ICONWARNING)
				return
			}
		}
		// 会话快照：运行中热添加只允许同源，web 凭证固定给本次进程。
		visitSrv = srv2
		activeWeb = config.WebUI{Port: 7401, User: "admin", Password: share.RandomPassword()}
		_, pairs := buildVisitData()
		if err := writeVisitFile(visitSrv); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		mgr.ConfPath = "frpc-visitor.toml"
		mgr.WebAddr, mgr.WebUser, mgr.WebPass = "127.0.0.1:7401", activeWeb.User, activeWeb.Password
		mgr.Pairs = pairs
		if err := mgr.Start(); err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		role = "visit"
		visitRunning.Store(true)
		setStatus(fmt.Sprintf(i18n.T("控制端运行中 %d 个连接，正在逐个探测P2P…", "Client running with %d connection(s), probing P2P…"), len(pairs)))
		refreshVisitTable()
		// 表格状态每 5 秒跟随刷新（UI 线程内更新，退出或停止即停）。
		go func() {
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					if closed.Load() || !visitRunning.Load() {
						return
					}
					wnd.UiThread(func() {
						if role == "visit" {
							refreshVisitTable()
						}
					})
				}
			}
		}()
		// 后台逐个探测 XTCP 打洞：等登录后多次实拨，结论只进状态栏+表格。
		go probeVisitPairs(0, len(pairs))
	})

	btnVisitStop.On().BnClicked(func() { stopAll() })

	btnConfig.On().BnClicked(func() {
		if openServerConfigEditor(wnd, &srv, &srvPath) {
			setTitle()
			if role == "share" {
				// 运行中只换文件不换隧道：快照已冻结，重启转发后生效。
				setStatus(fmt.Sprintf(i18n.T("服务器配置已保存到 %s，重启受控端转发后生效", "Server config saved to %s. Takes effect after restarting host forwarding."), srvPath))
				return
			}
			// 服务器变了，唯一的分享码重编（名字密钥不变，只换 frps 地址/端口）。
			txtShareCode.SetText(encodeShareCode(srv, dests, true))
			setStatus(i18n.T("服务器配置已保存到 ", "Server config saved to ") + srvPath)
		}
	})

	// 刷新状态：表格已逐行展示各代理运行态，状态栏只留聚合计数，不再堆长文本。
	btnStatus.On().BnClicked(func() {
		if role == "" {
			setStatus(i18n.T("未运行", "Not running"))
			return
		}
		if role == "visit" {
			refreshVisitTable()
			states := mgr.PairStates()
			notReady, stcpCfg, xtcpCfg, xtcpTotal := 0, 0, 0, 0
			for _, st := range states {
				if !st.StcpReady {
					notReady++
					continue
				}
				stcpCfg++
				if st.XtcpName != "" {
					xtcpTotal++
					if st.XtcpReady {
						xtcpCfg++
					}
				}
			}
			if notReady > 0 {
				setStatus(fmt.Sprintf(i18n.T("控制端：%d 个连接未就绪", "Client: %d connection(s) not ready"), notReady))
				return
			}
			setStatus(fmt.Sprintf(i18n.T("控制端运行中：STCP %d/%d 已配置，XTCP %d/%d 已配置", "Client running: STCP %d/%d configured, XTCP %d/%d configured"), stcpCfg, len(states), xtcpCfg, xtcpTotal))
			return
		}
		refreshShareTable()
		states, err := mgr.ProxyStates()
		if err != nil {
			setStatus(i18n.T("未知: ", "Unknown: ") + err.Error())
			return
		}
		running := 0
		for _, p := range states {
			if p.Status == "running" {
				running++
			}
		}
		login := i18n.T("未登录", "Not logged in")
		if mgr.LoggedIn() {
			login = i18n.T("已登录", "Logged in")
		}
		setStatus(fmt.Sprintf(i18n.T("受控端运行中：%d/%d 个代理运行中（%s）", "Host running: %d/%d proxies running (%s)"), running, len(states), login))
	})

	wnd.RunAsMain()
}
