---
phase: 04-cross-platform-os-provider-parity-native-ci
verified: 2026-12-23T02:20:00Z
status: passed
score: 4/4 must-haves verified
---

# Phase 4: Cross-Platform OS Provider Parity & Native CI — Verification

- `PLAT-01`: PASSED (prior commit verified) — Linux `/dev/uinput` ioctls (`UI_SET_EVBIT`, `UI_DEV_SETUP`) and honest Wayland fallback to `uinput`/`ydotool`/`xdotool`.
- `PLAT-02`: PASSED — `input_windows.go` (`KEYBDINPUT`, `MOUSEEVENTF_MIDDLE*`, checked `SendInput`), `window_windows.go` (`EnumWindows`), and `hid_windows.go` (`CancelIoEx`) verified; added `AttachConsole(ATTACH_PARENT_PROCESS)` in `cmd/cyberdeck/root_windows.go` for `-H=windowsgui` CLI output; implemented LibreHardwareMonitor tree + flat HWiNFO JSON parsing in `internal/providers/telemetry/telemetry_common.go` with `bridge_test.go`.
- `PLAT-03`: PASSED — Added Apple Music (`Music`) fallback and `Seek` (`value`) in `internal/providers/media/media_darwin.go`; added 1-second deduplicated `Watch` polling in `internal/providers/window/window_darwin.go` and `internal/providers/window/window_windows.go`; Windows mirror/per-app WASAPI and Darwin `purego`/`goffi` limits remain honestly reported.
- `PLAT-04`: PASSED — Added `native-tests` (`windows-latest`, `macos-latest`) matrix job to `.github/workflows/ci.yml` (required by `ci-gate`) and pinned `govulncheck@v1.11.0` in both `ci.yml` and `release.yml`.

## Commands Verified
- `go test -race -count=1 ./internal/providers/telemetry/... ./internal/releasecheck/...` — PASS
- 8-target `CGO_ENABLED=0` cross-compile (`linux/amd64`, `linux/arm64`, `windows/amd64`, `windows/arm64`, `darwin/amd64`, `darwin/arm64`, `satellite linux/arm GOARM=7`, `satellite linux/arm64`) — PASS
