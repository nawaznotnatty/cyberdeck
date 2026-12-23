# Cyberdeck Wire, Pairing, Plugin, E-Ink & MCP Protocol Specification (v1)

## 1. Dual-Listener Architecture

| Listener | Default Bind | Auth Requirement | Exposed Surfaces |
| --- | --- | --- | --- |
| **Loopback Admin** | `127.0.0.1:9444` | `X-Cyberdeck-Launch-Secret` (32-byte random hex, file mode `0600`, constant-time compare; sole credential for `/mcp` and `/plugin/v1/*` — only `GET`/`HEAD /admin/v1/ui` and `/admin/v1/onboard*` have onboarding middleware exemptions) | `/admin/v1/*`, `/plugin/v1/*`, `/mcp` |
| **Public Network** | `0.0.0.0:9443` (TLS) | Paired device credential / HMAC session token (except pairing bootstrap + static assets + `/healthz`) | `/`, `/app/*`, `/legacy/*`, `/api/v1/*`, `/api/v1/render/frame.png`, `/api/v1/display` |

Admin routes MUST never be mounted or proxied on the Public Network listener. Android `adb reverse` tunnels terminate on the Public Network listener and receive zero implicit trust.

## 2. Capability Scopes

```text
hud:view        Read deck layout, pages, themes, and live state deltas
telemetry:read  Read CPU/RAM/GPU/network/disk/battery/feed snapshots & history
macros:exec     Execute configured macros and safe widget actions
audio:write     Adjust master/per-app volume, mute, and media transport
input:pointer   Inject relative/absolute pointer movement, clicks, and scroll
input:keyboard  Inject keyboard presses and text entry
mirror:view     Access screen mirror MJPEG/JPEG frames and WebRTC signaling
terminal:pty    Open interactive PTY sessions (requires ARMED interlock)
ops:admin       Execute destructive/system ops actions (requires ARMED interlock)
```

- **First/owner device** may request full scopes during explicit Loopback Admin pairing approval.
- **Subsequent devices** default strictly to `["hud:view", "telemetry:read"]`.
- `terminal:pty`, `ops:admin`, `input:pointer`, and `input:keyboard` are disabled by default until explicitly granted.

## 3. Pairing & TOFU Flow

1. Desktop starts pairing window via `POST /admin/v1/pairing/open` (Loopback Admin), generating a short-lived 6-digit PIN + nonce + QR payload:
   ```json
   {
     "v": 1,
     "hostId": "<ed25519-pub-sha256>",
     "certFp": "<sha256-of-tls-cert-der>",
     "hosts": ["192.168.1.10:9443", "100.64.1.2:9443"],
     "pin": "482910",
     "token": "<one-time-pair-token>",
     "expiresAt": "2026-12-20T00:05:00Z"
   }
   ```
2. Client sends `POST /api/v1/pair/request` on the Public Listener with `{ "deviceName", "deviceType", "pin" | "pairToken", "requestedScopes", "clientPubKey" }`.
3. A valid one-time QR `pairToken` is consumed on first use; when `autoApproveQR` is enabled (default `true`), QR pairing auto-approves **with safe default scopes only** (`hud:view`, `telemetry:read`, `macros:exec`, `audio:write`, `mirror:view` for the first/owner device; strictly `hud:view`, `telemetry:read` for subsequent devices) and never auto-grants high-risk scopes (`input:pointer`, `input:keyboard`, `terminal:pty`, `ops:admin`). 6-digit PIN pairing (or QR when `autoApproveQR` is disabled) returns `202 Accepted` (`pending_approval`) until confirmed on Loopback Admin via `POST /admin/v1/pairing/approve`. Once approved, the daemon issues:
   - `deviceId`
   - `credential` (opaque revocable token stored hashed on server)
   - `legacySessionToken` (HMAC-SHA256 signed token carrying `deviceId`, `iat`, `exp`, `scopes`, usable via `HttpOnly` cookie `cyberdeck_session` or `Authorization: Bearer <token>` when `--allow-legacy-http` is enabled)
   - `scopes` (effective granted scopes)
   - `hostCertFp` and `hostPubKey` (for TOFU pinning)
4. All subsequent non-pairing requests on `/api/v1/*` without a valid credential or session token return `401 Unauthorized`. Requests lacking the required scope return `403 Forbidden`.

## 4. `LOCKED -> ARMED` Interlock

