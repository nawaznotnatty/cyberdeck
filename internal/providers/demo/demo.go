package demo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

var (
	_ providers.TelemetryProvider  = (*TelemetryProvider)(nil)
	_ providers.AudioProvider      = (*AudioProvider)(nil)
	_ providers.AudioPeakProvider  = (*AudioProvider)(nil)
	_ providers.MediaProvider      = (*MediaProvider)(nil)
	_ providers.InputProvider      = (*InputProvider)(nil)
	_ providers.MirrorProvider     = (*MirrorProvider)(nil)
	_ providers.PTYProvider        = (*PTYProvider)(nil)
	_ providers.WindowProvider     = (*WindowProvider)(nil)
	_ providers.FeedsProvider      = (*FeedsProvider)(nil)
	_ providers.FeedCacheReader    = (*FeedsProvider)(nil)
	_ providers.ServiceProbeSetter = (*FeedsProvider)(nil)
	_ providers.Tray               = (*TrayProvider)(nil)
)

type sharedState struct {
	mu          sync.Mutex
	dropDir     string
	tick        atomic.Uint64
	audio       providers.AudioState
	media       providers.MediaState
	window      providers.WindowInfo
	clipboard   string
	probes      []providers.ServiceProbe
	cachedFeeds providers.FeedSnapshot
	lastInputs  []providers.InputEvent
	lastMacros  []providers.MacroAction
	trayStatus  string
}

func newSharedState(dropDir string) *sharedState {
	if strings.TrimSpace(dropDir) == "" {
		dropDir = filepath.Join(os.TempDir(), "cyberdeck-demo-drop")
	}
	_ = os.MkdirAll(dropDir, 0o700)

	s := &sharedState{
		dropDir: dropDir,
		audio: providers.AudioState{
			MasterVolume: 0.72,
			MasterMuted:  false,
			OutputDevice: "Cyberdeck Synthetic DAC",
			Apps: []providers.AudioApp{
				{ID: "1", Name: "Browser", Volume: 0.80, Muted: false},
				{ID: "2", Name: "Synth Audio", Volume: 0.65, Muted: false},
				{ID: "3", Name: "Voice Comms", Volume: 0.90, Muted: false},
			},
		},
		media: providers.MediaState{
			Title:       "SYNTHETIC TELEMETRY // CYBERDECK DEMO",
			Artist:      "Cyberdeck Synth",
			Album:       "Field Operations",
			Player:      "demo-player",
			Status:      "Playing",
			PositionSec: 42,
			DurationSec: 240,
		},
		window: providers.WindowInfo{
			AppID:     "cyberdeck-ide",
			Title:     "cyberdeck — main.go [DEMO]",
			Class:     "code",
			Workspace: "1",
		},
		clipboard: "cyberdeck-demo-clipboard",
		probes: []providers.ServiceProbe{
			{Name: "Core Engine", Target: "tcp://127.0.0.1:9443"},
			{Name: "Admin Loopback", Target: "tcp://127.0.0.1:9444"},
			{Name: "LAN Broker", Target: "tcp://10.0.0.20:1883"},
		},
	}
	s.cachedFeeds = s.buildFeedSnapshot(time.Now().UTC(), 0)
	return s
}

// NewBundle constructs a synthetic providers.Bundle (including AudioPeakProvider on Bundle.Audio)
// for `cyberdeck --demo` and deterministic integration testing.
func NewBundle(dropDir string) providers.Bundle {
	s := newSharedState(dropDir)
	return providers.Bundle{
		Telemetry: &TelemetryProvider{s: s},
		Audio:     &AudioProvider{s: s},
		Media:     &MediaProvider{s: s},
		Input:     &InputProvider{s: s},
		Mirror:    &MirrorProvider{s: s},
		PTY:       &PTYProvider{s: s},
		Window:    &WindowProvider{s: s},
		Feeds:     &FeedsProvider{s: s},
		Tray:      &TrayProvider{s: s},
	}
}

// TelemetryProvider emits deterministic oscillating host telemetry with 8 CPU cores.
type TelemetryProvider struct{ s *sharedState }

func (p *TelemetryProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "demo-telemetry"}
}

