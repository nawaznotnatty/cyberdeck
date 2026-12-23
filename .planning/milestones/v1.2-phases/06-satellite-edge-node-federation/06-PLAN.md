---
phase: 06-satellite-edge-node-federation
plan: 01
type: execute
wave: 1
depends_on:
  - 02-security-durability-hardening
  - 05-web-quality-android-kiosk-hardening-release-signing
files_modified:
  - internal/domain/satellite.go
  - internal/transport/satellite_hub.go
  - internal/transport/server.go
  - internal/transport/hub.go
  - internal/transport/stream_handlers.go
  - internal/transport/routes_public_ext.go
  - internal/transport/routes_admin_ext.go
  - internal/transport/satellite_test.go
  - internal/satellite/client.go
  - internal/satellite/client_test.go
  - cmd/cyberdeck-satellite/main.go
  - web/modern/index.html
  - web/modern/satellites.ts
  - web/modern/app.ts
  - web/modern/transport.ts
  - web/modern/styles.css
  - web/legacy/index.html
  - web/legacy/legacy.ts
  - scripts/verify_features.sh
autonomous: true
requirements:
  - FED-01
  - FED-02
  - FED-03
  - FED-04
---

# Phase 6 Plan 01: Satellite Edge Node Federation

## Tasks
1. Add domain models (`internal/domain/satellite.go`) and host `SatelliteRegistry` + command/HTTP handlers (`internal/transport/satellite_hub.go`).
2. Wire `SatelliteRegistry` into `Server`, `Hub` revocation/downgrade disconnects, `stream_handlers.go` (WS + HTTP `/api/v1/command`), `routes_public_ext.go`, and `routes_admin_ext.go`.
3. Add `StreamBidirectional` (WS + HTTP poll fallback) in `internal/satellite/client.go` and periodic `satellite.report` + `watchHWKeys` `satellite.event` forwarding in `cmd/cyberdeck-satellite/main.go`.
4. Add `SATELLITES` status strip in `/app/` (`web/modern/satellites.ts`, `index.html`, `app.ts`, `transport.ts`, `styles.css`) and strict ES5 `SATELLITES` card in `/legacy/` (`web/legacy/index.html`, `legacy.ts`).
5. Add unit/integration tests (`satellite_test.go`, `client_test.go`) and end-to-end check in `scripts/verify_features.sh`.
6. Run `./scripts/verify.sh` and `./scripts/verify_features.sh`.
