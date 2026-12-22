---
last_mapped_commit: 25e12401ed921c97f24f89cb7b6bd55c69ad8476
last_mapped_at: 2026-12-22
---
<!-- refreshed: 2026-12-22 -->
# Codebase Concerns

**Analysis Date:** 2026-12-22

## Tech Debt

**Monolithic Source Files & CSS:**
- Issue: Several core files exceed 800–2,800 lines, mixing unrelated responsibilities (routing, rendering, state mutation, and inline HTML/CSS/JS).
- Files: `web/modern/styles.css` (2,815 lines), `web/legacy/legacy_ext.ts` (1,536 lines), `internal/app/engine_commands.go` (1,325 lines), `clients/android/src/io/cyberdeck/kiosk/MainActivity.java` (1,270 lines), `internal/domain/templates.go` (1,157 lines), `web/modern/transport.ts` (1,147 lines), `internal/providers/streamdeck/marketplace.go` (1,074 lines), `cmd/cyberdeck/main.go` (1,048 lines), `internal/transport/eink.go` (1,045 lines), `internal/transport/routes_public.go` (1,007 lines), `internal/transport/admin_ui.go` (966 lines).
- Impact: Higher merge-conflict risk, harder review/scoping, and slower incremental navigation when updating transport routes, legacy UI widgets, or Android lifecycle logic.
- Fix approach: Split `web/modern/styles.css` into layered CSS partials bundled by `web/scripts/build.mjs`, extract inline HTML/JS from `internal/transport/admin_ui.go` and `internal/transport/onboarding.go` into embedded static assets, decompose `cmd/cyberdeck/main.go` hook wiring into `internal/bootstrap/`, and split `MainActivity.java` into dedicated discovery, bridge, and WebView controller classes.

**Frontend Typing & Silent Error Swallowing:**
- Issue: Frontend TypeScript contains 88 `any` annotations/casts and 30+ empty `catch (_e) {}` blocks across modern and legacy codebases.
- Files: `web/modern/store.ts`, `web/modern/transport.ts`, `web/modern/ops-panel.ts`, `web/modern/modals.ts`, `web/modern/native-bridge.ts`, `web/modern/tiles/content-tiles.ts`, `web/modern/tiles/input-tiles.ts`, `web/modern/tiles/visual-matrix-tiles.ts`, `web/legacy/legacy.ts`, `web/legacy/legacy_ext.ts`.
- Impact: Runtime failures (storage quota errors, WebSocket close/parse errors, WebRTC teardown failures, native bridge exceptions) disappear without telemetry, toast feedback, or debug logging.
- Fix approach: Replace `any` usages with discriminated union types from `web/runtime/types.ts`, add a bounded debug logger helper for non-fatal catches, and surface actionable errors for user-triggered actions.

**Unchecked Errors & Dead/Stale Code in Go Packages:**
- Issue: Several Go handlers discard error returns or retain dead blank assignments and obsolete comments.
- Files: `internal/transport/stream_handlers.go:30,156` (ignores `security.RandomHex(8)` error, allowing empty session ID collisions), `internal/transport/stream_handlers.go:161,171,177` (ignores `fmt.Fprintf` write errors in SSE loop), `internal/app/engine.go:224` (ignores `e.metrics.Record` error), `internal/providers/mirror/mirror_linux.go:77-79` (unused `_ = image.Rect`, `_ = bytes.Buffer{}`, `_ = jpeg.Options{}`), `internal/transport/server.go:155` and `internal/transport/routes_public.go:286` (stale milestone comments).
- Impact: Silent failure modes on RNG/I/O errors and unnecessary cognitive noise during maintenance.
- Fix approach: Check and log/fail on `RandomHex` and SSE write errors, log throttled `metrics.Record` failures, remove dead blank assignments in `mirror_linux.go`, and clean up stale milestone comments.

**Dual Deck Lock & Inconsistent `If-Match` Serialization:**
- Issue: `Server.deckMu` guards `handleSaveDeck`, `handleTemplatesApply`, and `handleStreamDeckImport`, but `handleAudioProfilePut`, `handleAudioProfileDelete`, and `saveEscrowedDeckConfig` mutate the deck via `s.store.UpdateDeck` without holding `s.deckMu`.
- Files: `internal/transport/routes_public.go:331,499,602,709,905`, `internal/transport/routes_admin_ext.go:207`, `internal/infra/store/store.go:106-125`.
- Impact: Concurrent audio profile or integration config updates can interleave between an `If-Match` ETag check and `SaveDeck` inside `Server`, bypassing optimistic concurrency protection.
- Fix approach: Move `If-Match` precondition checks inside `store.UpdateDeck` (single `deckMu` critical section) and remove the redundant outer `Server.deckMu`.

**Unbatched Per-Write SQLite Pruning:**
- Issue: Both `MetricStore.Record` and `MetricStore.RecordAgentUsage` execute `DELETE FROM ... WHERE ts < ?` synchronously on every insert, and `metrics.db` never enables `auto_vacuum` or runs periodic compaction.
- Files: `internal/infra/store/metrics.go:126-127`, `internal/infra/store/metrics_agent.go:132-133`.
- Impact: Unnecessary write amplification every 2 seconds on SD cards/SSDs and unbounded SQLite file-size growth on disk even after rows are deleted.
- Fix approach: Prune on a coarse timer (e.g., hourly or every N inserts) and configure `PRAGMA auto_vacuum=INCREMENTAL` with periodic `PRAGMA incremental_vacuum` during maintenance.

**Android Release Signing Uses Ephemeral Debug Keystore:**
- Issue: Both CI and the production release workflow invoke `clients/android/build.sh` without setting `KEYSTORE_PATH`, `KEYSTORE_PASS`, or `KEY_ALIAS`, causing every published APK to be signed with a freshly generated debug keystore using a static default password.
- Files: `clients/android/build.sh:66-91`, `.github/workflows/ci.yml:170`, `.github/workflows/release.yml:55`.
- Impact: Users cannot upgrade `cyberdeck-kiosk.apk` in place across releases because the signing certificate changes on every build, and debug-signed APKs lack release key provenance.
- Fix approach: Provision a persistent release keystore in CI secrets for `.github/workflows/release.yml`, fail release builds when `KEYSTORE_PATH` is unset, and reserve the fallback debug keystore strictly for local dev builds.

**Hardcoded Default Local DNS Probe:**
- Issue: `feeds.New` and `Provider.SetServiceProbes` fall back to `tcp://127.0.0.1:53` whenever no probes are configured.
- Files: `internal/providers/feeds/feeds.go:71-75,119-123`.
- Impact: False-positive red "down" alerts on workstations without a local stub resolver listening on port 53.
- Fix approach: Default to an empty probe list and render an explicit "No probes configured" state in the Service Radar UI.

