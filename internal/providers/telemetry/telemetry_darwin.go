//go:build darwin

package telemetry

import (
	"context"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func (p *Provider) enrichOS(ctx context.Context, out *providers.TelemetryData) {
	p.queryReadOnlyBridge(ctx, out)
}
