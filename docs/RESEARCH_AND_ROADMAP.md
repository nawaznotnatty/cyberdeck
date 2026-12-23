# Cyberdeck Ecosystem Research, Best Practices & Roadmap

> **Purpose:** Competitive analysis across all five Cyberdeck product pillars, engineering and UX best practices distilled from comparable open-source and commercial tools, milestone-mapped improvements (`M2`–`M5` in `v1.1.0`, Phase 6 Satellite Edge Federation in `v1.2.0`), future roadmap ideas, and an explicit record of out-of-scope / invariant-conflicting concepts rejected under [`AGENTS.md`](../AGENTS.md).
>
> **Status (`v1.2.0`):** Every improvement listed in Section 2 and all six post-M6 capabilities in Section 3 (including Satellite Edge Node Federation) are implemented on `main` and verified by `./scripts/verify.sh`, `./scripts/verify_features.sh`, and GitHub Actions CI.

---

## 1. Competitive & Ecosystem Research (Five Categories)

### 1.1 Companion & Macro Decks

| Project | Notable Features | Architectural Methods | Engineering & UX Best Practices |
| :--- | :--- | :--- | :--- |
| **Bitfocus Companion** (v4.3–v5.1) | Multi-page button grids, multi-step/latching actions, delayed step sequences, reactive boolean & expression feedbacks, dynamic button labels, trigger collections, responsive device profiles, out-of-process module host, headless admin UI. | Central reactive engine evaluating expressions and feedbacks into cached visual state; decoupled module protocol with startup message buffering; profile overrides per surface dimension. | Evaluate feedback expressions into **both** visual styles (`active`, `alert`, `ok`, `muted`) **and** dynamic button labels (`labelFormat`); keep profile projections non-destructive so editing on a small screen never drops desktop coordinates. |
| **Macro Deck 3** | Plugin ecosystem, client-specific profiles, folder/page navigation, dynamic variables, active-window automatic profile switching, toggle/counter button states. | WebSocket client-server protocol paired with OS active-window hooks and C# plugin assemblies. | Allow client devices to choose between **Follow Host** (driven by `activeAppRule`) and **Local Page** navigation without forcing global page mutations for non-admin peers. |
| **Touch Portal** | Rich multi-action button flows, conditional branching, sliders/faders, custom icon/layout pages, mobile-first touch ergonomics. | Persistent TCP/WS socket with flow-step execution queue and mobile native wrapper. | Bound stacked macro delays strictly below transport keepalive deadlines so delayed sequences never stall WebSocket pings/pongs. |
| **StreamController** | Modular Linux-first Stream Deck controller with asset/icon packs, page switching, per-app auto-switch, and clean Python plugin architecture. | X11/Wayland active-window watchers + D-Bus/MPRIS integrations + modular action/event hooks. | Separate OS-native provider interfaces cleanly so Linux Wayland/X11, Windows, and macOS share one engine contract without conditional spaghetti in UI layers. |
| **OpenDeck** | Open-source cross-platform Stream Deck daemon with WebSocket plugin SDK compatible with existing Elgato-style action manifests. | Rust daemon hosting isolated plugin processes and state persistence. | Keep plugin invocation context-explicit (`device`, `page`, `widgetId`) and support a `--safe` bypass flag for zero-plugin recovery. |
| **Boatswain** | Native GTK/Linux Stream Deck controller focused on minimal footprint, MPRIS media, OBS/pulse control, and zero-bloat defaults. | Direct userspace HID/D-Bus calls with minimal background polling. | Prefer event-driven watchers (`WindowEvent`, `Hub` lifecycle hooks) and reference-counted collector intervals over constant high-frequency polling. |

### 1.2 Hardware Telemetry HUDs

