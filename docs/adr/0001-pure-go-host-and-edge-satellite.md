# ADR 0001: Pure Go Host and Edge Satellite

## Status

Accepted.

## Context

Cyberdeck ships as a single-operator mission-control surface: one host process
on the operator's workstation, plus optional "satellite" processes on edge
machines (phones-as-satellites, kiosk boxes, lab nodes). The operator base
spans Linux workstations, a Windows lab bench, and Apple Silicon Macs, and it
is deployed by non-DevOps field engineers who expect one file, no runtime
install.

The candidate designs were:

- **Go with cgo bindings** to platform APIs (libX11/Wayland C clients, Win32
  helpers, CoreAudio). Highest fidelity, but breaks static cross-compilation,
  inflates the binary with shared-object dependencies, and forces per-OS
  symbol-table maintenance.
- **Go, cgo-free, with pure-Go platform clients** (D-Bus over `unix` syscalls,
  Win32 via `golang.org/x/sys/windows`, Wayland via pure-Go protocol buffers
  over a Unix socket). Static, cross-compilable, reproducible.
- **A polyglot host** (Rust core + JS shell). Rejected outright: two toolchains,
  two supply chains, and a native boundary that cannot be cross-compiled
  cleanly for all four target triples.

The deployment target matrix is fixed: `linux/amd64`, `linux/arm64`,
`windows/amd64`, `darwin/arm64`. Every one of these must be produced from a
single source tree with no host-specific build steps.

## Decision

The host and every satellite are pure Go binaries built with `CGO_ENABLED=0`.

- All platform access goes through `internal/providers` interfaces
  implemented on top of `os`, `net`, `syscall`-safe `golang.org/x/sys/*`,
  pure-Go D-Bus/Wayland protocol code, and Win32 syscalls via
  `golang.org/x/sys/windows`. No cgo, ever.
- The release pipeline cross-compiles all four target triples from one
  commit. A release that cannot be produced by
  `CGO_ENABLED=0 GOOS=<os> GOARCH=<arch> go build ./cmd/cyberdeck` is not a
  release.
- Satellites are the same binary with a `--satellite` role; there is no
  separate satellite language or build.
- **Optional rooted/SBC hardware hooks** live in `cmd/cyberdeck-satellite` and are
  explicitly opt-in via `--satellite-hardware` flag; they never live in the
  main `cmd/cyberdeck` binary. Root execution is still blocked by invariant 8
  unless explicitly allowed via `--allow-root` and `--satellite-hardware`.
- If a required platform capability is genuinely unavailable in pure Go on a
  target (e.g., some exotic audio path), the provider degrades to its
  documented fallback for that OS rather than introducing cgo.

## Consequences

- Positive: one binary per OS, trivially reproducible, no DLL/dylib
  shipping, no per-OS symbol pinning, CI can cross-verify all four targets
  on any runner.
- Positive: the threat surface shrinks — no dynamically linked native code
  in the operator's workstation process.
- Negative: some platform features are coarser than native equivalents
  (Wayland compositors must be addressed via protocol buffers over the
  socket; Windows window enumeration is via `user32` syscalls, not COM).
  Providers must document their fidelity ceiling per OS.
- Negative: `golang.org/x/sys` becomes a load-bearing dependency; its
  version is pinned and reviewed like code.
- Operational rule: any PR that introduces a cgo import, a `.c` file, a
  cgo directive, or a build tag requiring a C toolchain is rejected at
  review without exception.

## Compliance

- Enforcement point: CI builds all four target triples with `CGO_ENABLED=0`
  and fails on any linker requirement of a shared library.
- Review gate: `rg -n 'import "C"' --glob '*.go'` must return nothing in any
  code path; `go list -deps` output for the final binary must contain no
  `cgo`.
- ADR binding: this decision is a hard invariant (see `AGENTS.md`, invariant
  1). Changing it requires a new ADR that supersedes this one with an
  explicit transition plan.