func (p *TelemetryProvider) Collect(ctx context.Context) (providers.TelemetryData, error) {
	if ctx != nil && ctx.Err() != nil {
		return providers.TelemetryData{}, ctx.Err()
	}
	step := p.s.tick.Add(1)
	phase := float64(step) * 0.45

	cores := make([]float64, 8)
	var sum float64
	for i := range cores {
		wave := 0.5 + 0.48*math.Sin(phase+float64(i)*0.75)
		val := math.Round(wave*1000) / 10.0
		if val < 4.0 {
			val = 4.0
		}
		if val > 98.0 {
			val = 98.0
		}
		cores[i] = val
		sum += val
	}
	cpuAvg := math.Round((sum/float64(len(cores)))*10) / 10.0
	gpu := math.Round((40.0+32.0*(0.5+0.5*math.Cos(phase*0.8)))*10) / 10.0
	memPct := math.Round((54.0+8.0*math.Sin(phase*0.3))*10) / 10.0
	const memTotal uint64 = 32 * 1024 * 1024 * 1024
	memUsed := uint64(float64(memTotal) * (memPct / 100.0))
	const diskTotal uint64 = 1024 * 1024 * 1024 * 1024
	diskPct := 42.5
	diskUsed := uint64(float64(diskTotal) * (diskPct / 100.0))

	return providers.TelemetryData{
		Timestamp:     time.Now().UTC(),
		CPUPercent:    cpuAvg,
		CPUCores:      cores,
		CPUTempC:      math.Round((48.0+cpuAvg*0.35)*10) / 10.0,
		MemUsedBytes:  memUsed,
		MemTotalBytes: memTotal,
		MemPercent:    memPct,
		DiskUsedBytes: diskUsed,
		DiskTotal:     diskTotal,
		DiskPercent:   diskPct,
		NetRxBps:      math.Round(125000 + 95000*(0.5+0.5*math.Sin(phase))),
		NetTxBps:      math.Round(42000 + 38000*(0.5+0.5*math.Cos(phase))),
		GPUPercent:    gpu,
		GPUTempC:      math.Round((44.0+gpu*0.3)*10) / 10.0,
		GPUName:       "CYBERDECK SYNTHETIC GPU",
		FanRPM:        int(1100 + cpuAvg*18),
		BatteryPct:    86.0 - float64(step%10)*0.5,
		BatteryCharge: step%2 == 0,
		HasBattery:    true,
		UptimeSec:     3600 + step*2,
		Load1:         math.Round((cpuAvg/25.0)*100) / 100.0,
		TopProcs: []providers.ProcessStat{
			{PID: 1001, Name: "cyberdeck", CPUPct: 2.4, MemMB: 48.5},
			{PID: 2048, Name: "go-compiler", CPUPct: math.Round((12.0+cpuAvg*0.2)*10) / 10.0, MemMB: 512.0},
			{PID: 3072, Name: "agent-worker", CPUPct: 6.1, MemMB: 196.0},
		},
		Containers: 4,
		Source:     "demo-synthetic",
	}, nil
}

// AudioProvider implements AudioProvider and AudioPeakProvider in-memory.
type AudioProvider struct{ s *sharedState }

func (p *AudioProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "demo-audio"}
}

func (p *AudioProvider) State(ctx context.Context) (providers.AudioState, error) {
	if ctx != nil && ctx.Err() != nil {
		return providers.AudioState{}, ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	out := p.s.audio
	out.Apps = append([]providers.AudioApp(nil), p.s.audio.Apps...)
	return out, nil
}

func (p *AudioProvider) SetMasterVolume(ctx context.Context, vol float64) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	p.s.audio.MasterVolume = clamp01(vol)
	return nil
}

func (p *AudioProvider) SetMasterMute(ctx context.Context, muted bool) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	p.s.audio.MasterMuted = muted
	return nil
}

func (p *AudioProvider) SetAppVolume(ctx context.Context, appID string, vol float64) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	for i := range p.s.audio.Apps {
		if p.s.audio.Apps[i].ID == appID {
			p.s.audio.Apps[i].Volume = clamp01(vol)
			return nil
		}
	}
	return fmt.Errorf("demo audio app %q not found", appID)
}

func (p *AudioProvider) SetAppMute(ctx context.Context, appID string, muted bool) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	for i := range p.s.audio.Apps {
		if p.s.audio.Apps[i].ID == appID {
			p.s.audio.Apps[i].Muted = muted
			return nil
		}
	}
	return fmt.Errorf("demo audio app %q not found", appID)
}

