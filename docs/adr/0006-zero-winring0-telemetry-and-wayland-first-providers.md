# ADR 0006: Zero-WinRing0 Telemetry and Wayland-First Providers

## Status

Accepted.

## Context

Cyberdeck's providers read the state of the machine they run on: CPU,
memory, network, disk, audio, media, input events, window focus, and — on
Linux — compositor state. The temptation, documented by every prior
"system dashboard" project, is to reach for whatever API gives the
*cleanest* numbers, even if that API is privileged or exotic:

- On **Windows**, that temptation is `WinRing0` (or similar kernel drivers):
  ring-0 access to CPU counters, PCIe config space, and raw performance
  registers. It is the difference between "97% accurate" and "0.1%
  accurate" — and it is also a kernel-mode driver installed on the
  operator's workstation, signed by a random vendor, updating
  independently of the app, and on AV's "why does a dashboard need
  ring-0?" list.
- On **Linux**, the temptation is X11-first window management (every
  example, every library, every tutorial is X11) even though the current
  operator fleet runs Wayland compositors, where X11 clients are either
  absent or running as compatibility islands.

Both temptations trade a *small, bounded, acceptable inaccuracy* for a
*large, unbounded, unacceptable trust/compatibility cost*.

## Decision

### Windows: user-mode telemetry only

1. **No ring-0.** No `WinRing0`, no kernel drivers of any vendor, no
   raw-performance-counter driver access, no WMI queries beyond the
   declared user-mode scope (`Win32_PerfFormattedData_*` counters,
   `GetSystemTimes`, PDH user-mode API). Full stop, forever — this is not a
   "for now".
2. **The declared telemetry surface is a closed table** (in
   `internal/providers`): CPU per-core %, memory working set, network
   rx/tx, disk queue, process list (own session only), audio device state,
   media session via the user-mode Session API, tray state via the shell
   COM user-mode APIs. If a metric is not in the table, it is not shipped,
   however interesting the number would be.
3. **Accuracy is a documented property, not a silent promise.** Each
   provider method documents its resolution and refresh ceiling on Windows
   (e.g., CPU per-core at 1 Hz via PDH; process memory at 1 Hz). UI must
   render with the provider's declared resolution, never interpolate as if
   it were higher fidelity.
4. **No raw registry reads** for telemetry. Configuration reads go through
   documented user-mode APIs or the host's own config file.
5. **PawnIO bridge option**: For specialized edge cases, an optional
   PawnIO bridge may be used to offload telemetry collection to a user-mode
   helper process, preserving the zero-ring-0 guarantee at the host binary
   level.

### Linux: Wayland-first, X11 as explicit fallback

1. **Provider selection order on Linux is Wayland, then X11, then
   fallback.** Window management, compositor state, and input providers
   probe for a Wayland compositor first (`WAYLAND_DISPLAY` present and the
   compositor exposes the required protocols); X11 is used only when
   there is no Wayland session at all.
2. **The X11 path is a compatibility fallback, not a default.** It is
   labeled as such in `doctor` output and in the provider manifest, and it
   is the first thing removed if a capability can be served by the Wayland
   path alone.
3. **Headless and non-compositor hosts are a first-class state**, not an
   error: providers report `available: false` with a reason code
   (`no_compositor`, `no_display`, `protocol_unsupported`), and the UI
   renders the corresponding empty state. `doctor` explains what would make
   the capability available.
4. **Wayland protocol use is minimal and declared.** The host connects to
   the compositor only for the specific protocols it declares in the
   provider manifest (e.g., `xdg-shell`, output management where exposed).
   No "grab the pointer" or global keylogging-style protocols; input
   providers on Linux read only what the operator's own desktop
   permissions expose, and `doctor` states the permission boundary.
5. **Optional SBC/edge hardware hooks** live in `cmd/cyberdeck-satellite`
   with explicit `--satellite-hardware` opt-in; these may use `/dev/uinput`
   and other device files but never WinRing0 or other kernel drivers.

## Consequences

- Positive: the Windows binary installs nothing but itself; AV vendors and
  the operator's own "why is this doing that?" audit both have an easy
  answer: user-mode counters only.
- Positive: on the current operator fleet (Wayland workstations), the
  window/compositor providers work out of the box; the X11 fallback exists
  for the one old box, labeled as legacy.
- Positive: `available: false + reason code` makes partial deployments
  legible instead of scary.
- Negative: Windows numbers are coarser than ring-0 would give them; a
  future operator who wants 0.1% CPU will not get it from this product, by
  design, and the UI will not pretend.
- Negative: the Wayland protocol surface moves slower than X11's
  historical one; new compositor capabilities may wait on protocol
    releases. Providers must be written against the *declared* protocol set
    and degrade cleanly when a compositor lacks one.
- Operational rule: a PR that adds a Windows telemetry source must paste
  the user-mode API it uses and its permission class; "driver", "ring-0",
  or "WMI raw query" in that paste is an automatic rejection
  (`AGENTS.md`, invariant 7).
- Operational rule: SBC/edge telemetry must live in `cmd/cyberdeck-satellite`
  with explicit opt-in and never in the main binary; kernel-mode drivers are
  prohibited by invariant 1 and 9.

## Compliance

- Enforcement point: `doctor` on Windows asserts no ring-0 dependency is
  present in the process's loaded-module list and prints the declared
  telemetry table; on Linux, `doctor` prints the provider selection order
  actually taken and the reason for each fallback.
- Review gate: the Windows telemetry source table in
  `internal/providers` is closed; adding a row requires naming the
  user-mode API and a note on its permission class.
- ADR binding: hard invariant (see `AGENTS.md`, invariants 1, 7, and, for the
  Linux provider-order half, the Wayland-first rule is a product invariant
  tracked in this ADR). Supersession for the ring-0 ban is not anticipated
  and would require a new ADR plus an operator-visible security note in the
  release notes.