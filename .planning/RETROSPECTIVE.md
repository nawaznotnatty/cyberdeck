# Project Retrospective

*A living document updated after each milestone. Lessons feed forward into future planning.*

## Milestone: v1.2 — Hardening, Parity & Edge Federation

**Shipped:** 2026-12-23
**Phases:** 6 | **Plans:** 6 | **Requirements:** 31/31

### What Was Built
- Phase 1 (`de69b00`): Reconciled `docs/EVALUATION_GUIDELINES.md`, `docs/PROTOCOL.md`, `docs/SECURITY.md`, `docs/RESEARCH_AND_ROADMAP.md`, and `CLAUDE.md` (33 widgets, 13 MCP tools) with live R1–R7 contracts and `ADR 0002`, and cleaned stale comments/dead assignments.
- Phase 2 (`6fd6f07`): Per-IP exponential pairing backoff, single-use QR text shares, non-streaming HTTP read/write deadlines, fail-closed `mqtts://`/`tls://` TLS 1.2+ support, and regression tests.
- Phase 3 (`271355c`): Hub `state.resync` gap emission, O(1) indexed credential auth, ref-counted shared mirror `FrameBroadcaster` + `DownscaleJPEG`, unified `domain.Font5x7` / `domain.CloneDeck`, and unit tests for `media` and `tray`.
- Phase 4 (`f433cbe`): Windows `AttachConsole` and LibreHardwareMonitor/HWiNFO bridge parser, macOS Music/Seek fallback, macOS/Windows `Watch` polling, native `windows-latest`/`macos-latest` CI jobs, and pinned `govulncheck@v1.11.0`.
- Phase 5 (`04b24a0`): Opening-frame PTY `armToken` auth, strict `adminCSP` (`script-src 'self'`) via `/admin/v1/ui.js` and `/admin/v1/onboard.js`, `node:test` runtime test suite, Android predictive back + beacon confirmation + CI Java tests, and fail-closed APK release signing.
- Phase 6 (`fc5124d`, UI audit `0354cbc`, UI remediation `4993daf`): Bidirectional Satellite Edge Node Federation (`satellite.report`/`satellite.event`, `ARMED` macro routing, scope-downgrade disconnect, modern + strict ES5 cards), shared `web/runtime/satellites.ts` helpers, `field` `#F4F3EE` contrast (`14.36:1`), keyed DOM patching, `aria-live="polite"` announcements, and `verify_features.sh` E2E verification.

### What Worked
- Auditing every requirement against live `HEAD` before editing avoided duplicating or reverting fixes from baseline commits `57fa1d5`..`21330c9`.
- Extracting shared pure ES5-safe runtime modules (`web/runtime/mirror-frame.ts`, `web/runtime/satellites.ts`) enabled fast `node:test` unit tests while keeping `/app/` and `/legacy/` behavior aligned.
- Running a retroactive `gsd-ui-auditor` pass (`06-UI-REVIEW.md`, initial 13/24) caught real legacy CSS inheritance (`.l-muted`), stale-state/reconnect gaps, and ultrawide/mobile wrapping defects before tagging `v1.2`.

### What Was Inefficient
- Phases 1–6 omitted `XX-SUMMARY.md` files during inline `/gsd-autonomous` execution, so `gsd_run query milestone.complete` reported `tasks: 0` and empty auto-extracted `accomplishments` (populated manually from `VERIFICATION.md` and git history).
- Deferring UI review until after all 6 phases required a follow-up UI remediation commit (`4993daf`) right before archival.
- Local environment lacked Docker Android SDK and Windows/macOS runners, leaving `MainActivity.java` compilation and `native-tests` pending push.

### Patterns Established
- `adminCSP` enforces `script-src 'self'` with secret-free static admin JS assets (`/admin/v1/ui.js`, `/admin/v1/onboard.js`) and HTML-escaped `data-*` attributes.
- `/api/v1/pty/ws` validates `armToken` in the opening `pty.auth` WS frame and returns `403` on plain non-upgrade HTTP requests without an `armToken`.
- Shared pure TypeScript helpers under `web/runtime/` stay ES5-compatible and are covered by zero-framework `node:test` suites inside `npm --prefix web run verify`.
- Satellite node UI cards use keyed DOM patching, separate `.sr-only` `aria-live="polite"` status announcers, `lastSeenAt` staleness (`STALE` > 45s), and crimson `LOW`/`HOT` threshold pairing.

### Key Lessons
1. Always write concise `XX-SUMMARY.md` files during autonomous execution so downstream `init.manager`, `ui-review`, and `milestone.complete` tooling extract metrics and accomplishments automatically.
2. Run `/gsd-ui-review` immediately after any UI-touching phase (and verify legacy CSS inheritance carefully — parent `.l-muted` silently overwrites unstyled row children).
3. When deferring WS auth checks to an opening frame, explicitly guard non-upgrade HTTP probes so unauthenticated requests return `403` rather than `426`.

### Cost Observations
- Execution ran autonomously in Antigravity with a dedicated `gsd-ui-auditor` subagent pass for Phase 06.
- Exact token/model percentages were not tracked per phase.

---

## Cross-Milestone Trends

### Process Evolution

| Milestone | Phases | Plans | Key Change |
|-----------|--------|-------|------------|
| v1.2 | 6 | 6 | Brownfield HEAD-audit before edits, zero-framework `node:test` runtime suite, retroactive `gsd-ui-auditor` review prior to archival |

### Cumulative Quality

| Milestone | Web Runtime Tests | Android Helper Tests | Go Packages Verified (`-race`) |
|-----------|-------------------|----------------------|-------------------------------|
| v1.2 | 6/6 (`node:test`) | 2 (`OriginPinTest`, `KioskHelpersTest`) | All `cmd/` + `internal/` packages green |

### Top Lessons (Verified Across Milestones)

1. Verify live `HEAD` before implementing roadmap items in brownfield repos to prevent duplicating already-shipped fixes.
2. Keep pure formatting/protocol logic in `web/runtime/` so modern and strict ES5 legacy UIs share one tested implementation.
