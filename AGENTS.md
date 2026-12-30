# AGENTS.md — EasyXTCP developer notes

EasyXTCP is a remote port mapping tool for exposing local services (SSH, RDP, MySQL…) to remote operators
via STCP/XTCP tunnels; it works with a user-configured frps server (`server.toml`).
One-click switching between host (share) and client (connect).
Windows native GUI (windigo), Linux CLI.

English is the primary language for this repo (source code, README.md, release notes, this file);
release notes are written in English. Chinese is one of the translations (`internal/i18n/locales/zh.toml`, `README.zh-CN.md`).

## Common commands

```bash
make linux windows   # cross-compiled amd64 builds (verified to cross-compile)
make dist            # create flat, versioned dist/easyxtcp-v<version>-linux-amd64.zip and dist/easyxtcp-v<version>-windows-amd64.zip (no top-level folder; Win7 Go build + matching frpc + templates + README; version from version.go or VERSION= override, same names locally and in CI releases)
make test vet        # unit tests / static checks
./easyxtcp share --target 127.0.0.1:3389        # host side
./easyxtcp visit --bind 127.0.0.1:6000  # client side: prompts for the share code on stdin when --code is omitted (scripts pass --code or pipe one line)
```

## Architecture

- `main.go` / `gui_stub.go` (`!windows` usage-only GUI stub) / `gui_windows.go` (`windows` native GUI)
- `internal/config`: `server.toml` parsing (`load.go`) + frpc.toml generation (`toml.go`)
- `internal/share`: share code `easyxtcp5.` + base64url(JSON) (legacy `easyxtcp1.` prefix still decodes), random names/keys
- `internal/frpc`: frpc lookup next to the binary, child process start/stop, webServer status polling

## Key conventions (learned the hard way — do not regress)

1. **frps info is only read from `server.toml`** (current working dir → program dir), the real `server.toml` is never committed
   (`.gitignore` covers it). Only edit the template `server.toml.example`.
2. **`transport.*` passthrough**: dotted keys like `transport.tls.enable / wireProtocol / serverName` in `server.toml`
   are parsed with BurntSushi/toml and re-encoded as canonical sorted `key = value` lines into the generated frpc.toml
   (values semantically verbatim; quoting/spacing normalized, comments and original order dropped; strict TOML —
   duplicate keys and mistyped values fail at load, not in frpc); the flat `tlsEnable` key is only a fallback when no passthrough lines exist.
3. **frp has no visitor runtime API** (double-confirmed against fatedier/frp sources via deepwiki + live tests,
   `/api/status` only ever returns proxies). The client table = `GET /api/visitor/{name}/config` existence check
   + frpc log tunnel state (`[xxx_visitor]` + error keywords, 3-minute validity; `recordVisitorState`) + frpc's own
   hole-punching success lines (word-root `successful`, covering version phrasing differences; latest log event wins and clears the other),
   no live dialing (a bare dial connects to the local listener even when the tunnel is dead — a long-standing false "reachable" trap).
   XTCP dial probing stays in the background only (`ProbeSummary` carries it); an XTCP result is confirmed only when frpc logs hole-punch success and the local probe stays up. Probe output reports each configured protocol independently and never selects a preferred mode.
4. **The GUI has two independent frpc instances**: Host + Client share the managed process and merged generated frpc.toml (one webServer on a random free port picked at cold start);
   Passing a .toml path at GUI startup (including dragging a .toml onto the Windows exe), browsing to, or dropping a .toml in Custom loads it and starts the selected user config in its own process; it does not add an API/webServer or use server.toml, and displays frpc logs without proxy/visitor status polling.
   The global Start/Stop controls the instance belonging to the selected tab; the instances may run together.
   Host requires server.toml when starting; pure visiting uses the local server.toml for V5 codes (which carry no origin) and the embedded origin for legacy V4 codes. **Closing the window stops both processes and removes the generated `frpc.toml`** (never `server.toml` or a Custom user file)
   (`wnd.On().WmClose → mgr.Stop()` and the custom manager stop), no background persistence, no tray.
5. **windigo files carry `//go:build windows`**; Linux `go vet/test` skips them;
   Windows cross-compile `GOOS=windows go build ./...` must pass. windigo API source of truth is the local
   module cache (`go env GOMODCACHE/.../windigo@*/ui`) and deepwiki, don't guess
   (`ui.Static` has no `SetText`, use `Hwnd().SetWindowText`).