High-risk operations (`terminal:pty`, `ops:admin` routes such as `PUT /api/v1/deck`, template apply, Stream Deck import, and `HighRisk` / transitively high-risk macros) require a **single-use** interlock token:
1. `POST /api/v1/interlock/arm` with `{ "scope": "terminal:pty" }` returns `{ "armToken": "...", "scope": "...", "expiresAt": "..." }` (default TTL `30s`, bound to the requesting `deviceId` and `scope`).
2. Protected calls include header `X-Cyberdeck-Arm-Token: <armToken>` (or query param `armToken` on WS upgrade / `armToken` body field on `POST /api/v1/command`). `ArmManager.Consume` atomically validates `(deviceId, scope, expiresAt)` and deletes the token hash on first valid use; reusing a consumed or expired token returns `403 Forbidden`.
3. `POST /api/v1/interlock/lock` disarms immediately, revoking all unused interlock tokens for the requesting device.

## 5. Three-Tier Transport Protocol

All envelopes use JSON:
```json
{
  "type": "state.delta | telemetry.snapshot | deck.updated | agent.status | agent.cleared | approval.request | approval.resolved | feedback.update | notify | note.added | plugin.event | audio.profile.applied | host.state | window.active | ping | pong | error | cmd.ack | pty.data | pty.resize",
  "id": "optional-correlation-id",
  "ts": 1766185200000,
  "payload": {}
}
```

- `state.sync` (via `POST /api/v1/command`) returns `{ "agentTiles", "approvals", "hostState", "window", "notes", "feedbacks", "vars", "audioProfiles", "activeAudioProfile" }`.

- **WebSocket:** `GET /api/v1/ws` (powered by `github.com/coder/websocket`). Server sends ping every `ping_interval` (default `15s`); idle read deadline is strictly `ping_interval + pong_timeout` (`15s + 10s = 25s`).
- **SSE Fallback:** `GET /api/v1/events` (`text/event-stream`) emitting `event: cyberdeck` frames. Commands submitted via `POST /api/v1/command`.
- **XHR Polling Fallback:** `GET /api/v1/poll?since=<seq>&timeout=<ms>` returning `{ "seq": 42, "events": [...] }`.

## 6. Key Public API Endpoints

