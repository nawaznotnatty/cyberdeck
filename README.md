<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/brand/github-banner.svg" />
  <source media="(prefers-color-scheme: light)" srcset="assets/brand/github-banner-light.svg" />
  <img src="assets/brand/github-banner.svg" alt="Cyberdeck — zero-bloat, local-first companion deck, telemetry HUD, MCP deck, e-ink host, and edge satellite daemon" width="100%" />
</picture>

<br />

<p>
  <a href="https://github.com/nawaznotnatty/cyberdeck/releases/latest"><img src="https://img.shields.io/github/v/release/nawaznotnatty/cyberdeck?style=flat-square&color=D71921&labelColor=0A0A0A&label=release" alt="Latest Release" /></a>
  <a href="https://github.com/nawaznotnatty/cyberdeck/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/nawaznotnatty/cyberdeck/ci.yml?branch=main&style=flat-square&labelColor=0A0A0A&label=ci" alt="CI Status" /></a>
  <img src="https://img.shields.io/badge/go-1.27.5-F4F4F4?style=flat-square&labelColor=0A0A0A" alt="Go 1.27.5" />
  <img src="https://img.shields.io/badge/CGO__ENABLED-0-F4F4F4?style=flat-square&labelColor=0A0A0A" alt="CGO_ENABLED=0" />
  <img src="https://img.shields.io/badge/legacy-ES5%20verified-F4F4F4?style=flat-square&labelColor=0A0A0A" alt="ES5 Verified" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-F4F4F4?style=flat-square&labelColor=0A0A0A" alt="MIT License" /></a>
</p>

<h3>Every spare screen on your desk becomes a tactile hardware deck.</h3>

<p>
  Companion macro deck &middot; hardware telemetry HUD &middot; remote input &amp; screen mirror &middot; AI-agent MCP deck<br />
  ambient e-ink host &middot; ARM edge satellite federation &mdash; <strong>in one static Pure-Go binary.</strong>
</p>

<p>
  <a href="#quickstart"><strong>Quickstart</strong></a> &nbsp;&middot;&nbsp;
  <a href="#why-cyberdeck">Why Cyberdeck</a> &nbsp;&middot;&nbsp;
  <a href="#architecture">Architecture</a> &nbsp;&middot;&nbsp;
  <a href="#capabilities">Capabilities</a> &nbsp;&middot;&nbsp;
  <a href="#themes">Themes</a> &nbsp;&middot;&nbsp;
  <a href="#compatibility">Compatibility</a> &nbsp;&middot;&nbsp;
  <a href="#reference">Reference</a> &nbsp;&middot;&nbsp;
  <a href="#security">Security</a>
</p>

</div>

---

<table>
  <tr>
    <td align="center" width="33.3%">
      <a href="assets/previews/hud-dark.png"><img src="assets/previews/hud-dark.png" alt="Cyberdeck Modern HUD live dark OLED interface" width="100%" /></a>
      <br /><sub><strong>MODERN HUD</strong> &middot; <code>/app/</code> Live Telemetry &amp; Media</sub>
    </td>
    <td align="center" width="33.3%">
      <a href="assets/previews/legacy-es5.png"><img src="assets/previews/legacy-es5.png" alt="Cyberdeck Legacy ES5 interface for Android 4.4 and iOS 9" width="100%" /></a>
      <br /><sub><strong>LEGACY ES5</strong> &middot; <code>/legacy/</code> Android 4.4+ &amp; iOS 9+</sub>
    </td>
    <td align="center" width="33.3%">
      <a href="assets/previews/eink-hud.png"><img src="assets/previews/eink-hud.png" alt="Cyberdeck Pure-Go 6-color paletted e-ink HUD PNG render" width="100%" /></a>
      <br /><sub><strong>AMBIENT E-INK</strong> &middot; 3.6 KB Pure-Go 6-Color PNG</sub>
    </td>
  </tr>
</table>

