# Cyberdeck Evaluation Guidelines & Target Compatibility Checklists

> **Purpose:** Acceptance criteria, security boundary verification rules, and target-device compatibility checklists for validating Cyberdeck across desktop daemons, modern browsers, legacy Android 4.4 / iOS 9–12 WebViews, TRMNL / ESP32 e-ink panels, and the Android Kiosk APK.

---

## 1. Automated Verification Gates (Baseline)

Every release or milestone change must pass all automated checks before acceptance:

| Gate | Command | Scope & Pass Criteria |
| :--- | :--- | :--- |
| **Repo Invariant & Banned-Artifact Audit** | `./scripts/verify.sh` (`[1/6]`) | Zero forbidden WebSocket, kernel driver, or Windows binary-packer references across `cmd/`, `internal/`, `web/`, `clients/`, `go.mod`, `go.sum`, `.goreleaser.yml`, `.github/`. |
| **Web Type-Check, Build, ES5 & Legacy CSS** | `npm --prefix web run verify` | `tsc --noEmit` clean; `node scripts/build.mjs` syncs `internal/transport/static/`; `npx es-check es5 dist/legacy/*.js` passes; `check-legacy-css.mjs` confirms zero CSS Grid, `aspect-ratio`, or `backdrop-filter`. |
| **Go Static Analysis** | `go vet ./cmd/... ./internal/...` | Zero warnings across all daemon and internal packages (never run `./...`, which scans `web/node_modules`). |
| **Go Race-Enabled Unit & Integration Suite** | `go test -race -count=1 ./cmd/... ./internal/...` | All tests pass under `-race` with zero data races, including `domain`, `store`, `feeds`, `app`, `mcp`, and `transport` feature coverage. |
| **Pure-Go `CGO_ENABLED=0` Cross-Compile** | `./scripts/verify.sh` (`[5/6]`) | Clean `CGO_ENABLED=0` builds for `linux/amd64`, `linux/arm64` (`-tags osusergo,netgo`), `windows/amd64`, `windows/arm64`, `darwin/amd64`, `darwin/arm64`, plus `cmd/cyberdeck-satellite` (`linux/arm` GOARM=7, `linux/arm64`). |
| **Live End-to-End Smoke Suite** | `./scripts/smoke_e2e.sh <bin>` | Verifies `0600` `launch.secret`, `401`/`404` listener isolation, QR/PIN pairing + one-time replay rejection, owner vs guest least-privilege scopes, `ARMED` interlock, e-ink PNG `<= 90 KB` + `nosniff`, and live MCP -> WS/SSE/XHR propagation. |
| **Extended Feature Verification Suite** | `./scripts/verify_features.sh` | Verifies `?profile=`, `GET /admin/v1/deck`, `GET /api/v1/approvals`, `GET /api/v1/mirror/displays`, WebRTC offer/capacity, `dirty_rects`, starter templates, Ed25519 plugin signing, audio routing profiles, Stream Deck HID/import, local TRMNL OTA firmware, `If-Match`/`Idempotency-Key`, multi-step macros + transitive `ARMED`, clipboard bounds, 13 MCP tools, E-Ink `hud\|focus\|agent\|radar` + `ETag`/`304`, `--emit-mcp-config`, and `/app/` + `/legacy/` serving. |
| **Dependency & Vulnerability Audits (CI)** | `govulncheck ./cmd/... ./internal/...` & `npm --prefix web audit --audit-level=high` | Zero known reachable Go vulnerabilities (`go 1.27.5` in `go.mod`) and zero high/critical npm vulnerabilities. |
| **Android Kiosk APK Build & Signature Verify** | `./clients/android/build.sh` (or Docker) + `apksigner verify --verbose` | Compiles against `platforms;android-35` / `build-tools;35.0.0` (`minSdk 19`, `targetSdk 35`, zero AndroidX) with verified v1/v2/v3 APK signatures. |

---

## 2. Target Device & Platform Compatibility Checklists

