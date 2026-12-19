package linux

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"cyberdeck/internal/providers"
)

// audioProvider implements providers.AudioProvider for Linux.
type audioProvider struct {
	backend string
}

func NewAudio() providers.AudioProvider {
	// Try PipeWire (wpctl), then PulseAudio (pactl), then unavailable
	if _, err := exec.LookPath("wpctl"); err == nil {
		return &audioProvider{backend: "pipewire"}
	}
	if _, err := exec.LookPath("pactl"); err == nil {
		return &audioProvider{backend: "pulseaudio"}
	}
	return &audioProvider{backend: "no_audio_backend"}
}

func (a *audioProvider) Name() string {
	return "linux_audio"
}

func (a *audioProvider) Available() (bool, string) {
	if a.backend == "no_audio_backend" {
		return false, "no_audio_backend"
	}
	return true, ""
}

func (a *audioProvider) ListEndpoints(ctx context.Context) ([]providers.AudioEndpoint, error) {
	return nil, fmt.Errorf("not implemented")
}

func (a *audioProvider) SetVolume(ctx context.Context, endpointID string, volume float64) error {
	return fmt.Errorf("not implemented")
}

func (a *audioProvider) SetMute(ctx context.Context, endpointID string, muted bool) error {
	return fmt.Errorf("not implemented")
}

func (a *audioProvider) ListAppSessions(ctx context.Context) ([]providers.AudioSession, error) {
	return nil, fmt.Errorf("not implemented")
}

func (a *audioProvider) SetAppVolume(ctx context.Context, sessionID string, volume float64) error {
	return fmt.Errorf("not implemented")
}

func (a *audioProvider) SetAppMute(ctx context.Context, sessionID string, muted bool) error {
	return fmt.Errorf("not implemented")
}

// mediaProvider implements providers.MediaProvider for Linux.
type mediaProvider struct {
	backend string
}

func NewMedia() providers.MediaProvider {
	// Try MPRIS (playerctl), then unavailable
	if _, err := exec.LookPath("playerctl"); err == nil {
		return &mediaProvider{backend: "mpris"}
	}
	return &mediaProvider{backend: "no_media_backend"}
}

func (m *mediaProvider) Name() string {
	return "linux_media"
}

func (m *mediaProvider) Available() (bool, string) {
	if m.backend == "no_media_backend" {
		return false, "no_media_backend"
	}
	return true, ""
}

func (m *mediaProvider) GetPlaybackState(ctx context.Context) (*providers.MediaPlaybackState, error) {
	return nil, fmt.Errorf("not implemented")
}

func (m *mediaProvider) PlayPause(ctx context.Context) error {
	return fmt.Errorf("not implemented")
}

func (m *mediaProvider) Next(ctx context.Context) error {
	return fmt.Errorf("not implemented")
}

func (m *mediaProvider) Previous(ctx context.Context) error {
	return fmt.Errorf("not implemented")
}

// windowMgrProvider implements providers.WindowMgrProvider for Linux.
type windowMgrProvider struct {
	backend string
}

func NewWindowMgr() providers.WindowMgrProvider {
	_, avail, _ := DetectDisplayBackend(os.Getenv("WAYLAND_DISPLAY"), os.Getenv("DISPLAY"))
	if !avail {
		return &windowMgrProvider{backend: "no_display"}
	}

	// Wayland: try hyprctl (Hyprland), then swaymsg (Sway)
	if _, err := exec.LookPath("hyprctl"); err == nil {
		return &windowMgrProvider{backend: "wayland_hyprland"}
	}
	if _, err := exec.LookPath("swaymsg"); err == nil {
		return &windowMgrProvider{backend: "wayland_sway"}
	}

	// X11 fallback: try wmctrl, then xdotool
	if _, err := exec.LookPath("wmctrl"); err == nil {
		return &windowMgrProvider{backend: "x11_wmctrl"}
	}
	if _, err := exec.LookPath("xdotool"); err == nil {
		return &windowMgrProvider{backend: "x11_xdotool"}
	}

	return &windowMgrProvider{backend: "no_display"}
}

func (w *windowMgrProvider) Name() string {
	return "linux_window_mgr"
}

func (w *windowMgrProvider) Available() (bool, string) {
	if w.backend == "no_display" {
		return false, "no_display"
	}
	return true, ""
}

func (w *windowMgrProvider) ListWindows(ctx context.Context) ([]providers.WindowInfo, error) {
	return nil, fmt.Errorf("not implemented")
}