| Project | Notable Features | Architectural Methods | Engineering & UX Best Practices |
| :--- | :--- | :--- | :--- |
| **Beszel** (v0.21) | Lightweight server monitoring hub + single-binary Go agents, per-core CPU, memory, disk, network Rx/Tx, temperatures, Docker container counts, top processes, alert thresholds. | Pure-Go agent collecting `/proc`, sysfs, and Docker socket stats into bounded history buckets without heavy runtime dependencies. | Propagate full collected telemetry (`CPUCores`, `TopProcs`, `NetRxBps`, `NetTxBps`, `FanRPM`, `GPUName`, `Containers`) end-to-end instead of discarding granular series at the daemon boundary. |
| **Glances** (v4.5/v5.0) | Dense single-screen system overview: top CPU/RAM processes, per-core bars, network throughput, disk I/O, sensors, REST/JSON API. | Modular plugin collectors feeding a unified snapshot dictionary consumed by TUI, Web UI, and HTTP API. | Provide dedicated **Processes** and **Sensors** tiles alongside sparklines/gauges so operators can diagnose a runaway process directly from a companion tablet. |
| **Netdata** (v2.13) | High-resolution real-time ring buffers, per-second charts, zero-config collector health diagnostics, service/port checks. | Lock-free / bounded in-memory ring buffers backed by tiered storage; explicit collector status metadata. | Pair in-memory ring buffers (`MetricStore`) with bounded SQLite WAL history and surface collector/provider capability diagnostics (`available`, `backend`, `detail`). |
| **Heimdall** | Clean application/service dashboard with HTTP/TCP health status indicators and minimal configuration. | Periodic non-blocking status prober decoupled from page rendering. | Make Service Radar probes user-configurable (`ServiceProbes`), persist them atomically in `Deck`, and serve cached snapshots to renderers so slow targets never block HTTP responses. |
| **CoolerControl** | Detailed thermal/fan sensor visualization, curve monitoring, hardware sensor daemon integration. | Local daemon polling hwmon/sysfs and optional user-configured sensor bridges. | Support read-only HTTP sensor bridges (`--sensor-bridge-url`) for Windows hardware sensors without bundling kernel drivers. |
| **AIDA64 SensorPanel** | Pixel-exact custom sensor panels, multi-page layouts, gauges, numeric readouts, and secondary USB/LAN display targets. | Canvas/bitmap layout engine driven by polled sensor values. | Support configurable multi-span grid tiles with `gauge`, `sparkline`, `sensors`, and `processes` widgets across modern, legacy, and e-ink targets. |
| **Glance / Homepage** | Fast self-hosted startpages with service status widgets, RSS/feed cards, and crisp low-clutter typography. | Server-cached widget fetches with strict timeouts and clean CSS cards. | Cache external feed/service checks under a mutex with TTLs and expose non-blocking `Cached()` getters for synchronous dashboard renders. |

### 1.3 Remote Input & Second-Screen Controllers

