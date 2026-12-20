# Changelog

All notable user-facing changes to Cyberdeck are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- Structured machine-readable `code` field on HTTP API error responses (with internal `500` error scrubbing).
- Optimistic concurrency (`ETag` / `If-Match` returning `412 Precondition Failed`) on deck mutations.
- Atomic `Idempotency-Key` support on `POST /api/v1/notes` and `POST /admin/v1/backups/create`, rejecting control characters and protecting in-flight entries from eviction.
- `FeedCacheReader` and `ServiceProbeSetter` narrow interfaces, MCP `diskPercent` alias, and sharper TypeScript union types.
- Cross-artifact version consistency gate (`scripts/check-version.sh`) enforced in `scripts/verify.sh` and `.github/workflows/release.yml` (checks Go binaries, Windows PE metadata, `web/package*.json`, Android `versionName`/F-Droid changelog, and `CHANGELOG.md`).
- Version-controlled pre-commit hook (`.githooks/pre-commit`) for staged secret checks, `gofmt`, invariant enforcement, and version parity.

### Changed
- Go binaries now accept release versions via `-ldflags "-X main.version={{ .Version }}"` and propagate the runtime version into MCP `serverInfo` (defaulting to `dev`).
- Pinned `go-winres` to `v0.3.3` in `.goreleaser.yml` for reproducible Windows builds.
- Grouped weekly Dependabot updates and ignored breaking major bumps on the ES5 build toolchain (`typescript`, `@babel/core`, `@babel/preset-env`, `es-check`).
- Redesigned `README.md` and synced documentation (`RELEASING.md`, `BRAND.md`, `SECURITY.md`, `EVALUATION_GUIDELINES.md`, `RESEARCH_AND_ROADMAP.md`) with `v1.1.0`.

### Fixed
- Drained PTY reader goroutines and WebSocket ping/writer goroutines before closing connections to eliminate close-race hazards.
- Bounded MCP JSON-RPC request bodies to 1 MiB (`io.LimitReader`) and replaced raw byte slicing in `cyberdeck_send_notification` with rune-safe UTF-8 truncation.
- Fixed `idempotencyStore.release()` leaving stale orphan keys in eviction order, and replaced unchecked `fmt.Sscanf` port parsing with `strconv.Atoi` validation.

## [1.1.0] - 2026-12-20

### Added
- N-Dot C-arc brand system with 5 switchable themes (Nothing OS 3.0 OLED purity, single-surface QS tiles, floating dot clock, and AOD/menu refinements).
- Multi-step macros, expanded MCP/agent fleet tools, and 4 pure-Go e-ink dashboard layouts (`hud`, `focus`, `agent`, `radar`).
- Android kiosk multi-packet UDP beacon discovery with strict 64-hex TOFU fingerprint autofill, API 28+ cleartext warnings, `>= 48dp` saved profile buttons, N-Dot C-arc launcher icon, and origin-pinned `CyberdeckNative.getAppVersion()`.
- Extended feature verification suite (`scripts/verify_features.sh`) integrated into CI and Release workflows.

### Changed
- Upgraded GitHub Actions workflows past Node 20 to Node 24 majors (`actions/checkout@v7`, `actions/setup-go@v7`, `actions/setup-node@v7`, `actions/upload-artifact@v7`, `goreleaser/goreleaser-action@v7`, `sigstore/cosign-installer@v4.1.4`).
- Split GoReleaser archives per binary family (`cyberdeck` and `cyberdeck-satellite`) with explicit `files: [LICENSE, README.md]` and switched Cosign signatures to v3 unified bundles (`checksums.txt.sigstore.json`).

### Fixed
- Avoided root-owned Android build directory permission failures during GoReleaser archive packaging by cleaning and chowning outputs inside Docker.

## [1.0.0] - 2026-12-20

### Added
- Initial stable release of Cyberdeck: Pure-Go (`CGO_ENABLED=0`) desktop daemon for Linux, Windows, and macOS plus optional ARM edge satellite (`cmd/cyberdeck-satellite`).
- Dual-listener trust boundary: Loopback Admin (`127.0.0.1`) guarded by per-launch `0600` secret (`X-Cyberdeck-Launch-Secret`) and Public LAN/Tailscale/`adb reverse` listener with mandatory pairing, Ed25519/TLS TOFU pinning, 9 least-privilege scopes, and `LOCKED -> ARMED` interlock.
- Authoritative reactive engine: multi-span widget grid, sticky widgets, cached reference-counted feedbacks, safe expression evaluator, triggers/collections, `/plugin/v1` host, and loopback MCP server.
- Pure-Go OS providers: telemetry, PulseAudio/PipeWire & WASAPI audio, MPRIS & SMTC media, active-window detection, Wayland/Win32/macOS input, MJPEG screen mirroring, POSIX/ConPTY terminal, feeds, and system tray.
- Three-tier web UI: framework-free TypeScript runtime, modern ES2020+ HUD + visual editor + admin console, strict ES5 legacy HUD (Android 4.4 / iOS 9–12, verified with `es-check es5`), and pure-Go e-ink PNG renderer (`/api/v1/render/frame.png`).
- Zero-AndroidX Java Android Kiosk APK (`minSdkVersion 19`, `targetSdkVersion 35`) with origin-pinned `CyberdeckNative` bridge and reproducible Docker build.
- CI/CD workflows, GoReleaser PE `VSVersionInfo` embedding (no UPX), SHA-256 checksums, release rollback workflow, and live E2E smoke tests.

### Security
- Bumped `go.mod` toolchain to `go 1.27.5` to remediate 18 Go stdlib advisories flagged by `govulncheck`.
- Remediated security review findings (H1–H4, M1–M6, L1–L3), enforced strict Android TOFU pinning (no blanket SSL bypass), added single-use `ARMED` interlock reset, and excluded `0.0.0.0`/`127.0.0.1` from pairing QR payloads.

## Archived (`origin/archive/v0.1`)

- **v0.1.2 (2026-12-20):** Defined `es5-gate` in release workflow, switched to `go.mod` Go version, and persisted `tls.crt`.
- **v0.1.1 (2026-12-20):** ECDSA P-256 TLS certificate with local SANs and compact terminal QR code.
- **v0.1.0 (2026-12-20):** Initial prototype archive prior to the `v1.0.0` greenfield architecture.

[Unreleased]: https://github.com/nawaznotnatty/cyberdeck/compare/v1.1.0...HEAD
[1.1.0]: https://github.com/nawaznotnatty/cyberdeck/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/nawaznotnatty/cyberdeck/releases/tag/v1.0.0
