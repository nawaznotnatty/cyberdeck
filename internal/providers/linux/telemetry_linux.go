//go:build linux

package linux

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"cyberdeck/internal/providers"
)

// telemetryProvider implements providers.TelemetryProvider for Linux.
type telemetryProvider struct {
	available bool
}

// NewTelemetry creates a new Linux telemetry provider.
func NewTelemetry() providers.TelemetryProvider {
	return &telemetryProvider{available: true}
}

func (t *telemetryProvider) Name() string {
	return "linux_telemetry"
}

func (t *telemetryProvider) Available() (bool, string) {
	if t.available {
		return true, ""
	}
	return false, "unsupported_os"
}

func (t *telemetryProvider) GetSnapshot(ctx context.Context) (*providers.TelemetrySnapshot, error) {
	// Read CPU stats from /proc/stat
	if _, err := os.ReadFile("/proc/stat"); err != nil {
		return nil, fmt.Errorf("reading /proc/stat: %w", err)
	}

	// Read memory stats from /proc/meminfo
	memInfo, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return nil, fmt.Errorf("reading /proc/meminfo: %w", err)
	}

	// Parse memory info
	memUsed, memTotal, err := ParseProcMemInfo(string(memInfo))
	if err != nil {
		return nil, err
	}

	// Parse CPU usage - read twice to get delta
	usage, err := estimateCPUUsage()
	if err != nil {
		return nil, err
	}

	// Read network stats from /proc/net/dev
	netStat, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return nil, fmt.Errorf("reading /proc/net/dev: %w", err)
	}
	rxBytes, txBytes, err := ParseProcNetDev(string(netStat))
	if err != nil {
		return nil, err
	}

	// Get disk usage
	var stat syscall.Statfs_t
	if err := syscall.Statfs("/", &stat); err != nil {
		return nil, fmt.Errorf("statfs: %w", err)
	}
	usedPercent := float64(stat.Blocks-stat.Bavail) / float64(stat.Blocks) * 100
	if usedPercent < 0 {
		usedPercent = 0
	} else if usedPercent > 100 {
		usedPercent = 100
	}

	return &providers.TelemetrySnapshot{
		Timestamp:   time.Now(),
		CPUPercent:  usage,
		MemoryUsed:  memUsed,
		MemoryTotal: memTotal,
		NetworkRx:   rxBytes,
		NetworkTx:   txBytes,
		DiskUsage:   usedPercent,
	}, nil
}

func (t *telemetryProvider) StreamDeltas(ctx context.Context, interval time.Duration) (<-chan providers.TelemetrySnapshot, error) {
	ch := make(chan providers.TelemetrySnapshot)

	go func() {
		defer close(ch)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		var lastSnapshot *providers.TelemetrySnapshot

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				snap, err := t.GetSnapshot(ctx)
				if err != nil {
					continue
				}
				if lastSnapshot != nil {
					// Send delta
					select {
					case ch <- deltaSnapshot(lastSnapshot, snap):
					case <-ctx.Done():
						return
					}
				}
				lastSnapshot = snap
			}
		}
	}()

	return ch, nil
}

func (t *telemetryProvider) Subscribe(channel string) error {
	return fmt.Errorf("subscribe: not implemented")
}

func (t *telemetryProvider) Unsubscribe(channel string) error {
	return fmt.Errorf("unsubscribe: not implemented")
}

// parseCPULine extracts the aggregate CPU line from /proc/stat content.
func parseCPULine(content string) string {
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) >= 4 && line[:4] == "cpu " {
			return line
		}
	}
	return ""
}

func estimateCPUUsage() (float64, error) {
	// Read current CPU stat
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, err
	}

	// Parse the aggregate CPU line
	line := parseCPULine(string(data))
	if line == "" {
		return 0, fmt.Errorf("cannot find cpu line in /proc/stat")
	}

	fields := strings.Fields(line)
	if len(fields) < 5 {
		return 0, fmt.Errorf("invalid cpu line format")
	}

	// Sum user + nice + system + irq + softirq + steal (active)
	var active, idle uint64
	for i := 1; i < len(fields); i++ {
		val, err := strconv.ParseUint(fields[i], 10, 64)
		if err != nil {
			continue
		}
		switch i {
		case 1, 2, 3: // user, nice, system
			active += val
		case 4: // idle
			idle = val
		case 5: // iowait
			// excluded from active
		case 6, 7, 8: // irq, softirq, steal
			active += val
		}
	}

	total := active + idle
	if total == 0 {
		return 0, nil
	}

	return float64(active) / float64(total) * 100, nil
}

func deltaSnapshot(old, new *providers.TelemetrySnapshot) providers.TelemetrySnapshot {
	return providers.TelemetrySnapshot{
		Timestamp:   new.Timestamp,
		CPUPercent:  new.CPUPercent - old.CPUPercent,
		MemoryUsed:  new.MemoryUsed - old.MemoryUsed,
		MemoryTotal: new.MemoryTotal,
		NetworkRx:   new.NetworkRx - old.NetworkRx,
		NetworkTx:   new.NetworkTx - old.NetworkTx,
		DiskUsage:   new.DiskUsage - old.DiskUsage,
	}
}
