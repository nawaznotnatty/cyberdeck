# ADR 0003: TOFU Pinning and Per-Client Capability Scopes

## Status

Accepted.

## Context

After a client (phone, dashboard, MCP agent, satellite) pairs with the host
for the first time, the host must trust it for the lifetime of the deployment
without a certificate authority. Operators are field engineers, not PKI
admins: there is no CA, no CRL, no OCSP responder, and no "just rotate the
enterprise certs" path.

The candidate identity models:

- **Shared-secret tokens** (one long-lived bearer token per deployment):
  simplest, but one leak compromises every client role, and tokens cannot
  express *who* a client is or *what* it may do.
- **mTLS with a private CA**: correct cryptography, wrong operational model —
  key ceremony per device, revocation plumbing, and CA key custody on a
  laptop that gets lost.
- **TOFU (trust-on-first-use) with per-client Ed25519 identity + explicit
  capability scopes**: the first pairing pins the client's public key;
  subsequent sessions are authenticated by signature; every pinned client
  carries a scope set that is enforced on every request.

Cyberdeck's threat model assumes the public listener is reachable by
adversaries and that individual clients will be compromised independently
(bot token stolen, phone rooted). A flat-trust model fails that model.

## Decision

Identity and authorization are decoupled from the transport:

1. **Identity: Ed25519 TOFU pin.**
   - At pairing, the client generates an Ed25519 keypair. The host stores a
     `pinned identity` record: `{ deviceID, pubkey, pinnedAt, pairingScope,
     lastSeenAt }`. The deviceID is a SHA-256 over the pubkey (base64url,
     first 16 bytes, hex) — a stable fingerprint the operator sees in the
     pairing UI.
   - Every subsequent handshake proves possession of the private key
     (signature over a fresh host nonce). A pubkey change for a pinned
     deviceID is **not** re-pinned automatically: the pairing must be
     re-confirmed with the 6-digit PIN (or the operator explicitly
     re-pairs). Silent re-pinning is a security bug.
   - Pin store is a `0600` file (`pairing.json` or equivalent) on the host;
     it is the single source of truth and is never exposed via any listener.
2. **Authorization: explicit capability scopes, no full access.**
   - A scope is a string of the form `<area>.<action>` with 9 canonical scopes:
     - `hud:view` — read-only HUD state
     - `telemetry:read` — read-only telemetry channels
     - `macros:exec` — execute saved macros
     - `audio:write` — modify audio session volume/mute
     - `input:pointer` — synthesize mouse movements/clicks
     - `input:keyboard` — synthesize keyboard input
     - `mirror:view` — view mirror/camera feeds (read-only)
     - `terminal:pty` — open PTY sessions
     - `ops:admin` — administrative operations, device management
   - There is no `*`, no `admin`, no "full access" scope in the grammar.
     The scope table is a closed set defined in `internal/domain`; an
     unknown scope string is a parse error, not a permission.
   - **Default non-owner pairing grants**: `hud:view` + `telemetry:read`
   - All scope strings are validated against `ValidScopes` map at parse time.
   - Scopes are intersected with the listener's own ceiling (ADR 0002): a
     client holding `input:pointer` on the public listener still gets
     `403 scope_denied`.
3. **Session tokens** are short-lived (default 15 min), bound to the pinned
   identity, and carry the resolved scope set as a claim. Tokens are opaque
   server-side entries; the server is the only interpreter.
4. **Revocation** is per-device: the operator un-pairs (removes the pin
   record), which invalidates all outstanding tokens for that identity
   immediately.

## Consequences

- Positive: no CA, no ceremony; a phone pairs in under a minute; each
  compromised client is contained to its scope set.
- Positive: the closed scope grammar makes over-broad grants impossible to
  express, and the listener ceiling gives defense in depth.
- Positive: default non-owner scopes (hud:view + telemetry:read) provide
  immediate utility without operator intervention.
- Negative: TOFU means the *first* pairing is a trust decision carried by
  the 6-digit PIN over the operator's presence; a MITM on the very first
  pairing window is possible by design. Mitigation: PIN confirmation
  requires the operator at the host, and the pairing screen shows the full
  deviceID fingerprint to compare out-of-band (printed on the client's QR).
- Negative: scope set changes require host-side writes (loopback only);
  there is no self-escalation path by construction.
- Operational rule: adding a new scope string requires updating the closed
  table in `internal/domain` and a test that enumerates the table; the CI
  test that asserts "no handler references an unknown scope" must pass.

## Compliance

- Enforcement point: unit tests prove (a) a changed pubkey for a pinned
  deviceID is rejected until re-confirmed, (b) every scope string in the
  system is in the closed table, (c) a token from a public-listener session
  cannot exercise a write scope.
- Review gate: any new endpoint must name its required scope in the route
  registration; "no scope required" is only permitted for
  `health`, `version`, and the read-only snapshot routes on the public
  listener.
- ADR binding: hard invariant (see `AGENTS.md`, invariant 3). Supersession
  requires a new ADR with a migration plan for existing pin stores.