package streamdeck

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"os"
	"sync"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// IconResolver optionally loads an icon image for a widget during SyncPage.
type IconResolver func(w domain.MultiSpanWidget) image.Image

type openDevice struct {
	info     DeviceInfo
	dev      HIDDevice
	mu       sync.Mutex
	ioMu     sync.Mutex
	prevKeys []bool
	keyMap   map[int]domain.MultiSpanWidget
}

// Manager coordinates Elgato Stream Deck HID discovery, key-press edge detection,
// brightness control, and active page key-image rendering.
type Manager struct {
	backend      HIDBackend
	logger       *slog.Logger
	iconResolver IconResolver

	mu       sync.RWMutex
	devices  []DeviceInfo
	openDevs map[string]*openDevice
	lastPage *domain.Page
	running  bool
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

// NewManager constructs a Stream Deck Manager with the given HIDBackend (defaults to OS backend).
func NewManager(backend HIDBackend, logger *slog.Logger) *Manager {
	if backend == nil {
		backend = NewOSBackend()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{
		backend:  backend,
		logger:   logger,
		openDevs: make(map[string]*openDevice),
	}
}

// SetIconResolver registers an optional callback to load widget icons when syncing pages.
func (m *Manager) SetIconResolver(fn IconResolver) {
	m.mu.Lock()
	m.iconResolver = fn
	m.mu.Unlock()
}

// RefreshDevices enumerates connected Stream Deck HID devices and caches the result.
func (m *Manager) RefreshDevices() ([]DeviceInfo, error) {
	if m.backend == nil {
		return nil, errors.New("hid backend is nil")
	}
	devs, err := m.backend.Enumerate()
	if err != nil {
		return nil, err
	}
	cp := make([]DeviceInfo, len(devs))
	copy(cp, devs)

	m.mu.Lock()
	m.devices = cp
	m.mu.Unlock()

	out := make([]DeviceInfo, len(cp))
	copy(out, cp)
	return out, nil
}

// Devices returns the discovered Stream Deck HID devices.
func (m *Manager) Devices() []DeviceInfo {
	if devs, err := m.RefreshDevices(); err == nil {
		return devs
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]DeviceInfo, len(m.devices))
	copy(out, m.devices)
	return out
}

// Capability reports Stream Deck HID provider availability and diagnostics.
func (m *Manager) Capability() providers.CapabilityInfo {
	var capInfo providers.CapabilityInfo
	if rep, ok := m.backend.(CapabilityReporter); ok {
		capInfo = rep.Capability()
	} else if m.backend != nil {
		capInfo = providers.CapabilityInfo{
			Available: true,
			Backend:   "injected-hid",
			Detail:    "Injected Stream Deck HID backend",
		}
	} else {
		capInfo = osBackendCapability()
	}
	devs := m.Devices()
	if capInfo.Detail != "" {
		capInfo.Detail = fmt.Sprintf("%s (%d device(s))", capInfo.Detail, len(devs))
	} else {
		capInfo.Detail = fmt.Sprintf("%d device(s) detected", len(devs))
	}
	return capInfo
}

// Start discovers Stream Deck devices, opens them, and monitors key press rising edges
// until ctx is cancelled or Stop() is called.
func (m *Manager) Start(ctx context.Context, onKeyPress func(keyIdx int)) error {
	if ctx == nil {
		ctx = context.Background()
	}

	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return errors.New("streamdeck manager already running")
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.running = true
	m.mu.Unlock()

	devs, err := m.RefreshDevices()
	if err != nil {
		m.logger.Warn("streamdeck enumerate failed", "error", err)
	}

	var pageSnapshot *domain.Page
	m.mu.RLock()
	if m.lastPage != nil {
		cp := *m.lastPage
		pageSnapshot = &cp
	}
	m.mu.RUnlock()

	opened := make([]*openDevice, 0, len(devs))
	for _, info := range devs {
		dev, openErr := m.backend.Open(info.Path)
		if openErr != nil {
			m.logger.Warn("streamdeck open failed", "path", info.Path, "model", info.Model.Name, "error", openErr)
			continue
		}
		od := &openDevice{
			info:     info,
			dev:      dev,
			prevKeys: make([]bool, info.Model.KeyCount),
			keyMap:   make(map[int]domain.MultiSpanWidget),
		}
		if err := dev.SendFeatureReport(BuildResetFeature(info.Model)); err != nil {
			m.logger.Debug("streamdeck reset feature failed", "path", info.Path, "error", err)
		}
		opened = append(opened, od)
	}

	m.mu.Lock()
	if runCtx.Err() != nil || !m.running {
		m.mu.Unlock()
		for _, od := range opened {
			if err := od.dev.Close(); err != nil {
				m.logger.Debug("streamdeck close error after cancel", "path", od.info.Path, "error", err)
			}
		}
		if runCtx.Err() != nil {
			return runCtx.Err()
		}
		return errors.New("streamdeck manager stopped")
	}
	for _, od := range opened {
		m.openDevs[od.info.Path] = od
	}
	m.mu.Unlock()

	if pageSnapshot != nil {
		_ = m.SyncPage(*pageSnapshot)
	}

	for _, od := range opened {
		m.wg.Add(1)
		go m.readLoop(runCtx, od, onKeyPress)
	}

	// Ensure context cancellation tears down open devices even if Stop() is not called directly.
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		<-runCtx.Done()
		m.closeOpenDevices()
	}()

	return nil
}

