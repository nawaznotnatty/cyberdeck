---
last_mapped_commit: 25e12401ed921c97f24f89cb7b6bd55c69ad8476
last_mapped_at: 2026-12-22
---
# Testing Patterns

**Analysis Date:** 2026-12-22

## Test Framework

**Runner:**
- **Go:** Standard library `testing` package (`go test`, Go `1.27.5` per `go.mod`). Zero third-party assertion or mocking packages.
- **Web / TypeScript:** No JS/TS unit test runner (no Vitest, Jest, Playwright, or `*.test.ts`/`*.spec.ts` files). Verification relies on `tsc --noEmit`, `esbuild` + Babel ES5 build, `es-check es5`, `web/scripts/check-legacy-css.mjs`, and Go/shell E2E checks against built assets.
- **Android / Java:** Dependency-free standalone JVM `main()` test classes in `clients/android/tests/` using a private `check(boolean, String)` helper that throws `AssertionError`. No JUnit, Gradle, or Robolectric.
- **E2E & Feature Verification:** Bash scripts embedding `curl`, `node`, and inline `python3` stdlib HTTP/crypto checks (`scripts/smoke_e2e.sh`, `scripts/verify_features.sh`).

**Assertion Library:**
- Go: Standard `t.Fatalf`, `t.Errorf`, `t.Fatal` with explicit contextual failure messages (`got %v, want %v`).
- Java: Custom `private static void check(boolean cond, String msg)` throwing `AssertionError("FAIL: " + msg)`.
- E2E scripts: Python `assert` statements and shell status-code checks (`[[ "$CODE" == "401" ]]`).

**Run Commands:**
```bash
# Run all Go tests with race detector (matches CI and scripts/verify.sh)
CYBERDECK_REQUIRE_EMBEDDED_WEB=1 go test -race -count=1 ./cmd/... ./internal/...

# Run a single package or test
go test -race -count=1 -v -run TestDualListenerIsolationAndScopes ./internal/transport/...

# Coverage profile and summary (matches CI verify job)
go test -race -count=1 -coverprofile=coverage.out ./cmd/... ./internal/...
go tool cover -func=coverage.out | tail -n 1

# Web type-check, build, strict ES5 check, and legacy CSS gate
npm --prefix web run verify

# Full master verification gate (invariants, version parity, web, vet, -race tests, 8 cross-builds, smoke E2E)
./scripts/verify.sh

# Extended 20-feature verification suite (R1-R7, --demo matrix, CLI subcommands)
./scripts/verify_features.sh

# Live E2E smoke test against a built binary
./scripts/smoke_e2e.sh /path/to/cyberdeck

# Standalone Android JVM helper tests (not yet wired into CI/verify.sh)
TMP_JVM="$(mktemp -d)"
javac -source 8 -target 8 -d "$TMP_JVM" \
  clients/android/src/io/cyberdeck/kiosk/OriginPin.java \
  clients/android/src/io/cyberdeck/kiosk/DiscoveredHost.java \
  clients/android/src/io/cyberdeck/kiosk/KioskGesture.java \
  clients/android/src/io/cyberdeck/kiosk/ProfileList.java \
  clients/android/tests/OriginPinTest.java \
  clients/android/tests/KioskHelpersTest.java
java -cp "$TMP_JVM" io.cyberdeck.kiosk.OriginPinTest
java -cp "$TMP_JVM" io.cyberdeck.kiosk.KioskHelpersTest
rm -rf "$TMP_JVM"
```

Always scope Go test commands to `./cmd/... ./internal/...`, never `./...` at repo root (`CONTRIBUTING.md`).

## Test File Organization

**Location:**
- Go tests are co-located alongside source files inside the same package directory (44 `*_test.go` files across 26 packages; 203 `func Test*` functions).
- Android JVM tests live separately under `clients/android/tests/` so `d8` never packages test classes into the APK (`clients/android/build.sh` compiles only `src/` and `build/gen/`).
- Live system/E2E verification scripts live in `scripts/`.

**Naming:**
- Go: `<module>_test.go` (`models_test.go`, `fsutil_test.go`, `server_test.go`, `es5gate_test.go`). Platform-specific tests use `<module>_linux_test.go` with `//go:build linux` on line 1 (`internal/providers/audio/audio_linux_test.go`, `internal/providers/audio/peak_test.go`, `internal/providers/input/input_linux_test.go`, `internal/providers/window/window_linux_test.go`).
- Go test package declaration: Use white-box `package <pkg>` by default (43 of 44 test files). Use black-box `package <pkg>_test` only when testing cross-package public contracts to avoid import cycles (`internal/satellite/client_test.go` uses `package satellite_test`).
- Contract tests: Prefix invariant/policy/config contract tests with `TestContract` (`internal/releasecheck/contract_test.go`, `internal/transport/es5gate_test.go`).
- Java: `<Target>Test.java` (`OriginPinTest.java`, `KioskHelpersTest.java`).

