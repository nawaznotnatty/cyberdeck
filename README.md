<p align="center">
  <img src="assets/brand/github-banner.svg" alt="Cyberdeck — zero-bloat local-first desktop companion deck" width="100%" />
</p>

<p align="center">
  <a href="https://github.com/nawaznotnatty/cyberdeck/releases/tag/v1.1.0"><img src="https://img.shields.io/badge/release-v1.1.0-D71921?style=flat-square&labelColor=0A0A0A" alt="Release v1.1.0" /></a>
  <a href="https://github.com/nawaznotnatty/cyberdeck/actions/workflows/ci.yml"><img src="https://github.com/nawaznotnatty/cyberdeck/actions/workflows/ci.yml/badge.svg?style=flat-square" alt="CI Status" /></a>
  <img src="https://img.shields.io/badge/go-1.27.5-F4F4F4?style=flat-square&labelColor=0A0A0A" alt="Go 1.27.5" />
  <img src="https://img.shields.io/badge/CGO__ENABLED-0-F4F4F4?style=flat-square&labelColor=0A0A0A" alt="CGO_ENABLED=0" />
  <img src="https://img.shields.io/badge/legacy-ES5%20verified-F4F4F4?style=flat-square&labelColor=0A0A0A" alt="ES5 Verified" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-F4F4F4?style=flat-square&labelColor=0A0A0A" alt="MIT License" /></a>
</p>

<p align="center">
  <strong>Zero-bloat, local-first companion deck, hardware telemetry HUD, remote input &amp; second-screen controller,<br />AI-agent status deck, and ambient e-ink display host — in one static Pure-Go binary.</strong>
</p>

<p align="center">
  <a href="#quickstart">Quickstart</a> ·
  <a href="#capabilities">Capabilities</a> ·
  <a href="#themes">Themes</a> ·
  <a href="#ai-agents--mcp">MCP Server</a> ·
  <a href="#compatibility">Compatibility</a> ·
  <a href="#cli-reference">CLI</a> ·
  <a href="#security">Security</a> ·
  <a href="#documentation">Docs</a>
</p>

---

| Desk Setup | Tablet HUD | Ambient E-Ink Panel |
| :---: | :---: | :---: |
| <img src="assets/mockups/hero-desk-setup.jpg" alt="Cyberdeck desk setup" width="100%" /> | <img src="assets/mockups/tablet-hud-closeup.jpg" alt="Cyberdeck tablet HUD closeup" width="100%" /> | <img src="assets/mockups/eink-panel-mockup.jpg" alt="Cyberdeck e-ink panel" width="100%" /> |

<p align="center">
  <img src="assets/mockups/theme-showcase-flatlay.jpg" alt="Switchable hardware themes: Nothing OS, Braun Brutalism, and Field Instrument" width="100%" />
</p>

<p align="center">
  <sub>
    <a href="docs/BRAND.md">Brand Guidelines</a> ·
    <a href="assets/design-tokens.json">W3C Design Tokens</a> ·
    <a href="docs/deck/index.html">Interactive Launch Deck</a> ·
    <a href="docs/RESEARCH_AND_ROADMAP.md">Ecosystem Research &amp; Roadmap</a> ·
    <a href="assets/brand/social-og.svg">Open Graph Card</a>
  </sub>
</p>

---

## Capabilities

One static `cyberdeck` daemon replaces Electron macro apps, cloud telemetry dashboards, unauthenticated LAN remotes, and brittle headless-browser e-ink scrapers.

