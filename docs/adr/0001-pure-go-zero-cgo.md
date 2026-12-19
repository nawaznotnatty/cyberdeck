# ADR 0001: Pure-Go Single Binary (`CGO_ENABLED=0`) & Target Constraints

- **Status:** Accepted
- **Date:** 2026-12-20

## Context
Cyberdeck must ship as a single zero-dependency desktop binary across Linux (`amd64`, `arm64`), Windows (`amd64`, `arm64`), and macOS (`amd64`, `arm64`), without requiring system C libraries, kernel drivers, or runtime installers.

## Decision
1. All code in `cmd/cyberdeck`, `cmd/cyberdeck-satellite`, and `internal/` MUST compile with `CGO_ENABLED=0` across all 6 target platforms (plus `linux/arm` GOARM=7 for the edge satellite).
2. Linux builds pass `-tags osusergo,netgo` to keep NSS/DNS pure-Go and fully static.
3. The desktop daemon (`cmd/cyberdeck`) refuses to run as UID 0 on Unix unless `--allow-root` is explicitly supplied. Hardware-specific root/sysfs integrations belong solely in `cmd/cyberdeck-satellite`.
4. Kernel-driver-based hardware monitoring is forbidden on Windows. User-space telemetry is used by default, with an optional read-only HTTP/JSON bridge for user-installed PawnIO-backed LibreHardwareMonitor or HWiNFO.
5. Windows releases embed PE `VSVersionInfo` metadata via `go-winres`, emit SHA-256 checksums, and never apply UPX compression (which degrades Defender reputation and signature integrity).

## Consequences
- No CGo toolchains are needed in CI or release builds.
- Certain OS integrations (e.g., macOS Accessibility/CGEvent, Wayland portals, Windows COM/DXGI) use pure-Go bindings, D-Bus, IPC sockets, or `syscall`/`purego` bridges with graceful degradation reported via `/api/v1/capabilities` and `--doctor`.
