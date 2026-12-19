# Cyberdeck Protocol Specification (v1)

This document is the authoritative definition of the Cyberdeck v1 wire contract.
All host and satellite implementations must conform strictly to this specification.

---

## 1. Trust Architecture & Listener Boundaries

Cyberdeck operates two distinct network listeners with mutually exclusive roles.

```
                      +---------------------------------------+
                      |          Cyberdeck Host Core          |
                      +-------------------+-------------------+
                                          |
                  [Public Listener]     |       [Loopback Listener]
               (TLS, 0.0.0.0 or LAN)    |       (127.0.0.1 / Unix Socket)
                        |                 |                   |
                        v                 |                   v
             +---------------------+     |        +--------------------+
             | Scope-Gated Surface |     |        | Privileged Surface |
             | - SSE / Delta SSE   |     |        | - Pairing Handshake|
             | - State Snapshots   |     |        | - State Mutation   |
             | - Heartbeat/Pings   |     |        | - Plugin IPC       |
             | - Read Manifest     |     |        | - ADB Isolation    |
             +---------------------+     |        +--------------------+
```

### 1.1 Public Listener
- **Role**: Scope-gated distribution of state, event streams, manifests, and interactive actions.
- **Access Control**: Bearer token with verified client identity (Ed25519 TOFU). Unpaired traffic is ALWAYS dropped with `401`, except `/api/v1/health` and `/api/v1/pairing/exchange` while a host-initiated pairing window is open. Paired clients may execute scope-gated interactive actions on this listener; requests missing the required scope return `403` with body `{"error": "scope_denied", "reason": "missing_required_scope"}`.
- **Mutation Boundary**: Host-admin routes (`/api/v1/pairing/start`, `/api/v1/devices/*`, `/api/v1/backup/*`, `/api/v1/plugins`, `/plugin/v1`, `/mcp/v1`) are mounted exclusively on the Loopback Admin Listener and return `404 Not Found` (or `403 Forbidden` where explicitly gated, per ADR 0002) if targeted on the Public Listener. Scope-gated interactive actions (`/api/v1/actions`) are allowed only for paired clients holding the required scope.
- **ADB Reverse**: On ALL OSes, Android `adb reverse tcp:<public_port> tcp:<public_port>` (e.g. `adb reverse tcp:8443 tcp:8443`) maps to the PUBLIC listener only — never port 5037, never the loopback admin port; ADB-reverse clients are subject to the same pairing + scope gating, unpaired traffic dropped.
- **Session Tokens**: Opaque HMAC-SHA256 signed `cd_tok_<payload>.<sig>` tokens (default 15 min lifetime) bound to pinned device identity; unsigned or tampered tokens are rejected.

### 1.2 Privileged Loopback Listener
- **Role**: State mutation, device pairing, plugin IPC (`/plugin/v1`), and operator management.
- **Binding**: Strictly bound to `127.0.0.1` (or local Unix domain socket on POSIX systems).
- **Authentication**: Authenticated via the `X-Cyberdeck-Launch-Secret` HTTP header.
- **Launch Secret Lifecycle**:
  - 256-bit CSPRNG entropy, base64url-encoded.
  - Generated on host startup and written with `0600` permissions to the runtime state directory.
  - Printed to stderr once on launch.
  - Never transmitted over the public listener or logged in plain text.
- **LOCKED -> ARMED interlock**: Pairing must complete and device must be verified before any privilege escalation; operators cannot bypass this flow.

| Method | Path | Purpose |
| --- | --- | --- |
| `POST` | `/api/v1/pairing/start` | Begin a pairing session; returns the pairing PIN and its expiry. |
| `GET` | `/api/v1/pairing/status` | Poll whether the pending pairing has completed. |
| `GET` | `/api/v1/devices` | List paired devices. |
| `POST` | `/api/v1/devices/scope` | Update the granted capability scopes of a device. |
| `POST` | `/api/v1/devices/revoke` | Revoke a paired device. |
| `POST` | `/api/v1/backup/export` | Export a backup archive of the runtime state. |
| `GET` | `/api/v1/backup/list` | List available backups. |
| `POST` | `/api/v1/backup/restore` | Restore the runtime state from a backup. |
| `POST` | `/api/v1/backup/import` | Import a backup archive into the runtime state. |
| `GET` | `/api/v1/recovery-key/status` | Report recovery-key escrow status (`escrowed` plus `key_size`). |

---

## 2. Capability Manifest

The capability manifest describes available host providers, platform capabilities, client tiers, and permission scopes.

