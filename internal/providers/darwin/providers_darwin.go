//go:build darwin

package darwin

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"cyberdeck/internal/providers"
)

// darwinTelemetry implements TelemetryProvider for macOS.
type darwinTelemetry struct {
	mu sync.RWMutex
}

func (d *darwinTelemetry) Name() string { return "darwin_telemetry" }

func (d *darwinTelemetry) Available() (bool, string) { return true, "" }

func (d *darwinTelemetry) GetSnapshot(ctx context.Context) (*providers.TelemetrySnapshot, error) {
	// Get memory info
	memTotal, err := getMemoryTotal()
	if err != nil {
		return nil, err
	}

	// Get memory used via vm_stat
	memUsed, err := getMemoryUsed()
	if err != nil {
		return nil, err
	}

	// Get disk usage
	diskPct, err := getDiskUsage()
	if err != nil {
		return nil, err
	}

	// Get network stats
	rx, tx, err := getNetworkStats()
	if err != nil {
		return nil, err
	}

	return &providers.TelemetrySnapshot{
		Timestamp:   time.Now(),
		CPUPercent:  0, // Would require CPU sampling
		MemoryUsed:  memUsed,
		MemoryTotal: memTotal,
		NetworkRx:   rx,
		NetworkTx:   tx,
		DiskUsage:   diskPct,
	}, nil
}

func (d *darwinTelemetry) StreamDeltas(ctx context.Context, interval time.Duration) (<-chan providers.TelemetrySnapshot, error) {
	return StreamDeltas(ctx, interval, d.GetSnapshot)
}

func (d *darwinTelemetry) Subscribe(channel string) error {
	return nil
}

func (d *darwinTelemetry) Unsubscribe(channel string) error {
	return nil
}

// darwinAudio implements AudioProvider for macOS.
type darwinAudio struct{}

func (d *darwinAudio) Name() string { return "darwin_audio" }

func (d *darwinAudio) Available() (bool, string) {
	// osascript can always be used
	return true, ""
}

func (d *darwinAudio) ListEndpoints(ctx context.Context) ([]providers.AudioEndpoint, error) {
	return []providers.AudioEndpoint{
		{ID: "default", Name: "Default Device", IsDefault: true, Volume: 0.5, Muted: false, IsInput: false},
	}, nil
}

func (d *darwinAudio) SetVolume(ctx context.Context, endpointID string, volume float64) error {
	return fmt.Errorf("volume control requires osascript: not yet implemented")
}

func (d *darwinAudio) SetMute(ctx context.Context, endpointID string, muted bool) error {
	return fmt.Errorf("mute control requires osascript: not yet implemented")
}

func (d *darwinAudio) ListAppSessions(ctx context.Context) ([]providers.AudioSession, error) {
	return nil, fmt.Errorf("app sessions require osascript: not yet implemented")
}

func (d *darwinAudio) SetAppVolume(ctx context.Context, sessionID string, volume float64) error {
	return fmt.Errorf("app volume control requires osascript: not yet implemented")
}

func (d *darwinAudio) SetAppMute(ctx context.Context, sessionID string, muted bool) error {
	return fmt.Errorf("app mute control requires osascript: not yet implemented")
}

// darwinMedia implements MediaProvider for macOS.
type darwinMedia struct{}

func (d *darwinMedia) Name() string { return "darwin_media" }

func (d *darwinMedia) Available() (bool, string) {
	// osascript can detect media
	return true, ""
}

func (d *darwinMedia) GetPlaybackState(ctx context.Context) (*providers.MediaPlaybackState, error) {
	return nil, fmt.Errorf("media playback state requires osascript: not yet implemented")
}

func (d *darwinMedia) PlayPause(ctx context.Context) error {
	return fmt.Errorf("play/pause requires osascript: not yet implemented")
}

func (d *darwinMedia) Next(ctx context.Context) error {
	return fmt.Errorf("next track requires osascript: not yet implemented")
}

func (d *darwinMedia) Previous(ctx context.Context) error {
	return fmt.Errorf("previous track requires osascript: not yet implemented")
}

// darwinInput implements InputProvider for macOS.
type darwinInput struct{}

func (d *darwinInput) Name() string { return "darwin_input" }

func (d *darwinInput) Available() (bool, string) {
	// We can synthesize input
	return true, ""
}

func (d *darwinInput) SendKeyPress(ctx context.Context, key string, modifiers []string) error {
	return fmt.Errorf("keyboard input requires accessibility permissions: not yet implemented")
}

func (d *darwinInput) SendKeyCombo(ctx context.Context, keys []string) error {
	return fmt.Errorf("key combo requires accessibility permissions: not yet implemented")
}

