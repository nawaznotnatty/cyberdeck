# ADR 0002: Dual-Listener Trust Boundary and ADB Isolation

## Status

Accepted.

## Context

Cyberdeck is reachable from two very different trust domains at once:

1. **The local operator**, at the keyboard, on the host itself (or over the
   operator's own LAN for their own devices).
2. **Remote and third-party clients** — phones, dashboards, other operators,
   and untrusted automation (agents, CI bots, Model Context Protocol
   clients) that may be compromised.

A single listener cannot express this split: every capability would either
be exposed to every client (dangerous — a compromised bot could rebind
widgets, pair new devices, or read raw telemetry) or denied to everyone
(useless — nobody could configure anything).

Additionally, the host exposes ADB-style device plumbing for connected
Android/edge devices (device attach/detach, logcat tails, forward rules).
ADB itself is a trust-raw surface on Android history; we do not want ADB
control reachable from the public side either.

## Decision

The host runs exactly **two listeners**, never one, never more:

- **Public listener** (bind address configurable, e.g. `0.0.0.0:8443` or
  `--bind-public`). Serves **read-only capability scopes only**: state
  snapshots, delta event streams (SSE), heartbeats, and the `GET` surface of
  the capability manifest. On Windows, ADB reverse (`adb reverse tcp:5037
  tcp:8443`) may route through the public listener for satellite bridging,
  but requires scope-gated access (`403 scope_denied` on unauthorized paths).
  Drop unpaired traffic immediately; no fallback to unauthenticated access.
  All mutating endpoints return `403 scope_denied` on this listener, no
  matter what token is presented.
- **Privileged loopback listener** (bound to `127.0.0.1` only, TLS with
  pinned client identity or the launch secret). Serves pairing, widget
  mutation, plugin IPC (`/plugin/v1`), ADB device control, telemetry
  export, and schedule writes.
- **Signed session tokens** for LAN HTTP fallback: tokens are short-lived JWT
  (default 15 min) bound to pinned identity and carry resolved scope set;
  unsigned tokens are rejected.
- **LOCKED -> ARMED interlock**: Pairing must complete and device must be
  verified before any privilege escalation; operators cannot bypass this
  flow.

Invariants:

- The two listeners are constructed separately in `cmd/cyberdeck` wiring;
  no shared mux, no shared handler set, no port-reuse trick.
- Authorization is enforced **at the listener layer** (scope is a property
  of the socket, not just the token) and **re-checked at every mutating
  handler**. A handler that mutates state must be able to prove which
  listener admitted the connection.
- Loopback authentication for the operator's own tooling uses the
  `X-Cyberdeck-Launch-Secret` header: a 256-bit secret generated at start,
  printed once to stderr and written to a `0600` local file, never to the
  public listener, never logged in full.
- ADB device control handlers exist only in the loopback handler set. The
  public listener has no route to them at all — not a 403, a 404.
- `--bind-public` without an operator-provided public scope profile starts
  the public listener in read-only mode and logs the active scope list.
  There is no "public full access" mode in the product.

## Consequences

- Positive: a compromised remote client's blast radius is a read-only
  snapshot; it cannot pair, mutate, or enumerate devices.
- Positive: the ADB surface inherits the loopback trust domain by
  construction — no per-handler ADB auth code to forget.
- Negative: operator tooling on remote machines must hop through an
  operator-owned tunnel to the loopback listener; this is documented and
  intentional, not a bug to fix.
- Negative: two listeners mean two TLS configs and two scopes to keep in
  sync in tests; the scope table is a single source of truth
  (`internal/domain`) referenced by both.
- Operational rule: any new mutating endpoint must first be registered in
  the scope table, then wired to the loopback listener set only. PRs that
  add a mutation route to the public handler set are rejected.

## Compliance

- Enforcement point: integration tests bind both listeners and assert
  (a) every mutating route returns `404` or `403` on the public listener,
  and (b) every public-scope route is reachable with a public-scope token.
- Review gate: a new HTTP route handler that calls a domain mutation
  function must appear in the loopback registration list in the same PR.
- ADR binding: hard invariant (see `AGENTS.md`, invariant 2). Supersession
  requires a new ADR with a threat-model delta.