<p align="center">
  <a href="assets/previews/cyberdeck-demo.mp4"><img src="assets/previews/cyberdeck-demo.gif" alt="Cyberdeck live walkthrough — Modern HUD, CTRL mixer, DEMO deck, Braun theme switch, OPS shell, Legacy ES5, and Pure-Go E-Ink" width="100%" /></a>
  <br /><sub><strong>LIVE WALKTHROUGH</strong> &middot; Captured from <code>cyberdeck --demo</code> &middot; <a href="assets/previews/cyberdeck-demo.mp4">Watch full 1280&times;800 MP4 (411 KB)</a></sub>
</p>

<p align="center">
  <sub>
    <a href="https://nawaznotnatty.github.io/cyberdeck/">Interactive 10-Slide Launch Deck</a> &nbsp;&middot;&nbsp;
    <a href="docs/BRAND.md">Brand Guidelines</a> &nbsp;&middot;&nbsp;
    <a href="assets/design-tokens.json">W3C Design Tokens</a> &nbsp;&middot;&nbsp;
    <a href="docs/PROTOCOL.md">Protocol Spec (v1)</a> &nbsp;&middot;&nbsp;
    <a href="docs/RESEARCH_AND_ROADMAP.md">Ecosystem Research</a>
  </sub>
</p>

---

## Why Cyberdeck

One static `cyberdeck` binary replaces five bloated, disconnected desk stacks &mdash; with zero cloud accounts, zero Electron runtimes, zero external font CDNs, and zero kernel-mode drivers.

| Stack It Replaces | Typical Trade-Off | Cyberdeck |
| :--- | :--- | :--- |
| Electron macro decks | 200+ MB runtime, sluggish on old tablets | Single static `CGO_ENABLED=0` Go binary + strict ES5 `/legacy/` tier |
| Cloud telemetry dashboards | Hosted accounts, outbound telemetry | 100% local-first SQLite WAL + in-memory ring buffer (`--demo` built in) |
| Unauthenticated LAN remotes | Open control ports, blanket SSL bypasses | Dual-listener isolation, mandatory pairing, Ed25519/TLS TOFU, `LOCKED → ARMED` |
| Headless-browser e-ink scrapers | Chromium RAM overhead for static panels | Pure-Go paletted PNG renderer (`<= 90 KB`, 6-color, `ETag`/`304`, `dirty_rects`) |
| Ring-0 Windows sensor drivers | Kernel driver CVEs & AV false positives | User-mode `gopsutil` + opt-in HTTP bridge (`--sensor-bridge-url`), zero UPX |

---

## Architecture

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/brand/architecture-dark.svg" />
  <source media="(prefers-color-scheme: light)" srcset="assets/brand/architecture-light.svg" />
  <img src="assets/brand/architecture-dark.svg" alt="Cyberdeck dual-listener trust boundary and bidirectional satellite federation architecture" width="100%" />
</picture>

<details>
<summary><strong>Inspect Pairing &amp; Single-Use <code>LOCKED → ARMED</code> Sequence (Mermaid)</strong></summary>

```mermaid
sequenceDiagram
    participant Admin as 127.0.0.1:9444 (Admin)
    participant Host as Cyberdeck Public :9443
    participant Client as Tablet / Kiosk / Satellite

    Admin->>Host: POST /admin/v1/pairing/open (X-Cyberdeck-Launch-Secret)
    Host-->>Admin: 6-digit PIN + one-time QR pairToken + 64-hex certFp
    Client->>Host: POST /api/v1/pair/request (PIN or pairToken)
    Note over Host: QR auto-approves safe scopes only;<br/>PIN requires explicit Admin approval
    Host-->>Client: deviceId + credential + scopes + hostCertFp (TOFU pin)
    Client->>Host: POST /api/v1/interlock/arm (scope: terminal:pty | ops:admin)
    Host-->>Client: single-use X-Cyberdeck-Arm-Token (30s TTL)
    Client->>Host: Protected action / PTY / HighRisk macro + armToken
    Host-->>Client: Atomic consume -> replay returns 403
```

</details>

---

## Quickstart

### 1. Run from a Prebuilt Release (Recommended)

Try the latest release immediately with ephemeral synthetic demo data (no config files written to `~/.config/cyberdeck`):

