# Cyberdeck

## What This Is

Cyberdeck is a local-first, cross-platform companion deck, hardware telemetry HUD, remote controller, AI-agent status deck, and ambient e-ink host delivered as a single static Pure-Go (`CGO_ENABLED=0`) binary (`cmd/cyberdeck`) plus an optional ARM/SBC edge satellite (`cmd/cyberdeck-satellite`). It serves a framework-free modern web dashboard (`/app/`), a strict ES5 legacy web dashboard (`/legacy/` targeting Android 4.4 / iOS 9–12), a pure-Go paletted PNG e-ink/TRMNL renderer, a loopback-only MCP server for AI coding agents, and a zero-AndroidX Android Kiosk APK (`minSdk 19`, `targetSdk 35`).

## Core Value

One zero-cloud, zero-CGO binary that turns any desktop, tablet, phone, legacy WebView, or e-ink panel into an encrypted, least-privilege command deck and AI-agent cockpit over LAN, Tailscale, or USB `adb reverse`.

## Requirements

### Validated

Shipped on `main` (`v1.0.0`, `v1.1.0`, and merged `[Unreleased]` capabilities verified in `.planning/codebase/` and `.planning/intel/`):

- ✓ **Pure-Go Multi-Platform Runtime (`ADR 0001`)** — `CGO_ENABLED=0` static binaries across 6 desktop targets (`linux/{amd64,arm64}` with `-tags osusergo,netgo`, `windows/{amd64,arm64}` with `go-winres` PE metadata & zero UPX, `darwin/{amd64,arm64}`) plus `cmd/cyberdeck-satellite` (`linux/arm` GOARM=7, `linux/arm64`), refusing Unix UID 0 unless `--allow-root` is passed — `v1.0.0` / `v1.1.0`
- ✓ **Dual-Listener Trust Boundary & Pairing (`ADR 0002`)** — Loopback Admin (`127.0.0.1:9444`, constant-time `X-Cyberdeck-Launch-Secret` from `0600` `launch.secret`; secret-free `GET`/`HEAD /admin/v1/ui` and `/admin/v1/onboard*` exempt) isolated from Public TLS Listener (`0.0.0.0:9443`, `404` on `/admin/*` and `/mcp*`), Ed25519 HostID + ECDSA P-256 TOFU TLS cert, QR/6-digit PIN pairing, 9 capability scopes, non-owner `["hud:view","telemetry:read"]` defaults, `LOCKED -> ARMED` single-use 30s interlock, and HMAC-authenticated opt-in `--allow-legacy-http` — `v1.0.0` / `v1.1.0`
- ✓ **Three-Tier Transport (`ADR 0003`)** — Exclusive `github.com/coder/websocket` (zero `gorilla/websocket`), `ping_interval + pong_timeout` idle read deadlines, unified `ClientSession` hub feeding `WebSocket (/api/v1/ws) -> SSE (/api/v1/events) -> XHR (/api/v1/poll)` — `v1.0.0`
- ✓ **Dual-Tier Web UI & Industrial Monochrome Brand (`ADR 0004`)** — Shared `web/runtime/`, ES2020+ `web/modern/` (`/app/`), strict ES5 `web/legacy/` (`/legacy/`, Babel `sourceType: "script"`, `es-check es5`, zero CSS Grid/`aspect-ratio`/`backdrop-filter`/gradients), 5 switchable themes (`dark`, `light`, `braun`, `field`, `eink`) + `ThemePack` v1, N-Dot C-arc SVG brand system, offline `5x7` dot-matrix engine, and `>= 48x48px` touch targets — `v1.0.0` / `v1.1.0` / `[Unreleased]`
- ✓ **Pure-Go OS Providers, Persistence & E-Ink Renderer (`ADR 0005`)** — Atomic JSON persistence (`fsutil.WriteFileAtomic`), AES-256-GCM secret escrow (`secrets.enc.json`), pure-Go SQLite WAL (`modernc.org/sqlite`), platform providers (`telemetry`, `audio`, `media`, `input`, `mirror`, `pty`, `window`, `feeds`, `calendar`, `network`, `streamdeck`, `tray` with Darwin headless fallback), and `image/draw` 6-color paletted PNG E-Ink renderer (`<= 90 KB`, `hud|focus|agent|radar|quad`, `ETag`/`304`, `dirty_rects`) — `v1.0.0` / `v1.1.0` / `[Unreleased]`
- ✓ **Plugins, Loopback MCP Server & Android Kiosk (`ADR 0006`)** — Out-of-process `/plugin/v1/*` host with bounded `PLUGIN_QUEUES`, Ed25519 manifest signing, and `--safe` bypass; loopback JSON-RPC 2.0 `/mcp` (`"2025-03-26"`, 13 tools, zero SSE, stdio bridge `scripts/cyberdeck-mcp-bridge.sh`); zero-AndroidX Android Kiosk APK (`minSdk 19`, `targetSdk 35`, NSD + multi-packet UDP beacon, 64-hex TOFU pin, origin-pinned `window.CyberdeckNative`); `cmd/cyberdeck-satellite` standalone daemon — `v1.0.0` / `v1.1.0` / `[Unreleased]`
- ✓ **PROTOCOL.md v1 R1–R7 Contracts** — WebRTC DataChannel mirroring (`POST /api/v1/mirror/webrtc/offer`, `pion/webrtc/v4`, `"CM"` binary framing, zero external STUN/TURN), E-Ink `dirty_rects`, 4 bundled starter templates (`obs-broadcast`, `kubernetes-ops`, `ai-coding-fleet`, `sim-racing-telemetry`), Ed25519 plugin manifest signing (`/admin/v1/plugins/keys*`), named audio routing profiles (`focus`, `call`, `stream`), Stream Deck USB HID + Marketplace archive importer, and local TRMNL OTA firmware staging (`.bin`/`.ota`, `<= 16 MiB`) — `v1.1.0` / `[Unreleased]`
- ✓ **20-Feature Expansion & P0–P3 UI Modernization** — 33 canonical widget types, 13 MCP tools, `ETag`/`If-Match` optimistic concurrency, `Idempotency-Key` on `POST /api/v1/notes` & `POST /admin/v1/backups/create`, structured error `code` envelopes, OBS WS v5 + LAN-only MQTT v3.1.1 + Wake-on-LAN + CalDAV + `git_status` + Fleet proxy + Onboarding wizard, visual 2D WYSIWYG editor, `Ctrl+K` command palette, `LogRing`/`BuildDoctorReport`, CLI subcommands (`install-hooks`, `hook-event`, `status`, `tui`, `watch`, `--demo`), and `GO-2026-5942` dependency remediation — `[Unreleased]` on `main`
- ✓ **CI, Release & Governance Baseline** — `.github/workflows/{ci,release,release-rollback}.yml` on Node 24 action majors, GoReleaser v2 with keyless Cosign v3 signing of `checksums.txt`, `scripts/{verify,verify_features,smoke_e2e,check-version}.sh`, `.githooks/pre-commit`, `govulncheck`, `npm audit --audit-level=high`, and repository governance docs — `v1.1.0` / `[Unreleased]`

