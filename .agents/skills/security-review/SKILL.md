---
name: security-review
description: Security audit checklist for auth, dual-listener isolation, TOFU pinning, capability scopes, log redaction, and file-drop path traversal. Use before finalizing security-sensitive code or releases.
---
# Security Review Checklist
1. Verify Loopback Admin listener requires constant-time X-Cyberdeck-Launch-Secret (0600 file) and Public Listener never mounts admin routes.
2. Verify unpaired public clients are dropped immediately and non-owner paired devices default strictly to hud:view and telemetry:read.
3. Verify LAN file drop and config loaders reject path traversal (..), symlinks escaping the sandbox root, and oversized payloads.
4. Verify structured logs redact tokens, secrets, PINs, recovery keys, and Authorization/Cookie headers, and that Android JavascriptInterface is strictly origin-pinned.
