package providers

import (
	"context"
	"testing"
	"time"

	"cyberdeck/internal/domain"
)

type mockTelemetry struct{}

func (m *mockTelemetry) Name() string              { return "mock_telemetry" }
func (m *mockTelemetry) Available() (bool, string) { return true, "mock_available" }
func (m *mockTelemetry) GetSnapshot(ctx context.Context) (*TelemetrySnapshot, error) {
	return &TelemetrySnapshot{
		Timestamp:   time.Now(),
		CPUPercent:  12.5,
		MemoryUsed:  1024 * 1024 * 512,
		MemoryTotal: 1024 * 1024 * 1024,
	}, nil
}
func (m *mockTelemetry) StreamDeltas(ctx context.Context, interval time.Duration) (<-chan TelemetrySnapshot, error) {
	ch := make(chan TelemetrySnapshot)
	close(ch)
	return ch, nil
}
func (m *mockTelemetry) Subscribe(channel string) error   { return nil }
func (m *mockTelemetry) Unsubscribe(channel string) error { return nil }

type mockAudio struct{}

func (m *mockAudio) Name() string              { return "mock_audio" }
func (m *mockAudio) Available() (bool, string) { return true, "mock_available" }
func (m *mockAudio) ListEndpoints(ctx context.Context) ([]AudioEndpoint, error) {
	return []AudioEndpoint{{ID: "default", Name: "Default", IsDefault: true, Volume: 0.5, Muted: false, IsInput: false}}, nil
}
func (m *mockAudio) SetVolume(ctx context.Context, endpointID string, volume float64) error {
	return nil
}
func (m *mockAudio) SetMute(ctx context.Context, endpointID string, muted bool) error { return nil }
func (m *mockAudio) ListAppSessions(ctx context.Context) ([]AudioSession, error) {
	return []AudioSession{{ID: "app1", AppName: "TestApp", PID: 1234, Volume: 0.8, Muted: false}}, nil
}
func (m *mockAudio) SetAppVolume(ctx context.Context, sessionID string, volume float64) error {
	return nil
}
func (m *mockAudio) SetAppMute(ctx context.Context, sessionID string, muted bool) error { return nil }

type mockInput struct{}

func (m *mockInput) Name() string              { return "mock_input" }
func (m *mockInput) Available() (bool, string) { return true, "mock_available" }
func (m *mockInput) SendKeyPress(ctx context.Context, key string, modifiers []string) error {
	return nil
}
func (m *mockInput) SendKeyCombo(ctx context.Context, keys []string) error   { return nil }
func (m *mockInput) MouseMove(ctx context.Context, x, y int) error           { return nil }
func (m *mockInput) MouseClick(ctx context.Context, button string) error     { return nil }
func (m *mockInput) MouseMoveRelative(ctx context.Context, dx, dy int) error { return nil }
func (m *mockInput) MouseScroll(ctx context.Context, dx, dy int) error       { return nil }

type mockWindowMgr struct{}

func (m *mockWindowMgr) Name() string              { return "mock_window_mgr" }
func (m *mockWindowMgr) Available() (bool, string) { return true, "mock_available" }
func (m *mockWindowMgr) ListWindows(ctx context.Context) ([]WindowInfo, error) {
	return []WindowInfo{{ID: "win1", Title: "Test Window", Focused: true}}, nil
}
func (m *mockWindowMgr) FocusWindow(ctx context.Context, windowID string) error { return nil }
func (m *mockWindowMgr) CloseWindow(ctx context.Context, windowID string) error { return nil }
func (m *mockWindowMgr) WatchActiveWindow(ctx context.Context) (<-chan WindowInfo, error) {
	ch := make(chan WindowInfo)
	go func() { close(ch) }()
	return ch, nil
}
func (m *mockWindowMgr) WatchLockState(ctx context.Context) (<-chan bool, error) {
	ch := make(chan bool)
	go func() { close(ch) }()
	return ch, nil
}

type mockMedia struct{}