### Active

Scoped for milestone **v1.2 — Hardening, Parity & Edge Federation** (tracked in `.planning/REQUIREMENTS.md` and `.planning/ROADMAP.md`):

- [ ] Reconcile spec, checklist, doc, and stale-code parity across `PROTOCOL.md`, `EVALUATION_GUIDELINES.md`, `RESEARCH_AND_ROADMAP.md`, `SECURITY.md`, `CLAUDE.md`, `MCPTokenHeader`, and `Deck.Theme` comments (`DOCS-01`–`DOCS-04`)
- [ ] Remediate high-severity security, durability, crypto-rotation, plugin-signing-default, pairing, SSRF, and log-redaction gaps with regression tests (`SEC-01`–`SEC-08`)
- [ ] Eliminate transport/engine/provider performance bottlenecks, add unit tests for zero-coverage Go packages (`pty`, `media`, `tray`), and remove duplicated `font5x7` / JSON round-trip cloning (`PERF-01`–`PERF-05`, `TEST-01`)
- [ ] Fix broken Linux/Windows provider paths, advance cross-platform desktop parity within `CGO_ENABLED=0`, add native Windows/macOS CI tests, and pin `govulncheck` (`PLAT-01`–`PLAT-04`)
- [ ] Harden frontend typing/error handling/auth storage, add automated `web/runtime/` tests, harden Android Kiosk per-profile TOFU pinning + CI Java tests, and enable persistent Android release keystore signing (`WEB-01`–`WEB-02`, `ANDR-01`–`ANDR-02`, `REL-01`)
- [ ] Deliver Satellite Edge Node Federation connecting `cmd/cyberdeck-satellite` GPIO/encoder/sensor capabilities bidirectionally with the paired desktop host over TLS TOFU-pinned `coder/websocket` (`FED-01`–`FED-04`)