### 2.1 Desktop Daemon (`cmd/cyberdeck`) & Edge Satellite (`cmd/cyberdeck-satellite`)

- [ ] **Non-Root Enforcement (Unix):** Running as UID 0 without `--allow-root` fails fast with non-zero exit code.
- [ ] **Zero-CGO Static Binary:** `file cyberdeck` / `ldd` confirms no dynamic `libc` dependency on Linux (`-tags osusergo,netgo`).
- [ ] **Windows Packaging:** `go-winres` embeds PE `VSVersionInfo` metadata; binary is never compressed with packers; deep hardware sensors use opt-in `--sensor-bridge-url` only (zero kernel drivers).
- [ ] **macOS Headless Tray:** `tray_darwin.go` compiles and runs cleanly with headless fallback when GUI tray is unavailable (`gogpu/systray` tagged `linux || windows`).
- [ ] **Linux Input Permissions:** Non-root `/dev/uinput` injection works via `70-cyberdeck-uinput.rules` (`GROUP="input"`, `MODE="0660"`) or X11/Wayland backend reported by `--doctor`.
- [ ] **Telemetry Completeness:** `collectOnce` populates `CPUCores`, `TopProcs`, `NetRxBps`, `NetTxBps`, `FanRPM`, `GPUName`, `Containers`, and `UptimeSec`.
- [ ] **CLI Helpers:** `--version`, `--doctor`, `--list-plugins`, `--safe`, and `--emit-mcp-config` exit `0` without writing or printing `launch.secret`.

### 2.2 Modern Web UI (`/app/`)

Target engines: Current Chromium/Chrome, Firefox, Safari, Edge on desktop, Android, and iOS.

- [ ] **Responsive Layout Profiles:** Viewport breakpoints map to `phone` (`<= 640px`), `tablet` (`<= 1024px`), and `desktop` (`> 1024px`) for display projection while preserving `canonicalDeck` for editing and `PUT /api/v1/deck` (saving from phone/tablet never deletes hidden desktop widgets).
- [ ] **Industrial Monochrome & Themes:** All 5 themes (`dark`, `light`, `braun`, `field`, `eink`) maintain `>= 14:1` primary contrast, `#D71921` crimson accent reserved for live/armed/critical states, zero glassmorphism/gradients, and `>= 48x48px` touch targets.
- [ ] **Reactive Feedbacks & Multi-Step Macros:** Widgets render both `feedback.style` (`active`, `alert`, `ok`, `muted`) and `feedback.label` overrides; latching/cycling buttons and `action.kind = "page"` work smoothly; high-risk `macro.exec` forwards `armToken` over HTTP `POST /api/v1/command` and resets ARM state on consumption.
- [ ] **Telemetry & Diagnostics Widgets:** `processes`, `sensors`, `sparkline`, and `gauge` render `topProcs`, `cpuCores`, `net_rx`, `net_tx`, `cpu_temp`, `gpu_temp`, `fanRpm`, and `battery`.
- [ ] **Remote Input, Clipboard & Mirror:** Touchpad supports tap-to-click, middle-click, scroll strip (`kind: "scroll"`), sensitivity multiplier (`1x`/`1.5x`/`2.5x`), virtual keyboard/hotkeys (`input.keyboard`), bidirectional clipboard (`clipboard.read`/`clipboard.write`), and mirror Teleprompter Flip-H + display selector (`mirror.displays`) + FPS/quality/width + snapshot.
- [ ] **AI-Agent Fleet & Approval Queue:** `agent_status` renders `agentName`, `model`, `branch`, `currentTool`, token budget (`tokensUsed / tokenLimit`), `costUsd`, and 5-step milestone history; concurrent approvals queue cleanly with live countdown timers and optional operator reason input; `notify` toasts and `agent.cleared` deltas update UI immediately.
- [ ] **Android Native Bridge:** When `window.CyberdeckNative` is defined, button/quick-setting presses trigger `vibrate(15)` and Always-On-Display toggles `keepScreenOn(true/false)`.