**Structure:**
```text
cmd/
  cyberdeck/              # cli_test.go, root_test.go
  cyberdeck-satellite/    # main_test.go
internal/
  domain/                 # models_test.go, templates_test.go, theme_test.go
  app/                    # doctor_test.go, engine_test.go, engine_ext_test.go, expr_cache_test.go
  infra/{discovery,fsutil,hooks,security,store}/  # *_test.go co-located
  integrations/{mqtt,obs}/                         # client_test.go
  mcp/                    # server_test.go
  plugins/                # host_test.go
  providers/*/            # unit tests + //go:build linux hardware smoke tests
  releasecheck/           # contract_test.go (repo-wide CI/release/doc invariants)
  satellite/              # client_test.go (package satellite_test)
  transport/              # server_test.go, features_test.go, es5gate_test.go, eink*_test.go, filedrop_handler_test.go, firmware_test.go
clients/android/tests/    # OriginPinTest.java, KioskHelpersTest.java
scripts/                  # smoke_e2e.sh, verify_features.sh, verify.sh
```

## Test Structure

**Suite Organization (table-driven + parallel subtests):**
Use `t.Parallel()` at the top of isolated tests (226 calls across `cmd/` and `internal/`), `t.Run(...)` subtests, and loop-variable capture (`tc := tc`) inside parallel table loops. Example from `internal/transport/es5gate_test.go`:
```go
func TestContractLegacyES5GateRejectsES2015Tokens(t *testing.T) {
	t.Parallel()
	badSnippets := []struct {
		name string
		code string
	}{
		{"const", "var a = 1;\nconst b = 2;\n"},
		{"arrow", "var fn = function() { return 1; };\nvar bad = (x) => x + 1;\n"},
	}

	for _, tc := range badSnippets {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			vs := CheckES5("bad.js", tc.code)
			if len(vs) == 0 {
				t.Fatalf("CheckES5 failed to reject ES2015+ construct %q in:\n%s", tc.name, tc.code)
			}
			if vs[0].File != "bad.js" || vs[0].Line < 1 || vs[0].Token == "" {
				t.Fatalf("violation missing file/line/token metadata: %+v", vs[0])
			}
		})
	}
}
```

**Patterns:**
- **Setup helpers:** Mark shared test helpers with `t.Helper()` and return a `cleanup func()` closure to be deferred by callers (`startTestServer` in `internal/transport/server_test.go`, `startTLSServerForSatellite` in `internal/satellite/client_test.go`, `issuePairedTestDevice` and `armTestDevice` in `internal/transport/features_test.go`, `callMCP` in `internal/mcp/server_test.go`, `runGitTestCmd` in `internal/providers/feeds/git_status_test.go`).
- **Filesystem isolation:** Always use `t.TempDir()` (89 occurrences) for state directories, SQLite databases, atomic stores, launch secrets, backups, and symlink sandbox tests (`internal/infra/fsutil/fsutil_test.go`, `internal/infra/store/store_test.go`).
- **Network isolation:** Bind real dual-listener HTTP/TLS/WS servers to ephemeral loopback ports (`127.0.0.1:0`) and use `httptest.NewServer` / `httptest.NewRecorder` (105 `httptest.` references).
- **Teardown:** Close `http.Response.Body`, SQLite metric stores, UDP sockets, and plugin hosts; cancel server contexts and wait on `<-done` before returning from `cleanup()` to prevent goroutine leaks under `-race`.
- **Mandatory failure paths (`.agents/skills/golang-testing/SKILL.md`):** Explicitly assert missing launch secrets (`401`), unpaired public requests (`401`), public access to admin/MCP routes (`404`), insufficient scopes (`403`), unarmed `ops:admin`/`terminal:pty`/transitive `highRisk` macro execution (`403`), replayed QR tokens (`401`), path traversal/symlink escapes, crash-safe atomic write integrity (no leftover `.cyberdeck-tmp-*` files), log redaction, and unsubscribe leak cleanup (`TestFeedbackSubscribeUnsubscribeLeakFree` in `internal/app/engine_test.go`).
- **Conditional skipping:** Use `t.Skip` only for unavailable external host capabilities or bare checkouts lacking built web assets:
  - Missing `git` binary (`internal/providers/feeds/git_status_test.go`).
  - Missing PulseAudio/PipeWire session socket (`internal/providers/audio/audio_linux_test.go`, `internal/providers/audio/peak_test.go`).
  - Missing embedded `static/legacy/legacy.js` or `static/app/index.html` (`requireOrSkipEmbeddedWeb` in `internal/transport/es5gate_test.go`) — turned into a hard `t.Fatalf` when `CYBERDECK_REQUIRE_EMBEDDED_WEB=1` or `CI=true`.