| Pillar | What Ships in `v1.1.0` & Expansion |
| :--- | :--- |
| **Companion & Macro Deck** | **33 canonical widget types** (17 core + 16 new: `dial`, `tally_vu`, `safety_switch`, `control_strip`, `fleet_swimlane`, `git_status`, `meeting_bar`, `snippet_vault`, `beacon`, `mirror_watch`, `split_flap`, `glyph_matrix`, `core_matrix`, `obs_scene`, `scene_bridge`, `wol`), Sticky Widgets, responsive `phone`/`tablet`/`desktop` profile projection, active-window auto-routing (`control_strip` packs), Theme Studio & `.cyberdeck-theme.json` packs, Web Audio soundpack, Export Deck Card (`card.svg`/`card.png`), and `/plugin/v1` host (`--safe` bypass). |
| **Hardware Telemetry HUD** | Live CPU (including per-core `cpuCores` + `core_matrix` LED wall), memory, disk, network Rx/Tx, GPU, temperatures, fan RPM, battery, Docker/Podman containers, uptime/load, top processes (`topProcs`), `AudioPeakProvider` monitor-only VU peak (`/api/v1/audio/peak`), read-only `git_status` (`GIT_OPTIONAL_LOCKS=0`), SQLite WAL history (`modernc.org/sqlite`), Service Radar probes, and `--demo` synthetic provider. |
| **Remote Input & Second Screen** | Touchpad, virtual keyboard & hotkeys, bidirectional clipboard sync (`64 KB` cap, never logged), MJPEG + WebRTC screen mirror with `?crop=x,y,w,h` sub-rect `mirror_watch` zones, Teleprompter **Flip Horizontal**, sandboxed LAN file drop, POSIX/ConPTY terminal, `snippet_vault` tap-to-inject, and ephemeral LAN QR Share (`/api/v1/share/qr`). |
| **AI-Agent Status Deck & MCP** | Loopback-only JSON-RPC 2.0 MCP server (`/mcp`) with **13 tools**, `fleet_swimlane` + SQLite WAL daily token/USD budget (`/api/v1/agents/budget`), concurrent **Approval Queue**, `.ics`/CalDAV `meeting_bar` + Pomodoro notification batching, `beacon` + `cyberdeck watch -- <cmd>`, zero-secret `install-hooks` (`claude\|codex\|gemini`), `cyberdeck tui`, and `cyberdeck status --short`. |
| **Integrations & Multi-Host Fleet** | Pure-Go OBS WebSocket v5 (`obs_scene` + `ON AIR` tally), LAN-only pure-Go MQTT v3.1.1 (`scene_bridge` with RFC1918/Tailscale/ULA & DNS-rebinding guardrails), UDP Wake-on-LAN (`wol` behind `ARMED`), and TOFU-pinned Multi-Host Fleet proxy (`/api/v1/fleet/*`). |
| **Ambient E-Ink & TRMNL Host** | Pure-Go paletted PNG renderer (`<= 90 KB`, 6-color palette — zero headless Chromium) with **4 layouts** (`hud\|focus\|agent\|radar`), `[IN MEETING]` & `ON AIR` badges, `16x16` `glyph_matrix`, `split_flap` rows, `core_matrix` grid, `DailyBudget` summary, `ETag`/`304`, and TRMNL `/api/v1/display` + local OTA firmware. |
| **Zero-Bloat Cross-Platform Core** | Single static `CGO_ENABLED=0` binary for `linux/{amd64,arm64}` (`-tags osusergo,netgo`), `windows/{amd64,arm64}` (PE `VSVersionInfo`, uncompressed), and `darwin/{amd64,arm64}`, plus `cyberdeck-satellite` for ARM Linux (`armv7`, `arm64`). First-run loopback onboarding wizard (`--open-onboarding`). |

---

## Architecture