```bash
# Linux / macOS — download latest release tarball and launch --demo
VER=$(curl -fsSL https://api.github.com/repos/nawaznotnatty/cyberdeck/releases/latest | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p' | head -n1)
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/')
mkdir -p cyberdeck-demo && cd cyberdeck-demo
curl -fsSLO "https://github.com/nawaznotnatty/cyberdeck/releases/download/v${VER}/cyberdeck_${VER}_${OS}_${ARCH}.tar.gz"
tar -xzf "cyberdeck_${VER}_${OS}_${ARCH}.tar.gz"
./cyberdeck --demo --headless --open-onboarding
```

<details>
<summary><strong>Windows (PowerShell)</strong></summary>

```powershell
$tag = (Invoke-RestMethod https://api.github.com/repos/nawaznotnatty/cyberdeck/releases/latest).tag_name
$ver = $tag.TrimStart('v')
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64' -or $env:PROCESSOR_ARCHITEW6432 -eq 'ARM64') { 'arm64' } else { 'amd64' }
$zip = "cyberdeck_${ver}_windows_${arch}.zip"
Invoke-WebRequest "https://github.com/nawaznotnatty/cyberdeck/releases/download/$tag/$zip" -OutFile $zip
Expand-Archive $zip -DestinationPath .\cyberdeck-demo -Force
.\cyberdeck-demo\cyberdeck.exe --demo --headless --open-onboarding
```

</details>

