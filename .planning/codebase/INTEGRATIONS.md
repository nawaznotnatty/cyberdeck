---
last_mapped_commit: 25e12401ed921c97f24f89cb7b6bd55c69ad8476
last_mapped_at: 2026-12-22
---
# External Integrations

**Analysis Date:** 2026-12-22

## APIs & External Services

**Streaming & Home Automation (Opt-In, Pure-Go):**
- OBS Studio WebSocket v5 (`ws://` / `wss://`) - Scene switching, stream/record toggles, replay buffer save, input mute control, and real-time event streaming (`CurrentProgramSceneChanged`, `StreamStateChanged`, `RecordStateChanged`, `InputMuteStateChanged`).
  - SDK/Client: Custom pure-Go client built on `github.com/coder/websocket` (`internal/integrations/obs/client.go`). Uses SHA-256 challenge-response auth (`opHello` / `opIdentify` / `opIdentified`) and keepalive `ping_interval + pong_timeout`.
  - Auth: Password stored in `SecretEscrow` (`secrets.enc.json`), configured via `POST /admin/v1/integrations/obs` (`internal/transport/routes_admin_ext.go`).
- MQTT v3.1.1 Broker (`tcp://`, LAN/Tailscale/loopback only) - Publish/subscribe scene triggers and status messages with QoS 0/1 and DNS-rebinding-safe IP pinning (blocks public, link-local, multicast, and unspecified IPs).
  - SDK/Client: Custom pure-Go TCP wire codec (`internal/integrations/mqtt/client.go`).
  - Auth: Optional username/password (password stored in `SecretEscrow`), configured via `POST /admin/v1/integrations/mqtt` (`internal/transport/routes_admin_ext.go`).

**Optional Feeds, Telemetry & Calendar Providers (Zero Third-Party SDKs):**
- Open-Meteo Weather API (`https://api.open-meteo.com/v1/forecast`) - Optional weather forecast when latitude/longitude are configured (`internal/providers/feeds/feeds.go`, `internal/providers/feeds/external_feeds.go`).
  - SDK/Client: Go `net/http` with SSRF-safe redirect policy (`safeRedirectPolicy`, max 5 hops, blocks loopback/link-local/unspecified redirects).
  - Auth: None.
- Hacker News Firebase API (`https://hacker-news.firebaseio.com/v0/topstories.json` and `/v0/item/{id}.json`) - Fetches top 5 stories into cached `FeedSnapshot` (`internal/providers/feeds/feeds.go`, `internal/providers/feeds/external_feeds.go`).
  - SDK/Client: Go `net/http` (4s timeout, 30s cache TTL, `io.LimitReader` bounds).
  - Auth: None.
- Moonraker 3D Printer API (`<MoonrakerURL>/printer/objects/query?print_stats&extruder&heater_bed`) - Optional Klipper/Moonraker print telemetry (`internal/providers/feeds/feeds.go`).
  - SDK/Client: Go `net/http`.
  - Auth: None built-in.
- CalDAV / RFC 5545 iCalendar (`.ics`) - Local `.ics` parsing (DAILY/WEEKLY RRULE expansion, 4 MiB cap) and opt-in CalDAV HTTP `REPORT` (`calendar-query`, 48h horizon, SSRF-safe transport validating resolved IPs, HTTPS required except loopback HTTP) (`internal/providers/calendar/calendar.go`).
  - SDK/Client: Go `net/http` + `encoding/xml` + custom RFC 5545 parser.
  - Auth: Optional Basic Auth; password stored in `SecretEscrow` under `caldav_password`, configured via `POST /admin/v1/calendar/config` (`internal/transport/routes_admin_ext.go`).
- Service Radar Probes (`http://`, `https://`, `tcp://`) - Configurable uptime/latency probes defaulting to `tcp://127.0.0.1:53` (`internal/providers/feeds/radar.go`, `internal/providers/feeds/feeds.go`).
- External Hardware Sensor Bridge (Opt-In) - Read-only HTTP JSON polling of user-installed PawnIO LibreHardwareMonitor / HWiNFO web server passed via `--sensor-bridge-url` (`cmd/cyberdeck/main.go`, `internal/providers/telemetry/telemetry_common.go`). 800ms timeout; zero kernel drivers bundled.