6. **Both CLI and GUI pick a random free webServer port at each cold start** (`freeWebPort` in main.go; hot reload reuses the running snapshot port; allocation failure is an error, never a fixed-7400 fallback). A fixed 7400 kills a second instance at startup (frp binds the webServer synchronously) and nothing external depends on the port.
7. Standard integration routine: `python3 -m http.server <port>` as fake target → `share` → take the share code →
   `visit --bind` → `curl` through the tunnel and check the `[Status]` line; background processes always wrapped in `timeout` for self-cleanup,
   generated `frpc-*.toml` deleted after each test (already gitignored); CLI instances now remove
   their own per-pid config on exit, so leftovers only remain after SIGKILL.
8. `bin/` holds official frp archives for distribution reference only, never committed; `make dist` takes the matching Linux frpc and Win7-compatible Windows frpc from there. The Windows executable in `make dist` is built with `/opt/go-win7` (from `XTLS/go-win7`); the plain `windows` target uses the regular Go toolchain.
9. Per-target protocol choice: each host dest carries STCP and/or XTCP (proxy names are the target address with an
   `stcp_`/`xtcp_` prefix, so reruns reuse names and frps lists readable entries; XTCP is P2P and STCP is relay, with protocol choice made by the user).
   The GUI combobox picks one protocol per add (default P2P; the same target may be added again with the other protocol
   as a separate row/dest — duplicates are judged per (target, protocol)); CLI `share` takes independent
   `--p2p`/`--relay` flags, defaulting to XTCP-only when neither is given and dual when both are.
   Share codes are V5 on encode (`easyxtcp5.` prefix, digit tracks the payload version; legacy `easyxtcp1.` still decodes): `{"v":5,"u":user,"k":key,"d":[[mask,target],...]}` — short fields, each target stored once as `[protocol mask, host:port]` (1=STCP, 2=XTCP, 3=both; `share.ProtoSTCP`/`ProtoXTCP`), no frps address/port/token (both sides configure the same frps in server.toml); V4 codes with embedded origin still decode (`ShareInfo.Addr`/`Port` populated only from V4). In decoded dests each slot may be empty but not both (`ShareDestInfo.Name`=STCP slot, `XName`=XTCP slot); on dual dests
   per-connection XTCP dial probes after login check only configured XTCP slots; the status summary reports each configured protocol independently, with no automatic P2P priority or relay fallback. On HardNAT hosts the XTCP rows report tunnel errors.
   Share codes carry one frp user + one shared secretKey for all targets (`Dests` list); generated frpc.toml writes a
   top-level `user` only when hosting (host identity; proxies register under it) — pure visiting
   omits it entirely, each visitor carrying an explicit per-visitor `serverUser`,
   and `allowUsers = ["*"]` on every host proxy (no per-proxy user field exists in frp;
   verified live: same-user visits work by default AND cross-user visits work given allowUsers, frps tells groups apart
   by the `user.proxy` prefix). The user is `<os-user>-<16 hex device hash>` (sha256 of the machine id with the OS user name;
   never bare OS names, never dots, never the raw machine id; random-suffix fallback in §18). Client visitors + `--p2p-bind` (first pair, then +2 each); after login, XTCP probes retry up to 10×2s per configured XTCP slot, and the summary reports each configured protocol independently; XTCP STUN
   defaults to `stun.easyvoip.com:3478`, overridable via `natHoleStunServer` passthrough in `server.toml`.
10. Server config is editable: `internal/config/serverfile.go` provides blank template generation (`BlankTemplate`/
    `EnsureServerToml`), serialization (`FormatServer`) and effective TLS resolution (`EffectiveTLS`/`ApplyTLS`,
    Extra lines win); GUI "Server config" opens a modal editor without a first-run wizard, and Host validates server.toml on Start.
    The modal editor does not edit passthrough (Extra) lines: they are carried over untouched on save and edited directly in server.toml.
    Client mode uses the local server.toml (V5 codes carry no origin; legacy V4 codes override addr/port from the code); CLI generates a blank template and asks you to fill it in when missing.
    Empty `serverAddr`/invalid port fail parsing.
