# ADR 0002: Dual-Listener Trust Boundary, TOFU Pinning & Least-Privilege Scopes

- **Status:** Accepted
- **Date:** 2026-12-20

## Context
A desktop companion daemon exposes telemetry, media/audio controls, input injection, screen mirroring, and optional PTY shells. Trusting loopback IP alone allows CSRF/SSRF or malicious local processes (or `adb reverse` tunnels arriving over localhost) to seize control.

## Decision
1. **Loopback Admin Listener (`127.0.0.1:<admin_port>`):** Hosts pairing approval, device revocation, capability grants, backup export/import/restore, recovery-key escrow, plugin management, and the loopback MCP server. Every request requires a cryptographically random 32-byte per-launch secret written to `<state_dir>/launch.secret` with mode `0600`, validated in constant time via `X-Cyberdeck-Launch-Secret`.
2. **Public Network Listener (`0.0.0.0:<port>` or `--bind-public`):** Terminates LAN, Tailscale, and Android `adb reverse` connections. It never registers or proxies Loopback Admin routes.
3. **Host Identity & TLS:** On first launch, the daemon generates a persistent Ed25519 host identity and self-signed TLS certificate containing SANs for localhost and detected LAN/Tailscale IPs. Clients pin the host certificate/key fingerprint (TOFU).
4. **Pairing & Least-Privilege Scopes:** Devices pair via short-lived 6-digit PIN or QR code with explicit desktop confirmation. All non-pairing requests from unpaired peers are rejected immediately (`401`). Scopes are: `hud:view`, `telemetry:read`, `macros:exec`, `audio:write`, `input:pointer`, `input:keyboard`, `mirror:view`, `terminal:pty`, `ops:admin`. The first/owner device may request elevated scopes with explicit approval; subsequent devices default strictly to `hud:view` and `telemetry:read`.
5. **Interlock & Legacy HTTP Fallback:** Shell (`terminal:pty`) and destructive (`ops:admin`) actions additionally require a short-lived `ARMED` interlock token (`LOCKED -> ARMED`). Opt-in LAN HTTP fallback (`--allow-legacy-http`) for legacy Android 4.4 / iOS 9 WebViews still mandates pairing-issued HMAC-signed session tokens (`HttpOnly` cookie or `Authorization: Bearer`) verified in constant time.

## Consequences
- Compromise or forwarding of the public/ADB port cannot access admin operations.
- Every sensitive route is protected by authenticated device identity, explicit scope checks, and redacted structured logging.
