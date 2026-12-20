# Cyberdeck Wire, Pairing, Plugin, E-Ink & MCP Protocol Specification (v1)

## 1. Dual-Listener Architecture

| Listener | Default Bind | Auth Requirement | Exposed Surfaces |
| --- | --- | --- | --- |
| **Loopback Admin** | `127.0.0.1:9444` | `X-Cyberdeck-Launch-Secret` (32-byte random hex, file mode `0600`, constant-time compare) | `/admin/v1/*`, `/mcp` |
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
3. If submitted with a valid QR `pairToken` (auto-approve mode) or confirmed on Loopback Admin via `POST /admin/v1/pairing/approve`, the daemon issues:
   - `deviceId`
   - `credential` (opaque revocable token stored hashed on server)
   - `legacySessionToken` (HMAC-SHA256 signed token carrying `deviceId`, `iat`, `exp`, `scopes`, usable via `HttpOnly` cookie `cyberdeck_session` or `Authorization: Bearer <token>` when `--allow-legacy-http` is enabled)
   - `scopes` (effective granted scopes)
   - `hostCertFp` and `hostPubKey` (for TOFU pinning)
4. All subsequent non-pairing requests on `/api/v1/*` without a valid credential or session token return `401 Unauthorized`. Requests lacking the required scope return `403 Forbidden`.

## 4. `LOCKED -> ARMED` Interlock

High-risk operations (`terminal:pty`, `ops:admin`, shell macros) require an interlock token:
1. `POST /api/v1/interlock/arm` with `{ "scope": "terminal:pty" }` returns `{ "armToken": "...", "expiresAt": "..." }` (default TTL 30s).
2. Protected calls include header `X-Cyberdeck-Arm-Token: <armToken>` (or query param `armToken` on WS upgrade).
3. `POST /api/v1/interlock/lock` disarms immediately.

## 5. Three-Tier Transport Protocol

All envelopes use JSON:
```json
{
  "type": "state.delta | telemetry.snapshot | deck.updated | agent.status | agent.cleared | approval.request | approval.resolved | feedback.update | notify | note.added | plugin.event | ping | pong | error | cmd.ack | pty.data | pty.resize",
  "id": "optional-correlation-id",
  "ts": 1766185200000,
  "payload": {}
}
```

- `state.sync` (via `POST /api/v1/command`) returns `{ "agentTiles", "approvals", "hostState", "window", "notes", "feedbacks", "vars" }`.

- **WebSocket:** `GET /api/v1/ws` (powered by `github.com/coder/websocket`). Server sends ping every `ping_interval` (default `15s`); idle read deadline is strictly `ping_interval + pong_timeout` (`15s + 10s = 25s`).
- **SSE Fallback:** `GET /api/v1/events` (`text/event-stream`) emitting `event: cyberdeck` frames. Commands submitted via `POST /api/v1/command`.
- **XHR Polling Fallback:** `GET /api/v1/poll?since=<seq>&timeout=<ms>` returning `{ "seq": 42, "events": [...] }`.

## 6. Key Public API Endpoints

| Method | Path | Scope | Description |
| --- | --- | --- | --- |
| `GET` | `/healthz` | none | Minimal liveness probe (`{"status":"ok"}`) |
| `GET` | `/api/v1/pair/info` | none | Public host ID, TLS fingerprint, legacy HTTP flag (no secrets) |
| `POST` | `/api/v1/pair/request` | none | Submit PIN or QR token to request pairing |
| `GET` | `/api/v1/capabilities` | `hud:view` | Real OS provider capabilities + host lock state |
| `GET` | `/api/v1/deck` | `hud:view` | Active deck, pages, sticky widgets, expressions, triggers, collections, `serviceProbes`; returns `ETag` when unprojected; optional `?profile=default\|phone\|tablet\|desktop` returns a non-mutating projected view |
| `PUT` | `/api/v1/deck` | `ops:admin` + ARMED | Validate & atomically persist updated canonical deck config; honors optional `If-Match` (`412 PRECONDITION_FAILED` on concurrent modification) |
| `GET` | `/api/v1/approvals` | `hud:view` | List active and recent MCP approval prompts |
| `GET` | `/api/v1/telemetry` | `telemetry:read` | Latest cached telemetry snapshot (including `cpuCores`, `topProcs`, `netRxBps`, `netTxBps`, `fanRpm`, `gpuName`, `containers`) |
| `GET` | `/api/v1/telemetry/history` | `telemetry:read` | Bounded history series from ring buffer / SQLite WAL |
| `POST` | `/api/v1/command` | per-action | Execute action (`macro.exec`, `audio.set`, `media.cmd`, `input.pointer`, `input.keyboard`, `clipboard.read`, `clipboard.write`, `mirror.displays`, `feeds.fetch`, `page.select`, `trigger.toggle`, `approval.respond`, `note.create`, `state.sync`, `subscribe`, `unsubscribe`) |
| `GET` | `/api/v1/mirror/displays` | `mirror:view` | Enumerate available capture display targets (`{"displays":[...]}`) |
| `GET` | `/api/v1/mirror/frame.jpg` | `mirror:view` | Single JPEG frame (optional `?w=`, `?q=`, `?display=`) |
| `GET` | `/api/v1/mirror/stream` | `mirror:view` | Adaptive MJPEG multipart stream (optional `?w=`, `?fps=`, `?q=`, `?display=`) |
| `POST` | `/api/v1/mirror/webrtc/offer` | `mirror:view` | WebRTC SDP offer exchange (when enabled) |
| `GET` | `/api/v1/pty/ws` | `terminal:pty` + ARMED | Interactive PTY WebSocket |
| `POST` | `/api/v1/files/upload` | `macros:exec` | Sandboxed LAN file drop (strict path & size checks) |
| `GET` | `/api/v1/files` | `hud:view` | List sandboxed drop files |
| `GET` | `/api/v1/files/download/:name` | `hud:view` | Download sandboxed file |
| `GET` | `/api/v1/render/frame.png` | `hud:view` or display token | Pure-Go `800×480` (configurable) `<= 90 KB`, `<= 16`-color PNG (`?w=`, `?h=`, `?theme=`, `?layout=hud\|focus\|agent\|radar`); supports `ETag` / `If-None-Match` (`304 Not Modified`) |
| `GET` | `/api/v1/display` | `hud:view` or display token | TRMNL-compatible JSON (`filename`, `image_url`, `refresh_rate`, `host_state`, `etag`, `full_refresh`; accepts `?w=`, `?h=`, `?theme=`, `?layout=`) |

