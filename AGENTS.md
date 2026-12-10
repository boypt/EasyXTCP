# AGENTS.md — xfrp 开发要点

frpc 的包装终端：内置一套 frps，STCP 受控端/控制端一键切换。
Windows 原生 GUI（windigo），Linux 命令行/交互菜单。

## 常用命令

```bash
make linux windows   # 双平台 amd64 构建（已验证可交叉编译）
make dist            # 组装 dist/linux-amd64 dist/windows-amd64（含 frpc 二进制+模板+README）
make test vet        # 单测 / 静态检查
./xfrp share --target 127.0.0.1:3389        # 受控端
./xfrp visit --code xfrp1.xxx --bind 127.0.0.1:6000  # 控制端
```

## 架构

- `main.go` / `gui_stub.go`（`!windows` 交互 CLI）/ `gui_windows.go`（`windows` 原生 GUI）
- `internal/config`：`server.toml` 解析（`load.go`）+ frpc.toml 生成（`toml.go`）
- `internal/share`：分享码 `xfrp1.` + base64url(JSON)，随机名/密钥
- `internal/frpc`：同目录 frpc 查找、子进程启停、webServer 状态轮询

## 关键约定（踩过的坑，别回退）

1. **frps 信息只从 `server.toml` 读**（运行当前目录→程序所在目录），`server.toml` 真实文件永不入库
   （`.gitignore` 已配）。改模板只改 `server.toml.example`。
2. **`transport.*` 原样透传**：`server.toml` 里 `transport.tls.enable / wireProtocol / serverName` 等
   dotted key 直接写入生成的 frpc.toml；`tlsEnable` 平键仅作无透传行时的回退。
3. **frp 没有 visitor 运行态接口**（已用 deepwiki 向 fatedier/frp 源码 + 实测双重确认，
   `/api/status` 永远只返回 proxies）。控制端表格 = `GET /api/visitor/{name}/config` 存在与否
   + frpc 日志里的隧道报错（`[xxx_visitor]` + 关键词，3 分钟有效；`recordVisitorErr`），
   不实拨（裸 Dial 接通的是本地监听，隧道死了一样通，曾长期误报“可连接”，已踩坑）。
   XTCP 拨号探测只留后台（`Recommend` 自带，并含 STCP 速关锚定），结论只进状态栏文字/CLI `[Probe]` 行。
4. **GUI 只连 server.toml 里的一台服务器**，无服务器选择；**关闭窗口即停转发**
  （`wnd.On().WmClose → mgr.Stop()`），不驻留后台、不做托盘。
5. **windigo 文件有 `//go:build windows`**，Linux 下 `go vet/test` 会跳过它；
   Windows 交叉编译 `GOOS=windows go build ./...` 必须通过。windigo API 以本地
   module cache（`go env GOMODCACHE/.../windigo@*/ui`）和 deepwiki 为准，别硬猜
   （`ui.Static` 没有 `SetText`，要用 `Hwnd().SetWindowText`）。
6. **CLI 每次用随机空闲端口做 webServer**（避开 7400 冲突）；GUI 受控 7400/控制 7401 固定。
7. 联调固定套路：`python3 -m http.server <port>` 做假目标 → `share` → 取分享码 →
   `visit --bind` → `curl` 穿隧道验证 + 看 `[状态]` 行；后台进程一律套 `timeout` 自收，
   生成的 `frpc-*.toml` 测完删除（已 gitignore）。
8. `bin/` 下 frp 官方包仅作分发备查，不入库；`make dist` 从那里取对应平台 frpc。
9. 双协议：受控端每目标一组 STCP+XTCP（后缀取 sha256(本机出口IP|目标) 前 8 位、同密钥，同机同目标重跑同名；XTCP 即 P2P 优先、STCP 保底中转），
   受控端启动前 `frpc nathole discover` 预检（`internal/frpc/nathole.go`）：EasyNAT/公网 → 双协议，
   HardNAT → 仅 STCP（XName 留空，控制端自动降级），检测失败 fail-open 走双协议。
   分享码 V3 一码多目标（`Dests` 列表）；控制端 visitors + `--p2p-bind`（首对端口，后续顺序+2），启动后等登录再
   10×2s 实拨 XTCP 探测并给出二选一建议（多连接逐个并行）；不兼容旧版分享码；XTCP 的 STUN
   默认 `stun.easyvoip.com:3478`，`server.toml` 可配 `natHoleStunServer` 透传覆盖。
