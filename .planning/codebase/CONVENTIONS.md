---
last_mapped_commit: 25e12401ed921c97f24f89cb7b6bd55c69ad8476
last_mapped_at: 2026-12-22
---
# Coding Conventions

**Analysis Date:** 2026-12-22

## Naming Patterns

**Files:**
- Use `snake_case` for Go source files, tests, and platform splits: `internal/infra/fsutil/fsutil.go`, `internal/providers/feeds/git_status.go`, `internal/providers/feeds/git_status_test.go`, `internal/transport/filedrop_handler.go`.
- Use OS/build-tag suffixes for cross-platform implementations paired with `//go:build` headers on line 1:
  - `*_linux.go`, `*_windows.go`, `*_darwin.go` (e.g., `internal/providers/telemetry/telemetry_linux.go`, `internal/providers/audio/peak_windows.go`, `internal/providers/tray/tray_darwin.go`).
  - `*_unix.go` paired with `//go:build !windows` and `*_windows.go` paired with `//go:build windows` (e.g., `cmd/cyberdeck/root_unix.go`, `cmd/cyberdeck/root_windows.go`, `internal/providers/pty/pty_unix.go`).
  - `*_stub.go` for fallback/stub backends (e.g., `internal/providers/streamdeck/hid_stub.go`).
- Split additive feature extensions into `*_ext.go` files rather than bloating core files: `internal/domain/models_ext.go`, `internal/app/engine_ext.go`, `internal/infra/store/store_ext.go`, `internal/transport/eink_ext.go`, `internal/transport/routes_admin_ext.go`, `internal/transport/routes_public_ext.go`, `web/legacy/legacy_ext.ts`.
- Use `kebab-case` for TypeScript modules under `web/modern/` and `web/scripts/`: `web/modern/command-palette.ts`, `web/modern/editor-inspector.ts`, `web/modern/theme-studio.ts`, `web/modern/tiles/safety-switch-tile.ts`, `web/scripts/check-legacy-css.mjs`.
- Use `PascalCase` for Java classes in `clients/android/src/io/cyberdeck/kiosk/` and tests in `clients/android/tests/`: `MainActivity.java`, `OriginPin.java`, `KioskGesture.java`, `ProfileList.java`, `DiscoveredHost.java`, `OriginPinTest.java`, `KioskHelpersTest.java`.
- Use `snake_case` or `kebab-case` for shell scripts (existing mix: `scripts/check-version.sh`, `scripts/cyberdeck-mcp-bridge.sh`, `scripts/smoke_e2e.sh`, `scripts/verify_features.sh`).

**Functions:**
- Go: Exported functions and methods use `PascalCase`; package-private helpers use `camelCase`. Constructors follow `New`, `New<Type>`, or `Open<Type>` (`store.New`, `store.OpenMetricStore`, `security.NewRedactingHandler`, `transport.NewServer`, `fsutil.NewSandboxDir`).
- Go HTTP handlers on `*Server` use `handle<Resource>` (e.g., `handlePairRequest`, `handleArm`, `handleSaveDeck` in `internal/transport/auth_middleware.go` and `internal/transport/routes_public.go`).
- Go tests follow `Test<Subject>` and `TestContract<Invariant>` for architecture/policy contract checks (`TestContractLegacyES5GateRejectsES2015Tokens` in `internal/transport/es5gate_test.go`, `TestContractCIWorkflowInvariants` in `internal/releasecheck/contract_test.go`).
- TypeScript: Use `camelCase` for functions and factory constructors (`createAppStore`, `createTransportController`, `buildTile`, `patchTileNode`, `formatBytesPerSec`). Tile modules export `<name>TileRenderer` / `<name>TilesRenderer` and optional `paint<Name>Canvas`.
- Java: Use `camelCase` for static and instance methods (`effectivePort`, `isAllowedCleartextHost`, `extractHostSafe`, `cleartextWarningIfBlocked`).

**Variables:**
- Go: Use short `camelCase` locals (`st`, `ms`, `esc`, `id`, `sec`, `srv`, `ctx`, `cfg`, `err`) and descriptive `camelCase` struct fields. Module-level constants use `PascalCase` (exported) or `camelCase` (unexported), e.g., `LaunchSecretHeader` in `internal/infra/security/auth.go` and `redactedValue` in `internal/infra/security/redactor.go`.
- TypeScript (`web/modern/`): Use `const` by default and `let` only when reassigned (2,183 `const`/`let` declarations, 0 `var`).
- TypeScript (`web/legacy/` and shared `web/runtime/`): Author with `var` in `web/legacy/` (406 `var`, 0 `const`/`let`) and prefer ES5-safe `var`/function idioms in `web/runtime/` (202 `var`, 21 `const`/`let`). Module-level constant keys use `UPPER_SNAKE_CASE` (`TOKEN_KEY`, `THEME_KEY`, `THEME_PACK_KEY`, `MAX_NOTIFICATIONS`, `FLEET_DENSITY_KEY`).
- Java: Use `camelCase` for locals/fields and `UPPER_SNAKE_CASE` for constants (`ProfileList.MAX_PROFILES`).

