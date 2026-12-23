# Milestones

## v1.2 Hardening, Parity & Edge Federation (Shipped: 2026-12-23)

**Phases completed:** 6 phases, 6 plans, 31/31 requirements verified
**Git range:** `21330c9..4993daf` (8 commits, `91 files changed, 4673 insertions(+), 506 deletions(-)`)
**Archive:** `.planning/milestones/v1.2-ROADMAP.md`, `.planning/milestones/v1.2-REQUIREMENTS.md`, `.planning/milestones/v1.2-MILESTONE-AUDIT.md`, `.planning/milestones/v1.2-phases/`

**Key accomplishments:**
- Reconciled `docs/EVALUATION_GUIDELINES.md`, `docs/PROTOCOL.md`, `docs/SECURITY.md`, `docs/RESEARCH_AND_ROADMAP.md`, and `CLAUDE.md` (33 canonical widgets, 13 MCP tools) with live R1–R7 contracts and `ADR 0002`, and cleaned stale comments/dead assignments (`de69b00`).
- Hardened runtime security with per-IP exponential pairing backoff, single-use QR text shares, non-streaming HTTP read/write deadlines, fail-closed `mqtts://`/`tls://` TLS 1.2+ support, and regression tests (`6fd6f07`).
- Added hub `state.resync` gap emission, O(1) indexed credential authentication, ref-counted shared mirror `FrameBroadcaster` + `DownscaleJPEG`, unified `domain.Font5x7` / `domain.CloneDeck`, and unit tests for `media` and `tray` (`271355c`).
- Added Windows `AttachConsole` and LibreHardwareMonitor/HWiNFO bridge parsing, macOS Music/Seek media fallback, macOS/Windows `Watch` active-window polling, native `windows-latest`/`macos-latest` CI jobs, and pinned `govulncheck@v1.11.0` (`f433cbe`).
- Moved PTY `armToken` into the opening WebSocket frame, tightened `adminCSP` to `script-src 'self'` via static `/admin/v1/ui.js` and `/admin/v1/onboard.js`, added `node:test` runtime tests, hardened Android predictive back + UDP beacon confirmation + CI Java tests, and made `release.yml` APK signing fail closed (`04b24a0`).
- Delivered bidirectional Satellite Edge Node Federation (`satellite.report`/`satellite.event`, `ARMED` macro routing, immediate scope-downgrade disconnect, modern + strict ES5 UI cards, and `verify_features.sh` E2E coverage) (`fc5124d`).
- Completed retroactive Phase 06 UI audit (`0354cbc`, initial 13/24 code-only) and remediated all 5 priority fixes plus shared `web/runtime/satellites.ts`, `field` `#F4F3EE` contrast (`14.36:1`), `.l-card-head:after` clearfix, and 6/6 `node:test` runtime tests (`4993daf`).

**Known Deferred Items / Notes:**
- Deferred post-v1.2: `SIGN-01` (Authenticode/notarization), `ARCH-01` (monolith splits & `app`->`transport` decoupling), `KEY-01` (OS keyring & encrypted backup exports), `DEPS-01` (`go-qrcode` replacement & `goffi`/`purego` Darwin `_cgo_init`), `NET-01` (WebRTC IPv6 ICE & mDNS PTR responder).
- Pending remote CI execution upon push: `native-tests` (`windows-latest`, `macos-latest`) and Docker `android-apk` build of `MainActivity.java`; persistent Android keystore GitHub Secrets must exist before cutting a release tag.

---
