---
phase: 06-satellite-edge-node-federation
verified: 2026-12-23T02:27:30Z
status: passed
score: 4/4 must-haves verified
---

# Phase 6: Satellite Edge Node Federation — Verification

- `FED-01`: PASSED — `cmd/cyberdeck-satellite` advertises GPIO/evdev buttons, rotary encoders, sysfs battery/thermal/chargeGuard telemetry, and DNS sinkhole active/blocked count via `satellite.report` over TOFU-pinned `coder/websocket` (`StreamBidirectional`) with HTTP poll + `POST /api/v1/command` fallback (`CGO_ENABLED=0`, `linux/arm` GOARM=7 + `linux/arm64`).
- `FED-02`: PASSED — Satellites subscribe under `hud:view`/`telemetry:read`; `Hub.UpdateDeviceScopes` now disconnects active streaming sessions immediately when `hud:view` or `telemetry:read` is removed, and revocation returns `401` immediately.
- `FED-03`: PASSED — `satellite.event` (`macros:exec`) routes `macroId` directly through host `OnCommand` `macro.exec` enforcing transitive `HighRisk` and single-use `ARMED` interlocks; `armToken` is stripped before event history/broadcast.
- `FED-04`: PASSED — Desktop host serves `GET /api/v1/satellites` and `GET /admin/v1/satellites`; both `/app/` (`web/modern/satellites.ts`) and `/legacy/` (`web/legacy/index.html`, `legacy.ts`, strict ES5 + zero CSS Grid/`aspect-ratio`/`backdrop-filter`) display connected node health and recent hardware events; verified end-to-end in `TestSatelliteFederationEndToEnd` and `scripts/verify_features.sh`.

## Commands Verified
- `./scripts/verify.sh` — PASS (all 6/6 gates + Android Java helper tests)
- `./scripts/verify_features.sh` — PASS (all 5/5 gates including Satellite Edge Node Federation E2E)