**Types:**
- Go: Use `PascalCase` structs, interfaces, and typed string enums (`type Scope string` with `ScopeHUDView`, `ScopeTelemetryRead`, `ScopeOpsAdmin` in `internal/domain/models.go`). Name OS provider interfaces `<Domain>Provider` in `internal/providers/interfaces.go` (`TelemetryProvider`, `AudioProvider`, `AudioPeakProvider`). JSON struct tags use `camelCase` with `omitempty` on optional fields.
- Go sentinel errors use `Err<Reason>` (`ErrPairingRateLimited` in `internal/infra/security/pairing.go`, `ErrOverwriteConfirmRequired` in `internal/providers/streamdeck/marketplace.go`); typed errors use `Err<Condition>` (`ErrRing0Detected` in `internal/providers/telemetry/ring0_guard.go`).
- TypeScript: Use `PascalCase` for `interface` and `type` declarations (`Scope`, `WidgetType`, `MultiSpanWidget`, `TileContext`, `TileRenderer`, `TransportKind`) in `web/runtime/types.ts` and `web/modern/tiles/context.ts`. Mark context contract properties `readonly`.
- Java: Extract platform-independent logic into package-private `final class` helpers with private constructors (e.g., `final class OriginPin { private OriginPin() {} }` in `clients/android/src/io/cyberdeck/kiosk/OriginPin.java`).

## Code Style

**Formatting:**
- Formatting defaults live in `.editorconfig`: UTF-8, LF line endings (CRLF only for `*.bat`/`*.cmd`), final newline, trim trailing whitespace (disabled for `*.md`).
- Go (`*.go`): Tabs, display width 4. Strictly enforce with `gofmt -w cmd internal`; both `.githooks/pre-commit` and `.github/workflows/ci.yml` (`static-checks`) reject unformatted files.
- Web & configs (`*.ts`, `*.js`, `*.mjs`, `*.css`, `*.html`, `*.json`, `*.yml`, `*.xml`, `*.svg`, `*.sh`): 2-space indentation.
- Java & Python (`*.java`, `*.py`): 4-space indentation.
- No Prettier, Biome, ESLint, or `.golangci.yml` configuration exists in this repo.

**Linting & Static Gates:**
- Go: Run `go vet ./cmd/... ./internal/...`, `go mod verify`, and `govulncheck ./cmd/... ./internal/...`. Always scope Go commands to `./cmd/... ./internal/...` rather than `./...` at repo root (`CONTRIBUTING.md`).
- TypeScript (`web/tsconfig.json`): Strict type-checking via `npm --prefix web run typecheck` (`tsc --noEmit`):
  - `strict: true`
  - `target: "ES2020"`, `module: "ESNext"`, `moduleResolution: "bundler"`
  - `noEmit: true`, `skipLibCheck: true`
  - `noUnusedLocals: false`, `noUnusedParameters: false`
- Legacy ES5 JS gate (`web/scripts/build.mjs` and `web/package.json`):
  - Never rely on `tsc` or `esbuild` alone to emit ES5. Bundle `web/legacy/legacy.ts` via `esbuild` (`format: "iife"`, `target: ["es2015"]`), then transpile via `@babel/core` + `@babel/preset-env` (`sourceType: "script"`, `targets: { chrome: "30", ios: "9", safari: "9" }`, `useBuiltIns: false`, `modules: false`, `exclude: ["transform-typeof-symbol"]`).
  - Run `npm --prefix web run check:es5` (`es-check es5 dist/legacy/*.js`) after every build.
  - Note: project skill `.agents/skills/cyberdeck-es5-gate/SKILL.md` mentions `@swc/core` or `@babel/core`; the repo uses `@babel/core` in `web/package.json` and `web/scripts/build.mjs`.
  - Keep a Go-side backup scanner in `internal/transport/es5gate.go` (`CheckES5`) that rejects `const`, `let`, `=>`, template literals, `class`, `...`, `?.`, `??`, `async`/`await`, and `import`/`export` inside embedded `legacy/*.js`.