| Method | Path | Scope | Description |
| --- | --- | --- | --- |
| `GET` | `/healthz` | none | Minimal liveness probe (`{"status":"ok"}`) |
| `GET` | `/api/v1/pair/info` | none | Public host ID, TLS fingerprint, legacy HTTP flag (no secrets) |
| `POST` | `/api/v1/pair/request` | none | Submit PIN or QR token to request pairing |
| `GET` | `/api/v1/capabilities` | `hud:view` | Real OS provider capabilities (including `webrtc`, `streamdeck`) + host lock state |
| `GET` | `/api/v1/deck` | `hud:view` | Active deck, pages, sticky widgets, expressions, triggers, collections, `serviceProbes`, `audioProfiles`; returns `ETag` when unprojected; optional `?profile=default\|phone\|tablet\|desktop` returns a non-mutating projected view |
| `PUT` | `/api/v1/deck` | `ops:admin` + ARMED | Validate & atomically persist updated canonical deck config; honors optional `If-Match` (`412 PRECONDITION_FAILED` on concurrent modification) |
| `GET` | `/api/v1/templates` | `hud:view` | List the 4 curated starter deck templates (`obs-broadcast`, `kubernetes-ops`, `ai-coding-fleet`, `sim-racing-telemetry`) |
| `POST` | `/api/v1/deck/templates/apply` | `ops:admin` + ARMED | Non-destructively merge or confirmed-replace a starter template into the active deck (honors `If-Match`) |
| `GET` | `/api/v1/audio/profiles` | `hud:view` | List configured audio routing profiles (`focus`, `call`, `stream`, custom) and `activeProfile` for the requesting client |
| `PUT` | `/api/v1/audio/profiles/:id` | `audio:write` | Create or update a named audio routing profile (persisted atomically) |
| `POST` | `/api/v1/audio/profiles/:id/snapshot` | `audio:write` | Snapshot live host master and per-app audio state into profile `:id` |
| `POST` | `/api/v1/audio/profiles/:id/apply` | `audio:write` | Apply audio routing profile `:id` and broadcast `audio.profile.applied` |
| `DELETE` | `/api/v1/audio/profiles/:id` | `audio:write` | Delete audio routing profile `:id` atomically |
| `GET` | `/api/v1/streamdeck/devices` | `hud:view` | Enumerate connected Elgato Stream Deck HID devices and pure-Go HID backend capability |
| `POST` | `/api/v1/streamdeck/brightness` | `macros:exec` | Set Stream Deck LCD brightness (`0..100`, optional `devicePath`) |
| `POST` | `/api/v1/deck/import/streamdeck` | `ops:admin` + ARMED | Import a `.streamDeckProfile` or `.streamDeckPlugin` archive (multipart `file` or raw zip body; `?mode=merge\|replace&confirmOverwrite=true`) |
| `GET` | `/api/v1/icons/:pack/:name` | `hud:view` | Serve extracted Stream Deck pack icon (`?token=` supported; `X-Content-Type-Options: nosniff`, `Content-Security-Policy: sandbox`) |
| `GET` | `/api/v1/notes` | `hud:view` | List persisted quick notes |
| `POST` | `/api/v1/notes` | `macros:exec` | Create a quick note (honors optional `Idempotency-Key`) and publish `note.added` |
| `GET` | `/api/v1/approvals` | `hud:view` | List active and recent MCP approval prompts |
| `GET` | `/api/v1/telemetry` | `telemetry:read` | Latest cached telemetry snapshot (including `cpuCores`, `topProcs`, `netRxBps`, `netTxBps`, `fanRpm`, `gpuName`, `containers`) |
| `GET` | `/api/v1/telemetry/history` | `telemetry:read` | Bounded history series from ring buffer / SQLite WAL |
| `POST` | `/api/v1/command` | per-action | Execute action (`macro.exec`, `audio.set`, `audio.state`, `audio.profiles.list`, `audio.profile.apply`, `audio.profile.save`, `audio.profile.delete`, `media.cmd`, `media.state`, `input.pointer`, `input.keyboard`, `clipboard.read`, `clipboard.write`, `mirror.displays`, `feeds.fetch`, `plugin.invoke`, `page.select`, `trigger.toggle`, `approval.respond`, `note.create`, `state.sync`, `subscribe`, `unsubscribe`) |
| `GET` | `/api/v1/mirror/displays` | `mirror:view` | Enumerate available capture display targets (`{"displays":[...]}`) |
| `GET` | `/api/v1/mirror/frame.jpg` | `mirror:view` | Single JPEG frame (optional `?w=`, `?q=`, `?display=`) |
| `GET` | `/api/v1/mirror/stream` | `mirror:view` | Adaptive MJPEG multipart stream (optional `?w=`, `?fps=`, `?q=`, `?display=`) |
| `POST` | `/api/v1/mirror/webrtc/offer` | `mirror:view` | Pure-Go `pion/webrtc/v4` SDP offer/answer exchange for `"cyberdeck-mirror"` DataChannel streaming |
| `GET` | `/api/v1/pty/ws` | `terminal:pty` + ARMED | Interactive PTY WebSocket |
| `POST` | `/api/v1/files/upload` | `macros:exec` | Sandboxed LAN file drop (strict path & size checks) |
| `GET` | `/api/v1/files` | `hud:view` | List sandboxed drop files |
| `GET` | `/api/v1/files/download/:name` | `hud:view` | Download sandboxed file |
| `GET` | `/api/v1/render/frame.png` | `hud:view` or display token | Pure-Go `800×480` (configurable) `<= 90 KB`, `<= 16`-color PNG (`?w=`, `?h=`, `?theme=`, `?layout=hud\|focus\|agent\|radar`); supports `ETag` / `If-None-Match` (`304 Not Modified`) |
| `GET` | `/api/v1/display` | `hud:view` or display token | TRMNL-compatible JSON (`filename`, `image_url`, `refresh_rate`, `host_state`, `etag`, `full_refresh`, `dirty_rects`, `reset_firmware`, `update_firmware`, plus OTA fields when active; accepts `?w=`, `?h=`, `?theme=`, `?layout=`, `?fw_version=` / `X-TRMNL-Version`) |
| `GET` | `/api/v1/display/firmware/:name` | `hud:view` or display token | Download locally staged TRMNL OTA firmware binary (`?sha256=` optional verification -> `409 Conflict` on mismatch) |

### 6.1 Additive `POST /api/v1/command` Contracts

- `macro.exec`: Requires `macros:exec`. Supports multi-step `MacroDef.Steps` (`macro | media | audio | note | delay`, `<= 16` steps, `<= 5000` ms/step, total delay `<= 10000` ms, nesting depth `<= 4` with cycle rejection).
  - `MacroStep` schema: `{ "kind": "macro|media|audio|note|delay", "target": "...", "args": ["..."], "delayMs": 0 }`.
  - Audio profile step: `kind: "audio"` with `target: "profile", args: ["<profileId>"]` or shorthand `target: "profile:<profileId>"` (invokes `ApplyAudioProfile`).
  - If the target macro or any transitively referenced nested macro has `highRisk: true`, `X-Cyberdeck-Arm-Token` / `armToken` (`ops:admin` ARMED interlock) is enforced before any step runs.
