# Changelog

All notable user-facing changes to Cyberdeck are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.2.0] - 2026-12-23

### Added
- **Nothing OS V2 Modern HUD Overhaul**:
  - Decluttered 4-pillar single-row bezel topbar with `#deck-drawer` (`DECK // SYSTEM`) housing secondary utilities (`SYNC HOST`, `DIAG`, `ALERTS`, `SPLIT`, `SFX`, `QR SHARE`, `EDIT`, `STUDIO`, `TICKER`, `FRAME`, `LEGACY`) and an unread alert dot indicator.
  - 3-tier tile hierarchy (`hero`, `instrument`, `utility`) with `UNIT // CD-01` serial stamps and `L`-corner crimson registration ticks on hero anchors, recessed `--bg-oled` sub-display cutout wells, dot-matrix numerals on sparkline and build beacon tiles, sentence-case sans prose (`.prose-line`), and progressive-disclosure toggles (`1M ▾`, `+ SNAPSHOT`, `KEYBOARD` / `CLIPBOARD`).
  - Overlaid physical flip-cover `SAFETY GUARD` slide chamber, 20-segment discrete LED ladders under faders/mixer channels, 24 radial detent ticks on the rotary dial, `ARMED // 00:28` interlock countdown with stepped burst pulse, ambient-reactive `GLYPH MATRIX` animations, global 1-row mechanical split-flap event ticker (`ticker.ts`), and 5-second OLED Standby Quick Action Ring (`MUTE MIC`, `NEXT TRACK`, urgent MCP `APPROVE`/`DENY`, `WAKE`).
  - Theme Studio live Deck Card hardware passport preview (5×7 dot-matrix hostname, contrast badge, 6×3 layout silhouette, swatches), 4 non-destructive showcase layout presets (`AI COMMAND`, `STREAMER TALLY`, `HOMELAB WALL`, `DESK CLOCK`), `SHOWCASE FRAME` bezel mode, and opt-in SVG/filter FX (`none` default, `scanlines`, `grain`, `phosphor`, suppressed in `eink`).
- **Bidirectional Satellite Edge Node Federation (`cmd/cyberdeck-satellite`)**:
  - Full Phase 06 edge node registration, telemetry/event reporting, live strip UI across modern (`/app/`) and legacy ES5 (`/legacy/`) tiers, and Phase 06 UI audit fixes.
- **Cross-Platform Provider Parity & Native CI**:
  - Windows `AttachConsole` & LHM/HWiNFO bridge parser, macOS Music/Seek support, Watch polling, native CI checks, pinned `govulncheck@v1.11.0`, and runtime `node:test` suite (`web/scripts/test-runtime.mjs`).
- **P0–P3 UI/UX Modernization across `/app/`, `/admin/v1/ui`, and Pure-Go E-Ink**:
  - **Core UX Fixes**: Stacked dial canvas & stepper controls to eliminate clipping (`dial-tile.ts`), removed mid-word truncation in `control_strip` with full hover tooltips, compacted mobile (`<= 640px`) topbar to 2 rows, and enabled secret-free `GET /admin/v1/ui` shell unlock with in-memory `X-Cyberdeck-Launch-Secret` entry, `LOCK / CLEAR`, and QR blob rendering (keeping `POST /admin/v1/ui` and all `/admin/v1/*` APIs strictly `401`-gated).
  - **Visual Editor, Command Palette & Approvals**: WYSIWYG 2D drag-and-drop grid canvas with tile inspector and viewport previews (`desktop`/`tablet`/`mobile`/`eink`), global offline `Ctrl+K`/`Cmd+K` Command Palette, and structured `ToolName`/`ToolArgs` (`<= 8192 B`) preview inside the compact approval banner.
  - **Telemetry, Fleet & Ops Console**: Telemetry history query cap raised `300 -> 600` with `1M`/`5M`/`15M`/`1H` range chips, downsampling, and crosshair readout; fleet triage summary filters, `COMPACT`/`DETAILED` density toggle, and `RESUME` copy-context; shared `BuildDoctorReport` (`internal/app/doctor.go`), redacted `LogRing` + `TeeHandler` (`internal/infra/security/logring.go`), `/admin/v1/{doctor,logs}`, `ops:admin`-gated `/api/v1/ops/{doctor,logs}`, and tabbed `DOCTOR` / `AUDIT LOGS` / `E-INK SIM` panel.
  - **Mirror, E-Ink & Power-User Controls**: Mirror display-topology strip, `ZERO-VIDEO` toggle, and desktop/tablet collapsible split pane; E-Ink `quad` 4-quadrant digest (`<= 90 KB`, `<= 16` colors), 2-color `bw` palette, and time-of-day `playlist` mode; offline 42-icon searchable SVG picker & 7-category action tree; `PageFolder` grouping/reordering with unclipped mobile folder menu; bounded notification history drawer (`100` entries) and sandboxed drag-and-drop file overlay (`50 MiB` cap).
