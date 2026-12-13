# ADR 0004: Cached-Feedback Expression and Plugin Protocol

## Status

Accepted.

## Context

Widgets on a Cyberdeck page react: a CPU gauge turns red above 80%, a
deploy badge flips on a feed event, an approval button appears when a
condition holds. The design question is *where* and *how* that reactivity
executes, because two prior products in this space failed on exactly this
axis: one shipped JS-in-HTML widgets (arbitrary host code), the other
shipped a no-code rule builder (operators wrote 40 rules per widget).

Constraints:

- The host must never execute widget-supplied code (invariant 4).
- Operators are field engineers: the expression must be a one-liner they can
  read out loud, not a rule tree.
- Feedback updates are frequent (telemetry deltas at up to 10 Hz per
  provider); re-evaluating from source text on every delta is too slow and
  too allocation-heavy for a long-running process.
- Plugins (long-running sidecars that do real work: deploy, query, actuate)
  need a bounded, scoped IPC channel — not a file-drop, not raw HTTP with
  a shared secret, not an in-process hook.

## Decision

### Feedback: bounded expressions with a cached compiled form

1. **Expression grammar** is a small, fixed arithmetic/boolean DSL over
   named variables (widget local vars + telemetry channel references):
   comparisons, `&&`, `||`, `!`, ternaries, numeric/string ops, and a fixed
   function table (`min`, `max`, `clamp`, `now`, `age`, `contains`). No
   closures, no indexing, no assignments, no control flow beyond the
   ternary, no function definitions, no imports. The grammar is a constant
   of the product, defined once in `internal/domain`.
2. **Compilation is cached.** On load and on any mutation of the expression
   text or its variable set, the host parses + type-checks the expression
   into an internal AST and *pins* the compiled value in a cache keyed by a
   hash of `(expression, varTypes)`. Steady-state deltas hit the cache: the
   evaluator walks the AST with the new variable values. Text re-parsing in
   the hot path is a bug.
3. **Bounded variable model.** An expression can only reference variables
   that exist in the widget's declared `vars` + `bindings`. A reference to
   anything else is a compile-time error surfaced to the operator in the
   widget editor, not a runtime panic. There is no way for an expression to
   name a host resource, an environment variable, or a process handle.
4. **Evaluation failure is loud and safe.** A runtime type mismatch or
   overflow marks the widget `feedback_error` (visible in the UI and the
   event stream) and stops evaluating that binding until the operator
   fixes the expression. It never falls back to "default behavior"
   silently.

### Plugins: `/plugin/v1` IPC with per-plugin scopes

1. A plugin is a separate process (any language) that speaks the
   `/plugin/v1` message protocol defined in `docs/PROTOCOL.md` — JSON
   messages over the loopback listener (or a dedicated loopback unix
   socket), one multiplexed stream per plugin process.
2. **Context auth on every message.** Every plugin message carries a
   context object `{ device, page, widgetId }` identifying *what* it is
   acting on, and the host checks it against the plugin's grant: a plugin
   scoped to page `ops` cannot address `widgetId`s on page `home`. The
   grant is issued at plugin registration (loopback-only), per plugin
   scope (`plugins.invoke.<pluginID>` in ADR 0003).
3. **Method surface is closed.** RPC methods are a fixed table
   (`telemetry.query`, `tile.setStatus`, `request.approval`,
   `action.trigger`, `state.snapshot`) defined in the protocol doc. An
   unknown method name is a protocol error with a connection-level
   penalty (N violations → disconnect), not a 404-and-continue.
4. **No stdio, no file drop, no shared directory.** The IPC stream is the
   only channel. Plugin crash = stream close = host marks the plugin
   `unavailable` and its widgets `stale`.

## Consequences

- Positive: operators write `cpu > 80 ? "red" : "ok"` and are done; the
  hot path is an AST walk; a malicious widget file can express nothing the
  operator could not have typed themselves.
- Positive: a compromised plugin can only touch the `{device, page,
  widgetId}` cells it was granted; it cannot enumerate or act elsewhere.
- Negative: the DSL is intentionally weak — operators wanting real logic
  write a plugin, which is the intended escape hatch and the intended cost.
- Negative: the expression cache must be invalidated on every mutation
  path; the cache is owned by the domain layer with explicit
  `Invalidate(widgetID)` calls so no handler can mutate state through a
  different route and miss it.
- Operational rule: adding a function to the expression table requires a
  boundedness argument in the PR description (finite domain, no I/O, no
  allocation beyond one value) and a test for each argument-type edge.

## Compliance

- Enforcement point: property-based tests fuzz the expression parser with
  hostile inputs (asserting parse errors, never panics); integration tests
  assert an out-of-scope plugin message is rejected with `ctx_denied` and
  counted toward the disconnect penalty.
- Review gate: any PR touching the evaluator must show the cache-invalidation
  path for every mutation it introduces; "we'll invalidate later" is a
  rejection reason.
- ADR binding: hard invariant (see `AGENTS.md`, invariant 4). Supersession
  (e.g., moving to a sandboxed interpreter) requires a new ADR plus a
  migration for existing widget expressions.
