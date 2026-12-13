# EasyXTCP — 远程端口映射

EasyXTCP 可通过你自己的 frps 服务器，将 SSH、RDP、开发服务等本地端口映射给远端访问。

## 两种角色

- **Host（映射端，类似 frpc 的 proxy）**：选择要分享的本地服务，启动映射，并生成 share code。
- **Client（访问端，类似 frpc 的 visitor）**：输入 share code，启动本地监听，然后通过本机地址访问已分享的服务。
- **Custom（自定义）**：浏览选择或拖入 `.toml` frpc 配置后，会在表格中列出配置并立即启动；启动程序时传入 `.toml` 文件路径，也会自动进入 Custom 并启动配置。在 Windows 上，可将 `.toml` 文件拖到 EasyXTCP 的 `.exe` 上，直接用该配置启动。Custom 作为独立进程运行，可与 Host/Client 同时运行。

## 界面截图

![EasyXTCP Host 图形界面](docs/images/easyxtcp-host.jpg)

## Share code 使用流程

1. 配置 Host 使用一台 frps 服务器；Client 会从分享码读取服务器地址。
2. 在 **Host** 端添加要分享的目标，例如 `127.0.0.1:3389`，添加后自动启动转发。
3. 复制生成的 share code，私下发给需要访问的 **Client** 用户。请像保护密码一样保护此代码：持有者可以连接代码中包含的目标。
4. **Client** 粘贴 share code，按需设置本地监听端口，添加后自动启动，然后连接界面显示的本地地址和端口。

一个 Host share code 可以包含多个目标。使用映射期间，两端都需要保持 EasyXTCP 运行；任一端停止都会结束对应的连接。

## 配置 frps 服务器

**Host** 需要 `server.toml`：将 `server.toml.example` 复制到 EasyXTCP 同目录并填写 frps 地址、端口和所需 Token。EasyXTCP 在 Host 启动转发时检查此配置。**Client** 使用分享码中的服务器地址，不要求本地有 `server.toml`。

EasyXTCP 还需要对应平台的 `frpc` 程序（Windows 下为 `frpc.exe`）。将它放在 EasyXTCP 同目录，或确保它位于系统 `PATH` 中。

## 使用 EasyXTCP

### Windows

运行 EasyXTCP 打开图形界面：

1. 在 **Host** 页添加一个或多个本地目标（首次添加自动启动），然后复制 share code。
2. 在 **Client** 页粘贴 share code，按需设置本地监听端口（添加后自动启动）。
3. 连接 Client 页显示的本地地址（默认是 `127.0.0.1`）。
4. 也可在 **Custom** 页浏览选择或拖入 frpc TOML 配置；查看其中的 proxies 和 visitors，文件解析无误时程序会自动启动。

Custom 与 Host/Client 使用独立 frpc 进程，可并行运行。全局“启动/停止”按钮控制当前标签页对应的实例；关闭窗口时两个实例都会停止。

Windows 发行版特意使用兼容 Windows 7 及更高版本的 Go 工具链构建。

### Linux

在终端运行 EasyXTCP。Host 可用逗号分隔多个目标：

```bash
./easyxtcp share --target 127.0.0.1:3389
```

复制 Host 输出的 share code。在 Client 端替换示例代码，并选择本地监听端口：

```bash
./easyxtcp visit --code 'easyxtcp1.example' --bind 127.0.0.1:6000
```

然后将应用连接到 `127.0.0.1:6000`。Client 默认只监听本机回环地址，因此只能从 Client 所在电脑访问。

Host 分享多个服务时，用逗号分隔目标：

```bash
./easyxtcp share --target 127.0.0.1:3389,127.0.0.1:22
```

在终端按 `Ctrl+C` 停止 CLI 会话。关闭 Windows 窗口会停止该会话的端口映射。

## 构建

内置版本号为 `0.2.0`。可通过链接参数 `-X main.version=...` 覆盖，也可向 Make 目标传入 `VERSION=...`。

```bash
# Linux
go build -ldflags "-X main.version=0.2.0" -o easyxtcp .

# Windows 图形界面
go build -ldflags "-H=windowsgui -X main.version=0.2.0" -o easyxtcp.exe .

# 也可使用 Make 目标
make linux VERSION=0.2.0
```

## 许可证

MIT，详见 [LICENSE](LICENSE)。

English: [README.md](README.md).
