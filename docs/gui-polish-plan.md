# windigo 界面元素优化规划（GUI Polish Plan）

> 范围：`gui_windows.go` + `gui_server_windows.go`（以符号名引用，不用行号，行号合并即失效）。
> 目标：在 windigo / Win32 原生控件范围内打磨为“正式桌面软件”质感。
> 非目标：换肤、暗色模式、自绘换主题（会与 manifest v6、Win7、grayPage 规则冲突，明确不做）。
> 后端（Manager / frpc / config / share / i18n）与 Linux CLI 均不受影响。

## 0. 全局约束（违反必回归，先读）

源自 `AGENTS.md`，所有任务必须遵守：

1. **构建四件套**：`go test ./...`、`go vet ./...`、`GOOS=windows go vet ./...`、`GOOS=windows GOARCH=amd64 go build ./...` 全过。Linux 下的 `go vet` 会跳过 `//go:build windows` 文件，GUI 改动必须加跑 windows 版 vet。`vet` 对 `fmt.Errorf(T(...))` 无参数会报错，用 `errors.New`。
2. **Win7 可用**：`GOOS=windows GOARCH=amd64 $(GOWIN7) build`（见 `Makefile:windows-win7`）。不用 DWM 专属、Direct2D、undocumented 暗色 API。
3. **控件 HWND 懒创建**：`New*` 之后、`RunAsMain` 之前 HWND 为 0，`AddCol/AddItem/SetText` 在此时调用会被静默吞掉。新增控件初始化凡是依赖 HWND 的，一律放到 `WmShowWindow` 首次回调或按钮事件里做。
4. **`WmShowWindow` 全程序只能注册一次**（windigo 只执行最后注册的 handler），现有的 `WmShowWindow` 回调是唯一注册点，所有新增的首秀逻辑往它里面加，不要另起注册。
5. **背景规则**：不设显式颜色、不做透明；灰底靠 `grayPage()` / `WmCtlColorStatic` 返回 `COLOR_BTNFACE` 不透明刷子。新增 Static/Edit 控件要进同一体系，否则白块或切 Tab 重影。
6. **模态框关闭走 `SendMessage(WM_CLOSE)`**，禁止直接 `DestroyWindow`（否则父窗口永久失去使能，看似冻结）。
7. **英文按钮短词**（Add/Delete/Start/Stop/Config/Refresh/Save/Copy…），固定宽度放得下；**新增英文文案必须同步加 `internal/i18n/locales/zh.toml`**，并补 EN+ZH 双语用例。注意：`T("Add")` 与 `T("&Add")` 是两个不同 ID，加 `&` 助记键等于全量改 ID，必须调用点 + toml + 用例原子提交（见 C3b）。
8. **主窗口关闭 = Stop + 销毁**，无后台驻留、无托盘（AGENTS.md 第 4 条，不引入托盘图标）。
9. 单 exe 分发不变：不新增运行时 DLL 依赖（图标进 syso，不产生外部文件；`xfrp.ico` 源码入库，保证 `make manifest` 可复现）。

---

## Phase A —— 纯赚（先做，独立可回滚）

### A1. 窗口 + EXE 图标

- **现状**：`app_windows_amd64.syso` 只有 manifest，无图标；任务栏/标题栏/Alt-Tab 均为默认样式。
- **做法**：
  1. 准备 `xfrp.ico`（含 16/32/48/256 多尺寸），与 `xfrp.manifest` 放同目录，**两个源码文件都提交入库**。
  2. `Makefile:manifest` 改为 `go run github.com/akavel/rsrc@$(RSRC_VER) -manifest xfrp.manifest -ico xfrp.ico -o app_windows_amd64.syso`，重新生成并提交 syso。先本地验证 `rsrc@$RSRC_VER` 确有 `-ico` 旗标。
  3. `runGui` 内 `OptsMain()` 链上加 `.ClassIconId(2)（已落地：rsrc Embed 顺序 manifest=1、icon group=2，见 Makefile:manifest 注释）`。API 位置是 `ui/wnd_RawMain.go:ClassIconId`（`VarOptsMain`），不是 `wndu_Main.go`（后者只是 `NewMainDlg/IconId` 的注释示例，原计划引用写错，已纠正）。
