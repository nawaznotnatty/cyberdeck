# Doc Ingest Synthesis Summary

Entry point for downstream `gsd-roadmapper` consumption. Mode: `new` (`EXISTING_CONTEXT`: empty). Precedence: `ADR (0) > SPEC (1) > PRD > DOC (2)` per `.planning/ingest-manifest.yaml`.

## Document Counts by Type
- **Total classified:** 13 (0 `UNKNOWN`, 0 low-confidence)
- **ADR:** 6 (all `confidence: high`, all `locked: true`)
- **SPEC:** 4 (all `confidence: high`, all `precedence: 1`)
- **PRD:** 0
- **DOC:** 3 (`docs/HARDWARE_MOD.md` medium, `docs/RELEASING.md` medium, `docs/RESEARCH_AND_ROADMAP.md` high)

## Cross-Reference Cycle Detection
- **Graph nodes (in-set):** 13
- **In-set directed edges:** 1 (`docs/RESEARCH_AND_ROADMAP.md` → `docs/PROTOCOL.md`; all other `cross_refs` point to external code/config/asset paths)
- **Max DFS depth:** 2 (cap: 50)
- **Cycles detected:** 0

## Decisions Locked (6)
- `docs/adr/0001-pure-go-zero-cgo.md` — Pure-Go `CGO_ENABLED=0` across 6 desktop + `linux/arm` (`GOARM=7`), `-tags osusergo,netgo`, UID 0 refusal unless `--allow-root`, zero Windows kernel drivers, `go-winres` PE metadata, zero UPX
- `docs/adr/0002-dual-listener-security-tofu.md` — Dual-listener boundary, `X-Cyberdeck-Launch-Secret` (sole credential on `/mcp`; exempts `GET`/`HEAD /admin/v1/ui` and `/admin/v1/onboard*`), Ed25519 TLS TOFU, `autoApproveQR` safe-scope-only defaults, single-use `ARMED` interlock, HMAC-authenticated `--allow-legacy-http`
- `docs/adr/0003-websocket-coder-and-three-tier-transport.md` — `github.com/coder/websocket` exclusively (zero `gorilla/websocket`), `ping_interval + pong_timeout` read deadline, `WebSocket -> SSE -> XHR` negotiation
- `docs/adr/0004-strict-es5-legacy-pipeline.md` — Shared `web/runtime/`, ES2020+ `web/modern/`, strict ES5 `web/legacy/` (`es-check es5`, no CSS Grid/`aspect-ratio`/`backdrop-filter`/gradients), 5 switchable themes + `ThemePack` v1
- `docs/adr/0005-pure-go-os-providers-and-sqlite.md` — Atomic JSON + SQLite WAL (`modernc.org/sqlite`), pure-Go OS providers, `image/draw` E-Ink renderer (`<= 90 KB`, `<= 16` colors), `gogpu/systray` with macOS `tray_darwin.go` headless fallback
- `docs/adr/0006-plugins-mcp-and-android-kiosk.md` — `/plugin/v1` out-of-process plugins (`--safe` bypass), loopback JSON-RPC 2.0 `/mcp` (13 tools, `"2025-03-26"`, no SSE), zero-AndroidX Android Kiosk APK (`minSdk 19`, `targetSdk 35`), `cmd/cyberdeck-satellite`

## Requirements Extracted (0)
- No PRD documents were ingested; `requirements.md` contains 0 `REQ-*` entries per extraction discipline. Normative contracts live in `constraints.md` and `decisions.md`.

## Constraints Captured (32)
- **Total:** 32 entries from 4 SPECs (`docs/BRAND.md`: 4, `docs/EVALUATION_GUIDELINES.md`: 7, `docs/PROTOCOL.md`: 16, `docs/SECURITY.md`: 5)
- **By type:**
  - `protocol`: 11
  - `api-contract`: 6
  - `schema`: 2
  - `nfr`: 13

## Context Topics Captured (11)
- `docs/HARDWARE_MOD.md`: 3 topics (USB `adb reverse`, OTG power/data, battery longevity)
- `docs/RELEASING.md`: 4 topics (GoReleaser/Cosign policy, CI/`v*` release pipeline & rollback, WDSI/SignPath, Android APK/F-Droid)
- `docs/RESEARCH_AND_ROADMAP.md`: 4 topics (5-category ecosystem research, shipped `v1.1.0` M2–M5 summary, precedence-filtered post-M6 backlog, rejected invariant-conflicting concepts)

## Conflicts Summary
- **BLOCKERS:** 0
- **WARNINGS (competing variants):** 0
- **INFO (auto-resolved / transparency):** 10 (5 `SPEC > DOC` stale-backlog resolutions in `RESEARCH_AND_ROADMAP.md` §3 vs `PROTOCOL.md`, 2 `ADR > SPEC` precision resolutions for `ADR 0002`, 3 transparency notes on `page.select`, `EVALUATION_GUIDELINES.md` R1–R7 checklist lag, and `POST /api/v1/notes` table omission)

## Status
**READY** — 0 blockers, 0 competing variants; safe for downstream `gsd-roadmapper` routing.

## Classifier Metadata Note
Five classification JSON filenames use non-hash placeholder suffixes due to absent shell/hash tools in the classifier environment (`BRAND-docs.json`, `EVALUATION-GUIDELINES-00000000.json`, `PROTOCOL-docs.json`, `RELEASING-docs.json`, `RESEARCH-AND-ROADMAP-00000000.json`); all 13 `source_path` values resolved cleanly on disk and were read fresh.

## File Pointers
- Conflicts report: `.planning/INGEST-CONFLICTS.md`
- Locked decisions: `.planning/intel/decisions.md`
- Requirements: `.planning/intel/requirements.md`
- Constraints & specs: `.planning/intel/constraints.md`
- Context & guides: `.planning/intel/context.md`
