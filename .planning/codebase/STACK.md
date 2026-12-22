---
last_mapped_commit: 25e12401ed921c97f24f89cb7b6bd55c69ad8476
last_mapped_at: 2026-12-22
---
# Technology Stack

**Analysis Date:** 2026-12-22

## Languages

**Primary:**
- Go `1.27.5` (`go.mod`) - Host daemon (`cmd/cyberdeck/`), edge/SBC satellite daemon (`cmd/cyberdeck-satellite/`), domain logic, transport/HTTP/WebSocket/WebRTC servers, MCP JSON-RPC 2.0 server, plugin host, SQLite persistence, and pure-Go OS providers (`internal/`).

**Secondary:**
- TypeScript `5.9.3` locked (`^5.8.3` in `web/package.json`) - Shared browser runtime (`web/runtime/`), modern ES2020+ UI (`web/modern/`), and legacy ES5-target UI (`web/legacy/`).
- Java (source/target `8` in `clients/android/build.sh`) - Zero-AndroidX Android Kiosk shell (`clients/android/src/io/cyberdeck/kiosk/`) and dependency-free JVM unit tests (`clients/android/tests/`).
- CSS3 / Legacy CSS - Dual stylesheets for modern UI (`web/modern/styles.css`) and ES5/old-WebView UI (`web/legacy/styles.css`), plus shared design tokens (`assets/design-tokens.css`, `assets/design-tokens.json`).
- HTML5 - Static entry pages (`web/modern/index.html`, `web/legacy/index.html`), embedded Loopback Admin UI (`internal/transport/admin_ui.go`), and standalone presentation deck (`docs/deck/index.html`).
- Bash / POSIX Shell - Verification gates, smoke tests, version checks, MCP stdio bridge, git hooks, and APK build pipeline (`scripts/*.sh`, `.githooks/pre-commit`, `clients/android/build.sh`).
- Python 3 (stdlib only, no third-party packages) - Cross-artifact version parity check (`scripts/check-version.sh`), deterministic SVG brand generator (`scripts/gen_brand_assets.py`), inline PNG launcher icon generator (`clients/android/build.sh`), and CI gate aggregation (`.github/workflows/ci.yml`).

## Runtime

**Environment:**
- Go `1.27.5` (`go.mod`, compiled with `CGO_ENABLED=0` across all targets; Linux builds pass `-tags osusergo,netgo`). Verified in workspace with `go version go1.27.5-X:nodwarf5 linux/amd64`.
- Node.js `22` pinned in CI (`.github/workflows/ci.yml`, `.github/workflows/release.yml`) for web builds and verification only (no Node.js runtime in production; built assets are embedded via `//go:embed all:static` in `internal/transport/static.go`). Local workspace runs Node `v26.13.1` / npm `11.20.0`.
- Eclipse Temurin JDK `17` (`eclipse-temurin:17-jdk` in `clients/android/Dockerfile`) and Android API `35` SDK (`minSdkVersion="19"`, `targetSdkVersion="35"` in `clients/android/AndroidManifest.xml`).
- Target browser engines:
  - Modern UI (`/app/`): ES2020+ browsers (`target: ["es2020"]` in `web/scripts/build.mjs`).
  - Legacy UI (`/legacy/`): Strict ES5 targeting Android 4.4 (Chromium `30`) and iOS `9`–`12` Safari (`targets: { chrome: "30", ios: "9", safari: "9" }` in `web/scripts/build.mjs`).

**Package Manager:**
- Go Modules (`go.mod`, `go.sum`) - Lockfile/checksum file: present (`go.sum`, verified with `go mod verify`).
- npm (`web/package.json`, `web/package-lock.json`, `lockfileVersion: 3`) - Lockfile: present (`web/package-lock.json`, CI uses `npm --prefix web ci`).
- Android SDK (`sdkmanager`) - Zero Gradle, zero Maven, zero AndroidX dependencies.

## Frameworks