### 2.3 Legacy ES5 Web UI (`/legacy/` — Android 4.4 KitKat & iOS 9–12)

Target engines: Android 4.4.4 WebView (Chromium 30), iOS 9–12 Safari / `WKWebView`, older FireOS / Kindle / Raspberry Pi kiosks.

- [ ] **Strict ES5 Bytecode & Syntax:** All emitted JS under `dist/legacy/*.js` passes `npx es-check es5` (`@babel/preset-env` targeting `chrome: "30"`, `ios: "9"`, `safari: "9"`, `sourceType: "script"`).
- [ ] **Zero ES6+ Runtime Prototypes:** Neither `web/runtime/*` nor `web/legacy/*` invokes `Array.prototype.includes`, `Array.prototype.find`, `String.prototype.startsWith`, `String.prototype.includes`, `Object.assign`, or `Object.entries` (verified via static inspection / runtime check on Chromium 30).
- [ ] **Legacy CSS Compatibility:** Zero `display: grid`, `grid-template`, `aspect-ratio`, `backdrop-filter`, or CSS gradients; layout uses block/table/`-webkit-flex` with `>= 48x48px` touch targets.
- [ ] **Transport & Auth Resilience:** Automatic fallback from WebSocket -> SSE -> XHR polling (`/api/v1/poll`) operates cleanly; `--allow-legacy-http` requires pairing-issued HMAC-SHA256 `cyberdeck_session` cookie or `Authorization: Bearer` token.
- [ ] **Feature Parity:** Legacy UI renders multi-item Approval Queue (with countdown + reason), `notify` status banner, rich `agent_status` metadata + steps, Sensors/Network/Top Processes card, Remote Touchpad + Hotkeys/Text + Clipboard Sync card, Mirror Flip-H + FPS/Width selector, and `CyberdeckNative.vibrate(15)` when hosted in the Android Kiosk shell.

### 2.4 Ambient E-Ink & TRMNL Displays (`ESP32` / e-paper clients)

- [ ] **Color & Payload Budget:** `/api/v1/render/frame.png` emits a valid PNG (`89504e470d0a1a0a`) with `<= 16` palette colors (6-color palette) and size `<= 90 KB` (`92160` bytes) across all 4 layouts (`hud`, `focus`, `agent`, `radar`) and both `eink`/`light`/`dark` themes.
- [ ] **Cache & Anti-Ghosting Parity:** `/api/v1/display` accepts `?w=`, `?h=`, `?theme=`, `?layout=` and emits `filename` (`cyberdeck-<8hex>.png`) and `etag` (`"sha256-<16hex>"`) matching `/api/v1/render/frame.png` identically, plus `full_refresh` periodic/state-transition anti-ghosting flag and adaptive `refresh_rate`.
- [ ] **Conditional GET (`304 Not Modified`):** Sending `If-None-Match: "sha256-<16hex>"` (or weak `W/"..."`) to `/api/v1/render/frame.png` returns `304 Not Modified` with an empty body to save e-ink battery and avoid panel flashes.
- [ ] **Non-Blocking Render:** E-Ink rendering uses cached `feeds.Provider.Cached()` and cached engine snapshots so slow Service Radar probes never stall frame delivery.
- [ ] **Display Token Isolation:** Unauthenticated `/api/v1/render/frame.png` and `/api/v1/display` return `401`; access succeeds via paired `hud:view` session or rotated `X-Cyberdeck-Display-Token` / `?displayToken=` (stored hashed in `display.hash`).

### 2.5 Android Kiosk APK (`clients/android`)

