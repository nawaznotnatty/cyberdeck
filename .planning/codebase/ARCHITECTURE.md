---
last_mapped_commit: 25e12401ed921c97f24f89cb7b6bd55c69ad8476
last_mapped_at: 2026-12-22
---
<!-- refreshed: 2026-12-22 -->
# Architecture

**Analysis Date:** 2026-12-22

## System Overview

```text
┌───────────────────────────────────────────────────────────────────────────┐
│                          Clients & External Actors                        │
├──────────────────┬──────────────────┬──────────────────┬──────────────────┤
│ Modern Web /app/ │ Legacy /legacy/  │  Android Kiosk   │ AI Agents / EInk │
│  `web/modern/`   │  `web/legacy/`   │`clients/android/`│  TRMNL / CLI     │
└────────┬─────────┴────────┬─────────┴────────┬─────────┴────────┬─────────┘
         │ HTTPS/WS/SSE/XHR │ HTTP(opt-in)/ES5 │ WebView+TOFU Pin │ MCP/PNG/JSON
         ▼                  ▼                  ▼                  ▼
┌───────────────────────────────────────────────────────────────────────────┐
│                Dual-Listener Transport Layer (`internal/transport/`)      │
├────────────────────────────────────────┬──────────────────────────────────┤
│ Loopback Admin (`127.0.0.1:9444`)      │ Public Listener (`0.0.0.0:9443`) │
│ • `X-Cyberdeck-Launch-Secret` (0600)   │ • TLS 1.2+ ECDSA P-256 / opt-in  │
│ • `/admin/v1/*`, `/admin/v1/onboard*`  │ • `/api/v1/*`, `/ws`, `/events`, │
│ • `/mcp` (`internal/mcp/server.go`)    │   `/poll`, `/mirror/*`, `/pty/ws`│
│ • `/plugin/v1/*` (`internal/plugins/`) │ • `/api/v1/render/frame.png`     │
│                                        │ • 404 on `/admin/*` and `/mcp*`  │
└────────────────────────────────────────┴──────────┬───────────────────────┘
                                                    │ Callback Hooks (`On*`)
                                                    ▼
┌───────────────────────────────────────────────────────────────────────────┐
│          Reactive Application Core (`internal/app/` + `internal/domain/`) │
│  `Engine`, `ExprCache`, triggers, feedbacks, approvals, tally, focus,     │
│  window auto-router, integration syncer, 33 widget types, 9 scopes        │
└────────┬───────────────────────────┬──────────────────────────┬───────────┘
         │                           │                          │
         ▼                           ▼                          ▼
┌──────────────────────┐ ┌──────────────────────┐ ┌────────────────────────┐
│ Infra (`internal/    │ │ Integrations (`inter-│ │ OS Providers (`inter-  │
│ infra/`)             │ │ nal/integrations/`)  │ │ nal/providers/`)       │
│ • `store/` JSON+WAL  │ │ • `obs/` WS v5       │ │ • telemetry, audio,    │
│ • `security/` TOFU   │ │ • `mqtt/` v3.1.1 LAN │ │   media, input, mirror │
│ • `fsutil/` sandbox  │ │                      │ │   (MJPEG+WebRTC), pty, │
│ • `discovery/` mDNS  │ │                      │ │   window, feeds, tray, │
│ • `hooks/` agents    │ │                      │ │   calendar, network,   │
│                      │ │                      │ │   streamdeck, demo     │
└──────────────────────┘ └──────────────────────┘ └────────────────────────┘
```

A separate companion binary (`cmd/cyberdeck-satellite/main.go` + `internal/satellite/`) acts as an edge node client pairing over TLS with TOFU certificate pinning, streaming events via `coder/websocket` with HTTP polling fallback, reading Linux sysfs battery/thermal stats, and optionally running a local UDP DNS sinkhole or `/dev/input/eventX` button watcher.

## Component Responsibilities

| Component | Responsibility | File |
| :--- | :--- | :--- |
| Host Composition Root & CLI | Parses flags and subcommands (`install-hooks`, `hook-event`, `status`, `tui`, `watch`), enforces root refusal, initializes logger/store/escrow/identity/providers/integrations/MCP/plugins/Stream Deck, wires `transport.Server` callbacks, runs background loops | `cmd/cyberdeck/main.go` |
| Satellite Daemon & CLI | Standalone ARM/edge client binary with TOFU pairing, sysfs telemetry loop, optional hardware probe (`--satellite-hardware`), optional UDP DNS sinkhole, optional evdev watcher | `cmd/cyberdeck-satellite/main.go` |
| Pure Domain Model | Zero-dependency types, validation, 9 canonical `Scope` constants, 33 canonical `MultiSpanWidget` types, `Deck.ProjectProfile`, `ThemePack`, LAN/CalDAV/OBS/Fleet URL validators, starter templates | `internal/domain/models.go`, `internal/domain/models_ext.go`, `internal/domain/templates.go`, `internal/domain/theme.go` |
| Provider Contracts | Interface definitions (`TelemetryProvider`, `AudioProvider`, `AudioPeakProvider`, `MediaProvider`, `InputProvider`, `MirrorProvider`, `PTYProvider`, `WindowProvider`, `FeedsProvider`, `FeedCacheReader`, `ServiceProbeSetter`, `Tray`) and `Bundle` | `internal/providers/interfaces.go` |
| Reactive Engine | Owns authoritative runtime state (`telemetry`, `activeWindow`, `hostState`, `agentTiles`, `exprVars`, `feedbacks`, `approvals`, `glyphs`, `beacons`, `tally`, `focus`, `audioPeak`, `obsState`, `mqttState`, `nextMeeting`) and background samplers | `internal/app/engine.go`, `internal/app/engine_commands.go`, `internal/app/engine_agent.go`, `internal/app/engine_ext.go`, `internal/app/engine_focus.go`, `internal/app/engine_integrations.go` |
| Expression Runtime & Cache | Cycle-guarded expression evaluator with rate limiter (`ExprRateLimiter`) and bounded 512-entry SHA-256 compiled token cache (`ExprCache`) | `internal/app/expr.go`, `internal/app/expr_cache.go`, `internal/app/feedback.go` |
| Dual-Listener HTTP Server | Isolates Loopback Admin (`127.0.0.1`) and Public TLS/HTTP listeners, applies CSP/security headers, delegates business operations via `On*` function fields | `internal/transport/server.go`, `internal/transport/routes_admin.go`, `internal/transport/routes_admin_ext.go`, `internal/transport/routes_public.go`, `internal/transport/routes_public_ext.go` |
| Realtime Hub & Streams | Fan-out event broker (`Hub`) with bounded ring history (256), scope-filtered `PollSince`, `coder/websocket` handler (`idleDeadline = ping_interval + pong_timeout`), SSE handler, HTTP command endpoint | `internal/transport/hub.go`, `internal/transport/stream_handlers.go` |
| Auth, Pairing & Interlock | Request authentication (opaque device token hash or HMAC legacy token), scope middleware, single-use `LOCKED -> ARMED` token consumption, QR/PIN rate-limited pairing | `internal/transport/auth_middleware.go`, `internal/infra/security/auth.go`, `internal/infra/security/pairing.go` |
| E-Ink Renderer & TRMNL OTA | Pure-Go 6-color paletted PNG renderer (`hud`, `focus`, `agent`, `radar`), bounded multi-slot cache, dirty-rect tracking, `ETag`/`304`, TRMNL `/api/v1/display` metadata, local OTA firmware store | `internal/transport/eink.go`, `internal/transport/eink_ext.go`, `internal/transport/eink_service.go`, `internal/transport/firmware.go` |
| Static Asset Router & ES5 Gate | Embeds `internal/transport/static/` via `//go:embed all:static`, routes `/` by User-Agent to `/app/` or `/legacy/`, Go-native regex-aware ES5 validator (`CheckES5`) | `internal/transport/static.go`, `internal/transport/es5gate.go` |
| Fleet Proxy & Onboarding | TOFU-pinned peer host proxy (`/api/v1/fleet/*`) using escrowed credentials; single-use loopback bootstrap onboarding wizard (`/admin/v1/onboard*`) | `internal/transport/fleet_proxy.go`, `internal/transport/onboarding.go` |
| File Drop, PTY, Deck Card & QR Share | Sandboxed LAN file upload/download, WebSocket-to-PTY bridge behind `terminal:pty` + `ARMED`, SVG/PNG deck card export, ephemeral LAN QR share tokens, idempotency cache | `internal/transport/filedrop_handler.go`, `internal/transport/pty_handler.go`, `internal/transport/deck_card.go`, `internal/transport/share_qr.go`, `internal/transport/idempotency.go` |
| MCP Server | Loopback-only JSON-RPC 2.0 server (`POST /mcp`, protocol `2025-03-26`) exposing 13 policy-gated tools to AI coding agents | `internal/mcp/server.go` |
| Plugin Host | Versioned `/plugin/v1/*` manager with per-plugin worker goroutines, bounded FIFO `PLUGIN_QUEUES` (64), Ed25519 manifest signature verification, `--safe` bypass | `internal/plugins/host.go`, `internal/plugins/signing.go` |
| Persistence & Escrow | Atomic JSON persistence (`deck.json`, `devices.json`, `notes.json`) with rolling backups, AES-256-GCM recovery-key secret escrow (`secrets.enc.json`), pure-Go SQLite WAL (`metrics.db`) for telemetry and daily agent token/USD budgets | `internal/infra/store/store.go`, `internal/infra/store/store_ext.go`, `internal/infra/store/crypto_escrow.go`, `internal/infra/store/metrics.go`, `internal/infra/store/metrics_agent.go` |
| Security Redaction & Audit Ring | Structured `slog` redactor (`RedactingHandler`), fan-out `TeeHandler`, bounded circular `LogRing` (500 entries) serving `/admin/v1/logs` and `/api/v1/ops/logs` | `internal/infra/security/redactor.go`, `internal/infra/security/logring.go` |
| Filesystem Sandbox | Crash-safe `WriteFileAtomic` (`CreateTemp` -> `Chmod` -> `Sync` -> `Close` -> `Rename` -> dir `Sync`), `SanitizeName`, symlink-escape-safe `SandboxDir` | `internal/infra/fsutil/fsutil.go` |
| Discovery & Agent Hooks | LAN/Tailscale interface sorting/dedup, mDNS + UDP beacon (`9445`) advertiser, QR PNG/terminal renderer, zero-secret hook installer for Claude/Codex/Gemini | `internal/infra/discovery/netif.go`, `internal/infra/discovery/mdns.go`, `internal/infra/discovery/qr.go`, `internal/infra/hooks/installer.go` |
| External Integrations | Pure-Go OBS WebSocket v5 client (uses `coder/websocket`) and LAN-only MQTT v3.1.1 TCP client enforcing RFC1918/Tailscale/ULA rules | `internal/integrations/obs/client.go`, `internal/integrations/mqtt/client.go` |
| Shared Web Runtime | Framework-free TypeScript client (`CyberdeckClient` 3-tier `ws -> sse -> xhr` negotiator), Canvas 2D dot-matrix renderer, 5-theme palette helper, formatting, canonical types & sanitizers | `web/runtime/client.ts`, `web/runtime/dotmatrix.ts`, `web/runtime/theme.ts`, `web/runtime/format.ts`, `web/runtime/types.ts` |
| Modern Web Dashboard (`/app/`) | ES2020+ pure-TS Bento UI with `AppStore`, modular `TileRenderer` registry (16 renderer modules covering 33 widget types), visual deck editor, theme studio, command palette, split-pane PTY, fleet switcher, ops panel, ambient/AOD clock | `web/modern/app.ts`, `web/modern/store.ts`, `web/modern/transport.ts`, `web/modern/tiles/registry.ts` |
| Legacy Web Dashboard (`/legacy/`) | Strict ES5 table/`-webkit-flex` parity UI for Android 4.4 (Chromium 30) and iOS 9–12 Safari, Babel-transpiled (`sourceType: "script"`) and validated by `es-check es5` + CSS gate | `web/legacy/legacy.ts`, `web/legacy/legacy_ext.ts`, `web/legacy/styles.css`, `web/legacy/index.html` |
| Android Kiosk APK | Pure Android Framework Java (`minSdk 19`, `targetSdk 35`, zero AndroidX) with NSD + UDP beacon discovery, 64-hex cert pinning, `IMMERSIVE_STICKY` WebView, escape hatches, origin-pinned `window.CyberdeckNative` bridge | `clients/android/src/io/cyberdeck/kiosk/MainActivity.java`, `OriginPin.java`, `DiscoveredHost.java`, `KioskGesture.java`, `ProfileList.java` |

## Pattern Overview

**Overall:** Single-binary hexagonal/layered Go backend with dual-listener security isolation, callback-inverted transport wiring, and a framework-free dual-tier TypeScript frontend (plus pure-Go E-Ink PNG and zero-AndroidX Android Kiosk surfaces).

**Key Characteristics:**
- **Zero-dependency domain core:** `internal/domain` and `internal/providers` import only the Go standard library (zero internal or OS imports).
- **Inversion via callbacks in transport:** `internal/transport` never imports `internal/app`; instead `transport.Server` exposes `On*` handler hooks wired by `cmd/cyberdeck/main.go`.
- **Single-source pure-Go OS matrix:** Platform-specific provider implementations live behind `//go:build linux`, `darwin`, `windows`, and `unix` tags inside `internal/providers/*/` and `cmd/cyberdeck*/`, compiling cleanly with `CGO_ENABLED=0` across 6 desktop targets plus 2 ARM Linux satellite targets.
- **Zero-framework web parity:** Both `/app/` (ES2020+) and `/legacy/` (strict ES5) share `web/runtime/` TypeScript modules and native Canvas 2D / DOM APIs with no React/Vue/Svelte or external CDNs.
- **Embedded static distribution:** `npm --prefix web run build` outputs to `web/dist/` and syncs `internal/transport/static/{app,legacy}/`, which Go compiles into the binary via `//go:embed all:static` (`internal/transport/static.go:11`).