**Core:**
- Go standard library `net/http` (Go 1.22+ method+pattern routing) - Dual HTTP/HTTPS listeners (Loopback Admin and Public LAN/Tailscale/ADB), MCP HTTP server, and `/plugin/v1` host (`internal/transport/server.go`, `internal/transport/routes_public.go`, `internal/transport/routes_admin.go`, `internal/mcp/server.go`, `internal/plugins/host.go`).
- Go standard library `database/sql` + `modernc.org/sqlite` `v1.64.0` - Pure-Go SQLite in WAL mode (`internal/infra/store/metrics.go`).
- Go standard library `log/slog` - Structured JSON logging wrapped in secret-redacting and ring-buffer tee handlers (`cmd/cyberdeck/main.go`, `internal/infra/security/redactor.go`, `internal/infra/security/logring.go`).
- Go standard library `embed` (`//go:embed all:static`) - Embeds compiled `/app/` and `/legacy/` web bundles directly into the Go binary (`internal/transport/static.go`).
- Vanilla TypeScript + DOM / Canvas 2D API - Zero frontend runtime framework (no React/Vue/Svelte) and zero external CDN dependencies (enforced in `.github/workflows/ci.yml`).
- Pure Android Framework (`android.app.Activity`, `android.webkit.WebView`, `android.net.nsd.NsdManager`) - Zero AndroidX / Jetpack (`clients/android/src/io/cyberdeck/kiosk/MainActivity.java`).

**Testing:**
- Go `testing` package with `-race -count=1` across `./cmd/...` and `./internal/...` (`scripts/verify.sh`, `scripts/verify_features.sh`), including release contract tests (`internal/releasecheck/contract_test.go`) and ES5 embedded-asset gate tests (`internal/transport/es5gate_test.go`).
- `es-check` `8.0.2` (`^8.0.0` in `web/package.json`) - Hard ES5 syntax verification on `web/dist/legacy/*.js`.
- Custom legacy CSS invariant checker (`web/scripts/check-legacy-css.mjs`) - Rejects `display: grid`, `grid-template`, `aspect-ratio`, and `backdrop-filter` in `web/dist/legacy/styles.css`.
- Dependency-free JVM test harnesses (`clients/android/tests/KioskHelpersTest.java`, `clients/android/tests/OriginPinTest.java`).
- Live E2E bash verification suites (`scripts/smoke_e2e.sh`, `scripts/verify_features.sh`).

**Build/Dev:**
- `esbuild` `0.25.12` (`^0.25.0`) - Bundles `web/modern/app.ts` to ES2020 IIFE, bundles `web/legacy/legacy.ts` to ES2015 IIFE, and minifies CSS (`web/scripts/build.mjs`).
- `@babel/core` `7.29.21` (`^7.28.0`) + `@babel/preset-env` `7.29.20` (`^7.28.0`) - Downlevels the legacy bundle strictly to ES5 with `sourceType: "script"`, `useBuiltIns: false`, `modules: false`, and `exclude: ["transform-typeof-symbol"]` (`web/scripts/build.mjs`). Note: `.agents/skills/cyberdeck-es5-gate/SKILL.md` allows `@swc/core` or `@babel/core`, and this repo uses `@babel/core`.
- `typescript` `5.9.3` (`^5.8.3`) - Type-check only (`tsc --noEmit` via `web/tsconfig.json`). Do not upgrade blindly to TypeScript 7 (blocked in `.github/dependabot.yml` because TS 7 drops ES5 target support; Babel 8 and `es-check` 9 major bumps are also held in Dependabot).
- GoReleaser v2 (`.goreleaser.yml`, `goreleaser/goreleaser-action@v7`) - Cross-compiles, archives (`tar.gz` / `zip`), and emits SHA-256 `checksums.txt`. Never invokes UPX (enforced by `scripts/verify.sh`, `.githooks/pre-commit`, and `internal/releasecheck/contract_test.go`).
- `github.com/tc-hib/go-winres` `v0.3.3` - Embeds Windows PE `VSVersionInfo` and `PerMonitorV2` DPI-aware manifest from `cmd/cyberdeck/winres/winres.json` (`.goreleaser.yml`).
- `sigstore/cosign` (`sigstore/cosign-installer@v4.1.4`) - Keyless Sigstore blob signing of `checksums.txt` (`.goreleaser.yml`, `.github/workflows/release.yml`).
- `govulncheck` (`golang.org/x/vuln/cmd/govulncheck@latest`) and `npm --prefix web audit --audit-level=high` - Vulnerability scanning in CI and release workflows.
- Android SDK command-line tools (`aapt2`, `javac`, `d8`, `zipalign`, `apksigner` from `build-tools;35.0.0`, `platforms;android-35`) inside `clients/android/Dockerfile` and `clients/android/build.sh`.
- `shellcheck` (`--severity=error`) and `gofmt` - Static linting in `.github/workflows/ci.yml` and `.githooks/pre-commit`.

