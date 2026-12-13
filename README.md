# EasyXTCP — Remote Port Mapping

EasyXTCP lets you map local services such as SSH, RDP, or a development server so they can be reached remotely through your own frps server.

## Two roles

- **Host** (similar to an frpc **proxy**): selects the local service or services to share, starts the mapping, and gets a share code.
- **Client** (similar to an frpc **visitor**): enters the share code, starts a local connection, and accesses the shared service through that local address.
- **Custom**: browsing to or dropping a `.toml` frpc config opens it in the table and starts it immediately. Launching EasyXTCP with a `.toml` path also opens it in Custom and starts it; on Windows, you can drag a `.toml` file onto the EasyXTCP `.exe` to launch that config directly. Custom runs as a separate process and can run alongside Host/Client.

## GUI screenshot

![EasyXTCP Host GUI](docs/images/easyxtcp-host.jpg)

## Share code workflow

1. Configure the Host to use an frps server; the Client learns its address from the share code.
2. On the **Host**, select a target such as `127.0.0.1:3389` and start sharing.
3. Copy the generated share code and send it to the intended **Client** user. Treat the code like a password: anyone with it may connect to the shared targets.
4. On the **Client**, paste the code, choose a local listening port, and start. Connect your application to the displayed local address and port.

A single Host share code can include multiple targets. Keep EasyXTCP running on both sides while using the mapping. Stopping either side ends its part of the connection.

## Configure the frps server

For **Host**, copy `server.toml.example` to `server.toml` next to EasyXTCP, then set the address and port of your frps server. Add the token if your server requires authentication. EasyXTCP checks this config when Host forwarding starts. **Client** uses the server address in the share code and does not require a local `server.toml`.

EasyXTCP also requires the matching `frpc` executable (`frpc.exe` on Windows). Place it next to EasyXTCP or make it available on `PATH`.

## Using EasyXTCP

### Windows

Run EasyXTCP to open the GUI:

1. On the **Host** tab, add one or more local targets — forwarding starts on the first add — then copy the share code.
2. On the **Client** tab, paste the share code and set the local listening port if needed — the connection starts on add.
3. Or open the **Custom** tab, browse to or drop an frpc TOML config, review its proxies and visitors — it starts automatically once the file parses successfully.
4. Custom runs independently from Host/Client; the global Start/Stop button controls the instance belonging to the selected tab. Closing the window stops both.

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

The built-in version is `0.2.0`. Override it at link time with `-X main.version=...`, or pass `VERSION=...` to a Make target.

```bash
# Linux
go build -ldflags "-X main.version=0.2.0" -o easyxtcp .

# Windows GUI
go build -ldflags "-H=windowsgui -X main.version=0.2.0" -o easyxtcp.exe .

# Or use a Make target
make linux VERSION=0.2.0
```

## License

MIT — see [LICENSE](LICENSE).

中文文档：[README.zh-CN.md](README.zh-CN.md).