- [ ] **Zero-AndroidX & SDK Guarding:** `MainActivity.java` compiles against Android framework APIs only (`minSdkVersion 19`, `targetSdkVersion 35`), guarding `NsdServiceInfo.getAttributes()` (`>= 21`), `NotificationChannel` / `VibrationEffect` (`>= 26`), and edge-to-edge / cutout behavior (`>= 28`–`35`).
- [ ] **Multi-Packet Discovery:** UDP Beacon discovery loops `DatagramSocket.receive()` until `SocketTimeoutException`, collecting all LAN hosts (`hostId`, `hostname`, `port`, `tls`, `certFp`) alongside mDNS `NsdManager` entries into clickable host items.
- [ ] **Strict TOFU Fingerprint Integrity:** Clicking a discovered host populates `fpInput` **only** when `fpInput` is empty AND `certFp` is a valid 64-character hex SHA-256 fingerprint from UDP `BeaconPayload`—never from truncated 16-hex mDNS TXT `fp=`. `isPinnedOrigin` and `matchesPinnedCert` validate TLS server certificates strictly.
- [ ] **API 28+ Cleartext Policy:** `network_security_config.xml` permits cleartext only for `127.0.0.1`, `localhost`, and `10.0.2.2` (`adb reverse`). Entering or selecting a non-loopback `http://` URL on Android 9+ (`SDK >= 28`) surfaces a clear warning recommending `https://` + TOFU pin or `adb reverse`.
- [ ] **Saved Profiles & Origin-Pinned Native Bridge:** Saved profiles (`KEY_PROFILES`) render as `>= 48dp` quick-connect buttons; `CyberdeckNative` methods (`getDeviceInfo`, `setBrightness`, `keepScreenOn`, `setImmersive`, `vibrate`, `getAppVersion`) enforce `isPinnedOrigin` before executing.

---

## 3. Security Boundaries & Privacy Checklist

- [ ] **Dual-Listener Isolation (`ADR 0002`):** Loopback Admin (`127.0.0.1:9444`) rejects requests missing `X-Cyberdeck-Launch-Secret` with `401` (`0600` file `launch.secret`) — including `/mcp` and `/plugin/v1/*` — with explicit onboarding middleware exemptions strictly for the secret-free `GET`/`HEAD /admin/v1/ui` HTML shell and `/admin/v1/onboard*` bootstrap/session flow. Public Listener (`0.0.0.0:9443`) returns `404` for `/admin/*`, `/plugin/v1/*`, and `/mcp*`.
- [ ] **PROTOCOL.md v1 R1–R7 & Concurrency Contracts:**
  - **R1 WebRTC Mirroring:** `POST /api/v1/mirror/webrtc/offer` (`mirror:view`) negotiates Pure-Go `"cyberdeck-mirror"` DataChannel streaming (`<= 4` peers, `503 WEBRTC_CAPACITY_REACHED`, zero external STUN/TURN, `"CM"` 12-byte chunk framing) with MJPEG fallback on `/legacy/`.
  - **R2 E-Ink Partial-Refresh Hints:** `GET /api/v1/display` emits `dirty_rects` bounding boxes matching the same `(w, h, theme, layout)` frame metadata and `etag` as `GET /api/v1/render/frame.png`.
  - **R3 Starter Templates:** `GET /api/v1/templates` (`hud:view`) lists 4 bundled templates; `POST /api/v1/deck/templates/apply` and `POST /admin/v1/templates/apply` (`ops:admin` + `ARMED` on public) support non-destructive `merge` and confirmed `replace` (`409 TEMPLATE_OVERWRITE_CONFIRM_REQUIRED`).
  - **R4 Ed25519 Signed Plugin Manifests:** `GET/POST/DELETE /admin/v1/plugins/keys` manages `<stateDir>/trusted_plugin_keys.json` (`0600`); `/plugin/v1/register` verifies `cyberdeck-plugin-manifest-v1` Ed25519 signatures and rejects invalid/untrusted signatures with `403`.
  - **R5 Audio Routing Profiles:** `GET /api/v1/audio/profiles` (`hud:view`) and `PUT`/`POST snapshot`/`POST apply`/`DELETE /api/v1/audio/profiles/:id` (`audio:write`) persist named profiles atomically and broadcast `audio.profile.applied`.
  - **R6 Stream Deck HID & Pack Import:** `GET /api/v1/streamdeck/devices` (`hud:view`), `POST /api/v1/streamdeck/brightness` (`macros:exec`), `POST /api/v1/deck/import/streamdeck` (`ops:admin` + `ARMED`), and `GET /api/v1/icons/:pack/:name` (`hud:view`, `nosniff` + sandbox CSP).
  - **R7 Local TRMNL OTA Firmware:** `GET/POST upload/POST state/DELETE /admin/v1/firmware*` stages local `.bin`/`.ota` binaries (`<= 16 MiB`, zero internet fetches); `GET /api/v1/display` advertises OTA metadata when enabled and `GET /api/v1/display/firmware/:name` validates optional `?sha256=` (`409 FIRMWARE_CHECKSUM_MISMATCH`).
  - **Optimistic Concurrency & Idempotency:** Canonical `GET /api/v1/deck` and `GET /admin/v1/deck` emit `ETag`; `If-Match` mismatches on `PUT /api/v1/deck`, `POST /admin/v1/deck`, template apply, and Stream Deck import return `412 PRECONDITION_FAILED`; `Idempotency-Key` on `POST /api/v1/notes` and `POST /admin/v1/backups/create` replays matching responses (`Idempotency-Replayed: true`), rejects body reuse with `422`, and rejects in-flight duplicates with `409`.
