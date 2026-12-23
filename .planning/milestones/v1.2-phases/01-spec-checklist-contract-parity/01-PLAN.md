---
phase: 01-spec-checklist-contract-parity
plan: 01
type: execute
wave: 1
depends_on: []
files_modified:
  - docs/EVALUATION_GUIDELINES.md
  - docs/PROTOCOL.md
  - docs/SECURITY.md
  - docs/RESEARCH_AND_ROADMAP.md
  - CLAUDE.md
  - internal/transport/server.go
  - internal/transport/routes_public.go
  - internal/providers/mirror/mirror_linux.go
autonomous: true
requirements:
  - DOCS-01
  - DOCS-02
  - DOCS-03
  - DOCS-04
---

# Phase 1 Plan 01: Spec, Checklist & Contract Parity

## Tasks
1. Update `docs/EVALUATION_GUIDELINES.md` to cover all R1–R7 endpoints, `If-Match`/`Idempotency-Key`, and `ADR 0002` Loopback Admin exemptions (`GET`/`HEAD /admin/v1/ui`, `/admin/v1/onboard*`).
2. Update `docs/PROTOCOL.md` (Section 1 `/plugin/v1/*`, Section 6 `GET /api/v1/notes` and `POST /api/v1/notes`) and `docs/SECURITY.md` (Section 1 `/plugin/v1/*` under `X-Cyberdeck-Launch-Secret`).
3. Update `docs/RESEARCH_AND_ROADMAP.md` §3 (#1, #2, #3, #5, #6 marked shipped; only #4 Satellite Edge Node Federation open) and `CLAUDE.md` (33 widget types, 13 MCP tools).
4. Clean stale comments in `internal/transport/server.go:154`, `internal/transport/routes_public.go:311`, and dead blank assignments in `internal/providers/mirror/mirror_linux.go:59,81`.
5. Run `./scripts/verify.sh` and `go test -race -count=1 ./internal/releasecheck/...`.
