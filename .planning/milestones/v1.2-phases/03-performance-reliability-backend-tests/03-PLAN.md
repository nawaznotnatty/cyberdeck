---
phase: 03-performance-reliability-backend-tests
plan: 01
type: execute
wave: 1
depends_on: []
files_modified:
  - internal/domain/font5x7.go
  - internal/domain/clone.go
  - internal/domain/templates.go
  - internal/infra/store/store.go
  - internal/transport/hub.go
  - internal/providers/mirror/broadcaster.go
  - internal/providers/mirror/mjpeg.go
  - internal/providers/mirror/mirror_linux.go
  - internal/providers/streamdeck/protocol.go
  - internal/transport/eink.go
  - internal/providers/media/media_test.go
  - internal/providers/tray/tray_test.go
autonomous: true
requirements:
  - PERF-01
  - PERF-02
  - PERF-03
  - PERF-04
  - PERF-05
  - TEST-01
---

# Phase 3 Plan 01: Performance, Reliability & Backend Tests

## Tasks
1. Add `internal/domain/font5x7.go` and update `internal/providers/streamdeck/protocol.go` and `internal/transport/eink.go` to reuse `domain.Font5x7`.
2. Add structural `internal/domain/clone.go` (`CloneDeck`) and replace JSON round-trip `cloneDeck` in `internal/domain/templates.go` and `internal/infra/store/store.go`.
3. Add `credIndex` O(1) credential lookup in `internal/infra/store/store.go` and `state.resync` gap emission in `internal/transport/hub.go`.
4. Add ref-counted `FrameBroadcaster` + `DownscaleJPEG` in `internal/providers/mirror/broadcaster.go`, wire `StreamMJPEG` (`?display=`) and `mirror_linux.go`.
5. Add unit tests for `media` and `tray` (zero-coverage packages), `FrameBroadcaster`/`DownscaleJPEG`, `Hub` `state.resync`, and `Store` `credIndex`.
6. Run `go test -race -count=1 ./cmd/... ./internal/...`.
