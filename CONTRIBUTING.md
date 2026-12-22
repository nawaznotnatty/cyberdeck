# Contributing to Cyberdeck

Thank you for contributing to Cyberdeck! Every pull request is held to the same engineering, security, and cross-device compatibility standards documented in [AGENTS.md](AGENTS.md).

## Before You Start

- Read our [Code of Conduct](CODE_OF_CONDUCT.md).
- For security vulnerabilities, follow [SECURITY.md](SECURITY.md) instead of opening a public issue.
- For large architectural changes, new wire endpoints, or dependency additions, open an issue first and record significant decisions as an ADR under [docs/adr/](docs/adr/).

## Prerequisites

- **Go** matching `go.mod` (`1.27.5+`)
- **Node.js** `22+` and `npm`
- **Python 3** (used by `scripts/check-version.sh` and Android icon generation)
- **Docker** (optional — only needed to build the Android Kiosk APK without a local SDK)

## Local Setup

```bash
git clone https://github.com/nawaznotnatty/cyberdeck.git
cd cyberdeck

# Enable the version-controlled pre-commit hook (secret checks, gofmt, invariants, version parity)
git config core.hooksPath .githooks

# Install web toolchain dependencies
npm --prefix web ci
```

## Repository Map

| Path | Responsibility |
| :--- | :--- |
| `cmd/cyberdeck/` | Primary desktop daemon, CLI subcommands, system tray, Windows PE metadata |
| `cmd/cyberdeck-satellite/` | Optional ARM Linux edge daemon (sysfs, hardware buttons, DNS sinkhole) |
| `internal/domain/` | Pure domain models (decks, widgets, triggers, scopes, devices) |
| `internal/app/` | Reactive engine, cached feedbacks, expressions, triggers, doctor report |
| `internal/infra/` | Atomic JSON/SQLite store, security/TLS/TOFU/redaction, mDNS/Tailscale discovery |
| `internal/providers/` | Zero-CGO OS providers (telemetry, audio, media, input, mirror, PTY, window, feeds, tray) |
| `internal/plugins/` | Out-of-process `/plugin/v1` host (`--safe` bypass) |
| `internal/mcp/` | Loopback-only, policy-gated JSON-RPC 2.0 MCP server |
| `internal/transport/` | Dual HTTP listeners, `coder/websocket` hub, SSE/XHR, E-Ink PNG renderer, admin UI |
| `web/runtime/` | Shared framework-free TypeScript wire protocol & sanitizer |
| `web/modern/` | ES2020+ HUD, visual editor, command palette, ops panel |
| `web/legacy/` | Strict ES5 HUD targeting Android 4.4 / iOS 9–12 (checked via `es-check es5`) |
| `clients/android/` | Pure Android Framework Java Kiosk APK (`minSdk 19`, `targetSdk 35`, zero AndroidX) |
| `scripts/` | Verification gates, E2E smoke tests, version checks, MCP bridge |
| `docs/` | ADRs, protocol spec, threat model, release/signing guide, brand & roadmap |

## Non-Negotiable Engineering Invariants

Review [AGENTS.md](AGENTS.md) before sending a PR. In short:

1. **Pure-Go (`CGO_ENABLED=0`)** across all 6 desktop targets and 2 satellite targets (`-tags osusergo,netgo` on Linux); refuse UID 0 unless `--allow-root` is passed.
2. **Zero `gorilla/websocket`** — use `github.com/coder/websocket` exclusively.
3. **Zero `WinRing0`** — never bundle, download, reference, or load `WinRing0`.
4. **Dual-Listener Trust Boundary** — admin and `/mcp` routes live strictly on `127.0.0.1` with constant-time `X-Cyberdeck-Launch-Secret`.
5. **Mandatory Pairing, TOFU & Least-Privilege Scopes** — non-owner devices default strictly to `hud:view` + `telemetry:read`; destructive/shell actions require `LOCKED -> ARMED`.
6. **Atomic Persistence & Log Redaction** — `validate -> temp file -> fsync -> atomic rename`; never log secrets, PINs, tokens, or clipboard contents.
7. **Strict ES5 Legacy Gate** — `web/legacy/` must pass `es-check es5` with zero CSS Grid, `aspect-ratio`, or `backdrop-filter`.
8. **Zero UPX on Windows** — embed PE `VSVersionInfo`, emit SHA-256 checksums, sign with Cosign.
9. **Industrial Monochrome UI** — `#0A0A0A` / `#141414` / `#2A2A2A` / `#F4F4F4` / `#D71921`, zero glassmorphism/gradients, `>= 48x48px` touch targets.

## Running Verification Locally

Always run the relevant gates before opening a PR (CI enforces all of them):

```bash
# Formatting (Go)
gofmt -w cmd internal

# Web type-check, build, strict ES5 gate, and legacy CSS gate
npm --prefix web run verify

# Master verification gate (invariants, version parity, web, vet, -race tests, 8 cross-builds, E2E smoke)
./scripts/verify.sh

# Extended feature verification suite
./scripts/verify_features.sh

# Go vulnerability check (matches CI security-audit job)
govulncheck ./cmd/... ./internal/...
```

Note: always scope Go commands to `./cmd/... ./internal/...` rather than `./...` at repo root.

## Commit & Pull Request Guidelines

- Follow **Conventional Commits** (`feat:`, `fix:`, `perf:`, `refactor:`, `security:`, `docs:`, `ci:`, `chore:`, `test:`).
- Keep PRs focused and atomic; include unit/integration tests for behavior changes.
- Attach screenshots for UI changes across desktop (`1440×900`), tablet (`1280×800`), and mobile (`390×844`) — and verify `/legacy/` if shared runtime or CSS changed.
- Do not commit secrets, generated build artifacts, or third-party assets incompatible with the MIT license.

## Release Process

See [docs/RELEASING.md](docs/RELEASING.md). Only maintainers cut annotated `vX.Y.Z` tags after updating version metadata (`scripts/check-version.sh`) and `CHANGELOG.md`.

## License

By contributing, you agree that your contributions will be licensed under the [MIT License](LICENSE).
