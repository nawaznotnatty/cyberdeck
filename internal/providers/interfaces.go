package providers

import (
	"context"
	"time"
)

// CapabilityInfo reports whether a host OS provider is active and why if degraded.
type CapabilityInfo struct {
	Available bool   `json:"available"`
	Backend   string `json:"backend"`
	Detail    string `json:"detail,omitempty"`
}

// HostCapabilities aggregates runtime capabilities advertised on /api/v1/capabilities.
type HostCapabilities struct {
	OS        string         `json:"os"`
	Arch      string         `json:"arch"`
	Telemetry CapabilityInfo `json:"telemetry"`
	Audio     CapabilityInfo `json:"audio"`
	Media     CapabilityInfo `json:"media"`
	Input     CapabilityInfo `json:"input"`
	Mirror    CapabilityInfo `json:"mirror"`
	PTY       CapabilityInfo `json:"pty"`
	Window    CapabilityInfo `json:"window"`
	Feeds     CapabilityInfo `json:"feeds"`
	Tray      CapabilityInfo `json:"tray"`
	WebRTC    CapabilityInfo `json:"webrtc"`
	HostState string         `json:"hostState"` // active | locked | sleeping
}

// TelemetryData is the provider-level host metric snapshot.
type TelemetryData struct {
	Timestamp     time.Time      `json:"timestamp"`
	CPUPercent    float64        `json:"cpuPercent"`
	CPUCores      []float64      `json:"cpuCores,omitempty"`
	CPUTempC      float64        `json:"cpuTempC,omitempty"`
	MemUsedBytes  uint64         `json:"memUsedBytes"`
	MemTotalBytes uint64         `json:"memTotalBytes"`
	MemPercent    float64        `json:"memPercent"`
	DiskUsedBytes uint64         `json:"diskUsedBytes"`
	DiskTotal     uint64         `json:"diskTotalBytes"`
	DiskPercent   float64        `json:"diskPercent"`
	NetRxBps      float64        `json:"netRxBps"`
	NetTxBps      float64        `json:"netTxBps"`
	GPUPercent    float64        `json:"gpuPercent,omitempty"`
	GPUTempC      float64        `json:"gpuTempC,omitempty"`
	GPUName       string         `json:"gpuName,omitempty"`
	FanRPM        int            `json:"fanRpm,omitempty"`
	BatteryPct    float64        `json:"batteryPct,omitempty"`
	BatteryCharge bool           `json:"batteryCharging,omitempty"`
	HasBattery    bool           `json:"hasBattery,omitempty"`
	UptimeSec     uint64         `json:"uptimeSec"`
	Load1         float64        `json:"load1,omitempty"`
	TopProcs      []ProcessStat  `json:"topProcs,omitempty"`
	Containers    int            `json:"containers,omitempty"`
	Source        string         `json:"source"`
	Extra         map[string]any `json:"extra,omitempty"`
}

// ProcessStat captures top resource-consuming processes.
type ProcessStat struct {
	PID    int     `json:"pid"`
	Name   string  `json:"name"`
	CPUPct float64 `json:"cpuPct"`
	MemMB  float64 `json:"memMb"`
}

// TelemetryProvider reads host hardware and system metrics.
type TelemetryProvider interface {
	Capability() CapabilityInfo
	Collect(ctx context.Context) (TelemetryData, error)
}

// AudioApp represents a single application audio stream (sink input / session).
type AudioApp struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Volume float64 `json:"volume"` // 0.0 - 1.0
	Muted  bool    `json:"muted"`
}

// AudioState holds master and per-app audio state.
type AudioState struct {
	MasterVolume float64    `json:"masterVolume"`
	MasterMuted  bool       `json:"masterMuted"`
	OutputDevice string     `json:"outputDevice,omitempty"`
	Apps         []AudioApp `json:"apps,omitempty"`
}

// AudioProvider controls master and per-app audio volume/mute.
type AudioProvider interface {
	Capability() CapabilityInfo
	State(ctx context.Context) (AudioState, error)
	SetMasterVolume(ctx context.Context, vol float64) error
	SetMasterMute(ctx context.Context, muted bool) error
	SetAppVolume(ctx context.Context, appID string, vol float64) error
	SetAppMute(ctx context.Context, appID string, muted bool) error
}