- Legacy CSS gate (`web/scripts/check-legacy-css.mjs`): Reject `display: grid`, `grid-template`, `aspect-ratio`, and `backdrop-filter` in `web/dist/legacy/styles.css`. Use `display: block`, `table`, `inline-block`, or `-webkit-flex` with `>= 48x48px` touch targets and zero CSS gradients/glassmorphism.
- Modern CSS (`web/modern/styles.css`): Define theme tokens as `:root` / `html[data-theme="..."]` CSS custom properties (`dark`, `light`, `braun`, `field`, `eink`). Stick to the industrial monochrome palette (`#000000`/`#0A0A0A`/`#141414`/`#2A2A2A`/`#F4F4F4` with `#D71921` crimson accent), zero gradients, zero glassmorphism, zero blur.
- Shell scripts: Check with `bash -n scripts/*.sh .githooks/pre-commit clients/android/build.sh` and `shellcheck --severity=error` (enforced in `.github/workflows/ci.yml`).
- Repo invariant audit (`.githooks/pre-commit` and `scripts/verify.sh`):
  - Ban `gorilla/websocket` (use `github.com/coder/websocket` with `IdleReadDeadline = ping_interval + pong_timeout`).
  - Ban `WinRing0` references and kernel-driver loads (guarded in Go by `telemetry.ValidateNoRing0` in `internal/providers/telemetry/ring0_guard.go`).
  - Ban `upx` in `.goreleaser.yml` and GitHub workflows.
  - Ban external CDN URLs (`cdn.`, `unpkg.com`, `cdn.jsdelivr.net`, `fonts.googleapis.com`, `fonts.gstatic.com`) in `web/modern`, `web/legacy`, and `web/runtime` (enforced in `.github/workflows/ci.yml`).
  - Enforce cross-artifact SemVer parity via `scripts/check-version.sh` across `cmd/cyberdeck/main.go`, `cmd/cyberdeck-satellite/main.go`, `cmd/cyberdeck/winres/winres.json`, `web/package.json`, `web/package-lock.json`, `clients/android/AndroidManifest.xml`, and F-Droid changelog (`<= 500` chars). Never hardcode a SemVer literal in `internal/mcp/server.go`; use `s.version`.
  - Follow `.githooks/pre-commit` secret filename and content blocking (`git config core.hooksPath .githooks`).
- Android Java (`clients/android/build.sh`): Compile with `javac -source 8 -target 8` against `android-35/android.jar` and dex with `d8 --min-api 19`. Zero AndroidX dependencies; pure Android Framework APIs only.

## Import Organization

**Go import order (enforced idiomatically across `cmd/` and `internal/`):**
1. Standard library packages (alphabetical; blank imports such as `_ "image/jpeg"` kept inline with stdlib as in `cmd/cyberdeck/main.go`).
2. Blank line.
3. Module-internal (`github.com/nawaznotnatty/cyberdeck/...`) and third-party packages sorted alphabetically by `gofmt`/import path (e.g., `github.com/coder/websocket`, `github.com/nawaznotnatty/cyberdeck/internal/...`, `github.com/pion/webrtc/v4` in `internal/transport/server_test.go`).

**TypeScript import order:**
1. Relative imports from `../runtime/` (or `../../runtime/` inside `web/modern/tiles/`).
2. Relative sibling/parent imports from `./` or `../`, grouped alphabetically (e.g., `web/modern/app.ts` and `web/modern/tiles/registry.ts`).
3. No path aliases exist in `web/tsconfig.json`; always use explicit extensionless relative paths.

**Java import order:**
1. Standard `java.*` imports sorted alphabetically (`java.security.MessageDigest`, `java.util.Locale`).

## Error Handling

**Go patterns (`.agents/skills/golang-patterns/SKILL.md` + observed code):**
- Wrap contextual errors with `fmt.Errorf("action: %w", err)` (162 occurrences across `cmd/` and `internal/`).
  ```go
  if err := os.MkdirAll(stateDir, 0o700); err != nil {
      return nil, fmt.Errorf("create state dir: %w", err)
  }
  ```
- Inspect sentinel and typed errors with `errors.Is` / `errors.As` (79 occurrences). Example from `internal/transport/auth_middleware.go`:
  ```go
  usedQR, ok, rateErr := s.pairing.ValidatePINOrToken(remoteHost, body.PIN, body.PairToken)
  if errors.Is(rateErr, security.ErrPairingRateLimited) {
      w.Header().Set("Retry-After", "30")
      WriteError(w, http.StatusTooManyRequests, rateErr.Error())
      return
  }
  ```