## Layers

**Domain Layer (`internal/domain/`):**
- Purpose: Defines canonical data contracts, validation invariants, URL/LAN security policies, responsive profile projection, theme pack validation, and starter templates.
- Location: `internal/domain/`
- Contains: `Deck`, `Page`, `PageFolder`, `MultiSpanWidget` (33 valid types in `knownWidgetTypes`), `Scope` (9 scopes), `MacroDef`, `TriggerCollection`, `Feedback`, `AgentTileStatus`, `ApprovalPrompt`, `TelemetrySnapshot`, `GlyphAnimation`, `BeaconStatus`, `TallyState`, `FocusState`, `DailyAgentBudget`, `FleetHostRef`, `ThemePack`, `StarterTemplate`.
- Depends on: Go standard library only.
- Used by: `internal/app`, `internal/transport`, `internal/infra/security`, `internal/infra/store`, `internal/integrations/{obs,mqtt}`, `internal/mcp`, `internal/providers/{calendar,network,streamdeck}`, `cmd/cyberdeck`.

**Provider Ports Layer (`internal/providers/`):**
- Purpose: Declares small OS-agnostic interfaces and DTOs (`Bundle`, `CapabilityInfo`, `AudioPeakProvider`, `FeedCacheReader`, `ServiceProbeSetter`).
- Location: `internal/providers/interfaces.go`
- Contains: Interfaces only (no OS calls).
- Depends on: Go standard library only.
- Used by: `internal/app`, `internal/transport`, `internal/providers/*`, `cmd/cyberdeck`.

