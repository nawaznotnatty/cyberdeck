//go:build darwin

package audio

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// Provider uses osascript CoreAudio volume controls on macOS (zero CGO).
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	_, err := exec.LookPath("osascript")
	return providers.CapabilityInfo{Available: err == nil, Backend: "osascript-coreaudio"}
}

func (p *Provider) State(ctx context.Context) (providers.AudioState, error) {
	out, err := exec.CommandContext(ctx, "osascript", "-e", "output volume of (get volume settings)").Output()
	if err != nil {
		return providers.AudioState{}, err
	}
	mOut, _ := exec.CommandContext(ctx, "osascript", "-e", "output muted of (get volume settings)").Output()
	vol, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	return providers.AudioState{
		MasterVolume: vol / 100.0,
		MasterMuted:  strings.EqualFold(strings.TrimSpace(string(mOut)), "true"),
		OutputDevice: "macOS Output",
	}, nil
}

func (p *Provider) SetMasterVolume(ctx context.Context, vol float64) error {
	if vol < 0 {
		vol = 0
	}
	if vol > 1 {
		vol = 1
	}
	return exec.CommandContext(ctx, "osascript", "-e", fmt.Sprintf("set volume output volume %d", int(vol*100))).Run()
}

func (p *Provider) SetMasterMute(ctx context.Context, muted bool) error {
	flag := "false"
	if muted {
		flag = "true"
	}
	return exec.CommandContext(ctx, "osascript", "-e", "set volume output muted "+flag).Run()
}

func (p *Provider) SetAppVolume(ctx context.Context, appID string, vol float64) error {
	return errors.New("per-app CoreAudio mixing unavailable without virtual audio tap")
}

func (p *Provider) SetAppMute(ctx context.Context, appID string, muted bool) error {
	return errors.New("per-app CoreAudio mute unavailable without virtual audio tap")
}
