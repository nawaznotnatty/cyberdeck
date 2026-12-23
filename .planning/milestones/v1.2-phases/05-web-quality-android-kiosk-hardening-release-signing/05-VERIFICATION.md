---
phase: 05-web-quality-android-kiosk-hardening-release-signing
verified: 2026-12-23T02:23:30Z
status: passed
score: 5/5 must-haves verified
---

# Phase 5: Web Quality, Android Kiosk Hardening & Release Signing — Verification

- `WEB-01`: PASSED — Moved PTY WS `armToken` from query string into opening `{"type":"pty.auth","armToken":"..."}` frame (`web/modern/transport.ts`, `internal/transport/pty_handler.go`, `internal/transport/routes_public.go`); extracted inline scripts from `admin_ui.go` and `onboarding.go` to secret-free `/admin/v1/ui.js` and `/admin/v1/onboard.js` (with `data-onboard-token` HTML-escaped attribute); tightened `adminCSP` to `script-src 'self'` (zero `'unsafe-inline'`); tightened PTY WS frame parsing error reporting in `transport.ts`. (Note: non-hot-path benign `localStorage`/`close` catch blocks remain intentionally guarded.)
- `WEB-02`: PASSED — Extracted `web/runtime/mirror-frame.ts` and added zero-framework `node:test` suite (`web/tests/runtime.test.ts` bundled via `esbuild` in `web/scripts/test-runtime.mjs`) covering `sanitizeWidget`, `parseISODateMs`, `formatBytesPerSec`, `localStorage` error recovery, `"CM"` out-of-order chunk reassembly, and 3-tier `WS -> SSE -> XHR` fallback; wired into `npm --prefix web run verify`.
- `ANDR-01`: PASSED — Prior commits verified for per-profile `KEY_PINNED_FPS`, `beaconLock`, and API 19–22 `failingUrl.equals(lastKnownWebUrl)`; added API 33+ `OnBackInvokedCallback` and explicit `AlertDialog` confirmation before adopting a 64-hex UDP beacon `certFp` in `MainActivity.java` (using `OriginPin.isValidSha256Hex`).
- `ANDR-02`: PASSED — Added pure-Java `OriginPinTest.java` and `KioskHelpersTest.java` execution into `scripts/verify.sh` alongside existing `.github/workflows/ci.yml`.
- `REL-01`: PASSED — `.github/workflows/release.yml` now fails closed (`exit 1`) when `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASS`, or `ANDROID_KEY_ALIAS` are unset.

## Commands Verified
- `npm --prefix web run verify` — PASS (tsc, build, es-check es5, check-legacy-css, 5/5 runtime tests)
- `go test -race -count=1 ./internal/transport/...` — PASS (includes `TestAdminCSPStrictAndStaticScripts` & `TestPTYOpeningFrameArmToken`)
- `javac`/`java` `OriginPinTest` + `KioskHelpersTest` — PASS