11. GUI (windows) conventions: tabs (multi-target host ListView + multi-connection client ListView + custom config table),
    Host and Client share one managed frpc process (`FrpcToml` merges multiple proxy groups + multiple visitors into one toml;
    each target/connection allocates ports only for its present protocol slots,
    `Manager.Pairs` carries multiple connections, states/probes/recommendations merged per item; multiple share codes must share origin, checked on add/connect).
    Custom is a second independent Manager, started with the selected file path unchanged; it does no API/status queries or log-state parsing and shows its unfiltered output in a bounded history.
    The instances may run together; both are stopped on window close. The managed frpc process lives for the whole GUI lifetime: adding/removing/editing while running only rewrites the toml + `GET /api/reload`
    (`Manager.Reload`; hot add/remove without dropping existing tunnels or re-login; bad toml returns 400 and the running config keeps going,
    caller rolls back the list); "Stop" kills the instance belonging to the selected tab.
    `PUT /api/config` is disabled: verified to accept without validation — bad content returns 200 and wipes the running config + lands on disk,
    taking down running tunnels; only ever "write file first (0600), then reload".
    Fine-grained `/api/store/*` endpoints (require `store.path`) are verified working (CRUD / hot-apply / restart recovery / 0600 on disk),
    but not adopted: misplaced fields are silently dropped (still 200), and the file dual-source is mutually exclusive (same name: store wins,
    mixing gets shadowed); reload already covers "hot update without dropping tunnels", switching gains nothing.
    Session snapshot (server/NAT conclusions/web credentials) is frozen at startup; `server.toml` edits while running only affect the next launch;
    visiting share codes must share origin (enforced on add); codes from different users (sharers) on
    the same frps may share one session, each visitor carrying an explicit `serverUser` (the process
    top-level user does not constrain them). Generated toml pins `loginFailExit = false` (server outage only retries, never exits).
    After registering `WmClose` you must call `DestroyWindow()` explicitly, otherwise windigo no longer routes `DefWindowProc`
    and clicking X does nothing (learned the hard way); background probe goroutines check the `closed` atomic flag before touching UI;
    tab page controls use `tabs.Item(i).Child()` as parent; ListView uses
    `AddCol/AddItem/SelectedItems/Index` for row IO. Status column indices must equal the `Column()` count minus one
    (Host has 3 columns with status index 2, Client has 4 with status index 3): `SetText` panics on an out-of-range column (`LVM_SETITEMTEXT i/col failed`,
    learned the hard way: Stop with client rows crashed on `{lvVisits, 4}`), while `Text` silently returns "" (row tint just stops working).
    Buttons carry shell32.dll icons by ordinal via `BCM_SETIMAGELIST` + a cached `HIMAGELIST` (a plain `BS_ICON` button would drop the text);
    assign only after the HWND exists (first show), swap the Start/Stop icon together with the toggle text.
    Widths auto-fit to icon+text via `BCM_GETIDEALSIZE`; right-aligned buttons re-anchor afterwards (`fitButtonWidthRight`: screen rect → parent client coords).
    Icon-only buttons use `BS_ICON` + `BM_SETIMAGE` with a directly referenced `HICON` instead.
    Icon buttons also need `BS_LEFT`, otherwise the text stays centered and a gap opens between the left icon and the text.
    `BCM_SETIMAGELIST` is comctl32 v6-only: every GUI exe needs its own v6 manifest+syso (the iconview picker went out with none and showed text-only buttons).
12. windigo control HWNDs are lazily created (only when the parent window receives `WM_CREATE`): initial values must go through `OptsEdit().Text()` /
    `OptsCheckBox().State()`; calling `SetText`/`SetCheck` before `ShowModal`/`RunAsMain` hits a null handle and is silently lost (learned the hard way: editor not showing current values).
13. Closing a modal must go through `SendMessage(WM_CLOSE)` for default handling (restores parent window enable);
    direct `DestroyWindow()` skips the restore, leaving the parent permanently disabled — looks frozen (learned the hard way: cancelling the editor froze the main window).