// AudioPeak reports real-time output audio peak and RMS levels in [0.0..1.0].
type AudioPeak struct {
	Peak      float64   `json:"peak"`
	RMS       float64   `json:"rms"`
	Available bool      `json:"available"`
	Source    string    `json:"source"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// AudioPeakProvider is optionally implemented by AudioProviders that support output-only VU peak telemetry.
type AudioPeakProvider interface {
	OutputPeak(ctx context.Context) (AudioPeak, error)
}

// MediaState represents currently playing media metadata.
type MediaState struct {
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	Album       string  `json:"album"`
	Player      string  `json:"player"`
	Status      string  `json:"status"` // Playing | Paused | Stopped
	PositionSec float64 `json:"positionSec"`
	DurationSec float64 `json:"durationSec"`
	ArtURL      string  `json:"artUrl,omitempty"`
}

// MediaProvider integrates with host media transport (MPRIS / SMTC / CoreAudio).
type MediaProvider interface {
	Capability() CapabilityInfo
	State(ctx context.Context) (MediaState, error)
	Command(ctx context.Context, cmd string, value float64) error
}

// InputEvent represents a remote pointer or keyboard action.
type InputEvent struct {
	Kind   string `json:"kind"` // move | click | scroll | key | text
	DX     int    `json:"dx,omitempty"`
	DY     int    `json:"dy,omitempty"`
	Button string `json:"button,omitempty"` // left | right | middle
	Key    string `json:"key,omitempty"`
	Text   string `json:"text,omitempty"`
	Down   *bool  `json:"down,omitempty"`
}

// InputProvider injects remote pointer/keyboard events on the desktop.
type InputProvider interface {
	Capability() CapabilityInfo
	Inject(ctx context.Context, ev InputEvent) error
}

// MirrorProvider captures desktop frames for MJPEG/JPEG and optional WebRTC streaming.
type MirrorProvider interface {
	Capability() CapabilityInfo
	CaptureJPEG(ctx context.Context, maxWidth, quality int) ([]byte, error)
	Displays() []string
}

// PTYSession represents a running pseudo-terminal session.
type PTYSession interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Resize(cols, rows uint16) error
	Close() error
}

// PTYProvider spawns pseudo-terminal sessions gated by terminal:pty + ARMED.
type PTYProvider interface {
	Capability() CapabilityInfo
	Start(ctx context.Context, shell string, cols, rows uint16) (PTYSession, error)
}

// WindowInfo reports the active foreground window.
type WindowInfo struct {
	AppID     string `json:"appId"`
	Title     string `json:"title"`
	Class     string `json:"class,omitempty"`
	Workspace string `json:"workspace,omitempty"`
}

// WindowEvent notifies listeners about active-window or lock/unlock transitions.
type WindowEvent struct {
	Kind   string     `json:"kind"` // active_window | lock | unlock
	Window WindowInfo `json:"window,omitempty"`
}

// WindowProvider listens for active-window and host lock/unlock events.
type WindowProvider interface {
	Capability() CapabilityInfo
	ActiveWindow(ctx context.Context) (WindowInfo, error)
	Watch(ctx context.Context, out chan<- WindowEvent) error
	FocusWindow(ctx context.Context, appID string) error
	CloseActive(ctx context.Context) error
	SwitchWorkspace(ctx context.Context, target string) error
}

// FeedSnapshot holds fetched external/local informational feeds.
type FeedSnapshot struct {
	UpdatedAt time.Time       `json:"updatedAt"`
	Weather   map[string]any  `json:"weather,omitempty"`
	HN        []FeedItem      `json:"hn,omitempty"`
	Markets   []MarketQuote   `json:"markets,omitempty"`
	Services  []ServiceStatus `json:"services,omitempty"`
	Printer   map[string]any  `json:"printer,omitempty"`
}

// FeedItem represents a headline entry.
type FeedItem struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	Score int    `json:"score,omitempty"`
}

// MarketQuote represents a market ticker reading.
type MarketQuote struct {
	Symbol string  `json:"symbol"`
	Price  float64 `json:"price"`
	Change float64 `json:"change"`
}

// ServiceStatus represents a Service Radar TCP/HTTP probe result.
type ServiceStatus struct {
	Name      string `json:"name"`
	Target    string `json:"target"`
	Up        bool   `json:"up"`
	LatencyMs int64  `json:"latencyMs"`
	Detail    string `json:"detail,omitempty"`
}

// MacroAction defines a safe user-configured macro.
type MacroAction struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Command  string   `json:"command"`
	Args     []string `json:"args,omitempty"`
	HighRisk bool     `json:"highRisk,omitempty"`
}

// FileEntry describes a file in the sandboxed LAN drop directory.
type FileEntry struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

// ServiceProbe configures a Service Radar TCP/HTTP health probe.
type ServiceProbe struct {
	Name   string `json:"name"`
	Target string `json:"target"` // http(s)://... or tcp://host:port
}

// FeedCacheReader is optionally implemented by FeedsProviders exposing a non-blocking cached snapshot.
type FeedCacheReader interface {
	Cached() FeedSnapshot
}

// ServiceProbeSetter is optionally implemented by FeedsProviders supporting live Service Radar probe updates.
type ServiceProbeSetter interface {
	SetServiceProbes(probes []ServiceProbe)
}

// FeedsProvider manages external feeds, probes, notes, clipboard, file drop, and macros.
type FeedsProvider interface {
	Capability() CapabilityInfo
	Fetch(ctx context.Context) (FeedSnapshot, error)
	ReadClipboard(ctx context.Context) (string, error)
	WriteClipboard(ctx context.Context, text string) error
	RunMacro(ctx context.Context, macro MacroAction) (string, error)
	ListFiles() ([]FileEntry, error)
	SaveFile(name string, data []byte) (FileEntry, error)
	OpenFilePath(name string) (string, error)
}

// TrayCallbacks defines actions invoked from the system tray menu.
type TrayCallbacks struct {
	OnOpenAdmin   func()
	OnCopyPIN     func()
	OnTogglePause func()
	OnQuit        func()
}

// Tray manages an optional desktop system tray icon with headless fallback.
type Tray interface {
	Capability() CapabilityInfo
	Run(ctx context.Context, cb TrayCallbacks) error
	SetStatus(status string)
}

// Bundle collects all host OS providers.
type Bundle struct {
	Telemetry TelemetryProvider
	Audio     AudioProvider
	Media     MediaProvider
	Input     InputProvider
	Mirror    MirrorProvider
	PTY       PTYProvider
	Window    WindowProvider
	Feeds     FeedsProvider
	Tray      Tray
}