## Key Dependencies

**Critical (Direct Go Modules in `go.mod`):**
- `github.com/coder/websocket` `v1.8.17` - Exclusive WebSocket client/server library across the entire repo (`internal/transport/stream_handlers.go`, `internal/transport/pty_handler.go`, `internal/integrations/obs/client.go`, `internal/satellite/client.go`). `github.com/gorilla/websocket` is explicitly banned (`AGENTS.md`, `scripts/verify.sh`).
- `github.com/pion/webrtc/v4` `v4.2.30` - Pure-Go WebRTC DataChannel (`cyberdeck-mirror`) screen mirroring with zero external STUN/TURN servers (`internal/providers/mirror/webrtc.go`).
- `modernc.org/sqlite` `v1.64.0` - Pure-Go CGO-free SQLite driver for telemetry ring overflow (24h retention) and AI agent token/cost usage history (30-day retention) (`internal/infra/store/metrics.go`, `internal/infra/store/metrics_agent.go`).
- `github.com/shirou/gopsutil/v4` `v4.26.11` - Cross-platform user-space CPU, memory, disk, host uptime, load, network I/O, and process telemetry (`internal/providers/telemetry/telemetry_common.go`).
- `github.com/skip2/go-qrcode` `v0.0.0-20200617195104-da1b6568686e` - Monochrome PNG and Unicode half-block terminal QR generation for pairing and ephemeral LAN shares (`internal/infra/discovery/qr.go`).
- `github.com/creack/pty` `v1.1.24` - POSIX pseudo-terminal (`/dev/ptmx`) spawning on Linux/macOS (`internal/providers/pty/pty_unix.go`).
- `github.com/charmbracelet/x/conpty` `v0.2.0` - Pure-Go Windows ConPTY pseudo-terminal support (`internal/providers/pty/pty_windows.go`).
- `github.com/godbus/dbus/v5` `v5.2.4` - Pure-Go D-Bus client for Linux MPRIS media control (`internal/providers/media/media_linux.go`), Wayland `xdg-desktop-portal` RemoteDesktop probe (`internal/providers/input/input_linux.go`), and `org.freedesktop.login1.Session` lock-state monitoring (`internal/providers/window/window_linux.go`).
- `github.com/jfreymuth/pulse` `v0.1.3` - Pure-Go PulseAudio native protocol (PipeWire-pulse compatible, capped at protocol v32) for Linux master/per-app volume and monitor peak VU metering (`internal/providers/audio/audio_linux.go`, `internal/providers/audio/peak_linux.go`).
- `github.com/go-ole/go-ole` `v1.2.6` + `github.com/moutend/go-wca` `v0.3.0` - Pure-Go Windows COM/WASAPI (`IAudioEndpointVolume`, `IAudioSessionManager2`, render peak meter) bindings (`internal/providers/audio/audio_windows.go`, `internal/providers/audio/peak_windows.go`).
- `github.com/gogpu/systray` `v0.4.2` - Pure-Go system tray for Linux (SNI D-Bus) and Windows (`Shell_NotifyIconW`) (`internal/providers/tray/tray.go`). Skipped on macOS (`internal/providers/tray/tray_darwin.go`).
- `golang.org/x/sys` `v0.51.0` - Low-level Unix/Windows syscalls for TUI terminal raw mode (`cmd/cyberdeck/tui_term_*.go`) and Linux `/dev/hidraw` `HIDIOCSFEATURE` ioctls (`internal/providers/streamdeck/hid_linux.go`).

