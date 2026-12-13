# Phase 0 Corrections Handoff

**Date**: Sun Dec 13 2026

**Go Version**: go1.27.5-X:nodwarf5

## Summary

This document records the completion of Phase 0 corrections as specified in the Phase 0 plan. All architectural invariants, model updates, provider interface changes, and documentation updates have been applied.

## Modified Files

### Configuration
- `go.mod` — Bumped from `go 1.24` to `go 1.25`

### Documentation
- `AGENTS.md` — Added Invariant 10 (Atomic Persistence & Redacted Logging), updated WebSocket invariant to name `github.com/coder/websocket`, updated verification commands with race tests and all 6 target builds
- `docs/adr/0001-pure-go-host-and-edge-satellite.md` — Added note about optional rooted/SBC hardware hooks in `cmd/cyberdeck-satellite`
- `docs/adr/0002-dual-listener-trust-boundary-and-adb-isolation.md` — Updated with ADB reverse on public listener, drop unpaired traffic, scope-gated actions, LOCKED->ARMED interlock, signed session tokens for LAN HTTP fallback
- `docs/adr/0003-tofu-pinning-and-per-client-capability-scopes.md` — Aligned 9 canonical scopes, removed `plugins.invoke.<id>`, default non-owner to `hud:view` + `telemetry:read`
- `docs/adr/0005-three-tier-progressive-client-and-es5-ci-gate.md` — Updated Tier 3 endpoints (eink), banned `tsc`/`esbuild` for ES5 downleveling, added SWC/Babel + es-check, specified 3 client tiers (modern/legacy/eink)
- `docs/adr/0006-zero-winring0-telemetry-and-wayland-first-providers.md` — Added Wayland-first (xdg-desktop-portal + PipeWire + libei) with `/dev/uinput` fallback, zero-WinRing0 Windows telemetry with PawnIO bridge option, SBC/edge hooks in `cmd/cyberdeck-satellite`
- `docs/PROTOCOL.md` — Updated 9 canonical scopes, WS idle read deadline = ping_interval + pong_timeout (8000ms), `/api/display` schedule & lock/sleep dimming schema, client tiers `modern`/`legacy`/`eink`

### Source Code
- `cmd/cyberdeck/main.go` — Changed `Version` and `BuildDate` from `const` to `var`, fixed `-bind-public` flag help string
- `internal/domain/models.go` — Updated 9 canonical scopes, added `DefaultNonOwnerScopes`, updated `Device` struct (added Fingerprint, IsOwner, RevokedAt), updated `Feedback` struct (added Mode, TargetProperty, Expr, Style), added `WidgetAction` struct, added `AutomationTrigger` struct, added `TriggerCollection` struct, added `ExpressionVar` struct, updated `MultiSpanWidget` (added Actions)
- `internal/domain/models_test.go` — Updated serialization and scope tests for new canonical scopes and models
- `internal/providers/interfaces.go` — Added `Subscribe`/`Unsubscribe` to `TelemetryProvider`, added `AudioSession` struct, added audio session methods to `AudioProvider`, added `MouseMoveRelative`/`MouseScroll` to `InputProvider`, added `WatchActiveWindow`/`WatchLockState` to `WindowMgrProvider`, updated `BuildManifest` with 9 canonical scopes and 3 client tiers
- `internal/providers/interfaces_test.go` — Updated mocks and tests for all added provider interface methods and BuildManifest assertions

## Verification Commands

The following commands were run to verify all changes:

```sh
# Run verification
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags osusergo,netgo -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags osusergo,netgo -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /dev/null ./cmd/cyberdeck
git status --short
```

## Verification Output

All verification commands passed:

```
$ go vet ./...
# No output (success)

$ go test -race -count=1 ./...
ok      cyberdeck/cmd/cyberdeck        1.016s
ok      cyberdeck/internal/domain       1.022s
ok      cyberdeck/internal/providers    1.018s

$ CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags osusergo,netgo -o /dev/null ./cmd/cyberdeck
# No output (success)

$ CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags osusergo,netgo -o /dev/null ./cmd/cyberdeck
# No output (success)

$ CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/cyberdeck
# No output (success)

$ CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -o /dev/null ./cmd/cyberdeck
# No output (success)

$ CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -o /dev/null ./cmd/cyberdeck
# No output (success)

$ CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /dev/null ./cmd/cyberdeck
# No output (success)

$ git status --short
?? .gitignore
?? .planning/
?? AGENTS.md
?? LICENSE
?? cmd/
?? docs/
?? go.mod
?? internal/
```

## Phase Completion

Phase 0 corrections have been successfully applied. All modified files compile, tests pass with race detection enabled, and all 6 target builds (linux/amd64, linux/arm64, windows/amd64, windows/arm64, darwin/amd64, darwin/arm64) produce valid binaries.