### Out of Scope

Explicitly rejected per `docs/RESEARCH_AND_ROADMAP.md` §4 and `AGENTS.md` invariants:

- Cloud relay servers, hosted accounts, or SaaS telemetry sync — violates local-first zero-cloud architecture
- Electron/Tauri or embedded Python/Node desktop runtimes — violates `CGO_ENABLED=0` Pure-Go single-binary invariant
- Kernel-mode hardware sensor or virtual-display drivers (`WinRing0.sys`, `WinRing0x64.sys`) — forbidden; Windows uses opt-in HTTP `--sensor-bridge-url`
- `github.com/gorilla/websocket` or alternative Go WebSocket libraries — `github.com/coder/websocket` is mandatory
- Unauthenticated WebSocket/WebRTC signaling or implicit `adb reverse` trust — violates dual-listener boundary and mandatory pairing
- Automatic `ops:admin` / `terminal:pty` grants or single-tap shell macros without `ARMED` interlock — violates least-privilege security
- CSS Grid, `aspect-ratio`, `backdrop-filter`, CSS gradients, or ES6+ syntax in `web/legacy/` — breaks Android 4.4 / iOS 9–12 WebViews
- UPX/executable packers on Windows binaries — triggers SmartScreen/AV false positives and breaks PE hygiene
- AndroidX / Jetpack / Maven / Gradle dependencies in `clients/android/` — preserves reproducible zero-dependency APK
- External font or icon CDNs inside embedded web bundles — breaks offline-first operation

## Context

- **Repository state**: Brownfield shipped codebase (`v1.1.0` tagged 2026-12-20; `main` at commit `25e12401ed921c97f24f89cb7b6bd55c69ad8476` with `[Unreleased]` 20-feature expansion and P0–P3 UI/UX modernization).
- **Ingest health**: 13/13 docs classified (6 locked ADRs, 4 SPECs, 3 DOCs, 0 PRDs), 0 cross-ref cycles, 0 blockers, 0 competing-variant warnings, 10 INFO auto-resolutions/transparency notes (`.planning/INGEST-CONFLICTS.md`).
- **Known code & doc drift**: `internal/domain/models.go` has 33 widget types and `internal/mcp/server.go` has 13 tools while `CLAUDE.md` still states 17 and 9; `docs/EVALUATION_GUIDELINES.md` lags R1–R7 endpoints; `docs/PROTOCOL.md` §6 omits `GET`/`POST /api/v1/notes` despite §6.2 referencing `POST /api/v1/notes`; `internal/infra/security/auth.go:36` retains unused `MCPTokenHeader`; `internal/domain/models.go:99` `Deck.Theme` comment omits `braun | field`; `docs/RESEARCH_AND_ROADMAP.md` §3 lists 5 already-shipped R1–R7 capabilities alongside the single unshipped backlog item (`Satellite Edge Node Federation`).
- **Developer-facing success metrics**: `./scripts/verify.sh`, `./scripts/verify_features.sh`, `./scripts/smoke_e2e.sh <bin>`, `CYBERDECK_REQUIRE_EMBEDDED_WEB=1 go test -race -count=1 ./cmd/... ./internal/...`, `govulncheck ./cmd/... ./internal/...`, `npm --prefix web audit --audit-level=high`, and Android APK `apksigner verify --verbose`.
- **Toolchain note**: `go.mod` specifies `go 1.27.5`; `web/` uses `typescript` `5.9.3` (held below TS 7 for ES5 support), `esbuild` `0.25.12`, `@babel/core` `7.29.21`, and `es-check` `8.0.2`.

