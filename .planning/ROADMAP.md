# Roadmap: Cyberdeck

## Milestones

- ✅ **v1.0 MVP** — Initial dual-listener daemon, 3-tier transport, ES5/modern UIs, E-Ink renderer, MCP, Android Kiosk (shipped 2026-12-20)
- ✅ **v1.1 Core Expansion** — N-Dot C-arc brand, 5 themes, multi-step macros, R1–R7 protocol contracts, 33 widgets, 13 MCP tools, P0–P3 UI modernization (shipped `v1.1.0` 2026-12-20 + merged `[Unreleased]` baseline on `main`)
- ✅ **v1.2 Hardening, Parity & Edge Federation** — Phases 1–6 (shipped 2026-12-23)

## Overview

Cyberdeck is a brownfield shipped codebase with all six locked ADRs (`0001`–`0006`) and `PROTOCOL.md` v1 R1–R7 contracts already live on `main`. This roadmap organizes the remaining real work from `.planning/INGEST-CONFLICTS.md`, `.planning/intel/`, and `.planning/codebase/CONCERNS.md` into six vertical, verifiable delivery phases: aligning specs/checklists and stale symbols, closing security and durability gaps, resolving runtime performance bottlenecks and zero-coverage Go packages, fixing OS-specific provider parity with native CI, hardening web/Android quality and release signing, and delivering Satellite Edge Node Federation.

## Phases

**Phase Numbering:**
- Integer phases (1, 2, 3): Planned milestone work
- Decimal phases (2.1, 2.2): Urgent insertions (marked with INSERTED)

- [x] **Phase 1: Spec, Checklist & Contract Parity** - Reconcile `EVALUATION_GUIDELINES.md`, `PROTOCOL.md`, `SECURITY.md`, `RESEARCH_AND_ROADMAP.md`, `CLAUDE.md`, and stale symbols/comments with live code and locked ADRs
- [x] **Phase 2: Security & Durability Hardening** - Close live WS scope revocation, signed-plugin default, escrow rotation, pairing race/DoS, single deck-lock, redactor, SSRF, and injection gaps with regression tests
- [x] **Phase 3: Performance, Reliability & Backend Tests** - Add non-blocking WS dispatch, streaming uploads, concurrent feeds, shared mirror broadcaster, dynamic discovery, PTY/window cleanup, and tests for zero-coverage Go packages
- [x] **Phase 4: Cross-Platform OS Provider Parity & Native CI** - Fix Linux `/dev/uinput`/Wayland and Windows input/window/HID/bridge/CLI paths, expand desktop parity within `CGO_ENABLED=0`, and run Go tests on Windows/macOS CI with pinned `govulncheck`
- [x] **Phase 5: Web Quality, Android Kiosk Hardening & Release Signing** - Tighten TS types/errors/auth cookies/CSP, add `web/runtime/` unit tests, enforce per-profile Android TOFU pinning + CI Java tests, and wire persistent APK release signing
- [x] **Phase 6: Satellite Edge Node Federation** - Connect `cmd/cyberdeck-satellite` GPIO/encoder/sensor nodes bidirectionally to the desktop host over TOFU-pinned `coder/websocket` with dual-tier web UI visibility

## Phase Details

### Phase 1: Spec, Checklist & Contract Parity
**Goal**: All specs, checklists, design references, and minor dead-code/comment artifacts match the live `v1.1.0` + `[Unreleased]` codebase and locked ADRs `0001`–`0006` as a single source of truth.
**Depends on**: Nothing (first v1.2 phase; builds on shipped `v1.1.0` baseline)
**Requirements**: DOCS-01, DOCS-02, DOCS-03, DOCS-04
**Success Criteria** (what must be TRUE):
  1. Operators reviewing `docs/EVALUATION_GUIDELINES.md` can verify every `PROTOCOL.md` v1 R1–R7 endpoint, `If-Match`/`Idempotency-Key`, and the `ADR 0002` Loopback Admin exemptions (`GET`/`HEAD /admin/v1/ui`, `/admin/v1/onboard*`).
  2. `docs/PROTOCOL.md` Section 6 documents `GET /api/v1/notes` and `POST /api/v1/notes` matching live routes, and both `PROTOCOL.md` Section 1 and `docs/SECURITY.md` document `/plugin/v1/*` on Loopback Admin under `X-Cyberdeck-Launch-Secret`.
  3. `docs/RESEARCH_AND_ROADMAP.md` §3 marks R1–R7 items #1, #2, #3, #5, and #6 as shipped (leaving only #4 Satellite Edge Node Federation open), and `CLAUDE.md` reports `33` widget types and `13` MCP tools.
  4. Unused `MCPTokenHeader`, stale `Deck.Theme` / milestone comments, and dead blank assignments in `mirror_linux.go` are removed, and `./scripts/verify.sh` + `internal/releasecheck` pass.