**Windows GUI Subsystem Detaches CLI Stdout/Stderr:**
- Issue: GoReleaser builds Windows binaries with `-H=windowsgui`.
- Files: `.goreleaser.yml:33`.
- Impact: Invoking CLI subcommands (`--version`, `--doctor`, `--emit-mcp-config`, `status`, `watch`, `install-hooks`) from `cmd.exe` or PowerShell suppresses or detaches terminal output.
- Fix approach: Ship a companion console-subsystem binary or attach parent console handles (`AttachConsole(ATTACH_PARENT_PROCESS)`) before writing CLI output on Windows.

**Unpinned `govulncheck` & Unverified Cross-Platform Signing:**
- Issue: CI and release workflows run `go install golang.org/x/vuln/cmd/govulncheck@latest` (floating version), and GoReleaser only cosign-signs `checksums.txt` without Windows Authenticode or macOS codesign/notarization.
- Files: `.github/workflows/ci.yml:102`, `.github/workflows/release.yml:47`, `.goreleaser.yml:88-96`.
- Impact: Non-reproducible vulnerability scans if an upstream `govulncheck` release changes behavior, and SmartScreen / Gatekeeper warnings for end users on Windows and macOS.
- Fix approach: Pin `govulncheck` to an explicit release tag and document or wire optional Authenticode/notarization secrets into `.goreleaser.yml`.

## Known Bugs

**Stale WebSocket Device Scopes After Admin Scope Revocation:**
- Symptoms: A paired client with an already-open `/api/v1/ws` session continues executing commands under its original scopes even after an operator removes those scopes via `POST /admin/v1/devices/{id}/scopes`.
- Files: `internal/transport/stream_handlers.go:19,126`, `internal/transport/routes_admin.go:177`, `internal/transport/hub.go:132-140`.
- Trigger: Connect a client over `/api/v1/ws` with `macros:exec` or `ops:admin`, revoke that scope on the Loopback Admin listener (without deleting the device), and send a command over the existing WebSocket.
- Workaround: Revoke/delete the entire device (`DELETE /admin/v1/devices/{id}`) to force disconnect, or disconnect the WebSocket manually. Fix by reading live scopes from `sess` (under lock) or `s.store.GetDevice` inside `handleWS` before invoking `s.OnCommand`, or disconnecting the device on scope downgrade.

**Linux Input Provider Reports Available on Wayland Portal But Fails Every `Inject()` Call:**
- Symptoms: `input.Provider.Capability().Available` returns `true` with backend `wayland-portal-remotedesktop`, yet every pointer/keyboard injection fails with `"input injection unavailable (wayland-portal-remotedesktop)"`—and `ydotool`/`xdotool` fallbacks are skipped.
- Files: `internal/providers/input/input_linux.go:45-77,93-109`.
- Trigger: Run on a Wayland session with `xdg-desktop-portal` running and no writable `/dev/uinput`.
- Workaround: Grant non-root write access to `/dev/uinput` or unset `WAYLAND_DISPLAY` when testing fallback tools. Fix by implementing the portal RemoteDesktop D-Bus/libei session or checking `/dev/uinput`, `ydotool`, and `xdotool` independently before reporting `Available: true`.

**Linux `/dev/uinput` Writes Events Without Device Initialization IOCTLs:**
- Symptoms: Raw 24-byte `input_event` structs are written directly to `/dev/uinput` without calling `UI_SET_EVBIT`, `UI_SET_KEYBIT`, `UI_SET_RELBIT`, `UI_DEV_SETUP`, or `UI_DEV_CREATE`; Linux kernels reject writes with `EINVAL`. Additionally, the 24-byte buffer layout assumes 64-bit `struct input_event` (wrong on 32-bit targets), and `key`/`text` kinds return `"unsupported uinput event kind"`.
- Files: `internal/providers/input/input_linux.go:123-168`.
- Trigger: Open a writable `/dev/uinput` descriptor on Linux and invoke pointer move/scroll/click.
- Workaround: Use `xdotool` on X11. Fix by registering capability bits and creating the virtual device via ioctls on initialization and handling `timeval` size per architecture.

**Windows Input Provider Silently Drops Keyboard Text & Key Events:**
- Symptoms: `input.Provider.Inject` returns `nil` (success) for `Kind: "text"` after looping over runes into blank `_` variables, ignores `Kind: "key"` completely, maps `"middle"` clicks to left-click, and ignores `procSendInput.Call` failures.
- Files: `internal/providers/input/input_windows.go:52-81`.
- Trigger: Send `input.keyboard` or snippet injection on Windows.
- Workaround: None on Windows. Fix by dispatching `KEYBDINPUT` structs via `SendInput`, handling `MOUSEEVENTF_MIDDLEDOWN`/`UP`, and checking the returned event count from `SendInput`.

**Windows `FocusWindow` Ignores Target Application ID:**
- Symptoms: `window.Provider.FocusWindow(ctx, appID)` ignores `appID` and calls `SetForegroundWindow(GetForegroundWindow())`, merely re-focusing the already-active window.
- Files: `internal/providers/window/window_windows.go:49-57`.
- Trigger: Call window focus action targeting another app on Windows.
- Workaround: None. Fix by enumerating top-level windows with `EnumWindows` and matching process/window title against `appID`.

**`--list-plugins` Always Reports Zero Installed Plugins:**
- Symptoms: Running `cyberdeck --list-plugins` unconditionally prints `installed plugins: 0`.
- Files: `cmd/cyberdeck/main.go:169-177`.
- Trigger: Register plugins via `/plugin/v1/register`, then run `cyberdeck --list-plugins`.
- Workaround: Query `GET /admin/v1/plugins` on the Loopback Admin listener with `launch.secret`. Fix by querying the running daemon's admin endpoint or reading persisted plugin metadata from `configDir`.

**`SecretEscrow.Rotate()` Overwrites `recovery.key` Before Re-Encrypting Secrets:**
- Symptoms: If `e.saveLocked(existing)` fails (e.g., disk full or read-only filesystem) during rotation, the new `recovery.key` is already written on disk while `secrets.enc.json` remains encrypted under the old key, permanently losing access to escrowed OBS/MQTT/CalDAV/fleet secrets.
- Files: `internal/infra/store/crypto_escrow.go:158-180`.
- Trigger: Trigger `POST /admin/v1/recovery-key/rotate` when writing `secrets.enc.json` fails.
- Workaround: Back up `recovery.key` and `secrets.enc.json` before rotating. Fix by writing the re-encrypted envelope to a temporary file under the new key first, swapping `secrets.enc.json` only after durability checks, or writing a two-phase rollback journal.

**Corrupt Key Files Silently Regenerate Host Identity & Recovery Key:**
- Symptoms: Unlike `internal/satellite/identity.go:50-69` (which fails closed on corrupt/unreadable keys), `OpenSecretEscrow`, `loadOrCreateEd25519Key`, and `loadOrCreateECDSAKey` silently generate and overwrite existing keys if reading or parsing fails.
- Files: `internal/infra/store/crypto_escrow.go:44-60`, `internal/infra/security/auth.go:156-204`.
- Trigger: Transient I/O error or truncated `recovery.key`, `host_ed25519.key`, or `host_tls.key`.
- Workaround: None. Fix by distinguishing `os.ErrNotExist` from read/parse errors and returning an error instead of overwriting existing key material.

