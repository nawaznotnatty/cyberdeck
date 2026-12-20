<p align="center">
  <img src="assets/brand/github-banner.svg" alt="Cyberdeck — zero-bloat desktop companion deck" width="100%" />
</p>

# Cyberdeck

A zero-bloat, local-first, cross-platform companion deck, hardware telemetry HUD, remote input/second-screen controller, AI-agent status deck, and ambient e-ink display host — powered by a single static **Pure-Go (`CGO_ENABLED=0`)** binary.

> **Brand & Launch Kit:** [Brand Guidelines](docs/BRAND.md) · [Design Tokens](assets/design-tokens.json) · [Interactive Slide Deck](docs/deck/index.html) · [Open Graph Card](assets/brand/social-og.svg)

| Desk Setup | Tablet HUD | E-Ink Panel |
|---|---|---|
| ![Cyberdeck desk setup](assets/mockups/hero-desk-setup.jpg) | ![Cyberdeck tablet HUD](assets/mockups/tablet-hud-closeup.jpg) | ![Cyberdeck e-ink panel](assets/mockups/eink-panel-mockup.jpg) |

![Cyberdeck switchable hardware themes: Nothing OS, Braun, and Field Instrument](assets/mockups/theme-showcase-flatlay.jpg)

```text
  ┌─────────────────────────── Desktop Host (cyberdeck, CGO_ENABLED=0) ───────────────────────────┐
  │                                                                                               │
  │  [127.0.0.1:9444 Loopback Admin]            [0.0.0.0:9443 Public TLS / Opt-in Legacy HTTP]   │
  │   • X-Cyberdeck-Launch-Secret (0600)         • LAN / Tailscale / Android adb reverse          │
  │   • Pairing PIN/QR, Revocation, Scopes       • Mandatory Pairing + TOFU + HMAC Tokens         │
  │   • /mcp (Loopback MCP Server)               • WS (coder/websocket) -> SSE -> XHR Poll        │
  │   • /plugin/v1/* (PLUGIN_QUEUES)             • /app/ (ES2020+) | /legacy/ (Strict ES5)        │
  │                                              • /api/v1/render/frame.png (<=90KB, <=16-col)    │
  │  Authoritative Engine + SQLite WAL + OS Providers (Telemetry, Audio, Media, Input, Mirror,    │
  │  PTY, Window, Feeds, Tray)                                                                    │
  └───────────────────────────────────────────────────────────────────────────────────────────────┘
```

## Quickstart

```bash
# 1. Build web bundles (modern ES2020+ + strict ES5 legacy) and verify ES5 compliance
npm --prefix web install
npm --prefix web run verify

# 2. Verify entire repo (invariants, ES5, vet, -race tests, 6-target CGO_ENABLED=0 builds, live E2E smoke)
./scripts/verify.sh

# 3. Run diagnostics
go run ./cmd/cyberdeck --doctor

# 4. Start daemon (refuses UID 0 unless --allow-root; add --allow-legacy-http only for Android 4.4 / iOS 9)
go run ./cmd/cyberdeck --headless
```

To open a pairing window via the Loopback Admin Listener:

```bash
SECRET=$(cat ~/.config/cyberdeck/launch.secret)
curl -X POST http://127.0.0.1:9444/admin/v1/pairing/open \
  -H "X-Cyberdeck-Launch-Secret: $SECRET" \
  -H "Content-Type: application/json" -d '{}'
```

## Device Compatibility Matrix

| Client / Tier | Target Devices | UI Route | Transport | Requirements |
| --- | --- | --- | --- | --- |
| **Modern Web** | Desktop, Android 8+, iOS 13+ | `/app/` | WebSocket → SSE → XHR | ES2020+ browser |
| **Legacy Web** | Android 4.4 (`Chromium 30`), iOS 9–12 Safari | `/legacy/` | WS → SSE → XHR | Strict ES5 (`es-check es5`), no CSS Grid |
| **Android Kiosk APK** | Android 4.4 – 15+ (`minSdk 19`, `targetSdk 35`) | Native shell | mDNS / Beacon / USB `127.0.0.1` | Zero AndroidX (`clients/android/`) |
| **E-Ink / TRMNL** | ESP32, TRMNL, monochrome panels | `/api/v1/display` + `/api/v1/render/frame.png` | HTTP PNG | `800×480`, `<= 90 KB`, `<= 16` colors |
| **Edge Satellite** | Raspberry Pi / ARM SBC / rooted Linux | `cyberdeck-satellite` | Local sysfs + `/dev/input` + DNS | `linux/arm` (v7) & `linux/arm64` |

## Documentation

- [Protocol Specification](docs/PROTOCOL.md)
- [Security Model & udev Rules](docs/SECURITY.md)
- [Releasing, PE Metadata & Code Signing](docs/RELEASING.md)
- [Hardware Dock & OTG Power Guide](docs/HARDWARE_MOD.md)
- [Architecture Decision Records](docs/adr/)

## License

MIT — see [LICENSE](LICENSE).
