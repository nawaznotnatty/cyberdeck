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
- ✓ **Spec, Checklist & Contract Parity (`DOCS-01`–`04`)** — Reconciled `docs/EVALUATION_GUIDELINES.md`, `docs/PROTOCOL.md`, `docs/SECURITY.md`, `docs/RESEARCH_AND_ROADMAP.md`, `CLAUDE.md` (33 widgets, 13 MCP tools), stale comments, and dead assignments — `v1.2` (Phase 1, `de69b00`)
- ✓ **Security & Durability Hardening (`SEC-01`–`08`)** — Live WS scope revocation, default signed plugin `macros:exec`, crash-safe escrow rotation & fail-closed key loaders, per-IP exponential pairing backoff, single deck-lock `If-Match`, redactor hardening, single-use QR shares, non-streaming HTTP deadlines, SSRF pinning, fail-closed `mqtts://`/`tls://` TLS 1.2+, and race regression tests — `v1.2` (Phase 2, `6fd6f07`)
- ✓ **Performance, Reliability & Backend Tests (`PERF-01`–`05`, `TEST-01`)** — Bounded WS worker pool, `state.resync` gap events, O(1) indexed credential auth, streaming uploads, concurrent singleflight feeds, ref-counted shared mirror `FrameBroadcaster` + `DownscaleJPEG`, dynamic discovery, Unix/Windows PTY teardown, unified `domain.Font5x7` / `domain.CloneDeck`, and `pty`/`media`/`tray` unit tests — `v1.2` (Phase 3, `271355c`)
- ✓ **Cross-Platform OS Provider Parity & Native CI (`PLAT-01`–`04`)** — Linux `/dev/uinput`/Wayland fallback, Windows `SendInput`/`EnumWindows`/`CancelIoEx`/`AttachConsole` + LibreHardwareMonitor/HWiNFO bridge parser, macOS Music/Seek media fallback, macOS/Windows `Watch` polling, `windows-latest`/`macos-latest` CI jobs, and pinned `govulncheck@v1.11.0` — `v1.2` (Phase 4, `f433cbe`)
- ✓ **Web Quality, Android Kiosk Hardening & Release Signing (`WEB-01`–`02`, `ANDR-01`–`02`, `REL-01`)** — Opening-frame PTY `armToken` auth, strict `adminCSP` (`script-src 'self'`) via `/admin/v1/ui.js` and `/admin/v1/onboard.js`, `web/runtime/` `node:test` suite inside `npm --prefix web run verify`, Android per-profile pins + API 33+ predictive back + UDP beacon confirmation + CI Java helper tests, and fail-closed APK release signing — `v1.2` (Phase 5, `04b24a0`)
- ✓ **Satellite Edge Node Federation & UI Audit Remediation (`FED-01`–`04`)** — Bidirectional `cmd/cyberdeck-satellite` federation (`satellite.report`/`satellite.event`, `ARMED` macro routing, immediate scope-downgrade disconnect, HTTP poll fallback), desktop `/api/v1/satellites` & `/admin/v1/satellites`, dual-tier modern + strict ES5 UI cards with shared `web/runtime/satellites.ts` helpers, `field` `#F4F3EE` contrast (`14.36:1`), keyed DOM patching, `aria-live="polite"` announcements, low-battery/hot-temp crimson escalation, and `verify_features.sh` E2E verification — `v1.2` (Phase 6, `fc5124d`, `0354cbc`, `4993daf`)

### Active

Candidates for the next milestone (deferred from `v1.2`):

- [ ] **SIGN-01**: Windows Authenticode (SignPath Foundation) and macOS codesign/notarization in `.goreleaser.yml`
- [ ] **ARCH-01**: Decompose remaining >1,000-line files and decouple `internal/app` from `internal/transport` types
- [ ] **KEY-01**: Optional OS keyring storage for `recovery.key` and encrypted backup export bundles
- [ ] **DEPS-01**: Replace unmaintained `github.com/skip2/go-qrcode` pseudo-version and track upstream `goffi`/`purego` Darwin `_cgo_init` resolution
- [ ] **NET-01**: IPv6 ICE candidates (`UDP6`/`TCP6`) for WebRTC mirroring and active mDNS PTR query responder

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

- **Repository state**: Shipped `v1.2` on `main` at commit `4993daf` (builds on `v1.1.0` + `21330c9` baseline; local tag `v1.2` created, unpushed past `origin/main` at `21330c9`). ~41,944 non-test Go LOC (`cmd/` + `internal/`), ~22,733+ TS/CSS LOC (`web/modern/`, `web/legacy/`, `web/runtime/`).
- **Ingest health**: 13/13 docs classified (6 locked ADRs, 4 SPECs, 3 DOCs, 0 PRDs), 0 cross-ref cycles, 0 blockers, 0 competing-variant warnings, 10 INFO notes resolved in `.planning/INGEST-CONFLICTS.md`.
- **v1.2 verification snapshot**: `./scripts/verify.sh` (6/6 gates + 6/6 `node:test` runtime tests + `OriginPinTest`/`KioskHelpersTest`) and `./scripts/verify_features.sh` (5/5 gates including R1–R7 and Satellite Edge Node Federation E2E) both passed on `4993daf`. Phase 06 UI audit archived in `.planning/milestones/v1.2-phases/06-satellite-edge-node-federation/06-UI-REVIEW.md`.
- **Pending remote verification**: Full Docker Android APK build (`clients/android/build.sh` compiling `MainActivity.java`) and GitHub Actions `native-tests` (`windows-latest`, `macos-latest`) await push to `origin`; persistent Android release keystore secrets (`ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASS`, `ANDROID_KEY_ALIAS`) must exist before cutting a release tag.
- **Toolchain note**: `go.mod` specifies `go 1.27.5`; `web/` uses `typescript` `5.9.3` (held below TS 7 for ES5 support), `esbuild` `0.25.12`, `@babel/core` `7.29.21`, and `es-check` `8.0.2`. `govulncheck` pinned to `v1.11.0`.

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
| `SPEC > DOC` on `RESEARCH_AND_ROADMAP.md` §3 vs `PROTOCOL.md` | Items #1, #2, #3, #5, #6 are active v1 contracts; only #4 Edge Federation remained | ✓ Good (`v1.2` Phases 1 & 6) |
| `page.select` `ops:admin` without server-side `ARMED` | Consistent across all 3 SPECs; modern client gates `SYNC HOST` locally | ✓ Good (documented) |
| Default `SetRequireSignedMacrosExec(true)` + dev opt-out | Closes unsigned plugin `macros:exec` exposure found in `CONCERNS.md` | ✓ Good (`v1.2` Phase 2) |
| Opening-frame PTY `armToken` + static admin JS (`script-src 'self'`) | Eliminates query-string token leaks and `'unsafe-inline'` in `adminCSP`; non-upgrade `/api/v1/pty/ws` without `armToken` returns `403` | ✓ Good (`v1.2` Phases 5 & 6) |
| Fail-closed Android release APK signing (`release.yml`) | Ensures persistent upgrade-safe APK signatures across releases | ✓ Good (`v1.2` Phase 5) |
| Shared `web/runtime/satellites.ts` + `field` `#F4F3EE` token | Eliminates modern/legacy drift, fixes `06-UI-REVIEW.md` issues, and raises `field` contrast to `14.36:1` | ✓ Good (`v1.2`, `4993daf`) |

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
*Last updated: 2026-12-23 after v1.2 milestone*
