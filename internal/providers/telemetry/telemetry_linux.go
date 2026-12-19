//go:build linux

package telemetry

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cyberdeck-app/cyberdeck/internal/providers"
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
	matches, err := filepath.Glob("/sys/class/hwmon/hwmon*/temp*_input")
	if err != nil {
		return
	}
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
		if (strings.Contains(name, "coretemp") || strings.Contains(name, "k10temp") || strings.Contains(name, "zenpower") || strings.Contains(name, "acpitz")) && c > out.CPUTempC {
			out.CPUTempC = c
		} else if out.CPUTempC == 0 {
			out.CPUTempC = c
		}
	}
	fans, _ := filepath.Glob("/sys/class/hwmon/hwmon*/fan*_input")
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
}