For persistent installs, download the archive for your OS/architecture (or `cyberdeck-kiosk.apk` and `cyberdeck-satellite`) from [**GitHub Releases**](https://github.com/nawaznotnatty/cyberdeck/releases/latest) and verify the SHA-256 checksums signed keyless via Sigstore Cosign `v3.1.5`:

```bash
cosign verify-blob \
  --certificate-identity-regexp "https://github.com/nawaznotnatty/cyberdeck/.github/workflows/release.yml@refs/tags/v*" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  --bundle checksums.txt.sigstore.json \
  checksums.txt
sha256sum -c checksums.txt --ignore-missing
```

### 2. Build &amp; Try Locally from Source

Requires Go `1.27.5+` and Node `22+` (Docker or Android API 35 SDK only if rebuilding the kiosk APK).

```bash
git clone https://github.com/nawaznotnatty/cyberdeck.git
cd cyberdeck

# Install web dev deps & verify modern + strict ES5 legacy bundles + runtime tests
npm --prefix web ci
npm --prefix web run verify

# Launch instant synthetic demo with ephemeral state & guided onboarding wizard
go run ./cmd/cyberdeck --demo --headless --open-onboarding
```

For production host execution (refuses UID 0 without `--allow-root`; add `--allow-legacy-http` only for Android 4.4 / iOS 9):

```bash
go run ./cmd/cyberdeck --doctor      # Inspect OS audio, media, input, mirror, PTY, window, tray
go run ./cmd/cyberdeck --headless    # Start dual listeners (:9444 admin / :9443 public TLS)
```

### 3. Pair Your First Surface

1. Open `http://127.0.0.1:9444/admin/v1/ui` and paste `~/.config/cyberdeck/launch.secret` (held in browser memory only), or open pairing from the terminal:
   ```bash
   SECRET=$(cat ~/.config/cyberdeck/launch.secret)
   curl -X POST http://127.0.0.1:9444/admin/v1/pairing/open \
     -H "X-Cyberdeck-Launch-Secret: $SECRET" \
     -H "Content-Type: application/json" -d '{}'
   ```
2. **USB Wired Android** (zero Wi-Fi jitter): `adb reverse tcp:9443 tcp:9443` and connect to `127.0.0.1:9443`.
3. **E-Ink / TRMNL Panel**: click **ROTATE TOKEN** in the Admin Console for a revocable read-only `/api/v1/render/frame.png?w=800&h=480&layout=hud&displayToken=...` URL.
4. **ARM Edge Satellite**: pair a Raspberry Pi or SBC with bidirectional telemetry and hardware buttons:
   ```bash
   cyberdeck-satellite --host https://<host-ip>:9443 --host-fp <64-hex-fp> --pair-token <qr-token>
   ```
5. **AI Coding Agents (Zero-Secret MCP)**: `cyberdeck --emit-mcp-config` prints a loopback snippet wired through [`scripts/cyberdeck-mcp-bridge.sh`](scripts/cyberdeck-mcp-bridge.sh) (never embeds credentials).

---

## Capabilities

| | |
| :--- | :--- |
| **Nothing OS V2 Modern HUD (`/app/`)**<br />Decluttered 4-pillar bezel topbar with `#deck-drawer`, 3-tier tile hierarchy (`hero` / `instrument` / `utility`), recessed OLED sub-display wells, dot-matrix numerals, flip-cover `SAFETY GUARD` slide chamber, 20-segment LED ladders, 24-tick rotary dial, split-flap event ticker, 5s OLED Standby Quick Action Ring, Theme Studio passport, and 4 showcase presets (`AI COMMAND`, `STREAMER TALLY`, `HOMELAB WALL`, `DESK CLOCK`). | **33 Canonical Widget Types**<br />17 core widgets + 16 studio/ops widgets (`dial`, `tally_vu`, `safety_switch`, `control_strip`, `fleet_swimlane`, `git_status`, `meeting_bar`, `snippet_vault`, `beacon`, `mirror_watch`, `split_flap`, `glyph_matrix`, `core_matrix`, `obs_scene`, `scene_bridge`, `wol`), Sticky Widgets, non-mutating `phone`/`tablet`/`desktop` profiles, active-window auto-routing, Web Audio soundpack, Deck Card SVG/PNG export, and `/plugin/v1` host (`--safe` bypass). |
| **Hardware Telemetry &amp; Diagnostics**<br />Per-core `cpuCores` + `core_matrix` LED wall, memory, disk, network Rx/Tx, GPU, thermals, fan RPM, battery, Docker/Podman containers, uptime/load, `topProcs`, monitor-only `AudioPeakProvider` VU peak, read-only `git_status`, SQLite WAL history, Service Radar probes, shared `doctor` report, and redacted `LogRing` audit stream. | **Remote Input, Clipboard &amp; Second Screen**<br />Touchpad, virtual keyboard &amp; hotkeys, bidirectional clipboard sync (`64 KB` cap, never logged), MJPEG + pure-Go `pion/webrtc/v4` screen mirror with `?crop=x,y,w,h` `mirror_watch` zones, Teleprompter **Flip Horizontal**, display-topology strip, sandboxed LAN file drop (`50 MiB` cap), POSIX/ConPTY terminal, `snippet_vault` tap-to-inject, and single-use QR Share. |
| **AI-Agent Fleet &amp; Loopback MCP**<br />Loopback-only JSON-RPC 2.0 `/mcp` server with **13 tools**, `fleet_swimlane`, SQLite WAL daily token/USD budget, concurrent **Approval Queue** with structured `ToolArgs` preview, `.ics`/CalDAV `meeting_bar` + Pomodoro notification batching, `beacon` + `cyberdeck watch -- <cmd>`, zero-secret `install-hooks` (`claude\|codex\|gemini`), `cyberdeck tui`, and `cyberdeck status --short`. | **E-Ink Host, Edge Satellites &amp; Integrations**<br />Pure-Go 6-color paletted PNG (`<= 90 KB`, `hud\|focus\|agent\|radar`, `quad`, `bw`, `playlist`, `dirty_rects`, `ETag`/`304`, local TRMNL OTA firmware), bidirectional `cyberdeck-satellite` federation (`/api/v1/satellites*`, live modern/legacy strips), OBS WebSocket v5, LAN-only MQTT v3.1.1 (RFC1918/Tailscale/ULA DNS-rebind guarded), UDP Wake-on-LAN, and TOFU-pinned Multi-Host Fleet proxy. |

---

## Themes

All **5 switchable themes** persist in `localStorage`, reserve `#D71921` signal crimson for live/armed/critical states, maintain `>= 48×48px` touch targets, and ship with **zero CSS gradients, zero glassmorphism, and zero external font CDNs**:

<img src="assets/brand/theme-strip.svg" alt="Cyberdeck 5 switchable hardware themes: DARK, LIGHT, BRAUN, FIELD, and EINK" width="100%" />

| Theme ID | Name | Canvas | Surface | Ink | Contrast | Geometry |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `dark` | Nothing OS Dark *(default)* | `#000000` OLED dot grid | `#141414` | `#F4F4F4` | `16.7:1` | `26px` / pill &middot; circular dots |
| `light` | Nothing OS Bone Paper | `#EFEFEC` dot grid | `#FFFFFF` | `#0A0A0A` | `19.8:1` | `26px` / pill &middot; circular dots |
| `braun` | Braun Brutalism | `#E3E4DF` flat | `#F4F4F1` | `#111110` | `17.1:1` | `2px` sharp &middot; square LED dots |
| `field` | Field Instrument | `#161614` cross dots | `#22221F` | `#F0EFEA` | `13.9:1` | `6px` chamfer &middot; square LED dots |
| `eink` | E-Ink Paper | `#FFFFFF` zero-motion | `#FFFFFF` | `#000000` | `21.0:1` | `12px` crisp &middot; square LED dots |

---

## Compatibility

| Client / Tier | Target Devices | Route / Binary | Transport | Key Guarantees |
| :--- | :--- | :--- | :--- | :--- |
| **Modern Web** | Desktop, Android 8+, iOS 13+ | `/app/` | WS &rarr; SSE &rarr; XHR | Nothing OS V2 HUD, Visual Editor, `Ctrl+K` palette, WebRTC + Flip-H mirror, satellite strip |
| **Legacy Web** | Android 4.4 (`Chromium 30`), iOS 9&ndash;12 | `/legacy/` | WS &rarr; SSE &rarr; XHR | Strict ES5 (`es-check es5`), zero CSS Grid / `aspect-ratio` / `backdrop-filter`, satellite &amp; AOD parity |
| **Android Kiosk APK** | Android 4.4&ndash;15+ (`minSdk 19`, `targetSdk 35`) | `cyberdeck-kiosk.apk` | mDNS / UDP / USB `127.0.0.1` | Zero AndroidX, `IMMERSIVE_STICKY`, 64-hex TOFU pin, origin-pinned `CyberdeckNative`, fail-closed release signing |
| **E-Ink / TRMNL** | ESP32, TRMNL, monochrome e-paper | `/api/v1/display` &middot; `/api/v1/render/frame.png` | HTTP PNG | `800×480` (configurable), `<= 90 KB`, 6-color, `hud\|focus\|agent\|radar`, `dirty_rects`, `ETag`/`304`, local OTA |
| **Edge Satellite** | Raspberry Pi, ARM SBCs, Linux edge nodes | `cyberdeck-satellite` | WS &rarr; `/api/v1/poll` | `linux/arm` (`GOARM=7`) &amp; `linux/arm64`, Ed25519 + TOFU `--host-fp`, bidirectional reports/events, DNS sinkhole |

---

## Reference

<details>
<summary><strong>33 Canonical Widget Types</strong></summary>

17 core widgets: `button`, `toggle`, `fader`, `sparkline`, `gauge`, `media`, `mixer`, `touchpad`, `mirror`, `terminal`, `feed`, `agent_status`, `clock`, `files`, `notes`, `processes`, `sensors`.

16 expansion widgets (full `/app/`, `/legacy/` strict ES5, and E-Ink support):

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

</details>

<details>
<summary><strong>All 13 Loopback MCP Tools (<code>/mcp</code>)</strong></summary>

Attach Claude Code, Codex, Gemini CLI, or any MCP client via `cyberdeck --emit-mcp-config` (uses [`scripts/cyberdeck-mcp-bridge.sh`](scripts/cyberdeck-mcp-bridge.sh); refuses non-loopback targets, never prints secrets).

| Tool | Purpose |
| :--- | :--- |
| `cyberdeck_set_tile_status` | Update `agent_status` tile state, progress, badge, message, `agentName`, `model`, `repo`, `branch`, `currentTool`, tokens, and cost |
| `cyberdeck_report_step` | Append a concise milestone step (`running \| done \| error \| info`) into the tile's bounded 5-step ring |
| `cyberdeck_list_tiles` | Inspect live (or `includeStale`) agent tiles |
| `cyberdeck_clear_tile` | Remove a finished tile and broadcast `agent.cleared` |
| `cyberdeck_send_notification` | Push a non-blocking operator toast (`info \| ok \| warn \| alert`) to paired decks |
| `cyberdeck_request_approval` | Push a one-tap Approve/Deny prompt (`<= 120s` timeout), returning `{ approved, deviceId, reason }` |
| `cyberdeck_get_telemetry` | Return sanitized host telemetry (`cpuPercent`, `netRxBps`, `netTxBps`, `fanRpm`, `gpuName`, `containers`, `uptimeSec`, `load1`, `topProcs`) |
| `cyberdeck_list_pages` | List deck pages and active page state |
| `cyberdeck_trigger_action` | Run strictly allowlisted action IDs configured in `Deck.AllowlistedMCP` |
| `cyberdeck_set_glyph` | Update a `glyph_matrix` `16x16` sprite or preset (`pulse \| check \| warn \| rocket \| heart`) |
| `cyberdeck_set_beacon` | Report build/test beacon status (`idle \| running \| pass \| fail`, command, exitCode, durationMs, lastLine) |
| `cyberdeck_get_budget` | Query daily UTC AI token &amp; USD cost burn aggregated from SQLite WAL (`agent_usage`) |
| `cyberdeck_set_focus` | Control Pomodoro / meeting focus state (`start \| pause \| reset \| call_mode \| end_meeting`) |

</details>

<details>
<summary><strong>Complete CLI Reference (<code>cyberdeck</code> &amp; <code>cyberdeck-satellite</code>)</strong></summary>

#### `cyberdeck` (Desktop Host Daemon)

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--config` | OS config dir (`cyberdeck`) | State and configuration directory |
| `--bind-admin` | `127.0.0.1:9444` | Loopback-only admin &amp; MCP listener address |
| `--bind-public` | `0.0.0.0:9443` | Public LAN / Tailscale / `adb reverse` listener address |
| `--headless` | `false` | Disable system tray GUI and log to stdout |
| `--demo` | `false` | Run with synthetic `DemoProvider` bundle (ephemeral temp state dir unless `--config` is passed) |
| `--open-onboarding` | `false` | Print ephemeral single-use loopback onboarding URL and attempt local browser open |
| `--safe` | `false` | Bypass all `/plugin/v1` plugins and run core host only |
| `--allow-legacy-http` | `false` | Opt-in HTTP fallback for Android 4.4 / iOS 9 (HMAC token still required) |
| `--allow-root` | `false` | Explicitly permit running as UID 0 on Unix |
| `--sensor-bridge-url` | *(empty)* | Optional read-only HTTP JSON bridge for user-installed LibreHardwareMonitor / HWiNFO |
| `--doctor` | `false` | Run host capability, network, and security diagnostics |
| `--list-plugins` | `false` | List installed plugins and exit |
| `--emit-mcp-config` | `false` | Print zero-secret MCP client JSON snippet and exit |
| `--version` | `false` | Print version and exit |

#### `cyberdeck` Subcommands

| Command | Description |
| :--- | :--- |
| `cyberdeck install-hooks <claude\|codex\|gemini> [--config <dir>] [--bind-admin <addr>] [--dry-run] [--uninstall]` | Idempotently install or remove zero-secret agent lifecycle hooks |
| `cyberdeck hook-event --agent <claude\|codex\|gemini> [--config <dir>] [--bind-admin <addr>]` | Read hook JSON on stdin and push live agent tile/step updates to `/mcp` |
| `cyberdeck status --short [--config <dir>] [--bind-admin <addr>] [--json] [--strict]` | Compact single-line host/fleet status or JSON for shell prompts / tmux |
| `cyberdeck tui [--config <dir>] [--bind-admin <addr>]` | Pure-Go ANSI/VT100 terminal dashboard polling `/admin/v1/summary` |
| `cyberdeck watch [--tile <id>] [--config <dir>] [--bind-admin <addr>] -- <cmd> [args...]` | Stream `<cmd>` stdio, update live build `beacon`, preserve exit code |

#### `cyberdeck-satellite` (Optional ARM Edge Daemon)

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--host` | *(empty)* | Cyberdeck host public URL (e.g. `https://192.168.1.10:9443`); omits host loop if empty |
| `--pin` | *(empty)* | One-time 6-digit pairing PIN from the Cyberdeck host |
| `--pair-token` | *(empty)* | One-time QR/admin pairing token from the Cyberdeck host |
| `--token` | *(empty)* | Existing device bearer credential (optional when pairing or using saved `pairing.json`) |
| `--host-fp` | *(empty)* | Expected 64-hex SHA-256 fingerprint of host leaf TLS certificate |
| `--tier` | `eink` | Client tier to advertise during pairing (`modern\|legacy\|eink`) |
| `--name` | *(empty)* | Friendly device name (defaults to `satellite-<hostname>`) |
| `--state-dir` | `~/.config/cyberdeck-satellite` | Satellite state directory (`$XDG_CONFIG_HOME/cyberdeck-satellite`) |
| `--allow-legacy-http` | `false` | Allow plaintext `http://` host URL (explicit opt-out of TLS) |
| `--allow-root` | `false` | Explicitly permit running as UID 0 on Unix |
| `--doctor` | `false` | Run satellite diagnostic health checks and exit |
| `--satellite-hardware` | `false` | Opt in to SBC/edge hardware hooks (`/dev/uinput`, GPIO, backlight) |
| `--input-dev` | *(empty)* | Optional `/dev/input/eventX` device for hardware buttons |
| `--battery-path` | `/sys/class/power_supply/battery/capacity` | Sysfs battery capacity path |
| `--thermal-path` | `/sys/class/thermal/thermal_zone0/temp` | Sysfs thermal zone path |
| `--charge-guard-path` | *(empty)* | Optional sysfs charge-limit toggle path |
| `--dns-listen` | *(empty)* | Optional local UDP DNS sinkhole listen address (e.g. `127.0.0.1:5353`) |
| `--dns-blocklist` | *(empty)* | Optional hosts/domain blocklist file for DNS sinkhole |
| `--dns-upstream` | `1.1.1.1:53` | Upstream DNS server |
| `--version` | `false` | Print satellite version and exit |

</details>

<details>
<summary><strong>Integrations Setup (OBS, MQTT, CalDAV, Wake-on-LAN &amp; Theme Packs)</strong></summary>

- **OBS WebSocket v5**: Configure via Loopback Admin `POST /admin/v1/integrations/obs` (`ws://` or `wss://`; password encrypted in `SecretEscrow`).
- **LAN-Only MQTT Bridge**: Configure via `POST /admin/v1/integrations/mqtt` (`tcp://` or TLS validated strictly to loopback, RFC1918, Tailscale CGNAT `100.64.0.0/10`, or IPv6 ULA at both validation and dial time; password in `SecretEscrow`).
- **Calendar &amp; Meeting Bar**: Configure local `.ics` paths (`icsPaths`) or SSRF/redirect-validated CalDAV (`caldavUrl`, password in `SecretEscrow`) via `POST /admin/v1/calendar/config`.
- **Wake-on-LAN**: Add hosts to `Deck.FleetHosts` (`mac` + optional private `broadcast`) and trigger via `POST /api/v1/wol/wake` or the `wol` tile while `ARMED`.
- **Theme Studio &amp; Export Cards**: Validate `.cyberdeck-theme.json` packs (`<= 32 KiB`, `schemaVersion: 1`) via `POST /api/v1/theme/validate`; export sanitized share cards (hostnames, IPs, MACs, and tokens stripped) via `GET /api/v1/deck/card.svg` and `GET /api/v1/deck/card.png`.

</details>

<details>
<summary><strong>Verification Gates &amp; Local CI</strong></summary>

```bash
npm --prefix web run verify          # tsc, modern + strict ES5 build, es-check, CSS gate, runtime tests
./scripts/verify.sh                  # invariants, version parity, web, vet, -race tests, 8 cross-builds, E2E smoke
./scripts/verify_features.sh         # extended API, MCP, WebRTC, templates, plugins, firmware, CLI suite
govulncheck ./cmd/... ./internal/... # matches CI security-audit job (Go 1.27.5)
```

</details>

---

## Security

Non-negotiable invariants enforced by code, tests, and CI ([`docs/SECURITY.md`](docs/SECURITY.md) &middot; [`AGENTS.md`](AGENTS.md)):

- **Pure-Go `CGO_ENABLED=0`** across 6 desktop + 2 ARM satellite targets; refuses UID 0 unless `--allow-root` is passed.
- **Zero `gorilla/websocket`** (`github.com/coder/websocket` exclusively; idle read deadline = `ping_interval + pong_timeout`).
- **Zero `WinRing0`** and **zero UPX** on Windows release binaries (PE `VSVersionInfo` + SHA-256 + Cosign `v3.1.5` bundle).
- **Dual-listener isolation** (`127.0.0.1` secret-protected admin/MCP; public listener returns `404` on `/admin/*`, `/plugin/v1/*`, and `/mcp*`).
- **Mandatory pairing, TOFU pinning &amp; least privilege** (non-owner devices default strictly to `hud:view` + `telemetry:read`; high-risk scopes &amp; transitive `HighRisk` macros require single-use `X-Cyberdeck-Arm-Token`).
- **Atomic persistence &amp; redacted `slog`** (`validate -> temp file -> fsync -> rename`; tokens, secrets, PINs, recovery keys, auth headers, and clipboard contents are never logged).
- **macOS/iOS-compliant self-signed TLS** (`<= 825` day leaf lifetime) and fail-closed Android release APK signing.

---

## Documentation &amp; Community

| Documentation | Community &amp; Governance |
| :--- | :--- |
| [Protocol Specification](docs/PROTOCOL.md) &mdash; HTTP, WS, SSE, XHR, MCP, Satellite, E-Ink | [Contributing Guide](CONTRIBUTING.md) &mdash; setup, `.githooks`, PR checklist |
| [Security Model &amp; udev Rules](docs/SECURITY.md) &mdash; threat model &amp; hardening | [Security Policy](SECURITY.md) &mdash; supported versions &amp; private disclosure |
| [Releasing &amp; Code Signing](docs/RELEASING.md) &mdash; GoReleaser, Cosign, WDSI, APK | [Governance](GOVERNANCE.md) &mdash; roles, ADRs, release cadence |
| [Ecosystem Research &amp; Roadmap](docs/RESEARCH_AND_ROADMAP.md) &mdash; competitive analysis | [Maintainers](MAINTAINERS.md) &mdash; active owners &amp; `CODEOWNERS` |
| [Evaluation Guidelines](docs/EVALUATION_GUIDELINES.md) &mdash; CI &amp; device checklists | [Support](SUPPORT.md) &mdash; `--doctor` &amp; issue routing |
| [Brand Guidelines](docs/BRAND.md) &middot; [Hardware Dock](docs/HARDWARE_MOD.md) &middot; [ADRs](docs/adr/) | [Code of Conduct](CODE_OF_CONDUCT.md) &mdash; Contributor Covenant v2.1 |

---

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/brand/cyberdeck-lockup-dark.svg" />
  <source media="(prefers-color-scheme: light)" srcset="assets/brand/cyberdeck-lockup-light.svg" />
  <img src="assets/brand/cyberdeck-lockup-dark.svg" alt="Cyberdeck" width="220" />
</picture>

<br />

<sub>Built under the <a href="LICENSE">MIT License</a> &nbsp;&middot;&nbsp; If Cyberdeck revived a tablet on your desk, consider leaving a star.</sub>

</div>