- **Repository Governance & CI/CD Hardening**:
  - Added root `SECURITY.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SUPPORT.md`, `GOVERNANCE.md`, `MAINTAINERS.md`, `.editorconfig`, `.gitattributes`, `.github/CODEOWNERS`, `.github/PULL_REQUEST_TEMPLATE.md`, structured GitHub Issue Forms (`bug_report.yml`, `feature_request.yml`, `compatibility_report.yml`, `config.yml`), and `.github/release.yml` automated release notes.
  - Expanded `.github/workflows/ci.yml` with `static-checks` (`gofmt`, `go mod verify`, shell syntax & `shellcheck --severity=error`, version parity, zero-CDN audit), `apksigner verify` + Docker output cleanup/chown in `android-apk`, and unified `CI Gate` aggregator job; added `govulncheck` and `apksigner verify` to `.github/workflows/release.yml` and labels to `.github/dependabot.yml`.
- **20-Feature Expansion across Modern (`/app/`), Legacy ES5 (`/legacy/`), Pure-Go E-Ink, MCP, and CLI**:
  - **16 New Canonical Widget Types** (`dial`, `tally_vu`, `safety_switch`, `control_strip`, `fleet_swimlane`, `git_status`, `meeting_bar`, `snippet_vault`, `beacon`, `mirror_watch`, `split_flap`, `glyph_matrix`, `core_matrix`, `obs_scene`, `scene_bridge`, `wol`) bringing the registry to 33 types with full `/legacy/` strict-ES5 parity.
  - **Tactile & Studio Controls**: Rotary dial modes (`volume`, `timeline`, `zoom`, `brightness`, `windows`), monitor-only `AudioPeakProvider` (`GET /api/v1/audio/peak`, Linux PulseAudio `.monitor`, Windows `IAudioMeterInformation` render endpoint, zero-capture macOS stub) + `ON AIR`/`ON CALL`/`MUTED` tally perimeter, 2-step `safety_switch` (`ARMED`), active-window `control_strip`, and synthesized Web Audio soundpack.
  - **AI Fleet, Productivity & Engineering**: SQLite WAL `agent_usage` daily token/USD cost tracking (`GET /api/v1/agents/budget`), read-only `git_status` (`GET /api/v1/git/status` with `GIT_OPTIONAL_LOCKS=0`), `.ics` + SSRF-validated CalDAV `meeting_bar` + Pomodoro low-priority notification batching (`GET /api/v1/calendar/next`, `POST /api/v1/focus/pomodoro`), `snippet_vault` (`POST /api/v1/snippets/{id}/inject` with `ARMED` guard on shell snippets) + ephemeral QR Share (`POST /api/v1/share/qr`, `GET /api/v1/share/{token}`), and build/test `beacon` (`POST /admin/v1/beacon`).
  - **Visual Craft & Ambient Mode**: `?crop=x,y,w,h` sub-rect cropping on MJPEG/snapshot/WebRTC (`mirror_watch`), Solari `split_flap` board, `16x16` `glyph_matrix` sprite engine, per-core `core_matrix` LED wall, `.cyberdeck-theme.json` Theme Studio (`POST /api/v1/theme/validate`), sanitized Export Deck Cards (`GET /api/v1/deck/card.svg`, `GET /api/v1/deck/card.png`), and multi-slide Ambient OLED carousel.
  - **Integrations, Multi-Host Fleet & Onboarding**: Pure-Go OBS WebSocket v5 client, LAN-only pure-Go MQTT v3.1.1 bridge with DNS-rebinding defense, UDP Wake-on-LAN (`POST /api/v1/wol/wake`), TOFU-pinned Multi-Host Fleet proxy (`/api/v1/fleet/*`), and ephemeral loopback first-run onboarding wizard (`/admin/v1/onboard`).
  - **4 New MCP Tools & E-Ink Parity**: `cyberdeck_set_glyph`, `cyberdeck_set_beacon`, `cyberdeck_get_budget`, and `cyberdeck_set_focus`; E-Ink `/api/v1/render/frame.png` now renders `[IN MEETING]`, `ON AIR`, `16x16` `glyph_matrix`, `split_flap` rows, `DailyBudget`, and `core_matrix` grids within `<= 90 KB`.
  - **New CLI Flags & Subcommands**: `--demo` (synthetic telemetry bundle + ephemeral state dir), `--open-onboarding`, `install-hooks <claude|codex|gemini>`, `hook-event`, `status --short`, `tui` (pure-Go ANSI dashboard), and `watch -- <cmd>`.
  - **Verification**: Expanded `scripts/verify_features.sh` to cover the full 20-feature API, `--demo`, and CLI subcommand matrix.
