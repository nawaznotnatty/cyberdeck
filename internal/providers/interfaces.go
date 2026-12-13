package providers

import (
	"context"
	"io"
	"time"

	"cyberdeck/internal/domain"
)

// TelemetrySnapshot represents a set of metrics collected from the host OS.
type TelemetrySnapshot struct {
	Timestamp   time.Time              `json:"timestamp"`
	CPUPercent  float64                `json:"cpu_percent"`
	CPUCores    []float64              `json:"cpu_cores,omitempty"`
	MemoryUsed  uint64                 `json:"memory_used_bytes"`
	MemoryTotal uint64                 `json:"memory_total_bytes"`
	NetworkRx   uint64                 `json:"network_rx_bytes_per_sec"`
	NetworkTx   uint64                 `json:"network_tx_bytes_per_sec"`
	DiskUsage   float64                `json:"disk_usage_percent"`
	Custom      map[string]interface{} `json:"custom,omitempty"`
}

// TelemetryProvider gathers user-mode machine telemetry.
type TelemetryProvider interface {
	Name() string
	Available() (bool, string)
	GetSnapshot(ctx context.Context) (*TelemetrySnapshot, error)
	StreamDeltas(ctx context.Context, interval time.Duration) (<-chan TelemetrySnapshot, error)
	Subscribe(channel string) error
	Unsubscribe(channel string) error
}

// AudioEndpoint models an input or output audio device.
type AudioEndpoint struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	IsDefault bool    `json:"is_default"`
	Volume    float64 `json:"volume"` // 0.0 to 1.0
	Muted     bool    `json:"muted"`
	IsInput   bool    `json:"is_input"`
}

// AudioSession models an active audio session (application).
type AudioSession struct {
	ID      string  `json:"id"`
	AppName string  `json:"app_name"`
	PID     int     `json:"pid"`
	Volume  float64 `json:"volume"`
	Muted   bool    `json:"muted"`
}

// AudioProvider manages system volume and audio endpoint discovery.
type AudioProvider interface {
	Name() string
	Available() (bool, string)
	ListEndpoints(ctx context.Context) ([]AudioEndpoint, error)
	SetVolume(ctx context.Context, endpointID string, volume float64) error
	SetMute(ctx context.Context, endpointID string, muted bool) error
	ListAppSessions(ctx context.Context) ([]AudioSession, error)
	SetAppVolume(ctx context.Context, sessionID string, volume float64) error
	SetAppMute(ctx context.Context, sessionID string, muted bool) error
}

// MediaPlaybackState describes current media session status.
type MediaPlaybackState struct {
	Title    string        `json:"title"`
	Artist   string        `json:"artist"`
	Album    string        `json:"album"`
	Status   string        `json:"status"` // "playing", "paused", "stopped"
	Position time.Duration `json:"position"`
	Duration time.Duration `json:"duration"`
}

// MediaProvider controls active system media sessions.
type MediaProvider interface {
	Name() string
	Available() (bool, string)
	GetPlaybackState(ctx context.Context) (*MediaPlaybackState, error)
	PlayPause(ctx context.Context) error
	Next(ctx context.Context) error
	Previous(ctx context.Context) error
}

// InputProvider synthesizes keyboard and pointer actions.
type InputProvider interface {
	Name() string
	Available() (bool, string)
	SendKeyPress(ctx context.Context, key string, modifiers []string) error
	SendKeyCombo(ctx context.Context, keys []string) error
	MouseMove(ctx context.Context, x, y int) error
	MouseClick(ctx context.Context, button string) error
	MouseMoveRelative(ctx context.Context, dx, dy int) error
	MouseScroll(ctx context.Context, dx, dy int) error
}

// MirrorProvider captures display surfaces for streaming or e-ink generation.
type MirrorProvider interface {
	Name() string
	Available() (bool, string)
	CaptureFrame(ctx context.Context, displayID string) ([]byte, error)
}

// PTYSession represents an active pseudo-terminal connection.
type PTYSession interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
}

// PTYProvider manages local terminal sessions for the operator.
type PTYProvider interface {
	Name() string
	Available() (bool, string)
	OpenSession(ctx context.Context, shell string, cols, rows int) (PTYSession, error)
}

// WindowInfo describes a desktop window.
type WindowInfo struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	AppClass string `json:"app_class"`
	Focused  bool   `json:"focused"`
	Geometry string `json:"geometry,omitempty"`
}

