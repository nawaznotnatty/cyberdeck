# Cyberdeck Security Model & Hardening Guide

Cyberdeck is engineered around explicit trust boundaries, least-privilege pairing, and zero-CGO memory-safe defaults.

## 1. Dual-Listener Trust Boundary

- **Loopback Admin (`127.0.0.1:9444`)**: Exclusively hosts pairing open/approval/denial, device revocation, capability scope grants, backup/export/import/restore, recovery-key rotation, plugin controls, and the `/mcp` server. Every request must present `X-Cyberdeck-Launch-Secret`, validated in constant time against a cryptographically random 32-byte secret written atomically to `<state_dir>/launch.secret` (`0600`) on each launch.
- **Public Network (`0.0.0.0:9443`)**: Serves LAN, Tailscale, and Android `adb reverse` USB tunnels. Admin and MCP routes are never registered here (they return `404`).

## 2. Pairing, TOFU Pinning & Least-Privilege Scopes

1. Persistent Ed25519 host identity and self-signed TLS certificate (`SAN`s cover localhost + detected physical LAN and Tailscale IPv4 addresses). Clients pin the SHA-256 certificate fingerprint on first pairing (TOFU).
2. Short-lived 6-digit PIN or QR nonce token initiates pairing. Unpaired requests to `/api/v1/*` return `401 Unauthorized` immediately.
3. **First/owner device** may receive elevated scopes upon explicit desktop approval.
4. **Subsequent devices** default strictly to `hud:view` and `telemetry:read`.
5. High-risk scopes (`input:pointer`, `input:keyboard`, `terminal:pty`, `ops:admin`) are disabled by default until explicitly granted. `terminal:pty` and `ops:admin` additionally require an active short-lived `LOCKED -> ARMED` interlock token (`X-Cyberdeck-Arm-Token`).
6. Legacy plaintext HTTP fallback (`--allow-legacy-http`, for Android 4.4 / iOS 9 WebViews) still requires pairing-issued HMAC-SHA256 session tokens (`HttpOnly` cookie or `Authorization: Bearer`) checked in constant time and cross-checked against live revocation state.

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
