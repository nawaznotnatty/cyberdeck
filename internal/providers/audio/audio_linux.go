//go:build linux

package audio

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"sync"

	"github.com/jfreymuth/pulse/proto"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

const paNorm = 65536.0

// Provider controls Linux master and per-app audio via pure-Go PulseAudio native protocol (pipewire-pulse compat).
type Provider struct {
	mu     sync.Mutex
	client *proto.Client
	closer interface{ Close() error }
	peak   linuxPeakMonitor
}

func New() *Provider {
	return &Provider{}
}

func (p *Provider) connectLocked() error {
	if p.client != nil {
		return nil
	}
	client, conn, err := proto.Connect("")
	if err != nil {
		return fmt.Errorf("pulse connect: %w", err)
	}
	// proto.Connect already authenticates; keep negotiated protocol version capped at 32.
	client.SetVersion(proto.Version(32))
	props := proto.PropList{"application.name": proto.PropListString("cyberdeck")}
	_ = client.Request(&proto.SetClientName{Props: props}, &proto.SetClientNameReply{})
	p.client = client
	p.closer = conn
	return nil
}

func (p *Provider) Capability() providers.CapabilityInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.connectLocked(); err != nil {
		return providers.CapabilityInfo{Available: false, Backend: "pulse-native", Detail: err.Error()}
	}
	return providers.CapabilityInfo{Available: true, Backend: "pulse-native (pipewire-pulse compat)"}
}

func (p *Provider) defaultSinkLocked() (proto.GetSinkInfoReply, error) {
	var srv proto.GetServerInfoReply
	if err := p.client.Request(&proto.GetServerInfo{}, &srv); err != nil {
		return proto.GetSinkInfoReply{}, err
	}
	var list proto.GetSinkInfoListReply
	if err := p.client.Request(&proto.GetSinkInfoList{}, &list); err != nil {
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
	return proto.GetSinkInfoReply{}, fmt.Errorf("no pulseaudio sinks found")
}

func (p *Provider) State(ctx context.Context) (providers.AudioState, error) {
	_ = ctx
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.connectLocked(); err != nil {
		return providers.AudioState{}, err
	}
	sink, err := p.defaultSinkLocked()
	if err != nil {
		p.resetLocked()
		return providers.AudioState{}, err
	}
	state := providers.AudioState{
		MasterVolume: float64(sink.ChannelVolumes.Avg()) / paNorm,
		MasterMuted:  sink.Mute,
		OutputDevice: sink.Device,
	}
	if state.MasterVolume > 1.5 {
		state.MasterVolume = 1.5
	}
	var apps proto.GetSinkInputInfoListReply
	if err := p.client.Request(&proto.GetSinkInputInfoList{}, &apps); err != nil {
		p.resetLocked()
		return providers.AudioState{}, err
	}
	for _, a := range apps {
		name := a.MediaName
		if raw, ok := a.Properties["application.name"]; ok {
			name = string(raw)
		}
		state.Apps = append(state.Apps, providers.AudioApp{
			ID:     strconv.FormatUint(uint64(a.SinkInputIndex), 10),
			Name:   name,
			Volume: float64(a.ChannelVolumes.Avg()) / paNorm,
			Muted:  a.Muted,
		})
	}
	return state, nil
}

func (p *Provider) SetMasterVolume(ctx context.Context, vol float64) error {
	_ = ctx
	vol = clampVol(vol)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.connectLocked(); err != nil {
		return err
	}
	sink, err := p.defaultSinkLocked()
	if err != nil {
		p.resetLocked()
		return err
	}
	chCount := len(sink.ChannelVolumes)
	if chCount == 0 {
		chCount = 2
	}
	vols := make(proto.ChannelVolumes, chCount)
	pv := proto.Volume(math.Round(vol * paNorm))
	for i := range vols {
		vols[i] = pv
	}
	if err := p.client.Request(&proto.SetSinkVolume{SinkIndex: sink.SinkIndex, ChannelVolumes: vols}, nil); err != nil {
		p.resetLocked()
		return err
	}
	return nil
}

func (p *Provider) SetMasterMute(ctx context.Context, muted bool) error {
	_ = ctx
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.connectLocked(); err != nil {
		return err
	}
	sink, err := p.defaultSinkLocked()
	if err != nil {
		p.resetLocked()
		return err
	}
	if err := p.client.Request(&proto.SetSinkMute{SinkIndex: sink.SinkIndex, Mute: muted}, nil); err != nil {
		p.resetLocked()
		return err
	}
	return nil
}

func (p *Provider) SetAppVolume(ctx context.Context, appID string, vol float64) error {
	_ = ctx
	idx, err := strconv.ParseUint(appID, 10, 32)
	if err != nil {
		return err
	}
	vol = clampVol(vol)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.connectLocked(); err != nil {
		return err
	}
	chCount := 2
	var apps proto.GetSinkInputInfoListReply
	if err := p.client.Request(&proto.GetSinkInputInfoList{}, &apps); err != nil {
		p.resetLocked()
		return err
	}
	for _, a := range apps {
		if a.SinkInputIndex == uint32(idx) && len(a.ChannelVolumes) > 0 {
			chCount = len(a.ChannelVolumes)
			break
		}
	}
	vols := make(proto.ChannelVolumes, chCount)
	pv := proto.Volume(math.Round(vol * paNorm))
	for i := range vols {
		vols[i] = pv
	}
	if err := p.client.Request(&proto.SetSinkInputVolume{SinkInputIndex: uint32(idx), ChannelVolumes: vols}, nil); err != nil {
		p.resetLocked()
		return err
	}
	return nil
}

func (p *Provider) SetAppMute(ctx context.Context, appID string, muted bool) error {
	_ = ctx
	idx, err := strconv.ParseUint(appID, 10, 32)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.connectLocked(); err != nil {
		return err
	}
	if err := p.client.Request(&proto.SetSinkInputMute{SinkInputIndex: uint32(idx), Mute: muted}, nil); err != nil {
		p.resetLocked()
		return err
	}
	return nil
}

func (p *Provider) resetLocked() {
	if p.closer != nil {
		_ = p.closer.Close()
	}
	p.client = nil
	p.closer = nil
}

func clampVol(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1.5 {
		return 1.5
	}
	return v
}