### 2.1 JSON Schema
```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "CyberdeckCapabilityManifest",
  "type": "object",
  "required": ["version", "host", "providers", "scopes", "client_tiers"],
  "properties": {
    "version": { "type": "string", "const": "1.0.0" },
    "host": {
      "type": "object",
      "required": ["os", "arch", "hostname", "uptime_seconds", "cgo"],
      "properties": {
        "os": { "type": "string", "enum": ["linux", "windows", "darwin"] },
        "arch": { "type": "string", "enum": ["amd64", "arm64"] },
        "hostname": { "type": "string" },
        "uptime_seconds": { "type": "integer", "minimum": 0 },
        "cgo": { "type": "boolean", "const": false }
      }
    },
    "providers": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["name", "available", "tier", "refresh_rate_hz"],
        "properties": {
          "name": { "type": "string" },
          "available": { "type": "boolean" },
          "reason": { "type": "string" },
          "tier": { "type": "string", "enum": ["native", "fallback", "emulated"] },
          "refresh_rate_hz": { "type": "number", "minimum": 0 }
        }
      }
    },
    "scopes": {
      "type": "array",
      "items": { "type": "string" }
    },
    "client_tiers": {
      "type": "object",
      "required": ["modern", "legacy", "eink"],
      "properties": {
        "modern": { "type": "array", "items": { "type": "string" } },
        "legacy": { "type": "array", "items": { "type": "string" } },
        "eink": { "type": "array", "items": { "type": "string" } }
      }
    }
  }
}
```

### 2.2 Go Type Definition
```go
type CapabilityManifest struct {
    Version     string              `json:"version"`
    Host        HostMetadata        `json:"host"`
    Providers   []ProviderStatus    `json:"providers"`
    Scopes      []Scope             `json:"scopes"`
    ClientTiers map[string][]string `json:"client_tiers"`
}

type HostMetadata struct {
    OS            string `json:"os"`
    Arch          string `json:"arch"`
    Hostname      string `json:"hostname"`
    UptimeSeconds int64  `json:"uptime_seconds"`
    CGO           bool   `json:"cgo"`
}

type ProviderStatus struct {
    Name          string  `json:"name"`
    Available     bool    `json:"available"`
    Reason        string  `json:"reason,omitempty"`
    Tier          string  `json:"tier"`
    RefreshRateHz float64 `json:"refresh_rate_hz"`
}
```

---

## 3. Pairing Handshake (TOFU + Ed25519)

Pairing establishes a Trust-On-First-Use (TOFU) bond between an untrusted client and the host.

### 3.1 Pairing Flow
1. **Host Pairing Activation**: Operator initiates pairing on loopback listener. Host generates a single-use 6-digit numeric PIN (valid 180s) and starts the pairing endpoint.
2. **QR Code Presentation**: Operator scans a QR code displayed by the host or client.
   ```
   cyberdeck://pair?endpoint=https%3A%2F%2F192.168.1.50%3A8443&host_id=cd_9f81a4b2&fingerprint=e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
   ```
3. **Identity Generation**: Client generates an Ed25519 keypair and constructs a Device ID: `hex(sha256(pubkey)[:16])`.
4. **Exchange Request**: Client posts to `/api/v1/pairing/exchange` (over loopback, or pre-authenticated pairing session):
   ```json
   {
     "device_id": "a4f2910d8e41bb02",
     "device_name": "Pixel 7 Deck",
     "pubkey": "base64url(ed25519_pubkey)",
     "pin": "849201",
     "requested_scopes": ["hud:view", "telemetry:read"]
   }
   ```
5. **Host Verification**:
   - Host checks PIN match and expiry.
   - Host pins the client public key into `pairing.json` (`0600` permissions):
     ```json
     {
       "device_id": "a4f2910d8e41bb02",
       "pubkey": "base64url(ed25519_pubkey)",
       "granted_scopes": ["hud:view", "telemetry:read"],
       "pinned_at": "2026-03-29T10:00:00Z"
     }
     ```
   - Default non-owner scopes: `hud:view` + `telemetry:read`
6. **Session Token Issuance**: Host signs a session token:
   ```json
   {
     "device_id": "a4f2910d8e41bb02",
     "session_token": "cd_tok_e9102abf9842a...",
     "expires_at": 1774782000,
     "granted_scopes": ["hud:view", "telemetry:read"]
   }
   ```

---

## 4. Real-time Transport Envelopes

