# EasyXTCP — 远程端口映射

EasyXTCP 可通过你自己的 frps 服务器，将 SSH、RDP、开发服务等本地端口映射给远端访问。

## 两种角色

- **Host（映射端，类似 frpc 的 proxy）**：选择要分享的本地服务，启动映射，并生成 share code。
- **Client（访问端，类似 frpc 的 visitor）**：输入 share code，启动本地监听，然后通过本机地址访问已分享的服务。

## 界面截图

![EasyXTCP Host 图形界面](docs/images/easyxtcp-host.jpg)

## Share code 使用流程

1. 在两台电脑上配置 EasyXTCP，使其使用同一台 frps 服务器。
2. 在 **Host** 端添加要分享的目标，例如 `127.0.0.1:3389`，然后启动。
3. 复制生成的 share code，私下发给需要访问的 **Client** 用户。请像保护密码一样保护此代码：持有者可以连接代码中包含的目标。
4. **Client** 粘贴 share code，按需设置本地监听端口并启动，然后连接界面显示的本地地址和端口。

一个 Host share code 可以包含多个目标。使用映射期间，两端都需要保持 EasyXTCP 运行；任一端停止都会结束对应的连接。

## 配置 frps 服务器

将 `server.toml.example` 复制为 EasyXTCP 同目录下的 `server.toml`，填写 frps 服务器地址和端口；服务器启用了认证时，也要填写 Token。Host 和 Client 都应配置为使用同一台服务器。

EasyXTCP 还需要对应平台的 `frpc` 程序（Windows 下为 `frpc.exe`）。将它放在 EasyXTCP 同目录，或确保它位于系统 `PATH` 中。

## 使用 EasyXTCP

### Windows

运行 EasyXTCP 打开图形界面：

1. 在 **Host** 页添加一个或多个本地目标，启动后复制 share code。
2. 在 **Client** 页粘贴 share code，按需设置本地监听端口并启动。
3. 连接 Client 页显示的本地地址（默认是 `127.0.0.1`）。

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

内置版本号为 `0.1.0`。可通过链接参数 `-X main.version=...` 覆盖，也可向 Make 目标传入 `VERSION=...`。

```bash
# Linux
go build -ldflags "-X main.version=0.1.1" -o easyxtcp .

# Windows 图形界面
go build -ldflags "-H=windowsgui -X main.version=0.1.1" -o easyxtcp.exe .

# 也可使用 Make 目标
make linux VERSION=0.1.1
```

## 许可证

MIT，详见 [LICENSE](LICENSE)。

English: [README.md](README.md).
