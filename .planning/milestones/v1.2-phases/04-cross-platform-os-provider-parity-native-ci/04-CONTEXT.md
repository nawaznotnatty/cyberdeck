# Phase 4: Cross-Platform OS Provider Parity & Native CI - Context

**Gathered:** 2026-12-23
**Status:** Ready for planning

<domain>
## Phase Boundary

Close the remaining v1.2 cross-platform OS provider parity and native CI gaps (`PLAT-01`–`PLAT-04`) within `CGO_ENABLED=0`.
</domain>

<decisions>
## Implementation Decisions

### Decided autonomously
- [Windows Console] Q: "How should `-H=windowsgui` CLI subcommands emit stdout/stderr on Windows terminals?" → Selected: "Call `kernel32.AttachConsole(ATTACH_PARENT_PROCESS)` in `cmd/cyberdeck/root_windows.go` `init()` when stdout is unattached and reopen `CONOUT$`/`CONERR$` only if `os.Stdout.Stat()` fails or returns invalid handle" — zero impact on redirected pipes or GUI launches.
- [Bridge Parsing] Q: "How should `queryReadOnlyBridge` extract LibreHardwareMonitor and HWiNFO readings?" → Selected: "Parse both flat HWiNFO-style JSON keys (`cpuTemp`, `gpuTemp`, `fanRpm`) and recursive LibreHardwareMonitor tree nodes (`Text`/`Value` with `°C`/`RPM` units) strictly into `TelemetryData` without touching any kernel driver" — zero new deps, preserves `AGENTS.md` Rule 3.
- [macOS Media] Q: "How should `media_darwin.go` support Apple Music and `Seek`?" → Selected: "Prefer Spotify if running, fall back to Apple Music (`Music`), and map `Seek` to `set player position to (player position + value)`" — clean single `osascript` flow with zero CGO.
- [Watch Polling] Q: "How should `window_darwin.go` and `window_windows.go` implement `Watch`?" → Selected: "1-second `time.NewTicker` polling `ActiveWindow` with deduplication and non-blocking send to `out`" — reliable under `CGO_ENABLED=0` without native hook runloops.
- [govulncheck Pin] Q: "Which release tag should pin `govulncheck` in CI and release workflows?" → Selected: "`v1.11.0` (verified live via `go list -m golang.org/x/vuln@latest`)" — reproducible security scanning.

### the agent's Discretion
`audio_windows.go` per-app writes and `mirror_windows.go` remain honestly diagnostic within `CGO_ENABLED=0` limits.
</decisions>

<code_context>
## Existing Code Insights

### Already Fixed Prior to Phase 4 Execution
- `PLAT-01`: Linux `/dev/uinput` ioctls (`UI_SET_EVBIT`, `UI_DEV_SETUP`), Wayland honest fallback to `uinput`/`ydotool`/`xdotool`.
- `PLAT-02` (partial): `input_windows.go` (`KEYBDINPUT`, `MOUSEEVENTF_MIDDLE*`, checked `SendInput` return count), `window_windows.go` (`EnumWindows`), `hid_windows.go` (`CancelIoEx` overlapped I/O).

### Remaining Items Closed in Phase 4
- `PLAT-02`: `cmd/cyberdeck/root_windows.go` `AttachConsole(ATTACH_PARENT_PROCESS)`; `internal/providers/telemetry/telemetry_common.go` LibreHardwareMonitor/HWiNFO JSON parsing + test.
- `PLAT-03`: `media_darwin.go` Apple Music + `Seek` `value`; `window_darwin.go` and `window_windows.go` `Watch` polling.
- `PLAT-04`: `.github/workflows/ci.yml` native `windows-latest`/`macos-latest` Go test matrix; pin `govulncheck@v1.11.0` in `ci.yml` and `release.yml`.
</code_context>

<specifics>
## Specific Ideas
No specific requirements — open to standard approaches.
</specifics>

<deferred>
## Deferred Ideas
None — discussion stayed within phase scope.
</deferred>
