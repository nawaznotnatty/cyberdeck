//go:build windows

package telemetry

import (
	"context"
	"os/exec"
	"strconv"
	"strings"

	"github.com/cyberdeck-app/cyberdeck/internal/providers"
)

func (p *Provider) enrichOS(ctx context.Context, out *providers.TelemetryData) {
	// Safe user-space nvidia-smi query when installed; zero kernel drivers loaded.
	if path, err := exec.LookPath("nvidia-smi"); err == nil {
		cmd := exec.CommandContext(ctx, path, "--query-gpu=name,utilization.gpu,temperature.gpu", "--format=csv,noheader,nounits")
		if b, err := cmd.Output(); err == nil {
			line := strings.TrimSpace(strings.Split(string(b), "\n")[0])
			parts := strings.Split(line, ",")
			if len(parts) >= 3 {
				out.GPUName = strings.TrimSpace(parts[0])
				if u, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64); err == nil {
					out.GPUPercent = u
				}
				if t, err := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64); err == nil {
					out.GPUTempC = t
				}
			}
		}
	}
	// Optional read-only external bridge for user-installed PawnIO LibreHardwareMonitor / HWiNFO.
	p.queryReadOnlyBridge(ctx, out)
}