**Hardware, Ecosystem & Edge Device Integrations:**
- Elgato Stream Deck USB HID (`VID 0x0FD9`, 10 PIDs: Original v1/v2, Mini v1/v2, XL v1/v2, MK2, Plus, Pedal, Neo) - Pure-Go framing/JPEG/BMP rendering and OS backends: Linux `/dev/hidraw` + `HIDIOCSFEATURE` (`internal/providers/streamdeck/hid_linux.go`), Windows `setupapi.dll`/`hid.dll` (`internal/providers/streamdeck/hid_windows.go`), macOS read-only `ioreg` (`internal/providers/streamdeck/hid_darwin.go`).
- Stream Deck Marketplace Archives (`.streamDeckProfile` / `.streamDeckPlugin`) - Pure-Go zip/JSON/icon import (max 25 MiB archive, 512 entries, 5 MiB/entry, 32 MiB uncompressed) that strips and never executes `.exe`, `.dll`, `.so`, `.dylib`, `.py`, `.js`, `.sh`, `.bat`, `.ps1` payloads (`internal/providers/streamdeck/marketplace.go`).
- TRMNL-Compatible E-Ink Displays & OTA Firmware - Serves paletted PNGs (`GET /api/v1/render/frame.png`), display JSON manifests (`GET /api/v1/display`), and locally staged `.bin`/`.ota` firmware with SHA-256 verification (`GET /api/v1/display/firmware/{name}`, max 16 MiB) (`internal/transport/eink.go`, `internal/transport/firmware.go`, `internal/transport/routes_public.go`).
- Cyberdeck Edge/SBC Satellite (`cmd/cyberdeck-satellite/`) - Pairs over public listener via TOFU cert fingerprint pinning (`--host-fp`), communicates via `github.com/coder/websocket` (`internal/satellite/client.go`), reads sysfs battery/thermal/backlight/`/dev/gpiochip0`/`/dev/uinput` only when `--satellite-hardware` is set (`internal/satellite/hardware.go`), and offers an optional local UDP DNS sinkhole (`--dns-listen`, `--dns-blocklist`, `--dns-upstream` default `1.1.1.1:53`).
- Multi-Host Fleet Proxy - Proxies telemetry, deck, and commands across paired peer Cyberdeck hosts with pinned TLS verification (`MinVersion: tls.VersionTLS12`) (`internal/transport/fleet_proxy.go`, `internal/transport/routes_public_ext.go`). Auth credentials are stored in `SecretEscrow` under `fleet_cred_<hostId>`.
- Wake-on-LAN (IEEE 802.3) - Sends 102-byte magic packets over UDPv4 (default `255.255.255.255:9`, restricted to global broadcast or LAN/CGNAT/loopback IPv4) (`internal/providers/network/wol.go`, `POST /api/v1/wol/wake`).

**AI Coding Agent & Local Plugin Integrations:**
- Model Context Protocol (MCP) Server - Loopback-only JSON-RPC 2.0 HTTP server (`protocolVersion: "2025-03-26"`) mounted at `/mcp` behind the Loopback Admin secret middleware (`internal/mcp/server.go`). Exposes 13 tools (`cyberdeck_set_tile_status`, `cyberdeck_report_step`, `cyberdeck_list_tiles`, `cyberdeck_clear_tile`, `cyberdeck_send_notification`, `cyberdeck_request_approval`, `cyberdeck_get_telemetry`, `cyberdeck_list_pages`, `cyberdeck_trigger_action`, `cyberdeck_set_glyph`, `cyberdeck_set_beacon`, `cyberdeck_get_budget`, `cyberdeck_set_focus`).
  - Stdio Bridge: `scripts/cyberdeck-mcp-bridge.sh` (enforces loopback-only `CYBERDECK_MCP_URL`, reads `launch.secret`, retries once on 401 rotation).
  - Dev Workspace MCP Config: `.agents/mcp_config.json` configures `@upstash/context7-mcp` via `npx` for agent docs lookup.