- `audio.profiles.list`: Requires `hud:view`. Returns `{"profiles": [...], "activeProfile": "..."}`.
- `audio.profile.apply`: Requires `audio:write`. Applies `target` (or `params.profileId` / `params.id`); returns `{"profileId", "audioState", "warnings"}`.
- `audio.profile.save`: Requires `audio:write`. Saves explicit profile (`params.profile` or `masterVolume`/`masterMuted`/`apps`) or snapshots live host audio into `target` (`params.id`).
- `audio.profile.delete`: Requires `audio:write`. Deletes profile `target` (`params.id` / `params.profileId`) atomically.
- `input.pointer`: Requires `input:pointer`. Supports `kind: "move" | "click" | "scroll"`, `button: "left" | "right" | "middle"`, clamped `dx`/`dy` (`[-500..500]` move, `[-50..50]` scroll).
- `input.keyboard`: Requires `input:keyboard`. Bounds `text` payloads to `<= 4096` bytes.
- `clipboard.read`: Requires `input:keyboard`. Returns `{"text": "<utf8>", "truncated": bool}` capped at `65536` bytes (`503` if clipboard backend is unavailable). Clipboard contents are never logged.
- `clipboard.write`: Requires `input:keyboard`. Validates non-empty `params.text` `<= 65536` bytes (`400` if invalid/oversized, `503` if unavailable); returns `{"ok": true, "bytes": <n>}`. Clipboard contents are never logged.
- `mirror.displays`: Requires `mirror:view`. Returns `{"displays": [...]}`.
- `feeds.fetch`: Requires `telemetry:read`. Syncs `Deck.ServiceProbes` before probing targets and returning `FeedSnapshot`.
- `page.select`: Requires `ops:admin` (`403` otherwise) and mutates the global `Deck.ActivePageID` on the host. The server (`internal/app/engine_commands.go`) does **not** require or consume `X-Cyberdeck-Arm-Token` for `page.select`; in the modern web client (`web/modern/`), normal page switching is local-only (sending zero `page.select` RPCs), while explicit host sync (`SYNC HOST` button or widget action `kind: "page"` with `params.syncHost: true`) gates sending `page.select` behind local `armToken` state.

### 6.2 Error Envelope, Optimistic Concurrency & Idempotency

- **Error Envelope (`application/json`):** All HTTP error responses return `{"error":"<message>","code":"<MACHINE_CODE>"}` (`BAD_REQUEST`, `UNAUTHORIZED`, `FORBIDDEN`, `NOT_FOUND`, `CONFLICT`, `PRECONDITION_FAILED`, `PAYLOAD_TOO_LARGE`, `UNPROCESSABLE_ENTITY`, `NOT_IMPLEMENTED`, `SERVICE_UNAVAILABLE`, `INTERNAL_ERROR`, plus domain codes `WEBRTC_CAPACITY_REACHED`, `TEMPLATE_OVERWRITE_CONFIRM_REQUIRED`, `FIRMWARE_CHECKSUM_MISMATCH`). Internal `500` details are logged server-side and never returned in responses.
- **Optimistic Concurrency (`ETag` / `If-Match`):** Canonical `GET /api/v1/deck` (unprojected) and `GET /admin/v1/deck` emit a strong `ETag` (`"deck-<16hex>"`). Passing `If-Match` on `PUT /api/v1/deck`, `POST /admin/v1/deck`, `POST /api/v1/deck/templates/apply`, or `POST /api/v1/deck/import/streamdeck` enforces an atomic check-and-save (`412 Precondition Failed` on mismatch); omitting `If-Match` remains backwards-compatible.
- **Idempotency (`Idempotency-Key`):** `POST /api/v1/notes` and `POST /admin/v1/backups/create` accept an optional `Idempotency-Key` header (`<= 128` bytes), claimed atomically under a mutex (`24h` retention, bounded `512` entries):
  - Same key + identical body after success: replays cached response with `Idempotency-Replayed: true`.
  - Same key + different body: `422 Unprocessable Entity` (`IDEMPOTENCY_KEY_REUSED`).
  - Same key while in-flight: `409 Conflict` (`IDEMPOTENCY_IN_FLIGHT`).

### 6.3 WebRTC Screen Mirroring & `"CM"` Binary DataChannel Framing (R1)

