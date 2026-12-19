//go:build !darwin

package darwin

import (
	"context"
	"fmt"
	"sync"
	"time"

	"cyberdeck/internal/providers"
)

// darwinTelemetry implements TelemetryProvider but returns unsupported_os.
type darwinTelemetry struct {
	mu sync.RWMutex
}

func (d *darwinTelemetry) Name() string { return "darwin_telemetry" }

func (d *darwinTelemetry) Available() (bool, string) { return false, "unsupported_os" }

func (d *darwinTelemetry) GetSnapshot(ctx context.Context) (*providers.TelemetrySnapshot, error) {
	return nil, fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinTelemetry) StreamDeltas(ctx context.Context, interval time.Duration) (<-chan providers.TelemetrySnapshot, error) {
	return nil, fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinTelemetry) Subscribe(channel string) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinTelemetry) Unsubscribe(channel string) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

// darwinAudio implements AudioProvider but returns unsupported_os.
type darwinAudio struct{}

func (d *darwinAudio) Name() string { return "darwin_audio" }

func (d *darwinAudio) Available() (bool, string) { return false, "unsupported_os" }

func (d *darwinAudio) ListEndpoints(ctx context.Context) ([]providers.AudioEndpoint, error) {
	return nil, fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinAudio) SetVolume(ctx context.Context, endpointID string, volume float64) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinAudio) SetMute(ctx context.Context, endpointID string, muted bool) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinAudio) ListAppSessions(ctx context.Context) ([]providers.AudioSession, error) {
	return nil, fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinAudio) SetAppVolume(ctx context.Context, sessionID string, volume float64) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinAudio) SetAppMute(ctx context.Context, sessionID string, muted bool) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

// darwinMedia implements MediaProvider but returns unsupported_os.
type darwinMedia struct{}

func (d *darwinMedia) Name() string { return "darwin_media" }

func (d *darwinMedia) Available() (bool, string) { return false, "unsupported_os" }

func (d *darwinMedia) GetPlaybackState(ctx context.Context) (*providers.MediaPlaybackState, error) {
	return nil, fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinMedia) PlayPause(ctx context.Context) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinMedia) Next(ctx context.Context) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinMedia) Previous(ctx context.Context) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

// darwinInput implements InputProvider but returns unsupported_os.
type darwinInput struct{}

func (d *darwinInput) Name() string { return "darwin_input" }

func (d *darwinInput) Available() (bool, string) { return false, "unsupported_os" }

func (d *darwinInput) SendKeyPress(ctx context.Context, key string, modifiers []string) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinInput) SendKeyCombo(ctx context.Context, keys []string) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinInput) MouseMove(ctx context.Context, x, y int) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinInput) MouseClick(ctx context.Context, button string) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinInput) MouseMoveRelative(ctx context.Context, dx, dy int) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinInput) MouseScroll(ctx context.Context, dx, dy int) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

// darwinWindowMgr implements WindowMgrProvider but returns unsupported_os.
type darwinWindowMgr struct{}

func (d *darwinWindowMgr) Name() string { return "darwin_window_mgr" }

func (d *darwinWindowMgr) Available() (bool, string) { return false, "unsupported_os" }

func (d *darwinWindowMgr) ListWindows(ctx context.Context) ([]providers.WindowInfo, error) {
	return nil, fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinWindowMgr) FocusWindow(ctx context.Context, windowID string) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinWindowMgr) CloseWindow(ctx context.Context, windowID string) error {
	return fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinWindowMgr) WatchActiveWindow(ctx context.Context) (<-chan providers.WindowInfo, error) {
	return nil, fmt.Errorf("provider unavailable: unsupported_os")
}

func (d *darwinWindowMgr) WatchLockState(ctx context.Context) (<-chan bool, error) {
	return nil, fmt.Errorf("provider unavailable: unsupported_os")
}

// darwinOps implements OpsProvider but returns unsupported_os.
type darwinOps struct{}

func (d *darwinOps) Name() string { return "darwin_ops" }

func (d *darwinOps) Available() (bool, string) { return false, "unsupported_os" }

func (d *darwinOps) ExecuteAction(ctx context.Context, action string, params map[string]interface{}) (interface{}, error) {
	return nil, fmt.Errorf("provider unavailable: unsupported_os")
}