- Structured machine-readable `code` field on HTTP API error responses (with internal `500` error scrubbing).
- Optimistic concurrency (`ETag` / `If-Match` returning `412 Precondition Failed`) on deck mutations.
- Atomic `Idempotency-Key` support on `POST /api/v1/notes` and `POST /admin/v1/backups/create`, rejecting control characters and protecting in-flight entries from eviction.
- `FeedCacheReader` and `ServiceProbeSetter` narrow interfaces, MCP `diskPercent` alias, and sharper TypeScript union types.
- Cross-artifact version consistency gate (`scripts/check-version.sh`) enforced in `scripts/verify.sh` and `.github/workflows/release.yml` (checks Go binaries, Windows PE metadata, `web/package*.json`, Android `versionName`/F-Droid changelog, and `CHANGELOG.md`).
- Version-controlled pre-commit hook (`.githooks/pre-commit`) for staged secret checks, `gofmt`, invariant enforcement, and version parity.

### Changed
- Go binaries now accept release versions via `-ldflags "-X main.version={{ .Version }}"` and propagate the runtime version into MCP `serverInfo` (defaulting to `dev`).
- Pinned `go-winres` to `v0.3.3` in `.goreleaser.yml` for reproducible Windows builds.
- Grouped weekly Dependabot updates and ignored breaking major bumps on the ES5 build toolchain (`typescript`, `@babel/core`, `@babel/preset-env`, `es-check`).
- Redesigned `README.md` and synced documentation (`RELEASING.md`, `BRAND.md`, `SECURITY.md`, `EVALUATION_GUIDELINES.md`, `RESEARCH_AND_ROADMAP.md`) with `v1.1.0`.

### Security
- Upgraded `golang.org/x/net` (`v0.50.0 -> v0.56.0`) and `golang.org/x/crypto` (`v0.48.0 -> v0.53.0`) to resolve reachable advisory `GO-2026-5942` (`dnsmessage.Message.Unpack` panic reachable via WebRTC `SetLocalDescription`), restoring green `govulncheck` CI.

### Fixed
- Drained PTY reader goroutines and WebSocket ping/writer goroutines before closing connections to eliminate close-race hazards.
- Bounded MCP JSON-RPC request bodies to 1 MiB (`io.LimitReader`) and replaced raw byte slicing in `cyberdeck_send_notification` with rune-safe UTF-8 truncation.
- **Stitch Design Critique Remediation**: Ported accessibility, contrast, safety-default, and redaction fixes across `/app/`, `/legacy/`, `/admin/v1/ui`, and `docs/deck/index.html` (`inert` background focus traps, `computeAccentFg` WCAG contrast calculation, safe-default `DENY` / armed-only crimson CTAs, `buildDoctorReport` state-dir masking, and strict ES5 legacy navigation/AOD parity).
- **Security & Durability Hardening (Phases 01–05)**: Enforced opening-frame PTY auth, strict `adminCSP` (`script-src 'self'`), per-IP pairing backoff, single-use QR shares, HTTP read/write deadlines, MQTT TLS, live WS/PTY revocation, CSRF checks, single deck lock, SSRF feed guards, hub resync, O(1) credential indexing, shared mirror broadcaster, fail-closed Android release APK signing, and spec/doc parity.
- Fixed `idempotencyStore.release()` leaving stale orphan keys in eviction order, and replaced unchecked `fmt.Sscanf` port parsing with `strconv.Atoi` validation.

## [1.1.0] - 2026-12-20

