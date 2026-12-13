# ADR 0005: Three-Tier Progressive Client and ES5 CI Gate

## Status

Accepted.

## Context

A Cyberdeck deployment contains at least three very different clients at
once:

1. **Tier 1 — Native operator UI.** The primary surface on the operator's
   workstation: full-featured, live 10 Hz delta streams, drag-drop widget
   layout, pairing screens, plugin console.
2. **Tier 2 — Modern browser.** Any evergreen browser on LAN or via tunnel:
   live streams (SSE/WebSocket), layout editing, everything except the
   native-only conveniences.
3. **Tier 3 — Legacy browser.** The kiosk box in the corner of the lab runs
   a browser that is two or three versions behind and will not be updated
   because it is air-gapped from the patch channel. It still has to show
   the status wall: state, deltas, the occasional approval prompt.

The failure we are designing against is not "modern browsers are slow" —
it is "the kiosk silently degrades to a blank page and nobody notices for
two weeks because it is on a shelf."

The candidate approach was a single bundle with graceful `try/catch`
degradation. Rejected: degradation by runtime exception is invisible in
CI, depends on the runtime to fail the *same* way across browsers, and has
no compile-time answer to "is ES2015 syntax in this bundle?" The same
question has broken real deployments in this space: a single `const` or
arrow function in a hot path, shipped, and the kiosk died silently.

## Decision

1. **Three explicit client tiers**, declared in the capability manifest
   (ADR 0003 scope: `client.tier` is a first-class client property, one of
   `modern`, `legacy`, `eink`). The server serves tier-appropriate
   endpoints: Tier 3 clients never receive WebSocket offers, only SSE (and
   a long-poll XHR fallback if SSE is unavailable).
2. **The Tier 3 bundle is a separate, smaller build target** with its own
   dependency closure. It is not "the main bundle minus a feature flag".
   The Tier 3 build pipeline runs its own minification with an ES5 target.
3. **The ES5 CI gate is a hard release gate, not a lint warning.**
   - After the Tier 3 bundle is built, CI parses the bundle (all of it,
     including inlined vendor code) with an ES5-only parser. **Any ES2015+
     syntax token — `let`, `const`, arrow functions, template literals,
     `class`, spread, optional chaining, nullish coalescing, generators,
     async, destructuring, `import`/`export` — fails the build.**
   - The gate runs on every PR that touches the Tier 3 source or any
     dependency it bundles, and on every release candidate, on all four
     target OS runners (the gate is about the bundle, not the host, but it
     runs everywhere so a runner-only flake is caught as a release-blocker,
     not a CI curiosity).
   - The gate output (file + line + token) is attached to the failed job.
4. **No runtime-degradation as the only safety net.** Tier 3 code may
   feature-detect *at the entry point* (SSE vs. long-poll) and log the
   chosen transport, but it does not `try/catch` its way through syntax
   differences that should not exist, because the gate ensures they don't.
5. **Tier promotion is explicit.** If a kiosk fleet is upgraded, the
   operator promotes the client record to `modern` in the pairing UI; the
   server then offers the richer endpoints. There is no automatic
   "sniff your browser and guess."
6. **ES5 tooling**: Ban `tsc`/`esbuild` for ES5 downleveling; use SWC or Babel
   combined with `es-check` for ES5 syntax verification. The `es-check`
   result is the authoritative gate output.
7. **Tier 3 endpoints**: Served via `/api/render/frame.png` and `/api/display`
   for e-ink screens; static frame generation with schedule & lock/sleep dimming
   schema.

## Consequences

- Positive: the answer to "will the kiosk die?" is a CI job, not a field
  incident. The blank-kiosk failure mode becomes a red build instead of a
  silent shelf.
- Positive: the Tier 3 bundle stays small (no layout editor, no drag-drop,
  no plugin console) because those features are a different build target,
  not a flag.
- Negative: two web bundles to maintain; dependency upgrades must be
  vetted against the Tier 3 gate (the gate makes this cheap — it fails
  loudly at PR time, not at deploy time).
- Negative: feature parity between tiers is explicitly *not* a goal; the
  tier feature matrix lives in `docs/PROTOCOL.md` and changes only by
  ADR-amendment, not by "this browser probably supports it".
- Operational rule: a PR that adds a dependency used by the Tier 3 bundle
  must run and paste the ES5 gate output; a dependency whose minified form
  contains ES2015+ syntax is not Tier-3-compatible and must be replaced or
  pre-transpiled with its transpiled artifact pinned.

## Compliance

- Enforcement point: CI job `es5-gate` (release-blocking) parses the built
  Tier 3 bundle with an ES5-only parser and fails on any ES2015+ token;
  the job is listed in the release checklist and cannot be skipped via
  labels or matrix tricks.
- Review gate: any change to the Tier 3 build config (target, parser,
  minifier version) is treated as a gate change and requires a sign-off
  note in the PR; downgrading the gate is a hard-invariant violation
  (`AGENTS.md`, invariant 5).
- ADR binding: the gate may be made *stricter* (e.g., ES5.1 minus eval)
  without a new ADR; it may not be relaxed without one.