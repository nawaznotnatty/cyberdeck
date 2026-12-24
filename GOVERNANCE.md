# Governance

Cyberdeck is an open-source MIT-licensed project. This document describes how technical decisions, releases, security issues, and maintainer responsibilities are handled.

## Roles

- **Contributors:** Anyone participating via issues, discussions, pull requests, testing on real hardware, or documentation.
- **Reviewers:** Trusted contributors with domain familiarity who review pull requests for correctness, tests, and adherence to [AGENTS.md](AGENTS.md).
- **Maintainers:** Listed in [MAINTAINERS.md](MAINTAINERS.md). Maintainers hold merge/release rights, enforce the [Code of Conduct](CODE_OF_CONDUCT.md), respond to security advisories, and steward the project roadmap.

## Technical Decision-Making

1. **Routine changes** (bug fixes, tests, UI polish, docs, non-breaking refactors) are reviewed through standard pull requests and must pass all CI gates (`CI Gate`).
2. **Architectural or breaking changes** (wire protocol changes, new runtime dependencies, trust-boundary updates, build-pipeline changes, or changes affecting `AGENTS.md` invariants) require an Architecture Decision Record (ADR) under [docs/adr/](docs/adr/) and maintainer sign-off before merging.
3. **Consensus first:** Decisions are documented in pull requests and ADRs with clear trade-offs, alternatives considered, and verification steps.

## Invariant & Supply-Chain Policy

No pull request or release may bypass the non-negotiable engineering invariants in [AGENTS.md](AGENTS.md) (`CGO_ENABLED=0`, zero `gorilla/websocket`, zero `WinRing0`, dual-listener isolation, mandatory pairing/TOFU/scopes, atomic writes & redacted logs, strict ES5 legacy gate, zero UPX on Windows, and industrial monochrome UI discipline).

## Release & Rollback Cadence

- Releases follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html) and are cut exclusively from `main` via signed annotated `vX.Y.Z` tags.
- Automated verification, `govulncheck`, `npm audit --audit-level=high`, APK signature verification, GoReleaser, and Sigstore Cosign signing run in `.github/workflows/release.yml` (see [docs/RELEASING.md](docs/RELEASING.md)).
- Regressions in a published release are handled via **Actions → Release Rollback** (`.github/workflows/release-rollback.yml`).

## Deprecation Policy

- Breaking protocol or CLI changes require a major version bump and migration guidance in `CHANGELOG.md` and `docs/PROTOCOL.md`.
- Legacy client support (`web/legacy/` strict ES5 and Android `minSdk 19`) is treated as a core contract and may not be dropped without an explicit ADR and major version bump.

## Becoming a Maintainer

Sustained, high-quality contributions across reviews, bug fixes, tests, or platform support qualify contributors to be invited as Reviewers or Maintainers. Nominations are recorded via pull request updating [MAINTAINERS.md](MAINTAINERS.md) and [.github/CODEOWNERS](.github/CODEOWNERS).
