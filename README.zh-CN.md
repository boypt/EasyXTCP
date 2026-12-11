# EasyXTCP — 远程端口映射

EasyXTCP 是一款远程端口映射工具，可将 SSH、RDP、MySQL 等本地服务安全地映射给远端操作者访问。
配置自有 frps 服务器（`server.toml`）后，在映射端添加目标端口，访问端粘贴分享码即可连接。

English version: [README.md](README.md).

- **受控端**：界面指定目标地址和端口（可多个）→ 每个目标一组 STCP+XTCP（代理名为目标地址加 `stcp_`/`xtcp_` 前缀，重跑同名，frps 列表可读；整码共用一个密钥，按用户缓存复用，见下）→ 输出 `frpc.toml` + **一段**分享码（含全部目标，一次贴入）。
- **控制端**：贴入**一段**分享码 → 自动拆成多行（每行一对本地端口，顺序+2）→ 生成本地多监听的 STCP+XTCP visitors（`frpc.toml`，单 frpc 进程）→ 启动后逐个自动探测 XTCP 打洞，
  通则提示优先用 P2P 端口（XTCP 低延迟），不通则提示用 STCP 中转端口；多码须与进程服务器同源（一个进程只连一台 frps）。
- 生成的配置带 frp `user`：顶层 `user` 是受控端登录名加随机后缀（如 `alice-3f9a2c1b`；其中的点会换成横杠，不与 `user.代理名` 的分隔点混淆），每个 visitor 带显式的 `serverUser`，每个受控端代理带 `allowUsers = ["*"]`（密钥才是真正的凭证）。frps 以 `user.代理名` 前缀区分不同组，同用户默认互访，有 `allowUsers` 时跨用户也可互访。
- 分享码一码多目标：一个用户加一个全部目标共用的密钥。
- 两端永远走双协议；启动后按连接实拨探测，P2P 和中转二选一（并行逐个）；HardNAT 主机上的 XTCP 行会报隧道异常，控制端自动回落到中转。
  STUN 不可达等检测失败时 fail-open，仍尝试双协议。
- 每次生成配置都会启用 frpc 自带 `webServer`，程序轮询其 API 在界面上反映连接状态：
  受控端读 `GET /api/status`（STCP/XTCP 运行态）；控制端因 frp 未提供 visitor 运行态接口（已用 deepwiki 向 fatedier/frp 源码确认），
  改为校验 `GET /api/visitor/{name}/config` + 本地监听端口实拨 + frpc 日志登录态三合一判定（STCP 与 XTCP 逐个校验）。
- XTCP 打洞用 STUN 默认 `stun.easyvoip.com:3478`；如需自建，在 `server.toml` 加 `natHoleStunServer = "host:port"`，会透传进生成的 frpc 配置。
- frpc 二进制分发：放在本程序**同目录**（`frpc` / `frpc.exe`），程序按“程序目录 → 当前目录 → PATH”查找执行。

## 平台

- **Windows**：原生 GUI（windigo），双击运行。Tab 分页隔离「受控端/控制端」（界面跟随系统语言：中文系统显示中文，其他语言显示英文，见下）。
  受控端页可添加多个目标（列表按目标×协议分行展示，全部目标共用一段分享码），
  控制端页可添加多个连接（多段分享码须同源且同用户），每个连接独立本地端口对。
  底部栏一个全局启动/停止按钮驱动单个 frpc 进程同时跑两端；运行中增删改自动热加载（不断现有隧道、不重登录），删光则自动停止。
  点 X 关闭窗口即停转发并退出程序。
- **Linux**：仅使用命令行参数，通过 `share` 或 `visit` 子命令运行；不带参数时显示用法。
  状态行用 lipgloss 着色展示（管道重定向时自动退化纯文本）。

## 国际化

界面语言跟随系统：中文系统显示中文，其他语言显示英文（`internal/i18n` 按 `LANG`/`LC_*` 或 Windows 显示语言判定）。
英文原文写在代码里（`T("...")`），中文翻译在 `internal/i18n/locales/zh.toml`（内嵌，缺翻译时回退英文）。
英文下按钮等固定文案做了精简适配（如 Config/Refresh/Save），布局不变。