## Constraints

- **Pure-Go Single Binary (`CGO_ENABLED=0`)**: Compile `cmd/cyberdeck` for 6 desktop targets (`-tags osusergo,netgo` on Linux) and `cmd/cyberdeck-satellite` for `linux/arm` (`GOARM=7`) + `linux/arm64` — preserves zero-runtime-dependency distribution (`ADR 0001`).
- **No `gorilla/websocket`**: Use `github.com/coder/websocket` exclusively with idle read deadline `ping_interval + pong_timeout` — prevents stalled keepalives and dependency drift (`ADR 0003`).
- **No WinRing0 / No UPX**: Never bundle/load `WinRing0*.sys`; embed Windows PE `VSVersionInfo` via `go-winres`, emit SHA-256 checksums, never pack binaries (`ADR 0001`).
- **Dual-Listener & Least-Privilege Security**: Loopback Admin (`127.0.0.1`) requires constant-time 32-byte `X-Cyberdeck-Launch-Secret` (`0600` file, sole credential on `/mcp`; exempts secret-free `GET`/`HEAD /admin/v1/ui` and `/admin/v1/onboard*`); Public Listener never exposes admin/MCP routes; non-owner devices default strictly to `["hud:view", "telemetry:read"]` (`ADR 0002`).
- **Atomic Persistence & Log Redaction**: Durable writes follow `validate -> temp file -> fsync -> atomic rename`; `slog` output redacts tokens, secrets, PINs, recovery keys, and `Authorization`/`Cookie` headers; clipboard text is never logged (`ADR 0005`, `docs/SECURITY.md`).
- **Strict ES5 & Industrial Monochrome UI**: `web/legacy/` passes `tsc --noEmit`, Babel ES5 downleveling, `npx es-check es5`, Go `CheckES5`, and zero CSS Grid/`aspect-ratio`/`backdrop-filter`/gradients; all 5 themes keep `>= 14:1` primary contrast, `#D71921` crimson accent, and `>= 48x48px` touch targets (`ADR 0004`, `docs/BRAND.md`).
- **Android Framework-Only APK**: Zero AndroidX/Gradle/Maven, `minSdkVersion="19"`, `targetSdkVersion="35"`, origin-pinned `window.CyberdeckNative`, full 64-hex UDP `certFp` pinning (`ADR 0006`).
- **Darwin `CGO_ENABLED=0` Linker Limit**: `gogpu/systray` (`goffi`) and `gopsutil/v4` (`purego`) collide on `_cgo_init` under `CGO_ENABLED=0` on macOS; `tray_darwin.go` stays headless fallback and `hid_darwin.go` stays `ioreg`-only until upstream resolves it (`ADR 0005`).
- **Verification Gate**: Always run `./scripts/verify.sh` before completing any milestone (`AGENTS.md`).

## Locked Architectural Decisions

<decisions>
<decision id="ADR-0001" status="locked" source="docs/adr/0001-pure-go-zero-cgo.md">
Pure-Go Single Binary (`CGO_ENABLED=0`) & Target Constraints: All code in `cmd/cyberdeck`, `cmd/cyberdeck-satellite`, and `internal/` MUST compile with `CGO_ENABLED=0` across `linux/{amd64,arm64}`, `windows/{amd64,arm64}`, `darwin/{amd64,arm64}`, and `linux/arm` (`GOARM=7`), passing `-tags osusergo,netgo` on Linux. Refuse Unix UID 0 unless `--allow-root` is set; isolate root/sysfs hooks to `cmd/cyberdeck-satellite`. No Windows kernel-mode hardware monitoring drivers (opt-in HTTP/JSON bridge for user-installed PawnIO LibreHardwareMonitor/HWiNFO only). Embed PE `VSVersionInfo` via `go-winres`, emit SHA-256 checksums, never run UPX. Degrade missing OS capabilities gracefully via `/api/v1/capabilities` and `--doctor`.
</decision>

