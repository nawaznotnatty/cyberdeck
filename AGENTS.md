# Cyberdeck Workspace Invariants

Non-negotiable rules for every change in this repository:
1. Pure-Go Single Binary (CGO_ENABLED=0): cmd/cyberdeck must compile with CGO_ENABLED=0 for linux/amd64, linux/arm64, windows/amd64, windows/arm64, darwin/amd64, and darwin/arm64 (with -tags osusergo,netgo on Linux). Refuse to run as root (UID 0) unless --allow-root is passed.
2. Zero gorilla/websocket: Use github.com/coder/websocket exclusively. Set idle read deadlines to ping_interval + pong_timeout.
3. Zero WinRing0: Never bundle, download, reference, or load WinRing0.sys or WinRing0x64.sys.
4. Dual-Listener Trust Boundary: Loopback Admin (127.0.0.1) requires a per-launch 32-byte secret (0600 file, X-Cyberdeck-Launch-Secret). Public Listener serves LAN, Tailscale, and Android adb reverse tunnels and never exposes admin routes.
5. Mandatory Pairing & Scopes: Pair via QR/6-digit code with Ed25519/TLS TOFU pinning. Enforce per-client scopes (hud:view, telemetry:read, macros:exec, audio:write, input:pointer, input:keyboard, mirror:view, terminal:pty, ops:admin). Non-owner devices default strictly to hud:view + telemetry:read.
6. Atomic Persistence & Log Redaction: Durable writes use validate -> temp file -> fsync -> atomic rename. Structured slog output must redact tokens, secrets, PINs, recovery keys, and Authorization/Cookie headers.
7. Strict ES5 Gate: Type-check with tsc --noEmit, transpile web/legacy/ via @swc/core (jsc.target: es5) or Babel (sourceType: script), and pass npx es-check es5 on all emitted legacy JS. Zero CSS Grid, aspect-ratio, or backdrop-filter in legacy CSS.
8. Zero UPX on Windows: Embed PE VSVersionInfo via go-winres, emit SHA-256 checksums, never run UPX.
9. Industrial Monochrome UI: High-contrast #0A0A0A / #141414 / #2A2A2A / #F4F4F4 palette with #D71921 crimson accent, zero glassmorphism/gradients, >=48x48px touch targets.

Always run ./scripts/verify.sh before completing any milestone.