**Provider Implementations Layer (`internal/providers/*/`):**
- Purpose: Pure-Go OS adapters implementing `providers.Bundle` plus auxiliary hardware/local capabilities.
- Location: `internal/providers/{audio,calendar,demo,feeds,input,media,mirror,network,pty,streamdeck,telemetry,tray,window}/`
- Contains: Build-tagged OS backends (e.g., PulseAudio/PipeWire via `jfreymuth/pulse`, D-Bus via `godbus/dbus/v5`, Windows COM/WCA via `go-ole`/`go-wca`, `gopsutil/v4`, `creack/pty`, `conpty`, `gogpu/systray`, `pion/webrtc/v4`), synthetic `--demo` provider, `ring0_guard.go`, `.ics`/CalDAV parser, read-only `git_status` (`GIT_OPTIONAL_LOCKS=0`), Service Radar HTTP/TCP prober, UDP Wake-on-LAN, Stream Deck HID + Marketplace archive importer.
- Depends on: `internal/providers`, selectively `internal/domain`, `internal/infra/fsutil`, `internal/infra/discovery`.
- Used by: `cmd/cyberdeck`, `internal/app`, `internal/transport`.

**Infrastructure Layer (`internal/infra/`):**
- Purpose: Cross-cutting persistence, cryptography, filesystem sandboxing, discovery, log redaction, and agent hook installation.
- Location: `internal/infra/{fsutil,discovery,hooks,security,store}/`
- Contains: Atomic file writer & symlink-safe sandbox (`fsutil`), LAN/Tailscale IP sorting & mDNS/UDP beacon/QR (`discovery`), Claude/Codex/Gemini hook installer (`hooks`), Ed25519 HostID + ECDSA P-256 TLS cert generation + HMAC signer + pairing/arm managers + log redactor & ring buffer (`security`), atomic JSON store + AES-256-GCM secret escrow + SQLite WAL metric/agent-usage store (`store`).
- Depends on: `internal/domain` and `internal/infra/fsutil` (with `store` also importing `security`).
- Used by: `cmd/cyberdeck`, `cmd/cyberdeck-satellite`, `internal/app`, `internal/transport`, `internal/mcp`.

**Integrations Layer (`internal/integrations/`):**
- Purpose: Optional external studio/home automation clients.
- Location: `internal/integrations/obs/` (OBS WebSocket v5 via `coder/websocket`), `internal/integrations/mqtt/` (custom pure-Go MQTT v3.1.1 TCP client with LAN-only validation).
- Depends on: `internal/domain`.
- Used by: `internal/app/engine_integrations.go`.

**Application / Engine Layer (`internal/app/`):**
- Purpose: Authoritative reactive state coordinator, command dispatcher, expression/feedback evaluator, trigger runner, approval waiter registry, Pomodoro/calendar loop, audio peak sampler, active-window auto-router, and OBS/MQTT reconciler.
- Location: `internal/app/`
- Contains: `Engine`, `CollectorTracker`, `ExprRateLimiter`, `ExprCache`, `FeedbackResult`, `GlyphPreset`, `OBSStateSnapshot`, `MQTTStateSnapshot`, `FleetHostView`.
- Depends on: `internal/domain`, `internal/infra/{security,store}`, `internal/integrations/{mqtt,obs}`, `internal/providers`, `internal/providers/{calendar,feeds,network}`, `internal/transport` (for `Hub`, `Envelope`, `DeviceContext`, `CommandRequest`, `DoctorReport`).
- Used by: `internal/mcp`, `cmd/cyberdeck`.