- **验收**：Windows 下标题栏、任务栏、Alt-Tab 均显示图标；Linux 交叉编译不受影响（syso 文件名后缀仅 windows 生效）；删除 syso 后回退默认图标也可启动；`make manifest` 可复现。
- **风险/回滚**：极低。syso 单独一个提交，`git revert` 即可。

### A2. 列头改用 opts 声明，删除懒创建 hack

- **现状**：`ensureDestCols/ensureVisitCols` + `WmShowWindow` 首秀回调 + Add 按钮兜底，三处防守 `AddCol` 时机（AGENTS.md 第 14 条）。
- **做法**：改用 `ui.OptsListView().Column(title, width)` 在创建时声明列。windigo 在 `WM_CREATE`（HWND 已有效）时自动建列（`ctl_ListView.go: wmCreateOrInitdialog` 内循环）。i18n 文案启动时已确定，声明期直接调 `T()` 可用（本项目无运行时语言切换）。
  - 宽度沿用现有数值，但包 `ui.DpiX(...)`（如 `Column(T("Target"), ui.DpiX(200))`），否则高 DPI 下偏小。现有 `AddCol(200)` 是裸像素，照抄即零回归；包 `DpiX` 是顺带优化，二选一，默认推荐包。
  - 删除 `destColsAdded/visitColsAdded/ensureDestCols/ensureVisitCols` 及调用点；`WmShowWindow` 回调保留 `ensureMainVisible` + 无配置弹窗逻辑。
  - **保留** `fitLastCol`：`DeleteAllItems` 不删列，垂直滚动条显隐仍会留尾部空白，每次 `rebuildShareList/rebuildVisitList` 后仍要调一次。`rebuild*` 的 `AddItem` 保持不变（运行时 HWND 必有效）。
- **验收**：空表即有表头；Add/Delete/热 reload 后列表正常；`fitLastCol` 仍生效；四件套全过。
- **风险/回滚**：低。删代码单提交，可整体 revert。

---

## Phase B —— 输入与状态（核心体验）

### B1. 端口输入框加 UpDown 微调

- **现状**：主窗口 `txtTargetPort`（3389）、`txtBind`（6000）+ server 表单 `port`（`gui_server_windows.go: serverForm.read`）三处自由文本，各配“端口必须 1-65535”`MessageBox` 校验。
- **做法**：
  1. 每个端口 Edit **创建完紧接着** `ui.NewUpDown(parent, ui.OptsUpDown().Range(1,65535)...)`。`UDS_AUTOBUDDY` 认的是 Z-order 上紧前一个控件，不是屏幕坐标“紧跟”，中间不许插其他 `New*`。默认样式已含 `UDS_AUTOBUDDY|UDS_SETBUDDYINT|UDS_ALIGNRIGHT|UDS_ARROWKEYS|UDS_HOTTRACK`（`ctl_UpDown.go:176`），无需手动 `SetBuddy`。
  2. 布局：原 `Width(DpiX(70/80))` 的 Edit 要缩窄约 `DpiX(20)` 给 UpDown 腾位置，UpDown `Position` 贴在 Edit 右侧；按钮（Add）后移。server 表单同理（`newRow` 返回的 Edit 后跟 UpDown，需调 `y` 步进或行内 offset）。
  3. 取值改用 `upDown.Value() (int,bool)`，失败再弹框；保留手工输入能力，删除或简化原数字校验分支。`Range` 走 opts 声明，启动值走 `Value(initial)` 或沿用 Edit `Text`。
- **范围取舍**：默认三处一起改（主窗口两处 + server 表单一处），保证体验一致；若想最小化，至少主窗口两处，server 表单记 TODO。
- **验收**：上下键/小箭头调端口，超界自动 clamp；非法输入仍有提示；Tab 顺序 Edit→UpDown→按钮；中英文皆可。
- **风险/回滚**：低。UpDown 是 Win95 标准控件，Win7 安全。