func (p *AudioProvider) OutputPeak(ctx context.Context) (providers.AudioPeak, error) {
	if ctx != nil && ctx.Err() != nil {
		return providers.AudioPeak{}, ctx.Err()
	}
	step := p.s.tick.Add(1)
	p.s.mu.Lock()
	muted := p.s.audio.MasterMuted
	vol := p.s.audio.MasterVolume
	p.s.mu.Unlock()

	now := time.Now().UTC()
	if muted || vol <= 0.001 {
		return providers.AudioPeak{
			Peak:      0,
			RMS:       0,
			Available: true,
			Source:    "demo-synthetic-vu",
			UpdatedAt: now,
		}, nil
	}
	raw := 0.12 + 0.78*(0.5+0.5*math.Sin(float64(step)*0.7))
	peak := math.Round(clamp01(raw*vol)*1000) / 1000.0
	rms := math.Round(clamp01(peak*0.707)*1000) / 1000.0
	return providers.AudioPeak{
		Peak:      peak,
		RMS:       rms,
		Available: true,
		Source:    "demo-synthetic-vu",
		UpdatedAt: now,
	}, nil
}

// MediaProvider simulates media transport playback metadata and controls.
type MediaProvider struct{ s *sharedState }

func (p *MediaProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "demo-media"}
}

func (p *MediaProvider) State(ctx context.Context) (providers.MediaState, error) {
	if ctx != nil && ctx.Err() != nil {
		return providers.MediaState{}, ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	if p.s.media.Status == "Playing" {
		p.s.media.PositionSec += 1
		if p.s.media.PositionSec >= p.s.media.DurationSec {
			p.s.media.PositionSec = 0
		}
	}
	return p.s.media, nil
}

func (p *MediaProvider) Command(ctx context.Context, cmd string, value float64) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	switch strings.ToLower(strings.TrimSpace(cmd)) {
	case "play":
		p.s.media.Status = "Playing"
	case "pause":
		p.s.media.Status = "Paused"
	case "playpause", "play_pause", "toggle":
		if p.s.media.Status == "Playing" {
			p.s.media.Status = "Paused"
		} else {
			p.s.media.Status = "Playing"
		}
	case "stop":
		p.s.media.Status = "Stopped"
		p.s.media.PositionSec = 0
	case "next":
		p.s.media.PositionSec = 0
		p.s.media.Title = "SYNTHETIC TELEMETRY // TRACK 02"
	case "previous", "prev":
		p.s.media.PositionSec = 0
		p.s.media.Title = "SYNTHETIC TELEMETRY // CYBERDECK DEMO"
	case "seek":
		p.s.media.PositionSec += value
		if p.s.media.PositionSec < 0 {
			p.s.media.PositionSec = 0
		}
		if p.s.media.PositionSec > p.s.media.DurationSec {
			p.s.media.PositionSec = p.s.media.DurationSec
		}
	default:
		return fmt.Errorf("unsupported demo media command %q", cmd)
	}
	return nil
}

// InputProvider records synthetic pointer/keyboard events safely in memory.
type InputProvider struct{ s *sharedState }

func (p *InputProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "demo-input"}
}

func (p *InputProvider) Inject(ctx context.Context, ev providers.InputEvent) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if strings.TrimSpace(ev.Kind) == "" {
		return errors.New("input event kind is required")
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	if len(p.s.lastInputs) >= 32 {
		p.s.lastInputs = p.s.lastInputs[1:]
	}
	p.s.lastInputs = append(p.s.lastInputs, ev)
	return nil
}

// MirrorProvider renders deterministic industrial-monochrome synthetic JPEG frames.
type MirrorProvider struct{ s *sharedState }

func (p *MirrorProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "demo-mirror"}
}

func (p *MirrorProvider) Displays() []string {
	return []string{"DEMO-DISPLAY-1"}
}