// Stop cancels device monitoring, closes open HID handles, and waits for reader goroutines to exit.
func (m *Manager) Stop() {
	m.mu.Lock()
	cancel := m.cancel
	m.cancel = nil
	m.running = false
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	m.closeOpenDevices()
	m.wg.Wait()
}

func (m *Manager) closeOpenDevices() {
	m.mu.Lock()
	devs := make([]*openDevice, 0, len(m.openDevs))
	for k, od := range m.openDevs {
		devs = append(devs, od)
		delete(m.openDevs, k)
	}
	m.mu.Unlock()

	for _, od := range devs {
		if err := od.dev.Close(); err != nil {
			m.logger.Debug("streamdeck close error", "path", od.info.Path, "error", err)
		}
	}
}

func (m *Manager) readLoop(ctx context.Context, od *openDevice, onKeyPress func(keyIdx int)) {
	defer m.wg.Done()
	buf := make([]byte, 512)
	for {
		if ctx.Err() != nil {
			return
		}
		n, err := od.dev.Read(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, io.EOF) || errors.Is(err, os.ErrClosed) {
				return
			}
			m.logger.Debug("streamdeck hid read stopped", "path", od.info.Path, "error", err)
			return
		}
		if n <= 0 {
			continue
		}
		keys, parseErr := ParseKeyReport(od.info.Model, buf[:n])
		if parseErr != nil {
			continue
		}

		od.mu.Lock()
		if len(od.prevKeys) != len(keys) {
			od.prevKeys = make([]bool, len(keys))
		}
		var pressed []int
		for i, down := range keys {
			if down && !od.prevKeys[i] {
				pressed = append(pressed, i)
			}
			od.prevKeys[i] = down
		}
		od.mu.Unlock()

		if onKeyPress != nil {
			for _, idx := range pressed {
				onKeyPress(idx)
			}
		}
	}
}