- [ ] **Least-Privilege Pairing:** First/owner elevated scopes require explicit Loopback Admin approval (QR `pairToken` auto-approve caps the first/owner device to `DefaultOwnerSafeScopes` and never auto-grants `input:pointer`, `input:keyboard`, `terminal:pty`, or `ops:admin`; PIN pairing requires explicit approval); non-owner devices default strictly to `["hud:view", "telemetry:read"]`.
- [ ] **Scope Enforcement Across All New Endpoints:**
  - `hud:view`: `GET /api/v1/deck`, `GET /api/v1/notes`, `GET /api/v1/approvals`, `GET /api/v1/templates`, `GET /api/v1/audio/profiles`, `GET /api/v1/streamdeck/devices`, `GET /api/v1/icons/:pack/:name`
  - `telemetry:read`: `GET /api/v1/telemetry`, `feeds.fetch`
  - `macros:exec`: `macro.exec`, `POST /api/v1/notes`, `note.create`, `POST /api/v1/files/upload`, `POST /api/v1/streamdeck/brightness`
  - `mirror:view`: `GET /api/v1/mirror/displays`, `mirror.displays`, `frame.jpg`, `stream`
  - `input:pointer`: `input.pointer` (`move`, `click`, `scroll`)
  - `input:keyboard`: `input.keyboard`, `clipboard.read`, `clipboard.write`
  - `ops:admin`: `page.select` (global `Deck.ActivePageID` mutation; server does **not** require/consume `ARMED` interlock — modern web client guards `SYNC HOST`/`params.syncHost` behind local `armToken` state, while normal page switches are local-only)
  - `ops:admin` + `ARMED`: `PUT /api/v1/deck`, template apply, Stream Deck import, and any `HighRisk` macro (including transitive nested `MacroStep` references)
  - `terminal:pty` + `ARMED`: `GET /api/v1/pty/ws`
- [ ] **Log Redaction & Clipboard Privacy:** `security.RedactingHandler` scrubs `token`, `secret`, `pin`, `recovery_key`, `Authorization`, and `Cookie`; `clipboard.read` and `clipboard.write` never log clipboard text.
- [ ] **Atomic Persistence:** `Deck`, devices, recovery escrow, `display.hash`, and `launch.secret` persist via `validate -> temp file in same dir -> fsync -> atomic rename`.
- [ ] **MCP Bridge Hygiene:** `scripts/cyberdeck-mcp-bridge.sh` reads `launch.secret` locally, injects `X-Cyberdeck-Launch-Secret` without exposing it to stdout, stderr, or process arguments, and connects only to loopback (`127.0.0.1`).