10. 服务器配置可编辑：`internal/config/serverfile.go` 提供空白模板生成（`BlankTemplate`/
    `EnsureServerToml`）、序列化（`FormatServer`）与有效 TLS 判定（`EffectiveTLS`/`ApplyTLS`，
    Extra 行优先）；GUI「服务器配置」按钮开 Modal 编辑器、无文件时走首次配置小窗口，
    CLI 缺文件时生成空白模板并提示填入；空 `serverAddr`/非法端口现在解析即报错。
11. GUI（windows）约定：Tab 分页（受控端多目标 ListView + 控制端多连接 ListView），
    两端各共用一个 frpc 进程（`FrpcTomlShareMulti` 一个 toml 多组 proxies，
    `FrpcTomlVisitMulti` 一个 toml 多组 visitors；每目标/每连接独立分享码与本地端口对，
    `Manager.Pairs` 承载多连接，状态/探测/建议逐个合并；多分享码须同源，连接时校验）。
    frpc 进程常驻 GUI 生命周期：运行中增删改配置只重写 toml + `GET /api/reload`
    （`Manager.Reload`；热增删不断现有隧道、不重登录；坏 toml 报 400 且原配置继续跑，
    调用方回滚列表）；「停止」= 杀进程（语义不变），关窗同样杀进程。
    `PUT /api/config` 禁用：实测无校验，坏内容照收 200 并清空运行配置+落盘，
    会掀翻正在跑的隧道；只用“先写文件（0600）再 reload”这一条路。
    `/api/store/*` 细粒度接口（需 `store.path` 开启）已验证可用（增删改查/热生效/重启恢复/0600 落盘），
    但暂不采用：字段放错层级会被静默丢弃（照收 200），且与文件双源头互斥（同名以 store 为准，
    混用会被 shadow）；reload 已满足“不断隧道热更新”，切过去零收益。
    会话快照（服务端/NAT 结论/web 凭证）启动时冻结，运行中 `server.toml` 修改只影响下次启动；
    控制端热添加限同源分享码。生成 toml 固定 `loginFailExit = false`（服务端掉线只重试不退出）。
    注册 `WmClose` 后必须显式 `DestroyWindow()`，否则 windigo 不再走 `DefWindowProc`、
    点 X 关不掉（已踩坑）；后台探测 goroutine 碰 UI 前先查 `closed` 原子标志；
    Tab 页控件以 `tabs.Item(i).Child()` 为 parent；ListView 用
    `AddCol/AddItem/SelectedItems/Index` 读写行。
12. windigo 控件 HWND 懒创建（父窗口 `WM_CREATE` 时才建）：初值必须经 `OptsEdit().Text()` /
    `OptsCheckBox().State()` 传入，`ShowModal`/`RunAsMain` 之前调 `SetText`/`SetCheck` 会打在
    空句柄上静默丢失（已踩坑：编辑器不显示当前值）。
13. 关 Modal 必须经 `SendMessage(WM_CLOSE)` 走默认处理（含恢复父窗口启用）；
    直接 `DestroyWindow()` 会跳过恢复，父窗口永久禁用、形如卡死（已踩坑：编辑器按取消主窗口冻结）。
14. ListView 的 `AddCol`/`AddItem` 失败即 panic；控件 HWND 懒创建，`RunAsMain` 之前调 `AddCol`，
    零句柄 `SendMessage` 返回 `(0,nil)` 不报错、列静默丢失，运行时第一个 `AddItem` 必 panic、
    进程直接消失（已踩坑：控制端贴码添加即崩）。列在窗口首次 `WmShowWindow` 时建（此时 HWND 已有效，
    空表也有列头）；`ensure` 带 `Hwnd()==0` 重试守卫（未建好不置位，添加按钮处调用兜底）。
    注意 windigo 同一消息只执行最后注册的 handler（`stop here`），`WmShowWindow` 全程序只注册一次，
    首次显示块（含表头初始化+Win7 钳位+无配置弹窗）统一放在列定义之后。
    排查 Windows 崩溃可用带控制台构建（去掉 `-H=windowsgui`）看 panic 堆栈。