| Project | Notable Features | Architectural Methods | Engineering & UX Best Practices |
| :--- | :--- | :--- | :--- |
| **KDE Connect** | Encrypted LAN pairing, remote touchpad + mouse clicks + scroll, virtual keyboard/text injection, bidirectional clipboard sync, media controls, notifications. | TLS + certificate fingerprint pinning (TOFU) over LAN discovery + multiplexed command packets. | Gate `input:pointer`, `input:keyboard`, and clipboard sync behind explicit scopes; bound clipboard payloads (e.g., 64 KB) and never log clipboard contents. |
| **Deskflow KVM** | Low-latency multi-OS pointer/keyboard sharing across Linux, Windows, and macOS with clipboard handoff. | OS-native userspace input adapters (XTest/uinput, Win32 `SendInput`, macOS `CGEvent`). | Clamp relative pointer deltas and scroll increments on the server (`[-500..500]` move, `[-50..50]` scroll) and text bursts (`<= 4096` bytes) to prevent runaway injection. |
| **deskway** | Wayland-friendly virtual input & second-screen controller over local network. | Userspace input injection + adaptive frame streaming. | Isolate Wayland/X11/uinput fallback behind a single `InputProvider` interface with explicit capability reporting (`--doctor`). |
| **Weylus** | Browser-based second screen & stylus/touch input controller using pure web standards. | Embedded HTTP/WS server + screen capture stream + input event channel. | Keep WebSocket input responsive and use HTTP `POST /api/v1/command` for request/response commands that must return structured results. |
| **Orbiscreen** | Mobile second-screen / virtual display companion with quick resolution/FPS tuning. | Adaptive JPEG/MJPEG capture pipeline with client-selectable quality and display targets. | Expose enumerated display targets (`mirror.displays` / `GET /api/v1/mirror/displays`) and client-adjustable width/FPS/quality controls. |
| **Deskreen** | Browser-based screen mirroring to any tablet/phone/legacy device, including **Flip Horizontal (Teleprompter)** mode. | Zero-install browser viewer consuming live desktop video/JPEG frames with CSS transform controls. | Provide a one-tap **Flip Horizontal** teleprompter toggle and snapshot capture directly in the mirror toolbar across both modern and legacy UIs. |
| **Sunshine / Moonlight** | Ultra-low-latency desktop streaming with display selection and quality presets. | Hardware/software frame capture with explicit display enumeration and client bitrate/FPS hints. | Bound capture parameters (`w`, `fps`, `q`, `display`) on the server while keeping MJPEG as the universal zero-dependency baseline for legacy WebViews. |
| **LanExtend** | LAN virtual/extended screen & touch controller for tablets and old phones. | Local network discovery + lightweight HTTP/WS transport. | Support USB `adb reverse` (`127.0.0.1`) alongside LAN/Tailscale discovery, while keeping trust boundaries identical on the public listener. |
| **view-dock** | Quick second-screen web dock for status and media on phones/tablets. | Minimal web frontend over local WebSocket. | Contrast: unauthenticated WS signaling is unsafe on shared LANs—always require TOFU pairing, TLS (or opt-in HMAC-authenticated legacy HTTP), and scoped tokens. |

### 1.4 Ambient E-Ink Displays

| Project | Notable Features | Architectural Methods | Engineering & UX Best Practices |
| :--- | :--- | :--- | :--- |
| **TRMNL** | Open e-paper firmware & `/api/display` JSON polling contract (`filename`, `image_url`, `refresh_rate`, `reset_firmware`, `update_firmware`) with battery-saving sleep schedules. | Device wakes on schedule, fetches display metadata JSON, compares `filename`/hash, downloads 1-bit/4-bit PNG only when changed, and deep-sleeps. | Emit a deterministic content-hash `filename` (`cyberdeck-<8hex>.png`) plus HTTP `ETag` and `If-None-Match` -> `304 Not Modified` so e-ink devices skip redundant downloads and flashes. |
| **InkyPi** | Modular e-ink dashboard plugins (clock, system stats, weather/feeds, custom layouts) rendered server-side to paletted images. | Server-side image compositor generating palette-quantized PNGs tailored to exact panel dimensions. | Support selectable server-side layout presets (`?layout=hud|focus|agent|radar`) while strictly capping palette (`<= 16` colors) and payload size (`<= 90 KB`). |
| **`inky-dashboard`** | Clean typographic hierarchy for small e-ink panels: high-contrast rules, tabular numbers, clear metric labels. | Pure bitmap/vector rasterization with zero anti-aliased gray blur on 1-bit/2-bit panels. | Use crisp integer-scaled `5x7` dot-matrix typography and segmented progress bars rather than thin anti-aliased fonts that muddy on e-paper. |
| **ESPHome LVGL** | Embedded e-paper UI pages with adaptive refresh intervals and periodic full-refresh anti-ghosting cycles. | State-driven partial updates interleaved with periodic full-panel clears (`full_refresh`). | Include `full_refresh` anti-ghosting metadata in `/api/v1/display` (triggered periodically or on `host_state` transitions) and adapt `refresh_rate` to time-of-day and host lock/sleep state. |
| **`eink-quad`** | Four-quadrant ambient desk display combining clock, system vitals, network/services, and active task status. | Balanced 4-zone grid rendered to strict monochrome bitmap. | Offer dedicated `radar` (telemetry + network + service probes) and `agent` (multi-agent tiles + approval alert count) e-ink layouts alongside `hud` and `focus`. |

