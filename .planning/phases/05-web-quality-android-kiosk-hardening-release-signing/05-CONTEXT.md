# Phase 5: Web Quality, Android Kiosk Hardening & Release Signing - Context

**Gathered:** 2026-12-23
**Status:** Ready for planning

<domain>
## Phase Boundary

Harden both web tiers (opening-frame PTY `armToken`, strict `adminCSP` without `'unsafe-inline'` scripts, zero-framework `web/runtime/` unit tests), Android Kiosk predictive back + explicit beacon fingerprint confirmation + automated helper unit tests in `scripts/verify.sh`, and fail-closed APK release signing in `.github/workflows/release.yml`.
</domain>

<decisions>
## Implementation Decisions

### Decided autonomously
- [PTY WS Auth] Q: "How should `armToken` move off the PTY WebSocket URL query string?" → Selected: "Accept opening WS frame `{\"type\":\"pty.auth\",\"armToken\":\"...\"}` (5s deadline, single-use consume) in `routes_public.go`/`pty_handler.go` and send from `web/modern/transport.ts` `ws.onopen`, preserving header/query fallback strictly for existing CLI callers" — keeps credentials out of HTTP access logs while maintaining backwards compatibility.
- [Strict adminCSP] Q: "How to remove `'unsafe-inline'` from `adminCSP` `script-src`?" → Selected: "Extract inline `<script>` blocks from `admin_ui.go` and `onboarding.go` into `GET /admin/v1/ui.js` and `GET /admin/v1/onboard.js` (secret-free static JS assets) and pass the scoped onboarding session token via `data-onboard-token` HTML-escaped attribute" — zero inline scripts, verified by `TestAdminCSPStrictAndStaticScripts`.
- [Web Runtime Tests] Q: "How to add unit tests without adding a heavy JS test framework?" → Selected: "Bundle `web/tests/runtime.test.ts` via existing `esbuild` and execute with Node's built-in `node --test` inside `npm --prefix web run verify`" — zero new npm dependencies.
- [Android Beacon UX] Q: "How should clicking an unauthenticated UDP beacon host with a 64-hex `certFp` behave?" → Selected: "Show an explicit `AlertDialog` warning requiring confirmation before writing `certFp` into `fpInput`, plus register `OnBackInvokedCallback` on API 33+ alongside `onBackPressed()`" — honors `ANDR-01` while preserving API 19–32 support.
- [Release Signing] Q: "What should `release.yml` do when persistent APK keystore secrets are unset?" → Selected: "Fail closed (`exit 1`) instead of falling back to an ephemeral debug keystore" — prevents un-upgradeable release APKs.

### the agent's Discretion
Non-hot-path benign `localStorage`/`close` catch blocks remain noted in verification; `runtime.ts` and `transport.ts` hot paths report errors explicitly.
</decisions>

<code_context>
## Existing Code Insights

### Already Fixed Prior to Phase 5 Execution
- `ANDR-01` (partial): Per-profile `KEY_PINNED_FPS` migration, `beaconLock` around `activeBeaconSocket`, API 19–22 `failingUrl.equals(lastKnownWebUrl)`.
- `ANDR-02` (partial): `OriginPinTest.java` and `KioskHelpersTest.java` already run in `.github/workflows/ci.yml`.
</code_context>

<specifics>
## Specific Ideas
No specific requirements — open to standard approaches.
</specifics>

<deferred>
## Deferred Ideas
None — discussion stayed within phase scope.
</deferred>