### 6.1 Additive `POST /api/v1/command` Contracts

- `macro.exec`: Requires `macros:exec`. Supports multi-step `MacroDef.Steps` (`macro | media | audio | note | delay`, `<= 16` steps, `<= 5000` ms/step, total delay `<= 10000` ms, nesting depth `<= 4` with cycle rejection). If the target macro or any transitively referenced nested macro has `highRisk: true`, `X-Cyberdeck-Arm-Token` / `armToken` (`ops:admin` ARMED interlock) is enforced before any step runs.
- `input.pointer`: Requires `input:pointer`. Supports `kind: "move" | "click" | "scroll"`, `button: "left" | "right" | "middle"`, clamped `dx`/`dy` (`[-500..500]` move, `[-50..50]` scroll).
- `input.keyboard`: Requires `input:keyboard`. Bounds `text` payloads to `<= 4096` bytes.
- `clipboard.read`: Requires `input:keyboard`. Returns `{"text": "<utf8>", "truncated": bool}` capped at `65536` bytes (`503` if clipboard backend is unavailable). Clipboard contents are never logged.
- `clipboard.write`: Requires `input:keyboard`. Validates non-empty `params.text` `<= 65536` bytes (`400` if invalid/oversized, `503` if unavailable); returns `{"ok": true, "bytes": <n>}`. Clipboard contents are never logged.
- `mirror.displays`: Requires `mirror:view`. Returns `{"displays": [...]}`.
- `feeds.fetch`: Requires `telemetry:read`. Syncs `Deck.ServiceProbes` before probing targets and returning `FeedSnapshot`.

### 6.2 Error Envelope, Optimistic Concurrency & Idempotency

- **Error Envelope (`application/json`):** All HTTP error responses return `{"error":"<message>","code":"<MACHINE_CODE>"}` (`BAD_REQUEST`, `UNAUTHORIZED`, `FORBIDDEN`, `NOT_FOUND`, `CONFLICT`, `PRECONDITION_FAILED`, `PAYLOAD_TOO_LARGE`, `UNPROCESSABLE_ENTITY`, `NOT_IMPLEMENTED`, `SERVICE_UNAVAILABLE`, `INTERNAL_ERROR`). Internal `500` details are logged server-side and never returned in responses.
- **Optimistic Concurrency (`ETag` / `If-Match`):** Canonical `GET /api/v1/deck` (unprojected) and `GET /admin/v1/deck` emit a strong `ETag` (`"deck-<16hex>"`). Passing `If-Match` on `PUT /api/v1/deck` or `POST /admin/v1/deck` enforces an atomic check-and-save (`412 Precondition Failed` on mismatch); omitting `If-Match` remains backwards-compatible.
- **Idempotency (`Idempotency-Key`):** `POST /api/v1/notes` and `POST /admin/v1/backups/create` accept an optional `Idempotency-Key` header (`<= 128` bytes), claimed atomically under a mutex (`24h` retention, bounded `512` entries):
  - Same key + identical body after success: replays cached response with `Idempotency-Replayed: true`.
  - Same key + different body: `422 Unprocessable Entity` (`IDEMPOTENCY_KEY_REUSED`).
  - Same key while in-flight: `409 Conflict` (`IDEMPOTENCY_IN_FLIGHT`).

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
- `GET /admin/v1/deck` — read active canonical `Deck` configuration (including `serviceProbes`, emits `ETag`)
- `POST /admin/v1/deck` — admin deck update convenience route (honors optional `If-Match`)
- `GET /admin/v1/approvals` — list pending MCP approval prompts

