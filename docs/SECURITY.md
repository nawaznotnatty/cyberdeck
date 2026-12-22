# Cyberdeck Security Model & Hardening Guide

Cyberdeck is engineered around explicit trust boundaries, least-privilege pairing, and zero-CGO memory-safe defaults.

## 1. Dual-Listener Trust Boundary

- **Loopback Admin (`127.0.0.1:9444`)**: Exclusively hosts pairing open/approval/denial, device revocation, capability scope grants, `GET/POST /admin/v1/deck`, backup/export/import/restore, recovery-key rotation, plugin controls, `/plugin/v1/*` out-of-process plugin host endpoints, approval history, and the `/mcp` server (plus the built-in admin console at `/admin/v1/ui`). Every request — explicitly including `/mcp`, `/plugin/v1/*`, and all `/admin/v1/*` routes except the secret-free `GET`/`HEAD /admin/v1/ui` HTML shell and `/admin/v1/onboard*` bootstrap/session flow — must present `X-Cyberdeck-Launch-Secret`, validated in constant time against a cryptographically random 32-byte secret written atomically to `<state_dir>/launch.secret` (`0600`) on each launch. No scoped MCP policy tokens are implemented at runtime.
- **Public Network (`0.0.0.0:9443`)**: Serves LAN, Tailscale, and Android `adb reverse` USB tunnels. Admin and MCP routes are never registered here (they return `404`).
- **Loopback MCP Bridge (`scripts/cyberdeck-mcp-bridge.sh`)**: Refuses non-loopback `CYBERDECK_MCP_URL` targets so `launch.secret` is never transmitted off-host, and never prints secrets to stdout, stderr, or process arguments.

## 2. Pairing, TOFU Pinning & Least-Privilege Scopes

1. Persistent Ed25519 host identity and self-signed TLS certificate (`SAN`s cover localhost + detected physical LAN and Tailscale IPv4 addresses). Clients pin the SHA-256 certificate fingerprint on first pairing (TOFU).
2. Short-lived 6-digit PIN or one-time QR nonce token initiates pairing. Unpaired requests to `/api/v1/*` return `401 Unauthorized` immediately. With `autoApproveQR` enabled (default `true`), a valid one-time QR `pairToken` auto-approves with safe default scopes only (`DefaultOwnerSafeScopes` for the first/owner device, `DefaultNonOwnerScopes` for subsequent devices) and never auto-grants high-risk scopes (`input:pointer`, `input:keyboard`, `terminal:pty`, `ops:admin`); PIN pairing requires explicit Loopback Admin confirmation.
3. **First/owner device** may receive elevated scopes upon explicit desktop approval.
4. **Subsequent devices** default strictly to `hud:view` and `telemetry:read`.
5. High-risk scopes (`input:pointer`, `input:keyboard`, `terminal:pty`, `ops:admin`) are disabled by default until explicitly granted. `terminal:pty`, `ops:admin` routes (`PUT /api/v1/deck`, template apply, Stream Deck import), and `HighRisk` macros (including any nested `MacroStep` that transitively invokes a `HighRisk` macro) additionally require a **single-use** short-lived `LOCKED -> ARMED` interlock token (`X-Cyberdeck-Arm-Token`, default TTL `30s`, invalidated atomically on first valid use; replay returns `403`). Note: `page.select` enforces `ops:admin` server-side without requiring/consuming `X-Cyberdeck-Arm-Token` (the modern web client guards explicit `SYNC HOST` / `params.syncHost` dispatch behind local `armToken` state).
6. Legacy plaintext HTTP fallback (`--allow-legacy-http`, for Android 4.4 / iOS 9 WebViews) still requires pairing-issued HMAC-SHA256 session tokens (`HttpOnly` cookie or `Authorization: Bearer`) checked in constant time and cross-checked against live revocation state.
7. **Clipboard & Input Bounds**: `clipboard.read` and `clipboard.write` require `input:keyboard`, cap payloads at 64 KB (`<= 65536` bytes, UTF-8 rune-safe truncation), and never log clipboard text. `input.pointer` clamps move deltas to `[-500..500]` and scroll increments to `[-50..50]`; `input.keyboard` caps text bursts at `4096` bytes.
8. **Android Kiosk TOFU Integrity**: `WebViewClient.onReceivedSslError` only calls `handler.proceed()` when both `isPinnedOrigin` and constant-time `matchesPinnedCert` pass against a full 64-hex SHA-256 fingerprint (UDP beacon autofill strictly rejects truncated 16-hex mDNS TXT `fp=` values). All `window.CyberdeckNative` methods (including `getAppVersion()`) enforce `isPinnedOrigin`.

## 3. Non-Root Execution & Linux `udev` Rules

`cmd/cyberdeck` refuses to run as UID 0 on Unix unless `--allow-root` is explicitly supplied. For non-root `/dev/uinput` remote pointer/keyboard fallback on Linux:

```udev
# /etc/udev/rules.d/70-cyberdeck-uinput.rules
KERNEL=="uinput", SUBSYSTEM=="misc", GROUP="input", MODE="0660", OPTIONS+="static_node=uinput"
```

Then add your desktop user to the `input` group and reload rules:

```bash
sudo usermod -aG input "$USER"
sudo udevadm control --reload-rules && sudo udevadm trigger
```

(Rooted-tablet / SBC sysfs and `/dev/input` hardware hooks live exclusively in `cmd/cyberdeck-satellite`.)

## 4. Persistence, Sandboxing & Redaction

- Durable writes execute: `validate -> temp file in same dir -> fsync -> atomic rename -> cache update -> delta publish`.
- Sensitive user secrets are encrypted via AES-256-GCM under a rotatable 256-bit recovery key stored with mode `0600`.
- LAN file drop enforces strict filename sanitization (rejecting `..`, path separators, control characters, and escaping symlinks) plus a 50 MB payload cap.
- Structured `log/slog` output passes through `security.RedactingHandler`, scrubbing tokens, launch secrets, pairing PINs, recovery keys, and `Authorization`/`Cookie` headers automatically.
- CI enforces `govulncheck ./cmd/... ./internal/...` against Go `1.27.5` (`go.mod`), `npm --prefix web audit --audit-level=high`, `./scripts/verify.sh`, and `./scripts/verify_features.sh` on every push and pull request to `main`.