// WindowMgrProvider controls window focus and layout (Wayland-first, X11 fallback, Win32).
type WindowMgrProvider interface {
	Name() string
	Available() (bool, string)
	ListWindows(ctx context.Context) ([]WindowInfo, error)
	FocusWindow(ctx context.Context, windowID string) error
	CloseWindow(ctx context.Context, windowID string) error
	WatchActiveWindow(ctx context.Context) (<-chan WindowInfo, error)
	WatchLockState(ctx context.Context) (<-chan bool, error)
}

// FeedItem models an incoming notification or event.
type FeedItem struct {
	ID        string    `json:"id"`
	Source    string    `json:"source"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Severity  string    `json:"severity"` // "info", "warn", "critical"
	Timestamp time.Time `json:"timestamp"`
}

// FeedsProvider aggregates notifications and RSS/status feeds.
type FeedsProvider interface {
	Name() string
	Available() (bool, string)
	PollFeeds(ctx context.Context) ([]FeedItem, error)
	Subscribe(ctx context.Context) (<-chan FeedItem, error)
}

// OpsProvider executes operator workflows, system power control, and scripts.
type OpsProvider interface {
	Name() string
	Available() (bool, string)
	ExecuteAction(ctx context.Context, action string, params map[string]interface{}) (interface{}, error)
}

// TrayStatus models system tray / notification area status indicators.
type TrayStatus struct {
	IconID  string `json:"icon_id"`
	Tooltip string `json:"tooltip"`
	Active  bool   `json:"active"`
}

// TrayProvider controls system tray integration.
type TrayProvider interface {
	Name() string
	Available() (bool, string)
	SetStatus(ctx context.Context, status TrayStatus) error
}

// ProviderRegistry consolidates all provider subsystems.
type ProviderRegistry struct {
	Telemetry TelemetryProvider
	Audio     AudioProvider
	Media     MediaProvider
	Input     InputProvider
	Mirror    MirrorProvider
	PTY       PTYProvider
	WindowMgr WindowMgrProvider
	Feeds     FeedsProvider
	Ops       OpsProvider
	Tray      TrayProvider
}

// BuildManifest constructs a domain CapabilityManifest from registered providers.
func (r *ProviderRegistry) BuildManifest(host domain.HostMetadata) *domain.CapabilityManifest {
	var statuses []domain.ProviderStatus

	register := func(name string, p interface {
		Available() (bool, string)
	}, refreshHz float64) {
		if p == nil {
			statuses = append(statuses, domain.ProviderStatus{
				Name:          name,
				Available:     false,
				Reason:        "provider_unregistered",
				Tier:          "fallback",
				RefreshRateHz: 0,
			})
			return
		}
		avail, reason := p.Available()
		tier := "native"
		if !avail {
			tier = "fallback"
		}
		statuses = append(statuses, domain.ProviderStatus{
			Name:          name,
			Available:     avail,
			Reason:        reason,
			Tier:          tier,
			RefreshRateHz: refreshHz,
		})
	}

	register("telemetry", r.Telemetry, 10.0)
	register("audio", r.Audio, 1.0)
	register("media", r.Media, 1.0)
	register("input", r.Input, 60.0)
	register("mirror", r.Mirror, 30.0)
	register("pty", r.PTY, 0)
	register("window_mgr", r.WindowMgr, 2.0)
	register("feeds", r.Feeds, 0.2)
	register("ops", r.Ops, 0)
	register("tray", r.Tray, 0)

	return &domain.CapabilityManifest{
		Version:   "1.0.0",
		Host:      host,
		Providers: statuses,
		Scopes: []domain.Scope{
			domain.ScopeHUDView,
			domain.ScopeTelemetryRead,
			domain.ScopeMacrosExec,
			domain.ScopeAudioWrite,
			domain.ScopeInputPointer,
			domain.ScopeInputKeyboard,
			domain.ScopeMirrorView,
			domain.ScopeTerminalPTY,
			domain.ScopeOpsAdmin,
		},
		ClientTiers: map[string][]string{
			"modern": {"websocket", "sse", "longpoll", "drag_drop", "plugins", "pty"},
			"legacy": {"sse", "longpoll", "drag_drop"},
			"eink":   {"api", "render"},
		},
	}
}