**Orphaned Paired Device on Failed Pairing Approval Resolution:**
- Symptoms: `POST /admin/v1/pairing/approve` persists a new active device credential via `s.issueDevice` *before* calling `s.pairing.Resolve`. If `Resolve` fails (already resolved or race), the orphaned device remains active in `devices.json`.
- Files: `internal/transport/routes_admin.go:131-140`, `internal/infra/security/pairing.go:230-256`.
- Trigger: Concurrent approval/denial requests or expired pending request ID (note `GetPending` and `Resolve` do not check `ExpiresAt`).
- Workaround: Manually revoke the orphaned device via `DELETE /admin/v1/devices/{id}`. Fix by atomically reserving/validating expiry of the pending request before persisting the device, or rolling back on conflict.

**Unbounded Memory Leak in `PairManager.pending`:**
- Symptoms: Resolved (`approved`/`denied`) entries are never evicted from `PairManager.pending`, and there is no cap on active pending requests.
- Files: `internal/infra/security/pairing.go:189-212,270-278`.
- Trigger: Long-running daemon receiving repeated PIN pairing requests. Because `gcLocked` checks `v.Status == "pending"`, resolved entries accumulate indefinitely.
- Workaround: Restart the daemon. Fix by expiring resolved entries on a short TTL and capping `len(pm.pending)`.

**First-Boot Recovery Key Printed as `[REDACTED]`:**
- Symptoms: On initial boot, `cmd/cyberdeck/main.go:205` logs `"recovery_key", recoveryKey` via `slog`, which `RedactingHandler` scrubs to `[REDACTED]`.
- Files: `cmd/cyberdeck/main.go:204-206`, `internal/infra/security/redactor.go:30,158`.
- Trigger: Start daemon with a fresh config directory.
- Workaround: Read `<configDir>/recovery.key` directly (mode `0600`). Fix by removing the secret attribute from `slog` and printing a one-time notice directing operators to the `0600` file path.

**`AddNote` and `Import` Can Split Multi-Byte UTF-8 Characters:**
- Symptoms: Truncating note text via byte slicing `text[:4096]` can cut a multi-byte UTF-8 sequence mid-character, yielding invalid UTF-8 in `notes.json` and API responses.
- Files: `internal/infra/store/store.go:303-305,359-361`.
- Trigger: Save or import a note exceeding 4,096 bytes containing emoji or CJK/accented characters around byte offset 4,096.
- Workaround: Keep notes under 4,096 bytes. Fix by truncating on a valid UTF-8 rune boundary (`utf8.ValidString` / stepping back over continuation bytes).

**Linux `Audio.SetAppVolume` Hardcodes Stereo Channels & Leaves Dead Sockets Cached:**
- Symptoms: `SetAppVolume` always writes a 2-channel `ChannelVolumes{pv, pv}` slice (breaking mono or 5.1/7.1 streams), and `SetMasterVolume`/`SetMasterMute`/`SetAppVolume`/`SetAppMute` do not call `resetLocked()` on request error after a PulseAudio/PipeWire restart.
- Files: `internal/providers/audio/audio_linux.go:140-216`.
- Trigger: Adjust per-app volume on non-stereo streams or restart PipeWire while Cyberdeck is running.
- Workaround: Call `State()` or restart Cyberdeck. Fix by reading the sink input's channel count first and calling `resetLocked()` on transport errors.

**Android Profile Switching Shares a Single Global TLS Fingerprint:**
- Symptoms: `MainActivity` stores only one `KEY_PINNED_FP` preference across all saved host profiles, and clicking a saved profile or the USB Wired button calls `openHost()` without switching the fingerprint.
- Files: `clients/android/src/io/cyberdeck/kiosk/MainActivity.java:75,147,264-266,286-294,628-641`.
- Trigger: Configure two HTTPS Cyberdeck hosts with self-signed certificates and switch between them using Saved Profiles.
- Workaround: Re-paste the 64-hex SHA-256 fingerprint before connecting to a different host. Fix by storing `{url, certFp}` pairs per profile in `ProfileList`.

**Android Legacy `onReceivedError` Clears Bridge Origin on Subresource Errors:**
- Symptoms: On Android 4.4–5.1 (API 19–22), the deprecated `onReceivedError(WebView, int, String, String)` overload unconditionally resets `lastKnownWebUrl = ""` for *any* failed subresource (e.g., missing favicon or aborted fetch), disabling `window.CyberdeckNative` until the next `onPageFinished`.
- Files: `clients/android/src/io/cyberdeck/kiosk/MainActivity.java:414-418,1152-1155`.
- Trigger: Load a page with any failed subresource on API 19–22.
- Workaround: Ensure all subresources resolve cleanly with 200 status. Fix by checking `failingUrl.equals(lastKnownWebUrl)` before clearing `lastKnownWebUrl`.

## Security Considerations

**Unsigned Plugins Allowed to Receive `macros:exec` by Default:**
- Risk: `pluginHost.SetRequireSignedMacrosExec(true)` is never invoked in `cmd/cyberdeck/main.go` (only tested in `internal/plugins/host_test.go:570`). Any unsigned manifest registered via `/plugin/v1/register` on loopback is marked `unverified` yet still receives `macros:exec` invocations. In addition, an empty `Manifest.Actions` slice permits invoking *any* action name (`internal/plugins/host.go:337`), and `/plugin/v1/events` accepts events for unregistered or disabled plugin IDs (`internal/plugins/host.go:440-455`).
- Files: `cmd/cyberdeck/main.go:226-235`, `internal/plugins/host.go:174,333-340,440-455`.
- Current mitigation: `/plugin/v1/*` is mounted strictly on the Loopback Admin listener behind `X-Cyberdeck-Launch-Secret`, and `--safe` disables plugins entirely.
- Recommendations: Default `SetRequireSignedMacrosExec(true)` (with an explicit opt-out flag for local dev), reject empty `Actions` or treat empty as "no actions allowed", and require `pluginId` to be registered and enabled on `/plugin/v1/events`.

**Log Redactor Misses JSON-Quoted Inline Secrets & Non-String `slog.Any` Maps/Structs:**
- Risk: `pinRegex` requires `\s*[:=]` immediately after the key name, so inline JSON strings like `{"pin":"123456"}` or `{"token":"abc"}` (quote between key and colon) evade redaction. `private_key` / `ssh_key` are absent from inline regex and substring checks in `isSensitiveKey` (only exact `private_key`/`privatekey` map entries exist), `pair_pin`/`pin_code` evade `|pin|`, and `slog.KindAny` values other than `error`/`fmt.Stringer` (such as maps or structs) are passed through without recursive scrubbing.
- Files: `internal/infra/security/redactor.go:60-62,115-134,147-166`.
- Current mitigation: Structured top-level keys (`token`, `secret`, `pin`, `recovery_key`, `authorization`, `cookie`, etc.) and `Bearer`/`Basic` headers are redacted.
- Recommendations: Update `pinRegex` to allow an optional closing quote before `[:=]`, add `private[_-]?key` and `pin[_-]?code` / `pair[_-]?pin` patterns, and recursively inspect `map`/`slice`/struct fields or reject raw `Any` secrets.