### B2. 真 StatusBar 替代底部 Static

- **现状**：`lblStatus` 是手摆 Static；`setStatus` 同时写状态行和日志。
- **做法**：
  1. `ui.NewStatusBar(wnd, ui.OptsStatusBar().FlexPart(1,...).FixedPart(ui.DpiX(110),...).FixedPart(ui.DpiX(150),...))`。`FixedPart` 放固定信息（角色 `Host/Client`、隧道计数），`FlexPart` 放状态文本。可选 `FixedPartIcon/FlexPartIcon(ui.IcoId/ui.IcoExt)` 配图标。
  2. 主窗口不可 resizable 时无 size-grip（windigo 在父窗口可调时才加 grip，`ctl_StatusBar.go:NewStatusBar`），当前固定尺寸窗口即标准贴底 statusbar。
  3. `setStatus` 改为写对应 Part；**保留** `appendLog("[Status] ...")` 一行不变。`stopAll` 里对各行的 `—` 重置不变。5s 轮询里 Part `SetText` 前先比对文本是否变化，变化才写，防闪烁。
  4. 布局：statusbar 占用客户区底部，原 `lblStatus` 位置（`Position(Dpi(10,580))` 高 24）让位，`txtLog` 高度相应缩减约 statusbar 高度（实测为准，计划中写死最终数值）。改完后主窗口已无 Static，原 `wnd.On().WmCtlColorStatic` handler 变死代码，**删除**（Tab 页内 label 刷子由各自 `grayPage` 负责，不受影响）。
- **验收**：状态文本 + 角色/计数分区显示；窗口贴底无错位；150% DPI 下不错位；5s 轮询无闪烁。
- **风险/回滚**：中。动布局 + `setStatus`（被后台 goroutine 经 `UiThread` 调用）+ 轮询，单提交，可整体 revert。

### B3. 状态着色（仅 Tab 内 Static，不染 StatusBar）

- **前置纠正**：`StatusBarPart` 只有 `SetText/SetIcon`（`ctl_StatusBarPart.go`），没有 `SetTextColor`；`msctls_statusbar32` 不走 `WmCtlColorStatic`。原计划“B3 染 StatusBar Part”不可实现，已砍。
- **做法**：在 Tab 页的 `WmCtlColorStatic` handler 内按状态分级 `p.Hdc().SetTextColor(...)`：Running 绿、失败/错误红、Pending/默认窗口文本色。只染**前景色**，背景刷子原样返回 `COLOR_BTNFACE+1`，避开 grayPage 坑。状态机存一个 `statusLevel` 变量（`setStatus` 同步更新），handler 内只读它；`setStatus` 后调 `Invalidate` 触发重绘。不创建 GDI 对象，无刷子泄漏。
- **StatusBar 侧状态表达**：用文案（`STCP x/y, XTCP a/b`）+ 可选 Part 图标，不用颜色。
- **验收**：Start 成功绿、报错红、Stop 恢复默认；切 Tab 无重影；Win7 正常。
- **风险/回滚**：低。

---

## Phase C —— 列表与操作效率

### C1. ListView 状态图标（`AddItem+SetIcon16`）

- **前置纠正**：当前 pin 版本无 `AddItemWithIcon16/32`（`grep` 无结果，原计划“已核实”有误）。正确用法（`ctl_ListViewItem.go:319`）：
  ```go
  it := lv.AddItem(a, b, c, d)
  it.SetIcon16(ui.IcoExt("txt")) // 或 ui.IcoId(<rsrc ID>)
  ```
  首次 `SetIcon16` 会建 imagelist（`setIconRaw` 内 `LVM_SETIMAGELIST`），`DeleteAllItems/rebuild` 后需重设。
- **做法**：
  - 图标来源默认 `ui.IcoExt("exe"/"dll")` 取系统 shell 图标，零资源成本；复用 A1 的 `IcoId` 为可选第二步（需先定 A1 的 ID）。
  - 首版只做**协议图标**（STCP/XTCP 区分）；按状态列挂 running/pending 图标需在 `refreshShareTable/refreshVisitTable` 里跟随更新，改动大，记 TODO 不做。
