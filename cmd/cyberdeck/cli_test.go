package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/app"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

func TestWatchHelperProcess(t *testing.T) {
	if os.Getenv("CYBERDECK_DEMO_SUBPROCESS") == "1" {
		flagSet := os.Args[1:]
		_ = flagSet
		os.Args = []string{"cyberdeck", "--demo", "--doctor"}
		os.Exit(runDaemonMain())
	}
	if os.Getenv("CYBERDECK_WATCH_HELPER") != "1" {
		return
	}
	mode := os.Getenv("CYBERDECK_WATCH_MODE")
	switch mode {
	case "pass":
		_, _ = io.WriteString(os.Stdout, "compiling module\nbuild-ok\n")
		os.Exit(0)
	case "fail":
		_, _ = io.WriteString(os.Stdout, "stdout progress\n")
		_, _ = io.WriteString(os.Stderr, "err step 1\nfatal-line\n")
		os.Exit(7)
	default:
		os.Exit(2)
	}
}

func writeTestLaunchSecret(t *testing.T, dir, secret string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir configDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "launch.secret"), []byte(secret+"\n"), 0o600); err != nil {
		t.Fatalf("write launch.secret: %v", err)
	}
}

func TestDemoModeEphemeralAndLoop(t *testing.T) {
	t.Parallel()

	tmpDir, err := createDemoTempDir()
	if err != nil {
		t.Fatalf("createDemoTempDir: %v", err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()
	if !strings.Contains(filepath.Base(tmpDir), "cyberdeck-demo-") {
		t.Fatalf("unexpected demo temp dir name: %s", tmpDir)
	}

	bundle := demoProviderBundle(tmpDir)
	tel, err := bundle.Telemetry.Collect(context.Background())
	if err != nil || len(tel.CPUCores) != 8 || tel.Source != "demo-synthetic" {
		t.Fatalf("unexpected demo telemetry: tel=%+v err=%v", tel, err)
	}
	pp, ok := bundle.Audio.(providers.AudioPeakProvider)
	if !ok {
		t.Fatal("expected demo Audio to implement AudioPeakProvider")
	}
	pk, err := pp.OutputPeak(context.Background())
	if err != nil || !pk.Available {
		t.Fatalf("unexpected demo OutputPeak: pk=%+v err=%v", pk, err)
	}

	st, err := store.New(tmpDir, 5)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	if err := seedDemoDeckIfFresh(st); err != nil {
		t.Fatalf("seedDemoDeckIfFresh: %v", err)
	}
	deck := st.GetDeck()
	if err := deck.Validate(); err != nil {
		t.Fatalf("seeded demo deck invalid: %v", err)
	}

	seenTypes := map[string]bool{}
	for _, p := range deck.Pages {
		for _, w := range p.Widgets {
			seenTypes[w.Type] = true
		}
	}
	requiredTypes := []string{
		"dial", "tally_vu", "safety_switch", "control_strip",
		"fleet_swimlane", "git_status", "meeting_bar", "snippet_vault",
		"beacon", "split_flap", "glyph_matrix", "core_matrix",
	}
	for _, wt := range requiredTypes {
		if !seenTypes[wt] {
			t.Fatalf("seeded demo deck missing starter widget type %q", wt)
		}
	}

	ms, err := store.OpenMetricStore(tmpDir, 60)
	if err != nil {
		t.Fatalf("OpenMetricStore: %v", err)
	}
	defer ms.Close()

	hub := transport.NewHub(32)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := app.NewEngine(st, ms, hub, bundle, logger)

	ctx, cancel := context.WithCancel(context.Background())
	waitDemo := startDemoLoopWithTiming(ctx, engine, logger, demoLoopTiming{
		tickInterval:     20 * time.Millisecond,
		approvalInterval: 30 * time.Millisecond,
		approvalTimeout:  2 * time.Second,
	})

	// Wait for at least one pulse + approval emission.
	deadline := time.Now().Add(2 * time.Second)
	var approvalID string
	for time.Now().Before(deadline) {
		tiles := engine.AgentTiles()
		approvals := engine.ListApprovals()
		if len(tiles) >= 3 && len(engine.Glyphs()) > 0 && len(engine.Beacons()) > 0 {
			for _, a := range approvals {
				if a.Status == "pending" {
					approvalID = a.ID
					break
				}
			}
			if approvalID != "" {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}

	tiles := engine.AgentTiles()
	for _, id := range []string{"agent-claude", "agent-codex", "agent-gemini"} {
		if _, ok := tiles[id]; !ok {
			t.Fatalf("missing demo agent lane %q in %+v", id, tiles)
		}
	}
	if approvalID == "" {
		t.Fatal("expected demo loop to emit a pending respondable approval prompt")
	}
	if _, err := engine.RespondApproval(approvalID, "test-device", true, "approved in test"); err != nil {
		t.Fatalf("RespondApproval: %v", err)
	}

	cancel()
	waitDemo()

	if err := ms.Close(); err != nil {
		t.Fatalf("close metric store: %v", err)
	}
	if err := os.RemoveAll(tmpDir); err != nil {
		t.Fatalf("RemoveAll demo tmpDir: %v", err)
	}
	if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
		t.Fatalf("expected demo temp dir %s to be removed", tmpDir)
	}
}

func TestStatusShortAndOffline(t *testing.T) {
	t.Parallel()

	const secret = "test-launch-secret-status-012345"
	cfgDir := t.TempDir()
	writeTestLaunchSecret(t, cfgDir, secret)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/admin/v1/summary" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get(security.LaunchSecretHeader) != secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"cpuPercent":       24.4,
			"memPercent":       58.1,
			"agentsRunning":    2,
			"agentsBlocked":    0,
			"pendingApprovals": 1,
			"hostState":        "active",
		})
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")

	var out, errOut bytes.Buffer
	code := runStatusCmd([]string{"--short", "--config", cfgDir, "--bind-admin", addr}, &out, &errOut)
	if code != 0 {
		t.Fatalf("status --short failed code=%d stderr=%s", code, errOut.String())
	}
	got := strings.TrimSpace(out.String())
	if got != "CPU 24% · 2 AGENTS · 1 APPROVAL" {
		t.Fatalf("unexpected short summary: got %q", got)
	}

	out.Reset()
	errOut.Reset()
	code = runStatusCmd([]string{"--short", "--json", "--config", cfgDir, "--bind-admin", addr}, &out, &errOut)
	if code != 0 {
		t.Fatalf("status --json failed code=%d stderr=%s", code, errOut.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("status --json invalid JSON: %v (%s)", err, out.String())
	}
	if parsed["cpuPercent"] != 24.4 {
		t.Fatalf("unexpected json cpuPercent: %v", parsed["cpuPercent"])
	}

	// Offline fallback (missing launch.secret or closed server).
	offlineCfg := t.TempDir()
	out.Reset()
	errOut.Reset()
	code = runStatusCmd([]string{"--short", "--config", offlineCfg, "--bind-admin", addr}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "OFFLINE") {
		t.Fatalf("expected graceful offline fallback, got code=%d out=%q", code, out.String())
	}

	out.Reset()
	errOut.Reset()
	code = runStatusCmd([]string{"--short", "--strict", "--config", offlineCfg, "--bind-admin", addr}, &out, &errOut)
	if code != 1 {
		t.Fatalf("expected --strict offline exit code 1, got %d", code)
	}

	// Non-loopback bind-admin rejected cleanly.
	out.Reset()
	errOut.Reset()
	code = runStatusCmd([]string{"--short", "--strict", "--config", cfgDir, "--bind-admin", "192.168.1.50:9444"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("expected non-loopback admin rejection exit code 1, got %d", code)
	}
}

func TestWatchPreservesExitCodeAndPostsBeacon(t *testing.T) {
	const secret = "test-launch-secret-watch-012345"
	cfgDir := t.TempDir()
	writeTestLaunchSecret(t, cfgDir, secret)

	var (
		mu      sync.Mutex
		beacons []domain.BeaconStatus
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/admin/v1/beacon" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get(security.LaunchSecretHeader) != secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var b domain.BeaconStatus
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		beacons = append(beacons, b)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(b)
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	selfExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	// 1. Passing command -> exit 0, running -> pass.
	t.Setenv("CYBERDECK_WATCH_HELPER", "1")
	t.Setenv("CYBERDECK_WATCH_MODE", "pass")
	var out, errOut bytes.Buffer
	code := runWatchCmd([]string{
		"--tile", "ci-build",
		"--config", cfgDir,
		"--bind-admin", addr,
		"--", selfExe, "-test.run=TestWatchHelperProcess",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected watch pass exit 0, got %d (stderr=%s)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "build-ok") {
		t.Fatalf("expected streamed stdout 'build-ok', got %q", out.String())
	}

	mu.Lock()
	if len(beacons) != 2 {
		mu.Unlock()
		t.Fatalf("expected 2 beacon posts (running, pass), got %d", len(beacons))
	}
	if beacons[0].State != "running" || beacons[1].State != "pass" || beacons[1].ExitCode != 0 || beacons[1].LastLine != "build-ok" {
		bCopy := append([]domain.BeaconStatus(nil), beacons...)
		mu.Unlock()
		t.Fatalf("unexpected pass beacons: %+v", bCopy)
	}
	beacons = nil
	mu.Unlock()

	// 2. Failing command -> preserves exact exit code 7, running -> fail with stderr lastLine.
	t.Setenv("CYBERDECK_WATCH_MODE", "fail")
	out.Reset()
	errOut.Reset()
	code = runWatchCmd([]string{
		"--tile", "ci-build",
		"--config", cfgDir,
		"--bind-admin", addr,
		"--", selfExe, "-test.run=TestWatchHelperProcess",
	}, &out, &errOut)
	if code != 7 {
		t.Fatalf("expected watch fail exit 7, got %d", code)
	}
	if !strings.Contains(errOut.String(), "fatal-line") {
		t.Fatalf("expected streamed stderr 'fatal-line', got %q", errOut.String())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(beacons) != 2 {
		t.Fatalf("expected 2 beacon posts (running, fail), got %d", len(beacons))
	}
	if beacons[0].State != "running" || beacons[1].State != "fail" || beacons[1].ExitCode != 7 || beacons[1].LastLine != "fatal-line" {
		t.Fatalf("unexpected fail beacons: %+v", beacons)
	}
}

func TestInstallHooksCLI(t *testing.T) {
	t.Parallel()

	cfgDir := t.TempDir()
	targetDir := t.TempDir()

	// 1. --dry-run does not create config file.
	var out, errOut bytes.Buffer
	code := runInstallHooksCmd([]string{
		"claude",
		"--config", cfgDir,
		"--target-dir", targetDir,
		"--bind-admin", "127.0.0.1:9444",
		"--dry-run",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("install-hooks --dry-run failed code=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "hook-event") {
		t.Fatalf("expected dry-run preview in output, got %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(targetDir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("dry-run should not write settings.json")
	}

	// 2. Real install + uninstall.
	out.Reset()
	errOut.Reset()
	code = runInstallHooksCmd([]string{
		"claude",
		"--config", cfgDir,
		"--target-dir", targetDir,
		"--bind-admin", "127.0.0.1:9444",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("install-hooks failed code=%d stderr=%s", code, errOut.String())
	}
	raw, err := os.ReadFile(filepath.Join(targetDir, "settings.json"))
	if err != nil {
		t.Fatalf("read installed settings.json: %v", err)
	}
	if !strings.Contains(string(raw), "hook-event") {
		t.Fatalf("missing hook-event in settings.json: %s", raw)
	}

	out.Reset()
	errOut.Reset()
	code = runInstallHooksCmd([]string{
		"claude",
		"--config", cfgDir,
		"--target-dir", targetDir,
		"--uninstall",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("install-hooks --uninstall failed code=%d stderr=%s", code, errOut.String())
	}
	rawAfter, _ := os.ReadFile(filepath.Join(targetDir, "settings.json"))
	if strings.Contains(string(rawAfter), "hook-event") {
		t.Fatalf("hook-event remained after --uninstall: %s", rawAfter)
	}
}

func TestHookEventCLI(t *testing.T) {
	t.Parallel()

	const secret = "test-launch-secret-hooks-012345"
	cfgDir := t.TempDir()
	writeTestLaunchSecret(t, cfgDir, secret)

	type rpcCall struct {
		Name string
		Args map[string]any
	}
	var (
		mu    sync.Mutex
		calls []rpcCall
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get(security.LaunchSecretHeader) != secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			ID     any `json:"id"`
			Method string
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		calls = append(calls, rpcCall{Name: req.Params.Name, Args: req.Params.Arguments})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  map[string]any{"content": []map[string]string{{"type": "text", "text": "{}"}}},
		})
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	stdinPayload := `{"hook_event_name":"PreToolUse","tool_name":"Bash","cwd":"/tmp/cyberdeck","message":"Running tests"}`
	var out, errOut bytes.Buffer
	code := runHookEventCmd(
		[]string{"--agent", "claude", "--config", cfgDir, "--bind-admin", addr},
		strings.NewReader(stdinPayload),
		&out,
		&errOut,
	)
	if code != 0 {
		t.Fatalf("hook-event failed code=%d stderr=%s", code, errOut.String())
	}

	mu.Lock()
	if len(calls) != 2 {
		mu.Unlock()
		t.Fatalf("expected 2 MCP calls (set_tile_status + report_step), got %d", len(calls))
	}
	if calls[0].Name != "cyberdeck_set_tile_status" || calls[0].Args["tileId"] != "agent-claude" || calls[0].Args["state"] != "running" || calls[0].Args["currentTool"] != "Bash" {
		c0 := calls[0]
		mu.Unlock()
		t.Fatalf("unexpected set_tile_status args: %+v", c0)
	}
	if calls[1].Name != "cyberdeck_report_step" || calls[1].Args["tileId"] != "agent-claude" || calls[1].Args["status"] != "running" {
		c1 := calls[1]
		mu.Unlock()
		t.Fatalf("unexpected report_step args: %+v", c1)
	}
	mu.Unlock()

	// Offline without --strict succeeds gracefully.
	offlineCfg := t.TempDir()
	out.Reset()
	errOut.Reset()
	code = runHookEventCmd([]string{"--agent", "codex", "--config", offlineCfg, "--bind-admin", addr}, strings.NewReader(`{"type":"agent-turn-complete"}`), &out, &errOut)
	if code != 0 {
		t.Fatalf("expected graceful offline hook-event exit 0, got %d", code)
	}

	// Offline with --strict exits 1.
	code = runHookEventCmd([]string{"--agent", "codex", "--config", offlineCfg, "--bind-admin", addr, "--strict"}, strings.NewReader(`{}`), &out, &errOut)
	if code != 1 {
		t.Fatalf("expected --strict offline hook-event exit 1, got %d", code)
	}
}

func TestTUIRenderAndLoop(t *testing.T) {
	t.Parallel()

	const secret = "test-launch-secret-tui-0123456"
	cfgDir := t.TempDir()
	writeTestLaunchSecret(t, cfgDir, secret)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/admin/v1/summary" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get(security.LaunchSecretHeader) != secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"cpuPercent":       37.5,
			"memPercent":       62.0,
			"agentsRunning":    2,
			"agentsBlocked":    1,
			"pendingApprovals": 1,
			"hostState":        "active",
			"tally":            map[string]any{"onAir": true},
			"focus":            map[string]any{"mode": "work", "remainingSec": 900},
			"beacons": map[string]any{
				"default": map[string]any{
					"tileId":   "default",
					"state":    "pass",
					"command":  "go test ./...",
					"lastLine": "ok",
				},
			},
		})
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	var out bytes.Buffer
	code := runTUILoop(context.Background(), cfgDir, addr, 50*time.Millisecond, strings.NewReader("rq"), &out)
	if code != 0 {
		t.Fatalf("expected TUI exit 0, got %d", code)
	}
	rendered := out.String()
	for _, want := range []string{"CYBERDECK // TUI MONITOR", "37.5%", "AGENTS", "APPROVALS  1 PENDING", "ON AIR", "go test ./..."} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("TUI output missing %q:\n%s", want, rendered)
		}
	}

	// Ensure unused import guard for os/exec in case helper isn't referenced directly.
	_ = exec.ErrNotFound
}

func TestDemoFlagDoesNotPolluteUserConfig(t *testing.T) {
	t.Parallel()

	fakeHome := t.TempDir()
	fakeConfigHome := filepath.Join(fakeHome, ".config")
	fakeTmp := t.TempDir()

	selfExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := exec.Command(selfExe, "-test.run=TestWatchHelperProcess")
	cmd.Env = append(os.Environ(),
		"CYBERDECK_DEMO_SUBPROCESS=1",
		"HOME="+fakeHome,
		"XDG_CONFIG_HOME="+fakeConfigHome,
		"APPDATA="+fakeConfigHome,
		"TMPDIR="+fakeTmp,
		"TMP="+fakeTmp,
		"TEMP="+fakeTmp,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("demo subprocess failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "demo-telemetry") {
		t.Fatalf("expected demo-telemetry in doctor output:\n%s", string(out))
	}
	if _, err := os.Stat(filepath.Join(fakeConfigHome, "cyberdeck")); !os.IsNotExist(err) {
		t.Fatalf("expected --demo without --config not to create user config dir")
	}
	entries, err := os.ReadDir(fakeTmp)
	if err != nil {
		t.Fatalf("ReadDir fakeTmp: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected ephemeral demo dir to be cleaned up, leftover entries: %+v", entries)
	}
}

func TestTUISanitizationAndUTF8Truncation(t *testing.T) {
	t.Parallel()
	got := truncateString("⌘⌘⌘⌘⌘⌘", 5)
	if got != "⌘⌘..." {
		t.Fatalf("truncateString UTF-8 = %q, want %q", got, "⌘⌘...")
	}
	clean := sanitizeTerminalText("ok\x1b[31mRED\x1b[0m\x1b]0;title\x07\x00\n!")
	if strings.Contains(clean, "\x1b") || strings.Contains(clean, "\x00") || strings.Contains(clean, "title") || !strings.Contains(clean, "okRED!") {
		t.Fatalf("sanitizeTerminalText unexpected result: %q", clean)
	}

	lc := &lineCaptureWriter{}
	if _, err := lc.Write([]byte(strings.Repeat("⌘", 200))); err != nil {
		t.Fatalf("lineCaptureWriter.Write: %v", err)
	}
	last := lc.LastLine()
	if len(last) > 512 || len(last)%3 != 0 {
		t.Fatalf("lineCaptureWriter split multi-byte UTF-8 rune: len=%d", len(last))
	}
}

func TestFetchAdminPluginsOnlineAndOffline(t *testing.T) {
	t.Parallel()
	const secret = "test-launch-secret-plugins-0123"
	cfgDir := t.TempDir()
	writeTestLaunchSecret(t, cfgDir, secret)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/admin/v1/plugins" || r.Header.Get(security.LaunchSecretHeader) != secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"safeMode": false,
			"plugins": []map[string]any{
				{"id": "obs", "version": "1.0.0", "enabled": true, "verificationStatus": "verified"},
			},
		})
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	list, safe, err := fetchAdminPlugins(context.Background(), cfgDir, addr)
	if err != nil || safe || len(list) != 1 || list[0].ID != "obs" {
		t.Fatalf("fetchAdminPlugins unexpected result: list=%+v safe=%v err=%v", list, safe, err)
	}
	if _, _, err := fetchAdminPlugins(context.Background(), t.TempDir(), addr); err == nil {
		t.Fatal("expected offline error without launch.secret")
	}
}
