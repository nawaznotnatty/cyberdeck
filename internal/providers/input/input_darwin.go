//go:build darwin

package input

import (
	"context"
	"errors"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// Provider reports macOS Accessibility requirement for CGEvent input injection (zero CGO).
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{
		Available: false,
		Backend:   "macos-cgevent",
		Detail:    "grant Accessibility permission in System Settings > Privacy & Security > Accessibility",
	}
}

func (p *Provider) Inject(ctx context.Context, ev providers.InputEvent) error {
	_ = ctx
	_ = ev
	return errors.New("macOS input injection requires Accessibility permission and CGEvent bridge")
}