14. `AddCol`/`AddItem` panic on failure; control HWNDs are lazy, so calling `AddCol` before `RunAsMain`
    sends to a null handle, returns `(0,nil)` with no error, and the column is silently lost; the first runtime `AddItem` then panics
    and the process just disappears (learned the hard way: adding a client code crashed). Columns are built on first `WmShowWindow` (HWND valid by then,
    headers exist even for empty tables); `ensure` has an `Hwnd()==0` retry guard (don't mark ready until built; the add buttons call it as backup).
    Note windigo executes only the last-registered handler per message (`stop here`); `WmShowWindow` is registered exactly once program-wide,
    and the first-show block (header init + Win7 clamp + no-config popup) lives uniformly after the column definitions.
    To debug Windows crashes, build with a console (drop `-H=windowsgui`) and read the panic stack.
15. Log window: read-only multi-line Edit kept focusable (`WS_TABSTOP`, no focus bounce) so users can select lines and Ctrl+C them into feedback;
    `appendLog` accumulates the newest 300 lines (drops old lines first, bounded memory), joined with `\r\n`, and re-renders pinned to the end
    (`SetSelection(huge,huge)`) only while nothing is selected and the view is still at the bottom (first-visible-line anchor, `logViewPinned`),
    so a live burst never wipes a selection or scroll position — buffered lines resync on the next append back at the bottom, or on `EnKillFocus`;
    every status-bar change also logs a `[Status]` line into the log window (scrollable history); frpc child on Windows runs with
    `SysProcAttr{HideWindow:true}` in the background (`internal/frpc/hidewindow_*.go`, no-op on Linux).
    frpc log color codes: generated config sets `log.disablePrintColor = true` to kill them at the source (verified effective on 0.72),
    GUI side filters again with `frpc.StripANSI` against off-brand binaries.
    frpc's http middleware logs two lines per API access (`http request/response [/api/...]`); our 5s polling would flood the screen,
    so `Manager.pump` filters `[/api/` access lines by default (`isSelfPollNoise`),
    CLI `--debug` shows them via `ShowAPILog`; login-state extraction happens before filtering, unaffected.
16. Linux is command-line only: `share`/`visit` flags provide all inputs; running without arguments prints usage.
    CLI configs are per-pid (`frpc-proxy-<pid>.toml`/`frpc-visitor-<pid>.toml`, named for the frp
    sections they carry) so concurrent instances in
    one directory never read each other's file; each instance removes only its own on exit (normal and
    Ctrl+C/SIGTERM paths; the signal handler removes before `os.Exit`). If frpc dies during startup
    (bind race between instances), the CLI reallocates ports, rewrites its config, and retries up to
    3 attempts instead of idling as a zombie; a bind shifted because the requested port was busy prints
    a warning. A visitor whose bind loses the race while frpc stays alive is not retried.
    The TTY status dashboard uses Bubble Tea, while debug and redirected output use line-by-line status.
17. CLI status display: on a TTY without debug, a Bubble Tea dashboard takes over (`cli_dashboard*.go`), one row per target
    (client: name/STCP/XTCP listens; host: name/type/running state), refreshed in place every 5s, plus the latest frpc log lines
    below the table (`--log-lines` defaults to 3, 0 hides them; updated every 200ms; self-poll API access lines remain filtered).
    Visit-side protocol probes run asynchronously in the dashboard and report when complete; q to quit.
    Data comes from `Manager.PairStates`/`ProxyStates` (same source as `QueryStatus`/`ProbeSummary`, refactored for reuse);
    `maybeDashboard` always returns false on Windows (state goes to the GUI log window).
18. Share identity: the frp user is device-stable, the secretKey is the only rotating credential.
    `internal/share/sharecache.go` caches one group-wide secretKey per OS user
    (`GroupCacheFilePath()`: a single file `easyxtcp-share-<user>.cache` in the system temp dir, 0600):
    user = `<os-user>-<16 hex>` derived in `internal/share/machineid.go` as
    `sha256("easyxtcp-device-v1" + machineID + os-user-tag)` (first 16 hex chars);
    machineID comes from `/etc/machine-id` (fallback `/var/lib/dbus/machine-id`) on Linux and the
    registry `MachineGuid` on Windows (same `x/sys` dependency as the locale code, no new deps);
    dots become dashes so it never blurs with the `user.proxy` separator on frps, and the raw machine
    id never appears in the user, share code or logs (the user is not a credential — the key is);
    user name (env, falling back to uid) enters both prefix and hash, isolating OS users on shared machines;
    the user never expires (survives cache deletion, TTL expiry, key rotation, temp-dir clearing on reboot);
    with no readable machine id it falls back to `<os-user>-<8 hex random>` stored in the cache, sharing the key's lifetime;
    stale files older than 30 days are cleaned on the way,
    TTL (default 24h, CLI `--ttl` tunable, 0 forces key rotation only) reuses the same share code while unexpired,
    and a still-valid cached key whose stored user is not device-derived switches user immediately
    (secret + CreatedAt kept; already-issued codes keep working via `allowUsers = ["*"]`);
    GUI follows the same rule (deleting + re-adding a target keeps the identity; the whole code shares it).
    Secrets are always randomly generated, never time-derived (predictable = unsafe).
