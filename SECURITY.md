# Security Policy

Cyberdeck takes security seriously. This project runs on your desktop with optional input, audio, terminal, and remote-display capabilities, so we treat every trust-boundary, authentication, and supply-chain report as high priority.

For the full architectural threat model, dual-listener isolation design, TOFU pinning rules, and Linux `udev` hardening instructions, see [docs/SECURITY.md](docs/SECURITY.md) and [AGENTS.md](AGENTS.md).

## Supported Versions

| Version | Security Support |
| :--- | :--- |
| `1.2.x` | Supported (active security & bug fixes) |
| `1.1.x` | Critical security fixes only — please upgrade to `1.2.x` |
| `<= 1.0.x` | Unsupported (archived / superseded) |

## Reporting a Vulnerability

**Please do not open a public GitHub issue for security vulnerabilities.**

Report vulnerabilities privately through GitHub Security Advisories:

- **Preferred:** Open a [Private Vulnerability Report](https://github.com/nawaznotnatty/cyberdeck/security/advisories/new) on GitHub.
- Include:
  - Affected version / commit SHA and OS / architecture
  - Clear reproduction steps or minimal proof of concept
  - Impact assessment (which trust boundary or scope is affected)
  - Optional suggested remediation

### Response Targets

| Stage | Target SLA |
| :--- | :--- |
| Initial acknowledgement | Within 48 hours |
| Triage & severity assessment | Within 5 business days |
| Fix & advisory publication (Critical / High) | Target 7–14 days (coordinated disclosure) |
| Fix (Medium / Low) | Next scheduled minor or patch release |

## Scope

**In scope:**
- Loopback Admin (`127.0.0.1`) launch-secret bypass or public/admin route leakage
- Pairing, Ed25519/TLS TOFU pinning, HMAC legacy token, or capability-scope bypass
- `LOCKED -> ARMED` interlock bypass or command/path/SSRF injection
- Plugin host (`/plugin/v1`), MCP server (`/mcp`), or Android `CyberdeckNative` bridge origin-pinning flaws
- Log or secret redaction leaks (`slog` / audit ring / backups / recovery escrow)
- Supply-chain vulnerabilities in release artifacts or CI workflows

**Out of scope:**
- Attacks requiring pre-existing root/administrator compromise of the desktop host
- Issues only reproducible when `--allow-root` or `--allow-legacy-http` is used outside documented caveats (unless authentication is bypassed)
- Automated denial-of-service floods against an already-trusted LAN interface without an authentication bypass

## Disclosure & Credit

We practice coordinated disclosure and happily credit security researchers in release notes and advisories unless anonymity is requested.