- CLI Agent Lifecycle Hooks - Idempotently installs/uninstalls `cyberdeck hook-event` hooks into Anthropic Claude Code (`~/.claude/settings.json`), OpenAI Codex (`~/.codex/config.toml` fenced block), and Google Gemini CLI (`~/.gemini/settings.json`) (`internal/infra/hooks/installer.go`, `cmd/cyberdeck/install_hooks.go`). Never embeds secrets in agent configs.
- Out-of-Process Local Plugins (`plugin/v1`) - Loopback Admin HTTP endpoints (`POST /plugin/v1/register`, `POST /plugin/v1/events`) with bounded `PLUGIN_QUEUES` (64 messages) and optional Ed25519 manifest signature verification (`internal/plugins/host.go`, `internal/plugins/signing.go`). Disabled in `--safe` mode.

**Host OS, LAN Discovery & Media Transports:**
- Local LAN Discovery - MTU-safe mDNS multicast (`224.0.0.251:5353`, `_cyberdeck._tcp.local.`, TXT `< 500B`, packet `< 1200B`) and UDP broadcast discovery beacon (port `9445`, magic `CYBERDECK_DISCOVER`), excluding virtual/container NICs (`docker`, `br-`, `veth`, `wsl`, `wg`, `tun`, etc.) while passively detecting Tailscale CGNAT (`100.64.0.0/10` excluding `100.100.0.0/24`, `100.100.100.0/24`, `100.115.92.0/23`) (`internal/infra/discovery/mdns.go`, `internal/infra/discovery/netif.go`).
- Android Kiosk Native Shell - Uses `android.net.nsd.NsdManager`, bounded `WifiManager.MulticastLock`, UDP beacon on port `9445`, Android `adb reverse` (`127.0.0.1`), and origin-pinned `window.CyberdeckNative` JS bridge (`clients/android/src/io/cyberdeck/kiosk/MainActivity.java`, `clients/android/src/io/cyberdeck/kiosk/OriginPin.java`).
- WebRTC Screen Mirroring - Pure-Go `pion/webrtc/v4` SCTP DataChannel (`cyberdeck-mirror`) with chunked JPEG frames, strictly local LAN/Tailscale/loopback ICE (`ICEServers: nil`, zero external STUN/TURN) (`internal/providers/mirror/webrtc.go`).
- Real-Time Client Transport - Three-tier fallback: WebSocket (`/api/v1/ws`), SSE (`/api/v1/events`), and HTTP polling (`/api/v1/poll`), plus WebSocket PTY (`/api/v1/pty/ws`) and MJPEG streaming (`/api/v1/mirror/stream`) (`internal/transport/routes_public.go`, `web/runtime/client.ts`).
- Host OS Subsystems (zero CGO):
  - Linux: PulseAudio/PipeWire-pulse native socket (`internal/providers/audio/`), D-Bus MPRIS (`internal/providers/media/media_linux.go`), D-Bus `login1` + Hyprland/Sway/X11 IPC (`internal/providers/window/window_linux.go`), Wayland `xdg-desktop-portal` + `/dev/uinput` + `ydotool`/`xdotool` (`internal/providers/input/input_linux.go`), `grim`/`scrot` (`internal/providers/mirror/mirror_linux.go`), sysfs `hwmon`/`power_supply`/`drm` + `/var/run/docker.sock` stat + `nvidia-smi` (`internal/providers/telemetry/telemetry_linux.go`), `wl-copy`/`wl-paste`/`xclip` (`internal/providers/feeds/clipboard_linux.go`).
  - Windows: COM/WASAPI (`internal/providers/audio/audio_windows.go`), PowerShell WinRT SMTC (`internal/providers/media/media_windows.go`), Win32 `user32.dll` `SendInput` & window hooks (`internal/providers/input/input_windows.go`, `internal/providers/window/window_windows.go`), ConPTY (`internal/providers/pty/pty_windows.go`), `nvidia-smi` (`internal/providers/telemetry/telemetry_windows.go`), `powershell Get-Clipboard`/`clip` (`internal/providers/feeds/clipboard_windows.go`).
  - macOS: `osascript` for audio/media/window (`internal/providers/audio/audio_darwin.go`, `internal/providers/media/media_darwin.go`, `internal/providers/window/window_darwin.go`), `screencapture` (`internal/providers/mirror/mirror_darwin.go`), `pbpaste`/`pbcopy` (`internal/providers/feeds/clipboard_darwin.go`), `ioreg` (`internal/providers/streamdeck/hid_darwin.go`).