19. The Windows GUI needs manifest 6.0 (`easyxtcp.manifest` + `app_windows_amd64.syso` committed):
    without it everything renders in comctl32 v5 classic style with inconsistent fonts; v6 unifies on Visual Styles.
    Re-run `make manifest` after touching the manifest (needs network for the rsrc tool); daily builds just use the committed syso.
20. i18n: English-first. Code calls `internal/i18n.T("English source")` (the English text is the message ID and the fallback) and
    `i18n.Tf(format, args...)` for formatted strings (lookup first, then `fmt.Sprintf` applies the `%` verbs — no message templating);
    `i18n.TID(id, fallback)` only where identical English needs different translations per context (currently the two list separators).
    Chinese lives in exactly one place: `internal/i18n/locales/zh.toml` (embedded via `go:embed`, decoded with BurntSushi/toml into a
    plain ID → `other` lookup map; no go-i18n dependency). Locale matching is hand-written (`matchTag`/`normalizeTag`): LANG-style
    values are normalized (strip `.UTF-8`/`@modifier` suffixes, `_` → `-`), `zh` or `zh-<1–8-char alnum subtags>` selects Chinese and
    everything else falls back to English. Locale detection: on Windows the display language (`locale_windows.go` via x/sys/windows
    `GetUserPreferredUILanguages`), on Linux `LC_ALL` → `LC_MESSAGES` → `LANG`; no go-locale dependency (it does the same thing on these two platforms).
    English buttons use short words (Add/Delete/Start/Stop/Config/Refresh/Save) to fit fixed widths; tests lock Chinese with `init` + EN cases for dual coverage.
    Note: `fmt.Errorf(T(...))` with no args trips vet's non-constant-format check — use `errors.New`; with args it is fine as-is.
    Verify with `go test ./...`, `go vet ./...`, `GOOS=windows go build ./...`.
21. win7 builds pin amd64 (`make` emits linux-amd64 + windows-win7-amd64 by default, `/opt/go-win7` toolchain, `dist/windows-amd64-win7/`):
    i686 is abandoned — windigo upstream has too many 32-bit calling bugs (POINT packing truncation, `Center(true)` flies off-window on 386,
    upstream PR `rodrigocfd/windigo#61` filed); amd64 directly uses the committed `app_windows_amd64.syso`,
    no separate manifest needed. The main window also has an `ensureMainVisible` clamp (`gui_windows.go`) so odd multi-monitor layouts still land on screen.
22. Label background: never set explicit colors, and no transparency. With nobody handling `WM_CTLCOLORSTATIC`,
    DefWindowProc paints white — white blocks on the gray main window; but the parent carries `WS_CLIPCHILDREN`,
    erasing clips child areas, and transparent labels smear when switching tabs (learned the hard way: overlapping text).
    The correct fix is `staticBg` returning an **opaque** brush matching the parent (main window/popup `COLOR_BTNFACE`),
    no white blocks and no smearing. Tab child containers are created internally by windigo (class brush unchangeable, plain white by default);
    to keep the classic all-gray look use `grayPage` (erase-message brush gray + labels switch brushes too).
23. Docs describe the present only: README.md, README.zh-CN.md and this file state what the current design
    is (share code fields, toml layout, cache behavior) and never recount superseded designs —
    no version numbers (V3/V4; release versions live only in `version.go`, never in docs or examples),
    no "old code / new code", no migration or compatibility notes.
    When the design changes, rewrite the affected passages in place instead of appending history.
