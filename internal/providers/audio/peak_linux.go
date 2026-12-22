//go:build linux

package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jfreymuth/pulse/proto"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

var _ providers.AudioPeakProvider = (*Provider)(nil)

var (
	peakMonitorsMu sync.Mutex
	peakMonitors   = make(map[*Provider]*linuxPeakMonitor)
)

type linuxPeakMonitor struct {
	mu           sync.Mutex
	client       *proto.Client
	closer       interface{ Close() error }
	sourceName   string
	streamIndex  atomic.Uint32
	streamReady  atomic.Bool
	disconnected atomic.Bool

	sampleMu  sync.Mutex
	peak      float64
	rms       float64
	updatedAt time.Time
}

func (p *Provider) getPeakMonitor() *linuxPeakMonitor {
	peakMonitorsMu.Lock()
	defer peakMonitorsMu.Unlock()
	if m, ok := peakMonitors[p]; ok {
		return m
	}
	m := &linuxPeakMonitor{}
	peakMonitors[p] = m
	return m
}

// OutputPeak returns the latest non-blocking output-only monitor VU peak level.
// It uses a dedicated PulseAudio monitor stream and never opens physical mic capture.
func (p *Provider) OutputPeak(ctx context.Context) (providers.AudioPeak, error) {
	if ctx != nil && ctx.Err() != nil {
		return providers.AudioPeak{}, ctx.Err()
	}
	return p.getPeakMonitor().outputPeak(ctx)
}

// Close tears down the control and dedicated output-peak PulseAudio connections.
func (p *Provider) Close() error {
	peakMonitorsMu.Lock()
	m := peakMonitors[p]
	delete(peakMonitors, p)
	peakMonitorsMu.Unlock()

	var err error
	if m != nil {
		err = m.close()
	}
	p.mu.Lock()
	p.resetLocked()
	p.mu.Unlock()
	return err
}

func (m *linuxPeakMonitor) outputPeak(ctx context.Context) (providers.AudioPeak, error) {
	if ctx != nil && ctx.Err() != nil {
		return providers.AudioPeak{}, ctx.Err()
	}
	if err := m.ensureConnected(); err != nil {
		return providers.AudioPeak{
			Available: false,
			Source:    "pulse-monitor-unavailable",
			UpdatedAt: time.Now().UTC(),
		}, err
	}

	m.mu.Lock()
	sourceName := m.sourceName
	m.mu.Unlock()

	m.sampleMu.Lock()
	peak := m.peak
	rms := m.rms
	updatedAt := m.updatedAt
	m.sampleMu.Unlock()

	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	return providers.AudioPeak{
		Peak:      peak,
		RMS:       rms,
		Available: true,
		Source:    sourceName,
		UpdatedAt: updatedAt,
	}, nil
}

func (m *linuxPeakMonitor) ensureConnected() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.client != nil && !m.disconnected.Load() {
		return nil
	}
	if m.client != nil {
		m.resetLocked()
	}

	client, conn, err := proto.Connect("")
	if err != nil {
		return fmt.Errorf("pulse peak connect: %w", err)
	}
	auth := &proto.Auth{Version: proto.Version(32), Cookie: loadPulseCookie()}
	var authReply proto.AuthReply
	if err := client.Request(auth, &authReply); err != nil {
		_ = conn.Close()
		return fmt.Errorf("pulse peak auth: %w", err)
	}
	client.SetVersion(authReply.Version.Min(proto.Version(32)))
	props := proto.PropList{"application.name": proto.PropListString("cyberdeck-peak")}
	_ = client.Request(&proto.SetClientName{Props: props}, &proto.SetClientNameReply{})

	sink, err := defaultSinkForClient(client)
	if err != nil {
		_ = conn.Close()
		return err
	}
	if err := validateMonitorSelection(sink.MonitorSourceIndex, sink.MonitorSourceName, sink); err != nil {
		_ = conn.Close()
		return err
	}

	m.streamReady.Store(false)
	m.streamIndex.Store(proto.Undefined)
	m.disconnected.Store(false)

	client.Callback = func(msg any) {
		switch pkt := msg.(type) {
		case *proto.DataPacket:
			if m.streamReady.Load() && pkt.StreamIndex != m.streamIndex.Load() {
				return
			}
			peak, rms, ok := parseFloat32LEPeak(pkt.Data)
			if !ok {
				return
			}
			now := time.Now().UTC()
			m.sampleMu.Lock()
			m.peak = peak
			m.rms = rms
			m.updatedAt = now
			m.sampleMu.Unlock()
		case *proto.ConnectionClosed:
			m.disconnected.Store(true)
		}
	}

	req := &proto.CreateRecordStream{
		SampleSpec: proto.SampleSpec{
			Format:   proto.FormatFloat32LE,
			Channels: 1,
			Rate:     25,
		},
		ChannelMap:         proto.ChannelMap{proto.ChannelMono},
		SourceIndex:        sink.MonitorSourceIndex,
		SourceName:         sink.MonitorSourceName,
		BufferMaxLength:    proto.Undefined,
		Corked:             false,
		BufferFragSize:     4,
		PeakDetect:         true,
		AdjustLatency:      true,
		Properties:         proto.PropList{},
		DirectOnInputIndex: proto.Undefined,
		ChannelVolumes:     proto.ChannelVolumes{0x100},
	}
	var reply proto.CreateRecordStreamReply
	if err := client.Request(req, &reply); err != nil {
		_ = conn.Close()
		return fmt.Errorf("pulse create monitor stream: %w", err)
	}
	m.streamIndex.Store(reply.StreamIndex)
	m.streamReady.Store(true)
	m.client = client
	m.closer = conn
	m.sourceName = sink.MonitorSourceName

	m.sampleMu.Lock()
	if m.updatedAt.IsZero() {
		m.updatedAt = time.Now().UTC()
	}
	m.sampleMu.Unlock()
	return nil
}