Cyberdeck supports three client tiers:
1. **Tier 1 `modern` (`/app/`)**: WebSocket, SSE, long-poll XHR, drag-drop editor, WebRTC mirror, PTY terminal.
2. **Tier 2 `legacy` (`/legacy/`)**: progressive WebSocket -> SSE -> XHR long-poll, MJPEG mirror, capped sparklines, NO drag-drop editor.
3. **Tier 3 `eink`**: `GET /api/render/frame.png` (<=90 KB, <=16 high-contrast colors) + `GET /api/display` (refresh_rate schedule + host lock/sleep dimming state).

### 4.1 Delta Event Envelope
```json
{
  "seq": 10492,
  "timestamp": 1774780800125,
  "type": "state_delta",
  "page_id": "ops_primary",
  "deltas": [
    {
      "widget_id": "cpu_gauge_1",
      "path": "feedback.color",
      "value": "#ff4444"
    },
    {
      "widget_id": "cpu_gauge_1",
      "path": "local_vars.cpu_usage",
      "value": 84.2
    }
  ]
}
```

### 4.2 Heartbeat & Keepalive Protocol
- `ping_interval`: 5000 ms.
- `pong_timeout`: 3000 ms.
- **WebSocket idle read deadline**: `ping_interval + pong_timeout` = 8000 ms.
- Host sends periodic ping:
  ```json
  { "type": "ping", "timestamp": 1774780805000 }
  ```
- Client must respond immediately:
  ```json
  { "type": "pong", "timestamp": 1774780805012 }
  ```
- Missing two consecutive pong responses triggers connection teardown and cleanup.

---

## 5. Multi-Span Widget Schema

Pages are structured as a 2D coordinate grid with flexible N x M widget spans.

```json
{
  "id": "cpu_gauge_1",
  "title": "Host CPU Core 0",
  "coord": { "col": 0, "row": 0 },
  "span": { "cols": 2, "rows": 1 },
  "sticky": false,
  "widget_type": "gauge",
  "local_vars": {
    "cpu_usage": 0.0,
    "warning_threshold": 80.0
  },
  "feedback_bindings": [
    {
      "mode": "advanced",
      "target_property": "color",
      "expression": "cpu_usage > warning_threshold ? '#ff3333' : '#33ff33'",
      "style": { "text_align": "center", "font_size": "12px" }
    },
    {
      "target_property": "label",
      "expression": "'CPU: ' + round(cpu_usage) + '%'"
    }
  ],
  "actions": [
    {
      "type": "on_press",
      "action": "ops.focus",
      "params": { "panel": "cpu" }
    }
  ],
  "triggers": [
    {
      "event": "on_press",
      "action": "ops.show_details",
      "params": { "focus_panel": "process_tree" }
    }
  ]
}
```

---

## 6. Plugin IPC Specification (`/plugin/v1`)

Plugins communicate with the host via a strict JSON-RPC 2.0-style protocol over loopback sockets.

### 6.1 Context Authorization Envelope
Every message to and from a plugin must declare its target execution context:
```json
{
  "ipc_version": "1.0",
  "context": {
    "device_id": "host_local",
    "page_id": "ops_primary",
    "widget_id": "deploy_trigger"
  },
  "msg_type": "rpc_request",
  "id": "req_849201",
  "method": "tile.setStatus",
  "params": {
    "status": "in_progress",
    "badge_text": "DEPLOYING"
  }
}
```

### 6.2 Closed Method Surface
- `telemetry.query`: Read bounded telemetry channels.
- `tile.setStatus`: Update widget visual status indicator.
- `request.approval`: Prompt operator for interactive approval.
- `action.trigger`: Trigger a registered widget or macro action.
- `state.snapshot`: Fetch the current scoped state of the widget.

Unknown methods result in an immediate protocol error and increment the client's violation penalty counter.

---

## 7. Ambient E-Ink Display Contract

Low-power E-Ink displays and digital photo frames operate via static frame buffer polling.

### 7.1 Geometry and Color Palette
- Target Dimensions: 800x480, 1024x758, or custom display-reported geometry.
- Pixel Format: 1-bit monochrome (Black/White) or 4-bit 16-level grayscale.
- Output Format: Raw PNG via `GET /api/render/frame.png?page=<page_id>&palette=1bit&orientation=landscape`.

### 7.2 Display Schedule Definition
Endpoints at `/api/display/schedule`:
```json
{
  "display_id": "eink_desk_01",
  "schedules": [
    {
      "cron": "0 8 * * 1-5",
      "page_id": "morning_brief",
      "sleep_after_render_seconds": 3600,
      "lock_duration_seconds": 7200
    },
    {
      "cron": "0 18 * * *",
      "page_id": "night_status",
      "sleep_after_render_seconds": 7200,
      "lock_duration_seconds": 10800
    }
  ]
}
```

