# EasyXTCP — Remote Port Mapping

EasyXTCP lets you map local services such as SSH, RDP, or a development server so they can be reached remotely through your own frps server.

## Two roles

- **Host** (similar to an frpc **proxy**): selects the local service or services to share, starts the mapping, and gets a share code.
- **Client** (similar to an frpc **visitor**): enters the share code, starts a local connection, and accesses the shared service through that local address.

## GUI screenshot

![EasyXTCP Host GUI](docs/images/easyxtcp-host.jpg)

## Share code workflow

1. Configure EasyXTCP on both computers to use the same frps server.
2. On the **Host**, select a target such as `127.0.0.1:3389` and start sharing.
3. Copy the generated share code and send it to the intended **Client** user. Treat the code like a password: anyone with it may connect to the shared targets.
4. On the **Client**, paste the code, choose a local listening port, and start. Connect your application to the displayed local address and port.

A single Host share code can include multiple targets. Keep EasyXTCP running on both sides while using the mapping. Stopping either side ends its part of the connection.

## Configure the frps server

Copy `server.toml.example` to `server.toml` next to EasyXTCP, then set the address and port of your frps server. Add the token if your server requires authentication. Configure both Host and Client to use the same server.

EasyXTCP also requires the matching `frpc` executable (`frpc.exe` on Windows). Place it next to EasyXTCP or make it available on `PATH`.

## Using EasyXTCP

### Windows

Run EasyXTCP to open the GUI:

1. On the **Host** tab, add one or more local targets, start, then copy the share code.
2. On the **Client** tab, paste the share code, set the local listening port if needed, and start.
3. Connect to the local address shown on the Client tab (by default, `127.0.0.1`).

The Windows release is built with a Go toolchain compatible with Windows 7 and later.

### Linux

Run EasyXTCP from a terminal. On the Host, specify one or more comma-separated targets:

```bash
./easyxtcp share --target 127.0.0.1:3389
```

Copy the share code printed by the Host. On the Client, replace the example code and choose a local port:

```bash
./easyxtcp visit --code 'easyxtcp1.example' --bind 127.0.0.1:6000
```

Then connect your application to `127.0.0.1:6000`. The Client listener uses loopback by default, so it is available only on that computer.

To share multiple services from the Host, separate targets with commas:

```bash
./easyxtcp share --target 127.0.0.1:3389,127.0.0.1:22
```

Press `Ctrl+C` in the terminal to stop a CLI session. Closing the Windows window stops its forwarding session.

## Build

The built-in version is `0.1.1`. Override it at link time with `-X main.version=...`, or pass `VERSION=...` to a Make target.

```bash
# Linux
go build -ldflags "-X main.version=0.1.1" -o easyxtcp .

# Windows GUI
go build -ldflags "-H=windowsgui -X main.version=0.1.1" -o easyxtcp.exe .

# Or use a Make target
make linux VERSION=0.1.1
```

## License

MIT — see [LICENSE](LICENSE).

中文文档：[README.zh-CN.md](README.zh-CN.md).