**Transport Layer (`internal/transport/`):**
- Purpose: Dual-listener HTTP/TLS/WS/SSE/Poll runtime, auth/scope/ARM middleware, E-Ink PNG renderer, TRMNL OTA firmware store, static asset router, ES5 validator, onboarding wizard, fleet proxy, file drop, PTY WebSocket bridge.
- Location: `internal/transport/`
- Contains: `Server`, `Hub`, `Envelope`, `EInkService`, `FirmwareStore`, `OnboardingManager`, `FileDropHandler`, `CheckES5`, `idempotencyStore`, `shareStore`, embedded `static/`.
- Depends on: `internal/domain`, `internal/infra/{discovery,fsutil,hooks,security,store}`, `internal/plugins`, `internal/providers`, `internal/providers/{feeds,mirror,network,streamdeck}`. Does **not** import `internal/app`.
- Used by: `cmd/cyberdeck`, `internal/app` (types + `Hub`).

**Control Plane Extensions (`internal/mcp/`, `internal/plugins/`):**
- Purpose: Loopback-only JSON-RPC 2.0 MCP server (`13` tools) and versioned `/plugin/v1/*` plugin host with Ed25519 manifest signing and `--safe` bypass.
- Location: `internal/mcp/server.go`, `internal/plugins/{host,signing}.go`
- Depends on: `mcp` -> `app`, `domain`, `infra/store`; `plugins` -> `infra/fsutil`.
- Used by: `cmd/cyberdeck` (mounted exclusively on `adminMux` via `Server.MountPluginAndMCP` in `internal/transport/server.go:301`).

**Edge Satellite Client (`internal/satellite/`):**
- Purpose: Reusable identity, TLS-pinning HTTP/WS/poll client, privilege check, and SBC hardware probe for `cmd/cyberdeck-satellite`.
- Location: `internal/satellite/{client,hardware,identity}.go`
- Depends on: `internal/infra/fsutil`, `github.com/coder/websocket`.
- Used by: `cmd/cyberdeck-satellite`.

**Frontend Layers (`web/runtime/`, `web/modern/`, `web/legacy/`):**
- Purpose: Shared runtime client/renderer/types consumed by modern ES2020+ `/app/` and strict ES5 `/legacy/`.
- Location: `web/runtime/`, `web/modern/` (`tiles/` has 16 tile renderer modules + `context.ts` + `registry.ts`), `web/legacy/`.
- Depends on: Zero runtime packages; native browser APIs only.

**Android Kiosk Layer (`clients/android/`):**
- Purpose: Standalone Java `Activity` wrapper providing LAN/NSD/UDP discovery, TOFU pinning, sticky kiosk mode, and origin-pinned native bridge (`window.CyberdeckNative`).
- Location: `clients/android/src/io/cyberdeck/kiosk/`.
- Depends on: Android SDK Framework APIs only (zero AndroidX, zero Maven dependencies).

## Data Flow

### Primary Request Path (Authenticated Control Command)

1. Client calls `POST /api/v1/command` (`internal/transport/routes_public.go:133`) or sends a JSON frame over `GET /api/v1/ws` (`internal/transport/stream_handlers.go:18`).
2. `requireAuth` / `requireScopeQuery` middleware (`internal/transport/auth_middleware.go:225`) resolves bearer/cookie/query token via `authenticateRequest` (`internal/transport/auth_middleware.go:171`) — checking constant-time opaque credential hashes in `store.Store` first, then HMAC-signed legacy tokens cross-checked against live revocation/scopes.
3. Handler decodes `CommandRequest` (64 KiB body/read limit), attaches `X-Cyberdeck-Arm-Token` if present, and invokes `s.OnCommand` (`internal/transport/stream_handlers.go:126` or `:214`), which `cmd/cyberdeck/main.go:294` binds to `engine.HandleCommand`.
4. `Engine.HandleCommand` (`internal/app/engine_commands.go:467`) enforces action-specific `domain.Scope`, consumes single-use `LOCKED -> ARMED` tokens via `onArmVerify` (`srv.ConsumeArmToken` wired at `cmd/cyberdeck/main.go:295`), checks macro depth/cycle guards (max depth 4, max 16 steps, 10s budget), and dispatches to the relevant OS provider, integration client (`obs`/`mqtt`), `store.Store`, or `Engine` state mutator.
5. State mutations publish `transport.Envelope` events to `transport.Hub.Publish` (`internal/transport/hub.go:164`) tagged with a `requiredScope`; `Hub` appends to its 256-slot history ring, fans out non-blockingly to matching WS/SSE `ClientSession.send` channels (64 buffer), and closes/replaces `notifyCh` to wake long-polling `/api/v1/poll` callers.
6. Command response returns as HTTP JSON or WS `cmd.ack` / `error` envelope.

### Telemetry Collection, Expression Evaluation & Fan-Out

1. `cmd/cyberdeck/main.go:546` calls `collectOnce()` immediately on startup, then loops adaptively (`2s` when active/connected, `10s` when paused or zero connected hub clients and CPU tracker inactive, `cmd/cyberdeck/main.go:591-609`).
2. `bundle.Telemetry.Collect` gathers host metrics (or synthetic data under `--demo`).
3. `Engine.UpdateTelemetry` (`internal/app/engine.go:215`) stores the snapshot, appends to SQLite WAL + 300-slot ring buffer via `metrics.Record`, invokes `RecomputeCachedState()` (`internal/app/engine.go:275`) which evaluates global expressions and widget feedbacks strictly from `ExprCache` (512-entry SHA-256 compiled token cache), publishes `telemetry.snapshot` with `domain.ScopeTelemetryRead`, and fires `on_metric_threshold` triggers.
4. Connected `/app/` and `/legacy/` clients receive the envelope via `CyberdeckClient`, push bounded points (`MAX_CHART_POINTS`), and incrementally patch DOM/Canvas nodes (`patchTileNode` in `web/modern/tiles/registry.ts:191`).

### Dual-Listener Pairing, Scope Enforcement & Admin Isolation

