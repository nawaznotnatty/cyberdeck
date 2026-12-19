# ADR 0005: Pure-Go OS Providers, SQLite WAL & Ambient E-Ink Renderer

- **Status:** Accepted
- **Date:** 2026-12-20

## Context
Every host subsystem must run without CGO across Linux, Windows, and macOS while cleanly advertising missing host features rather than crashing.

## Decision
1. **Persistence & Metric History:** Use atomic JSON writes (`validate -> temp file -> fsync -> rename`) for config/deck/device state, paired with a bounded in-memory ring buffer and pure-Go SQLite WAL (`modernc.org/sqlite`) for telemetry history.
2. **Telemetry:** Linux reads `/proc`, `/sys/class/hwmon`, DRM/battery sysfs, and optional Docker/Podman socket; Windows uses pure-Go Win32/user-space metrics plus optional read-only HTTP/JSON bridge for user-installed PawnIO LibreHardwareMonitor or HWiNFO; macOS uses safe user-space commands/`sysctl`.
3. **Audio & Media:** Linux uses pure-Go PulseAudio native protocol (compatible with `pipewire-pulse`) and D-Bus MPRIS (`github.com/godbus/dbus/v5`); Windows uses pure-Go WASAPI/COM interfaces (`syscall`) or `go-wca` if zero-CGO cross-compiles cleanly, with graceful fallback; macOS uses `osascript`/CoreAudio bridge.
4. **Input, Mirror, Window, PTY:** Implemented behind clean `internal/providers` interfaces with `_linux.go`, `_windows.go`, `_darwin.go` files. Unsupported runtime permissions (e.g., Wayland portal missing, `/dev/uinput` inaccessible, macOS Accessibility denied) degrade gracefully and emit actionable diagnostics in `--doctor` and `/api/v1/capabilities`.
5. **E-Ink / Ambient Renderer:** Pure-Go `image/draw` + embedded bitmap font (zero headless browser) produces `<= 90 KB`, `<= 16`-color dashboard PNGs at `/api/v1/render/frame.png` and TRMNL-compatible metadata at `/api/v1/display`.
6. **System Tray:** Wrapped behind `providers.Tray` using `github.com/gogpu/systray` (zero-CGO StatusNotifierItem D-Bus on Linux and `Shell_NotifyIconW` on Windows) with automatic fallback to `--headless` logging when no GUI session bus is available. On macOS, `tray_darwin.go` intentionally falls back to headless operation because `goffi/internal/fakecgo` (used by `gogpu/systray`) and `ebitengine/purego/internal/fakecgo` (used by `gopsutil/v4`) both emit `_cgo_init` under `CGO_ENABLED=0`, causing a linker duplicate-symbol error.

## Consequences
- Every target builds identically under `CGO_ENABLED=0`, and missing desktop privileges never crash the daemon.