func (d *darwinInput) MouseMove(ctx context.Context, x, y int) error {
	return fmt.Errorf("mouse control requires accessibility permissions: not yet implemented")
}

func (d *darwinInput) MouseClick(ctx context.Context, button string) error {
	return fmt.Errorf("mouse click requires accessibility permissions: not yet implemented")
}

func (d *darwinInput) MouseMoveRelative(ctx context.Context, dx, dy int) error {
	return fmt.Errorf("mouse movement requires accessibility permissions: not yet implemented")
}

func (d *darwinInput) MouseScroll(ctx context.Context, dx, dy int) error {
	return fmt.Errorf("mouse scroll requires accessibility permissions: not yet implemented")
}

// darwinWindowMgr implements WindowMgrProvider for macOS.
type darwinWindowMgr struct{}

func (d *darwinWindowMgr) Name() string { return "darwin_window_mgr" }

func (d *darwinWindowMgr) Available() (bool, string) {
	// We can control windows
	return true, ""
}

func (d *darwinWindowMgr) ListWindows(ctx context.Context) ([]providers.WindowInfo, error) {
	return nil, fmt.Errorf("window listing requires accessibility permissions: not yet implemented")
}

func (d *darwinWindowMgr) FocusWindow(ctx context.Context, windowID string) error {
	return fmt.Errorf("window focus requires accessibility permissions: not yet implemented")
}

func (d *darwinWindowMgr) CloseWindow(ctx context.Context, windowID string) error {
	return fmt.Errorf("window close requires accessibility permissions: not yet implemented")
}

func (d *darwinWindowMgr) WatchActiveWindow(ctx context.Context) (<-chan providers.WindowInfo, error) {
	ch := make(chan providers.WindowInfo)
	go func() { close(ch) }()
	return ch, nil
}

func (d *darwinWindowMgr) WatchLockState(ctx context.Context) (<-chan bool, error) {
	ch := make(chan bool)
	go func() { close(ch) }()
	return ch, nil
}

// darwinOps implements OpsProvider with a closed allowlist.
type darwinOps struct{}

var allowedOps = map[string]bool{
	"ping":     true,
	"hostname": true,
}

func (d *darwinOps) Name() string { return "darwin_ops" }

func (d *darwinOps) Available() (bool, string) {
	return true, ""
}

func (d *darwinOps) ExecuteAction(ctx context.Context, action string, params map[string]interface{}) (interface{}, error) {
	if !allowedOps[action] {
		return nil, fmt.Errorf("action not in allowlist: %s", action)
	}

	switch action {
	case "ping":
		return nil, nil
	case "hostname":
		hostname, err := getHostname()
		if err != nil {
			return nil, err
		}
		return hostname, nil
	}

	return nil, fmt.Errorf("unknown action: %s", action)
}

// getMemoryTotal uses sysctl -n hw.memsize
func getMemoryTotal() (uint64, error) {
	cmd := exec.Command("sysctl", "-n", "hw.memsize")
	output, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	val, err := strconv.ParseUint(strings.TrimSpace(string(output)), 10, 64)
	if err != nil {
		return 0, err
	}
	return val, nil
}

// getMemoryUsed uses vm_stat and ParseVMStat
func getMemoryUsed() (uint64, error) {
	cmd := exec.Command("vm_stat")
	output, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	return ParseVMStat(string(output))
}

// getDiskUsage uses df -k /
func getDiskUsage() (float64, error) {
	cmd := exec.Command("df", "-k", "/")
	output, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	return ParseDF(string(output))
}

// getNetworkStats uses netstat -ib
func getNetworkStats() (uint64, uint64, error) {
	cmd := exec.Command("netstat", "-ib")
	output, err := cmd.Output()
	if err != nil {
		return 0, 0, err
	}
	return ParseNetstat(string(output))
}

// getHostname uses sysctl -n kern.hostname
func getHostname() (string, error) {
	cmd := exec.Command("sysctl", "-n", "kern.hostname")
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

// StreamDeltas implements a shared race-free ticker loop that sends snapshots
// and closes the channel promptly on ctx.Done().
func StreamDeltas(ctx context.Context, interval time.Duration, fetch func(context.Context) (*providers.TelemetrySnapshot, error)) (<-chan providers.TelemetrySnapshot, error) {
	ch := make(chan providers.TelemetrySnapshot)

	go func() {
		defer close(ch)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				snap, err := fetch(ctx)
				if err != nil {
					continue
				}
				select {
				case ch <- *snap:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	return ch, nil
}