### 7.3 Display Lock/Sleep Schema
- POST `/api/display/lock/{display_id}`: Locks display to current frame (no further updates until unlock).
- POST `/api/display/sleep/{display_id}`: Puts display into low-power sleep mode; wakes on next schedule or lock release.
- Response: `{"status": "locked"}` or `{"status": "sleeping"}` or `{"status": "unlocked"}`.

---

## 8. Model Context Protocol (MCP) Tool Schemas

Cyberdeck exposes tools to LLM orchestrators over MCP using strictly bounded schemas.

### 8.1 Tool Definitions

#### `cyberdeck_set_tile_status`
```json
{
  "name": "cyberdeck_set_tile_status",
  "description": "Sets the status and badge text for a specific widget tile on a Cyberdeck page.",
  "inputSchema": {
    "type": "object",
    "required": ["page_id", "widget_id", "status"],
    "properties": {
      "page_id": { "type": "string" },
      "widget_id": { "type": "string" },
      "status": { "type": "string", "enum": ["idle", "ok", "warning", "error", "pending"] },
      "badge_text": { "type": "string", "maxLength": 16 }
    }
  }
}
```

#### `cyberdeck_request_approval`
```json
{
  "name": "cyberdeck_request_approval",
  "description": "Pushes an interactive approval prompt to the operator Cyberdeck screen.",
  "inputSchema": {
    "type": "object",
    "required": ["prompt", "actions"],
    "properties": {
      "prompt": { "type": "string", "maxLength": 140 },
      "actions": {
        "type": "array",
        "items": { "type": "string" },
        "minItems": 1,
        "maxItems": 4
      },
      "timeout_seconds": { "type": "integer", "default": 60 }
    }
  }
}
```

#### `cyberdeck_get_telemetry`
```json
{
  "name": "cyberdeck_get_telemetry",
  "description": "Retrieves instantaneous telemetry snapshot for allowed channels.",
  "inputSchema": {
    "type": "object",
    "required": ["channels"],
    "properties": {
      "channels": {
        "type": "array",
        "items": { "type": "string", "enum": ["cpu", "memory", "network", "disk", "audio"] }
      }
    }
  }
}
```

#### `cyberdeck_list_pages`
```json
{
  "name": "cyberdeck_list_pages",
  "description": "Lists all configured pages and their widget layouts.",
  "inputSchema": {
    "properties": {}
  }
}
```

#### `cyberdeck_trigger_action`
```json
{
  "name": "cyberdeck_trigger_action",
  "description": "Fires a defined action trigger on a page widget.",
  "inputSchema": {
    "type": "object",
    "required": ["page_id", "widget_id", "action"],
    "properties": {
      "page_id": { "type": "string" },
      "widget_id": { "type": "string" },
      "action": { "type": "string" },
      "params": { "type": "object" }
    }
  }
}
```

---

## 9. Capability Scopes

The authority for valid scope strings resides in `internal/domain/models.go`.

### 9.1 Canonical Scopes
| Scope | Area | Description |
|-------|------|-------------|
| `hud:view` | hud | Read-only HUD state |
| `telemetry:read` | telemetry | Read-only telemetry channels |
| `macros:exec` | macros | Execute saved macros |
| `audio:write` | audio | Modify audio session volume/mute |
| `input:pointer` | input | Synthesize mouse movements/clicks |
| `input:keyboard` | input | Synthesize keyboard input |
| `mirror:view` | mirror | View mirror/camera feeds (read-only) |
| `terminal:pty` | terminal | Open PTY sessions |
| `ops:admin` | ops | Administrative operations, device management |

### 9.2 Default Non-Owner Scopes
On first pairing, non-owner clients receive:
- `hud:view`
- `telemetry:read`

---

## 10. Client Tiers

### 10.1 Tier Definitions
| Tier | Path | Capabilities |
|------|------|--------------|
| modern | `/app/` | `websocket, sse, longpoll, drag_drop, webrtc, pty, media` |
| legacy | `/legacy/` | `websocket, sse, longpoll, mjpeg, capped_sparklines` |
| eink | `/api/render/frame.png`, `/api/display` | `png_frame, display_schedule` |

### 10.2 Tier Promotion
Client tier is set during pairing and may be promoted via loopback listener by the operator. Automatic tier detection by browser sniffing is disabled by design.