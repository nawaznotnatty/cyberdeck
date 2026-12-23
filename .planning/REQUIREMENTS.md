# Requirements: Cyberdeck

**Defined:** 2026-12-22
**Core Value:** One zero-cloud, zero-CGO binary that turns any desktop, tablet, phone, legacy WebView, or e-ink panel into an encrypted, least-privilege command deck and AI-agent cockpit over LAN, Tailscale, or USB `adb reverse`.
**Milestone:** v1.2 — Hardening, Parity & Edge Federation (builds on shipped `v1.1.0` + `[Unreleased]` baseline documented in `PROJECT.md`).

## v1.2 Requirements

Committed requirements for the active v1.2 milestone. Every requirement maps to exactly one roadmap phase and derives from `.planning/INGEST-CONFLICTS.md`, `.planning/intel/`, and `.planning/codebase/CONCERNS.md`.

### Spec, Checklist & Contract Parity

- [x] **DOCS-01**: `docs/EVALUATION_GUIDELINES.md` covers all `PROTOCOL.md` v1 R1–R7 endpoints (WebRTC mirroring, `dirty_rects`, starter templates, Ed25519 plugin signing, audio routing profiles, Stream Deck HID/import, local TRMNL OTA firmware, `If-Match`/`Idempotency-Key`) and reflects `ADR 0002` Loopback Admin auth exemptions (`GET`/`HEAD /admin/v1/ui`, `/admin/v1/onboard*`).
- [x] **DOCS-02**: `docs/PROTOCOL.md` Section 6 lists `GET /api/v1/notes` (`hud:view`) and `POST /api/v1/notes` (`macros:exec`) matching runtime routes (`internal/transport/routes_public.go:103,106`), and Section 1 + `docs/SECURITY.md` explicitly note `/plugin/v1/*` on the Loopback Admin Listener under `X-Cyberdeck-Launch-Secret` per `ADR 0002`.
- [x] **DOCS-03**: `docs/RESEARCH_AND_ROADMAP.md` §3 accurately distinguishes shipped R1–R7 capabilities (#1, #2, #3, #5, #6) from the sole remaining backlog item (#4 Satellite Edge Node Federation), and `CLAUDE.md` matches the live registry (`33` widget types, `13` MCP tools).
- [x] **DOCS-04**: Dead/stale symbols and comments are removed: unused `MCPTokenHeader` (`internal/infra/security/auth.go:36`), stale `Deck.Theme` comment (`internal/domain/models.go:99` missing `braun | field`), stale milestone comments (`internal/transport/server.go:155`, `internal/transport/routes_public.go:286`), and dead blank assignments (`internal/providers/mirror/mirror_linux.go:77-79`).

### Security & Durability Hardening

- [x] **SEC-01**: Open `/api/v1/ws` sessions enforce live device scopes on every incoming command (reading current device scopes or disconnecting the session on scope downgrade via `POST /admin/v1/devices/:id/scopes`).
- [x] **SEC-02**: Daemon enables `pluginHost.SetRequireSignedMacrosExec(true)` by default (with an explicit local-dev opt-out flag), treats empty `Manifest.Actions` as allowing zero actions, rejects `/plugin/v1/events` for unregistered or disabled plugin IDs, and drains plugin worker goroutines via `sync.WaitGroup` + daemon shutdown context.
- [x] **SEC-03**: `SecretEscrow.Rotate()` performs a crash-safe two-phase swap (re-encrypting `secrets.enc.json` to temp before replacing `recovery.key`), `OpenSecretEscrow` / `loadOrCreateEd25519Key` / `loadOrCreateECDSAKey` fail closed on corrupt/unreadable key files (regenerating only on `os.ErrNotExist`), and first-boot logging omits `recovery_key` from `slog` in favor of a `0600` file-path notice.
- [x] **SEC-04**: `POST /admin/v1/pairing/approve` atomically validates expiry and reserves the pending pairing request before persisting the device (rolling back on race/conflict), `PairManager.pending` evicts resolved entries on a short TTL with a bounded cap, and per-IP exponential backoff replaces hard 30s LAN-wide pairing lockouts.
- [x] **SEC-05**: `If-Match` precondition checks execute inside a single `store.UpdateDeck` critical section (eliminating dual `Server.deckMu` interleaving), backup restore/`Import` trigger `Engine.RecomputeCachedState`, `ArmManager.Disarm`, and `Hub.DisconnectDevice` for revoked/removed devices (with dependent icon/escrow artifacts committed before `deck.json`), and `AddNote`/`Import` truncate text on valid UTF-8 rune boundaries.
- [x] **SEC-06**: `security.RedactingHandler` redacts JSON-quoted inline secrets (e.g., `{"pin":"..."}`), `private_key`/`pair_pin`/`pin_code`, and recursively inspects `slog.Any` maps/slices/structs; `onboarding.go` eliminates `innerHTML` concatenation via safe DOM APIs; QR text share tokens default to `singleUse`; and `http.NewResponseController` applies read/write deadlines to non-streaming routes.
- [x] **SEC-07**: Feeds/Radar SSRF guards reuse resolved-IP pinning on both initial `probeService` targets and HTTP redirects (blocking metadata `169.254.169.254`, loopback, link-local, multicast), `queryReadOnlyBridge` caps reads with `io.LimitReader`, `runGitReadOnly` passes `-c core.fsmonitor=false -c core.pager=cat -c diff.external=` + `--no-ext-diff --no-textconv` and refuses omitted `widgetId` CWD fallback, Stream Deck Marketplace import strips active SVG elements/attributes, MQTT client adds optional `mqtts://`/`tls://` support, and unchecked `RandomHex`, SSE `fmt.Fprintf`, and `metrics.Record` errors are handled.
- [x] **SEC-08**: Automated security and fault-injection regression tests verify `SEC-01`–`SEC-07` failure paths (live WS scope downgrade, unsigned plugin denial, mid-rotation escrow failure, corrupt key fail-closed, pending eviction, JSON-quoted secret redaction, and SSRF initial/redirect blocking).

### Performance, Reliability & Backend Tests

- [x] **PERF-01**: `handleWS` executes non-trivial commands through a bounded per-connection worker pool so slow macros cannot stall `ping`/`pong` keepalive deadlines (25s), `Hub` emits a sequence-gap resync event on outbound 64-slot buffer overflow, active-window page overrides stay ephemeral in memory instead of rewriting `deck.json`, and `Store.AuthenticateCredential` uses a SHA-256 hash index.
- [x] **PERF-02**: `FileDropHandler.ServeUpload` streams directly to a temp file in `DropDir` with `defer r.MultipartForm.RemoveAll()`, `RunMacro` and `runGitReadOnly` cap stdout/stderr during execution via bounded writers, and `FirmwareStore.ResolveBinary` avoids full-file SHA-256 re-hashing under `RLock`.
- [x] **PERF-03**: `feeds.Provider.Fetch` runs independent upstream feeds concurrently with singleflight coalescing, default probe list starts empty (no hardcoded `tcp://127.0.0.1:53`, explicit empty state shown in Service Radar UI), SQLite `metrics.db` prunes on a coarse timer with `PRAGMA auto_vacuum=INCREMENTAL`, and `Telemetry.Collect` scans all PIDs (not only `procs[:80]`) before selecting top processes.
- [x] **PERF-04**: Screen mirroring shares a ref-counted frame broadcaster keyed by `(display, maxW, quality)` with `maxWidth` downscaling (removing per-viewer full-res subprocess forks and X11 `/tmp` round-trips) and honors the `display` parameter across snapshot, MJPEG, and WebRTC endpoints.
- [x] **PERF-05**: `discovery.Advertiser` refreshes `DetectNetworks()` periodically and binds UDP `:9445` beacons only to private LAN interfaces without disclosing Tailscale IPs; `window_linux.go` reconnects Hyprland IPC and removes D-Bus match signals on exit; `audio_linux.go` reads real sink-input channel count and resets dead sockets on error; PTY teardown kills Unix process groups (`SIGKILL -Pid`) and Windows Job Objects.
- [x] **TEST-01**: Unit tests cover the three zero-coverage Go packages (`internal/providers/pty`, `internal/providers/media`, `internal/providers/tray`), duplicated `font5x7` maps are consolidated into one shared Go source, and structural `cloneDeck` helpers replace error-discarding JSON round-trip cloning.

### Cross-Platform OS Provider Parity & Native CI

- [x] **PLAT-01**: Linux `/dev/uinput` initializes virtual devices via `UI_SET_EVBIT`/`UI_SET_KEYBIT`/`UI_SET_RELBIT`/`UI_DEV_SETUP`/`UI_DEV_CREATE` with arch-safe `input_event` layout and key/text support, and `input_linux.go` validates `/dev/uinput`, `ydotool`, and `xdotool` accurately before reporting Wayland portal `Available: true`.
- [x] **PLAT-02**: Windows `input_windows.go` dispatches `KEYBDINPUT`, `MOUSEEVENTF_MIDDLE*`, and checks `SendInput` return count; `window_windows.go` matches target apps via `EnumWindows`; `hid_windows.go` uses overlapped I/O + `CancelIoEx` + `WaitGroup`; `queryReadOnlyBridge` parses LibreHardwareMonitor/HWiNFO JSON fields; and Windows CLI subcommands attach parent console handles (`AttachConsole(ATTACH_PARENT_PROCESS)`) or provide a console companion binary.
- [x] **PLAT-03**: Cross-platform desktop parity advances within `CGO_ENABLED=0` limits: Windows screen capture backend (or verified diagnostic fallback), Windows per-app WASAPI session volume/mute, macOS Apple Music + `value` media handling, macOS/Windows `Watch` active-window polling, and honest `/api/v1/capabilities` + `--doctor` reporting where Darwin `purego`/`goffi` `_cgo_init` limits apply.
- [x] **PLAT-04**: `.github/workflows/ci.yml` executes Go unit tests on `windows-latest` and `macos-latest` alongside `ubuntu-latest`, and `govulncheck` is pinned to an explicit release tag in both `ci.yml` and `release.yml`.

### Web Quality, Android Kiosk Hardening & Release Signing

- [x] **WEB-01**: Silent empty `catch (_e) {}` blocks and `any` annotations across `web/modern/`, `web/legacy/`, and `web/runtime/` are replaced with discriminated unions and bounded debug/error handling; `armToken` moves from PTY WS query strings into the opening WebSocket frame; HTTPS modern clients prefer `HttpOnly` cookies; and inline scripts in `admin_ui.go`/`onboarding.go` move to static assets allowing strict `adminCSP` without `'unsafe-inline'`.
- [x] **WEB-02**: Automated zero-framework frontend unit tests verify `web/runtime/` (3-tier `WS -> SSE -> XHR` fallback, widget sanitizer, chart capping, `localStorage` corruption recovery, WebRTC `"CM"` chunk reassembly) and run inside `npm --prefix web run verify` alongside `tsc --noEmit`, `es-check es5`, and `check-legacy-css.mjs`.
- [x] **ANDR-01**: Android Kiosk stores `{url, certFp}` per saved profile in `ProfileList` (replacing global `KEY_PINNED_FP`), prompts explicit confirmation before adopting an unauthenticated UDP beacon `certFp`, locks `activeBeaconSocket` in `startBoundedDiscovery`, checks `failingUrl.equals(lastKnownWebUrl)` in legacy API 19–22 `onReceivedError`, and migrates `onBackPressed()` to `OnBackInvokedCallback` on API 33+.
- [x] **ANDR-02**: `clients/android/tests/OriginPinTest.java` and `clients/android/tests/KioskHelpersTest.java` are compiled and executed automatically in `scripts/verify.sh` and `.github/workflows/ci.yml`.
- [x] **REL-01**: `.github/workflows/release.yml` signs `cyberdeck-kiosk.apk` using persistent keystore secrets (failing release builds when `KEYSTORE_PATH` is unset, restricting ephemeral debug keystore strictly to local dev builds) so users can upgrade in place across releases.

### Satellite Edge Node Federation

- [x] **FED-01**: Paired `cmd/cyberdeck-satellite` nodes advertise local GPIO buttons, rotary encoders, sysfs battery/thermal telemetry, and DNS sinkhole status to the desktop host over TOFU-pinned `coder/websocket` (with HTTP poll fallback), preserving `ADR 0001` (`CGO_ENABLED=0`, `linux/arm` GOARM=7 + `linux/arm64`, root/sysfs isolated to satellite).
- [x] **FED-02**: Paired satellites subscribe to host telemetry, beacon, and alert envelopes under least-privilege scopes (`hud:view`, `telemetry:read`) and terminate immediately upon host device revocation or scope downgrade.
- [x] **FED-03**: Authenticated satellite hardware button and rotary-encoder events route into desktop host macro/command dispatch under explicit scope checks, enforcing single-use `ARMED` interlock tokens for any high-risk action.
- [x] **FED-04**: Desktop host API and both UIs (`/app/` modern and `/legacy/` strict ES5, zero CSS Grid/`aspect-ratio`/`backdrop-filter`) display connected satellite node health and recent hardware events, verified end-to-end in `scripts/verify_features.sh`.

## Deferred / Future (Post-v1.2)

Acknowledged items not committed to v1.2:

- **SIGN-01**: Windows Authenticode (SignPath Foundation) and macOS codesign/notarization wired into `.goreleaser.yml` (depends on external OSS signing eligibility / Apple Developer account).
- **ARCH-01**: Decompose remaining >1,000-line files (`web/modern/styles.css`, `web/legacy/legacy_ext.ts`, `internal/app/engine_commands.go`, `MainActivity.java`, `internal/domain/templates.go`, `web/modern/transport.ts`, `cmd/cyberdeck/main.go`, `internal/transport/eink.go`, `internal/transport/routes_public.go`) and decouple `internal/app` from `internal/transport` types.
- **KEY-01**: Optional OS keyring storage for `recovery.key` (D-Bus Secret Service / Win32 DPAPI / macOS Security CLI) and encrypted backup export bundles.
- **DEPS-01**: Replace unmaintained `github.com/skip2/go-qrcode` pseudo-version and track upstream `goffi`/`purego` Darwin `_cgo_init` resolution.
- **NET-01**: IPv6 ICE candidates (`UDP6`/`TCP6`) for WebRTC mirroring and active mDNS PTR query responder.

## Out of Scope

| Feature | Reason |
|---------|--------|
| Cloud relay servers / hosted accounts / SaaS sync | Violates local-first zero-cloud architecture |
| Electron / Tauri / embedded Python or Node runtimes | Violates Pure-Go `CGO_ENABLED=0` single binary (`ADR 0001`) |
| Kernel-mode sensor or display drivers (`WinRing0*.sys`) | Explicitly banned (`AGENTS.md` Rule 3, `ADR 0001`) |
| `github.com/gorilla/websocket` | Explicitly banned (`AGENTS.md` Rule 2, `ADR 0003`) |
| Unauthenticated WS/WebRTC signaling or implicit `adb reverse` trust | Violates dual-listener boundary & mandatory pairing (`ADR 0002`) |
| Auto-granting `ops:admin`/`terminal:pty` or single-tap shell macros | Violates least-privilege & `ARMED` interlock (`ADR 0002`) |
| CSS Grid, `aspect-ratio`, `backdrop-filter`, gradients, or ES6+ in `web/legacy/` | Breaks Android 4.4 / iOS 9–12 WebViews (`ADR 0004`) |
| UPX packing on Windows binaries | Explicitly banned (`AGENTS.md` Rule 8, `ADR 0001`) |
| AndroidX / Gradle / Maven in `clients/android/` | Breaks zero-dependency reproducible APK (`ADR 0006`) |
| External font or icon CDNs in embedded web bundles | Breaks offline-first operation (`docs/BRAND.md`) |

## Traceability

Every active v1.2 requirement maps to exactly one phase.

| Requirement | Phase | Status |
|-------------|-------|--------|
| DOCS-01 | Phase 1 | Complete |
| DOCS-02 | Phase 1 | Complete |
| DOCS-03 | Phase 1 | Complete |
| DOCS-04 | Phase 1 | Complete |
| SEC-01 | Phase 2 | Complete |
| SEC-02 | Phase 2 | Complete |
| SEC-03 | Phase 2 | Complete |
| SEC-04 | Phase 2 | Complete |
| SEC-05 | Phase 2 | Complete |
| SEC-06 | Phase 2 | Complete |
| SEC-07 | Phase 2 | Complete |
| SEC-08 | Phase 2 | Complete |
| PERF-01 | Phase 3 | Complete |
| PERF-02 | Phase 3 | Complete |
| PERF-03 | Phase 3 | Complete |
| PERF-04 | Phase 3 | Complete |
| PERF-05 | Phase 3 | Complete |
| TEST-01 | Phase 3 | Complete |
| PLAT-01 | Phase 4 | Complete |
| PLAT-02 | Phase 4 | Complete |
| PLAT-03 | Phase 4 | Complete |
| PLAT-04 | Phase 4 | Complete |
| WEB-01 | Phase 5 | Complete |
| WEB-02 | Phase 5 | Complete |
| ANDR-01 | Phase 5 | Complete |
| ANDR-02 | Phase 5 | Complete |
| REL-01 | Phase 5 | Complete |
| FED-01 | Phase 6 | Complete |
| FED-02 | Phase 6 | Complete |
| FED-03 | Phase 6 | Complete |
| FED-04 | Phase 6 | Complete |

**Coverage:**
- v1.2 requirements: 31 total
- Mapped to phases: 31
- Unmapped: 0 ✓

---
*Requirements defined: 2026-12-22*
*Last updated: 2026-12-22 after initial v1.2 brownfield roadmap definition*
