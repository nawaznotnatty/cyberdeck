//go:build linux

package telemetry

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func (p *Provider) enrichOS(ctx context.Context, out *providers.TelemetryData) {
	readHwmonSensors(out)
	readBatterySysfs(out)
	readDRMOrNvidiaGPU(ctx, out)
	// Count running Docker/Podman containers if socket is reachable (non-blocking quick check).
	if _, err := os.Stat("/var/run/docker.sock"); err == nil {
		out.Extra = map[string]any{"dockerSocket": true}
	}
	p.queryReadOnlyBridge(ctx, out)
}

func readHwmonSensors(out *providers.TelemetryData) {
	readHwmonSensorsFrom("/sys/class/hwmon", out)
}

func readHwmonSensorsFrom(baseDir string, out *providers.TelemetryData) {
	matches, err := filepath.Glob(filepath.Join(baseDir, "hwmon*", "temp*_input"))
	if err == nil {
		var preferredTempC, fallbackTempC float64
		for _, path := range matches {
			b, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			mc, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
			if err != nil || mc <= 0 || mc > 150000 {
				continue
			}
			c := mc / 1000.0
			dir := filepath.Dir(path)
			nameBytes, _ := os.ReadFile(filepath.Join(dir, "name"))
			name := strings.ToLower(strings.TrimSpace(string(nameBytes)))
			if strings.Contains(name, "coretemp") || strings.Contains(name, "k10temp") || strings.Contains(name, "zenpower") || strings.Contains(name, "acpitz") {
				if c > preferredTempC {
					preferredTempC = c
				}
			} else if fallbackTempC == 0 {
				fallbackTempC = c
			}
		}
		if preferredTempC > 0 {
			out.CPUTempC = preferredTempC
		} else if fallbackTempC > 0 {
			out.CPUTempC = fallbackTempC
		}
	}
	fans, _ := filepath.Glob(filepath.Join(baseDir, "hwmon*", "fan*_input"))
	for _, fp := range fans {
		b, err := os.ReadFile(fp)
		if err != nil {
			continue
		}
		rpm, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err == nil && rpm > out.FanRPM {
			out.FanRPM = rpm
		}
	}
}

func readBatterySysfs(out *providers.TelemetryData) {
	bats, err := filepath.Glob("/sys/class/power_supply/BAT*")
	if err != nil || len(bats) == 0 {
		return
	}
	capBytes, err := os.ReadFile(filepath.Join(bats[0], "capacity"))
	if err != nil {
		return
	}
	pct, err := strconv.ParseFloat(strings.TrimSpace(string(capBytes)), 64)
	if err != nil {
		return
	}
	out.HasBattery = true
	out.BatteryPct = pct
	if stBytes, err := os.ReadFile(filepath.Join(bats[0], "status")); err == nil {
		out.BatteryCharge = strings.EqualFold(strings.TrimSpace(string(stBytes)), "Charging")
	}
}

func readDRMOrNvidiaGPU(ctx context.Context, out *providers.TelemetryData) {
	// AMD/DRM sysfs gpu_busy_percent (zero external commands).
	if busy, err := filepath.Glob("/sys/class/drm/card*/device/gpu_busy_percent"); err == nil && len(busy) > 0 {
		if b, err := os.ReadFile(busy[0]); err == nil {
			if pct, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); err == nil {
				out.GPUPercent = pct
				out.GPUName = "DRM GPU"
			}
		}
	}
	// Optional nvidia-smi query (user-space tool, safe when present).
	queryNvidiaSMI(ctx, out)
}
