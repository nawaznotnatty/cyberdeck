# Maintainers

This file lists the active maintainers of Cyberdeck and their area ownership (mirrored in [.github/CODEOWNERS](.github/CODEOWNERS)).

## Active Maintainers

| Name | GitHub | Areas |
| :--- | :--- | :--- |
| Nawaz | [@nawaznotnatty](https://github.com/nawaznotnatty) | Lead maintainer — core engine, security boundary, transport, web tiers, Android kiosk, CI/CD & releases |

## Area Ownership

| Area | Paths | Owner |
| :--- | :--- | :--- |
| Host daemon & satellite CLIs | `/cmd/` | `@nawaznotnatty` |
| Security, pairing, TLS/TOFU & redaction | `/internal/infra/security/`, `/SECURITY.md`, `/docs/SECURITY.md` | `@nawaznotnatty` |
| Core domain, engine, MCP & plugins | `/internal/domain/`, `/internal/app/`, `/internal/mcp/`, `/internal/plugins/` | `@nawaznotnatty` |
| Pure-Go OS providers | `/internal/providers/` | `@nawaznotnatty` |
| Transport, dual listeners & E-Ink renderer | `/internal/transport/` | `@nawaznotnatty` |
| Web runtime, modern UI & strict ES5 legacy UI | `/web/` | `@nawaznotnatty` |
| Zero-AndroidX Kiosk APK & F-Droid metadata | `/clients/android/` | `@nawaznotnatty` |
| CI/CD, releases & verification scripts | `/.github/`, `/.goreleaser.yml`, `/scripts/` | `@nawaznotnatty` |
| ADRs & specifications | `/docs/adr/`, `/docs/PROTOCOL.md`, `/AGENTS.md` | `@nawaznotnatty` |

Interested in co-maintaining an OS provider, legacy device tier, or integration? See [GOVERNANCE.md](GOVERNANCE.md) and [CONTRIBUTING.md](CONTRIBUTING.md).