- **验收**：report 视图下 16px 图标正常；行增删/重建后图标不错位；与 C2 右键、`fitLastCol` 无冲突。
- **风险/回滚**：中（原计划标“低”偏乐观，imagelist + 重建逻辑需实测）。

### C2. 表格右键菜单（自建 popup + `WmCommand`）

- **做法**（已落地，与初版有差，原因见下）：
  1. `win.CreatePopupMenu()` 自建一级 popup，条目经 `InsertMenuItemByPos` + `MENUITEMINFO`（`MIIM_STRING|MIIM_ID`，`wstr.BufEncoder.Slice` 编码，逐条同步插入）填入；命令经 `TrackPopupMenu(TPM_RETURNCMD)` 直接取回 ID，**无需 `WM_COMMAND` 路由、无需分配控件 ID**。
  2. 右键经 `lv.On().NmRClick` 自行弹菜单（不走 windigo `showContextMenu`：该路径要求 `OptsListView().ContextMenu` 在创建期挂载且 popup 至少一层 submenu，而两表现已创建；`hContextMenu` 无公开 setter）。右键先按 `IItem` 选中行下条目（未选中才动），菜单按选择/文本状态灰显条目（`MFS_GRAYED`）；命令复用已提取的 `delShare/delVisit` 小函数 + 共享的 `copyText`（clipboard 依赖提前到本任务引入，C3a 只加按钮）。
  3. 菜单项：复制分享码（Host）/ 复制连接信息（Client）/ 删除选中 / 全选。空表右键菜单仍弹出、动作走提示，不崩；键盘菜单键是 `NmRClick` 覆盖不到的已知缺口（`Ctrl+A` + Delete 按钮仍可用）。
  > 偏差说明：初版“`OptsListView().ContextMenu` + `WmCommand`”在创建期后无法追加，改走 `NmRClick + RETURNCMD`，效果等价、代码更少。
- **验收**：右键弹出、命令与按钮等效；空表右键无崩；键盘菜单键（`followCursor=false` 分支）也能弹出。
- **风险/回滚**：中。

### C3a. 分享码一键复制（先做）

- **做法**：分享码 Edit（`txtShareCode`，多行只读高 72）旁加 Copy 按钮，`atotto/clipboard` 由 indirect 转 direct 依赖，复制 `txtShareCode.Text()`，成功走 `setStatus` 提示，失败（剪贴板被锁）弹 `MessageBox`。布局位置在计划中写死最终坐标（默认放分享码行右上，不挤占只读框）。
- **验收**：复制后可粘贴出完整分享码；锁定态有错误提示；中英文皆可。
- **风险/回滚**：极低。

### C3b. 按钮助记键（独立 PR，全量改 ID）

- **做法**：所有按钮文本加 `&`（如 `"&Add"`）。Win32 原生 Alt+快捷键行为。中文约定 `添加(&A)` 形式（`&` 放括号英文上，避免中文拼音冲突），中英文案都要定，且 `T()` ID 全变。
- **范围**：调用点 + `zh.toml` + 双语用例原子提交，不与 C3a 混在一个提交里。
- **验收**：Alt+字母触发对应按钮；中文显示无裸 `&`；`go test` 双语过。
- **风险/回滚**：低，但改动面大，必须独立提交。

### C4. GroupBox 分组（可选，排最后）

- **做法**：Host/Client 页内用 GroupBox 框出“连接参数 / 列表 / 分享码”三组。纯视觉改动。
- **验收**：切 Tab、DPI 缩放下边框不错位。
- **风险/回滚**：极低，收益也最低，放 C 末尾。

---

## Phase D —— 深度打磨（按需取用，可单独提 PR）

### D1. Toolbar 替代散装按钮

