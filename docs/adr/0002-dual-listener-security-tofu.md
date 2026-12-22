# ADR 0002: Dual-Listener Trust Boundary, TOFU Pinning & Least-Privilege Scopes

- **Status:** Accepted
- **Date:** 2026-12-20

## Context
A desktop companion daemon exposes telemetry, media/audio controls, input injection, screen mirroring, and optional PTY shells. Trusting loopback IP alone allows CSRF/SSRF or malicious local processes (or `adb reverse` tunnels arriving over localhost) to seize control.

## Decision
1. **Loopback Admin Listener (`127.0.0.1:<admin_port>`):** Hosts pairing approval, device revocation, capability grants, backup export/import/restore, recovery-key escrow, plugin management, and the loopback MCP server (`/mcp`). Every request — explicitly including `/mcp` and all `/admin/v1/*` routes except the secret-free `GET`/`HEAD /admin/v1/ui` HTML shell and `/admin/v1/onboard*` bootstrap/session flow — requires a cryptographically random 32-byte per-launch secret written to `<state_dir>/launch.secret` with mode `0600`, validated in constant time via `X-Cyberdeck-Launch-Secret`. `X-Cyberdeck-Launch-Secret` is the sole credential accepted on `/mcp` (no scoped MCP policy tokens are implemented at runtime).
2. **Public Network Listener (`0.0.0.0:<port>` or `--bind-public`):** Terminates LAN, Tailscale, and Android `adb reverse` connections. It never registers or proxies Loopback Admin routes.
3. **Host Identity & TLS:** On first launch, the daemon generates a persistent Ed25519 host identity and self-signed TLS certificate containing SANs for localhost and detected LAN/Tailscale IPs. Clients pin the host certificate/key fingerprint (TOFU).
4. **Pairing & Least-Privilege Scopes:** Devices pair via short-lived 6-digit PIN or one-time QR `pairToken` nonce (constant-time validation with per-IP and global rate-limit lockouts). All non-pairing requests from unpaired peers are rejected immediately (`401`). 6-digit PIN pairing (and any pairing when `autoApproveQR` is disabled) queues `pending_approval` for explicit Loopback Admin confirmation (`POST /admin/v1/pairing/approve`). With `autoApproveQR` enabled (the default in `internal/transport/server.go`), a valid one-time QR `pairToken` auto-approves immediately **with safe default scopes only**: `hud:view`, `telemetry:read`, `macros:exec`, `audio:write`, and `mirror:view` for the first/owner device, or strictly `hud:view` and `telemetry:read` for subsequent devices. QR auto-approve never grants high-risk scopes (`input:pointer`, `input:keyboard`, `terminal:pty`, `ops:admin`); those always require explicit Loopback Admin approval or scope grant (`POST /admin/v1/devices/:id/scopes`).
5. **Interlock & Legacy HTTP Fallback:** Shell (`terminal:pty`), destructive (`ops:admin`), and `HighRisk` macro actions (including transitive nested `MacroStep` references) additionally require a **single-use** short-lived `ARMED` interlock token (`LOCKED -> ARMED`, default TTL `30s`, bound to `(deviceId, scope)`, invalidated atomically on first valid use via `ArmManager.Consume`; replay returns `403`, and `POST /api/v1/interlock/lock` revokes all unused tokens for the device). Opt-in LAN HTTP fallback (`--allow-legacy-http`) for legacy Android 4.4 / iOS 9 WebViews still mandates pairing-issued HMAC-signed session tokens (`HttpOnly` cookie or `Authorization: Bearer`) verified in constant time and cross-checked against live revocation state.

## Consequences
- Compromise or forwarding of the public/ADB port cannot access admin operations.
- Every sensitive route is protected by authenticated device identity, explicit scope checks, and redacted structured logging.
