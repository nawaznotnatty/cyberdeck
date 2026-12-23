---
phase: 05-web-quality-android-kiosk-hardening-release-signing
plan: 01
type: execute
wave: 1
depends_on: []
files_modified:
  - web/runtime/mirror-frame.ts
  - web/modern/tiles/content-tiles.ts
  - web/modern/transport.ts
  - web/tests/runtime.test.ts
  - web/scripts/test-runtime.mjs
  - web/package.json
  - internal/transport/pty_handler.go
  - internal/transport/routes_public.go
  - internal/transport/admin_ui.go
  - internal/transport/onboarding.go
  - internal/transport/routes_admin.go
  - internal/transport/server.go
  - internal/transport/features_test.go
  - internal/transport/csp_pty_test.go
  - clients/android/src/io/cyberdeck/kiosk/MainActivity.java
  - scripts/verify.sh
  - .github/workflows/release.yml
autonomous: true
requirements:
  - WEB-01
  - WEB-02
  - ANDR-01
  - ANDR-02
  - REL-01
---

# Phase 5 Plan 01: Web Quality, Android Kiosk Hardening & Release Signing

## Tasks
1. Move PTY WS `armToken` into the opening `pty.auth` WS frame in `web/modern/transport.ts`, `internal/transport/pty_handler.go`, and `internal/transport/routes_public.go`.
2. Extract inline scripts from `admin_ui.go` and `onboarding.go` to `/admin/v1/ui.js` and `/admin/v1/onboard.js` and tighten `adminCSP` `script-src 'self'`.
3. Extract `web/runtime/mirror-frame.ts` and add zero-framework `node:test` suite (`web/tests/runtime.test.ts`, `web/scripts/test-runtime.mjs`) wired into `npm --prefix web run verify`.
4. Add API 33+ `OnBackInvokedCallback` and explicit `AlertDialog` confirmation for UDP beacon `certFp` adoption in `MainActivity.java`.
5. Wire `OriginPinTest.java` and `KioskHelpersTest.java` into `scripts/verify.sh` and make `.github/workflows/release.yml` fail closed when persistent keystore secrets are missing.