### 1.5 AI-Agent Status Decks

| Project | Notable Features | Architectural Methods | Engineering & UX Best Practices |
| :--- | :--- | :--- | :--- |
| **Claude Code** (`claude agents`, `/statusline`, hooks) | Live subagent status, model/branch/tool context, token/cost telemetry, pre/post-tool hooks for external notifications. | Hook scripts piping JSON payloads from agent lifecycle events to local tooling or status bars. | Enrich `AgentTileStatus` with additive context (`agentName`, `model`, `repo`, `branch`, `currentTool`, `tokensUsed`, `tokenLimit`, `costUsd`, `steps`) and provide a zero-bloat stdio-to-HTTP MCP bridge (`scripts/cyberdeck-mcp-bridge.sh`) + `--emit-mcp-config`. |
| **`agent-monitor`** (Acid3croco) | Multi-agent status board showing concurrent coding agents, milestone steps, errors, and stale/completed cleanup. | Event-driven status tiles with milestone histories and explicit tile clearing. | Maintain a bounded milestone `Steps` ring (max 5 entries) per tile (`cyberdeck_report_step`), plus `cyberdeck_list_tiles` and `cyberdeck_clear_tile` lifecycle tools. |
| **AgentPilots MCP** | Focused 3-tool MCP lifecycle for reporting progress, requesting human approval, and sending operator notifications. | Local MCP JSON-RPC 2.0 server bridging AI coding assistants to mobile/desk UI. | Keep MCP tools small, composable, and strictly scoped; add `cyberdeck_send_notification` for non-blocking operator toasts (`notify` envelope) alongside blocking `cyberdeck_request_approval`. |
| **AgentGrid** | Multi-tile agent fleet overview with progress bars, current tool badges, and approval counters. | Real-time WebSocket/SSE state stream driving multi-card grid UIs. | Support a multi-item **Approval Queue** (never overwriting an earlier pending approval with a single global banner), showing countdown timers and optional operator denial reasons. |
| **Agenhood** | Developer-centric agent workspace monitor surfacing git repo/branch, token budget burn, and recent actions. | Structured telemetry tiles with compact visual progress meters. | Render token budget bars (`tokensUsed / tokenLimit`) and formatted cost (`$costUsd`) directly inside `agent_status` widgets on both modern and legacy UIs. |
| **OWASP Tool Authorization Middleware** | Explicit human-in-the-loop approval gates, least-privilege tool allowlists, audit trails, and secret redaction. | Policy middleware enforcing allowlists, bounded approval timeouts, and scrubbed audit logs. | Enforce `Deck.AllowlistedMCP` on `cyberdeck_trigger_action`, preserve an approval audit trail (`GET /admin/v1/approvals`), and enforce `LOCKED -> ARMED` interlocks on high-risk actions. |

---

## 2. Implemented Cyberdeck Improvements (Mapped to M2–M5)

The following competitive improvements are mapped directly into Cyberdeck's implementation milestones (`M2`–`M5`) in [`PROTOCOL.md`](PROTOCOL.md):