**Plans**: 1/1 complete

### Phase 2: Security & Durability Hardening
**Goal**: Runtime security, durability, and fail-closed invariants hold under concurrent mutations, scope revocations, disk faults, untrusted inputs, and unsigned plugin attempts.
**Depends on**: Phase 1
**Requirements**: SEC-01, SEC-02, SEC-03, SEC-04, SEC-05, SEC-06, SEC-07, SEC-08
**Success Criteria** (what must be TRUE):
  1. Revoking a scope on an open `/api/v1/ws` client immediately denies subsequent commands requiring that scope (or disconnects the session), and unsigned plugin manifests are denied `macros:exec` by default unless an explicit dev flag is set.
  2. Simulated write failure during `SecretEscrow.Rotate()` preserves the prior valid `recovery.key` + `secrets.enc.json` pair, corrupt key files fail startup instead of overwriting keys, and first-boot logs never print `recovery_key` to `slog` (even redacted).
  3. Concurrent `POST /admin/v1/pairing/approve` calls never orphan an active device, resolved `PairManager.pending` entries expire under a cap, and failed LAN pairing attempts apply per-IP backoff without locking out innocent peers.
  4. Concurrent `If-Match` deck/audio mutations serialize cleanly inside `store.UpdateDeck`, backup restore disconnects revoked devices and recomputes cached state, and multi-byte UTF-8 notes truncate cleanly on rune boundaries.
  5. JSON-quoted secrets and `slog.Any` maps are redacted, `onboarding.go` uses safe DOM creation without `innerHTML`, SSRF initial/redirect probes and unsafe `git` config hooks are blocked, active SVG tags are stripped on import, MQTT supports optional `mqtts://`/`tls://`, and regression tests pass under `go test -race -count=1 ./cmd/... ./internal/...`.
**Plans**: 1/1 complete

### Phase 3: Performance, Reliability & Backend Tests
**Goal**: Daemon networking, uploads, feeds, screen mirroring, discovery, and subprocess teardown stay responsive and leak-free under slow clients or multi-viewer load, with unit tests covering every Go provider package.
**Depends on**: Phase 2
**Requirements**: PERF-01, PERF-02, PERF-03, PERF-04, PERF-05, TEST-01
**Success Criteria** (what must be TRUE):
  1. Executing a slow macro over `/api/v1/ws` does not stall keepalive `ping`/`pong` processing, outbound hub drops emit a sequence-gap resync event, active-window switches do not rewrite `deck.json`, and device credential lookups use an indexed SHA-256 lookup.
  2. `FileDropHandler.ServeUpload` streams to disk without leaking `/tmp` multipart files, `RunMacro` and `runGitReadOnly` bound stdout/stderr during execution, and `FirmwareStore.ResolveBinary` serves downloads without re-hashing under `RLock`.
  3. Upstream feeds refresh concurrently with singleflight deduplication, an unconfigured deck renders an explicit empty Service Radar UI state (no false-positive `127.0.0.1:53` alert), SQLite pruning runs periodically with `INCREMENTAL` auto-vacuum, and `Telemetry.Collect` scans all running PIDs.
  4. Multiple mirror viewers share a single ref-counted, downscaled frame stream honoring the `display` selector across snapshot, MJPEG, and WebRTC endpoints.
  5. `discovery.Advertiser` tracks runtime interface changes without leaking Tailscale IPs on UDP beacons, Hyprland/PulseAudio/PTY teardown cleans up sockets and child process trees, `font5x7` has one shared Go source, `cloneDeck` avoids JSON round-trips, and `pty`, `media`, and `tray` packages have passing unit tests.
**Plans**: 1/1 complete
**UI hint**: yes

### Phase 4: Cross-Platform OS Provider Parity & Native CI
**Goal**: Linux and Windows input/window/HID/bridge/CLI paths function reliably without silent stubs, desktop feature parity degrades honestly within `CGO_ENABLED=0`, and CI validates tests natively across Linux, Windows, and macOS.
**Depends on**: Phase 3
**Requirements**: PLAT-01, PLAT-02, PLAT-03, PLAT-04
**Success Criteria** (what must be TRUE):
  1. On Linux, `/dev/uinput` initializes virtual pointer/keyboard devices cleanly via ioctls with arch-safe event framing, and Wayland hosts report accurate `Available` status rather than failing every `Inject()` call.
  2. On Windows, remote keyboard/text/middle-click input succeeds via `SendInput`, `FocusWindow` matches target applications via `EnumWindows`, Stream Deck HID closes without blocking/racing via overlapped I/O + `CancelIoEx`, `queryReadOnlyBridge` maps LibreHardwareMonitor/HWiNFO values, and CLI subcommands emit stdout/stderr reliably on Windows terminals.
  3. Desktop parity improvements (Windows mirror capture or verified fallback, Windows per-app WASAPI volume/mute, macOS Apple Music + `value`, macOS/Windows `Watch` polling) pass cross-compilation and report accurate diagnostics in `--doctor` and `/api/v1/capabilities`.
  4. `.github/workflows/ci.yml` executes green Go test jobs on `ubuntu-latest`, `windows-latest`, and `macos-latest`, and both `ci.yml` and `release.yml` invoke a pinned `govulncheck` release tag.