- Local Git Repository Inspection - Read-only `git status --porcelain=v1 -b` with `GIT_OPTIONAL_LOCKS=0` and 1.5s timeout (`internal/providers/feeds/git_status.go`).

## Data Storage

**Databases:**
- SQLite (WAL mode, single writer connection `SetMaxOpenConns(1)`, `PRAGMA busy_timeout=3000`) at `<stateDir>/metrics.db`
  - Client: Go `database/sql` with pure-Go `modernc.org/sqlite` `v1.64.0` (`internal/infra/store/metrics.go`, `internal/infra/store/metrics_agent.go`).
  - Tables: `telemetry` (24h retention) and `agent_usage` (30-day retention for monotonic token/USD cost deltas).
- Atomic JSON flat files under `<stateDir>` (`validate -> temp file -> fsync -> atomic rename` via `internal/infra/fsutil/fsutil.go`):
  - `deck.json` - Authoritative deck layout, pages, widgets, macros, triggers, fleet refs, integration metadata (`internal/infra/store/store.go`).
  - `devices.json` - Paired devices with SHA-256 credential hashes and scopes (`internal/infra/store/store.go`).
  - `notes.json` - Bounded inbox notes (max 200 entries, 4096 bytes each).
  - `backups/backup-*.json` - Rolling JSON backup bundles (default max 10).
  - `secrets.enc.json` + `recovery.key` (`0600`) - AES-256-GCM encrypted secret store (`SecretEscrow`) using HMAC-SHA256 key derivation (`internal/infra/store/crypto_escrow.go`).

**File Storage:**
- Local filesystem only, all paths confined via `fsutil.SandboxDir` (`internal/infra/fsutil/fsutil.go`):
  - `<stateDir>/drops/` - Sandboxed LAN file drop (50 MiB cap per file, `internal/providers/feeds/file_drop.go`).
  - `<stateDir>/icons/<packSlug>/` - Extracted Stream Deck Marketplace icons (`internal/providers/streamdeck/marketplace.go`).
  - `<stateDir>/firmware/` - Locally staged TRMNL OTA firmware binaries (`.bin`/`.ota`, 16 MiB cap) and `manifest.json` (`internal/transport/firmware.go`).
  - `<satelliteStateDir>/pairing.json` (`0600`) - Edge satellite paired credential and pinned host certificate fingerprint (`internal/satellite/client.go`).

**Caching:**
- In-memory bounded telemetry ring buffer (`maxRing = 300`, `internal/infra/store/metrics.go`).
- In-memory 30-second feed snapshot cache (`internal/providers/feeds/feeds.go`).
- In-memory bounded redacted audit log ring (`500` entries, `internal/infra/security/logring.go`).
- In-memory idempotency cache (`internal/transport/idempotency.go`) and expression cache (`internal/app/expr_cache.go`).
- Zero Redis/Memcached or external cache services.

## Authentication & Identity