```text
┌───────────────────────────── Desktop Host: cyberdeck (CGO_ENABLED=0) ─────────────────────────────┐
│                                                                                                   │
│  [127.0.0.1:9444  Loopback Admin Listener]        [0.0.0.0:9443  Public TLS / Opt-in Legacy HTTP] │
│   • X-Cyberdeck-Launch-Secret (0600, const-time)   • LAN, Tailscale CGNAT & Android adb reverse   │
│   • /admin/v1/ui  Full Operator Console            • Mandatory Pairing + Ed25519/TLS TOFU Pinning │
│   • Pairing Queue, Scopes, Revoke, Backups         • 9 Scopes + single-use LOCKED -> ARMED token  │
│   • GET/POST /admin/v1/deck (Service Probes)       • WS (coder/websocket) -> SSE -> XHR Polling   │
│   • /mcp (13 policy-gated JSON-RPC 2.0 tools)      • /app/ (ES2020+)  |  /legacy/ (Strict ES5)    │
│   • /plugin/v1/* (PLUGIN_QUEUES, --safe bypass)    • /api/v1/render/frame.png  (hud|focus|agent|  │
│   • /admin/* & /mcp return 404 on Public             radar, <=90KB, <=16-col, ETag/304, /display) │
│                                                                                                   │
│  Authoritative Engine (cached feedbacks, expr vars, triggers, sticky widgets, window auto-router) │
│  Atomic JSON Store (temp -> fsync -> rename, rolling backups, AES-256-GCM escrow) + SQLite WAL    │
│  OS Providers: Telemetry · Audio · Media · Input · Mirror · PTY · Window · Feeds · Tray           │
└───────────────────────────────────────────────────────────────────────────────────────────────────┘
            ▲                                       ▲                                  ▲
            │ stdio-to-HTTP bridge                  │ LAN / Tailscale / USB            │ HTTP PNG + JSON
    AI Coding Agents                       Phones, Tablets, Desktops           TRMNL / ESP32 E-Ink
 (Claude Code, Codex, Gemini)             & Android 4.4–15+ Kiosk APK           (ETag / 304 aware)
```

---

## Quickstart

### Option A — Download Prebuilt `v1.1.0` Release