**Plaintext MQTT Credentials on Wire:**
- Risk: The pure-Go MQTT v3.1.1 client dials raw TCP without TLS (`mqtts://` is unsupported), transmitting `Username` and `Password` in cleartext over LAN/Tailscale.
- Files: `internal/integrations/mqtt/client.go:200-232`.
- Current mitigation: Broker addresses are restricted to LAN/Tailscale/loopback IPs with DNS-rebinding pinning (`validateAndResolveLANBrokerWithLookup`).
- Recommendations: Add optional `tls://` / `mqtts://` support (`crypto/tls` with system roots or TOFU cert pinning) and warn operators when credentials are sent over plaintext `tcp://`.

**SSRF / DNS-Rebinding Gaps in Feeds & Service Radar:**
- Risk: `safeRedirectPolicy` blocks `localhost` and literal loopback/link-local IPs on HTTP redirects, but never resolves DNS hostnames (allowing DNS-based bypasses such as `nip.io` or rebinding). Worse, `probeService` performs zero IP filtering on the initial `http://`, `https://`, or `tcp://` target, and `telemetry.Provider.queryReadOnlyBridge` reads `p.bridgeURL` with no `io.LimitReader`.
- Files: `internal/providers/feeds/feeds.go:91-109`, `internal/providers/feeds/radar.go:13-45`, `internal/providers/telemetry/telemetry_common.go:141-165`.
- Current mitigation: Modifying deck probes requires `ops:admin` + `ARMED` interlock on the public listener (or Loopback Admin secret).
- Recommendations: Reuse the resolved-IP pinning pattern from `internal/integrations/mqtt/client.go:114-154` and `internal/transport/fleet_proxy.go:307-330` in `safeRedirectPolicy` (blocking cloud metadata `169.254.169.254` and unspecified/multicast IPs) and cap `queryReadOnlyBridge` response bodies with `io.LimitReader`.

**Arbitrary Git Repository Path Inspection & Unhardened `git` Invocation:**
- Risk: `GET /api/v1/git/status` (requires only `telemetry:read`) runs `git -C <dir>` against any `repoPath` stored in a `git_status` widget (or server CWD `"."` when `widgetId` is omitted). `runGitReadOnly` sets `GIT_OPTIONAL_LOCKS=0` but does not disable repo-local `core.fsmonitor`, `core.pager`, or external diff drivers, which can execute arbitrary commands if pointed at an untrusted repository.
- Files: `internal/transport/routes_public_ext.go:59-77,254-279`, `internal/providers/feeds/git_status.go:36-105`.
- Current mitigation: Only paths from deck-configured `git_status` widgets (requiring `ops:admin` + `ARMED` to modify) or `"."` are queried.
- Recommendations: Pass `-c core.fsmonitor=false -c core.pager=cat -c diff.external=` (and `--no-ext-diff --no-textconv`) to `git`, avoid defaulting to server CWD `"."` when `widgetId` is omitted, and optionally enforce an allowed root directory list.

**Inline `innerHTML` Sink & `'unsafe-inline'` Script CSP on Loopback Onboarding/Admin UI:**
- Risk: `onboarding.go:524` builds HTML via string concatenation (`info.innerHTML = "<div class='pin'>PIN: " + res.pin + "</div>..."`), and `adminCSP` allows `script-src 'self' 'unsafe-inline'`.
- Files: `internal/transport/onboarding.go:524`, `internal/transport/server.go:462`.
- Current mitigation: Both pages run exclusively on Loopback Admin (`127.0.0.1`) behind single-use bootstrap or `launch.secret` auth, and `res.pin`/`res.expiresAt` originate server-side.
- Recommendations: Replace the `innerHTML` concatenation in `onboarding.go` with `document.createElement` + `textContent`, move inline scripts to static assets, and drop `'unsafe-inline'` from `adminCSP`.

**Pairing Global Lockout Enables LAN DoS:**
- Risk: `PairManager` triggers a 30-second global lockout for *all* clients after 15 failed attempts (`maxFailuresGlobal = 15`). Any unauthenticated device on the LAN can repeatedly block legitimate pairing.
- Files: `internal/infra/security/pairing.go:19-22,127-134,151-156`.
- Current mitigation: Per-IP lockout triggers after 5 failures, and opening a new pairing window resets counters.
- Recommendations: Keep per-IP exponential backoff and raise/throttle global lockout with a warning log rather than hard-blocking all IPs during a short pairing window.

**Unauthenticated UDP Discovery Beacon Discloses Host & Tailscale IPs:**
- Risk: `Advertiser.runBeacon` binds UDP `:9445` on `0.0.0.0` (all interfaces) and replies unauthenticated to `CYBERDECK_DISCOVER` with `HostID`, `Hostname`, `CertFP`, `Version`, and all detected LAN + Tailscale IP addresses. On the Android side, `MainActivity` auto-populates `fpInput` from unauthenticated UDP beacon replies if empty, enabling LAN spoofing of the initial TOFU pin.
- Files: `internal/infra/discovery/mdns.go:205-249`, `clients/android/src/io/cyberdeck/kiosk/MainActivity.java:702-710,929-977`.
- Current mitigation: QR pairing carries the authoritative `certFp` out-of-band, and Android displays a `[BEACON]` label without auto-connecting.
- Recommendations: Bind the beacon only to private LAN interfaces (never public/WAN), omit Tailscale IPs from unauthenticated LAN broadcasts, and require explicit confirmation when loading a `certFp` from a UDP beacon instead of QR.

**Browser `localStorage` Token Storage & Query-String Credentials:**
- Risk: Both modern and legacy web clients persist device credentials/tokens in `window.localStorage` (`"cyberdeck_token"`), exposing them to any future XSS flaw. Query-string tokens (`?token=...` and `?armToken=...`) are passed on WS, SSE, mirror, PTY WS, file download, and icon URLs, risking leakage into proxy/server access logs and browser history.
- Files: `web/modern/pairing.ts:5-9,104-106`, `web/legacy/legacy.ts:15,96-108`, `web/modern/transport.ts:189-196`, `internal/transport/routes_public.go:130-131,146,183,192,214,279`.
- Current mitigation: `Referrer-Policy: no-referrer` and strict `publicCSP` (`script-src 'self'`) mitigate external leakage and inline script injection; `HttpOnly` cookie is also set on QR auto-pair (`internal/transport/auth_middleware.go:87-95`).
- Recommendations: Rely exclusively on `HttpOnly` cookies in HTTPS mode for modern browsers (keeping `localStorage`/query params strictly for explicit legacy/cross-origin flows) and send `armToken` in the first WebSocket frame rather than the PTY URL query string.

