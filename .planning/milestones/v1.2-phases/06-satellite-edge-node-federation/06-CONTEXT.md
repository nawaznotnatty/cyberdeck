# Phase 6: Satellite Edge Node Federation - Context

**Gathered:** 2026-12-23
**Status:** Ready for planning

<domain>
## Phase Boundary

Deliver bidirectional Satellite Edge Node Federation (`FED-01`–`FED-04`): paired `cmd/cyberdeck-satellite` ARM/SBC nodes advertise local GPIO buttons, rotary encoders, sysfs battery/thermal telemetry, and DNS sinkhole state to the desktop host over TOFU-pinned `coder/websocket` (with HTTP poll fallback), subscribe to scoped host envelopes (`hud:view`, `telemetry:read`), trigger authorized host macros (enforcing single-use `ARMED` interlocks for high-risk actions), and display connected node health and recent hardware events in both `/app/` and `/legacy/`.
</domain>

<decisions>
## Implementation Decisions

### Decided autonomously
- [Wire Contract] Q: "How should satellites report telemetry and emit hardware events?" → Selected: "Reuse existing paired `/api/v1/ws` envelopes (`satellite.report` under `hud:view`, `satellite.event` under `macros:exec`) plus equivalent HTTP fallback endpoints (`POST /api/v1/satellites/report`, `POST /api/v1/satellites/event`) and read endpoints (`GET /api/v1/satellites`, `GET /admin/v1/satellites`)" — zero new sockets or auth mechanisms, preserves `ADR 0002` dual-listener isolation.
- [High-Risk Interlock] Q: "How should satellite hardware button/encoder events enforce `ARMED` interlocks?" → Selected: "Route `macroId` from `satellite.event` straight into the authoritative host `OnCommand` `macro.exec` path with the event's `armToken`" — guarantees transitive `HighRisk` and single-use `ARMED` enforcement identically to web clients.
- [Revocation / Downgrade] Q: "How quickly should satellites disconnect on scope downgrade?" → Selected: "Update `Hub.UpdateDeviceScopes` to immediately disconnect active sessions if `hud:view` or `telemetry:read` is removed (in addition to `terminal:pty` on PTY sessions), and mark disconnected nodes offline in `SatelliteRegistry`" — honors `FED-02`.
- [Dual-Tier UI] Q: "How should `/app/` and `/legacy/` display satellite nodes?" → Selected: "Compact industrial-monochrome `SATELLITES` status strip in `/app/` (below topbar, hidden when zero nodes registered) and strict ES5 `SATELLITES` card in `/legacy/` (zero CSS Grid/`aspect-ratio`/`backdrop-filter`)" — preserves `AGENTS.md` Rules 7 & 9.

### the agent's Discretion
`RecentEvents` per satellite node is bounded to 12 entries; max tracked nodes is bounded to 64.
</decisions>

<code_context>
## Existing Code Insights

### Reusable Assets
- `internal/satellite/client.go`: TOFU-pinned `coder/websocket` client with `streamPoll` fallback and 25s idle keepalive deadline.
- `cmd/cyberdeck-satellite/main.go`: `ReadSysfsStats`, `DNSSinkhole`, `watchHWKeys`, non-root Unix check.
- `internal/transport/hub.go`: `Publish`, `DisconnectDevice`, `UpdateDeviceScopes`.
</code_context>

<specifics>
## Specific Ideas
No specific requirements — open to standard approaches.
</specifics>

<deferred>
## Deferred Ideas
None — discussion stayed within phase scope.
</deferred>