15. 日志窗：只读多行 Edit（去 `WS_TABSTOP` + `EnSetFocus` 弹回主窗口，故无光标），`appendLog` 累积
    最近 300 行（按行从旧往新丢，内存有界），`\r\n` 连接并 `SetSelection(大值,大值)` 钉住末尾；
    状态栏每次变更同步记一笔 `[状态]` 进日志窗（翻阅可追溯）；frpc 子进程 Windows 下
    `SysProcAttr{HideWindow:true}` 后台跑（`internal/frpc/hidewindow_*.go`，Linux 为空实现）。
    frpc 日志颜色码：生成配置里写 `log.disablePrintColor = true` 从源头关闭（已实测 0.72 有效），
    GUI 侧 `frpc.StripANSI` 再滤一遍防杂牌二进制。
    frpc 的 http 中间件对每次 API 访问打两行（`http request/response [/api/...]`），我们每 5 秒
    轮询一次会刷屏：`Manager.pump` 默认滤掉 `[/api/` 访问行（`isSelfPollNoise`），
    CLI `--debug` 经 `ShowAPILog` 透出排障；登录态提取在过滤之前，不受影响。
16. Linux 交互菜单用 charmbracelet/huh（`gui_stub.go`，`//go:build !windows`）：Select 选模式→
    Input/Confirm 分步填表（Validate 即时校验，`ErrUserAborted` 静默退出）；无 TTY 时回退
    `runGuiPlain` 行读取（管道/脚本可用）；显示用 lipgloss 点缀标题与探测行（非 TTY 自动纯文本）。
17. CLI 状态展示：TTY 且非 debug 时进 Bubble Tea 仪表盘（`cli_dashboard*.go`），按目标分行
    （控制端：名称/STCP/XTCP 监听；受控端：名称/类型/运行态），5 秒原地刷新，q 退出。
    数据源是 `Manager.PairStates`/`ProxyStates`（与 `QueryStatus`/`Recommend` 同源，已重构复用）；
    Windows 下 `maybeDashboard` 恒返回 false（状态进 GUI 日志窗）。
18. 分享密钥复用：`internal/share/sharecache.go` 按目标缓存随机密钥
    （`CacheFilePath(stcpName)`：系统临时目录下一目标一文件，
    文件名 `xfrp-share-<用户>-<连接名>.cache`，0600；连接名自带 hash 后缀区分机器/目标，
    用户名（环境变量读不到回退 uid）隔离同机多用户；旧版单文件格式自动迁移；
    重启清空临时目录后换新），
    TTL（默认 24h，CLI `--ttl` 可调，0 强制换新）内重分享得同一段分享码；GUI 同规则（删目标重加也沿用）。
    密钥始终随机生成，不按时间派生（可预测即 unsafe）。
19. Windows GUI 需要 manifest 6.0（`xfrp.manifest` + `app_windows_amd64.syso` 已入库）：
    无 manifest 时全是 comctl32 v5 经典样式，各窗口字体参差不齐；v6 依赖统一为 Visual Styles。
    改 manifest 后跑 `make manifest` 再生 syso（要网络跑 rsrc 工具）；日常构建直接吃已入库的 syso。
20. 国际化：文案统一走 `internal/i18n.T/Tf`（中文在前，英文在后），Linux 按 `LANG`/`LC_*`、Windows 按显示语言判定；
    英文按钮用短词（Add/Delete/Start/Stop/Config/Refresh/Save）以适配固定宽度；单测用 `init` 锁中文 + EN 用例双覆盖。
    注意：`fmt.Errorf(i18n.T(...))` 无参会被 vet 判 non-constant format，必须用 `errors.New`；有参的可直接传。
21. win7 包固定 amd64（`make` 默认同时出 linux-amd64 与 windows-win7-amd64，`/opt/go-win7` 工具链，`dist/windows-amd64-win7/`）：
    i686 已弃——windigo 上游 32 位传参 bug 太多（POINT 打包截断，`Center(true)` 在 386 下必飞窗，
    已另提上游 PR `rodrigocfd/windigo#61`）；amd64 直接吃已入库的 `app_windows_amd64.syso`，
    无需单独 manifest。主窗口另有 `ensureMainVisible` 钳位兜底（`gui_windows.go`），多屏异常布局也落回主屏。
22. 文字标签底色：不要显式设色，也不做透明。Static 无人处理 `WM_CTLCOLORSTATIC` 时
    DefWindowProc 给白底，在灰底主窗口上就是白块；但父窗口带 `WS_CLIPCHILDREN`，
    擦除会裁掉子控件区，透明标签切 Tab 必拖影（已踩坑：两页文字重叠）。
    正确做法是 `staticBg` 返回与父窗口一致的**不透明**刷（主窗口/弹窗 `COLOR_BTNFACE`），
    无白块也不拖影。Tab 子页容器由 windigo 内部创建（改不了类刷，默认纯白），
    要统一全灰经典风就用 `grayPage`（擦除消息刷灰 + 标签刷同步换灰）。
