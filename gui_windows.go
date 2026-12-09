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
		infos = append(infos, share.ShareDestInfo{Name: d.stcp, XName: xname, Key: d.secret})
	}
	return share.ShareInfo{Addr: srv.ServerAddr, Port: srv.ServerPort, Dests: infos}.Encode()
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

// mainTitle 主窗口标题：未配置时显示占位，避免空地址拼出奇怪标题。
func mainTitle(srv config.ServerConf, srvPath string) string {
	if srvPath == "" {
		return "xfrp 包装终端（未配置服务器）"
	}
	return fmt.Sprintf("xfrp 包装终端 - %s:%d", srv.ServerAddr, srv.ServerPort)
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
			Size(ui.Dpi(640, 640)),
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

	// 日志窗只读多行：累积保留最近 300 行，钉住末尾，不接受焦点（无光标）。
	// frpc 日志泵跑在工作线程，UI 更新经 UiThread 回到 UI 线程，并显式滚到底。
	mgr.OnLog = func(line string) {
		line = frpc.StripANSI(line)
		wnd.UiThread(func() {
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
		})
	}
	setStatus := func(s string) { lblStatus.Hwnd().SetWindowText("状态: " + s) }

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
		for _, lv := range []*ui.ListView{lvDests, lvVisits} {
			if lv != nil && lv.Hwnd() != 0 {
				for i := 0; i < lv.ItemCount(); i++ {
					lv.Item(i).SetText(3, "—")
				}
			}
		}
		setStatus("已停止")
	}

	setTitle := func() {
		wnd.Hwnd().SetWindowText(mainTitle(srv, srvPath))
	}

	// 首次显示时自动弹出服务器配置框（无初始 server.toml 时）。
	// 主窗口 HWND 此时已有效，Modal 可以正常挂靠；独立引导窗口已删除。
	shownOnce := false
	wnd.On().WmShowWindow(func(p ui.WmShowWindow) {
		if shownOnce || !p.IsBeingShown() || !needSetup {
			return
		}
		shownOnce = true
		needSetup = false
		win.HWND(0).MessageBox("未找到 server.toml，请先配置 frps 服务器信息。", "xfrp 首次配置", co.MB_ICONINFORMATION)
		if openServerConfigEditor(wnd, &srv, &srvPath) {
			setTitle()
			setStatus("服务器配置已保存到 " + srvPath)
		}
	})

	// ===== Tab 分页：受控端 / 控制端 =====
	tabs := ui.NewTab(wnd, ui.OptsTab().Position(ui.Dpi(10, 10)).Size(ui.Dpi(610, 380)).Titles("受控端", "控制端"))
	sharePage := tabs.Item(0).Child()
	visitPage := tabs.Item(1).Child()

	// ===== 受控端页：多目标列表 =====
	ui.NewStatic(sharePage, ui.OptsStatic().Text("目标地址").Position(ui.Dpi(20, 22)))
	txtTarget := ui.NewEdit(sharePage, ui.OptsEdit().Position(ui.Dpi(100, 20)).Width(ui.DpiX(150)).Text("127.0.0.1"))

	ui.NewStatic(sharePage, ui.OptsStatic().Text("目标端口").Position(ui.Dpi(270, 22)))
	txtTargetPort := ui.NewEdit(sharePage, ui.OptsEdit().Position(ui.Dpi(350, 20)).Width(ui.DpiX(70)).Text("3389"))

	btnAdd := ui.NewButton(sharePage, ui.OptsButton().Text("添加目标").Position(ui.Dpi(440, 18)))

	lvDests = ui.NewListView(sharePage, ui.OptsListView().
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
		lvDests.AddCol("目标", 200)
		lvDests.AddCol("协议", 70)
		lvDests.AddCol("代理名", 180)
		lvDests.AddCol("状态", 120)
		destColsAdded = true
	}

	// rebuildShareList 按目标重建受控端表（一目标两行：STCP/XTCP）。
	rebuildShareList := func() {
		lvDests.DeleteAllItems()
		for _, d := range dests {
			lvDests.AddItem(d.target, "STCP", d.stcp, "—")
			lvDests.AddItem(d.target, "XTCP", d.xtcp, "—")
		}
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

	btnDel := ui.NewButton(sharePage, ui.OptsButton().Text("删除所选").Position(ui.Dpi(20, 208)))
	btnShareStart := ui.NewButton(sharePage, ui.OptsButton().Text("生成并启动").Position(ui.Dpi(140, 208)))
	btnShareStop := ui.NewButton(sharePage, ui.OptsButton().Text("停止").Position(ui.Dpi(502, 208)))

	ui.NewStatic(sharePage, ui.OptsStatic().Text("分享码（一个，含全部目标，发给控制端一次贴入）").Position(ui.Dpi(20, 244)))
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

	lvVisits = ui.NewListView(visitPage, ui.OptsListView().
		Position(ui.Dpi(20, 86)).Size(ui.Dpi(570, 105)).
		CtrlExStyle(co.LVS_EX_FULLROWSELECT|co.LVS_EX_GRIDLINES))
	// 列延迟到首次添加时建，原因见 lvDests 处注释。
	visitColsAdded := false
	ensureVisitCols := func() {
		if visitColsAdded {
			return
		}
		lvVisits.AddCol("连接", 160)
		lvVisits.AddCol("协议", 70)
		lvVisits.AddCol("本地监听", 200)
		lvVisits.AddCol("状态", 140)
		visitColsAdded = true
	}

	// rebuildVisitList 按连接重建控制端表（一连接两行：STCP/XTCP）。
	rebuildVisitList := func() {
		lvVisits.DeleteAllItems()
		for _, v := range visits {
			lvVisits.AddItem(v.name, "STCP", v.stcpBind, "待连接")
			lvVisits.AddItem(v.name, "XTCP", v.xtcpBind, "待连接")
		}
	}

	// refreshVisitTable 按行刷控制端各协议运行态（调用方保证在 UI 线程）。
	refreshVisitTable := func() {
		if lvVisits.Hwnd() == 0 {
			return
		}
		states := mgr.PairStates()
		for i, st := range states {
			if 2*i < lvVisits.ItemCount() {
				lvVisits.Item(2*i).SetText(3, st.StcpRowText())
			}
			if 2*i+1 < lvVisits.ItemCount() {
				xState := "—"
				if st.XtcpName != "" {
					xState = st.XtcpRowText()
				}
				lvVisits.Item(2*i+1).SetText(3, xState)
			}
		}
	}

	btnDelVisit := ui.NewButton(visitPage, ui.OptsButton().Text("删除所选").Position(ui.Dpi(20, 198)))
	btnConnect := ui.NewButton(visitPage, ui.OptsButton().Text("连接全部").Position(ui.Dpi(140, 198)))
	btnVisitStop := ui.NewButton(visitPage, ui.OptsButton().Text("停止").Position(ui.Dpi(502, 198)))

	ui.NewStatic(visitPage, ui.OptsStatic().Text("链接信息").Position(ui.Dpi(20, 234)))
	txtVisitMap := ui.NewEdit(visitPage, ui.OptsEdit().
		Position(ui.Dpi(20, 252)).Width(ui.DpiX(570)).Height(ui.DpiY(68)).
		CtrlStyle(co.ES_MULTILINE|co.ES_AUTOVSCROLL|co.ES_READONLY).
		WndStyle(co.WS_CHILD|co.WS_VISIBLE|co.WS_TABSTOP|co.WS_GROUP|co.WS_VSCROLL|co.WS_BORDER))

	// ===== 主窗口底部：配置 / 状态 / 日志 =====
	btnConfig := ui.NewButton(wnd, ui.OptsButton().Text("服务器配置").Position(ui.Dpi(10, 400)))
	btnStatus := ui.NewButton(wnd, ui.OptsButton().Text("刷新状态").Position(ui.Dpi(150, 400)))

	lblStatus = ui.NewStatic(wnd, ui.OptsStatic().Text("就绪").Position(ui.Dpi(10, 436)).Size(ui.Dpi(610, 24)))
	// 日志窗：只读多行（约 8 行高），不进 Tab 顺序；得焦点立即弹回主窗口，故无光标。
	txtLog = ui.NewEdit(wnd, ui.OptsEdit().
		Position(ui.Dpi(10, 460)).Width(ui.DpiX(610)).Height(ui.DpiY(140)).
		CtrlStyle(co.ES_MULTILINE|co.ES_AUTOVSCROLL|co.ES_READONLY).
		WndStyle(co.WS_CHILD|co.WS_VISIBLE|co.WS_GROUP|co.WS_VSCROLL|co.WS_BORDER))
	txtLog.On().EnSetFocus(func() {
		_, _ = wnd.Hwnd().SetFocus()
	})

	btnAdd.On().BnClicked(func() {
		if role == "share" {
			wnd.Hwnd().MessageBox("受控端运行中，请先停止再增删目标。", "xfrp", co.MB_ICONWARNING)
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
				wnd.Hwnd().MessageBox("该目标已在列表中", "xfrp", co.MB_ICONWARNING)
				return
			}
		}
		stcp, xtcp := share.ProxyPairFor(share.LocalAddrFor(srv.ServerAddr, srv.ServerPort), target)
		secret, reused, err := share.LoadOrCreateSecret(share.CacheFileName, target, share.DefaultShareTTL)
		if err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONERROR)
			return
		}
		dests = append(dests, guiShareDest{target: target, lip: host, lport: port, stcp: stcp, xtcp: xtcp, secret: secret})
		ensureDestCols()
		lvDests.AddItem(target, "STCP", stcp, "—")
		lvDests.AddItem(target, "XTCP", xtcp, "—")
		txtShareCode.SetText(encodeShareCode(srv, dests, true))
		note := "新密钥，分享码已更新"
		if reused {
			note = "密钥沿用，分享码不变"
		}
		setStatus(fmt.Sprintf("已添加 %s（共 %d 个），%s，点“生成并启动”生效", target, len(dests), note))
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
			b.WriteString("XTCP 直连监听：—（对端仅 STCP）\n")
		}
		b.WriteString("分享码：" + v.code)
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
		if role == "share" {
			wnd.Hwnd().MessageBox("受控端运行中，请先停止再增删目标。", "xfrp", co.MB_ICONWARNING)
			return
		}
		sel := lvDests.SelectedItems()
		if len(sel) == 0 {
			wnd.Hwnd().MessageBox("请先在列表中选中目标（可多选/Ctrl+A 全选）", "xfrp", co.MB_ICONWARNING)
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
		dests = kept
		rebuildShareList()
		txtShareCode.SetText(encodeShareCode(srv, dests, true))
		setStatus(fmt.Sprintf("已删除 %d 个，剩余 %d 个，分享码已更新", len(drop), len(dests)))
	})

	btnShareStart.On().BnClicked(func() {
		if srvPath == "" {
			wnd.Hwnd().MessageBox("请先通过「服务器配置」填写 frps 服务器信息", "xfrp", co.MB_ICONWARNING)
			return
		}
		if role != "" {
			wnd.Hwnd().MessageBox("请先停止当前转发再启动", "xfrp", co.MB_ICONWARNING)
			return
		}
		if len(dests) == 0 {
			wnd.Hwnd().MessageBox("请先添加至少一个目标", "xfrp", co.MB_ICONWARNING)
			return
		}
		// NAT 预检：本机不适合打洞（HardNAT）时只建 STCP。
		setStatus("正在检测本机 NAT 类型…")
		p2pOK, natNote := checkNAT(srv)
		sd := make([]config.ShareDest, 0, len(dests))
		for _, d := range dests {
			xname := d.xtcp
			if !p2pOK {
				xname = ""
			}
			sd = append(sd, config.ShareDest{StcpName: d.stcp, XtcpName: xname, SecretKey: d.secret, LocalIP: d.lip, LocalPort: d.lport})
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
		shareRunning.Store(true)
		// 码随配置走：STCP-only 启动时分享码同步去掉 XTCP。
		txtShareCode.SetText(encodeShareCode(srv, dests, p2pOK))
		setStatus(fmt.Sprintf("受控端运行中 %d 个目标。%s", len(dests), natNote))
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
		if role != "" {
			wnd.Hwnd().MessageBox("请先停止当前转发再增删连接。", "xfrp", co.MB_ICONWARNING)
			return
		}
		code := strings.TrimSpace(txtCode.Text())
		info, err := share.Decode(code)
		if err != nil {
			wnd.Hwnd().MessageBox(err.Error(), "xfrp", co.MB_ICONWARNING)
			return
		}
		// 一码多目标：一次拆成多行，每行一对端口（顺序 +2）。
		bindPort, err := strconv.Atoi(strings.TrimSpace(txtBind.Text()))
		if err != nil || bindPort < 1 || bindPort > 65535 {
			wnd.Hwnd().MessageBox("本地监听端口应为 1-65535", "xfrp", co.MB_ICONWARNING)
			return
		}
		dests := info.Dests
		needP2P := false
		for _, d := range dests {
			if d.XName != "" {
				needP2P = true
				break
			}
		}
		p2pPort := 0
		if needP2P {
			p2pPort, err = strconv.Atoi(strings.TrimSpace(txtP2P.Text()))
			if err != nil || p2pPort < 1 || p2pPort > 65535 {
				wnd.Hwnd().MessageBox("P2P监听端口应为 1-65535", "xfrp", co.MB_ICONWARNING)
				return
			}
			if p2pPort == bindPort {
				wnd.Hwnd().MessageBox("P2P 端口不能与本地监听端口相同", "xfrp", co.MB_ICONWARNING)
				return
			}
		}
		used := map[string]bool{}
		for _, v := range visits {
			used[v.stcpBind] = true
			if v.xtcpBind != "" {
				used[v.xtcpBind] = true
			}
			for _, d := range dests {
				if v.name == d.Name {
					wnd.Hwnd().MessageBox("分享码中的 "+d.Name+" 已在列表中", "xfrp", co.MB_ICONWARNING)
					return
				}
			}
		}
		// 先校验全部端口，再逐行添加（避免加一半失败）。
		type planned struct {
			d        share.ShareDestInfo
			stcpBind string
			xtcpBind string
		}
		plans := make([]planned, 0, len(dests))
		for i, d := range dests {
			sb := "127.0.0.1:" + strconv.Itoa(bindPort+2*i)
			xb := ""
			if d.XName != "" {
				xb = "127.0.0.1:" + strconv.Itoa(p2pPort+2*i)
			}
			if used[sb] || (xb != "" && (used[xb] || sb == xb)) {
				wnd.Hwnd().MessageBox(fmt.Sprintf("端口 %s/%s 与已有连接冲突，请换一对空闲端口", sb, xb), "xfrp", co.MB_ICONWARNING)
				return
			}
			used[sb] = true
			if xb != "" {
				used[xb] = true
			}
			plans = append(plans, planned{d: d, stcpBind: sb, xtcpBind: xb})
		}
		ensureVisitCols()
		for _, p := range plans {
			visits = append(visits, guiVisitEntry{code: code, name: p.d.Name, xtcpName: p.d.XName,
				key: p.d.Key, addr: info.Addr, port: info.Port,
				stcpBind: p.stcpBind, xtcpBind: p.xtcpBind,
				stcpVisitor: p.d.Name + "_visitor", xtcpVisitor: p.d.XName + "_visitor"})
			lvVisits.AddItem(p.d.Name, "STCP", p.stcpBind, "待连接")
			// STCP-only 连接也占一行 XTCP 位（内容为 —），保持“一连接两行”，行号才对得上。
			xShow, xState := "—", "—"
			if p.xtcpBind != "" {
				xShow, xState = p.xtcpBind, "待连接"
			}
			lvVisits.AddItem(p.d.Name, "XTCP", xShow, xState)
		}
		txtCode.SetText("")
		// 下一组端口自动后移，可手动改。
		txtBind.SetText(strconv.Itoa(bindPort + 2*len(plans)))
		txtP2P.SetText(strconv.Itoa(p2pPort + 2*len(plans)))
		setStatus(fmt.Sprintf("已添加 %d 个连接（共 %d 个），点“连接全部”生效", len(plans), len(visits)))
	})

	btnDelVisit.On().BnClicked(func() {
		if role != "" {
			wnd.Hwnd().MessageBox("请先停止当前转发再增删连接。", "xfrp", co.MB_ICONWARNING)
			return
		}
		sel := lvVisits.SelectedItems()
		if len(sel) == 0 {
			wnd.Hwnd().MessageBox("请先在列表中选中连接（可多选/Ctrl+A 全选）", "xfrp", co.MB_ICONWARNING)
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
		visits = kept
		rebuildVisitList()
		txtVisitMap.SetText("")
		setStatus(fmt.Sprintf("已删除 %d 个，剩余 %d 个", len(drop), len(visits)))
		setStatus(fmt.Sprintf("已删除，剩余 %d 个", len(visits)))
	})

	btnConnect.On().BnClicked(func() {
		if srvPath == "" {
			wnd.Hwnd().MessageBox("请先通过「服务器配置」填写 frps 服务器信息", "xfrp", co.MB_ICONWARNING)
			return
		}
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
			xHost, xPort := splitHostPort(v.xtcpBind)
			entries = append(entries, config.VisitEntry{StcpVisitor: v.stcpVisitor, XtcpVisitor: v.xtcpVisitor,
				StcpServer: v.name, XtcpServer: v.xtcpName, SecretKey: v.key,
				BindAddr: bindHost, StcpPort: bindPort, XtcpAddr: xHost, XtcpPort: xPort})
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
		visitRunning.Store(true)
		setStatus(fmt.Sprintf("控制端运行中 %d 个连接，正在逐个探测P2P…", len(pairs)))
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
			// 探测结论只进状态栏 + 表格（5 秒 ticker 续刷），不再弹窗打断。
			setStatus(m.Recommend())
		}(mgr, len(pairs))
	})

	btnVisitStop.On().BnClicked(func() { stopAll() })

	btnConfig.On().BnClicked(func() {
		if openServerConfigEditor(wnd, &srv, &srvPath) {
			setTitle()
			// 服务器变了，唯一的分享码重编（名字密钥不变，只换 frps 地址/端口）。
			txtShareCode.SetText(encodeShareCode(srv, dests, true))
			setStatus("服务器配置已保存到 " + srvPath)
		}
	})

	// 刷新状态：表格已逐行展示各代理运行态，状态栏只留聚合计数，不再堆长文本。
	btnStatus.On().BnClicked(func() {
		if role == "" {
			setStatus("未运行")
			return
		}
		if role == "visit" {
			refreshVisitTable()
			states := mgr.PairStates()
			notReady, stcpOK, xtcpOK, xtcpTotal := 0, 0, 0, 0
			for _, st := range states {
				if !st.StcpReady {
					notReady++
					continue
				}
				if st.StcpOK {
					stcpOK++
				}
				if st.XtcpName != "" {
					xtcpTotal++
					if st.XtcpOK {
						xtcpOK++
					}
				}
			}
			if notReady > 0 {
				setStatus(fmt.Sprintf("控制端：%d 个连接未就绪", notReady))
				return
			}
			setStatus(fmt.Sprintf("控制端运行中：STCP %d/%d 可连接，XTCP %d/%d 可直连", stcpOK, len(states), xtcpOK, xtcpTotal))
			return
		}
		refreshShareTable()
		states, err := mgr.ProxyStates()
		if err != nil {
			setStatus("未知: " + err.Error())
			return
		}
		running := 0
		for _, p := range states {
			if p.Status == "running" {
				running++
			}
		}
		login := "未登录"
		if mgr.LoggedIn() {
			login = "已登录"
		}
		setStatus(fmt.Sprintf("受控端运行中：%d/%d 个代理运行中（%s）", running, len(states), login))
	})

	wnd.RunAsMain()
}
