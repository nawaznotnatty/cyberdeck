# AGENTS.md — Cyberdeck Engineering Standards

## Non-Negotiable Invariants

These are hard constraints. A change that violates any of them is a broken change,
regardless of test results.

1. **Pure Go, no cgo.** The host binary and every satellite must build with
   `CGO_ENABLED=0` and cross-compile statically for `linux/amd64`, `linux/arm64`,
   `windows/amd64`, and `darwin/arm64`. No cgo, no native libs, no CGO fallbacks.
2. **Dual-listener trust boundary is inviolable.** The Loopback Admin Listener
   (`127.0.0.1`, gated by `X-Cyberdeck-Launch-Secret`) exclusively handles
   host-admin mutations (pairing approval, device revocation, capability scope
   edits, backup export/import/restore, recovery-key escrow, plugin install,
   `/plugin/v1` IPC, MCP). The Public Network Listener terminates ALL remote
   clients and ALL Android `adb reverse` tunnels, drops unpaired traffic
   immediately, and executes scope-gated interactive actions (`macros:exec`,
   `audio:write`, `input:pointer`, `input:keyboard`, `terminal:pty`,
   `ops:admin`), returning `403 scope_denied` when a client lacks the required
   scope. The listeners must never share one socket, and no flag may collapse
   the two listeners into one socket.
3. **TOFU pinning with per-client capability scopes.** Every client identity is
   pinned on first pairing (Ed25519) and carries an explicit capability scope.
   There is no "full access" token. Unscoped or over-broad tokens are a defect.
4. **No arbitrary code execution on the host.** Widget feedback is evaluated by
   the cached-expression evaluator against a bounded variable model only.
   Plugins talk to the host exclusively over the `/plugin/v1` IPC protocol with
   per-plugin scopes. No `eval`-style host hooks, no shell-out from expressions.
5. **ES5 CI gate must stay green.** The legacy (Tier 2) client bundle must pass
   the ES5 syntax verification gate in CI. Do not "temporarily" disable, skip,
   or lower the gate. ES2015+ syntax in the Tier 2 bundle is a broken build.
6. **`gorilla/websocket` is prohibited.** Do not add, import, or vendor it
    (deprecated maintenance burden). Use the project-sanctioned maintained pure-Go
    WebSocket implementation (`github.com/coder/websocket`) for both host and satellite paths.
7. **No `WinRing0` or any ring-0 telemetry.** Windows telemetry uses user-mode
   permitted APIs only. No kernel-mode drivers, no raw registry access, no
   WMI queries that leak beyond the declared scope.
8. **No direct root execution on Linux/Unix.** The binary refuses to run with
   `euid == 0` unless the operator explicitly passes `--allow-root`. No code,
   script, or packaging step may bypass this check or default to root.
9. **No UPX on Windows.** Windows artifacts must never be UPX-packed (reliable
   AV false-positive surface). Size reduction is done at build time, not pack
   time, and only with tools that do not alter binary fingerprints unpredictably.
10. **Atomic Persistence & Redacted Logging.** All state mutations follow the
    validate -> update domain model -> atomic temp file + fsync + rename ->
    update runtime cache -> broadcast delta event pattern. Secrets are auto-
    redacted in all logs (no raw tokens, keys, or passwords in stdout/stderr).

## Architectural Boundaries

```
cmd/cyberdeck/            CLI entrypoint only: flags, root guard, wiring.
internal/domain/          Pure types: no I/O, no HTTP, no side effects.
internal/providers/       Provider interfaces only; implementations are
                          platform adapters behind the interfaces.
docs/adr/                 Append-only decision records; new decisions get a
                          new number, never a rewrite of a past one.
docs/PROTOCOL.md          Single source of truth for the v1 wire contract.
```

- `internal/domain` imports nothing outside stdlib.
- `internal/providers` may import `internal/domain` but nothing else internal.
- CLI wiring in `cmd/` is the only place that constructs providers and
  listeners; packages never build their own network sockets.
- Public vs. loopback authorization is enforced at the listener layer and
  re-checked at every handler that mutates state.

## Verification Commands

Run all of these before reporting any change as complete; all must pass:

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