func (p *MirrorProvider) CaptureJPEG(ctx context.Context, maxWidth, quality int) ([]byte, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	w := maxWidth
	if w <= 0 || w > 1280 {
		w = 640
	}
	h := (w * 9) / 16
	if h < 120 {
		h = 120
	}
	if quality <= 0 || quality > 100 {
		quality = 70
	}

	step := p.s.tick.Add(1)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 10, G: 10, B: 10, A: 255}
	grid := color.RGBA{R: 42, G: 42, B: 42, A: 255}
	hi := color.RGBA{R: 244, G: 244, B: 244, A: 255}
	crimson := color.RGBA{R: 215, G: 25, B: 33, A: 255}

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := bg
			if x%32 == 0 || y%32 == 0 {
				c = grid
			}
			img.SetRGBA(x, y, c)
		}
	}
	// Moving scan indicator and industrial frame border.
	barX := int((step * 17) % uint64(w))
	for y := 8; y < h-8; y++ {
		for dx := 0; dx < 4 && barX+dx < w-8; dx++ {
			img.SetRGBA(barX+dx, y, crimson)
		}
	}
	for x := 0; x < w; x++ {
		img.SetRGBA(x, 0, hi)
		img.SetRGBA(x, h-1, hi)
	}
	for y := 0; y < h; y++ {
		img.SetRGBA(0, y, hi)
		img.SetRGBA(w-1, y, hi)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// PTYProvider provides an in-memory echo PTY session without spawning real OS shells.
type PTYProvider struct{ s *sharedState }

func (p *PTYProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "demo-pty-echo"}
}

func (p *PTYProvider) Start(ctx context.Context, shell string, cols, rows uint16) (providers.PTYSession, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return newDemoPTYSession(cols, rows), nil
}

type demoPTYSession struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    bytes.Buffer
	closed bool
	cols   uint16
	rows   uint16
}

func newDemoPTYSession(cols, rows uint16) *demoPTYSession {
	s := &demoPTYSession{cols: cols, rows: rows}
	s.cond = sync.NewCond(&s.mu)
	_, _ = s.buf.WriteString("cyberdeck-demo$ ")
	return s
}

func (s *demoPTYSession) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.buf.Len() == 0 && !s.closed {
		s.cond.Wait()
	}
	if s.buf.Len() == 0 && s.closed {
		return 0, io.EOF
	}
	return s.buf.Read(p)
}

func (s *demoPTYSession) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, errors.New("demo pty closed")
	}
	_, _ = s.buf.Write(p)
	s.cond.Broadcast()
	return len(p), nil
}

func (s *demoPTYSession) Resize(cols, rows uint16) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cols = cols
	s.rows = rows
	return nil
}

func (s *demoPTYSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.cond.Broadcast()
	return nil
}

// WindowProvider exposes controllable mock window/workspace state.
type WindowProvider struct{ s *sharedState }

func (p *WindowProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "demo-window"}
}

func (p *WindowProvider) ActiveWindow(ctx context.Context) (providers.WindowInfo, error) {
	if ctx != nil && ctx.Err() != nil {
		return providers.WindowInfo{}, ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	return p.s.window, nil
}

func (p *WindowProvider) Watch(ctx context.Context, out chan<- providers.WindowEvent) error {
	if ctx == nil {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

func (p *WindowProvider) FocusWindow(ctx context.Context, appID string) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	if strings.TrimSpace(appID) != "" {
		p.s.window.AppID = appID
		p.s.window.Title = appID + " [DEMO]"
	}
	return nil
}

func (p *WindowProvider) CloseActive(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	p.s.window = providers.WindowInfo{
		AppID:     "cyberdeck-terminal",
		Title:     "zsh — ~/cyberdeck [DEMO]",
		Class:     "terminal",
		Workspace: p.s.window.Workspace,
	}
	return nil
}

func (p *WindowProvider) SwitchWorkspace(ctx context.Context, target string) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	if strings.TrimSpace(target) != "" {
		p.s.window.Workspace = target
	}
	return nil
}

// FeedsProvider implements FeedsProvider, FeedCacheReader, and ServiceProbeSetter deterministically.
type FeedsProvider struct{ s *sharedState }

func (p *FeedsProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "demo-feeds", Detail: p.s.dropDir}
}

func (p *FeedsProvider) SetServiceProbes(probes []providers.ServiceProbe) {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	cp := make([]providers.ServiceProbe, len(probes))
	copy(cp, probes)
	p.s.probes = cp
}

func (p *FeedsProvider) Cached() providers.FeedSnapshot {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	return cloneSnapshot(p.s.cachedFeeds)
}