**Java Test Pattern (`clients/android/tests/OriginPinTest.java`):**
```java
public final class OriginPinTest {
    private static void check(boolean cond, String msg) {
        if (!cond) {
            throw new AssertionError("FAIL: " + msg);
        }
    }

    public static void main(String[] args) throws Exception {
        check(OriginPin.isAllowedCleartextHost("127.0.0.1"), "loopback ip");
        check(!OriginPin.isAllowedCleartextHost("192.168.1.50"), "lan rejected");
        System.out.println("PASS: OriginPinTest (all assertions passed)");
    }
}
```

## Mocking

**Framework:** None. Use small, hand-written fakes and stubs implementing interfaces in `internal/providers/interfaces.go` and package-local interfaces.

**Observed test doubles:**
- `internal/providers/mirror/mjpeg_test.go`: `fakeMirror`
- `internal/providers/calendar/calendar_test.go`: `stubResolver`
- `internal/providers/streamdeck/hid_stub.go`: `stubBackend` and `internal/providers/streamdeck/streamdeck_test.go`: `syntheticHIDDevice` (channel-backed `Read`/`Write`/`SendFeatureReport`/`Close`)
- `internal/app/doctor_test.go`: `stubTelemetryProvider`
- `internal/app/engine_test.go`: `fakeFeeds`, `fakeMirror`, `fakeAudioProvider`
- `internal/app/engine_ext_test.go`: `fakeAudioWithPeak`, `fakeInputRec`, `fakeWindowRec`
- `internal/transport/filedrop_handler_test.go`: `stubDropProvider`
- `internal/transport/server_test.go`: `fakeTestMirrorProvider`

**Patterns:**
```go
type fakeMirror struct {
	data []byte
	err  error
}

func (f fakeMirror) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: f.err == nil, Backend: "fake"}
}
func (f fakeMirror) Displays() []string { return []string{"test-0"} }
func (f fakeMirror) CaptureJPEG(ctx context.Context, maxW, quality int) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.data, nil
}
```

- **Protocol integration fakes:** Stand up real local `httptest.NewServer` WebSocket endpoints implementing the wire protocol (e.g., OBS v5 `opHello`/`opIdentify`/`opRequest`/`opEvent` handshake in `internal/integrations/obs/client_test.go` using `github.com/coder/websocket`).
- **Subprocess helper pattern:** Re-exec the test binary gated by an env var (`CYBERDECK_WATCH_HELPER=1`, `CYBERDECK_DEMO_SUBPROCESS=1`) in `TestWatchHelperProcess` (`cmd/cyberdeck/cli_test.go`) to verify CLI subprocess exit codes and stdout/stderr capture without external binaries.
- **Silent logger in unit tests:** Pass `slog.New(slog.NewTextHandler(io.Discard, nil))` when log output is not under test (`cmd/cyberdeck/cli_test.go`), or wrap `bytes.Buffer` with `security.NewRedactingHandler(slog.NewJSONHandler(&buf, nil))` when asserting redaction (`internal/infra/security/security_test.go`).

**What to Mock:**
- OS/hardware boundaries (audio sinks, input injection, active window focus, display capture, HID devices, external DNS/HTTP resolvers).
- External third-party daemons (OBS WebSocket server, MQTT broker, remote CalDAV endpoints).

**What NOT to Mock:**
- `internal/domain/` validation and projection logic.
- `internal/infra/fsutil/` atomic writes and symlink sandboxes (use real `t.TempDir()` + `os.Symlink`).
- `internal/infra/store/` JSON persistence, backup pruning, and `modernc.org/sqlite` metrics DB.
- `internal/infra/security/` Ed25519/ECDSA TLS identity, HMAC signing, `LaunchSecret`, `ArmManager`, `PairManager`, and `RedactingHandler`.
- `internal/transport/` dual-listener routing, HTTP middleware, WebSocket hub, and embedded static file serving.

## Fixtures and Factories

