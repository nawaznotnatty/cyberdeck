# Phase 1 Handoff

- **Date:** 2026-12-17
- **State:** Phase 1 implementation complete; critic PASSed (W7 round 1). **NOT committed at write time** — the commit round follows after this handoff. Commit surface is defined by `git status --short` below.

## What landed

- `internal/infra/store/` — atomic persisted runtime state: config, devices, backups, delta subscriptions (`store.go`, `backup.go`, `secret.go`, `ring.go`; tests: `store_test.go`, `backup_test.go`, `delta_test.go`, `secret_test.go`, `ring_test.go`).
- `internal/infra/fsutil/` — atomic `0600` file writes (`fsutil.go`, `fsutil_test.go`). **Already tracked in the Phase 0 commit `4a08ed1` and unmodified in the working tree**, so it does not appear on this commit surface.
- `internal/infra/security/` — TOFU Ed25519 device identity (`identity.go`); launch secret generation/load + constant-time check + `RequireLaunchSecret` middleware (`secret.go`, `middleware.go`); sessions (`session.go`); pairing manager (`pairing.go`); scope middleware `RequireScope`; redacting slog handler (`redact.go`). Tests: `middleware_test.go`, `pairing_test.go`, `secret_redact_test.go`.
- `internal/infra/discovery/` — mDNS advertisement via `github.com/hashicorp/mdns` (`mdns.go`), UDP beacon (`beacon.go`), Tailscale detection (`tailscale.go`), pairing URI + QR (`qr.go`, `github.com/skip2/go-qrcode`). Tests: `mdns_test.go`, `beacon_test.go`, `tailscale_test.go`, `qr_test.go`.
- `internal/transport/` — hub (`hub.go`); delivery channels ws/sse/poll (`ws.go`, `sse.go`, `poll.go`); dual listeners (`listeners.go`): loopback admin mux behind `RequireLaunchSecret` with the 10 documented routes (PROTOCOL.md §1.2 table), public TLS listener with health / pairing-exchange / manifest / ws / events / poll / actions routes; scope-gated actions with armed interlock and SafeMode gate. Tests: `hub_test.go`, `listeners_test.go`, `sse_poll_test.go`.
- `cmd/cyberdeck/` — full wiring (`main.go`): root guard (refuses `euid == 0` without `--allow-root`), config load/merge, identity setup, launch secret print-once to stderr, redacting logger, HTTPS public listener + plain loopback admin listener, mDNS + beacon + QR best-effort, graceful SIGINT/SIGTERM shutdown, real `--doctor` and `--list-plugins`. Tests: `main_test.go`.
- `docs/PROTOCOL.md` — §1.2 loopback admin route table (10 routes: `pairing/start`, `pairing/status`, `devices`, `devices/scope`, `devices/revoke`, `backup/export`, `backup/list`, `backup/restore`, `backup/import`, `recovery-key/status`).
- `go.mod` / `go.sum` — `go mod tidy` promoted directly-imported `github.com/coder/websocket`, `github.com/hashicorp/mdns`, `github.com/skip2/go-qrcode` from `// indirect` to direct requires; added `google/go-cmp` test checksums to `go.sum`. No version changes.

## Key semantics

| Area | Semantics |
| --- | --- |
| Trust boundary | Admin listener loopback-only (`127.0.0.1`) behind `X-Cyberdeck-Launch-Secret`; public listener: unpaired traffic → `401`, missing scope → `403 scope_denied`. Listeners never share a socket. |
| Action gate order | session auth → `scope_denied` → `safe_mode_denied` (`SafeMode=true` + armed class `pty`/`terminal`/`ops`/`system`) → `armed_interlock` → execute. |
| `--safe` | Runtime-only flag; never persisted to state. |
| Launch secret | Generated on startup, written `0600`, printed **once** directly to stderr; redactor-aware logging everywhere else (secret never appears in log output). |
| TLS | Public listener enforces `tls.VersionTLS12` minimum (`main.go:211`); plaintext HTTP only with explicit `--allow-legacy-http` opt-out (`main.go:48`). |

## Verification evidence (2026-12-17, this working tree)

All commands run from repo root, one per shell call, exit code 0 observed.