- **现状**：Start/Stop/Add/Delete/Config/Refresh 六个文本按钮散放。
- **做法**（已落地，与初版有差）：
  1. 每页一条 `ui.Toolbar`（默认即 `TBSTYLE_BUTTON|FLAT|LIST`），替换该页 Add/Delete/Start/Stop 四键；顶部输入行旁的 Add 并入工具栏。`Config`/`Refresh` 保留为普通按钮（主窗口底部无空间放第三条栏，不做全窗口重排）。
  2. `ToolbarWindow32` 创建期不接受坐标，按钮（`AddButton` 发 `TB_ADDBUTTONS`）必须等 HWND 有效：8 个按钮在 `WmShowWindow` 首秀块里加，随后 `SetWindowPos` 停到旧按钮行（share y206 / client y196，原 F2 组框内）。命令经 `page.On().WmCommand(id, co.CMD_MENU, fn)` 路由（HIWORD 为 0；ID 取 101-104/201-204，自动控件 ID 从 0xdfff 往下，无碰撞）。原 `BnClicked` 闭包提为命名函数复用。
  3. tooltip 经 `TbnGetInfoTip` 接（内容暂与标签同文）。图标暂用**纯文本**（`iconIndex -1 = I_IMAGENONE`）：shell 扩展图标语义不对，stock `IDI_*` 同理；等有按动作设计的 ico 资产再上 imagelist。
- **已知取舍**：工具栏文本去 `&`（原生栏不画 Alt 下划线）；页内动作的 Alt+ 快捷键随之失效，Tab/方向键 + 回车仍可用（栏带 `WS_TABSTOP`）。若不能接受，回滚本提交。**Windows 实机截图必验**（栏位置/宽度自适应、tooltip、命令等效、Tab 焦点）。
- **不做**：自绘按钮/换肤。

### D2. ListView 行状态着色（CustomDraw）

- **做法**：`lv.On().NmCustomDraw(func(p *win.NMLVCUSTOMDRAW) co.CDRF {...})`（`ctl_ListView.go:1067`，签名已核实）。按 Status 列文本染**前景色**：Running 绿 / 失败红 / Pending 灰。只碰文本色，不碰背景。注意处理选中态（选中高亮优先，不抢背景）、返回 `CDRF_NOTIFY...` 标准流程抄 MSDN + 本地版本实测。
- **成本**：中。需 Windows + Win7 实机验证 v6 样式下颜色正确，且与 C1 图标共存。
- **不做**：隔行换色（斑马纹要 custom-draw 背景，易踩 grayPage 坑，收益/风险比差）。

### D3. XTCP 探测进度条

- **做法**：`ui.ProgressBar` + `SetMarquee(true)`，`probeVisitPairs` 开始转、结束按 `Recommend` 结论停并 `SetMarquee(false)`。**所有 `SetMarquee/SetPos` 包 `wnd.UiThread`**（探测在后台 goroutine）；登录失败/`WaitLogin` 超时分支也要关 marquee，不能常转。
- **锚点二选一**：默认放状态栏上方（需 B2 后布局值）；备选探测期间小对话框（模态会 block，需非模态 + `closed` 原子检查，复杂度高）。默认推荐前者，不做后者除非另立项。
- **涉及 API**：`ProgressBar.SetMarquee/SetRange/SetPos/SetState`（`ctl_ProgressBar.go`）。

### D4. 日志框等宽字体

- **背景**：windigo 启动时 `globalUiFont.CreateUi()` 已给所有控件上 Segoe UI/Tahoma，只有日志对齐需要等宽。
- **做法**：`CreateFont("Consolas")` + `SendMessage(WM_SETFONT)` 手动作用到 `txtLog`（windigo 无现成 `SetFont`，需几行 raw `win` API）。`HFONT` 存全局变量，窗口关闭时 `DeleteObject`，常驻不删（删早了变野指针）。Win7 自带 Consolas（Vista 起），“缺失回退”基本走不到，仍保留回退分支。注意 Consolas 无 CJK 字形，中文靠回退，验收必须含中文行；DPI 变化后行高以实测为准。
- **成本**：低，但需 Windows 实机（含中文 + 150% DPI）确认。

### D5a. 双缓冲防闪烁