- **Signaling Endpoint (`POST /api/v1/mirror/webrtc/offer`, Scope `mirror:view`):**
  - Request body (max `256 KiB`):
    ```json
    { "type": "offer", "sdp": "v=0\r\n...", "display": "", "w": 800, "fps": 8, "q": 65 }
    ```
  - Validation & clamping: `sdp` must be non-empty and valid SDP offer (`type` empty or `"offer"` -> else `400 BAD_REQUEST`); `w` clamped `[1..1920]` (default `800`), `fps` clamped `[1..15]` (default `8`), `q` clamped `[1..95]` (default `65`).
  - Concurrency cap: max `4` active peer connections (`503 WEBRTC_CAPACITY_REACHED` when exhausted).
  - ICE policy: zero external STUN/TURN (`iceServers: []`); UDP4/TCP4 over physical LAN, Tailscale CGNAT interfaces, and loopback (`lo`/`lo0`), excluding virtual container/VM bridges; single-round-trip gathering bounded by `3s`.
  - Response `200 OK`:
    ```json
    {
      "type": "answer",
      "sdp": "v=0\r\n...",
      "sessionId": "<16hex>",
      "transport": "webrtc-datachannel",
      "channel": "cyberdeck-mirror",
      "iceServers": []
    }
    ```
- **`"cyberdeck-mirror"` DataChannel Wire Format:**
  - JPEG frames are chunked into `<= 16384`-byte payloads per SCTP message with a fixed `12`-byte big-endian header:
    - Bytes `[0..1]`: Magic `"CM"` (`0x43, 0x4D`)
    - Bytes `[2..5]`: `frameID` (`uint32`, monotonic per session)
    - Bytes `[6..7]`: `chunkIdx` (`uint16`, `0`-indexed)
    - Bytes `[8..9]`: `chunkCount` (`uint16`)
    - Bytes `[10..11]`: `flags` (`uint16`, reserved `0`)
    - Bytes `[12..]`: Raw JPEG slice
  - Capture errors are signaled as UTF-8 JSON text messages: `{"type":"mirror.error","error":"<reason>"}`.
  - Unsupported or `/legacy/` clients automatically use MJPEG at `/api/v1/mirror/stream` (zero WebRTC calls in legacy bundle).

### 6.4 Curated Starter Deck Templates (R3)

- `GET /api/v1/templates` (`hud:view`) returns `{ "templates": [StarterTemplate...] }` for the 4 bundled templates (`obs-broadcast`, `kubernetes-ops`, `ai-coding-fleet`, `sim-racing-telemetry`).
- `POST /api/v1/deck/templates/apply` (`ops:admin` + ARMED, optional `If-Match`):
  ```json
  { "templateId": "obs-broadcast", "mode": "merge", "confirmOverwrite": false, "backupFirst": false }
  ```
  - `mode: "merge"` (default): Appends template `Pages`, `Macros`, `ServiceProbes`, `Expressions`, `Collections`, and non-duplicate `AudioProfiles` without overwriting existing entries; suffixes colliding page/widget/macro IDs (`-<n>`) and remaps internal references (`WidgetAction`, `MacroStep`, `TriggerStep`, `allowlistedMcpActions`).
  - `mode: "replace"`: Requires `confirmOverwrite: true` (`409 TEMPLATE_OVERWRITE_CONFIRM_REQUIRED` otherwise) and creates an automatic rolling backup before replacing `deck.json`.
  - Response `200 OK`: `{ "deck": <Deck>, "backup": <BackupInfo|null>, "templateId": "...", "mode": "merge|replace" }`.

### 6.5 Named Audio Routing Profiles (R5)

- `AudioRoutingProfile` schema (`Deck.audioProfiles`):
  ```json
  {
    "id": "focus",
    "name": "Focus",
    "clientId": "",
    "masterVolume": 0.35,
    "masterMuted": false,
    "outputDevice": "",
    "apps": [
      { "appId": "", "name": "spotify", "volume": 0.25, "muted": false }
    ],
    "updatedAt": "2026-12-21T00:00:00Z"
  }
  ```
- Seeded presets: `focus` (`0.35`), `call` (`0.70`), `stream` (`0.85`). Master and per-app volumes are validated in `[0.0..1.5]`.
- Applying a profile updates master volume/mute and best-effort matching per-app streams, tracks active profile per client `deviceId`, and broadcasts `audio.profile.applied` (`hud:view`).

### 6.6 Stream Deck HID & Marketplace Pack Import (R6)