1. `transport.Server.Start` (`internal/transport/server.go:479`) rejects any non-loopback `AdminAddr`, binds `adminLn` and `pubLn` separately, wraps `adminMux` with `securityHeaders(adminCSP, s.onboarding.Middleware(s.secret.Middleware)(s.adminMux))`, and wraps `publicMux` with `securityHeaders(publicCSP, s.publicMux)` plus TLS 1.2+ (unless `--allow-legacy-http`).
2. `publicMux` explicitly returns `404` on `/admin/`, `/mcp`, and `/mcp/` (`internal/transport/routes_public.go:46-54`).
3. Loopback operator opens pairing via `POST /admin/v1/pairing/open` (`internal/transport/routes_admin.go:42`), generating a 6-digit PIN + QR token payload (`discovery.EncodePairQRJSON` with LAN/Tailscale IPs only).
4. Client posts `POST /api/v1/pair/request` (`internal/transport/auth_middleware.go:19`). QR auto-approve never grants high-risk scopes (`input:*`, `terminal:pty`, `ops:admin`); first paired device defaults to `DefaultOwnerSafeScopes()`, subsequent devices strictly default to `DefaultNonOwnerScopes()` (`hud:view`, `telemetry:read`). PIN pairing waits in the pending queue for explicit loopback admin approval.

### AI Coding Agent Hooks -> MCP -> Approval Queue / Budget

1. `cyberdeck install-hooks` (`cmd/cyberdeck/install_hooks.go:20`, backed by `internal/infra/hooks/installer.go`) registers zero-secret hooks for `claude`, `codex`, or `gemini` invoking `cyberdeck hook-event` (or connects agents via `./scripts/cyberdeck-mcp-bridge.sh` to `http://127.0.0.1:9444/mcp`).
2. `mcp.Server.handleRPC` (`internal/mcp/server.go:85`) validates JSON-RPC 2.0 requests behind the Loopback Admin secret middleware and dispatches one of 13 tools (`cyberdeck_set_tile_status`, `cyberdeck_report_step`, `cyberdeck_list_tiles`, `cyberdeck_clear_tile`, `cyberdeck_send_notification`, `cyberdeck_request_approval`, `cyberdeck_get_telemetry`, `cyberdeck_list_pages`, `cyberdeck_trigger_action`, `cyberdeck_set_glyph`, `cyberdeck_set_beacon`, `cyberdeck_get_budget`, `cyberdeck_set_focus`).
3. Tool calls mutate `Engine` state (updating `agentTiles`, 5-step milestone rings, SQLite `agent_usage` daily budgets, beacons, glyphs, focus mode, or blocking on `approvalWaiter.done` until a paired device responds or times out) and fan out envelopes to connected decks.

### Pure-Go E-Ink Rendering & TRMNL Display OTA

1. E-Ink hardware or browser calls `GET /api/v1/render/frame.png` or `GET /api/v1/display` (`internal/transport/routes_public.go:221-263`), authorized via `requireHUDOrDisplayToken` (constant-time SHA-256 hash comparison against `display.hash` or `hud:view` session).
2. `cmd/cyberdeck/main.go:423-509` builds `transport.EInkOptions` from live `Engine` telemetry, agent tiles, approvals, Service Radar cache, media metadata, calendar/meeting state, tally, active glyph/beacon, daily budget, and split-flap rows.
3. `EInkService` (`internal/transport/eink_service.go`) checks its bounded 8-slot render cache and per-layout dirty-rect state, renders a 6-color paletted PNG (`<= 90 KB`) via Go stdlib `image/png`, and handles `ETag` / `If-None-Match` -> `304 Not Modified`. `/api/v1/display` attaches `refresh_rate`, `full_refresh` anti-ghosting hints, and optional local OTA metadata from `FirmwareStore`.

### Three-Tier Client Transport Negotiation

1. `CyberdeckClient` (`web/runtime/client.ts:32`) opens WebSocket (`/api/v1/ws`), falls back on error/close to SSE (`/api/v1/events`), and falls back on unsupported/broken streams to long-poll XHR (`/api/v1/poll?since=<seq>&timeout=...`) using single-shot fallback guards and cancellable jittered backoff timers.
2. All three tiers exchange identical `Envelope { type, id?, ts, seq?, payload? }` JSON frames (`internal/transport/hub.go:15`).

**State Management:**
- **Authoritative persistent state:** JSON files in `configDir` (`deck.json`, `devices.json`, `notes.json`, rolling `backups/`) managed by `store.Store` (`internal/infra/store/store.go`), secrets encrypted with AES-256-GCM in `secrets.enc.json` (`recovery.key`), time-series & agent token/USD burn in SQLite WAL `metrics.db` (`store.MetricStore`).
- **Ephemeral host state:** `app.Engine` in-memory snapshot protected by `sync.RWMutex` (`bgMu` for background loop lifecycle); `transport.Server` holds pairing window, single-use `ArmManager` tokens (30s TTL), idempotency cache, onboarding bootstrap/session tokens, and ephemeral share tokens.
- **Browser client state:** `web/modern/store.ts` (`AppStore`) holds `canonicalDeck` (unprojected, edited in Visual Editor), projected page deck, live telemetry ring buffers, agent tiles, approvals, audio/OBS/MQTT/focus/calendar/fleet snapshots; `localStorage` stores device token, theme (`cyberdeck_theme`), and theme pack (`cyberdeck_theme_pack`).

## Key Abstractions

**`domain.Deck` / `MultiSpanWidget` / `Scope`:**
- Purpose: Authoritative deck layout schema, 33 canonical widget types, and 9 least-privilege capability scopes (`hud:view`, `telemetry:read`, `macros:exec`, `audio:write`, `input:pointer`, `input:keyboard`, `mirror:view`, `terminal:pty`, `ops:admin`).
- Examples: `internal/domain/models.go`, `internal/domain/models_ext.go`, `web/runtime/types.ts`
- Pattern: Shared schema mirrored in Go and TypeScript with server-side `Deck.Validate()` + `Deck.ProjectProfile()` and client-side `sanitizeWidget()`.

**`providers.Bundle` + Optional Capability Interfaces:**
- Purpose: Decouples `Engine` and `cmd/cyberdeck` from OS-specific APIs while enabling graceful degradation (`--doctor` reports per-provider `CapabilityInfo`).
- Examples: `internal/providers/interfaces.go`, `internal/providers/demo/demo.go`, `internal/providers/audio/peak_linux.go`
- Pattern: Ports & Adapters + optional interface type assertions (`AudioPeakProvider`, `FeedCacheReader`, `ServiceProbeSetter`, `io.Closer`).