func (p *FeedsProvider) Fetch(ctx context.Context) (providers.FeedSnapshot, error) {
	if ctx != nil && ctx.Err() != nil {
		return providers.FeedSnapshot{}, ctx.Err()
	}
	step := p.s.tick.Add(1)
	p.s.mu.Lock()
	snap := p.s.buildFeedSnapshot(time.Now().UTC(), step)
	p.s.cachedFeeds = cloneSnapshot(snap)
	p.s.mu.Unlock()
	return snap, nil
}

func (s *sharedState) buildFeedSnapshot(now time.Time, step uint64) providers.FeedSnapshot {
	services := make([]providers.ServiceStatus, 0, len(s.probes))
	for i, pr := range s.probes {
		services = append(services, providers.ServiceStatus{
			Name:      pr.Name,
			Target:    pr.Target,
			Up:        true,
			LatencyMs: int64(3 + ((int(step) + i*5) % 19)),
			Detail:    "demo-ok",
		})
	}
	return providers.FeedSnapshot{
		UpdatedAt: now,
		Weather: map[string]any{
			"temperature": 21.5,
			"windspeed":   8.2,
			"weathercode": 1,
		},
		HN: []providers.FeedItem{
			{Title: "Cyberdeck Pure-Go Telemetry Engine", URL: "https://localhost/demo/1", Score: 142},
			{Title: "Deterministic E-Ink Dirty-Rect Rendering", URL: "https://localhost/demo/2", Score: 98},
			{Title: "Zero-CGO Cross-Compilation Architecture", URL: "https://localhost/demo/3", Score: 76},
		},
		Markets: []providers.MarketQuote{
			{Symbol: "CYBR", Price: 128.40 + float64(step%5)*0.25, Change: 1.45},
			{Symbol: "DECK", Price: 64.10, Change: -0.32},
		},
		Services: services,
	}
}

func cloneSnapshot(in providers.FeedSnapshot) providers.FeedSnapshot {
	out := in
	out.HN = append([]providers.FeedItem(nil), in.HN...)
	out.Markets = append([]providers.MarketQuote(nil), in.Markets...)
	out.Services = append([]providers.ServiceStatus(nil), in.Services...)
	return out
}

func (p *FeedsProvider) ReadClipboard(ctx context.Context) (string, error) {
	if ctx != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	return p.s.clipboard, nil
}

func (p *FeedsProvider) WriteClipboard(ctx context.Context, text string) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	p.s.clipboard = text
	return nil
}

func (p *FeedsProvider) RunMacro(ctx context.Context, macro providers.MacroAction) (string, error) {
	if ctx != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	if strings.TrimSpace(macro.Command) == "" {
		return "", errors.New("macro command is empty")
	}
	p.s.mu.Lock()
	p.s.lastMacros = append(p.s.lastMacros, macro)
	p.s.mu.Unlock()
	return fmt.Sprintf("demo: simulated macro %q (%s)", macro.ID, macro.Command), nil
}

func (p *FeedsProvider) ListFiles() ([]providers.FileEntry, error) {
	entries, err := os.ReadDir(p.s.dropDir)
	if err != nil {
		return nil, err
	}
	out := make([]providers.FileEntry, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, providers.FileEntry{
			Name:    e.Name(),
			Size:    info.Size(),
			ModTime: info.ModTime().UTC(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime.After(out[j].ModTime) })
	return out, nil
}

func (p *FeedsProvider) SaveFile(name string, data []byte) (providers.FileEntry, error) {
	clean, info, err := fsutil.NewSandboxDir(p.s.dropDir).WriteAtomic(name, data, 0o600)
	if err != nil {
		return providers.FileEntry{}, err
	}
	return providers.FileEntry{
		Name:    clean,
		Size:    info.Size(),
		ModTime: info.ModTime().UTC(),
	}, nil
}

func (p *FeedsProvider) OpenFilePath(name string) (string, error) {
	return fsutil.NewSandboxDir(p.s.dropDir).ResolveRead(name)
}

// TrayProvider provides a headless no-op tray for demo mode.
type TrayProvider struct{ s *sharedState }

func (p *TrayProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: false, Backend: "demo-headless"}
}

func (p *TrayProvider) Run(ctx context.Context, cb providers.TrayCallbacks) error {
	_ = cb
	if ctx == nil {
		return nil
	}
	<-ctx.Done()
	return nil
}

func (p *TrayProvider) SetStatus(status string) {
	p.s.mu.Lock()
	p.s.trayStatus = status
	p.s.mu.Unlock()
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
