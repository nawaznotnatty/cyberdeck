//go:build darwin

package mirror

import (
	"context"
	"os/exec"

	"github.com/cyberdeck-app/cyberdeck/internal/providers"
)

// Provider captures macOS frames via screencapture (requires Screen Recording permission).
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	_, err := exec.LookPath("screencapture")
	return providers.CapabilityInfo{Available: err == nil, Backend: "macos-screencapture", Detail: "requires Screen Recording permission"}
}

func (p *Provider) Displays() []string { return []string{"main"} }

func (p *Provider) CaptureJPEG(ctx context.Context, maxWidth, quality int) ([]byte, error) {
	_ = maxWidth
	_ = quality
	return exec.CommandContext(ctx, "screencapture", "-x", "-t", "jpg", "-").Output()
}
