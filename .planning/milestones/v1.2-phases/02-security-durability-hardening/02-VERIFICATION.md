---
phase: 02-security-durability-hardening
verified: 2026-12-23T02:15:30Z
status: passed
score: 8/8 must-haves verified
---

# Phase 2: Security & Durability Hardening — Verification

- `SEC-01`: PASSED (prior commit verified) — `handleWS` checks `liveDeviceContext` on commands/pings; `Hub.UpdateDeviceScopes` updates cached scopes and terminates PTY sessions when `terminal:pty` is removed.
- `SEC-02`: PASSED (prior commit verified) — `cmd/cyberdeck/main.go` sets `pluginHost.SetRequireSignedMacrosExec(!*allowUnsignedPlugins)`; `/plugin/v1/events` rejects unregistered (`404`) and disabled (`403`) plugins; `Host.Close()` drains `sync.WaitGroup`.
- `SEC-03`: PASSED (prior commit verified) — `SecretEscrow.Rotate` performs two-phase swap, key loaders fail closed on non-`os.ErrNotExist`, first-boot logs omit `recovery_key` in favor of `0600` file-path notice.
- `SEC-04`: PASSED — Removed hard 30s LAN-wide `globalLocked` pairing lockout in `internal/infra/security/pairing.go` and replaced with per-IP exponential backoff (`5s -> 10s -> 20s -> 40s -> max 5m` per 5 failures); innocent LAN peers stay unblocked.
- `SEC-05`: PASSED (prior commit verified) — Single `deckMu` via `UpdateDeckWithPrecheck`, `reconcileAfterStateReplace` disarms & disconnects revoked devices, `truncateUTF8` rune-boundary truncation.
- `SEC-06`: PASSED — Redactor & safe DOM `onboarding.go` verified; QR text share tokens now default to `singleUse: true` with atomic consumption (`internal/transport/share_qr.go`); `nonStreamingDeadlines` middleware applies `http.NewResponseController` read/write deadlines (15s/30s) to non-streaming routes (`internal/transport/server.go`).
- `SEC-07`: PASSED — SSRF pinning, `io.LimitReader`, `git` safe flags, fail-closed `validateSVG`, checked `RandomHex`, SSE `fmt.Fprintf`, and `metrics.Record` verified; added `mqtts://` and `tls://` support in `internal/domain/models_ext.go` and `internal/integrations/mqtt/client.go` (`MinVersion: tls.VersionTLS12`, `ServerName: host`, fail-closed default cert verification).
- `SEC-08`: PASSED — Added regression tests for per-IP exponential backoff + innocent-peer isolation (`internal/infra/security/security_test.go`), `singleUse` QR share default/opt-out (`internal/transport/features_test.go`), and `mqtts://`/`tls://` validation + live TLS handshake (`internal/domain/theme_test.go`, `internal/integrations/mqtt/client_test.go`).

## Commands Verified
- `go test -race -count=1 ./internal/infra/security/... ./internal/domain/... ./internal/integrations/mqtt/... ./internal/transport/...` — PASS
