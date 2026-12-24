package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	gnet "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

const (
	maxBridgeResponseBytes = 256 * 1024
	nvidiaSMITimeout       = 2 * time.Second
	nvidiaSMIMaxBytes      = 64 * 1024
)

// Provider collects cross-platform pure-Go user-space telemetry (zero CGO, zero kernel drivers).
type Provider struct {
	mu          sync.Mutex
	lastRx      uint64
	lastTx      uint64
	lastNetTime time.Time
	bridgeURL   string // Optional read-only HTTP JSON bridge for user-installed PawnIO LHM/HWiNFO
	httpClient  *http.Client
}

// New creates a telemetry provider. bridgeURL is optional (e.g., LibreHardwareMonitor web server).
func New(bridgeURL string) *Provider {
	return &Provider{
		bridgeURL: bridgeURL,
		httpClient: &http.Client{
			Timeout:       800 * time.Millisecond,
			CheckRedirect: bridgeRedirectPolicy,
		},
	}
}

func bridgeRedirectPolicy(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("redirect to disallowed scheme %q", req.URL.Scheme)
	}
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(req.URL.Hostname())), ".")
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return errors.New("redirect to loopback blocked")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
			return fmt.Errorf("redirect to restricted IP %s blocked", ip)
		}
	}
	return nil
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

	// Top processes (scan all processes while respecting ctx cancellation).
	if procs, err := process.ProcessesWithContext(ctx); err == nil {
		stats := make([]providers.ProcessStat, 0, min(len(procs), 64))
		for _, pr := range procs {
			if ctx.Err() != nil {
				break
			}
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

type boundedOutput struct {
	buf   bytes.Buffer
	limit int
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = b.buf.Write(p[:rem])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func queryNvidiaSMI(ctx context.Context, out *providers.TelemetryData) {
	path, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	nCtx, cancel := context.WithTimeout(ctx, nvidiaSMITimeout)
	defer cancel()
	cmd := exec.CommandContext(nCtx, path, "--query-gpu=name,utilization.gpu,temperature.gpu", "--format=csv,noheader,nounits")
	buf := &boundedOutput{limit: nvidiaSMIMaxBytes}
	cmd.Stdout = buf
	if err := cmd.Run(); err != nil {
		return
	}
	line := strings.TrimSpace(strings.Split(buf.buf.String(), "\n")[0])
	parts := strings.Split(line, ",")
	if len(parts) < 3 {
		return
	}
	out.GPUName = strings.TrimSpace(parts[0])
	if u, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64); err == nil {
		out.GPUPercent = u
	}
	if t, err := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64); err == nil {
		out.GPUTempC = t
	}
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
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBridgeResponseBytes+1))
	if err != nil || len(body) > maxBridgeResponseBytes || !json.Valid(body) {
		return
	}
	if out.Extra == nil {
		out.Extra = map[string]any{}
	}
	out.Extra["externalBridge"] = "connected"
	parseReadOnlyBridgeJSON(body, out)
}

func parseReadOnlyBridgeJSON(body []byte, out *providers.TelemetryData) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return
	}
	// Flat HWiNFO-style JSON bridge fields (best-effort, non-zero only when absent).
	for k, v := range raw {
		num, ok := asFloat(v)
		if !ok {
			continue
		}
		kl := strings.ToLower(k)
		switch {
		case out.CPUTempC == 0 && (kl == "cputemp" || kl == "cputempc" || kl == "cpu_temp"):
			out.CPUTempC = num
		case out.GPUTempC == 0 && (kl == "gputemp" || kl == "gputempc" || kl == "gpu_temp"):
			out.GPUTempC = num
		case out.FanRPM == 0 && (kl == "fanrpm" || kl == "fan_rpm"):
			out.FanRPM = int(num)
		}
	}
	// Recursive LibreHardwareMonitor data.json tree traversal (Text / Value / Children).
	walkLHMNode(raw, "", out)
}

func walkLHMNode(node map[string]any, parentText string, out *providers.TelemetryData) {
	text, _ := node["Text"].(string)
	valStr, _ := node["Value"].(string)
	if text != "" && valStr != "" {
		ctx := strings.ToLower(parentText + " " + text)
		if out.CPUTempC == 0 && strings.Contains(ctx, "cpu") && (strings.Contains(valStr, "°C") || strings.Contains(valStr, " C")) {
			if n, ok := parseBridgeNumericPrefix(valStr); ok && n > 0 && n < 150 {
				out.CPUTempC = n
			}
		} else if out.GPUTempC == 0 && strings.Contains(ctx, "gpu") && (strings.Contains(valStr, "°C") || strings.Contains(valStr, " C")) {
			if n, ok := parseBridgeNumericPrefix(valStr); ok && n > 0 && n < 150 {
				out.GPUTempC = n
			}
		} else if out.FanRPM == 0 && strings.Contains(ctx, "fan") && strings.Contains(strings.ToUpper(valStr), "RPM") {
			if n, ok := parseBridgeNumericPrefix(valStr); ok && n >= 0 && n < 30000 {
				out.FanRPM = int(n)
			}
		}
	}
	if children, ok := node["Children"].([]any); ok {
		nextParent := parentText
		if text != "" {
			nextParent = text
		}
		for _, ch := range children {
			if cm, ok := ch.(map[string]any); ok {
				walkLHMNode(cm, nextParent, out)
			}
		}
	}
}

func parseBridgeNumericPrefix(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	end := 0
	for end < len(s) {
		c := s[end]
		if (c >= '0' && c <= '9') || c == '.' || (end == 0 && c == '-') {
			end++
			continue
		}
		break
	}
	if end == 0 {
		return 0, false
	}
	n, err := strconv.ParseFloat(s[:end], 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		return parseBridgeNumericPrefix(x)
	default:
		return 0, false
	}
}