**`transport.Server` + `Hub` + `Envelope`:**
- Purpose: Dual-listener HTTP/WS/SSE/Poll server isolated from `app.Engine` via callback fields and multiplexed pub/sub event bus.
- Examples: `internal/transport/server.go`, `internal/transport/hub.go`, `internal/transport/stream_handlers.go`
- Pattern: Callback-injected boundary server + bounded fan-out pub/sub with monotonic sequence numbers.

**`app.Engine` + `ExprCache`:**
- Purpose: Central reactive state machine evaluating cached expressions/feedbacks, executing bounded triggers/macros, tracking collector demand (`CollectorTracker`), and coordinating blocking MCP approvals.
- Examples: `internal/app/engine.go`, `internal/app/engine_commands.go`, `internal/app/expr.go`, `internal/app/expr_cache.go`
- Pattern: Lock-guarded single authoritative coordinator with immutable compiled token slices cached by SHA-256.

**`fsutil.SandboxDir` & `WriteFileAtomic`:**
- Purpose: Prevents torn writes, dotfile access, path traversal (`..`), and symlink escapes across backups, file drops, icon packs, firmware, and credentials.
- Examples: `internal/infra/fsutil/fsutil.go`, `internal/transport/filedrop_handler.go`, `internal/infra/store/store.go`
- Pattern: Validate -> canonicalize (`EvalSymlinks`) -> `CreateTemp` -> `Chmod` -> `Sync` -> `Close` -> `Rename` -> dir `Sync`.

**`security.Identity`, `ArmManager`, `PairManager`, `RedactingHandler`, `LogRing`:**
- Purpose: Ed25519 TOFU `HostID` paired with ECDSA P-256 self-signed TLS cert (for browser/legacy WebView compatibility), rate-limited pairing windows, single-use 30s `ARMED` interlock tokens, structured log scrubbing, and in-memory audit ring.
- Examples: `internal/infra/security/auth.go`, `internal/infra/security/pairing.go`, `internal/infra/security/redactor.go`, `internal/infra/security/logring.go`
- Pattern: Defense-in-depth middleware + constant-time hash comparisons.

**`TileRenderer` Registry (`web/modern/tiles/`):**
- Purpose: Modular build + incremental DOM `patch()` lifecycle for all 33 widget types without tearing down interactive controls or Canvas animations.
- Examples: `web/modern/tiles/context.ts`, `web/modern/tiles/registry.ts`, `web/modern/tiles/action-tile.ts`, `web/modern/tiles/telemetry-tiles.ts`
- Pattern: Strategy / plugin registry keyed by `WidgetType`.

**`OriginPin` + `MainActivity` (`clients/android/`):**
- Purpose: Enforces exact scheme/host/port origin matching before allowing calls into `@JavascriptInterface window.CyberdeckNative`, plus 64-hex leaf cert SHA-256 TOFU pinning.
- Examples: `clients/android/src/io/cyberdeck/kiosk/OriginPin.java`, `clients/android/src/io/cyberdeck/kiosk/MainActivity.java`
- Pattern: Pure-SDK wrapper with origin-gated bridge.

## Entry Points

**Host Daemon & CLI (`cmd/cyberdeck/main.go`):**
- Location: `cmd/cyberdeck/main.go:82` (`main`), `:100` (`runDaemonMain`)
- Triggers: Direct binary invocation, flags (`--headless`, `--demo`, `--safe`, `--doctor`, `--list-plugins`, `--version`, `--allow-legacy-http`, `--allow-root`, `--open-onboarding`, `--emit-mcp-config`, `--sensor-bridge-url`, `--bind-admin`, `--bind-public`, `--config`), or subcommands (`install-hooks`, `hook-event`, `status`, `tui`, `watch`).
- Responsibilities: Privilege check, provider wiring, store/escrow/identity bootstrap, listener startup, signal-driven graceful shutdown.

**Edge Satellite Binary (`cmd/cyberdeck-satellite/main.go`):**
- Location: `cmd/cyberdeck-satellite/main.go:507` (`main`), `:367` (`run`)
- Triggers: Direct invocation on ARM Linux SBCs/edge nodes (`--host`, `--pin`, `--pair-token`, `--token`, `--host-fp`, `--tier`, `--satellite-hardware`, `--dns-listen`, `--input-dev`, `--doctor`).
- Responsibilities: Standalone sysfs telemetry or paired WebSocket/poll client with optional DNS sinkhole and evdev button watcher.

**Modern Web App (`web/modern/app.ts`):**
- Location: `web/modern/app.ts:37` (`bootstrap`)
- Triggers: Browser load of `/app/` (auto-selected by `IsLegacyUserAgent` in `internal/transport/static.go:21`).
- Responsibilities: Initializes theme, `AppStore`, `CyberdeckClient`, pairing/modals/editor/transport/ambient/fleet/themeStudio/notifications/splitPane/commandPalette controllers.

**Legacy Web App (`web/legacy/legacy.ts`):**
- Location: `web/legacy/legacy.ts`
- Triggers: Browser load of `/legacy/` (auto-selected for Android `1-5.0`, iOS `1-12`, Chrome `<50`, `MSIE`/`Trident`, or `?legacy=1`).
- Responsibilities: ES5-compatible dashboard, pairing, approval queue, media, mirror, and `LegacyExtController` (`web/legacy/legacy_ext.ts`) for expanded widgets.

**Android Kiosk (`clients/android/src/io/cyberdeck/kiosk/MainActivity.java`):**
- Location: `clients/android/src/io/cyberdeck/kiosk/MainActivity.java:72`
- Triggers: Android Launcher intent.
- Responsibilities: Host discovery (`NsdManager` + UDP beacon port `9445`), saved host profiles, TOFU cert pinning, fullscreen `IMMERSIVE_STICKY` WebView, origin-pinned native bridge.

**MCP Stdio-to-HTTP Bridge (`scripts/cyberdeck-mcp-bridge.sh`):**
- Location: `scripts/cyberdeck-mcp-bridge.sh`
- Triggers: Invoked by AI coding agent MCP configs (`cyberdeck --emit-mcp-config`).
- Responsibilities: Bridges agent stdio JSON-RPC to loopback `http://127.0.0.1:9444/mcp` reading `launch.secret` at runtime (zero secrets in config files).

## Architectural Constraints

