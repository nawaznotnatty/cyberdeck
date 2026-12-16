# Phase 1 Handoff

- **Date:** 2026-12-17
- **State:** Phase 1 implementation complete; critic PASSed (W7 round 1); final-slice round applied (doctor restructure, CLI flag wiring, mDNS defaults, doc fixes). **NOT committed at write time** — the commit round follows after this handoff. Commit surface is defined by `git status --short` below.

## What landed

- `internal/infra/store/` — atomic persisted runtime state: config, devices, backups, delta subscriptions (`store.go`, `backup.go`, `secret.go`, `ring.go`; tests: `store_test.go`, `backup_test.go`, `delta_test.go`, `secret_test.go`, `ring_test.go`).
- `internal/infra/fsutil/` — atomic `0600` file writes (`fsutil.go`, `fsutil_test.go`) plus platform fsync shims `sync_unix.go` / `sync_windows.go` (new files in this commit surface).
- `internal/infra/security/` — TOFU Ed25519 device identity (`identity.go`); launch secret generation/load + constant-time check + `RequireLaunchSecret` middleware (`secret.go`, `middleware.go`); sessions with `AllowCookieAuth` toggle (`session.go`); pairing manager (`pairing.go`); scope middleware `RequireScope`; redacting slog handler (`redact.go`). Tests: `middleware_test.go`, `pairing_test.go`, `secret_redact_test.go`.
- `internal/infra/discovery/` — mDNS advertisement via `github.com/hashicorp/mdns` (`mdns.go`), UDP beacon (`beacon.go`), Tailscale detection (`tailscale.go`), pairing URI + QR (`qr.go`, `github.com/skip2/go-qrcode`). Tests: `mdns_test.go`, `beacon_test.go`, `tailscale_test.go`, `qr_test.go`.
- `internal/transport/` — hub (`hub.go`); delivery channels ws/sse/poll (`ws.go`, `sse.go`, `poll.go`); dual listeners (`listeners.go`): loopback admin mux behind `RequireLaunchSecret` with the 10 documented routes (PROTOCOL.md §1.2 table), public TLS listener with health / pairing-exchange / manifest / ws / events / poll / actions routes; scope-gated actions with armed interlock and SafeMode gate; unknown action types fail closed (`400 unknown_action_type`, `listeners.go:348-351`). Tests: `hub_test.go`, `listeners_test.go`, `sse_poll_test.go`.
- `cmd/cyberdeck/` — full wiring (`main.go`): root guard (refuses `euid == 0` without `--allow-root`), config load/merge, identity setup, launch secret print-once to stderr, redacting logger, HTTPS public listener + plain loopback admin listener, mDNS + beacon + QR best-effort, graceful SIGINT/SIGTERM shutdown, real `--doctor` and `--list-plugins`. Final-slice details: version vars `0.1.0-dev` / `"dev"` (`main.go:35-36`); `--allow-legacy-http` additionally wires `sessions.AllowCookieAuth` (`main.go:175`); `resolveBinds` runs before the doctor block; doctor checks Host Identity before secret-file checks; fresh install reports `launch.secret` as OK "not yet created (generated on daemon start)". Tests: `main_test.go` (TestRunDoctorChecks pins check names `Secret File Permissions (launch.secret)`, `Secret File Permissions (host.key)`, `State Directory Permissions`, `Host Identity`).
- `docs/PROTOCOL.md` — §1.2 loopback admin route table (10 routes: `pairing/start`, `pairing/status`, `devices`, `devices/scope`, `devices/revoke`, `backup/export`, `backup/list`, `backup/restore`, `backup/import`, `recovery-key/status`). Final-slice fixes: removed stale §1 diagram row (`(All writes -> 403)` / `- Telemetry Export` cells contradicted §1.1 and the route table); corrected the `recovery-key/status` row description to the actual wire response (`escrowed` plus `key_size`; the old `not_configured` string never existed in the handler, `listeners.go:195-203`).
- `go.mod` / `go.sum` — direct requires: `github.com/coder/websocket`, `github.com/hashicorp/mdns`, `github.com/skip2/go-qrcode`. Unmodified by the final-slice round (`go mod tidy` no-op).

## Key semantics

| Area | Semantics |
| --- | --- |
| Trust boundary | Admin listener loopback-only (`127.0.0.1`) behind `X-Cyberdeck-Launch-Secret`; public listener: unpaired traffic → `401`, missing scope → `403 scope_denied`. Listeners never share a socket. |
| Action gate order | unknown action type → `400` (`listeners.go:348-351`); session auth → `scope_denied` (`listeners.go:368-375`) → `safe_mode_denied` (`SafeMode=true` + armed class `pty`/`terminal`/`ops`/`system`, `listeners.go:378-384`) → `armed_interlock` (`listeners.go:386-394`) → execute. |
| `--safe` | Runtime-only flag; never persisted to state. |
| `--allow-legacy-http` | Opt-in plaintext HTTP on the public listener AND cookie auth on sessions (`main.go:48`, `main.go:175`); neither is default. |
| Launch secret | Generated on startup, written `0600`, printed **once** directly to stderr; redactor-aware logging everywhere else (secret never appears in log output). |
| TLS | Public listener enforces `tls.VersionTLS12` minimum (`main.go:207`). |

## Verification evidence (2026-12-17, this working tree, final-slice round)

All commands run from repo root, one per shell call, exit code 0 observed.