**Auth Provider:**
- Custom, zero-external-IdP local-first security stack (`internal/infra/security/auth.go`, `internal/infra/security/pairing.go`):
  - **Dual-Listener Isolation:** Loopback Admin (`127.0.0.1:9444`) requires per-launch 32-byte random secret in `<stateDir>/launch.secret` (`0600`) sent via `X-Cyberdeck-Launch-Secret` header. Public listener (`0.0.0.0:9443`) explicitly returns `404` for `/admin/`, `/mcp`, and `/mcp/`.
  - **Host Identity & TLS:** Persistent Ed25519 TOFU host key (`host_ed25519.key`, derives `HostID`) paired with an ECDSA P-256 self-signed TLS certificate (`host_tls.key`, `host_tls.pem`, 10-year validity, SANs for `localhost`, `cyberdeck.local`, LAN & Tailscale IPs, `MinVersion: tls.VersionTLS12`). ECDSA P-256 is used because browsers and legacy WebViews reject Ed25519 TLS signatures.
  - **Pairing & Rate Limiting:** 6-digit PIN + single-use QR nonce token with constant-time comparison, per-IP lockout (5 failures / 30s) and global lockout (15 failures / 30s), requiring explicit Loopback Admin approval.
  - **Client Credentials & Scopes:** Opaque bearer tokens hashed with SHA-256 (`devices.json`), enforcing 9 scopes (`hud:view`, `telemetry:read`, `macros:exec`, `audio:write`, `input:pointer`, `input:keyboard`, `mirror:view`, `terminal:pty`, `ops:admin`); non-owner devices default strictly to `hud:view` + `telemetry:read`.
  - **Legacy HTTP Mode:** Explicit opt-in (`--allow-legacy-http`) issuing HMAC-SHA256 signed tokens (`cyberdeck_session` cookie or `?token=` query parameter for WS/SSE/MJPEG/download routes).
  - **Privileged Interlock:** Single-use 30s TTL `X-Cyberdeck-Arm-Token` (`ArmManager`) gating `LOCKED -> ARMED` transitions for destructive/admin/PTY/WoL operations.
  - **Read-Only Display Token:** `X-Cyberdeck-Display-Token` / `?displayToken=` for TRMNL e-ink endpoints (`/api/v1/render/frame.png`, `/api/v1/display`, `/api/v1/display/firmware/{name}`).
  - **Android Cert Pinning:** `clients/android/res/xml/network_security_config.xml` forbids cleartext except `127.0.0.1`, `localhost`, and `10.0.2.2`, trusting system + user CAs; `OriginPin.java` pins host leaf cert SHA-256 fingerprint and `window.CyberdeckNative` origin.
  - **Plugin Manifest Signing:** Optional Ed25519 signature verification against trusted keys (`internal/plugins/signing.go`).

## Monitoring & Observability

**Error Tracking:**
- None (no Sentry, Datadog, Rollbar, or external telemetry/analytics SDKs).

**Logs:**
- Structured JSON logs via Go `log/slog` to stdout, wrapped in `security.NewRedactingHandler` (redacts tokens, secrets, PINs, passwords, recovery keys, `Authorization`/`Cookie` headers, `X-Cyberdeck-*` auth headers, and URL userinfo) and `security.NewTeeHandler` writing into an in-memory 500-entry `LogRing` (`cmd/cyberdeck/main.go`, `internal/infra/security/redactor.go`, `internal/infra/security/logring.go`).
- Diagnostics endpoints and CLI: `GET /healthz` (unauthenticated liveness), `GET /api/v1/ops/doctor` (`ops:admin`), `GET /admin/v1/doctor`, `GET /api/v1/ops/logs` (`ops:admin`), `GET /admin/v1/logs`, and `--doctor` flags on both binaries.

## CI/CD & Deployment

**Hosting:**
- Self-hosted local binaries distributed via GitHub Releases (`.github/workflows/release.yml`, `.goreleaser.yml`) and sideloadable / F-Droid-structured Android APK (`clients/android/fastlane/metadata/android/`). No cloud backend or PaaS deployment.

**CI Pipeline:**
- GitHub Actions:
  - `.github/workflows/ci.yml` - Runs `static-checks` (`gofmt`, `go mod verify`, `bash -n`, `shellcheck`, `scripts/check-version.sh`, zero-CDN grep), `web-quality` (`npm --prefix web run verify`, bundle size summary, `npm audit --audit-level=high`), `security-audit` (`govulncheck`), `goreleaser-check`, `verify` (`./scripts/verify.sh`, `./scripts/verify_features.sh`, Go coverage artifact), `android-apk` (Docker build + `apksigner verify` + SHA-256), and final `ci-gate`.
  - `.github/workflows/release.yml` - Triggered on `v*` tags; checks version parity & `CHANGELOG.md`, audits & runs full verify suites, builds Android APK, runs GoReleaser v2 with keyless Sigstore `cosign` blob signing (`id-token: write`), and uploads APK + checksum to GitHub Release.
  - `.github/workflows/release-rollback.yml` - Manual `workflow_dispatch` to demote a bad tag to prerelease and restore a fallback release as `latest`.