**Test Data:**
- Construct valid objects inline via local factory closures (`valid := func() *Deck { ... }` in `internal/domain/models_test.go`) and mutate single fields per table case.
- Synthesize binary fixtures programmatically in memory (`image/png`, `image/jpeg`, `archive/zip`, `crypto/ed25519` keys) rather than checking binary fixture blobs into git (`internal/transport/server_test.go`, `internal/providers/streamdeck/streamdeck_test.go`, `internal/plugins/host_test.go`, `scripts/verify_features.sh`).
- Build temporary git repos on demand with `t.TempDir()` + `exec.Command("git", ...)` (`internal/providers/feeds/git_status_test.go`).
- Write test `launch.secret` files with `0o600` permissions via `writeTestLaunchSecret` (`cmd/cyberdeck/cli_test.go`).

**Location:**
- No shared `testdata/` directory exists; fixtures are self-contained inside each `*_test.go` file or generated in `t.TempDir()`.

## Coverage

**Requirements:** None enforced (no minimum percentage gate in CI).

**View Coverage:**
```bash
go test -race -count=1 -coverprofile=coverage.out ./cmd/... ./internal/...
go tool cover -func=coverage.out
```

CI (`.github/workflows/ci.yml`, `verify` job) uploads `coverage.out` as artifact `go-coverage` (14-day retention) and appends the total statement coverage line to `$GITHUB_STEP_SUMMARY`.

**Measured Statement Coverage Snapshot (2026-12-22, `go test -count=1 -cover ./cmd/... ./internal/...` on linux/amd64):**

| Package | Coverage | Notes |
| --- | --- | --- |
| `internal/domain` | 85.8% | Pure models, validation, templates, themes |
| `internal/integrations/obs` | 85.5% | Mock OBS WebSocket server tests |
| `internal/infra/hooks` | 84.2% | Hook installer tests |
| `internal/providers/network` | 82.5% | WoL tests |
| `internal/plugins` | 82.0% | Queue, safe mode, Ed25519 signing |
| `internal/providers/feeds` | 79.5% | Clipboard/drop/radar/git status |
| `internal/mcp` | 77.2% | JSON-RPC tools & approval timeouts |
| `internal/providers/telemetry` | 76.4% | Telemetry + Ring0 guard |
| `internal/integrations/mqtt` | 76.3% | MQTT client tests |
| `internal/infra/security` | 75.9% | Auth, pairing, HMAC, redactor, logring |
| `internal/providers/calendar` | 75.1% | Calendar/ICS tests |
| `internal/satellite` | 72.3% | Black-box TLS satellite tests |
| `internal/providers/mirror` | 72.0% | Crop, MJPEG, WebRTC tests |
| `internal/transport` | 71.7% | Largest suite (44 `Test*` funcs) |
| `internal/infra/fsutil` | 71.4% | Atomic writes & symlink sandbox |
| `internal/providers/streamdeck` | 70.6% | Synthetic HID + marketplace zip |
| `internal/infra/discovery` | 70.4% | Tailscale filter, mDNS, QR |
| `internal/app` | 61.5% | Engine, expressions, feedbacks, doctor (20 `Test*` funcs) |
| `internal/infra/store` | 61.5% | Atomic JSON store, SQLite metrics, escrow |
| `internal/providers/demo` | 59.4% | Synthetic demo provider |
| `internal/providers/audio` | 55.9% | Linux tests skip without PulseAudio/PipeWire |
| `cmd/cyberdeck` | 44.0% | CLI helpers, demo loop, root guard |
| `cmd/cyberdeck-satellite` | 28.9% | Hardware/sysfs/sinkhole daemon |
| `internal/providers/window` | 19.8% | Linux session-dependent |
| `internal/providers/input` | 4.0% | Minimal Linux tests |
| `internal/providers/media` | 0.0% | No test files |
| `internal/providers/pty` | 0.0% | No test files |
| `internal/providers/tray` | 0.0% | No test files |
| `internal/providers` | no tests | Interface definitions only |
| `internal/releasecheck` | no stmts | Contract test package only |

## Test Types

**Unit Tests:**
- Pure domain validation, scope normalization, template merging, theme validation (`internal/domain/`).
- Expression evaluation, cycle detection, rate limiting, collector refcount cleanup (`internal/app/`).
- Atomic writes, symlink escape guards, redaction regexes, HMAC signing, pairing rate limits (`internal/infra/`).
- ES5 lexical scanner (`internal/transport/es5gate_test.go`), Ring0 module denylist (`internal/providers/telemetry/ring0_guard_test.go`), CI/GoReleaser/README contract checks (`internal/releasecheck/contract_test.go`).
- Android pure-Java helpers (`clients/android/tests/OriginPinTest.java`, `clients/android/tests/KioskHelpersTest.java`). Note: these are currently **not** invoked by `scripts/verify.sh`, `clients/android/build.sh`, or `.github/workflows/ci.yml`.

