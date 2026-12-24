## Summary

<!-- Briefly explain what this PR changes and why. -->

Related issue(s): #

## Type of Change

- [ ] `feat` — New feature or capability
- [ ] `fix` — Bug fix
- [ ] `security` — Security hardening or vulnerability remediation
- [ ] `perf` — Performance optimization
- [ ] `refactor` — Code restructuring without behavior change
- [ ] `docs` — Documentation or ADR update
- [ ] `ci` / `chore` — Build, CI/CD, dependencies, or repository hygiene

## Non-Negotiable Invariants (`AGENTS.md`)

- [ ] Pure-Go `CGO_ENABLED=0` across all 6 desktop + 2 satellite targets (`-tags osusergo,netgo` on Linux); UID 0 guard preserved
- [ ] Banned dependency, driver, and binary-packer audit clean (`coder/websocket` only, no unsafe kernel drivers, uncompressed Windows PE + `VSVersionInfo`)
- [ ] Dual-listener isolation preserved (no admin or `/mcp` routes exposed on public listener)
- [ ] Pairing, TOFU pinning, least-privilege scopes, and `LOCKED -> ARMED` interlock respected
- [ ] Durable writes remain atomic (`temp -> fsync -> rename`) and logs/audit entries redact secrets & clipboard content
- [ ] `web/legacy/` remains strict ES5 (passes `es-check es5`, zero CSS Grid / `aspect-ratio` / `backdrop-filter`)
- [ ] UI changes preserve Industrial Monochrome palette (`#0A0A0A`/`#141414`/`#2A2A2A`/`#F4F4F4`/`#D71921`) and `>= 48x48px` touch targets
- [ ] N/A — docs/chore change only

## Verification Evidence

Check what you ran locally:

- [ ] `gofmt -l cmd internal` (clean)
- [ ] `npm --prefix web run verify`
- [ ] `./scripts/verify.sh`
- [ ] `./scripts/verify_features.sh`
- [ ] `govulncheck ./cmd/... ./internal/...`
- [ ] Android APK build & `apksigner verify` (if `clients/android/` changed)

## Compatibility & Visual Check (if UI or client changed)

- [ ] `/app/` Desktop (`1440×900`)
- [ ] `/app/` Tablet (`1280×800`)
- [ ] `/app/` Mobile (`390×844`)
- [ ] `/admin/v1/ui` (unlock, QR, lock/clear)
- [ ] `/legacy/` (strict ES5)
- [ ] E-Ink `/api/v1/render/frame.png` (`<= 90 KB`, `<= 16` colors)

<!-- Attach screenshots or terminal output below if helpful. -->