func (m *linuxPeakMonitor) close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetLocked()
	return nil
}

func (m *linuxPeakMonitor) resetLocked() {
	if m.client != nil && m.streamReady.Load() && !m.disconnected.Load() {
		_ = m.client.Request(&proto.DeleteRecordStream{StreamIndex: m.streamIndex.Load()}, nil)
	}
	if m.closer != nil {
		_ = m.closer.Close()
	}
	m.client = nil
	m.closer = nil
	m.sourceName = ""
	m.streamReady.Store(false)
	m.streamIndex.Store(proto.Undefined)
	m.disconnected.Store(false)
}

func defaultSinkForClient(client *proto.Client) (proto.GetSinkInfoReply, error) {
	var srv proto.GetServerInfoReply
	if err := client.Request(&proto.GetServerInfo{}, &srv); err != nil {
		return proto.GetSinkInfoReply{}, err
	}
	var list proto.GetSinkInfoListReply
	if err := client.Request(&proto.GetSinkInfoList{}, &list); err != nil {
		return proto.GetSinkInfoReply{}, err
	}
	for _, s := range list {
		if s.SinkName == srv.DefaultSinkName {
			return *s, nil
		}
	}
	if len(list) > 0 {
		return *list[0], nil
	}
	return proto.GetSinkInfoReply{}, errors.New("no pulseaudio sinks found")
}

func isPhysicalInputSourceName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return true
	}
	if strings.HasSuffix(low, ".monitor") {
		return false
	}
	return strings.HasPrefix(low, "alsa_input.") ||
		strings.Contains(low, ".input.") ||
		strings.Contains(low, "mic") ||
		strings.Contains(low, "capture")
}

// validateMonitorSelection strictly enforces monitor-only capture and rejects physical microphone sources.
func validateMonitorSelection(sourceIndex uint32, sourceName string, sink proto.GetSinkInfoReply) error {
	trimmed := strings.TrimSpace(sourceName)
	if trimmed == "" || strings.TrimSpace(sink.MonitorSourceName) == "" {
		return errors.New("sink has no monitor source")
	}
	if sourceIndex == proto.Undefined || sink.MonitorSourceIndex == proto.Undefined {
		return errors.New("sink monitor source index is undefined")
	}
	if isPhysicalInputSourceName(trimmed) {
		return fmt.Errorf("refusing non-monitor input source %q", sourceName)
	}
	if strings.HasSuffix(strings.ToLower(trimmed), ".monitor") {
		if trimmed != sink.MonitorSourceName || sourceIndex != sink.MonitorSourceIndex {
			return fmt.Errorf("monitor source %q (%d) does not match sink monitor %q (%d)", sourceName, sourceIndex, sink.MonitorSourceName, sink.MonitorSourceIndex)
		}
		return nil
	}
	// Non-.monitor suffix is only accepted when directly matching the sink's reported MonitorSourceIndex and MonitorSourceName
	// and not matching known physical input patterns.
	if sourceIndex != sink.MonitorSourceIndex || trimmed != sink.MonitorSourceName {
		return fmt.Errorf("source %q (%d) lacks .monitor suffix and does not match sink monitor", sourceName, sourceIndex)
	}
	return nil
}

func parseFloat32LEPeak(data []byte) (peak float64, rms float64, ok bool) {
	n := len(data) / 4
	if n == 0 {
		return 0, 0, false
	}
	var maxAbs float64
	var sumSq float64
	var valid int
	for i := 0; i < n; i++ {
		bits := binary.LittleEndian.Uint32(data[i*4 : i*4+4])
		v := float64(math.Float32frombits(bits))
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		absV := math.Abs(v)
		if absV > 1.0 {
			absV = 1.0
		}
		if absV > maxAbs {
			maxAbs = absV
		}
		sumSq += absV * absV
		valid++
	}
	if valid == 0 {
		return 0, 0, false
	}
	return maxAbs, math.Sqrt(sumSq / float64(valid)), true
}
