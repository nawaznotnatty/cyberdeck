# Phase 1: Spec, Checklist & Contract Parity - Context

**Gathered:** 2026-12-22
**Status:** Ready for planning

<domain>
## Phase Boundary

Reconcile `docs/EVALUATION_GUIDELINES.md`, `docs/PROTOCOL.md`, `docs/SECURITY.md`, `docs/RESEARCH_AND_ROADMAP.md`, `CLAUDE.md`, and stale code comments/blank assignments with the live `v1.1.0` + `[Unreleased]` codebase and locked ADRs `0001`–`0006`.
</domain>

<decisions>
## Implementation Decisions

### Decided autonomously
- [Docs Parity] Q: "How to reflect recent commits `57fa1d5`–`21330c9` vs the earlier `48a8924` roadmap snapshot?" → Selected: "Verify every requirement against live HEAD and only mutate docs/code that still diverge" — avoids reverting or duplicating already-landed fixes.
- [Dead Assignments] Q: "How to handle `mirror_linux.go` blank assignments?" → Selected: "Remove unnecessary `_ = maxWidth` (downscaling arrives in Phase 3 `PERF-04`) and check `tmp.Close()` error explicitly" — local two-line cleanup with zero API change.
- [Stale Comments] Q: "What wording should replace `Milestones 2-7` and `Milestone 4` comments?" → Selected: "Neutral subsystem descriptions matching live wiring" — trivial comment-only edits.
- [CLAUDE.md Scope] Q: "How to update widget and MCP counts in `CLAUDE.md`?" → Selected: "Update both the table/count to 33 widget types (grouped by live renderer) and 13 MCP tools while keeping all 7 section headings intact for `internal/releasecheck`" — preserves contract test assertions.

### the agent's Discretion
All doc formatting follows existing repository Markdown style.
</decisions>

<code_context>
## Existing Code Insights

### Already Fixed Prior to Phase 1 Execution
- `MCPTokenHeader` no longer exists anywhere in the repo.
- `Deck.Theme` comment in `internal/domain/models.go:101` already reads `dark | light | braun | field | eink`.
- `internal/providers/mirror/mirror_linux.go` lines 77-79 no longer contain dead blank assignments (only `_ = maxWidth` at line 59 and `_ = tmp.Close()` at line 81 remain).

### Remaining Items Addressed in Phase 1
- `DOCS-01`: `docs/EVALUATION_GUIDELINES.md` missing R1–R7 endpoints, `If-Match`/`Idempotency-Key`, and `ADR 0002` Loopback Admin exemptions.
- `DOCS-02`: `docs/PROTOCOL.md` Section 6 missing `GET /api/v1/notes` and `POST /api/v1/notes`; `PROTOCOL.md` Section 1 and `docs/SECURITY.md` missing explicit `/plugin/v1/*` under `X-Cyberdeck-Launch-Secret`.
- `DOCS-03`: `docs/RESEARCH_AND_ROADMAP.md` §3 still marks shipped items #1, #2, #3, #5, #6 as unshipped; `CLAUDE.md` reports 17 widget types and 9 MCP tools instead of 33 and 13.
- `DOCS-04`: `internal/transport/server.go:154` (`Milestones 2-7`), `internal/transport/routes_public.go:311` (`Milestone 4`), `internal/providers/mirror/mirror_linux.go:59,81`.
</code_context>

<specifics>
## Specific Ideas
No specific requirements — open to standard approaches.
</specifics>

<deferred>
## Deferred Ideas
None — discussion stayed within phase scope.
</deferred>
