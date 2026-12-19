# Cyberdeck

A pure-Go, cross-compiled mission-control surface for operators. One binary, zero dependencies, runs everywhere.

---

## Architecture Overview

| Property | Detail |
|----------|--------|
| **Language** | Pure Go 1.23+, `CGO_ENABLED=0` mandatory |
| **Targets** | `linux/amd64`, `linux/arm64`, `windows/amd64`, `windows/arm64`, `darwin/amd64`, `darwin/arm64` |
| **Trust Boundary** | Dual-listener: **Public** (TLS, `0.0.0.0`) + **Loopback Admin** (`127.0.0.1`, `X-Cyberdeck-Launch-Secret`) |
| **Auth** | Ed25519 TOFU pinning + 9 explicit capability scopes (no `*`, no "full access") |
| **Telemetry** | Windows: user-mode only (PDH, `GetSystemTimes`, WMI `Win32_PerfFormattedData_*`); **zero WinRing0 / ring-0**. Linux: Wayland-first (`xdg-shell`, output mgmt), X11 fallback only when no compositor. |
| **Widget Feedback** | Cached expression evaluator over bounded variable model — no `eval`, no shell-out |
| **Plugins** | `/plugin/v1` JSON-RPC 2.0 over loopback sockets, per-plugin scopes |
| **MCP** | Loopback `/mcp/v1` with bounded tool schemas (`cyberdeck_set_tile_status`, `cyberdeck_request_approval`, `cyberdeck_get_telemetry`, `cyberdeck_list_pages`, `cyberdeck_trigger_action`) |

---

## Quick Start

```bash
# Run the host (development)
go run ./cmd/cyberdeck

# Common flags
go run ./cmd/cyberdeck --doctor          # Provider health + capability manifest
go run ./cmd/cyberdeck --safe            # Read-only mode, no mutations
go run ./cmd/cyberdeck --headless        # No UI, API only
go run ./cmd/cyberdeck --list-plugins    # Show discovered plugins
go run ./cmd/cyberdeck --allow-legacy-http  # Allow HTTP (non-TLS) on public listener

# Build release binaries (CGO_ENABLED=0 cross-compile)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags osusergo,netgo -o cyberdeck ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o cyberdeck.exe ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o cyberdeck ./cmd/cyberdeck
```

---

## Three-Tier Client Paths

| Tier | Path | Capabilities |
|------|------|--------------|
| **Modern** | `/app/` | WebSocket, SSE, long-poll XHR, drag-drop editor, WebRTC mirror, PTY terminal |
| **Legacy (ES5)** | `/legacy/` | Progressive WS → SSE → XHR long-poll, MJPEG mirror, capped sparklines — **no drag-drop editor**. Hard ES5 CI gate ensures no ES2015+ syntax ships. |
| **E-Ink** | `/api/render/frame.png` + `/api/display` | Static PNG frames (≤90 KB, ≤16 colors), display schedules with lock/sleep dimming |

The Tier 3 (Legacy) bundle is a separate build target with its own dependency closure. The **ES5 CI gate is a hard release gate** — any ES2015+ token (`let`, `const`, arrow functions, template literals, `class`, spread, optional chaining, nullish coalescing, `async`/`await`, `import`/`export`) fails the build.

---

## Edge Satellite

Run a satellite on edge hardware (phones-as-satellites, kiosk boxes, lab nodes):

```bash
# Same binary, different role
go run ./cmd/cyberdeck-satellite --host <host:port> --pin <pairing-pin>

# Hardware-specific hooks (SBC GPIO, /dev/uinput, etc.) — explicit opt-in
go run ./cmd/cyberdeck-satellite --host <host:port> --pin <pairing-pin> --satellite-hardware

# Root execution blocked by default (Invariant 8)
go run ./cmd/cyberdeck-satellite --allow-root --satellite-hardware ...
```

- **Invariant 8**: Binary refuses to run with `euid == 0` unless `--allow-root` is explicitly passed.
- Hardware hooks live **only** in `cmd/cyberdeck-satellite` behind `--satellite-hardware`; never in the main host binary.