### Milestone M2 — Domain, Store, Providers, App Engine & Loopback MCP (`internal/*`)
- **Multi-Step Macro Sequences & Transitive `ARMED` Interlock (`internal/domain/models.go`, `internal/app/engine.go`)**: Added `MacroStep` (`macro | media | audio | note | delay`) with bounded step count (`<= 16`), per-step delay (`<= 5000 ms`), total macro delay budget (`<= 10000 ms`, safely below the `25s` WebSocket `IdleReadDeadline`), DFS cycle detection (`depth <= 4`), and transitive `HighRisk` checking so any nested high-risk step enforces `ARMED` interlock.
- **Dynamic Service Radar Probes & Non-Blocking Cache (`internal/domain/models.go`, `internal/providers/feeds/feeds.go`)**: Added `Deck.ServiceProbes` (`<= 32` validated `http://`/`https://`/`tcp://` targets), `feeds.Provider.SetServiceProbes`, and non-blocking `feeds.Provider.Cached()`.
- **Full Telemetry Propagation (`internal/domain/models.go`)**: Added `CPUCores` and `TopProcs` (`ProcessStat`) to `TelemetrySnapshot`; exposed `telemetry.netRx`, `telemetry.netTx`, `telemetry.fanRpm`, `telemetry.containers`, `telemetry.uptimeSec` to expression evaluation.
- **Boolean Feedback `LabelFormat` & State Sync (`internal/app/feedback.go`, `internal/app/engine.go`)**: `EvaluateWidgetFeedbacks` now evaluates `LabelFormat` (`{val}` substitution or expression evaluation) for boolean feedbacks; `state.sync` includes `feedbacks` and `vars`.
- **Bidirectional Clipboard Sync & Extended Input/Mirror (`internal/app/engine.go`)**: Added `clipboard.read` and `clipboard.write` (gated by `input:keyboard`, `<= 65536` bytes, UTF-8 safe truncation, zero clipboard content logging), `input.pointer` scroll + middle-click + clamped deltas, `input.keyboard` 4 KB text bound, and `mirror.displays`.
- **Richer AI-Agent Lifecycle & MCP Tools (`internal/domain/models.go`, `internal/app/engine.go`, `internal/mcp/server.go`)**: Extended `AgentTileStatus` (`agentName`, `model`, `repo`, `branch`, `currentTool`, `tokensUsed`, `tokenLimit`, `costUsd`, 5-entry `steps` ring), extended `cyberdeck_get_telemetry`, and added `cyberdeck_report_step`, `cyberdeck_list_tiles`, `cyberdeck_clear_tile`, and `cyberdeck_send_notification`.

### Milestone M3 — Transport, E-Ink Renderer, Loopback Admin UI & CLI (`internal/transport/*`, `cmd/cyberdeck/main.go`)
- **Non-Mutating Profile Projection & Public Endpoints (`internal/transport/server.go`)**: Added `GET /api/v1/deck?profile=default|phone|tablet|desktop` (normalizing spans without mutating stored config), `GET /api/v1/mirror/displays`, `GET /api/v1/approvals`, and `?display=` support on mirror endpoints.
- **E-Ink Multi-Layout, ETag `304`, & Anti-Ghosting (`internal/transport/eink.go`, `cmd/cyberdeck/main.go`)**: Added `RenderEInkFrameWithMeta` with 4 pure-Go layouts (`hud`, `focus`, `agent`, `radar`) under strict `<= 16`-color and `<= 90 KB` PNG budgets, deterministic SHA-256 `ETag` + `If-None-Match` -> `304 Not Modified` on `/api/v1/render/frame.png`, and matching `filename` / `etag` / `full_refresh` anti-ghosting metadata on `/api/v1/display`.
- **Full Loopback Admin Console (`internal/transport/server.go`, `internal/transport/admin_ui.go`)**: Added `GET /admin/v1/deck` and interactive admin controls for Pending Pairing Queue, Paired Device Scope Editor & Revocation, Backups & Authenticated Blob Export, Approvals & Plugins, and Service Radar Probe management.
- **CLI Telemetry & MCP Helper (`cmd/cyberdeck/main.go`)**: Wired `CPUCores` & `TopProcs` into `collectOnce`, synced `ServiceProbes` at startup and on deck updates, and added `--emit-mcp-config` outputting a zero-secret config snippet referencing `scripts/cyberdeck-mcp-bridge.sh`.