**Infrastructure (Notable Indirect Go Modules in `go.mod`):**
- `modernc.org/libc` `v1.80.1`, `modernc.org/memory` `v1.12.1`, `modernc.org/mathutil` `v1.7.1`, `github.com/ncruces/go-strftime` `v1.1.0`, `github.com/remyoudompheng/bigfft` `v0.0.0-20230129092748-24d4a6f8daec`, `github.com/dustin/go-humanize` `v1.1.0`, `github.com/google/uuid` `v1.6.0` - Pure-Go SQLite runtime dependencies.
- `github.com/pion/*` (`datachannel`, `dtls/v3`, `ice/v4`, `interceptor`, `logging`, `mdns/v2`, `randutil`, `rtcp`, `rtp`, `sctp`, `sdp/v3`, `srtp/v3`, `stun/v4`, `transport/v5`, `turn/v5`), `github.com/wlynxg/anet` `v0.0.5`, `golang.org/x/crypto` `v0.53.0`, `golang.org/x/net` `v0.56.0`, `golang.org/x/time` `v0.14.0` - Transitive WebRTC stack dependencies.
- `github.com/ebitengine/purego` `v0.11.3` (pulled by `gopsutil/v4`) and `github.com/go-webgpu/goffi` `v0.6.10` (pulled by `gogpu/systray`) - Important Darwin constraint: both include `fakecgo` `_cgo_init` shims that collide under `CGO_ENABLED=0` on macOS, so `internal/providers/tray/tray_darwin.go` uses a headless fallback and `internal/providers/streamdeck/hid_darwin.go` uses `ioreg` read-only discovery without importing `purego`/`goffi`.
- `github.com/yusufpapurcu/wmi` `v1.2.4`, `github.com/power-devops/perfstat`, `github.com/tklauser/go-sysconf`, `github.com/tklauser/numcpus`, `github.com/lufia/plan9stats` - Transitive `gopsutil/v4` OS collectors.
- `github.com/mattn/go-isatty` `v0.0.24` - Transitive TTY detection dependency.

**Web Dev Dependencies (`web/package.json` — zero runtime npm dependencies):**
- `@babel/core` `^7.28.0` (`7.29.21`), `@babel/preset-env` `^7.28.0` (`7.29.20`), `es-check` `^8.0.0` (`8.0.2`), `esbuild` `^0.25.0` (`0.25.12`), `typescript` `^5.8.3` (`5.9.3`).

**Banned Dependencies / Artifacts:**
- `github.com/gorilla/websocket` (use `github.com/coder/websocket`).
- `WinRing0.sys` / `WinRing0x64.sys` (guarded by `internal/providers/telemetry/ring0_guard.go` and `scripts/verify.sh`).
- UPX binary packer on Windows binaries (`.goreleaser.yml`, `scripts/verify.sh`, `internal/releasecheck/contract_test.go`).
- External CDNs (e.g., `unpkg.com`, `cdn.jsdelivr.net`, `fonts.googleapis.com`) in `web/` (blocked by `.github/workflows/ci.yml`).

## Configuration

**Environment:**
- No `.env` files exist in the repository; host and satellite binaries are configured via CLI flags and persisted state files under `os.UserConfigDir()/cyberdeck` (or `--config`) and `~/.config/cyberdeck-satellite` (or `--state-dir`).
- Key host CLI flags (`cmd/cyberdeck/main.go`): `--config`, `--bind-admin` (default `127.0.0.1:9444`), `--bind-public` (default `0.0.0.0:9443`), `--allow-legacy-http`, `--allow-root`, `--safe`, `--headless`, `--demo`, `--doctor`, `--list-plugins`, `--emit-mcp-config`, `--open-onboarding`, `--sensor-bridge-url`, `--version`.
- Key satellite CLI flags (`cmd/cyberdeck-satellite/main.go`): `--host`, `--pin`, `--pair-token`, `--token`, `--host-fp`, `--tier`, `--name`, `--state-dir`, `--allow-legacy-http`, `--allow-root`, `--satellite-hardware`, `--input-dev`, `--battery-path`, `--thermal-path`, `--charge-guard-path`, `--dns-listen`, `--dns-blocklist`, `--dns-upstream`, `--doctor`, `--version`.
- Runtime/tooling environment variables read by the repo: `XDG_CONFIG_HOME`, `XDG_RUNTIME_DIR`, `DISPLAY`, `WAYLAND_DISPLAY`, `HYPRLAND_INSTANCE_SIGNATURE`, `SWAYSOCK`, `PULSE_COOKIE`, `SHELL`, `CYBERDECK_CONFIG_DIR`, `CYBERDECK_MCP_URL`, `CYBERDECK_REQUIRE_EMBEDDED_WEB`, `CI`, and optional Android release signing vars `KEYSTORE_PATH`, `KEYSTORE_PASS`, `KEY_ALIAS`, `KEY_PASS` (`clients/android/build.sh`).