- **Hardware (`GET /api/v1/streamdeck/devices`, `POST /api/v1/streamdeck/brightness`):** Pure-Go (`CGO_ENABLED=0`) USB HID discovery/protocol framing for Elgato `VID 0x0FD9` (Original v1/v2, Mini v1/v2, XL v1/v2, MK.2, Plus, Pedal, Neo) without Python/C# ABI shims or CGO.
- **Marketplace Import (`POST /api/v1/deck/import/streamdeck`, `ops:admin` + ARMED):**
  - Accepts `.streamDeckProfile` or `.streamDeckPlugin` zip archives via `multipart/form-data` (`file` field) or raw zip body (`?mode=merge|replace&confirmOverwrite=true`).
  - Hard bounds: `25 MiB` archive, `512` entries, `5 MiB` per entry, `32 MiB` total uncompressed; rejects `..`, `/`, `\`, NUL, drive prefixes, and symlinks; skips `.exe`/`.dll`/`.so`/`.dylib`/`.py`/`.js`/`.sh`/`.bat`/`.ps1` payloads with explicit entries in `report.warnings`.
  - Extracts safe `.png`/`.jpg`/`.svg` icons into `<stateDir>/icons/<packSlug>/` and returns `{ "deck": <Deck>, "report": { "kind", "name", "packSlug", "pagesAdded", "widgetsAdded", "iconsImported", "warnings" } }`.
  - Extracted icons are served at `GET /api/v1/icons/{pack}/{name}` (`hud:view`, `?token=` supported for `<img src>` under TLS Bearer mode).

## 7. Loopback Admin Endpoints (`127.0.0.1`, `X-Cyberdeck-Launch-Secret`)

- `GET /admin/v1/ui` — built-in Loopback Admin HTML console (secret stays in browser memory only)
- `GET /admin/v1/status` — runtime state, listeners, host fingerprint, active clients
- `POST /admin/v1/pairing/open` — open short-lived PIN + QR pairing window
- `GET /admin/v1/pairing/qr.png` — PNG QR code for active pairing window
- `GET /admin/v1/pairing/pending` — pending pairing requests
- `POST /admin/v1/pairing/approve` — approve pending request with explicit scopes
- `POST /admin/v1/pairing/deny` — deny pending request
- `GET /admin/v1/devices` — list paired devices
- `POST /admin/v1/devices/:id/scopes` — update device scopes
- `DELETE /admin/v1/devices/:id` — revoke device immediately & disconnect sessions
- `GET /admin/v1/backups` / `POST /admin/v1/backups/create` (honors `Idempotency-Key`) / `POST /admin/v1/backups/restore`
- `GET /admin/v1/export` / `POST /admin/v1/import`
- `POST /admin/v1/recovery-key/rotate` — rotate & return recovery key once
- `POST /admin/v1/display-token/rotate` / `DELETE /admin/v1/display-token` — rotate or revoke read-only e-ink display token
- `GET /admin/v1/plugins` / `POST /admin/v1/plugins/:id/enable` / `POST /admin/v1/plugins/:id/disable`
- `GET /admin/v1/plugins/keys` / `POST /admin/v1/plugins/keys` / `DELETE /admin/v1/plugins/keys/:keyId` — manage trusted Ed25519 plugin signing keys (`<stateDir>/trusted_plugin_keys.json`, `0600`)
- `GET /admin/v1/templates` / `POST /admin/v1/templates/apply` — list and merge/replace curated starter deck templates
- `GET /admin/v1/streamdeck/devices` / `POST /admin/v1/streamdeck/import` — inspect Stream Deck HID devices and import Marketplace packs
- `GET /admin/v1/firmware` / `POST /admin/v1/firmware/upload` / `POST /admin/v1/firmware/state` / `DELETE /admin/v1/firmware` — manage locally staged TRMNL OTA firmware binaries (`.bin`/`.ota`, `<= 16 MiB`, zero upstream internet fetching)
- `GET /admin/v1/deck` — read active canonical `Deck` configuration (including `serviceProbes`, `audioProfiles`, emits `ETag`)
- `POST /admin/v1/deck` — admin deck update convenience route (honors optional `If-Match`)
- `GET /admin/v1/approvals` — list pending MCP approval prompts

## 8. Plugin Host Protocol (`/plugin/v1`)

Plugins are out-of-process workers speaking local HTTP or WebSocket to `/plugin/v1/*` on the Loopback Admin Listener:
- `POST /plugin/v1/register` — manifest `{ id, name, version, minProtocol, actions, feedbacks, variables, publicKey?, keyId?, signature? }`
  - **Canonical Ed25519 Signing Payload (R4):**
    ```text
    cyberdeck-plugin-manifest-v1\n{"id":"...","name":"...","version":"...","minProtocol":"plugin/v1","actions":[...],"feedbacks":[...],"variables":[...]}
    ```
    (With `nil` slices normalized to `[]`).
  - Accepted public key encodings: raw 32-byte Ed25519 key in standard/raw base64 or 64-char hex, or PEM `PUBLIC KEY` PKIX DER. Signature: 64-byte Ed25519 signature in standard/raw base64 or 128-char hex. `keyId` = first 16 lowercase hex chars of `SHA-256(raw32BytePublicKey)`.
  - **Verification Policy:**
    - **Signed manifest:** Verified against `<stateDir>/trusted_plugin_keys.json` before registration or `PLUGIN_QUEUES` flush. Malformed keys/signatures, `keyId`/`publicKey` mismatches, invalid signatures, or untrusted keys are rejected with `403 Forbidden`. Valid trusted signatures register with `verificationStatus: "verified"`, `verified: true`, `trustedMacrosExec: true`, and `signerKeyId`.
    - **Unsigned manifest:** Allowed to register for compatibility with explicit `verificationStatus: "unverified"`, `verified: false`, `trustedMacrosExec: false` (clearing any previously cached verified metadata on re-registration).
- `POST /plugin/v1/events` — push variable updates or feedback states
- Every invocation from Cyberdeck to a plugin carries:
  ```json
  {
    "context": { "device": "dev-1", "page": "main", "widgetId": "w-42" },
    "action": "do_thing",
    "params": {}
  }
  ```
- Startup messages sent before a plugin finishes connecting are buffered in bounded `PLUGIN_QUEUES` per plugin and flushed in order on registration.
- `--safe` completely bypasses plugin discovery and loading.

## 9. Loopback MCP Server (`/mcp`)

JSON-RPC 2.0 over `POST /mcp` (and metadata probe `GET /mcp` returning `"protocolVersion": "2025-03-26"` and `"transport": "jsonrpc-http"`; no SSE transport on `/mcp`) mounted exclusively on the Loopback Admin Listener, requiring `X-Cyberdeck-Launch-Secret` as its sole credential (no scoped MCP policy tokens are implemented).

Tools (13):
- `cyberdeck_set_tile_status` — update `agent_status` tile (`tileId`, `state`, `progress`, `message`, `badge`, plus optional `agentName`, `model`, `repo`, `branch`, `currentTool`, `tokensUsed`, `tokenLimit`, `costUsd`)
- `cyberdeck_report_step` — append a concise milestone step (`tileId`, `label`, optional `status`: `running | done | error | info`) into the tile's bounded 5-step ring and fire `on_mcp_event`
- `cyberdeck_list_tiles` — list live agent tiles (`includeStale` optional boolean)
- `cyberdeck_clear_tile` — clear a finished tile (`tileId`) and publish `agent.cleared`
- `cyberdeck_send_notification` — push a bounded operator notification toast (`message`, optional `title`, `level`: `info | ok | warn | alert`) via `notify` envelope (`hud:view`)
- `cyberdeck_request_approval` — push Approve/Deny prompt to paired decks with bounded timeout (`timeoutSec`, max 120s), returning `{ id, approved, status, deviceId, reason }`
- `cyberdeck_get_telemetry` — return sanitized host telemetry snapshot (including `diskPercent` alongside legacy `diskPct`, plus `netRxBps`, `netTxBps`, `fanRpm`, `gpuName`, `containers`, `uptimeSec`, `load1`, `topProcs`)
- `cyberdeck_list_pages` — list deck pages & widget summaries
- `cyberdeck_trigger_action` — invoke strictly allowlisted macro/action IDs
- `cyberdeck_set_glyph` — update a `16x16` dot-matrix glyph sprite tile using a built-in preset (`pulse | check | warn | rocket | heart`) or custom frames
- `cyberdeck_set_beacon` — update a build/test traffic-light beacon tile (`idle | running | pass | fail`)
- `cyberdeck_get_budget` — return UTC daily AI agent token and USD cost totals aggregated from SQLite WAL history
- `cyberdeck_set_focus` — control Pomodoro focus timer and meeting/call mode status (`start | pause | reset | call_mode | end_meeting`)

Stdio MCP clients (Claude Code, Codex, Gemini CLI) can attach via `scripts/cyberdeck-mcp-bridge.sh` (or generate a client snippet via `cyberdeck --emit-mcp-config`), which reads `launch.secret` from `$CYBERDECK_CONFIG_DIR/launch.secret` or `~/.config/cyberdeck/launch.secret` without printing secrets.

## 10. E-Ink / TRMNL Display & Local OTA Endpoints

`GET /api/v1/render/frame.png` and `GET /api/v1/display` accept `?w=`, `?h=`, `?theme=eink|light|dark`, and `?layout=hud|focus|agent|radar` (unknown layouts fall back to `hud`):
- `hud` (default): Classic N-Dot clock + CPU/RAM/GPU/DSK/(BAT) segmented meters + Net Rx/Tx readout + Agent & Media footer.
- `focus`: Oversized N-Dot clock + primary Agent tile (`model`, `currentTool`, steps) + pending approval alert count.
- `agent`: Multi-agent tile stack (up to 3 tiles + recent steps) + active approval queue summary.
- `radar`: Full telemetry + temperatures + Fan RPM + Net Rx/Tx + uptime + Service Radar probe statuses (`UP`/`DN` + latency).

All layouts emit a `<= 16`-color paletted PNG `<= 90 KB` (`92160` bytes) with deterministic SHA-256 `ETag` (`"sha256-<16hex>"`), `X-Content-Type-Options: nosniff`, and `Cache-Control: no-store`. Requests to `/api/v1/render/frame.png` with a matching `If-None-Match` header return `304 Not Modified` with an empty body.

`GET /api/v1/display` computes the identical frame metadata so `filename` and `etag` match `/api/v1/render/frame.png`, and emits per-region partial-refresh bounding boxes (`dirty_rects`) plus local TRMNL OTA firmware fields:
```json
{
  "filename": "cyberdeck-<8hex>.png",
  "image_url": "/api/v1/render/frame.png?w=800&h=480&theme=eink&layout=hud",
  "refresh_rate": 30,
  "host_state": "active",
  "etag": "\"sha256-<16hex>\"",
  "full_refresh": false,
  "dirty_rects": [
    { "region": "telemetry", "x": 392, "y": 92, "w": 360, "h": 116 }
  ],
  "reset_firmware": false,
  "update_firmware": false
}
```
- `dirty_rects`: Tight pixel bounding boxes per logical layout region (`header`, `clock`, `telemetry`, `footer`, `agent`, `agent-0`..`agent-2`, `approvals`, `services`) that changed since the previous frame for the same `(w, h, theme, layout)` key. Returns `[{ "region": "full", "x": 0, "y": 0, "w": <w>, "h": <h> }]` on initial render, dimension/palette change, or `full_refresh: true`, and `[]` when pixel contents are unchanged.
- `refresh_rate` adapts to time-of-day, day-of-week, and host power/lock state (e.g. slower refresh overnight or when `host_state` is `locked`/`sleeping`), and `full_refresh` asserts periodically (or on `host_state` transitions) as an anti-ghosting hint for e-paper panels.
- **Local TRMNL OTA Firmware (R7):**
  - Operators stage local `.bin`/`.ota` binaries (`<= 16 MiB`) via `POST /admin/v1/firmware/upload` (multipart `file` or raw binary with `X-Firmware-Filename`, `X-Firmware-Version`, optional `X-Firmware-SHA256`, `X-Firmware-Update`, `X-Firmware-Reset`), toggle flags via `POST /admin/v1/firmware/state`, and clear via `DELETE /admin/v1/firmware`. Cyberdeck never fetches firmware from the internet.
  - When `update_firmware` is enabled and the client's `?fw_version=` query parameter / `X-TRMNL-Version` header differs from the staged version, `GET /api/v1/display` emits `update_firmware: true`, `firmware_url: "/api/v1/display/firmware/<name>"`, `firmware_version`, `firmware_sha256`, and `firmware_size`.
  - `GET /api/v1/display/firmware/:name` serves the exact staged binary (`application/octet-stream`, `X-Content-Type-Options: nosniff`, `X-Firmware-SHA256`, `X-Firmware-Version`) and verifies optional `?sha256=` in constant time (`409 Conflict` `FIRMWARE_CHECKSUM_MISMATCH` on mismatch).

## 11. Satellite Edge Node Federation (`v1.2.0`)

Paired `cyberdeck-satellite` daemons maintain a bidirectional channel over `/api/v1/ws` (with `/api/v1/poll` + `POST /api/v1/command` fallback) and report hardware state/events via:

| Method | Path | Scope / Auth | Description |
| --- | --- | --- | --- |
| `GET` | `/api/v1/satellites` | `hud:view` | List paired edge satellite snapshots and bounded recent events |
| `POST` | `/api/v1/satellites/report` | `hud:view` | Upsert satellite telemetry report (battery, thermals, charge guard, buttons, encoders) |
| `POST` | `/api/v1/satellites/event` | `macros:exec` | Record a hardware button/encoder event (`armToken` stripped before storage/broadcast) |
| `GET` | `/admin/v1/satellites` | `X-Cyberdeck-Launch-Secret` | Loopback Admin view of all federated satellite nodes |