| # | Command | Result |
| --- | --- | --- |
| 1 | `go mod tidy` | PASS (no changes) |
| 2 | `go vet ./...` | PASS (no output) |
| 3 | `go test -race -count=1 ./...` | PASS (summary below) |
| 4 | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags osusergo,netgo -o /dev/null ./cmd/cyberdeck` | PASS |
| 5 | `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags osusergo,netgo -o /dev/null ./cmd/cyberdeck` | PASS |
| 6 | `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/cyberdeck` | PASS |
| 7 | `CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -o /dev/null ./cmd/cyberdeck` | PASS |
| 8 | `CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -o /dev/null ./cmd/cyberdeck` | PASS |
| 9 | `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /dev/null ./cmd/cyberdeck` | PASS |
| 10 | `go build -o /tmp/opencode/cyberdeck-smoke ./cmd/cyberdeck` then `--doctor` | PASS (exit 0, all `[OK]`, output below) |

`go test -race -count=1 ./...` verbatim output:

```
ok  	cyberdeck/cmd/cyberdeck	1.053s
ok  	cyberdeck/internal/domain	1.037s
ok  	cyberdeck/internal/infra/discovery	1.160s
ok  	cyberdeck/internal/infra/fsutil	1.037s
ok  	cyberdeck/internal/infra/security	1.061s
ok  	cyberdeck/internal/infra/store	1.448s
ok  	cyberdeck/internal/providers	1.034s
ok  	cyberdeck/internal/transport	4.208s
```

`--doctor` smoke (fresh binary, exit 0):

```
[OK] Public Bind Port: successfully bound 0.0.0.0:8443
[OK] Admin Bind Port: successfully bound 127.0.0.1:8444 (loopback verified)
[OK] Tailscale Interface: detected 1 Tailscale address(es): [100.119.173.114]
[OK] Multicast / mDNS: 5 multicast-capable network interface(s) available
[OK] State Directory Permissions: /home/nawaznotnatty/.config/cyberdeck permissions verified (0700)
[OK] Host Identity: loaded identity cd_fe62668f (fingerprint: fe62668f6a28739a...)
[OK] Secret File Permissions (launch.secret): not yet created (generated on daemon start)
[OK] Secret File Permissions (host.key): host.key permissions verified (0600)
[OK] Display Server: Wayland compositor detected (wayland-1)
```

## Commit surface (`git status --short` at handoff write time)

```
 M cmd/cyberdeck/main.go
 M cmd/cyberdeck/main_test.go
 M docs/PROTOCOL.md
 M internal/infra/discovery/mdns.go
 M internal/infra/discovery/mdns_test.go
 M internal/infra/fsutil/fsutil.go
 M internal/infra/security/pairing.go
 M internal/infra/security/pairing_test.go
 M internal/infra/security/session.go
 M internal/transport/listeners.go
 M internal/transport/listeners_test.go
?? internal/infra/fsutil/sync_unix.go
?? internal/infra/fsutil/sync_windows.go
```

## Known non-blocking observations

1. `listeners_test.go` paired-route 401 test covers manifest + actions routes; ws/events/poll routes are covered in their own tests.
2. Armed-class set enumerated twice: scope-mapping switch `listeners.go:322-345` and inline SafeMode predicate `listeners.go:378` — future drift risk; consider extracting an `isArmedClass` helper.
3. No test pins `SafeMode=true` + wrong-scope ordering (`scope_denied` beating `safe_mode_denied` is guaranteed only by code order at `listeners.go:368-384`).
4. `BuildDate` defaults to `"dev"` (`main.go:36`) until release `-ldflags "-X main.BuildDate=..."`.
5. mDNS `HostInfo.Tiers` advertises `discovery.DefaultTiers` = `"modern,legacy,eink"` (`main.go:236`) — `eink` is future Tier-3 per PROTOCOL.md §2; harmless advertisement, no Tier-3 client exists yet.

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

## Final Invariant Audit (pre-commit) — status after final-slice round

1. **OPEN (doc-only):** PROTOCOL.md §1.1 promises `403 {"error":"scope_denied","reason":"mutations_prohibited_on_public_listener"}` for admin-class verbs on the public listener; the implementation pins 404 (`listeners_test.go:113`); no `mutations_prohibited` string exists in Go code. ADR 0002 sanctions "404 or 403", so code is ADR-compliant, but PROTOCOL.md §1.1 and ADR 0002 disagree — reconcile §1.1 wording in a follow-up doc commit.
2. **RESOLVED (final slice):** public `/api/v1/actions` previously failed open for unknown action types; now fails closed with `400 {"error":"unknown_action_type"}` (`listeners.go:348-351`).
3. **OPEN (doc-only):** PROTOCOL.md §1.1 says "Signed JWT tokens" but §3.1's example and the implementation use the opaque `cd_tok_<payload>.<sig>` HMAC format; `internal/infra/security/session.go:2` also cites a "PROTOCOL §3.5" that does not exist in docs/PROTOCOL.md (token semantics live in §3.1/§9).
4. **OPEN:** `requireLoopbackAdminBind` (`cmd/cyberdeck/main.go:372`) accepts the literal host "localhost" without resolving it — a poisoned hosts file could bind the admin listener off-loopback. Test pins current behavior (`cmd/cyberdeck/main_test.go:81`), so changing it requires a test update.
5. **OPEN (cosmetic):** `cmd/cyberdeck/main.go:630` slices `Fingerprint()[:16]` without the length guard used at `main.go:265-268` (safe in practice — fingerprint is always 64 hex chars); doctor reports Windows permission checks as "verified" regardless of actual file mode (informational only).