**Integration Tests:**
- Full dual-listener server lifecycle (`startTestServer` in `internal/transport/server_test.go`, `internal/transport/features_test.go`) exercising auth middleware, scope gates, ARM interlocks, pairing replay rejection, plugin Ed25519 manifest registration, Stream Deck `.sdProfile` zip import, E-Ink PNG rendering/ETag/304, file drop, and OTA firmware upload/SHA-256 verification.
- Black-box TLS satellite pairing and streaming (`internal/satellite/client_test.go`).
- Loopback JSON-RPC MCP tool calls and concurrent approval resolution (`internal/mcp/server_test.go`).
- Mock WebSocket integration for OBS (`internal/integrations/obs/client_test.go`).

**E2E Tests:**
- `scripts/smoke_e2e.sh` (invoked by `scripts/verify.sh` step 6): launches compiled `cyberdeck-linux-amd64 --headless --allow-legacy-http`, checks `launch.secret` mode `0600`, verifies `/admin/v1/ui` does not leak secrets, tests dual-listener `401`/`404`, QR replay rejection, least-privilege guest blocks, E-Ink `<= 90 KB` PNG + magic bytes + `nosniff`, live MCP -> WebSocket/SSE/XHR poll propagation via Node, and `/app/` + `/legacy/` HTTP `200`.
- `scripts/verify_features.sh` (invoked by CI `verify` job): validates `--emit-mcp-config`, R1 (WebRTC signaling + zero WebRTC refs in `legacy.js`), R2 (E-Ink 4 layouts + `dirty_rects` + `304`), R3 (starter templates + ARMED merge/replace guard), R4 (OpenSSL Ed25519 plugin manifest signing), R5 (audio profiles), R6 (Stream Deck zip import + sandboxed icons), R7 (TRMNL local OTA firmware), `scripts/cyberdeck-mcp-bridge.sh` zero-secret round-trip, live `--demo` API matrix, and `status --short` / `install-hooks --dry-run` / `watch` CLI subcommands.
- No browser automation E2E tests (e.g., Playwright/Puppeteer) exist.

**Benchmarks / Fuzzing / Examples:**
- None (`Benchmark*`, `Fuzz*`, and `Example*` functions are absent across `cmd/` and `internal/`).

## Common Patterns

**Deterministic Polling (no blind `time.Sleep`):**
Poll with a short `time.NewTicker` and bounded `deadline` (`internal/transport/server_test.go`, `internal/mcp/server_test.go`):
```go
poll := time.NewTicker(5 * time.Millisecond)
defer poll.Stop()
deadline := time.Now().Add(3 * time.Second)
for time.Now().Before(deadline) {
	if srv.AdminAddr() != "" && srv.PublicAddr() != "" {
		break
	}
	<-poll.C
}
if srv.AdminAddr() == "" || srv.PublicAddr() == "" {
	cancel()
	t.Fatal("server listeners failed to start")
}
```

**Async Event Synchronization:**
Use buffered channels (`done := make(chan QueuedMessage, 2)`) paired with `select` and `time.After(2 * time.Second)` (`internal/plugins/host_test.go`).

**Error & Boundary Testing:**
Test invalid/malformed inputs, missing credentials, wrong scopes, wrong devices, expired tokens, tampered signatures, and replayed one-time tokens in the same suite as the happy path (e.g., `TestArmManager` and `TestPairingOneTimeQRAndRateLimit` in `internal/infra/security/security_test.go`, `TestSandboxDirSymlinkedRootAndTraversalGuards` in `internal/infra/fsutil/fsutil_test.go`, `TestValidateNoRing0` in `internal/providers/telemetry/ring0_guard_test.go`).

**CI Pipeline Gates (`.github/workflows/ci.yml`):**
All 6 parallel jobs feed into the required `ci-gate` job:
1. `static-checks`: `gofmt -l cmd internal`, `go mod verify`, `bash -n` + `shellcheck --severity=error`, `scripts/check-version.sh`, zero external CDN grep.
2. `web-quality`: `npm --prefix web ci`, `npm --prefix web run verify`, bundle size report, `npm --prefix web audit --audit-level=high`.
3. `security-audit`: `govulncheck ./cmd/... ./internal/...`.
4. `goreleaser-check`: `goreleaser check`.
5. `verify`: `./scripts/verify.sh`, `./scripts/verify_features.sh`, `-race -coverprofile=coverage.out`, upload `go-coverage`.
6. `android-apk`: Docker build of `clients/android/`, `apksigner verify --verbose`, SHA-256 checksum, upload `cyberdeck-kiosk-apk`.

---

*Testing analysis: 2026-12-22*