## 构建

```bash
# Linux
go build -o easyxtcp .

# Windows（在 Windows 上执行，生成无控制台窗口的 GUI）
go build -trimpath -ldflags "-s -w -H=windowsgui" -o easyxtcp.exe .
```

## 使用

```bash
# 受控端（多目标用逗号分隔，共用一段分享码；`host` 是 `share` 的别名）
./easyxtcp share --target 127.0.0.1:3389,192.168.1.10:22

# 同一用户 24 小时内重分享会沿用组密钥、分享码不变（控制端不用换码）；
# 组密钥按用户分文件记在系统临时目录（Linux /tmp，Windows %TEMP%），文件名带用户名
# （如 easyxtcp-share-alice.cache，0600）；--ttl 0 强制换新，或直接删对应文件
# （重启系统清空临时目录后会换新）
./easyxtcp share --target 127.0.0.1:3389 --ttl 0

# CLI 默认只显示提炼后的状态（名称: 状态），frpc 原始日志不刷屏；
# 加 --debug 才显示完整日志（visit 同理）
./easyxtcp share --target 127.0.0.1:3389 --debug

# 状态行在终端下原地刷新（管道重定向时自动改逐行）；Ctrl+C 退出并停止 frpc

# 终端下默认进入 Bubble Tea 仪表盘：按目标分行（名称/类型/状态，或 STCP/XTCP 监听），
# 每 5 秒原地刷新，q 退出；--debug 或管道重定向时退回逐行 [状态] 输出

# 控制端（--p2p-bind 可省，默认取 bind 端口+1，占用则另找空闲端口；`client` 是 `visit` 的别名）
./easyxtcp visit --code easyxtcp1.xxxxx --bind 127.0.0.1:6000 --p2p-bind 127.0.0.1:6001

# 控制端监听地址：--listen 设置全局本地监听 IP（默认 127.0.0.1，仅本机）；
# 0.0.0.0 为全地址监听（局域网可达，注意暴露面）。
# --bind/--p2p-bind 中的 host 会覆盖对应协议的 --listen。
./easyxtcp visit --code easyxtcp1.xxxxx --listen 0.0.0.0 --bind 0.0.0.0:6000

# Linux 下不带参数时显示用法
./easyxtcp
```

## 服务器配置（server.toml）

- 首次启动若找不到 `server.toml`：Linux CLI 会在当前目录生成一份**空白模板并提示填入**后退出；
  Windows GUI 会弹出**首次配置窗口**，填好保存后自动进入主界面。
- 主界面新增**「服务器配置」按钮**，随时打开编辑框修改：服务器地址/端口、Token、
  TLS 开关（勾选）、STUN 服务器、以及 `transport.*` 透传行（一行一条），保存后标题栏与后续生成即生效。

## 发布前必做

1. 把 `server.toml.example` 复制为 `server.toml`，填真实 frps 信息，放在 `easyxtcp` **运行时的当前目录**下（`server.toml` 已加入 `.gitignore`，不会误提交）。
   `transport.*` 行会原样透传进生成的 frpc 配置。
2. 把对应平台的 frpc 二进制与 `easyxtcp` 放在同一目录分发。`make dist` 会生成 `dist/linux-amd64.zip` 和 `dist/windows-amd64.zip`；Windows 程序使用 `/opt/go-win7` 下的 Go 工具链构建，该工具链来自 [XTLS/go-win7](https://github.com/XTLS/go-win7)。Windows 压缩包内的 Win7 兼容版 frpc 来自 [boypt/frp-win7](https://github.com/boypt/frp-win7)（存放在 `bin/frp_v0.72.0_windows_amd64_win7/`）。仓库 `bin/` 下也保留了 Linux frp 0.72.0 包供参考。
3. 在 Windows 上编译验证 GUI（本机为 Linux，仅保证 CLI 与交叉编译通过）。
4. 关闭窗口即停止转发，不驻留后台；分享码为 `easyxtcp1.` + base64 文本。