- **Threading & Concurrency:** Go goroutines with explicit `context.Context` cancellation and `sync.WaitGroup` teardown: `Engine.StartBackground` spawns 3 loops (150ms audio peak sampler, Pomodoro focus loop, calendar loop); `main.go` spawns telemetry loop, active-window watcher, discovery advertiser, tray loop, 6h backup loop, optional demo loop; `handleWS` spawns ping + writer goroutines with LIFO `defer` order (`cancel()` -> `wg.Wait()` -> `conn.Close()`); `plugins.Host` spawns one worker goroutine per registered plugin; `store.MetricStore` sets `db.SetMaxOpenConns(1)` for SQLite WAL safety. Frontend runs on a single browser thread with throttled RAF/timer loops paused when `document.hidden` or theme is `eink`.
- **Global State:** Minimal and largely immutable read-only lookup maps/regexes or `embed.FS`: `internal/domain/models.go` (`knownWidgetTypes`), `internal/domain/models_ext.go` (regexes, `tailscaleCGNAT`), `internal/domain/theme.go`, `internal/infra/security/redactor.go` (`sensitiveKeyNames`, regexes), `internal/infra/security/pairing.go` (`ErrPairingRateLimited`), `internal/infra/discovery/netif.go` (`virtualIfPrefixes`), `internal/providers/streamdeck/protocol.go` (`models`, `modelByPID`, `font5x7`), `internal/providers/streamdeck/marketplace.go` (`disallowedExecutableExts`, `allowedIconExts`), `internal/providers/mirror/webrtc.go` (interface prefix lists), `internal/providers/network/wol.go` (`globalBroadcastIPv4`), `internal/transport/static.go` (`embeddedStatic`, UA regexes), `internal/transport/eink.go` (`font5x7`), `cmd/cyberdeck/main.go` (`version`), `cmd/cyberdeck-satellite/main.go` (`version` + CLI flags), plus `slog.SetDefault(logger)` at startup. No mutable runtime singletons in `internal/app` or `internal/transport`.
- **Circular Imports:** None. `internal/transport` breaks what would be a cycle with `internal/app` by exposing `On*` callback hooks wired inside `cmd/cyberdeck/main.go`.
- **Pure-Go Single Binary (`CGO_ENABLED=0`):** All 6 desktop targets (`linux/{amd64,arm64}` with `-tags osusergo,netgo`, `windows/{amd64,arm64}`, `darwin/{amd64,arm64}`) and 2 satellite ARM targets (`armv7`, `arm64`) must compile with `CGO_ENABLED=0`. No `github.com/gorilla/websocket` (exclusively `github.com/coder/websocket` with idle read deadline = `ping_interval + pong_timeout`), no `WinRing0` (`internal/providers/telemetry/ring0_guard.go`), no UPX compression on Windows (PE `VSVersionInfo` via `cmd/cyberdeck/winres/winres.json`).
- **Dual-Listener Trust Boundary & Root Refusal:** Loopback Admin must bind strictly to loopback IP (`127.0.0.1`/`::1`) with constant-time `X-Cyberdeck-Launch-Secret` (0600 file); Public Listener returns `404` on `/admin/*` and `/mcp*`. Both binaries refuse UID 0 unless `--allow-root` is supplied (`root_unix.go` / `root_windows.go`).
- **Strict ES5 Legacy Gate:** `web/legacy/` must pass `tsc --noEmit`, Babel `@babel/preset-env` (`sourceType: "script"`, targets Chrome 30 / iOS 9 / Safari 9, excluding `transform-typeof-symbol`), `npx es-check es5 dist/legacy/*.js`, Go-native `CheckES5` (`internal/transport/es5gate.go`), and `web/scripts/check-legacy-css.mjs` (zero CSS Grid, `aspect-ratio`, or `backdrop-filter`).
- **Industrial Monochrome Design Constraints:** High-contrast `#0A0A0A`/`#000000` + `#141414` + `#2A2A2A` + `#F4F4F4` with `#D71921` crimson accent, zero gradients/glassmorphism/drop shadows, zero external font/icon CDNs, `>= 48x48px` touch targets (`CLAUDE.md`, `docs/BRAND.md`).

## Anti-Patterns

### Asymmetric `app` -> `transport` Dependency Coupling

**What happens:** `internal/app` imports `internal/transport` directly across `doctor.go`, `engine.go`, `engine_agent.go`, `engine_commands.go`, `engine_ext.go`, `engine_focus.go`, and `engine_integrations.go` for `Hub`, `Envelope`, `DeviceContext`, `CommandRequest`, and `DoctorReport`, even though `internal/transport` stays decoupled from `internal/app` via `On*` callbacks.
**Why it's wrong:** Couples core domain/application orchestration to HTTP transport types and prevents cleanly testing or reusing `internal/app` without pulling in `internal/transport` (including `embed`, `pion/webrtc`, and HTTP server dependencies). It also forces `cmd/cyberdeck/main.go` to wire ~30 callback fields manually (`1,048` lines).
**Do this instead:** Extract a small `Publisher` / `CommandContext` interface and `Envelope` struct into a transport-neutral package (or `internal/app` port interface) if refactoring, and group `Server` callbacks into cohesive sub-structs rather than flat fields on `transport.Server`.

### Duplicated `5×7` Bitmap Font Tables

**What happens:** `var font5x7 = map[rune][7]uint8{...}` is defined separately in `internal/transport/eink.go:991` and `internal/providers/streamdeck/protocol.go:604`, alongside `DOT_FONT` in `web/runtime/dotmatrix.ts`.
**Why it's wrong:** Visual glyphs can silently diverge between E-Ink PNG frames, Stream Deck hardware keys, and browser Canvas dot-matrix displays.
**Do this instead:** Keep a single canonical Go glyph map (e.g., in `internal/domain/` or a shared internal bitmap package) reused by both `eink.go` and `streamdeck/protocol.go`.

### JSON Round-Trip Deep Cloning on Read Paths

**What happens:** `store.cloneDeck` (`internal/infra/store/store.go:563-576`) and `domain.Deck.ProjectProfile` (`internal/domain/models.go:768-775`) deep-copy `Deck` structs by calling `json.Marshal` followed by `json.Unmarshal`.
**Why it's wrong:** Allocates heavily and discards marshal/unmarshal errors by returning the uncloned shallow struct on failure (potentially exposing shared mutable maps/slices if an error ever occurs).
**Do this instead:** Write explicit structural clone helpers (or copy-on-write immutable snapshots inside `store.Store`).

