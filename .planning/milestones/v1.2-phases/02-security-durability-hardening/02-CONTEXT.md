# Phase 2: Security & Durability Hardening - Context

**Gathered:** 2026-12-22
**Status:** Ready for planning

<domain>
## Phase Boundary

Close the remaining v1.2 runtime security and durability gaps verified against live HEAD after commits `57fa1d5`–`21330c9` (`SEC-01`–`SEC-08`).
</domain>

<decisions>
## Implementation Decisions

### Decided autonomously
- [Pairing Backoff] Q: "How to eliminate the hard 30s LAN-wide pairing lockout?" → Selected: "Replace `globalLocked` with per-IP exponential backoff (5s -> 10s -> 20s -> 40s -> max 5m per 5 failures) while keeping `maxTrackedIPFails` eviction" — local to `pairing.go`, protects innocent LAN peers from one noisy client.
- [Share Tokens] Q: "What should `singleUse` default to on `POST /api/v1/share/qr`?" → Selected: "Default `true` for text shares (atomic delete on first valid GET), opt-out via `\"singleUse\": false`; keep file shares multi-read for browser download retries/range requests" — satisfies `SEC-06` without breaking large file downloads.
- [HTTP Deadlines] Q: "Which routes get `http.NewResponseController` deadlines?" → Selected: "Non-streaming routes get 15s read / 30s write; skip WS, SSE, long-poll, MJPEG, PTY, and large multipart upload routes" — prevents stalled writes without cutting off active streams.
- [MQTT TLS] Q: "How should `mqtts://`/`tls://` verify server certificates?" → Selected: "Standard Go `crypto/tls` with `MinVersion: tls.VersionTLS12` and `ServerName: host`, plus optional `ClientConfig.TLSConfig` override; default verifies certs (fail closed)" — preserves LAN-only DNS-rebinding-safe IP pinning while supporting TLS brokers.

### the agent's Discretion
Regression test cases reuse existing package test harnesses.
</decisions>

<code_context>
## Existing Code Insights

### Already Fixed Prior to Phase 2 Execution
- `SEC-01`: `handleWS` calls `liveDeviceContext` on commands and pings; `Hub.UpdateDeviceScopes` updates cached scopes and kills PTY sessions on `terminal:pty` removal.
- `SEC-02`: `cmd/cyberdeck/main.go:248` calls `pluginHost.SetRequireSignedMacrosExec(!*allowUnsignedPlugins)`; `/plugin/v1/events` rejects unregistered (`404`) and disabled (`403`) plugins; `Host.Close()` drains `sync.WaitGroup`.
- `SEC-03`: `SecretEscrow.Rotate` swaps safely and `OpenSecretEscrow`/key loaders fail closed on non-`os.ErrNotExist`; first-boot logs path/mode `0600` without `recovery_key`.
- `SEC-05`: `UpdateDeckWithPrecheck` holds single `deckMu`, `reconcileAfterStateReplace` disarms & disconnects revoked devices, `truncateUTF8` truncates on rune boundaries.
- `SEC-06` (partial): `RedactingHandler` covers JSON-quoted secrets, `private_key`/`pair_pin`/`pin_code`, and `slog.Any`; `onboarding.go` uses safe DOM creation (only `.innerHTML = ""` clears).
- `SEC-07` (partial): SSRF pinning, `io.LimitReader`, `git` `-c core.fsmonitor=false`, strict fail-closed `validateSVG`, checked `RandomHex`, SSE `fmt.Fprintf`, and `metrics.Record`.

### Remaining Items Closed in Phase 2
- `SEC-04`: Remove global LAN-wide pairing lockout in `internal/infra/security/pairing.go` in favor of per-IP exponential backoff.
- `SEC-06`: Add `singleUse` default for QR text shares (`internal/transport/share_qr.go`) and `http.NewResponseController` deadlines on non-streaming routes (`internal/transport/server.go`).
- `SEC-07`: Add `mqtts://` and `tls://` support in `internal/domain/models_ext.go` and `internal/integrations/mqtt/client.go`.
- `SEC-08`: Add regression tests covering the newly closed paths and re-verify full `-race` suite.
</code_context>

<specifics>
## Specific Ideas
No specific requirements — open to standard approaches.
</specifics>

<deferred>
## Deferred Ideas
None — discussion stayed within phase scope.
</deferred>