- Return `(value, error)` explicitly; never ignore returned errors on `Close`, `Sync`, `Flush`, or `Rename` in durable writes. Follow the atomic persistence pattern in `internal/infra/fsutil/fsutil.go` (`WriteFileAtomic`):
  ```go
  // temp file -> chmod -> write -> fsync -> close -> atomic rename -> best-effort dir fsync
  defer func() {
      if !keep {
          _ = os.Remove(tmpName)
      }
  }()
  ```
- Bound untrusted HTTP JSON bodies with `io.LimitReader(r.Body, ...)` before decoding (`internal/transport/auth_middleware.go`).
- Respond with consistent JSON envelopes via `WriteJSON`, `WriteError`, and `WriteErrorCode` in `internal/transport/idempotency.go`:
  ```go
  func WriteErrorCode(w http.ResponseWriter, status int, code, msg string) {
      WriteJSON(w, status, map[string]string{
          "error": msg,
          "code":  code,
      })
  }
  ```
- Return explicit non-zero exit codes from `run*Cmd` / `runDaemonMain` functions in `cmd/cyberdeck/main.go` and pass them to `os.Exit(...)` in `main()`.
- Propagate `context.Context` as the first argument on blocking, I/O, and provider methods (`internal/providers/interfaces.go`).
- Protect shared mutable state with explicit `sync.Mutex`/`sync.RWMutex` fields on owning structs (no hidden global mutable state).

**TypeScript patterns:**
- Use Node-style error-first callbacks `(err: Error | null, status: number, data: any) => void` in `web/runtime/client.ts` (keeps `web/runtime/` and `web/legacy/` free of `Promise`/`async`/`await` polyfill bloat).
- Wrap `localStorage` and optional native bridge (`window.CyberdeckNative`) accesses in narrow `try { ... } catch (_e) {}` blocks (`web/legacy/legacy.ts`).
- Check `xhr.status === 401` centrally in `CyberdeckClient.handleJSONResponse` to trigger `onUnauthorized()` and route back to pairing.
- Prefix unused catch/parameter variables with `_` (e.g., `_e`).

**Java patterns:**
- Guard all inputs against `null`, whitespace, and malformed partial strings (especially `TextWatcher` inputs like incomplete IPv6 literals) without throwing exceptions (`OriginPin.extractHostSafe` and `OriginPin.cleartextWarningIfBlocked` in `clients/android/src/io/cyberdeck/kiosk/OriginPin.java`).

## Logging

**Framework:** Go standard library `log/slog` exclusively. Zero `console.log`/`warn`/`error`/`debug` calls exist anywhere in `web/runtime/`, `web/modern/`, or `web/legacy/`.

**Patterns:**
- Wrap every `slog.Handler` with `security.NewRedactingHandler(...)` (`internal/infra/security/redactor.go`) before calling `slog.SetDefault(logger)` — done in `cmd/cyberdeck/main.go` and `cmd/cyberdeck-satellite/main.go`:
  ```go
  logger := slog.New(security.NewRedactingHandler(
      slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}),
  ))
  slog.SetDefault(logger)
  ```
- Accept `*slog.Logger` in stateful component constructors and fall back to `slog.Default()` when `nil` (`internal/providers/mirror/webrtc.go`, `internal/providers/tray/tray.go`, `internal/providers/streamdeck/manager.go`).
- Never log raw secrets, PINs, tokens, recovery keys, `Authorization`/`Cookie` headers, URL userinfo passwords, or clipboard contents. `RedactingHandler` scrubs sensitive keys (`token`, `secret`, `pin`, `password`, `authorization`, `cookie`, `credential`, `session`, `fleet_cred*`, `recovery`, etc.) plus inline `Bearer`/`Basic`, `key=value`, and URL userinfo patterns to `[REDACTED]`.
- Emit structured key-value attributes (`logger.Warn("feeds provider init failed", "error", err)`), not interpolated format strings.

## Comments

**When to Comment:**
- Document non-obvious invariants, security boundaries, and browser/OS constraints (e.g., why TLS uses ECDSA P-256 instead of Ed25519 in `internal/infra/security/auth.go`, why `IdleReadDeadline` must be `ping_interval + pong_timeout` in `internal/transport/server.go`, why `internal/transport/static/` preserves `.gitkeep` in `web/scripts/build.mjs`).
- Mark major test sections concisely (e.g., `// --- Synthetic HID Backend for deterministic unit tests ---` in `internal/providers/streamdeck/streamdeck_test.go`).
- Avoid `TODO`/`FIXME`/`HACK`/`XXX` comments — none currently exist in `cmd/`, `internal/`, `web/`, or `clients/android/src/`.