### Oversized Monolithic Coordinator Files

**What happens:** Several central files exceed 1,000 lines and mix multiple responsibilities: `web/legacy/legacy_ext.ts` (`1,536` lines), `internal/app/engine_commands.go` (`1,325` lines), `clients/android/src/io/cyberdeck/kiosk/MainActivity.java` (`1,270` lines), `internal/domain/templates.go` (`1,157` lines), `web/modern/transport.ts` (`1,147` lines), `cmd/cyberdeck/main.go` (`1,048` lines), `internal/transport/eink.go` (`1,045` lines), `internal/transport/routes_public.go` (`1,007` lines).
**Why it's wrong:** Raises cognitive load, increases merge conflict likelihood, and hides cross-cutting side effects during code reviews.
**Do this instead:** Follow the modular pattern established in `web/modern/tiles/` (16 focused renderer modules) when adding new widget handlers, command groups, or E-Ink panels.

### Stale Spec Counts in `CLAUDE.md`

**What happens:** `CLAUDE.md` documents `v1.1.0` with `17` canonical widget types and `9` MCP tools, whereas the actual codebase defines `33` widget types (`internal/domain/models.go:692-726`) and `13` MCP tools (`internal/mcp/server.go:188-614`).
**Why it's wrong:** Downstream tooling and contributors relying on `CLAUDE.md` can miss expanded widget renderers (`dial`, `tally_vu`, `safety_switch`, `control_strip`, `fleet_swimlane`, `git_status`, `meeting_bar`, `snippet_vault`, `beacon`, `mirror_watch`, `split_flap`, `glyph_matrix`, `core_matrix`, `obs_scene`, `scene_bridge`, `wol`) and MCP tools (`cyberdeck_set_glyph`, `cyberdeck_set_beacon`, `cyberdeck_get_budget`, `cyberdeck_set_focus`).
**Do this instead:** Treat `internal/domain/models.go`, `internal/mcp/server.go`, and `web/runtime/types.ts` as the single source of truth; update `CLAUDE.md` to stay aligned.

## Error Handling

**Strategy:** Fail-closed on security, privilege, validation, and durability boundaries; degrade gracefully on optional host OS capabilities (e.g., headless tray, missing PulseAudio/PipeWire, unavailable GPU/mirror).

**Patterns:**
- **Wrapped sentinel errors:** Go packages wrap context with `fmt.Errorf("...: %w", err)` and match typed/sentinel errors with `errors.Is` / `errors.As` (e.g., `app.ErrAudioProfileNotFound`, `app.ErrAudioProviderUnavailable`, `security.ErrPairingRateLimited`, `telemetry.ErrRing0Detected`, `streamdeck.ErrOverwriteConfirmRequired`).
- **HTTP error envelopes:** `transport.WriteError` / `WriteErrorCode` emit structured JSON errors with explicit HTTP statuses (`400`, `401`, `403`, `404`, `409`, `412`, `429`, `501`, `503`); request bodies are strictly capped via `io.LimitReader`.
- **MCP JSON-RPC errors:** Protocol errors return JSON-RPC error objects (`-32700`, `-32601`, `-32602`); tool execution errors return `result.isError: true` with text message (`internal/mcp/server.go:152-161`).
- **Crash-safe durable writes:** `fsutil.WriteFileAtomic` never ignores errors on `Chmod`, `Write`, `Sync`, `Close`, or `Rename`.
- **Clean shutdown:** `signal.NotifyContext` cancels background goroutines cleanly; `errors.Is(err, context.Canceled)` exits 0 in `cmd/cyberdeck-satellite/main.go:501`. `transport.Server.Shutdown` uses a 5s deadline and joins errors via `errors.Join`.
- **Bounded retries:** `CyberdeckClient` uses jittered backoff and single-shot tier fallback guards; `satellite.Client` aborts immediately on terminal TLS pin errors (`isTerminalTLSError`).

## Cross-Cutting Concerns

**Logging:**
- Structured JSON via Go `log/slog` wrapped in `security.NewRedactingHandler(security.NewTeeHandler(...))` (`cmd/cyberdeck/main.go:151-156`).
- Redacts sensitive key names (`secret`, `token`, `password`, `recovery_key`, `pin`, `authorization`, `cookie`, `fleet_cred*`) and regex-matched bearer tokens, key=value pairs, and URL userinfo (`internal/infra/security/redactor.go`).
- Tee-written to a bounded 500-entry `security.LogRing` queryable via `GET /admin/v1/logs` and `GET /api/v1/ops/logs` (`ops:admin`).

**Validation:**
- Domain schemas validate bounds, IDs, slugs, scopes, widget types, macro cycles/depth (`<=4`), LAN-only MQTT/fleet hosts, CalDAV SSRF/non-canonical IP forms, OBS WS URLs, MAC addresses, and theme packs (`internal/domain/models.go`, `internal/domain/models_ext.go`, `internal/domain/theme.go`).
- Filesystem paths pass `fsutil.SanitizeName` and `SandboxDir.ResolveRead` / `WriteAtomic`.
- Build-time/CI gates run `scripts/verify.sh` (banned-dep scan, version check, `web` typecheck/build/`es-check`/CSS gate, `go vet`, `go test -race` with `CYBERDECK_REQUIRE_EMBEDDED_WEB=1`, 8-target `CGO_ENABLED=0` cross-compilation, live `scripts/smoke_e2e.sh`) and `internal/releasecheck/contract_test.go`.

**Authentication & Authorization:**
- Dual-listener isolation (`127.0.0.1:9444` launch-secret/onboarding-protected vs `0.0.0.0:9443` TLS + pairing/device-auth).
- Nine capability scopes enforced per HTTP route, WS/SSE/Poll envelope filter, and `Engine.HandleCommand` action.
- High-risk operations (`PUT /api/v1/deck`, `GET /api/v1/pty/ws`, `POST /api/v1/wol/wake`, fleet credential management, shell snippets, template replace, Stream Deck import, high-risk macros) additionally require a single-use 30s `X-Cyberdeck-Arm-Token` (`LOCKED -> ARMED` interlock).
- CSP headers (`publicCSP` forbids `unsafe-inline` scripts; `adminCSP` permits inline script for embedded `admin_ui.go`), `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and `Permissions-Policy`.

---

*Architecture analysis: 2026-12-22*