// SetBrightness sends a brightness feature report (0..100%) to devicePath
// (or all/primary connected Stream Deck devices if devicePath is empty).
func (m *Manager) SetBrightness(devicePath string, pct int) error {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}

	// Fast path: use already-open device(s) if manager is running.
	m.mu.RLock()
	var targets []*openDevice
	if devicePath != "" {
		if od, ok := m.openDevs[devicePath]; ok {
			targets = append(targets, od)
		}
	} else {
		for _, od := range m.openDevs {
			targets = append(targets, od)
		}
	}
	m.mu.RUnlock()

	if len(targets) > 0 {
		var firstErr error
		for _, od := range targets {
			report := BuildSetBrightnessFeature(od.info.Model, pct)
			od.ioMu.Lock()
			err := od.dev.SendFeatureReport(report)
			od.ioMu.Unlock()
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}
		return firstErr
	}

	// Fallback: enumerate and open ephemerally when not actively running.
	devs := m.Devices()
	if len(devs) == 0 {
		return errors.New("no stream deck devices connected")
	}
	var matched []DeviceInfo
	for _, d := range devs {
		if devicePath == "" || d.Path == devicePath {
			matched = append(matched, d)
		}
	}
	if len(matched) == 0 {
		return fmt.Errorf("stream deck device %q not found", devicePath)
	}
	var firstErr error
	for _, d := range matched {
		dev, err := m.backend.Open(d.Path)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		err = dev.SendFeatureReport(BuildSetBrightnessFeature(d.Model, pct))
		_ = dev.Close()
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// SyncPage renders widget tiles onto all connected LCD Stream Deck keys.
func (m *Manager) SyncPage(page domain.Page) error {
	pageCopy := page
	m.mu.Lock()
	m.lastPage = &pageCopy
	resolver := m.iconResolver
	openList := make([]*openDevice, 0, len(m.openDevs))
	for _, od := range m.openDevs {
		openList = append(openList, od)
	}
	m.mu.Unlock()

	if len(openList) > 0 {
		var firstErr error
		for _, od := range openList {
			if err := syncDevicePage(od.info.Model, od.dev, pageCopy, resolver, od); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		return firstErr
	}

	devs := m.Devices()
	var firstErr error
	for _, d := range devs {
		if d.Model.ImageFormat == FormatNone || d.Model.KeyCount <= 0 {
			continue
		}
		dev, err := m.backend.Open(d.Path)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		err = syncDevicePage(d.Model, dev, pageCopy, resolver, nil)
		_ = dev.Close()
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// WidgetAtKey returns the widget last mapped to keyIdx on devicePath (or any open device if empty).
func (m *Manager) WidgetAtKey(devicePath string, keyIdx int) (domain.MultiSpanWidget, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for path, od := range m.openDevs {
		if devicePath != "" && path != devicePath {
			continue
		}
		od.mu.Lock()
		w, ok := od.keyMap[keyIdx]
		od.mu.Unlock()
		if ok {
			return w, true
		}
	}
	return domain.MultiSpanWidget{}, false
}

func syncDevicePage(spec ModelSpec, dev HIDDevice, page domain.Page, resolver IconResolver, od *openDevice) error {
	if spec.ImageFormat == FormatNone || spec.KeyCount <= 0 || spec.Cols <= 0 || spec.Rows <= 0 {
		return nil
	}

	slots := mapWidgetsToKeys(spec, page.Widgets)
	if od != nil {
		od.mu.Lock()
		od.keyMap = slots
		od.mu.Unlock()
	}

	if od != nil {
		od.ioMu.Lock()
		defer od.ioMu.Unlock()
	}
	for keyIdx := 0; keyIdx < spec.KeyCount; keyIdx++ {
		var label string
		var active bool
		var icon image.Image
		if w, ok := slots[keyIdx]; ok {
			label = w.Title
			if label == "" {
				label = w.ID
			}
			active = isWidgetActive(w)
			if resolver != nil {
				icon = resolver(w)
			}
		}
		img := RenderKeyImage(spec, label, active, icon)
		pkts, err := BuildSetKeyImagePackets(spec, keyIdx, img)
		if err != nil {
			return fmt.Errorf("build key %d packets: %w", keyIdx, err)
		}
		for _, pkt := range pkts {
			if _, err := dev.Write(pkt); err != nil {
				return fmt.Errorf("write key %d packet: %w", keyIdx, err)
			}
		}
	}
	return nil
}

func mapWidgetsToKeys(spec ModelSpec, widgets []domain.MultiSpanWidget) map[int]domain.MultiSpanWidget {
	slots := make(map[int]domain.MultiSpanWidget, spec.KeyCount)
	var overflow []domain.MultiSpanWidget

	for _, w := range widgets {
		if w.Config != nil {
			if rawKey, ok := w.Config["streamdeckKey"]; ok {
				if idx, valid := toInt(rawKey); valid && idx >= 0 && idx < spec.KeyCount {
					slots[idx] = w
					continue
				}
			}
		}
		if w.Col >= 0 && w.Col < spec.Cols && w.Row >= 0 && w.Row < spec.Rows {
			idx := w.Row*spec.Cols + w.Col
			if idx >= 0 && idx < spec.KeyCount {
				if _, taken := slots[idx]; !taken {
					slots[idx] = w
					continue
				}
			}
		}
		overflow = append(overflow, w)
	}

	nextFree := 0
	for _, w := range overflow {
		for nextFree < spec.KeyCount {
			if _, taken := slots[nextFree]; !taken {
				slots[nextFree] = w
				nextFree++
				break
			}
			nextFree++
		}
	}
	return slots
}

func isWidgetActive(w domain.MultiSpanWidget) bool {
	if w.Config == nil {
		return false
	}
	if b, ok := w.Config["active"].(bool); ok {
		return b
	}
	return false
}

func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}