<decision id="ADR-0002" status="locked" source="docs/adr/0002-dual-listener-security-tofu.md">
Dual-Listener Trust Boundary, TOFU Pinning & Least-Privilege Scopes: Isolate Loopback Admin (`127.0.0.1:<admin_port>`) from Public Network (`0.0.0.0:<port>`). Loopback Admin hosts `/admin/v1/*`, `/mcp`, and `/plugin/v1/*`; every request requires constant-time `X-Cyberdeck-Launch-Secret` (32-byte random per-launch `0600` `launch.secret`, sole credential on `/mcp`) except secret-free `GET`/`HEAD /admin/v1/ui` and `/admin/v1/onboard*`. Persistent Ed25519 host identity + self-signed TLS cert (ECDSA P-256 for browser/legacy WebView compatibility) with local/LAN/Tailscale SANs. Pair via 6-digit PIN (explicit approval) or one-time QR `pairToken` (`autoApproveQR` grants safe defaults only — never `input:*`, `terminal:pty`, or `ops:admin`; non-owner strictly `hud:view`, `telemetry:read`). Single-use `ARMED` interlock (`LOCKED -> ARMED`, default 30s TTL, bound to `(deviceId, scope)`, replay `403`) gates `terminal:pty`, destructive `ops:admin` routes, and `HighRisk`/transitively high-risk macros (`page.select` enforces `ops:admin` server-side without consuming `ARMED`). Opt-in `--allow-legacy-http` still requires HMAC-signed session tokens checked against live revocation state.
</decision>

<decision id="ADR-0003" status="locked" source="docs/adr/0003-websocket-coder-and-three-tier-transport.md">
`coder/websocket` & Three-Tier Transport Negotiation: Use `github.com/coder/websocket` exclusively (`gorilla/websocket` banned repo-wide). Set keepalive idle read deadlines strictly to `ping_interval + pong_timeout` (`15s + 10s = 25s`). Feed three Public Listener adapters from a unified `ClientSession` hub: `WebSocket (/api/v1/ws) -> SSE (/api/v1/events) + POST /api/v1/command -> XHR (/api/v1/poll)`. Framework-free TypeScript runtime negotiates fallback with jittered backoff down to Android 4.4 (Chromium 30) and iOS 9–12 Safari.
</decision>

<decision id="ADR-0004" status="locked" source="docs/adr/0004-strict-es5-legacy-pipeline.md">
Strict ES5 Legacy Web Pipeline & Industrial Monochrome UI: Share framework-free TypeScript runtime under `web/runtime/`, type-checked with `tsc --noEmit`. Build `web/modern/` (`/app/`) targeting ES2020+; build `web/legacy/` (`/legacy/`) via Babel `sourceType: "script"` downleveling and enforce `npx es-check es5 web/dist/legacy/*.js` plus zero CSS Grid/`aspect-ratio`/`backdrop-filter`/gradients as hard gates. Five switchable themes (`dark`, `light`, `braun`, `field`, `eink`) + `ThemePack` v1 with `#D71921` crimson accent, `>= 48x48px` touch targets, zero motion in `eink` and `prefers-reduced-motion: reduce`, statically embedded via `//go:embed`.
</decision>

<decision id="ADR-0005" status="locked" source="docs/adr/0005-pure-go-os-providers-and-sqlite.md">
Pure-Go OS Providers, SQLite WAL & Ambient E-Ink Renderer: Atomic JSON persistence (`validate -> temp -> fsync -> rename`) for deck/config/device state plus bounded ring buffer and `modernc.org/sqlite` WAL for telemetry/agent usage history. Pure-Go OS providers behind `internal/providers` interfaces degrading gracefully with diagnostics. Pure-Go `image/draw` + embedded bitmap font E-Ink renderer (`<= 90 KB`, `<= 16`-color PNG) at `/api/v1/render/frame.png` and TRMNL `/api/v1/display`. `gogpu/systray` on Linux/Windows with headless fallback; intentional headless fallback in `tray_darwin.go` due to `goffi`/`purego` `_cgo_init` collision under `CGO_ENABLED=0`.
</decision>