**Doc Comments (GoDoc / JSDoc / Javadoc):**
- Go: Write single-line or short multi-line `// SymbolName ...` doc comments on exported types, constants, functions, and packages (e.g., `// Package fsutil provides ...` in `internal/infra/fsutil/fsutil.go`).
- TypeScript: Use brief `/** ... */` JSDoc blocks for core cross-tier classes such as `CyberdeckClient` in `web/runtime/client.ts`; skip verbose parameter tags when TypeScript signatures are self-documenting.
- Java: Use concise `/** ... */` Javadoc blocks on classes and non-trivial helper methods explaining Android API-level constraints and edge cases (`OriginPin.java`, `OriginPinTest.java`).

## Function Design

**Size & Modularity:**
- Split large packages into cohesive files by responsibility rather than monolithic files (e.g., `internal/transport/` separates `server.go`, `auth_middleware.go`, `idempotency.go`, `routes_admin.go`, `routes_public.go`, `stream_handlers.go`, `filedrop_handler.go`, `pty_handler.go`, `fleet_proxy.go`).
- Keep `web/modern/tiles/` to one renderer module per widget or widget family (`dial-tile.ts`, `beacon-tile.ts`, `safety-switch-tile.ts`).
- Keep `web/modern/styles.css` (2,815 lines) and `web/legacy/legacy_ext.ts` (1,536 lines) focused on CSS tokens/rules and legacy widget parity respectively; avoid adding unrelated logic there.

**Parameters:**
- Go: Pass `context.Context` first on blocking/I/O methods. Group server/component settings into a `Config` struct (`transport.Config`, `feeds.Config`, `mirror.WebRTCManagerConfig`) rather than long positional parameter lists.
- TypeScript: Pass a single `TileContext` (`{ state, actions, meta }`) into every tile renderer's `build(w, ctx)` and optional `patch(el, w, ctx)` (`web/modern/tiles/context.ts`). Pass option bags (`ClientOptions`) to constructors.
- Keep `web/legacy/` compatible with Android 4.4 / iOS 9 by avoiding modern DOM/Web APIs like `fetch`, `RTCPeerConnection`, and `Promise` (verified in `scripts/verify_features.sh`).

**Return Values:**
- Go: Return concrete structs or small interfaces plus `error`; return `bool` from `patch(...)` in tile renderers to indicate in-place DOM updates vs full rebuild (`web/modern/tiles/registry.ts`).
- Go: Never return raw secrets in unauthenticated HTTP responses or HTML shells (e.g., `/admin/v1/ui` and `--emit-mcp-config` omit `launch.secret`).

## Module Design

**Exports:**
- Go: Keep domain logic pure in `internal/domain/` with zero OS or network imports. Invert OS dependencies through small interfaces in `internal/providers/interfaces.go` (plus optional capability extension interfaces like `AudioPeakProvider`).
- Go: Isolate security/persistence/discovery primitives in `internal/infra/`. Keep `internal/transport/` decoupled from `internal/app/` via callback fields on `Server` (e.g., `OnTelemetry`, `OnListApproval`, `OnInjectInput`).
- TypeScript: Use named exports exclusively (`export function`, `export interface`, `export class`, `export type`); avoid default exports.
- Java: Keep helper classes package-private (`final class`) inside `io.cyberdeck.kiosk` so `MainActivity` and JVM unit tests share exact behavior without exposing public library surface.

**Barrel Files:**
- Do **not** use barrel files (`index.ts`/`index.js`) in `web/`. Import directly from the concrete module path.
- In `web/modern/tiles/registry.ts`, explicitly register every `TileRenderer` with `registerRenderer(...)` and wire canvas painting inside `paintTileCanvases(...)`.

## Commit & Workflow Conventions

- Follow **Conventional Commits**: `feat:`, `fix:`, `perf:`, `refactor:`, `security:`, `docs:`, `ci:`, `chore:`, `test:` (`CONTRIBUTING.md`).
- Project-local agent rules in `.agents/skills/` define domain gates (`golang-patterns`, `golang-testing`, `cyberdeck-es5-gate`, `cyberdeck-zero-cgo`, `tdd-workflow`, `go-build`, `go-review`, `security-review`).
- Build outputs in `web/dist/` are synced directly into `internal/transport/static/` by `web/scripts/build.mjs` for `//go:embed`.

---

*Convention analysis: 2026-12-22*