## 8. Plugin Host Protocol (`/plugin/v1`)

Plugins are out-of-process workers speaking local HTTP or WebSocket to `/plugin/v1/*`:
- `POST /plugin/v1/register` — manifest `{ id, name, version, actions, feedbacks, variables, minProtocol }`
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

JSON-RPC 2.0 over `POST /mcp` (and metadata probe `GET /mcp`) mounted exclusively on the Loopback Admin Listener, requiring `X-Cyberdeck-Launch-Secret`.

Tools:
- `cyberdeck_set_tile_status` — update `agent_status` tile (`tileId`, `state`, `progress`, `message`, `badge`, plus optional `agentName`, `model`, `repo`, `branch`, `currentTool`, `tokensUsed`, `tokenLimit`, `costUsd`)
- `cyberdeck_report_step` — append a concise milestone step (`tileId`, `label`, optional `status`: `running | done | error | info`) into the tile's bounded 5-step ring and fire `on_mcp_event`
- `cyberdeck_list_tiles` — list live agent tiles (`includeStale` optional boolean)
- `cyberdeck_clear_tile` — clear a finished tile (`tileId`) and publish `agent.cleared`
- `cyberdeck_send_notification` — push a bounded operator notification toast (`message`, optional `title`, `level`: `info | ok | warn | alert`) via `notify` envelope (`hud:view`)
- `cyberdeck_request_approval` — push Approve/Deny prompt to paired decks with bounded timeout (`timeoutSec`, max 120s), returning `{ approved, deviceId, reason }`
- `cyberdeck_get_telemetry` — return sanitized host telemetry snapshot (including `diskPercent` alongside legacy `diskPct`, plus `netRxBps`, `netTxBps`, `fanRpm`, `gpuName`, `containers`, `uptimeSec`, `load1`, `topProcs`)
- `cyberdeck_list_pages` — list deck pages & widget summaries
- `cyberdeck_trigger_action` — invoke strictly allowlisted macro/action IDs

Stdio MCP clients (Claude Code, Codex, Gemini CLI) can attach via `scripts/cyberdeck-mcp-bridge.sh` (or generate a client snippet via `cyberdeck --emit-mcp-config`), which reads `launch.secret` from `$CYBERDECK_CONFIG_DIR/launch.secret` or `~/.config/cyberdeck/launch.secret` without printing secrets.

## 10. E-Ink / TRMNL Display Endpoint

`GET /api/v1/render/frame.png` and `GET /api/v1/display` accept `?w=`, `?h=`, `?theme=eink|light|dark`, and `?layout=hud|focus|agent|radar` (unknown layouts fall back to `hud`):
- `hud` (default): Classic N-Dot clock + CPU/RAM/GPU/DSK/(BAT) segmented meters + Net Rx/Tx readout + Agent & Media footer.
- `focus`: Oversized N-Dot clock + primary Agent tile (`model`, `currentTool`, steps) + pending approval alert count.
- `agent`: Multi-agent tile stack (up to 3 tiles + recent steps) + active approval queue summary.
- `radar`: Full telemetry + temperatures + Fan RPM + Net Rx/Tx + uptime + Service Radar probe statuses (`UP`/`DN` + latency).

All layouts emit a `<= 16`-color paletted PNG `<= 90 KB` (`92160` bytes) with deterministic SHA-256 `ETag` (`"sha256-<16hex>"`), `X-Content-Type-Options: nosniff`, and `Cache-Control: no-store`. Requests to `/api/v1/render/frame.png` with a matching `If-None-Match` header return `304 Not Modified` with an empty body.

`GET /api/v1/display` computes the identical frame metadata so `filename` and `etag` match `/api/v1/render/frame.png`:
```json
{
  "filename": "cyberdeck-<8hex>.png",
  "image_url": "/api/v1/render/frame.png?w=800&h=480&theme=eink&layout=hud",
  "refresh_rate": 30,
  "host_state": "active",
  "etag": "\"sha256-<16hex>\"",
  "full_refresh": false,
  "reset_firmware": false,
  "update_firmware": false
}
```
`refresh_rate` adapts to time-of-day, day-of-week, and host power/lock state (e.g. slower refresh overnight or when `host_state` is `locked`/`sleeping`), and `full_refresh` asserts periodically (or on `host_state` transitions) as an anti-ghosting hint for e-paper panels.
