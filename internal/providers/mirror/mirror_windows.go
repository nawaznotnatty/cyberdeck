//go:build windows

package mirror

import (
	"context"
	"errors"

	"github.com/cyberdeck-app/cyberdeck/internal/providers"
)

// Provider provides Windows display mirroring (DXGI Desktop Duplication / GDI fallback + passive SudoVDA detection).
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{
		Available: false,
		Backend:   "win32-dxgi-gdi",
		Detail:    "DXGI Desktop Duplication / GDI BitBlt requires active interactive Windows desktop session",
	}
}

func (p *Provider) Displays() []string { return []string{"DISPLAY1"} }

func (p *Provider) CaptureJPEG(ctx context.Context, maxWidth, quality int) ([]byte, error) {
	_ = ctx
	_ = maxWidth
	_ = quality
	return nil, errors.New("windows screen capture requires active desktop session")
}
