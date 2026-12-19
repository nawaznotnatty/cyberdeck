package telemetry

import (
	"context"
	"encoding/json"
	"net/http"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/cyberdeck-app/cyberdeck/internal/providers"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	gnet "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

// Provider collects cross-platform pure-Go user-space telemetry (zero CGO, zero kernel drivers).
type Provider struct {
	mu           sync.Mutex
	lastRx       uint64
	lastTx       uint64
	lastNetTime  time.Time
	bridgeURL    string // Optional read-only HTTP JSON bridge for user-installed PawnIO LHM/HWiNFO
	httpClient   *http.Client
}

// New creates a telemetry provider. bridgeURL is optional (e.g., LibreHardwareMonitor web server).
func New(bridgeURL string) *Provider {
	return &Provider{
		bridgeURL:  bridgeURL,
		httpClient: &http.Client{Timeout: 800 * time.Millisecond},
	}
}

func (p *Provider) Capability() providers.CapabilityInfo {
	backend := "gopsutil-v4-userspace"
	switch runtime.GOOS {
	case "linux":
		backend = "proc+hwmon+drm+gopsutil"
	case "windows":
		backend = "userspace-win32+optional-pawnio-bridge"
	case "darwin":
		backend = "sysctl+gopsutil"
	}
	return providers.CapabilityInfo{Available: true, Backend: backend}
}

func (p *Provider) Collect(ctx context.Context) (providers.TelemetryData, error) {
	now := time.Now().UTC()
	out := providers.TelemetryData{
		Timestamp: now,
		Source:    p.Capability().Backend,
	}

	if pcts, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(pcts) > 0 {
		out.CPUPercent = pcts[0]
	}
	if cores, err := cpu.PercentWithContext(ctx, 0, true); err == nil {
		out.CPUCores = cores
	}
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		out.MemUsedBytes = vm.Used
		out.MemTotalBytes = vm.Total
		out.MemPercent = vm.UsedPercent
	}
	rootPath := "/"
	if runtime.GOOS == "windows" {
		rootPath = "C:\\"
	}
	if du, err := disk.UsageWithContext(ctx, rootPath); err == nil {
		out.DiskUsedBytes = du.Used
		out.DiskTotal = du.Total
		out.DiskPercent = du.UsedPercent
	}
	if up, err := host.UptimeWithContext(ctx); err == nil {
		out.UptimeSec = up
	}
	if avg, err := load.AvgWithContext(ctx); err == nil {
		out.Load1 = avg.Load1
	}

	if nics, err := gnet.IOCountersWithContext(ctx, false); err == nil && len(nics) > 0 {
		rx, tx := nics[0].BytesRecv, nics[0].BytesSent
		p.mu.Lock()
		if !p.lastNetTime.IsZero() {
			dt := now.Sub(p.lastNetTime).Seconds()
			if dt > 0 {
				if rx >= p.lastRx {
					out.NetRxBps = float64(rx-p.lastRx) / dt
				}
				if tx >= p.lastTx {
					out.NetTxBps = float64(tx-p.lastTx) / dt
				}
			}
		}
		p.lastRx, p.lastTx, p.lastNetTime = rx, tx, now
		p.mu.Unlock()
	}

	// OS-specific sensors (hwmon, DRM, battery, optional read-only external bridge).
	p.enrichOS(ctx, &out)

	// Top processes (bounded lightweight scan).
	if procs, err := process.ProcessesWithContext(ctx); err == nil {
		stats := make([]providers.ProcessStat, 0, 16)
		limit := len(procs)
		if limit > 80 {
			limit = 80
		}
		for _, pr := range procs[:limit] {
			name, err := pr.NameWithContext(ctx)
			if err != nil || name == "" {
				continue
			}
			cp, _ := pr.CPUPercentWithContext(ctx)
			mi, _ := pr.MemoryInfoWithContext(ctx)
			memMB := 0.0
			if mi != nil {
				memMB = float64(mi.RSS) / (1024 * 1024)
			}
			stats = append(stats, providers.ProcessStat{
				PID: int(pr.Pid), Name: name, CPUPct: cp, MemMB: memMB,
			})
		}
		sort.Slice(stats, func(i, j int) bool { return stats[i].CPUPct > stats[j].CPUPct })
		if len(stats) > 5 {
			stats = stats[:5]
		}
		out.TopProcs = stats
	}

	return out, nil
}

// queryReadOnlyBridge fetches optional sensor readings from a user-installed LibreHardwareMonitor / HWiNFO JSON endpoint.
func (p *Provider) queryReadOnlyBridge(ctx context.Context, out *providers.TelemetryData) {
	if p.bridgeURL == "" {
		return
	}
	req, err := http.NewRequestWithContext(ctx, "GET", p.bridgeURL, nil)
	if err != nil {
		return
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return
	}
	if out.Extra == nil {
		out.Extra = map[string]any{}
	}
	out.Extra["externalBridge"] = "connected"
}
