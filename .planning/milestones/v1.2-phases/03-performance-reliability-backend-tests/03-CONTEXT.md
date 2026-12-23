# Phase 3: Performance, Reliability & Backend Tests - Context

**Gathered:** 2026-12-23
**Status:** Ready for planning

<domain>
## Phase Boundary

Close the remaining v1.2 runtime performance, reliability, deduplication, and zero-coverage Go package test gaps (`PERF-01`–`PERF-05`, `TEST-01`).
</domain>

<decisions>
## Implementation Decisions

### Decided autonomously
- [Hub Resync] Q: "How should `Hub.Publish` signal outbound 64-slot buffer overflow?" → Selected: "Track `dropped` count on `ClientSession` and enqueue a `state.resync` envelope `{dropped, latestSeq}` as soon as the session queue has room for >= 2 items" — zero blocking, tells slow clients to re-sync state instead of silently losing deltas.
- [Credential Index] Q: "How to eliminate linear device scanning in `Store.AuthenticateCredential`?" → Selected: "Maintain `credIndex map[string]string` (`hash -> deviceID`) rebuilt in `loadDevices`, `mutateDevicesLocked`, and `ImportBundle`, while retaining `subtle.ConstantTimeCompare`" — O(1) lookup without sacrificing constant-time verification.
- [Mirror Broadcaster] Q: "How should concurrent MJPEG viewers share captured frames?" → Selected: "Reference-counted `FrameBroadcaster` keyed by `(display, maxW, quality)` with shared `DownscaleJPEG` resize" — single capture loop per stream key, tears down cleanly when last viewer leaves.
- [Shared Helpers] Q: "Where should `Font5x7` and `CloneDeck` live?" → Selected: "`internal/domain/font5x7.go` (union of all glyphs from `eink.go` and `streamdeck/protocol.go`) and `internal/domain/clone.go` (structural deep copy, zero JSON round-trips)" — shared leaf package already imported by both consumers.
- [Zero-Coverage Tests] Q: "How to cover `media` and `tray` without requiring GUI/D-Bus in CI?" → Selected: "Test `Capability`, unsupported command error handling, headless `Run` cancellation, safe `SetStatus`, and `monochromeIconPNG` validity" — deterministic headless unit tests under `-race`.

### the agent's Discretion
Standard Go stdlib `image/jpeg` resizing keeps `CGO_ENABLED=0`.
</decisions>

<code_context>
## Existing Code Insights

### Already Fixed Prior to Phase 3 Execution
- `PERF-01` (partial): `handleWS` bounded 4-worker command pool (`maxWSCommandWorkers = 4`); active-window override stays ephemeral in memory.
- `PERF-02`: `FileDropHandler.ServeUpload` uses `ParseMultipartForm(2<<20)` + `defer r.MultipartForm.RemoveAll()`; `FirmwareStore.ResolveBinary` releases `RLock` before hashing.
- `PERF-03`: `feeds.Provider.Fetch` runs concurrently with bounded worker pool and singleflight coalescing; no hardcoded `127.0.0.1:53` probe fallback; `MetricStore.Record` prunes on coarse timer with `PRAGMA auto_vacuum=INCREMENTAL`; `Telemetry.Collect` scans all PIDs.
- `PERF-05`: `discovery.Advertiser` refreshes `DetectNetworks()` and omits Tailscale IPs on UDP beacons; `window_linux.go` cleans up D-Bus match signals; `audio_linux.go` reads real channel counts and resets dead sockets; `pty_unix.go` kills process groups (`SIGKILL -pid`).
- `TEST-01` (partial): `internal/providers/pty/pty_unix_test.go` already exists.

### Remaining Items Closed in Phase 3
- `PERF-01`: `Hub` `state.resync` on slow-client buffer overflow; `Store.credIndex` O(1) credential lookup.
- `PERF-04`: `FrameBroadcaster` + `DownscaleJPEG` shared by `StreamMJPEG` (honoring `?display=`) and `mirror_linux.go`.
- `TEST-01`: `internal/domain/font5x7.go`, `internal/domain/clone.go`, `internal/providers/media/media_test.go`, `internal/providers/tray/tray_test.go`.
</code_context>

<specifics>
## Specific Ideas
No specific requirements — open to standard approaches.
</specifics>

<deferred>
## Deferred Ideas
None — discussion stayed within phase scope.
</deferred>