func (w *windowMgrProvider) FocusWindow(ctx context.Context, windowID string) error {
	return fmt.Errorf("not implemented")
}

func (w *windowMgrProvider) CloseWindow(ctx context.Context, windowID string) error {
	return fmt.Errorf("not implemented")
}

func (w *windowMgrProvider) WatchActiveWindow(ctx context.Context) (<-chan providers.WindowInfo, error) {
	ch := make(chan providers.WindowInfo)
	close(ch)
	return ch, nil
}

func (w *windowMgrProvider) WatchLockState(ctx context.Context) (<-chan bool, error) {
	ch := make(chan bool)
	close(ch)
	return ch, nil
}

// inputProvider implements providers.InputProvider for Linux.
type inputProvider struct {
	backend string
}

func NewInput() providers.InputProvider {
	_, avail, _ := DetectDisplayBackend(os.Getenv("WAYLAND_DISPLAY"), os.Getenv("DISPLAY"))
	if !avail {
		return &inputProvider{backend: "no_display"}
	}

	// Wayland: try ydotool, then wtype
	if _, err := exec.LookPath("ydotool"); err == nil {
		return &inputProvider{backend: "wayland_ydotool"}
	}
	if _, err := exec.LookPath("wtype"); err == nil {
		return &inputProvider{backend: "wayland_wtype"}
	}

	// X11: try xdotool
	if _, err := exec.LookPath("xdotool"); err == nil {
		return &inputProvider{backend: "x11_xdotool"}
	}

	return &inputProvider{backend: "no_input_backend"}
}

func (i *inputProvider) Name() string {
	return "linux_input"
}

func (i *inputProvider) Available() (bool, string) {
	if i.backend == "no_display" {
		return false, "no_display"
	}
	if i.backend == "no_input_backend" {
		return false, "no_input_backend"
	}
	return true, ""
}

func (i *inputProvider) SendKeyPress(ctx context.Context, key string, modifiers []string) error {
	return fmt.Errorf("not implemented")
}

func (i *inputProvider) SendKeyCombo(ctx context.Context, keys []string) error {
	return fmt.Errorf("not implemented")
}

func (i *inputProvider) MouseMove(ctx context.Context, x, y int) error {
	return fmt.Errorf("not implemented")
}

func (i *inputProvider) MouseClick(ctx context.Context, button string) error {
	return fmt.Errorf("not implemented")
}

func (i *inputProvider) MouseMoveRelative(ctx context.Context, dx, dy int) error {
	return fmt.Errorf("not implemented")
}

func (i *inputProvider) MouseScroll(ctx context.Context, dx, dy int) error {
	return fmt.Errorf("not implemented")
}

// opsProvider implements providers.OpsProvider for Linux.
type opsProvider struct{}

func NewOps() providers.OpsProvider {
	return &opsProvider{}
}

func (o *opsProvider) Name() string {
	return "linux_ops"
}

func (o *opsProvider) Available() (bool, string) {
	return true, ""
}

// ExecuteAction executes a closed-whitelist of operators.
// Allowed actions: "ping", "uptime", "hostname".
// All other actions are rejected with an error.
func (o *opsProvider) ExecuteAction(ctx context.Context, action string, params map[string]interface{}) (interface{}, error) {
	switch action {
	case "ping":
		// ping - return result of ping command
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "ping", "-c", "1", "127.0.0.1")
		var out strings.Builder
		cmd.Stdout = &out
		err := cmd.Run()
		if err != nil {
			return nil, fmt.Errorf("ping failed: %w", err)
		}
		return out.String(), nil

	case "uptime":
		// uptime - read from /proc/uptime or run uptime command
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "uptime")
		var out strings.Builder
		cmd.Stdout = &out
		err := cmd.Run()
		if err != nil {
			return nil, fmt.Errorf("uptime failed: %w", err)
		}
		return out.String(), nil

	case "hostname":
		// hostname - return system hostname
		return os.Hostname()

	default:
		return nil, fmt.Errorf("action not in allowlist: %s", action)
	}
}

// NewRegistry creates a ProviderRegistry with all Linux providers populated.
func NewRegistry() *providers.ProviderRegistry {
	var tel providers.TelemetryProvider
	if runtime.GOOS == "linux" {
		tel = NewTelemetry()
	} else {
		// Use stub for non-Linux
		tel = NewTelemetry()
	}

	return &providers.ProviderRegistry{
		Telemetry: tel,
		Audio:     NewAudio(),
		Media:     NewMedia(),
		Input:     NewInput(),
		WindowMgr: NewWindowMgr(),
		Ops:       NewOps(),
	}
}