**Missing `ReadTimeout` / Slow-Client Hardening on HTTP Servers:**
- Risk: `adminSrv` and `publicSrv` set `ReadHeaderTimeout: 5s` and `IdleTimeout: 60s` with no `ReadTimeout` or `WriteTimeout` (needed for long-lived SSE/WS/MJPEG), leaving standard JSON/upload endpoints without server-level body read deadlines.
- Files: `internal/transport/server.go:504-515`.
- Current mitigation: Handlers wrap request bodies with `io.LimitReader` or `http.MaxBytesReader`.
- Recommendations: Use `http.NewResponseController(w).SetReadDeadline`/`SetWriteDeadline` per route class so streaming endpoints remain long-lived while regular API endpoints time out promptly.

**Unsanitized SVG Icons & Unencrypted Backup Exports:**
- Risk: Stream Deck Marketplace archives allow `.svg` icons without stripping `<script>` or `<foreignObject>` tags (`internal/providers/streamdeck/marketplace.go:81`), and `store.Export()` outputs unencrypted JSON containing `PairedDevice.CredentialHash` and `ClientPubKey` (`internal/infra/store/store.go:331-344`).
- Files: `internal/providers/streamdeck/marketplace.go:77-82,194-196`, `internal/transport/routes_public.go:990-996`, `internal/infra/store/store.go:331-344`.
- Current mitigation: `/api/v1/icons/{pack}/{name}` sends `X-Content-Type-Options: nosniff` and `Content-Security-Policy: sandbox`; backups are stored with mode `0600`.
- Recommendations: Strip active SVG elements/event attributes during import (or rasterize to PNG), and document/offer optional encryption for exported backup bundles.

**Reusable QR Share Tokens:**
- Risk: `shareStore.get()` never deletes or consumes a share entry after retrieval, allowing anyone possessing a QR share link to fetch the shared text/file repeatedly for the full 5-minute TTL.
- Files: `internal/transport/share_qr.go:76-97`.
- Current mitigation: Tokens are 256-bit random hex, TTL is 5 minutes, and responses send `CSP: sandbox` + `nosniff`.
- Recommendations: Add an explicit `singleUse` flag (default `true` for text snippets) or document multi-read semantics clearly in the UI.

**Plaintext Master `recovery.key` Alongside Encrypted Escrow File:**
- Risk: `recovery.key` is stored as a `0600` plaintext file in the same directory as `secrets.enc.json` without OS keychain integration.
- Files: `internal/infra/store/crypto_escrow.go:41-60`.
- Current mitigation: Owner-only `0700` state directory and `0600` file permissions.
- Recommendations: Support optional OS keyring storage (pure-Go D-Bus Secret Service / Win32 DPAPI / macOS Security CLI) or passphrase-wrapped key files for higher-threat hosts.

## Performance Bottlenecks

**Per-Viewer Full-Resolution Screenshot Subprocess Forking:**
- Problem: Every connected WebRTC peer and MJPEG stream independently calls `MirrorProvider.CaptureJPEG` with no shared frame cache/coalescing. On Linux (`grim`/`scrot`) and macOS (`screencapture`), `maxWidth` is completely ignored (and macOS also ignores `quality`), capturing full native-resolution (e.g., 4K) screenshots on every tick. X11 `scrot` additionally creates, writes, reads, and deletes a temp file in `/tmp` on every single frame.
- Files: `internal/providers/mirror/mirror_linux.go:56-82`, `internal/providers/mirror/mirror_darwin.go:24-28`, `internal/providers/mirror/mjpeg.go:51`, `internal/providers/mirror/webrtc.go:605`.
- Cause: Stateless subprocess capture per consumer without downscaling or fan-out hub.
- Improvement path: Add a shared frame broadcaster keyed by `(display, maxW, quality)` with ref-counted capture ticking, downscale captured frames to `maxWidth` (or pass `-s` / region scale where supported), and avoid `/tmp` disk round-trips on X11 via pure-Go X11/pipe capture when possible.

**Full-Memory Buffering on Large Uploads & Unbounded Macro/Git Output:**
- Problem: `FileDropHandler.ServeUpload` buffers up to 50 MiB in RAM via `io.ReadAll` and omits `defer r.MultipartForm.RemoveAll()` (unlike `routes_public.go:802` and `routes_admin.go:478`), risking leaked temp files in `/tmp`. `ParseMarketplaceArchive` holds up to 32 MiB of extracted archive data in RAM. `feeds.Provider.RunMacro` and `runGitReadOnly` buffer unbounded stdout/stderr into `bytes.Buffer`, truncating only *after* process exit.
- Files: `internal/transport/filedrop_handler.go:46-60`, `internal/providers/streamdeck/marketplace.go:155-197`, `internal/providers/feeds/feeds.go:207-215`, `internal/providers/feeds/git_status.go:94-104`.
- Cause: In-memory `io.ReadAll` / unbounded `bytes.Buffer` instead of streaming/capped writers.
- Improvement path: Stream file-drop uploads directly to a temp file in `DropDir` before atomic rename, add `defer r.MultipartForm.RemoveAll()` to `FileDropHandler.ServeUpload`, and wrap `cmd.Stdout`/`cmd.Stderr` with a capped `io.Writer` (e.g., 4–64 KiB) to prevent OOM from noisy subprocesses.

**Repeated Full-File SHA-256 Re-Hashing Under `RLock` on Firmware Downloads:**
- Problem: `FirmwareStore.ResolveBinary` re-hashes up to 16 MiB from disk on every single `GET /api/v1/display/firmware/{name}` request while holding `s.mu.RLock()`.
- Files: `internal/transport/firmware.go:355-379`.
- Cause: Synchronous integrity verification inside the lock on the hot serving path.
- Improvement path: Release `s.mu` after snapshotting metadata/path, or cache `(size, mtime, inode)` validation and re-hash only when file metadata changes.

**Sequential HTTP Feed Fetching & Missing Singleflight:**
- Problem: `feeds.Provider.Fetch` sequentially probes all Service Radar targets, Moonraker, Open-Meteo, and 6 Hacker News endpoints (topstories + 5 items), each with up to a 4s timeout (~32s+ worst-case latency), with no singleflight coalescing when the 30s cache expires.
- Files: `internal/providers/feeds/feeds.go:154-197`.
- Cause: Serial loop inside `Fetch` and unlocked cache miss path.
- Improvement path: Fetch independent upstream feeds concurrently with a bounded worker pool and add singleflight deduplication so concurrent callers share one refresh.

**Frequent Disk Writes on Active-Window Rule Transitions:**
- Problem: `Engine.SetActiveWindow` invokes `e.store.UpdateDeck` (atomic temp-file + fsync + rename of `deck.json`) whenever focus switches to a window matching `ActiveAppRule`.
- Files: `internal/app/engine.go:248-263`.
- Cause: Active page state is persisted in `deck.json` instead of held ephemerally in memory.
- Improvement path: Keep runtime active-page focus overrides in memory (broadcasting via `hub.Publish`) and persist `ActivePageID` only on explicit user/editor saves or debounced intervals.