**Plans**: 1/1 complete

### Phase 5: Web Quality, Android Kiosk Hardening & Release Signing
**Goal**: Both web tiers, the zero-AndroidX Android Kiosk APK, and the release signing workflow enforce strict typing, safe auth/CSP defaults, automated test coverage, per-profile TOFU pinning, and upgrade-safe APK signatures.
**Depends on**: Phase 4
**Requirements**: WEB-01, WEB-02, ANDR-01, ANDR-02, REL-01
**Success Criteria** (what must be TRUE):
  1. Modern and legacy TypeScript eliminate silent empty `catch` blocks and untyped `any` hot paths, PTY WS sends `armToken` in the opening frame (not query string), HTTPS modern sessions rely on `HttpOnly` cookies, and `/admin/v1/ui` runs under strict `adminCSP` without `'unsafe-inline'`.
  2. `npm --prefix web run verify` executes automated unit tests covering `web/runtime/` fallback negotiation, sanitization, chart capping, `localStorage` recovery, and WebRTC `"CM"` chunk reassembly alongside `tsc --noEmit`, `es-check es5`, and `check-legacy-css.mjs`.
  3. Android Kiosk binds a separate `{url, certFp}` per saved profile, requires explicit confirmation before adopting a UDP beacon fingerprint, handles API 19–22 subresource errors without clearing bridge origin, guards `activeBeaconSocket` under lock, and supports API 33+ predictive back navigation.
  4. `scripts/verify.sh` and `.github/workflows/ci.yml` compile and pass `OriginPinTest.java` and `KioskHelpersTest.java`, and `.github/workflows/release.yml` fails closed if persistent release keystore secrets are missing (reserving ephemeral debug keystores strictly for local dev).
**Plans**: 1/1 complete
**UI hint**: yes

### Phase 6: Satellite Edge Node Federation
**Goal**: Paired `cmd/cyberdeck-satellite` ARM/SBC nodes act as federated hardware peripherals and ambient status endpoints connected bidirectionally to the desktop host over TOFU-pinned `coder/websocket`.
**Depends on**: Phase 2, Phase 5
**Requirements**: FED-01, FED-02, FED-03, FED-04
**Success Criteria** (what must be TRUE):
  1. A paired `cyberdeck-satellite` (`linux/arm` GOARM=7 or `linux/arm64`, `CGO_ENABLED=0`) advertises its local GPIO buttons, rotary encoders, sysfs battery/thermal telemetry, and DNS sinkhole state to the desktop host over TOFU-pinned `coder/websocket` (with HTTP poll fallback).
  2. The satellite receives scoped host telemetry, beacon, and alert envelopes (`hud:view`, `telemetry:read`) and disconnects immediately when revoked or downgraded from Loopback Admin.
  3. Pressing a satellite hardware button or turning a rotary encoder triggers authorized host macros/commands while still enforcing single-use `ARMED` interlock tokens for high-risk actions.
  4. Both `/app/` (modern) and `/legacy/` (strict ES5, zero CSS Grid/`aspect-ratio`/`backdrop-filter`) display connected satellite node health and recent events, verified end-to-end by `scripts/verify_features.sh`.
**Plans**: 1/1 complete
**UI hint**: yes

## Progress

**Execution Order:**
Phases execute in numeric order: 1 → 2 → 3 → 4 → 5 → 6

| Phase | Milestone | Plans Complete | Status | Completed |
|-------|-----------|----------------|--------|-----------|
| 1. Spec, Checklist & Contract Parity | v1.2 | 1/1 | Complete | 2026-12-22 |
| 2. Security & Durability Hardening | v1.2 | 1/1 | Complete | 2026-12-23 |
| 3. Performance, Reliability & Backend Tests | v1.2 | 1/1 | Complete | 2026-12-23 |
| 4. Cross-Platform OS Provider Parity & Native CI | v1.2 | 1/1 | Complete | 2026-12-23 |
| 5. Web Quality, Android Kiosk Hardening & Release Signing | v1.2 | 1/1 | Complete | 2026-12-23 |
| 6. Satellite Edge Node Federation | v1.2 | 1/1 | Complete | 2026-12-23 |

---
*Roadmap initialized: 2026-12-22*
