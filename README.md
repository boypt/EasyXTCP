# EasyXTCP — Remote Port Mapping

EasyXTCP is a remote port mapping tool for securely exposing local services such as SSH, RDP, and MySQL
to remote operators. Configure your own frps server (`server.toml`), map target ports on the host side,
then connect to them from the client side with a share code.

- **Host**: pick target address(es) and port(s) in the UI → one STCP+XTCP proxy group per target (proxy names are the target address with an `stcp_`/`xtcp_` prefix, so reruns reuse names and frps lists readable entries; one key is shared by the whole code, cached per user, see below) → emits `frpc.toml` plus **one** share code (covers all targets, paste it once).
- **Client**: paste **one** share code → it is automatically split into lines (one local port pair per line, ports auto-increment by 2) → generates local multi-listen STCP+XTCP visitors (`frpc.toml`, single frpc process) → after starting, each connection is auto-probed for XTCP hole punching:
  success means prefer the P2P port (XTCP, lower latency), otherwise use the STCP relay port; extra codes must share the process server's origin (one process talks to one frps).
- The generated configs carry the frp `user`: top-level `user` is the host's login name plus a random suffix (e.g. `alice-3f9a2c1b`; dots become dashes so it never blurs with the `user.proxy` separator), every visitor carries its explicit `serverUser`, and every host proxy carries `allowUsers = ["*"]` (the key stays the real credential). frps tells groups apart by the `user.proxy` prefix; same-user visits work by default, cross-user visits work given `allowUsers`.
- Share codes pack multiple targets into one code: one frp user plus one secretKey shared by all targets.
- Both sides start dual-protocol; per-connection live probes after login pick P2P or relay (parallel per connection); on HardNAT hosts the XTCP rows simply report tunnel errors and the client falls back to relay.
  Detection failures (e.g. unreachable STUN) fail open and still try dual-protocol.
- Every generated config enables frpc's built-in `webServer`, and the program polls its API to reflect connection status in the UI:
  the host reads `GET /api/status` (STCP/XTCP running state); the client side has no visitor runtime API from frp (confirmed against fatedier/frp sources via deepwiki),
  so it uses a triple check of `GET /api/visitor/{name}/config` + local listen-port dial + frpc log login state (STCP and XTCP checked one by one).
- XTCP hole punching uses STUN `stun.easyvoip.com:3478` by default; to use your own server, set `natHoleStunServer = "host:port"` in `server.toml` and it is passed through into the generated frpc config.
- frpc binary distribution: place it in **the same directory** as this program (`frpc` / `frpc.exe`); lookup order is "program directory → current directory → PATH".

中文文档见 [README.zh-CN.md](README.zh-CN.md).

## Platform

- **Windows**: native GUI (windigo), double-click to run. Tabs separate "Host"/"Client" (UI follows the system language: Chinese on Chinese systems, English otherwise, see below).
  The host tab supports multiple targets (list shows target×protocol rows, all targets share one share code);
  the client tab supports multiple connections (codes must share the process server's origin and the same user), each with its own local port pair.
  One global Start/Stop in the bottom bar drives a single frpc process for both roles at once;
  adding/removing while running hot-reloads automatically (existing tunnels keep running, no re-login); deleting everything stops the process.
  Closing the window (X) stops forwarding and exits.
- **Linux**: command-line only. Use `share` or `visit` with their flags; running without arguments prints usage.
  Status lines are colored with lipgloss (degrades to plain text when piped).

## i18n

The UI language follows the system: Chinese on Chinese systems, English otherwise (`internal/i18n` checks `LANG`/`LC_*` on Linux and the display language on Windows).
English source strings live in the code (`T("...")`); Chinese translations live in `internal/i18n/locales/zh.toml` (embedded, English fallback).
Fixed English labels use short words (e.g. Config/Refresh/Save) to fit the layout.

## Build

```bash
# Linux
go build -o easyxtcp .

# Windows (run on Windows; produces a console-less GUI)
go build -trimpath -ldflags "-s -w -H=windowsgui" -o easyxtcp.exe .
```

## Usage

```bash
# Host (comma-separated targets share one code; `host` is an alias of `share`)
./easyxtcp share --target 127.0.0.1:3389,192.168.1.10:22

# Re-sharing within 24h reuses the group key, so the code is unchanged (clients keep working);
# the key is cached per user in the system temp dir (Linux /tmp, Windows %TEMP%), filenames carry the user name
# (e.g. easyxtcp-share-alice.cache, 0600); --ttl 0 forces rotation, or just delete the matching file
# (a reboot that clears the temp dir rotates keys)
./easyxtcp share --target 127.0.0.1:3389 --ttl 0

# The CLI only shows distilled status (name: state) by default; frpc raw logs are hidden;
# add --debug for full logs (same for visit)
./easyxtcp share --target 127.0.0.1:3389 --debug

# Status lines refresh in place on a terminal (line-by-line when piped); Ctrl+C quits and stops frpc

# On a terminal the Bubble Tea dashboard takes over: one row per target (name/type/status, or STCP/XTCP listens),
# refreshing in place every 5s, q to quit; --debug or piped output falls back to line-by-line [Status] output

# Client (--p2p-bind optional; defaults to bind port+1, or another free port if taken; `client` is an alias of `visit`)
./easyxtcp visit --code easyxtcp1.xxxxx --bind 127.0.0.1:6000 --p2p-bind 127.0.0.1:6001

# Client listen address: --listen sets the global local listen IP (default 127.0.0.1, loopback only);
# 0.0.0.0 opens all interfaces (LAN reachable, mind the exposure).
# A host inside --bind/--p2p-bind overrides --listen for that protocol.
./easyxtcp visit --code easyxtcp1.xxxxx --listen 0.0.0.0 --bind 0.0.0.0:6000

# On Linux, no arguments prints usage
./easyxtcp
```

## Server config (server.toml)

- If `server.toml` is missing on first launch: the Linux CLI generates a **blank template in the current directory and asks you to fill it in**, then exits;
  the Windows GUI pops up a **first-run config window**; the main UI opens automatically after saving.
- The main UI has a **"Server config" button** to edit at any time: server address/port, token,
  TLS switch (checkbox), STUN server, and `transport.*` passthrough lines (one per line); the title bar and later generations take effect after saving.

## Before release

1. Copy `server.toml.example` to `server.toml`, fill in the real frps info, and place it in the **working directory** where `easyxtcp` runs (`server.toml` is in `.gitignore`, so it is never committed).
   `transport.*` lines are passed through verbatim into the generated frpc config.
2. Ship the matching platform's frpc binary next to `easyxtcp`. `make dist` creates `dist/linux-amd64.zip` and `dist/windows-amd64.zip`; its Windows executable is built with the Go toolchain at `/opt/go-win7`, from [XTLS/go-win7](https://github.com/XTLS/go-win7). The Windows archive bundles the Win7-compatible frpc from [boypt/frp-win7](https://github.com/boypt/frp-win7) (stored under `bin/frp_v0.72.0_windows_amd64_win7/`). The repo's `bin/` also keeps the Linux frp 0.72.0 archive for reference.
3. Build and verify the GUI on Windows (this machine is Linux; only the CLI plus cross-compilation are guaranteed here).
4. Closing the window stops forwarding; nothing stays in the background; share codes are `easyxtcp1.` + base64 text.