| # | Command | Result |
| --- | --- | --- |
| 1 | `go vet ./...` | PASS (no output) |
| 2 | `go test -race -count=1 ./...` | PASS (summary below) |
| 3 | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags osusergo,netgo -o /dev/null ./cmd/cyberdeck` | PASS |
| 4 | `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags osusergo,netgo -o /dev/null ./cmd/cyberdeck` | PASS |
| 5 | `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/cyberdeck` | PASS |
| 6 | `CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -o /dev/null ./cmd/cyberdeck` | PASS |
| 7 | `CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -o /dev/null ./cmd/cyberdeck` | PASS |
| 8 | `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /dev/null ./cmd/cyberdeck` | PASS |

`go test -race -count=1 ./...` verbatim output:

```
ok  	cyberdeck/cmd/cyberdeck	1.050s
ok  	cyberdeck/internal/domain	1.035s
ok  	cyberdeck/internal/infra/discovery	1.159s
ok  	cyberdeck/internal/infra/fsutil	1.033s
ok  	cyberdeck/internal/infra/security	1.059s
ok  	cyberdeck/internal/infra/store	1.471s
ok  	cyberdeck/internal/providers	1.032s
ok  	cyberdeck/internal/transport	4.180s
```

Invariant greps (repo-wide, excluding `.git`):

- `gorilla` — 1 match, prose only: `AGENTS.md:32` (the prohibition itself). **Zero matches in Go code.**
- `WinRing0` (case-insensitive) — 6 matches, all prose: `.planning/HANDOFF_PHASE_0.md:22`, `docs/adr/0006-*.md` (4), `AGENTS.md:35`. **Zero matches in Go code.**
- `TODO|FIXME|XXX|HACK|//nolint` in `*.go` — **zero matches** repo-wide (incl. all Phase 1 packages).

## Known non-blocking observations

1. `listeners_test.go` paired-route 401 test covers manifest + actions routes; ws/events/poll routes are covered in their own tests.
2. Armed-class predicate duplicated at `internal/transport/listeners.go:365` and `:373` — future drift risk; consider extracting an `isArmedClass` helper.
3. No test pins `SafeMode=true` + wrong-scope ordering (`scope_denied` beating `safe_mode_denied` is guaranteed only by code order at `listeners.go:340-381`).
4. `BuildDate` defaults to `"unknown"` (`main.go:36`) until release `-ldflags "-X main.BuildDate=..."`.
5. Fresh-install `--doctor` fails the `launch.secret` / `host.key` checks by design until the first normal run creates them.
6. mDNS `HostInfo.Tiers` advertises `"modern,legacy"` (`main.go:242`) — `eink` is future Tier-3 per PROTOCOL.md §2 (the `discovery` package default `DefaultTiers = "modern,legacy,eink"` is not used by main wiring yet).

## Out of scope / next

- **Phase 2 NOT started.** No Phase 2 code exists in this tree. The phase plan lives in `.planning/`; this handoff covers Phase 1 only. Do not describe or begin Phase 2 work on this commit.

## How to verify

From repo root (per AGENTS.md):

```sh
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags osusergo,netgo -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags osusergo,netgo -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /dev/null ./cmd/cyberdeck
git status --short
```

## Final Invariant Audit (pre-commit) — Additional Non-Blocking Observations

1. PROTOCOL.md §1.1 promises `403 {"error":"scope_denied","reason":"mutations_prohibited_on_public_listener"}` for admin-class verbs on the public listener; the implementation pins 404 (listeners.go). ADR 0002 sanctions "404 or 403", so code is ADR-compliant, but PROTOCOL.md and ADR 0002 disagree — reconcile §1.1 wording in a follow-up doc commit.
2. Public `/api/v1/actions` gate fails OPEN for unknown action types (listeners.go:332-341): unmapped req.Type/req.Action leaves requiredScope empty and skips the scope gate → 200 OK echo. Harmless in Phase 1 (nothing executes), but MUST fail closed (400/403) before Phase 2 wires providers into this handler.
3. Token-format doc drift: PROTOCOL.md §1.1 says "Signed JWT tokens" but PROTOCOL.md §3.1's own example and the implementation use the opaque `cd_tok_<payload>.<sig>` HMAC format; internal/infra/security/session.go:2 also cites a "PROTOCOL §3.5" that does not exist in docs/PROTOCOL.md (token semantics live in §3.1/§9).
4. `requireLoopbackAdminBind` (cmd/cyberdeck/main.go:382) accepts the literal host "localhost" without resolving it — a poisoned hosts file could bind the admin listener off-loopback. Test pins current behavior (cmd/cyberdeck/main_test.go:80), so changing it requires a test update.
5. Cosmetic: cmd/cyberdeck/main.go:722 slices `Fingerprint()[:16]` without the length guard used at main.go:270-273 (safe in practice — fingerprint is always 64 hex chars); doctor reports Windows permission checks as "verified" regardless of actual file mode (informational only).
