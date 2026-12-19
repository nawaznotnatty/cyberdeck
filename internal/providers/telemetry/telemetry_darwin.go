//go:build darwin

package telemetry

import (
	"context"

	"github.com/cyberdeck-app/cyberdeck/internal/providers"
)

func (p *Provider) enrichOS(ctx context.Context, out *providers.TelemetryData) {
	p.queryReadOnlyBridge(ctx, out)
}