<decision id="ADR-0006" status="locked" source="docs/adr/0006-plugins-mcp-and-android-kiosk.md">
Plugin Host (`/plugin/v1`), Loopback MCP Server & Zero-AndroidX Kiosk APK: Out-of-process plugins over loopback `/plugin/v1` with per-plugin workers, bounded `PLUGIN_QUEUES`, `Context { device, page, widgetId }`, and `--safe` bypass. Loopback-only JSON-RPC 2.0 `/mcp` (`"2025-03-26"`, `"transport": "jsonrpc-http"`, no SSE, `X-Cyberdeck-Launch-Secret` only) exposing 13 tools (`cyberdeck_set_tile_status`, `cyberdeck_report_step`, `cyberdeck_list_tiles`, `cyberdeck_clear_tile`, `cyberdeck_send_notification`, `cyberdeck_request_approval`, `cyberdeck_get_telemetry`, `cyberdeck_list_pages`, `cyberdeck_trigger_action`, `cyberdeck_set_glyph`, `cyberdeck_set_beacon`, `cyberdeck_get_budget`, `cyberdeck_set_focus`). Zero-AndroidX Android Kiosk APK (`minSdk 19`, `targetSdk 35`) with controlled `network_security_config.xml`, bounded `MulticastLock`, API 36+ `ACCESS_LOCAL_NETWORK` awareness, and origin-pinned `window.CyberdeckNative`. Standalone `cmd/cyberdeck-satellite` for `linux/arm` (`GOARM=7`) and `linux/arm64`.
</decision>
</decisions>

## Key Decisions

| Decision | Rationale | Outcome |
|----------|-----------|---------|
| ADR 0001: Pure-Go `CGO_ENABLED=0` single binary | Zero runtime deps, cross-compile 6 desktop + 2 ARM targets, no kernel drivers or UPX | ✓ Good (locked) |
| ADR 0002: Dual-listener boundary + TOFU + least privilege | Isolates admin/MCP/plugin control plane from LAN/Tailscale/`adb reverse` | ✓ Good (locked) |
| ADR 0003: `coder/websocket` + 3-tier transport | Safe keepalives (`ping_interval + pong_timeout`), broad legacy browser support | ✓ Good (locked) |
| ADR 0004: Strict ES5 legacy pipeline + industrial monochrome UI | Supports Android 4.4 / iOS 9–12 kiosks offline with zero runtime frameworks | ✓ Good (locked) |
| ADR 0005: Pure-Go OS providers, SQLite WAL, `image/draw` E-Ink | No CGO or headless browser required for telemetry, history, or TRMNL frames | ✓ Good (locked) |
| ADR 0006: `/plugin/v1`, loopback `/mcp` (13 tools), zero-AndroidX APK | Extensible local automation, AI agent cockpit, reproducible sideloadable kiosk | ✓ Good (locked) |
| `SPEC > DOC` on `RESEARCH_AND_ROADMAP.md` §3 vs `PROTOCOL.md` | Items #1, #2, #3, #5, #6 are active v1 contracts; only #4 Edge Federation remains | — Pending (Phase 1 doc sync, Phase 6 build) |
| `page.select` `ops:admin` without server-side `ARMED` | Consistent across all 3 SPECs; modern client gates `SYNC HOST` locally | ✓ Good (documented) |
| Default `SetRequireSignedMacrosExec(true)` + dev opt-out | Closes unsigned plugin `macros:exec` exposure found in `CONCERNS.md` | — Pending (Phase 2) |

## Evolution

This document evolves at phase transitions and milestone boundaries.

**After each phase transition:**
1. Requirements invalidated? → Move to Out of Scope with reason
2. Requirements validated? → Move to Validated with phase reference
3. New requirements emerged? → Add to Active
4. Decisions to log? → Add to Key Decisions (never weaken locked ADRs without explicit ADR supersession)
5. "What This Is" still accurate? → Update if drifted

**After each milestone:**
1. Full review of all sections against shipped reality and `verify.sh` / `verify_features.sh`
2. Core Value check — still the right priority?
3. Audit Out of Scope — reasons still valid?
4. Update Context with current commit, release tag, and coverage snapshot

---
*Last updated: 2026-12-22 after brownfield doc-ingest synthesis and v1.2 roadmap initialization*
