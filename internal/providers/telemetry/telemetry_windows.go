//go:build windows

package telemetry

import (
	"context"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func (p *Provider) enrichOS(ctx context.Context, out *providers.TelemetryData) {
	// Safe user-space nvidia-smi query when installed; zero kernel drivers loaded.
	queryNvidiaSMI(ctx, out)
	// Optional read-only external bridge for user-installed PawnIO LibreHardwareMonitor / HWiNFO.
	p.queryReadOnlyBridge(ctx, out)
}