### Milestone M4 — Web Runtime, Modern UI & Strict ES5 Legacy UI (`web/*`)
- **ES5-Safe Runtime (`web/runtime/types.ts`, `web/runtime/client.ts`)**: Added shared TypeScript types, `armToken` forwarding on `sendCommand`, and strict ES5 runtime hygiene (zero ES6+ prototype/static methods).
- **Modern UI (`/app/`)**: Live feedback style & label rendering, canonical vs viewport-profile deck separation (saving never drops hidden widgets), `processes` & `sensors` widgets, expanded sparkline/gauge metrics, multi-item Approval Queue with countdown + reason, `notify` toasts, rich `agent_status` cards + steps, touchpad scroll/middle-click/sensitivity + virtual keyboard/hotkeys + clipboard sync, mirror Teleprompter Flip-H + display/FPS/quality controls + snapshot, expanded Visual Deck Editor, and `CyberdeckNative` integration.
- **Legacy ES5 UI (`/legacy/`)**: Strict ES5 + CSS-Grid-free implementations of multi-item Approval Queue, `notify` banner, rich Agent cards, Sensors/Network/Top Processes card, Touchpad + Hotkeys + Clipboard card, Mirror Flip-H + FPS/Width selector, and `CyberdeckNative.vibrate(15)`.

### Milestone M5 — Android Kiosk Shell (`clients/android/.../MainActivity.java`)
- **Multi-Packet Discovery & Safe Fingerprinting**: UDP Beacon JSON collection loop (`DatagramSocket` until timeout) + API-guarded mDNS (`Build.VERSION.SDK_INT >= 21`), clickable host list, auto-populating `fpInput` strictly from full 64-hex UDP `certFp` (never truncated 16-hex mDNS TXT `fp=`).
- **API 28+ Cleartext Guidance & Profiles**: Explicit warning in `discoveryLog` for non-loopback `http://` on Android 9+, clickable `>= 48dp` saved profile buttons, and origin-pinned `CyberdeckNative.getAppVersion()`.

---

## 3. Feature Status (All Six Post-M6 Capabilities Shipped)

All six post-M6 capabilities (`R1`–`R7` contracts and satellite federation in [`PROTOCOL.md`](PROTOCOL.md)) are **shipped on `main`** as of `v1.2.0`:

1. **[SHIPPED] WebRTC Mirroring (`internal/providers/mirror` + `POST /api/v1/mirror/webrtc/offer`)**: Pure-Go Pion WebRTC (`CGO_ENABLED=0`) DataChannel signaling behind `scope: mirror:view` (`"cyberdeck-mirror"`, `"CM"` chunk framing, zero external STUN/TURN) with MJPEG preserved for legacy WebViews and fallback networks.
2. **[SHIPPED] E-Ink Regional Partial-Refresh Hints**: Changed region bounding boxes (`dirty_rects`) emitted alongside `ETag` in `/api/v1/display` for Waveshare/ESP32 panels supporting partial LUT waveforms between `full_refresh` cycles.
3. **[SHIPPED] Interactive Deck Import/Export & Profile Templates**: 4 curated starter templates (*OBS Broadcast*, *Kubernetes Ops*, *AI Coding Fleet*, *Sim Racing Telemetry*) served at `/api/v1/templates` and applied via `merge` or confirmed `replace`.
4. **[SHIPPED — `v1.2.0` Phase 6] Satellite Edge Node Federation (`cmd/cyberdeck-satellite`)**: Paired Raspberry Pi / ARM SBC satellites advertise local sysfs/button/encoder reports and trigger macros bidirectionally over the paired WebSocket/TLS channel (with `/api/v1/poll` fallback and live modern/legacy UI strips).
5. **[SHIPPED] Signed Plugin Manifest Verification**: Ed25519 signature verification (`cyberdeck-plugin-manifest-v1`) on out-of-process `/plugin/v1/register` manifests against `<stateDir>/trusted_plugin_keys.json` before permitting `macros:exec` registration.
6. **[SHIPPED] Per-Client Audio Routing Profiles**: Named master/per-app volume snapshots (`Focus`, `Call`, `Stream`, custom) persisted atomically on `Deck.audioProfiles` and callable as one-tap `MacroStep` presets.