- `co.LVS_EX_DOUBLEBUFFER`（`co_co_comctl.go:632`，已核实存在）加入两个 ListView 的 `CtrlExStyle`。

### D5b. 批量刷新抑重绘

- `rebuildShareList/rebuildVisitList` 前后 `SetRedraw(false/true)` 包裹，`defer` 保证恢复（中途 panic 不锁死重绘）。

### D5c. SysLink 超链接

- `ui.NewSysLink`（`ctl_SysLink.go:22`）用于 Links 区标题或可点击 frps 地址，比 Static 地道。新增英文文案走 i18n + `zh.toml`；灰底进 `grayPage` 体系。
- D5a/b/c 三者不相关，**分三个提交**，不合批（原计划合一批违反“可 revert 干净”）。

---

## 实施顺序与验证

1. 顺序：**A1 → A2 → B1 → B2 → B3 → C1 → C2 → C3a → C3b → C4 → D 按需**。A、B 可各合一个提交；C 逐项提交（C3a/C3b 必须分开）；D 每项独立分支。
2. 每项完成后跑四件套：`make test vet` + `GOOS=windows go vet ./...` + `GOOS=windows go build ./...`；B2/B1/C2/D2 需 Windows 实机截图（含 Win7 一次：默认 100% + 150% DPI 各一张，状态栏贴底、表头、右键菜单可见）。
3. 任一项回归：按“风险/回滚”标注整体 revert 该任务提交，不跨任务混改，保证 `git revert` 干净。回归判定：空表无表头 / Win7 白块或切 Tab 重影 / 轮询闪烁 / 右键崩溃 / 分享码复制粘贴不一致，任一即 revert。
4. 文案：每新增一条英文 UI 文案，`zh.toml` 同步一条，`go test ./...` 覆盖；加 `&` 时全量 ID 迁移单列检查。

## 附：已核实 API 速查（本地 windigo 版本，`@v0.2.8-...981812`）

| 需求 | API | 源码位置 |
|---|---|---|
| 主窗口图标 | `OptsMain().ClassIconId(id)`（`VarOptsMain`） | `ui/wnd_RawMain.go:161`（原计划 `wndu_Main.go:59` 系 `NewMainDlg` 示例，引用错，已纠正） |
| 状态栏 | `ui.NewStatusBar`、`OptsStatusBar().FixedPart/FlexPart(/Icon)` | `ui/ctl_StatusBar.go:50,221-258`（`SBARS_SIZEGRIP` 仅父窗口可调时加） |
| 状态栏 Part | `Part.SetText/SetIcon`（无 `SetTextColor`，B3 不可染 Part） | `ui/ctl_StatusBarPart.go` |
| 列表声明列 | `OptsListView().Column(title, w)` | `ui/ctl_ListView.go:Column`（`WM_CREATE` 时建列） |
| 列表图标 | `AddItem(...) + Item(idx).SetIcon16/32(IcoId/IcoExt)`（无 `AddItemWithIcon`） | `ui/ctl_ListView.go:274`、`ui/ctl_ListViewItem.go:319,341` |
| 右键菜单 | `OptsListView().ContextMenu(hMENU)` + `win.CreatePopupMenu/InsertMenuItem` + `WmCommand`；注意 `showContextMenu` 取 `GetSubMenu(0)`，popup 至少一层 submenu | `ui/ctl_ListView.go:showContextMenu/lvLoadContextMenu`、`win/user_hmenu.go` |
| 数字微调 | `ui.NewUpDown`、`OptsUpDown().Range/SetValue`、`UpDown.SetRange/SetValue/Value` | `ui/ctl_UpDown.go:41-147`，默认 buddy 样式 `:176`，`AUTOBUDDY` 认 Z-order 紧前控件 |
| 进度条 | `ProgressBar.SetMarquee/SetState`（包 `UiThread` 调） | `ui/ctl_ProgressBar.go:65-134` |
| 超链接 | `ui.NewSysLink` | `ui/ctl_SysLink.go:22` |
| 行自绘 | `ListViewEvents.NmCustomDraw` | `ui/ctl_ListView.go:1067`（`NMLVCUSTOMDRAW → co.CDRF`）|
| 双缓冲 | `co.LVS_EX_DOUBLEBUFFER` | `co/co_comctl.go:632` |
| DPI | `ui.DpiX/DpiY/Dpi` | `ui/globalsPub.go:77-89` |
---

