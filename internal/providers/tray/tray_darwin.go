//go:build darwin

package tray

import (
	"context"
	"log/slog"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// Provider falls back to headless operation on macOS to avoid the CGO_ENABLED=0 linker
// collision between goffi/internal/fakecgo (gogpu/systray) and purego/internal/fakecgo (gopsutil/v4).
type Provider struct {
	headless bool
	logger   *slog.Logger
}

func New(headless bool, logger *slog.Logger) *Provider {
	if logger == nil {
		logger = slog.Default()
	}
	return &Provider{headless: headless, logger: logger}
}

func (p *Provider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{
		Available: false,
		Backend:   "headless-darwin",
		Detail:    "macOS tray skipped in CGO_ENABLED=0 single binary to avoid goffi/purego fakecgo _cgo_init collision; use Loopback Admin UI",
	}
}

func (p *Provider) Run(ctx context.Context, cb providers.TrayCallbacks) error {
	_ = cb
	if !p.headless {
		p.logger.Info("macOS tray using headless fallback (see ADR 0005)")
	}
	<-ctx.Done()
	return nil
}

func (p *Provider) SetStatus(status string) {
	p.logger.Info("cyberdeck status changed", "status", status)
}