---

## Verification

Run the full verification suite locally (mirrors CI):

```bash
./scripts/verify.sh
```

This executes:
1. `go vet ./...`
2. ES5 CI Gate: `go test -count=1 -v -run TestContractLegacyES5Gate ./internal/ui/legacy/...`
3. `go test -race -count=1 ./...`
4. Cross-build for all 6 target triples with `CGO_ENABLED=0`
5. Forbidden-import scan (rejects `gorilla/websocket`, `import "C"`, WinRing0/ring-0)

---

## Release Matrix

| OS / Arch | Host Binary | Satellite Binary |
|-----------|-------------|------------------|
| `linux/amd64` | `cyberdeck-linux-amd64` | `cyberdeck-satellite-linux-amd64` |
| `linux/arm64` | `cyberdeck-linux-arm64` | `cyberdeck-satellite-linux-arm64` |
| `windows/amd64` | `cyberdeck-windows-amd64.exe` | `cyberdeck-satellite-windows-amd64.exe` |
| `windows/arm64` | `cyberdeck-windows-arm64.exe` | `cyberdeck-satellite-windows-arm64.exe` |
| `darwin/amd64` | `cyberdeck-darwin-amd64` | `cyberdeck-satellite-darwin-amd64` |
| `darwin/arm64` | `cyberdeck-darwin-arm64` | `cyberdeck-satellite-darwin-arm64` |

All artifacts are **stripped** (`-ldflags="-s -w"`) with embedded version/build metadata, **never UPX-packed** (Invariant 9: zero UPX on Windows). `SHA256SUMS.txt` is generated and uploaded with every release.

---

## Key Invariants (Non-Negotiable)

1. **Pure Go, no cgo** — `CGO_ENABLED=0` for all builds, cross-compiles statically
2. **Dual-listener trust boundary** — Loopback Admin (`X-Cyberdeck-Launch-Secret`) exclusively handles mutations; Public listener drops unpaired traffic, scope-gates all actions
3. **TOFU + 9 scopes** — Ed25519 pinning on first pair, explicit scopes, no "full access" token
4. **No arbitrary code execution** — Cached expression evaluator only; `/plugin/v1` IPC with per-plugin scopes
5. **ES5 CI gate is hard** — Tier 3 bundle parsed by ES5-only parser; any ES2015+ token = release blocker
6. **No `gorilla/websocket`** — Use `github.com/coder/websocket` (pure Go, maintained)
7. **Zero WinRing0 / ring-0** — Windows telemetry uses user-mode APIs only
8. **No direct root** — Binary refuses `euid == 0` without explicit `--allow-root`
9. **No UPX on Windows** — Size reduction at build time only, no binary packing
10. **Atomic persistence + redacted logging** — Validate → update → atomic temp+fsync+rename → broadcast delta; secrets auto-redacted

---

## Documentation

- `docs/PROTOCOL.md` — Single source of truth for the v1 wire contract
- `docs/adr/` — Architecture Decision Records (append-only)
  - [0001: Pure Go Host and Edge Satellite](docs/adr/0001-pure-go-host-and-edge-satellite.md)
  - [0002: Dual-Listener Trust Boundary and ADB Isolation](docs/adr/0002-dual-listener-trust-boundary-and-adb-isolation.md)
  - [0003: TOFU Pinning and Per-Client Capability Scopes](docs/adr/0003-tofu-pinning-and-per-client-capability-scopes.md)
  - [0004: Cached Feedback Expression and Plugin Protocol](docs/adr/0004-cached-feedback-expression-and-plugin-protocol.md)
  - [0005: Three-Tier Progressive Client and ES5 CI Gate](docs/adr/0005-three-tier-progressive-client-and-es5-ci-gate.md)
  - [0006: Zero-WinRing0 Telemetry and Wayland-First Providers](docs/adr/0006-zero-winring0-telemetry-and-wayland-first-providers.md)