## 落地状态（2026-12-10/11，逐任务提交，可 `git revert` 单独回滚）

| 任务 | 提交 | 与初版的差 |
|---|---|---|
| A1 图标 | Phase A | `ClassIconId(2)` 实测锁定（rsrc manifest=1/group=2） |
| A2 列头 opts | Phase A | 宽度包 `DpiX`；`fitLastCol` 保留 |
| B1 UpDown | Phase B1 | 三处全改（含 Server 页）；Z-order 紧跟要求写明 |
| B2 StatusBar | Phase B2 | 主窗口 `WmCtlColorStatic` 已删；`SetText` 比对防闪烁 |
| B3 着色 | Phase B3 后回退 | 状态变色被指迷惑，已整段删除，回到 grayPage 原样 |
| C1 图标 | Phase C1 | `AddItemWithIcon` 不存在，改 `AddItem+SetIcon16` |
| C2 右键菜单 | Phase C2 | 改走 `NmRClick+TPM_RETURNCMD`（创建期后无法挂 opts 菜单）；clipboard 依赖提前到本任务 |
| C3a 复制按钮 | Phase C3a | 复用 `copyText`；Client Links 页对称加一个 |
| C3b 助记键 | Phase C3b | 独立提交；中文用 `绑定(&X)` 形 |
| C4 分组框 | Phase C4 | 无 `NewGroupBox`，改 `BS_GROUPBOX` Button；Links/Share-code 内标签并入组标题 |
| D1 Toolbar | Phase D1 + docs sync | 文本工具栏（无语义错误的假图标）；`Config/Refresh` 保留；页内 Alt+ 快捷键丢失（Tab/方向键可用） |
| D2 行着色 | Phase D2 | 整行 ITEMPREPAINT；按 `●/×` 前缀 + Pending 本地串判定；选中行走系统色 |
| D3 进度条 | Phase D3 | Client 页底部常驻条（仅探测时显示，refcount 防重叠） |
| D4 等宽字体 | Phase D4 | 首秀回调里 `CreateFont+WM_SETFONT`，`WmClose` 释放 |
| D5a/b/c | Phase D5a/b/c 三提交 | 双缓冲、抑重绘（defer）、SysLink（固定尺寸 + 擦除重绘防重影） |
| Toggle 化 Start/Stop | toggle 提交 | 每页单个切换键（Start 位，默认按钮样式）；Stop 远端槽位空出 |
| Toggle 挂 Logo | logo 提交后回退 | `BCM_SETIMAGELIST` 挂图后 toggle 疑似失活，先整段拿掉；toggle 右移至原 Stop 槽位（502） |
| Toggle 置顶 | toggle 置顶提交（后撤销） | 置顶不断刷问题依旧，证实是初始绘制缺失而非遮挡 |
| Toggle 进输入行 | toggle 进输入行提交 | toggle 搬回顶部输入行右端（老 Add 位），与工具栏彻底错开；置顶逻辑同步删除 |
| 输入行工作流 | 输入行提交 | 输入行收成 `[字段][Add][Start]`：Port 标签贴紧输入框，分享码框收窄；Add 进输入行，工具栏只留 Delete |
| 工具栏整条移除 | 工具栏移除提交 | Delete 键+整条栏删除，删除只走右键菜单/Ctrl+A；输入行 `[字段][Add][Start]` 不变 |
| CLI 显示 Target | CLI target 提交 | `Manager.TargetOf` 透传对端地址；client/host dashboard 均显示 target（缺省回退原名） |

**待 Windows 实机确认**（100% + 150% DPI，Win7 一次）：B2 贴底/闪烁、C4/D1/D3 布局、D2 配色、C2 菜单/D1 命令/D4 中文回退的截图；任一项回归按提交 revert。