**Build:**
- `go.mod`, `go.sum` - Go module definition and checksums.
- `web/package.json`, `web/package-lock.json`, `web/tsconfig.json`, `web/scripts/build.mjs`, `web/scripts/check-legacy-css.mjs` - Dual modern/legacy web build and ES5/CSS verification pipeline outputting to `web/dist/` and syncing to `internal/transport/static/`.
- `.goreleaser.yml` - Multi-platform release build matrix and Cosign signing.
- `cmd/cyberdeck/winres/winres.json` - Windows PE metadata and manifest.
- `clients/android/Dockerfile`, `clients/android/build.sh`, `clients/android/AndroidManifest.xml`, `clients/android/res/xml/network_security_config.xml` - Reproducible zero-AndroidX APK build.
- `.editorconfig`, `.gitattributes`, `.githooks/pre-commit` - Formatting, line-ending, and pre-commit secret/invariant/gofmt/version checks.
- `scripts/check-version.sh` - Enforces SemVer parity across `cmd/cyberdeck/main.go`, `cmd/cyberdeck-satellite/main.go`, `cmd/cyberdeck/winres/winres.json`, `web/package.json`, `web/package-lock.json`, `clients/android/AndroidManifest.xml`, and F-Droid changelog (`clients/android/fastlane/metadata/android/en-US/changelogs/`).

## Platform Requirements

**Development:**
- Go `1.27.5+` (CGO disabled), Node.js `22+` with npm, Bash, Python 3, optional `shellcheck`, and Docker (or local JDK `17` + Android SDK `35`) for APK builds.
- Run `./scripts/verify.sh` (runs invariant audit, version check, `npm --prefix web run verify`, `go vet`, `go test -race`, 8-target `CGO_ENABLED=0` cross-compile matrix, and `scripts/smoke_e2e.sh`).

**Production:**
- `cyberdeck` single static-style binary (`CGO_ENABLED=0`, no external runtime libs): `linux/amd64`, `linux/arm64` (`-tags osusergo,netgo`), `windows/amd64`, `windows/arm64` (`-H=windowsgui` with PE resources, uncompressed), `darwin/amd64`, `darwin/arm64` (`.goreleaser.yml`).
- `cyberdeck-satellite` binary (`CGO_ENABLED=0 -tags osusergo,netgo`): `linux/armv7` (`GOARM=7`), `linux/arm64`.
- Refuses UID `0` execution on Unix unless `--allow-root` is passed (`cmd/cyberdeck/root_unix.go`, `cmd/cyberdeck-satellite/root_unix.go`).
- Android Kiosk APK (`clients/android/cyberdeck-kiosk.apk`): Android `4.4` (API `19`) through Android `15` (API `35`).
- Optional host user-space binaries leveraged gracefully when present (degrade cleanly if missing): `nvidia-smi` (Linux/Windows GPU), `grim` (Wayland capture), `scrot` (X11 capture), `screencapture` (macOS capture), `ydotool` / `xdotool` (Linux input/window), `hyprctl` / `swaymsg` (Wayland WM IPC), `wl-copy` / `wl-paste` / `xclip` (Linux clipboard), `pbcopy` / `pbpaste` / `osascript` (macOS), `powershell` / `clip` (Windows), `ioreg` (macOS HID read-only enumeration), and `git` (read-only repo status).

---

*Stack analysis: 2026-12-22*
