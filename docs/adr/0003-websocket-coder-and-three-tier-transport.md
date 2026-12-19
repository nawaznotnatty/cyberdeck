# ADR 0003: `coder/websocket` & Three-Tier Transport Negotiation

- **Status:** Accepted
- **Date:** 2026-12-20

## Context
Cyberdeck supports clients ranging from modern desktop browsers to Android 4.4 (`Chromium 30`) and iOS 9–12 Safari, where WebSocket behavior varies behind proxies, battery-saving radios, and legacy TLS stacks.

## Decision
1. Use `github.com/coder/websocket` exclusively; `gorilla/websocket` is banned across the repository.
2. Configure keepalive idle read deadlines strictly to `ping_interval + pong_timeout` (never `pong_timeout` alone) to prevent premature disconnects on slow or throttled links.
3. Provide a unified `ClientSession` hub feeding three adapters on the Public Listener:
   - Primary: WebSocket (`/api/v1/ws`) for full-duplex low-latency commands, deltas, touchpad, and PTY streams.
   - Fallback 1: Server-Sent Events (`/api/v1/events`) + REST POST commands (`/api/v1/command`).
   - Fallback 2: XHR long/interval polling (`/api/v1/poll`) for legacy WebViews that lack stable SSE or WebSocket support.
4. The framework-free TypeScript runtime automatically negotiates `WebSocket -> SSE -> XHR` with jittered exponential backoff.

## Consequences
- Clean context-aware cancellation, race-free concurrent writes, and resilient connectivity down to 2013-era tablets.