### Added
- N-Dot C-arc brand system with 5 switchable themes (Nothing OS 3.0 OLED purity, single-surface QS tiles, floating dot clock, and AOD/menu refinements).
- Multi-step macros, expanded MCP/agent fleet tools, and 4 pure-Go e-ink dashboard layouts (`hud`, `focus`, `agent`, `radar`).
- Android kiosk multi-packet UDP beacon discovery with strict 64-hex TOFU fingerprint autofill, API 28+ cleartext warnings, `>= 48dp` saved profile buttons, N-Dot C-arc launcher icon, and origin-pinned `CyberdeckNative.getAppVersion()`.
- Extended feature verification suite (`scripts/verify_features.sh`) integrated into CI and Release workflows.

### Changed
- Upgraded GitHub Actions workflows past Node 20 to Node 24 majors (`actions/checkout@v7`, `actions/setup-go@v7`, `actions/setup-node@v7`, `actions/upload-artifact@v7`, `goreleaser/goreleaser-action@v7`, `sigstore/cosign-installer@v4.1.4`).
- Split GoReleaser archives per binary family (`cyberdeck` and `cyberdeck-satellite`) with explicit `files: [LICENSE, README.md]` and switched Cosign signatures to v3 unified bundles (`checksums.txt.sigstore.json`).

### Fixed
- Avoided root-owned Android build directory permission failures during GoReleaser archive packaging by cleaning and chowning outputs inside Docker.

## [1.0.0] - 2026-12-20

### Added
- Initial stable release of Cyberdeck: Pure-Go (`CGO_ENABLED=0`) desktop daemon for Linux, Windows, and macOS plus optional ARM edge satellite (`cmd/cyberdeck-satellite`).
- Dual-listener trust boundary: Loopback Admin (`127.0.0.1`) guarded by per-launch `0600` secret (`X-Cyberdeck-Launch-Secret`) and Public LAN/Tailscale/`adb reverse` listener with mandatory pairing, Ed25519/TLS TOFU pinning, 9 least-privilege scopes, and `LOCKED -> ARMED` interlock.
- Authoritative reactive engine: multi-span widget grid, sticky widgets, cached reference-counted feedbacks, safe expression evaluator, triggers/collections, `/plugin/v1` host, and loopback MCP server.
- Pure-Go OS providers: telemetry, PulseAudio/PipeWire & WASAPI audio, MPRIS & SMTC media, active-window detection, Wayland/Win32/macOS input, MJPEG screen mirroring, POSIX/ConPTY terminal, feeds, and system tray.
- Three-tier web UI: framework-free TypeScript runtime, modern ES2020+ HUD + visual editor + admin console, strict ES5 legacy HUD (Android 4.4 / iOS 9–12, verified with `es-check es5`), and pure-Go e-ink PNG renderer (`/api/v1/render/frame.png`).
- Zero-AndroidX Java Android Kiosk APK (`minSdkVersion 19`, `targetSdkVersion 35`) with origin-pinned `CyberdeckNative` bridge and reproducible Docker build.
- CI/CD workflows, GoReleaser PE `VSVersionInfo` embedding (no UPX), SHA-256 checksums, release rollback workflow, and live E2E smoke tests.

### Security
- Bumped `go.mod` toolchain to `go 1.27.5` to remediate 18 Go stdlib advisories flagged by `govulncheck`.
- Remediated security review findings (H1–H4, M1–M6, L1–L3), enforced strict Android TOFU pinning (no blanket SSL bypass), added single-use `ARMED` interlock reset, and excluded `0.0.0.0`/`127.0.0.1` from pairing QR payloads.

## Archived (`origin/archive/v0.1`)

- **v0.1.2 (2026-12-20):** Defined `es5-gate` in release workflow, switched to `go.mod` Go version, and persisted `tls.crt`.
- **v0.1.1 (2026-12-20):** ECDSA P-256 TLS certificate with local SANs and compact terminal QR code.
- **v0.1.0 (2026-12-20):** Initial prototype archive prior to the `v1.0.0` greenfield architecture.

[Unreleased]: https://github.com/nawaznotnatty/cyberdeck/compare/v1.2.0...HEAD
[1.2.0]: https://github.com/nawaznotnatty/cyberdeck/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/nawaznotnatty/cyberdeck/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/nawaznotnatty/cyberdeck/releases/tag/v1.0.0