Grab the archive for your OS/architecture (or `cyberdeck-kiosk.apk` and `cyberdeck-satellite`) from [**GitHub Releases (`v1.1.0`)**](https://github.com/nawaznotnatty/cyberdeck/releases/tag/v1.1.0). All release checksums are signed with Sigstore Cosign `v3.1.5` (`checksums.txt.sigstore.json`):

```bash
cosign verify-blob \
  --certificate-identity-regexp "https://github.com/nawaznotnatty/cyberdeck/.github/workflows/release.yml@refs/tags/v*" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  --bundle checksums.txt.sigstore.json \
  checksums.txt
sha256sum -c checksums.txt --ignore-missing
```

### Option B — Build & Verify from Source

Requires Go `1.27.5+` and Node `22+` (Docker or Android API 35 SDK only if rebuilding the APK).

```bash
# 1. Install web dev deps & run type-check, modern + strict ES5 build, es-check, and CSS gate
npm --prefix web ci
npm --prefix web run verify

# 2. Run all 6 master verification gates + extended feature suite
./scripts/verify.sh
./scripts/verify_features.sh

# 3. Inspect detected OS capabilities (audio, media, input, mirror, PTY, window, tray)
go run ./cmd/cyberdeck --doctor

# 4. Start daemon (refuses UID 0 without --allow-root; add --allow-legacy-http only for Android 4.4 / iOS 9)
go run ./cmd/cyberdeck --headless

# 5. Or launch synthetic demo mode with ephemeral temp state & first-run onboarding wizard
go run ./cmd/cyberdeck --demo --headless --open-onboarding
```

### Pair Your First Device

1. Open the Loopback Admin Console at `http://127.0.0.1:9444/admin/v1/ui` and paste `~/.config/cyberdeck/launch.secret` (kept in browser memory only).
2. Click **OPEN PAIRING** for a one-time QR code and 6-digit PIN — or open it via `curl`:

```bash
SECRET=$(cat ~/.config/cyberdeck/launch.secret)
curl -X POST http://127.0.0.1:9444/admin/v1/pairing/open \
  -H "X-Cyberdeck-Launch-Secret: $SECRET" \
  -H "Content-Type: application/json" -d '{}'
```

3. For wired USB Android tablets with zero Wi-Fi latency: `adb reverse tcp:9443 tcp:9443`.
4. For e-ink / TRMNL panels, click **ROTATE TOKEN** in the Admin Console to copy a read-only `/api/v1/render/frame.png?w=800&h=480&layout=hud&displayToken=...` URL.

---

## Themes

All **5 switchable themes** persist in `localStorage`, enforce `>= 14:1` primary contrast, reserve `#D71921` signal crimson for live/armed/critical states, use `>= 48×48px` touch targets, and ship with **zero CSS gradients, zero glassmorphism, and zero external font CDNs**:

| Theme ID | Style | Canvas | Surface | Ink | Geometry |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `dark` | Nothing OS Dark (default) | `#000000` OLED dot grid | `#141414` | `#F4F4F4` | `26px` / pill · circular dots |
| `light` | Nothing OS Bone Paper | `#EFEFEC` dot grid | `#FFFFFF` | `#0A0A0A` | `26px` / pill · circular dots |
| `braun` | Braun Brutalism | `#E3E4DF` flat | `#F4F4F1` | `#111110` | `2px` sharp · square LED dots |
| `field` | Field Instrument | `#161614` cross dots | `#22221F` | `#F0EFEA` | `6px` chamfer · square LED dots |
| `eink` | E-Ink Paper | `#FFFFFF` zero-motion | `#FFFFFF` | `#000000` | `12px` crisp · square LED dots |

---

## AI Agents & MCP

Attach Claude Code, Codex, Gemini CLI, or any MCP client to Cyberdeck's loopback-only `/mcp` server without ever embedding secrets in config files:

```bash
./cyberdeck --emit-mcp-config
```

The generated snippet invokes [`scripts/cyberdeck-mcp-bridge.sh`](scripts/cyberdeck-mcp-bridge.sh), which reads `launch.secret` locally, refuses non-loopback targets, and never prints credentials.

| Tool | Purpose |
| :--- | :--- |
| `cyberdeck_set_tile_status` | Update `agent_status` tile state, progress, badge, message, `agentName`, `model`, `repo`, `branch`, `currentTool`, token budget, and cost |
| `cyberdeck_report_step` | Append a concise milestone step (`running \| done \| error \| info`) into the tile's bounded 5-step ring |
| `cyberdeck_list_tiles` | Inspect live (or `includeStale`) agent tiles |
| `cyberdeck_clear_tile` | Remove a finished tile and broadcast `agent.cleared` |
| `cyberdeck_send_notification` | Push a non-blocking operator toast (`info \| ok \| warn \| alert`) to paired decks |
| `cyberdeck_request_approval` | Push a one-tap Approve/Deny prompt with bounded timeout (`<= 120s`), returning `{ approved, deviceId, reason }` |
| `cyberdeck_get_telemetry` | Return sanitized host telemetry (`cpuPercent`, `netRxBps`, `netTxBps`, `fanRpm`, `gpuName`, `containers`, `uptimeSec`, `load1`, `topProcs`) |
| `cyberdeck_list_pages` | List deck pages and active page state |
| `cyberdeck_trigger_action` | Run strictly allowlisted action IDs configured in `Deck.AllowlistedMCP` |
| `cyberdeck_set_glyph` | Update a `glyph_matrix` `16x16` sprite or preset (`pulse \| check \| warn \| rocket \| heart`) |
| `cyberdeck_set_beacon` | Report build/test beacon status (`idle \| running \| pass \| fail`, command, exitCode, durationMs, lastLine) |
| `cyberdeck_get_budget` | Query daily UTC AI token & USD cost burn aggregated from SQLite WAL (`agent_usage`) |
| `cyberdeck_set_focus` | Control Pomodoro / meeting focus state (`start \| pause \| reset \| call_mode \| end_meeting`) |

---

## Widget Types, Themes & Integrations

### 33 Canonical Widget Types

In addition to the 17 core widgets (`button`, `toggle`, `fader`, `sparkline`, `gauge`, `media`, `mixer`, `touchpad`, `mirror`, `terminal`, `feed`, `agent_status`, `clock`, `files`, `notes`, `processes`, `sensors`), Cyberdeck supports 16 expansion widgets across `/app/`, `/legacy/` (strict ES5 parity), and E-Ink:

| Widget `type` | Default Scope | Purpose |
| :--- | :--- | :--- |
| `dial` | `audio:write` / `macros:exec` | Tactile rotary dial (`volume`, `timeline`, `zoom`, `brightness`, `windows`); `-/+` fallback on `/legacy/` |
| `tally_vu` | `telemetry:read` | `ON AIR` / `ON CALL` / `MUTED` studio tally perimeter + 20-dot `AudioPeakProvider` VU meter |
| `safety_switch` | `ops:admin` | 2-step flip-cover switch enforcing single-use `ARMED` (`X-Cyberdeck-Arm-Token`) |
| `control_strip` | `input:keyboard` | Auto-morphing context strip (`code`, `creative`, `media`, `browser`) driven by active window |
| `fleet_swimlane` | `hud:view` | Parallel AI agent lanes (`RUNNING`/`BLOCKED`/`DONE`) + daily token/USD burn bar |
| `git_status` | `telemetry:read` | Read-only repo/branch, `+ins/-del` churn, ahead/behind, and dirty file count |
| `meeting_bar` | `hud:view` | `NEXT: MM:SS` / `IN MEETING` countdown + Pomodoro timer + low-priority notification batching |
| `snippet_vault` | `input:keyboard` | Pinned snippets tap-to-inject (`ARMED` required for shell snippets) + ephemeral QR Share |
| `beacon` | `hud:view` | Build/test traffic-light status card (`IDLE` / `RUNNING` / `PASS` / `FAIL`) |
| `mirror_watch` | `mirror:view` | Live screen-crop sub-region watch zone (`?crop=x,y,w,h` on MJPEG/snapshot/WebRTC) |
| `split_flap` | `hud:view` | Mechanical Solari split-flap 4-row status board |
| `glyph_matrix` | `hud:view` | `16x16` dot-matrix LED sprite animation tile |
| `core_matrix` | `telemetry:read` | Per-core CPU LED matrix wall snapping `#D71921` at `>= 90%` |
| `obs_scene` | `macros:exec` | OBS WebSocket v5 scene pills, Stream/Rec/Replay transport, and source mute |
| `scene_bridge` | `macros:exec` | Home Assistant / LAN-only MQTT scene trigger pills |
| `wol` | `ops:admin` | 2-step `ARMED` Wake-on-LAN host trigger |

### Theme Studio & `.cyberdeck-theme.json`

Theme packs (`<= 32 KiB`, `schemaVersion: 1`) customize accent presets (`signal_red`, `braun_orange`, `amber_crt`, `phosphor_green`, `pure_mono`, `custom`), `baseTheme` (`dark|light|braun|field|eink`), `dotDensity` (`sparse|normal|dense`), `cornerRadiusScale` (`0.0..1.5`), and `fontScale` (`0.85..1.25`). Validate packs via `POST /api/v1/theme/validate`, and export sanitized share cards (with hostnames, IPs, MACs, and tokens stripped) via `GET /api/v1/deck/card.svg` and `GET /api/v1/deck/card.png`.

### OBS, MQTT, CalDAV, Wake-on-LAN & E-Ink Setup

- **OBS WebSocket v5**: Configure via Loopback Admin `POST /admin/v1/integrations/obs` (`ws://` or `wss://` URL; password stored encrypted in `SecretEscrow` as `obs_password`, never in `deck.json`).
- **LAN-Only MQTT Bridge**: Configure via `POST /admin/v1/integrations/mqtt` (`tcp://host:port` validated strictly to loopback, RFC1918, Tailscale CGNAT `100.64.0.0/10`, or IPv6 ULA at both validation and dial time; password stored in `SecretEscrow` as `mqtt_password`).
- **Calendar & Meeting Bar**: Configure local `.ics` paths (`icsPaths`) or opt-in CalDAV (`caldavUrl`, SSRF/redirect-validated, `caldav_password` in `SecretEscrow`) via `POST /admin/v1/calendar/config`.
- **Wake-on-LAN**: Configure target hosts in `Deck.FleetHosts` (with `mac` and optional private subnet `broadcast`) and trigger via `POST /api/v1/wol/wake` or the `wol` tile while `ARMED`.
- **E-Ink Updates**: `/api/v1/render/frame.png` renders `[IN MEETING]` and `ON AIR` header badges, `ActiveBeacon` status, `NextMeeting`, `16x16` `glyph_matrix`, `split_flap` rows, `DailyBudget`, and `core_matrix` dot grids within the `<= 90 KB` 6-color PNG cap.

---

## Compatibility

| Client / Tier | Target Devices | Route / Binary | Transport | Key Guarantees |
| :--- | :--- | :--- | :--- | :--- |
| **Modern Web** | Desktop, Android 8+, iOS 13+ | `/app/` | WS → SSE → XHR | Visual Deck Editor, multi-item Approval Queue, sensors/procs, touchpad + clipboard, Flip-H mirror |
| **Legacy Web** | Android 4.4 (`Chromium 30`), iOS 9–12 Safari | `/legacy/` | WS → SSE → XHR | Strict ES5 (`es-check es5`), zero CSS Grid/`aspect-ratio`/`backdrop-filter`, full core control parity |
| **Android Kiosk APK** | Android 4.4 – 15+ (`minSdk 19`, `targetSdk 35`) | `cyberdeck-kiosk.apk` | mDNS / UDP Beacon / USB `127.0.0.1` | Zero AndroidX, `IMMERSIVE_STICKY`, strict 64-hex TOFU pin, API 28+ cleartext warnings, origin-pinned `CyberdeckNative` |
| **E-Ink / TRMNL** | ESP32, TRMNL, monochrome panels | `/api/v1/display` · `/api/v1/render/frame.png` | HTTP PNG | `800×480` (configurable), `<= 90 KB`, 6-color palette, `hud\|focus\|agent\|radar`, `ETag`/`304`, `full_refresh` |
| **Edge Satellite** | Raspberry Pi, ARM SBCs, Linux edge nodes | `cyberdeck-satellite` | WS → `/api/v1/poll` · sysfs / `/dev/input` / UDP DNS | `linux/arm` (GOARM=7) & `linux/arm64`, Ed25519 identity + TOFU TLS (`--host-fp`), refuses UID 0 unless `--allow-root`, optional `--satellite-hardware`, charge-guard & DNS sinkhole |

---

## CLI Reference

### `cyberdeck` (Desktop Host Daemon)

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--config` | OS config dir (`cyberdeck`) | State and configuration directory |
| `--bind-admin` | `127.0.0.1:9444` | Loopback-only admin & MCP listener address |
| `--bind-public` | `0.0.0.0:9443` | Public LAN / Tailscale / `adb reverse` listener address |
| `--headless` | `false` | Disable system tray GUI and log to stdout |
| `--demo` | `false` | Run with synthetic `DemoProvider` bundle (uses ephemeral temp state dir unless `--config` is passed) |
| `--open-onboarding` | `false` | Print ephemeral single-use loopback onboarding URL on startup and attempt local browser open |
| `--safe` | `false` | Bypass all `/plugin/v1` plugins and run core host only |
| `--allow-legacy-http` | `false` | Opt-in HTTP fallback for Android 4.4 / iOS 9 (HMAC token still required) |
| `--allow-root` | `false` | Explicitly permit running as UID 0 on Unix |
| `--sensor-bridge-url` | *(empty)* | Optional read-only HTTP JSON bridge for user-installed PawnIO LibreHardwareMonitor / HWiNFO |
| `--doctor` | `false` | Run host capability, network, and security diagnostics |
| `--list-plugins` | `false` | List installed plugins and exit |
| `--emit-mcp-config` | `false` | Print zero-secret MCP client JSON snippet and exit |
| `--version` | `false` | Print version and exit |

#### `cyberdeck` Subcommands

| Command | Description |
| :--- | :--- |
| `cyberdeck install-hooks <claude\|codex\|gemini> [--config <dir>] [--bind-admin <addr>] [--dry-run] [--uninstall]` | Idempotently install or remove zero-secret agent lifecycle hooks into `~/.claude/settings.json`, `~/.codex/config.toml`, or `~/.gemini/settings.json` |
| `cyberdeck hook-event --agent <claude\|codex\|gemini> [--config <dir>] [--bind-admin <addr>]` | Read hook JSON on stdin and push live agent tile/step updates to Loopback Admin `/mcp` using `launch.secret` |
| `cyberdeck status --short [--config <dir>] [--bind-admin <addr>] [--json] [--strict]` | Print compact single-line host/fleet status (`CPU 24% · 2 AGENTS · 1 APPROVAL`) or JSON for shell prompts/tmux |
| `cyberdeck tui [--config <dir>] [--bind-admin <addr>]` | Launch pure-Go ANSI/VT100 terminal dashboard polling `/admin/v1/summary` |
| `cyberdeck watch [--tile <id>] [--config <dir>] [--bind-admin <addr>] -- <cmd> [args...]` | Execute `<cmd>`, stream stdio, update the live build `beacon` (`running`/`pass`/`fail`), and preserve exit code |

### `cyberdeck-satellite` (Optional ARM Edge Daemon)

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--host` | *(empty)* | Cyberdeck host public URL (e.g. `https://192.168.1.10:9443`); if omitted, runs standalone sysfs/hwkey/DNS loop |
| `--pin` | *(empty)* | One-time 6-digit pairing PIN from the Cyberdeck host |
| `--pair-token` | *(empty)* | One-time QR/admin pairing token from the Cyberdeck host |
| `--token` | *(empty)* | Existing device bearer credential (optional when pairing or using saved `pairing.json`) |
| `--host-fp` | *(empty)* | Expected 64-hex SHA-256 fingerprint of host leaf TLS certificate |
| `--tier` | `eink` | Client tier to advertise during pairing (`modern\|legacy\|eink`) |
| `--name` | *(empty)* | Friendly device name for this satellite node (defaults to `satellite-<hostname>`) |
| `--state-dir` | `~/.config/cyberdeck-satellite` | Satellite state directory (`$XDG_CONFIG_HOME/cyberdeck-satellite`) |
| `--allow-legacy-http` | `false` | Allow plaintext `http://` host URL (explicit opt-out of TLS) |
| `--allow-root` | `false` | Explicitly permit running as UID 0 on Unix |
| `--doctor` | `false` | Run satellite diagnostic health checks and exit |
| `--satellite-hardware` | `false` | Explicitly opt in to optional SBC/edge hardware hooks (`/dev/uinput`, GPIO, backlight) |
| `--input-dev` | *(empty)* | Optional `/dev/input/eventX` device for hardware buttons |
| `--battery-path` | `/sys/class/power_supply/battery/capacity` | Sysfs battery capacity path |
| `--thermal-path` | `/sys/class/thermal/thermal_zone0/temp` | Sysfs thermal zone path |
| `--charge-guard-path` | *(empty)* | Optional sysfs charge-limit toggle path |
| `--dns-listen` | *(empty)* | Optional local UDP DNS sinkhole listen address (e.g. `127.0.0.1:5353`) |
| `--dns-blocklist` | *(empty)* | Optional hosts/domain blocklist file for DNS sinkhole |
| `--dns-upstream` | `1.1.1.1:53` | Upstream DNS server |
| `--version` | `false` | Print satellite version and exit |

---

## Security

Key non-negotiable invariants enforced by code, tests, and CI (full details in [docs/SECURITY.md](docs/SECURITY.md) and [AGENTS.md](AGENTS.md)):

- **Zero `gorilla/websocket`** (`github.com/coder/websocket` exclusively; idle read deadline = `ping_interval + pong_timeout`).
- **Zero `WinRing0`** and **zero UPX** on Windows release binaries (PE `VSVersionInfo` + SHA-256 + Cosign `v3.1.5` bundle).
- **Strict dual-listener isolation** (`127.0.0.1` secret-protected admin/MCP; public listener returns `404` on `/admin/*` and `/mcp*`).
- **Least-privilege pairing & TOFU pinning** (non-owner devices default strictly to `hud:view` + `telemetry:read`; high-risk scopes & transitive `HighRisk` macros require single-use `X-Cyberdeck-Arm-Token`).
- **Atomic persistence & redacted `slog`** (`validate -> temp file -> fsync -> rename`; tokens, secrets, PINs, recovery keys, auth headers, and clipboard contents are never logged).
- **Continuous verification** (`./scripts/verify.sh`, `./scripts/verify_features.sh`, `govulncheck` on Go `1.27.5`, `npm audit --audit-level=high`, Docker APK build, and GoReleaser check on every push/PR).

---

## Documentation

| Document | Contents |
| :--- | :--- |
| [Protocol Specification](docs/PROTOCOL.md) | Complete HTTP, WebSocket, SSE, XHR, pairing, command, Plugin/v1, MCP, and E-Ink wire contract |
| [Security Model & udev Rules](docs/SECURITY.md) | Trust boundaries, TOFU pinning, scope gates, non-root `/dev/uinput` rules, clipboard & log hygiene |
| [Releasing & Code Signing](docs/RELEASING.md) | GoReleaser archives, Cosign `v3.1.5` verification, rollback workflow, WDSI, SignPath, Android APK / F-Droid |
| [Ecosystem Research & Roadmap](docs/RESEARCH_AND_ROADMAP.md) | Competitive analysis across 5 categories, shipped `v1.1.0` upgrades, future ideas, rejected anti-patterns |
| [Evaluation Guidelines](docs/EVALUATION_GUIDELINES.md) | Automated CI gates, target-device compatibility checklists, and security boundary checklist |
| [Brand Guidelines](docs/BRAND.md) | N-Dot C-arc logo geometry, 5-theme token spec, typography, contrast targets, and voice |
| [Hardware Dock & OTG Guide](docs/HARDWARE_MOD.md) | `adb reverse` wired mode, OTG power Y-cables, battery longevity & `--charge-guard-path` |
| [Interactive Launch Deck](docs/deck/index.html) | 10-slide offline HTML presentation with live 5-theme switcher |
| [Architecture Decision Records](docs/adr/) | ADRs `0001`–`0006` covering zero-CGO, dual-listener security, transport, ES5, providers, and MCP/APK |

## Community & Governance

| Document | Contents |
| :--- | :--- |
| [Contributing Guide](CONTRIBUTING.md) | Local setup, `.githooks`, invariants, verification gates, and PR checklist |
| [Security Policy](SECURITY.md) | Supported versions, private vulnerability disclosure, SLAs, and scope |
| [Governance](GOVERNANCE.md) | Roles, ADR decision process, release cadence, and deprecation policy |
| [Maintainers](MAINTAINERS.md) | Active maintainer roster and area ownership (`CODEOWNERS`) |
| [Support](SUPPORT.md) | Diagnostics (`--doctor`) and issue routing |
| [Code of Conduct](CODE_OF_CONDUCT.md) | Contributor Covenant v2.1 |

## License

MIT — see [LICENSE](LICENSE).