func (m *mockMedia) Name() string              { return "mock_media" }
func (m *mockMedia) Available() (bool, string) { return true, "mock_available" }
func (m *mockMedia) GetPlaybackState(ctx context.Context) (*MediaPlaybackState, error) {
	return &MediaPlaybackState{Title: "Test Song", Status: "playing"}, nil
}
func (m *mockMedia) PlayPause(ctx context.Context) error { return nil }
func (m *mockMedia) Next(ctx context.Context) error      { return nil }
func (m *mockMedia) Previous(ctx context.Context) error  { return nil }

type mockPTY struct{}

func (m *mockPTY) Name() string              { return "mock_pty" }
func (m *mockPTY) Available() (bool, string) { return true, "mock_available" }
func (m *mockPTY) OpenSession(ctx context.Context, shell string, cols, rows int) (PTYSession, error) {
	return nil, nil
}

type mockFeeds struct{}

func (m *mockFeeds) Name() string              { return "mock_feeds" }
func (m *mockFeeds) Available() (bool, string) { return true, "mock_available" }
func (m *mockFeeds) PollFeeds(ctx context.Context) ([]FeedItem, error) {
	return []FeedItem{}, nil
}
func (m *mockFeeds) Subscribe(ctx context.Context) (<-chan FeedItem, error) {
	ch := make(chan FeedItem)
	go func() { close(ch) }()
	return ch, nil
}

type mockOps struct{}

func (m *mockOps) Name() string              { return "mock_ops" }
func (m *mockOps) Available() (bool, string) { return true, "mock_available" }
func (m *mockOps) ExecuteAction(ctx context.Context, action string, params map[string]interface{}) (interface{}, error) {
	return nil, nil
}

type mockTray struct{}

func (m *mockTray) Name() string                                           { return "mock_tray" }
func (m *mockTray) Available() (bool, string)                              { return true, "mock_available" }
func (m *mockTray) SetStatus(ctx context.Context, status TrayStatus) error { return nil }

func TestBuildManifest(t *testing.T) {
	reg := &ProviderRegistry{
		Telemetry: &mockTelemetry{},
		Audio:     &mockAudio{},
		Media:     &mockMedia{},
		Input:     &mockInput{},
		WindowMgr: &mockWindowMgr{},
		PTY:       &mockPTY{},
		Feeds:     &mockFeeds{},
		Ops:       &mockOps{},
		Tray:      &mockTray{},
	}

	host := domain.HostMetadata{
		OS:            "linux",
		Arch:          "amd64",
		Hostname:      "lab-host",
		UptimeSeconds: 120,
		CGO:           false,
	}

	manifest := reg.BuildManifest(host)
	if manifest == nil {
		t.Fatal("expected non-nil manifest")
	}

	if manifest.Host.Hostname != "lab-host" {
		t.Errorf("expected hostname lab-host, got %s", manifest.Host.Hostname)
	}

	// Verify 9 canonical scopes
	if len(manifest.Scopes) != 9 {
		t.Errorf("expected 9 scopes, got %d", len(manifest.Scopes))
	}

	expectedScopes := []domain.Scope{
		domain.ScopeHUDView,
		domain.ScopeTelemetryRead,
		domain.ScopeMacrosExec,
		domain.ScopeAudioWrite,
		domain.ScopeInputPointer,
		domain.ScopeInputKeyboard,
		domain.ScopeMirrorView,
		domain.ScopeTerminalPTY,
		domain.ScopeOpsAdmin,
	}

	for _, expected := range expectedScopes {
		found := false
		for _, s := range manifest.Scopes {
			if s == expected {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected scope %s in manifest", expected)
		}
	}

	// Verify 3 client tiers
	if len(manifest.ClientTiers) != 3 {
		t.Errorf("expected 3 client tiers, got %d", len(manifest.ClientTiers))
	}

	tiers := []string{"modern", "legacy", "eink"}
	for _, tier := range tiers {
		if _, ok := manifest.ClientTiers[tier]; !ok {
			t.Errorf("expected client tier %s in manifest", tier)
		}
	}

	foundTelemetry := false
	for _, p := range manifest.Providers {
		if p.Name == "telemetry" {
			foundTelemetry = true
			if !p.Available {
				t.Errorf("expected telemetry to be available")
			}
			if p.Tier != "native" {
				t.Errorf("expected tier native, got %s", p.Tier)
			}
		}
	}

	if !foundTelemetry {
		t.Errorf("telemetry provider not found in manifest")
	}
}