**Synchronous Command Execution Blocks WebSocket Read Loop:**
- Problem: `handleWS` runs `s.OnCommand(ctx, dc, req)` inline inside the WebSocket reader loop. Any slow macro or upstream call stalls reading subsequent messages (including `ping` frames), risking idle-read-deadline disconnects (25s).
- Files: `internal/transport/stream_handlers.go:108-133`.
- Cause: Single-threaded dispatch per WebSocket connection.
- Improvement path: Execute non-trivial commands in a bounded per-connection worker pool (e.g., semaphore of 4) so keepalive `ping`/`pong` handling never stalls.

## Fragile Areas

**Windows Stream Deck HID Close/Read Race & Blocking I/O:**
- Files: `internal/providers/streamdeck/hid_windows.go:263-311,335-350`.
- Why fragile: `Read()` and `Write()` release `d.mu` before calling `procReadFile`/`procWriteFile` on the copied `syscall.Handle`, and `ReadFile` is synchronous with no overlapped I/O or `CancelIoEx`. Calling `Close()` concurrently can block indefinitely or race handle closure/reuse.
- Safe modification: Migrate to overlapped I/O with an event handle + `CancelIoEx` (mirroring `hid_linux.go`'s wakeup pipe pattern) and track in-flight calls with a `sync.WaitGroup` before calling `CloseHandle`.
- Test coverage: `internal/providers/streamdeck/streamdeck_test.go` cannot exercise real Windows `hid.dll` handles on Linux CI.

**Android Kiosk Private Certificate Extraction & Lifecycle Fragilities:**
- Files: `clients/android/src/io/cyberdeck/kiosk/MainActivity.java:563-590,787-825,1086-1094`.
- Why fragile: On API 19–28, `matchesPinnedCert` depends on the undocumented `SslCertificate.saveState` `"x509-certificate"` bundle key; `startBoundedDiscovery` has a narrow window between `new DatagramSocket()` (line 792) and `activeBeaconSocket = sock` (line 793) where `stopDiscovery()` can miss closing the socket; `onBackPressed()` is deprecated under `targetSdkVersion="35"` predictive back.
- Safe modification: Guard `activeBeaconSocket` assignment under a lock checking `scanning`, migrate back handling to `OnBackInvokedCallback` on API 33+, and test pinning changes on both API 19–28 and API 29+ emulators.
- Test coverage: Zero UI/WebView instrumented tests; `clients/android/tests/*.java` covers pure-Java helpers only and is not executed in CI.

**Non-Atomic Multi-File State Updates (`Import`, Escrow Config, Stream Deck Icons):**
- Files: `internal/infra/store/store.go:391-403`, `internal/transport/routes_public.go:923-940`, `internal/transport/routes_admin_ext.go:207-224`.
- Why fragile: `Store.Import` performs three separate atomic renames (`deck.json`, `devices.json`, `notes.json`); `handleStreamDeckImport` commits the deck before calling `pack.WriteIcons`; `saveEscrowedDeckConfig` commits the deck before updating `SecretEscrow`. A mid-sequence failure leaves disk and memory out of sync.
- Safe modification: Write dependent artifacts (icons, escrow secrets) before committing `deck.json`, and trigger `OnDeckUpdated` (`Engine.RecomputeCachedState`), `ArmManager.Disarm`, and `Hub.DisconnectDevice` for revoked/removed devices after `RestoreBackup` and `Import` (`store.Import` fires `onDeckUpdate` only; `internal/transport/routes_admin.go:214-253` performs no hub/arm sync).
- Test coverage: No fault-injection tests for partial write/disk-full failures across multi-file operations.

**Discovery Uses Static Startup Network Snapshot:**
- Files: `internal/infra/discovery/mdns.go:155-249`.
- Why fragile: `Advertiser.Run` calls `DetectNetworks()` once at startup; switching Wi-Fi, plugging Ethernet, or connecting Tailscale leaves mDNS and UDP beacon responses advertising stale IPs until restart. `runMDNS` also ignores `iface` (`_ = iface` at line 189) instead of setting the multicast egress interface, and never listens for incoming mDNS PTR queries (send-only every 30s).
- Safe modification: Periodically refresh `DetectNetworks()` and re-bind multicast sockets per interface, or add a lightweight mDNS responder.
- Test coverage: `internal/infra/discovery/discovery_test.go` tests packet encoding and IP filtering, not runtime interface churn.

**Plugin Worker Lifecycle Without `WaitGroup`:**
- Files: `internal/plugins/host.go:163-180,400-409`.
- Why fragile: Re-registering a plugin cancels the prior worker context without waiting for exit, and `Host.Close()` does not wait for worker goroutines to terminate.
- Safe modification: Track workers in a `sync.WaitGroup` and detach `Register` from `context.Background()` (`internal/plugins/host.go:420`) by wiring a daemon shutdown context into `Host`.
- Test coverage: `internal/plugins/host_test.go` covers registration/signing/queues, not shutdown drain ordering.

**Linux Window Watcher Stops Silently on Hyprland Socket EOF & Leaks D-Bus Match:**
- Files: `internal/providers/window/window_linux.go:61-76,124-197`.
- Why fragile: `ActiveWindow` dials Hyprland UNIX socket without a context/timeout or read deadline; `Watch` returns `nil` immediately when `hyprland-ipc` closes instead of reconnecting; `watchLogindLock` registers `AddMatchSignal` on the shared `dbus.SystemBus()` without a matching `RemoveMatchSignal` on exit.
- Safe modification: Use `net.Dialer.DialContext` with a short deadline, wrap Hyprland socket watching in a cancellable reconnect loop with backoff, and remove the D-Bus match rule via `defer conn.RemoveMatchSignal(...)`.
- Test coverage: `internal/providers/window/window_linux_test.go` covers helpers only, not live D-Bus/IPC reconnection.

**WebRTC Mirror Lacks IPv6 Candidates & Drops on Transient Disconnect:**
- Files: `internal/providers/mirror/webrtc.go:190-193,340-344`.
- Why fragile: `NewWebRTCSettingEngine` restricts candidates to `UDP4` and `TCP4` only (breaking IPv6-only LAN/Tailscale links), and `PeerConnectionStateDisconnected` immediately reaps the session without a grace timer for brief Wi-Fi drops.
- Safe modification: Evaluate enabling `UDP6`/`TCP6` where reachable and add a short disconnect grace window before calling `reapSession`.
- Test coverage: `internal/providers/mirror/webrtc_test.go` validates offer/ICE filtering/capacity, not IPv6 or transient Wi-Fi recovery.

**Windows PTY Ignores Caller Context & Only Kills Root Shell PID:**
- Files: `internal/providers/pty/pty_windows.go:27-60`, `internal/providers/pty/pty_unix.go:59-70`.
- Why fragile: On Windows, `Start` ignores `ctx` and `Close()` terminates only the root shell handle (no Job Object for child processes). On Unix, `Close()` sends `SIGTERM` to `-Pid` and immediately sends `SIGKILL` to the leader only (`s.cmd.Process.Kill()`), leaving stubborn child processes in the process group alive.
- Safe modification: Use a Windows Job Object (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`) and watch `ctx.Done()`; on Unix, wait briefly after `SIGTERM` then send `SIGKILL` to `-Pid`.
- Test coverage: `internal/providers/pty` has zero unit tests.

## Scaling Limits

**`Telemetry.Collect` Blindly Caps Top Processes at First 80 PIDs:**
- Current capacity: Scans only `procs[:80]` in arbitrary OS enumeration order (`internal/providers/telemetry/telemetry_common.go:109-115`), and only inspects disk usage for `"/"` (Unix) or `"C:\\"` (Windows).
- Limit: Any workstation/server with >80 running processes hides later high-CPU/memory processes completely from `TopProcs` and MCP `cyberdeck_get_telemetry`.
- Scaling path: Scan all processes (skipping kernel threads or caching static names) and sort before taking top 5; expose configurable mount points.

**WebRTC Concurrent Mirror Sessions & In-Memory Stores:**
- Current capacity: `DefaultMaxWebRTCPeers = 4` (`internal/providers/mirror/webrtc.go:41`), `maxShareEntries = 64` (`internal/transport/share_qr.go:24`), `maxIdempotencyItems = 512` (`internal/transport/idempotency.go:20`), `Hub` outbound buffer `64` envelopes per client and `256` history entries (`internal/transport/hub.go:61,86`), `LogRing` 500 entries (`cmd/cyberdeck/main.go:150`).
- Limit: Exceeding 4 concurrent WebRTC viewers returns HTTP 503; slow WebSocket clients silently drop frames when the 64-slot channel fills (`internal/transport/hub.go:184-186`) without notifying the client of sequence gaps; `Store.AuthenticateCredential` performs an O(N) linear scan across all paired devices (`internal/infra/store/store.go:235-243`); `PluginHost.Invoke` inserts a map entry for every unknown `pluginID` (`internal/plugins/host.go:313-317`).
- Scaling path: Share captured frames across viewers, emit sequence-gap resync events when frames drop, index device credentials by SHA-256 hash, and cap/reject unknown `pluginID`s in `PluginHost.Invoke`.

## Dependencies at Risk

**Go Toolchain Version `go 1.27.5` (`go.mod:3`):**
- Risk: Requires a very recent Go 1.27.5+ toolchain across developer machines and CI environments.
- Impact: Contributors with older system Go packages cannot build or verify locally without toolchain auto-download (`GOTOOLCHAIN`).
- Migration plan: Document toolchain expectations in `CONTRIBUTING.md` and keep `go-version-file: go.mod` aligned in CI/release workflows.

**`github.com/skip2/go-qrcode v0.0.0-20200617195104-da1b6568686e` (`go.mod:16`):**
- Risk: Unmaintained pseudo-version from June 2020 with no tagged releases.
- Impact: No upstream security or bug fixes; potential compatibility friction on future Go versions.
- Migration plan: Vendor/replace with an actively maintained pure-Go QR encoder (or keep isolated behind `internal/infra/discovery/qr.go`).

**`github.com/go-webgpu/goffi v0.6.10` & `github.com/ebitengine/purego v0.11.3` (`go.mod:23-24`):**
- Risk: Transitive dependencies pulled by `github.com/gogpu/systray v0.4.2` trigger the Darwin `CGO_ENABLED=0` `_cgo_init` collision explicitly documented in `internal/providers/streamdeck/hid_darwin.go:18`.
- Impact: Blocks pure-Go IOKit HID integration on macOS and couples Darwin builds to `systray`'s transitive FFI stack.
- Migration plan: Track upstream `purego`/`goffi`/`systray` fixes or isolate macOS tray/HID into an optional signed helper or separate build tag.

**`modernc.org/sqlite v1.64.0` & `modernc.org/libc v1.80.1` (`go.mod:18,53`):**
- Risk: Large pure-Go transpiled C SQLite stack increases binary size, compile time, and cross-compilation surface across 6+ OS/arch targets.
- Impact: Slower CI builds and larger release artifacts (especially for ARMv7 satellites, though only main daemon links it).
- Migration plan: Continue isolating SQLite behind `internal/infra/store/metrics.go` and monitor `govulncheck` + release binary sizes.

**`github.com/go-ole/go-ole v1.2.6` & `github.com/yusufpapurcu/wmi v1.2.4` (`go.mod:9,49`):**
- Risk: Infrequently updated Windows COM/WMI packages (transitive `wmi` via `gopsutil/v4`).
- Impact: Potential edge cases on newer Windows 11/ARM64 builds.
- Migration plan: Keep Windows COM usage confined to `internal/providers/audio/audio_windows.go` and audit via `govulncheck`.

**Frontend Tooling Caret Ranges (`web/package.json:14-18`):**
- Risk: Dev dependencies use `^` ranges (`typescript: ^5.8.3`, `esbuild: ^0.25.0`, `@babel/core: ^7.28.0`, `es-check: ^8.0.0`); upgrading `typescript` across major versions (TS 7) removes ES5 targets (already mitigated by Babel downleveling + `es-check`).
- Impact: Drift if lockfile is regenerated carelessly.
- Migration plan: Always install via `npm --prefix web ci` and re-run `npm --prefix web run verify` on any Dependabot bump.

## Missing Critical Features

**Multi-Display Mirror Selection Ignored:**
- Problem: `GET /api/v1/mirror/frame.jpg`, `GET /api/v1/mirror/stream`, and `WebRTCOfferRequest.Display` accept a `display` parameter and silently discard it.
- Files: `internal/transport/routes_public.go:156,188`, `internal/providers/mirror/webrtc.go:90`, `internal/providers/mirror/mjpeg.go:13-51`.
- Blocks: Multi-monitor users cannot select a specific monitor to mirror or watch-crop.

**Windows Screen Mirroring & macOS Input Injection Unimplemented:**
- Problem: `mirror_windows.go` always returns `Available: false` / error despite referencing DXGI/GDI fallback, and `input_darwin.go` always returns `Available: false` / error.
- Files: `internal/providers/mirror/mirror_windows.go:17-32`, `internal/providers/input/input_darwin.go:17-29`.
- Blocks: Screen mirroring on Windows hosts and remote mouse/keyboard control on macOS hosts.

**Per-App Audio Mixing Missing on Windows & macOS; Peak VU Missing on macOS:**
- Problem: Windows `SetAppVolume`/`SetAppMute` return stub errors (session GUID binding missing), macOS `audio_darwin.go` lacks per-app controls, macOS `media_darwin.go` only queries Spotify (ignoring Apple Music and `value` arg), and macOS `peak_darwin.go` always returns `Available: false`.
- Files: `internal/providers/audio/audio_windows.go:181-193`, `internal/providers/audio/audio_darwin.go:58-64`, `internal/providers/audio/peak_darwin.go:15-24`, `internal/providers/media/media_darwin.go:24-60`.
- Blocks: Feature parity across desktop OS hosts.

**macOS Stream Deck Direct HID I/O & Windows/macOS Native GPU/Thermal Sensors:**
- Problem: `hid_darwin.go` provides read-only `ioreg` enumeration only (`Open` always fails). `telemetry_darwin.go` has zero native GPU/temp sensors, and `telemetry_windows.go` supports only `nvidia-smi`. `queryReadOnlyBridge` connects to the external LibreHardwareMonitor/HWiNFO bridge URL but discards the JSON payload without mapping any sensor values.
- Files: `internal/providers/streamdeck/hid_darwin.go:25-51`, `internal/providers/telemetry/telemetry_darwin.go:11-13`, `internal/providers/telemetry/telemetry_windows.go:14-34`, `internal/providers/telemetry/telemetry_common.go:157-164`.
- Blocks: Hardware Stream Deck control on macOS and native CPU/GPU temperature telemetry on Windows/macOS without external bridges.

**IPv6 LAN/WebRTC & mDNS Active Query Responding:**
- Problem: `webrtc.go` excludes IPv6 ICE candidates and `mdns.go` only broadcasts unsolicited IPv4 packets every 30s without answering PTR queries.
- Files: `internal/providers/mirror/webrtc.go:190-193`, `internal/infra/discovery/mdns.go:163-203`.
- Blocks: Fast zero-config discovery on strict mDNS clients and mirroring on IPv6-only networks.

**`window_darwin.go` & `window_windows.go` Missing `Watch` and `SwitchWorkspace`:**
- Problem: Both implementations silently return `nil` for `SwitchWorkspace` and block without emitting events in `Watch`.
- Files: `internal/providers/window/window_darwin.go:34-38,58-62`, `internal/providers/window/window_windows.go:43-47,68-72`.
- Blocks: Automatic active-window page switching and lock/unlock triggers on macOS and Windows.

**In-App/REST State Reload After Backup Restore & Import:**
- Problem: `POST /admin/v1/backups/restore` and `POST /admin/v1/import` call `store.Import` (which invokes `onDeckUpdate` for `deck.updated` / probe sync / Stream Deck sync) without disconnecting revoked or removed devices from `Hub`, disarming `ArmManager`, or invoking `s.OnDeckUpdated` (`Engine.RecomputeCachedState`).
- Files: `internal/transport/routes_admin.go:214-253`.
- Blocks: Immediate security enforcement when rolling back to an earlier backup that revoked a device or modified deck rules.

## Test Coverage Gaps

**Zero Automated Frontend Unit or Browser E2E Tests:**
- What's not tested: DOM rendering, WebSocket/SSE/XHR fallback transitions, pairing flows, editor canvas drag/drop, theme studio, WebRTC DataChannel chunk reassembly, `localStorage` corruption recovery, and ES5 runtime execution inside real browsers/WebViews (only `tsc --noEmit`, `es-check es5`, CSS regex checks, and HTML substring checks run).
- Files: `web/modern/*.ts`, `web/modern/tiles/*.ts`, `web/legacy/*.ts`, `web/runtime/*.ts`, `web/package.json`.
- Risk: High — regressions in modern or Android 4.4/iOS 9 legacy runtime logic can pass `verify.sh` undetected.
- Priority: High

**Android Java Tests Not Executed in CI & Zero Instrumented WebView Tests:**
- What's not tested: Neither `.github/workflows/ci.yml` nor `scripts/verify.sh` compiles/runs `clients/android/tests/OriginPinTest.java` or `clients/android/tests/KioskHelpersTest.java`, and `MainActivity.java` (1,270 lines) has no automated UI/WebView/origin-pin/SSL-error tests.
- Files: `clients/android/tests/OriginPinTest.java`, `clients/android/tests/KioskHelpersTest.java`, `clients/android/src/io/cyberdeck/kiosk/MainActivity.java`, `.github/workflows/ci.yml:161-180`.
- Risk: High — origin-pinning or TLS pinning regressions in `MainActivity.java` can break kiosk security or brick legacy API 19–28 devices silently.
- Priority: High

**Go Packages Without Any `*_test.go` Files:**
- What's not tested: `internal/providers/pty` (Unix/Windows PTY spawning, resize, process-tree cleanup), `internal/providers/media` (Linux/macOS/Windows media controls), and `internal/providers/tray` (headless fallback and callbacks).
- Files: `internal/providers/pty/pty_unix.go`, `internal/providers/pty/pty_windows.go`, `internal/providers/media/media_linux.go`, `internal/providers/media/media_darwin.go`, `internal/providers/media/media_windows.go`, `internal/providers/tray/tray.go`, `internal/providers/tray/tray_darwin.go`.
- Risk: Medium — child process leaks, hang-on-close, or OS command formatting bugs go undetected.
- Priority: Medium

**Windows & macOS Provider Implementations Untested on Native OS CI:**
- What's not tested: `.github/workflows/ci.yml` runs tests on `ubuntu-latest` only; Windows (`hid_windows.go`, `audio_windows.go`, `peak_windows.go`, `input_windows.go`, `window_windows.go`, `pty_windows.go`, `telemetry_windows.go`) and macOS (`*_darwin.go`) files are cross-compiled only (`CGO_ENABLED=0`), never executed under `-race` or runtime tests.
- Files: `internal/providers/*/*_windows.go`, `internal/providers/*/*_darwin.go`, `.github/workflows/ci.yml`.
- Risk: High — compile-passing struct layout mismatches, Win32 handle races, and broken stubs (`input_windows.go`, `window_windows.go`) ship unnoticed.
- Priority: High

**Environment-Gated & Bare-Checkout Skipped Tests:**
- What's not tested: Six `t.Skip` paths skip PulseAudio/PipeWire tests without a session socket, skip `git_status_test.go` when `git` is absent, and skip embedded web asset checks on bare checkouts unless `CYBERDECK_REQUIRE_EMBEDDED_WEB=1` is set (note `scripts/verify.sh:58` sets it).
- Files: `internal/providers/audio/audio_linux_test.go:14`, `internal/providers/audio/peak_test.go:149,153`, `internal/providers/feeds/git_status_test.go:22,83`, `internal/transport/es5gate_test.go:105`.
- Risk: Low-Medium — Linux audio protocol regressions against real PipeWire/PulseAudio daemons are never exercised on headless CI runners.
- Priority: Medium

**Missing Security & Fault-Injection Regression Tests:**
- What's not tested: Live WS scope downgrade enforcement (`handleWS`), JSON-quoted secret redaction in `redactor.go`, `SecretEscrow.Rotate()` mid-write failure recovery, corrupt key fail-closed behavior, `PairManager.pending` eviction, and `SetRequireSignedMacrosExec(true)` default daemon wiring.
- Files: `internal/transport/stream_handlers.go`, `internal/infra/security/redactor.go`, `internal/infra/store/crypto_escrow.go`, `internal/infra/security/pairing.go`, `cmd/cyberdeck/main.go`.
- Risk: High — these directly cover invariants in `AGENTS.md` and `.agents/skills/security-review/SKILL.md`.
- Priority: High

---

*Concerns audit: 2026-12-22*