- Dependency automation: `.github/dependabot.yml` (weekly grouped updates for `gomod`, `npm` in `/web`, `github-actions`, and `docker` in `/clients/android`, pinning ES5 toolchain majors).
- Local Git hook: `.githooks/pre-commit` blocks secret files/patterns, banned deps, unformatted Go, and version drift.

## Environment Configuration

**Required env vars:**
- None required to start `cyberdeck` or `cyberdeck-satellite` (zero-config first boot generates identity keys, `recovery.key`, `launch.secret`, and default `deck.json`).

**Optional env vars (tooling/runtime/build):**
- `XDG_CONFIG_HOME` - State directory override (`cmd/cyberdeck-satellite/main.go`, `scripts/cyberdeck-mcp-bridge.sh`).
- `CYBERDECK_CONFIG_DIR`, `CYBERDECK_MCP_URL` - Overrides for `scripts/cyberdeck-mcp-bridge.sh` (loopback URL strictly enforced).
- `CYBERDECK_REQUIRE_EMBEDDED_WEB` - Fails `internal/transport/es5gate_test.go` if embedded static web assets are missing (set to `1` in `scripts/verify.sh` and `scripts/verify_features.sh`).
- `DISPLAY`, `WAYLAND_DISPLAY`, `HYPRLAND_INSTANCE_SIGNATURE`, `SWAYSOCK`, `XDG_RUNTIME_DIR`, `PULSE_COOKIE`, `SHELL` - Host desktop/session discovery on Linux (`internal/providers/`).
- `KEYSTORE_PATH`, `KEYSTORE_PASS`, `KEY_ALIAS`, `KEY_PASS` - Optional persistent release keystore signing for `clients/android/build.sh` (falls back to generated debug keystore when unset).
- `GITHUB_TOKEN` / `GH_TOKEN` - GitHub Actions built-in release upload token (`.github/workflows/release.yml`, `.github/workflows/release-rollback.yml`).

**Secrets location:**
- Runtime host secrets: `<stateDir>/launch.secret` (`0600`), `<stateDir>/host_ed25519.key` (`0600`), `<stateDir>/host_tls.key` (`0600`), `<stateDir>/recovery.key` (`0600`), and encrypted `<stateDir>/secrets.enc.json` (`0600`, stores OBS password, MQTT password, CalDAV password, and `fleet_cred_*` tokens).
- Satellite secret: `<satelliteStateDir>/pairing.json` (`0600`).
- No secrets committed to repository; `.githooks/pre-commit` enforces filename and pattern blocks.

## Webhooks & Callbacks

**Incoming:**
- None (no external SaaS/HTTP webhook receivers). Local-only inbound event channels exist on Loopback Admin:
  - `POST /plugin/v1/events` - Local out-of-process plugin variable/feedback ingestion (`internal/plugins/host.go`, requires `X-Cyberdeck-Launch-Secret`).
  - `cyberdeck hook-event` CLI command - Invoked by local Claude Code / Codex / Gemini CLI hooks to forward agent lifecycle events to the Loopback Admin listener (`cmd/cyberdeck/install_hooks.go`, `internal/infra/hooks/installer.go`).

**Outgoing:**
- None (no outbound webhook dispatcher). External event integration is handled through persistent bidirectional OBS WebSocket v5 (`internal/integrations/obs/client.go`) and LAN MQTT v3.1.1 publish/subscribe (`internal/integrations/mqtt/client.go`) connections, plus TRMNL e-ink pull polling (`GET /api/v1/display`).

---

*Integration audit: 2026-12-22*