---

## 4. Out-of-Scope / Invariant-Conflicting Ideas (Do Not Implement)

The following patterns appear in comparable projects but **must not** be implemented in Cyberdeck because they directly violate [`AGENTS.md`](../AGENTS.md):

| Rejected Idea / Pattern | Comparable Source | Violated Invariant (`AGENTS.md`) & Rationale |
| :--- | :--- | :--- |
| **Cloud relay servers, hosted accounts, or SaaS telemetry sync** | TRMNL Cloud, Touch Portal Cloud, Netdata Cloud | **Local-First & Zero Cloud:** Cyberdeck must operate 100% offline/LAN/Tailscale with zero external runtime network calls or accounts. |
| **Electron, Tauri, or embedded Python/Node desktop runtime** | Macro Deck, StreamController, Glances, InkyPi | **Rule 1 (`CGO_ENABLED=0` Pure-Go Single Binary):** Cross-compiles cleanly as a single static binary for 6 desktop + 2 satellite targets with zero runtime interpreters or webview desktop shells. |
| **Kernel-mode hardware sensor or virtual-display drivers** (e.g., unsigned/vulnerable ring-0 driver loaders, EVDI kernel modules) | Legacy AIDA64/HWiNFO ring-0 access, Deskreen/virtual display kernel drivers | **Rule 3 (Zero Prohibited Kernel Drivers):** Never bundle, download, reference, or load ring-0 sensor drivers. Windows deep sensors use an explicit opt-in read-only HTTP bridge (`--sensor-bridge-url`). |
| **Alternative Go WebSocket libraries outside `coder/websocket`** | Legacy Go WebSocket daemons | **Rule 2:** Must use `github.com/coder/websocket` exclusively, with idle read deadline strictly `ping_interval + pong_timeout`. |
| **Unauthenticated WebSocket/WebRTC signaling or implicit `adb reverse` trust** | `view-dock`, basic local dashboards | **Rules 4 & 5 (Dual-Listener Boundary & Mandatory Pairing):** Public listener (`0.0.0.0:9443`) never exposes `/admin/*` or `/mcp`; `adb reverse` receives zero implicit trust; non-owner devices default strictly to `hud:view + telemetry:read`. |
| **Automatic `ops:admin` / `terminal:pty` grants or single-tap shell macros without interlock** | Convenience remote-shell tools | **Rule 5 (`LOCKED -> ARMED` Interlock):** High-risk operations require explicit scope grant AND single-use `X-Cyberdeck-Arm-Token`. |
| **CSS Grid, `aspect-ratio`, `backdrop-filter`, gradients, or ES6+ syntax in legacy UI** | Modern-only web dashboards | **Rules 7 & 9 (Strict ES5 Gate & Industrial Monochrome UI):** `web/legacy/` must pass `tsc --noEmit`, Babel `es5` (`sourceType: script`), `es-check es5`, and zero Grid/`aspect-ratio`/`backdrop-filter` to run on Android 4.4 (Chromium 30) and iOS 9–12. |
| **Executable packers on Windows binaries or external font CDNs** | Compressed Windows releases, Google Fonts dashboards | **Rule 8 & Offline Brand Policy:** Never pack Windows binaries (preserves PE `VSVersionInfo` and avoids AV false positives); embed all `5x7` dot-matrix typography offline. |
