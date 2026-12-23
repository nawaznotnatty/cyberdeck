---
phase: 02-security-durability-hardening
plan: 01
type: execute
wave: 1
depends_on: []
files_modified:
  - internal/infra/security/pairing.go
  - internal/infra/security/security_test.go
  - internal/transport/share_qr.go
  - internal/transport/server.go
  - internal/transport/features_test.go
  - internal/domain/models_ext.go
  - internal/domain/theme_test.go
  - internal/integrations/mqtt/client.go
  - internal/integrations/mqtt/client_test.go
autonomous: true
requirements:
  - SEC-01
  - SEC-02
  - SEC-03
  - SEC-04
  - SEC-05
  - SEC-06
  - SEC-07
  - SEC-08
---

# Phase 2 Plan 01: Security & Durability Hardening

## Tasks
1. Replace global LAN-wide pairing lockout in `internal/infra/security/pairing.go` with per-IP exponential backoff (5s→10s→20s→40s→max 5m) and test innocent-peer isolation.
2. Add `singleUse` (default `true` for text shares) in `internal/transport/share_qr.go` with atomic consumption and regression test in `internal/transport/features_test.go`.
3. Add `nonStreamingDeadlines` (`http.NewResponseController`) middleware in `internal/transport/server.go` covering non-streaming routes on both listeners.
4. Support `mqtts://` and `tls://` in `internal/domain/models_ext.go` and `internal/integrations/mqtt/client.go` with `crypto/tls` (`MinVersion: tls.VersionTLS12`, `ServerName: host`), plus unit and live TLS handshake tests.
5. Verify with `go test -race -count=1 ./internal/infra/security/... ./internal/domain/... ./internal/integrations/mqtt/... ./internal/transport/...`.
