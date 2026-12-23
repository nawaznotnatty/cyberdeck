---
phase: 04-cross-platform-os-provider-parity-native-ci
plan: 01
type: execute
wave: 1
depends_on: []
files_modified:
  - cmd/cyberdeck/root_windows.go
  - internal/providers/telemetry/telemetry_common.go
  - internal/providers/telemetry/telemetry_test.go
  - internal/providers/media/media_darwin.go
  - internal/providers/window/window_darwin.go
  - internal/providers/window/window_windows.go
  - .github/workflows/ci.yml
  - .github/workflows/release.yml
autonomous: true
requirements:
  - PLAT-01
  - PLAT-02
  - PLAT-03
  - PLAT-04
---

# Phase 4 Plan 01: Cross-Platform OS Provider Parity & Native CI

## Tasks
1. Wire `AttachConsole(ATTACH_PARENT_PROCESS)` in `cmd/cyberdeck/root_windows.go` so `-H=windowsgui` CLI subcommands emit stdout/stderr on Windows terminals.
2. Parse LibreHardwareMonitor tree JSON and flat HWiNFO JSON readings in `internal/providers/telemetry/telemetry_common.go` and add unit test coverage.
3. Add Apple Music fallback and `Seek` (`value`) in `internal/providers/media/media_darwin.go`, and 1s deduplicated `Watch` polling in `window_darwin.go` and `window_windows.go`.
4. Add `native-tests` (`windows-latest`, `macos-latest`) matrix job to `.github/workflows/ci.yml` (wired into `ci-gate`) and pin `govulncheck@v1.11.0` in both `ci.yml` and `release.yml`.
5. Cross-compile all 6 desktop + 2 satellite `CGO_ENABLED=0` targets and run `go test -race -count=1 ./internal/providers/telemetry/... ./internal/releasecheck/...`.
