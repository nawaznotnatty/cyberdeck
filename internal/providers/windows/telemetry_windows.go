//go:build windows

package windows

import (
	"context"
	"syscall"
	"time"
	"unsafe"

	"cyberdeck/internal/providers"
)

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	procGetSystemTimes = kernel32.NewProc("GetSystemTimes")
)

// winPerfCounters holds cached Windows performance counter values.
type winPerfCounters struct {
	idleTime   uint64
	kernelTime uint64
	userTime   uint64
	lastSample time.Time
}

// windowsTelemetry implements TelemetryProvider for Windows user-mode APIs.
type windowsTelemetry struct {
	counters winPerfCounters
}

func NewTelemetry() *windowsTelemetry {
	return &windowsTelemetry{}
}

func (t *windowsTelemetry) Name() string {
	return "windows_telemetry"
}

func (t *windowsTelemetry) Available() (bool, string) {
	// Check if GetSystemTimes is available (user-mode API)
	if procGetSystemTimes.Addr() == 0 {
		return false, "GetSystemTimes unavailable"
	}
	return true, ""
}

func (t *windowsTelemetry) GetSnapshot(ctx context.Context) (*providers.TelemetrySnapshot, error) {
	// Call GetSystemTimes for CPU times
	var idle, kernel, user int64
	ret, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if ret == 0 {
		return nil, ErrGetSystemTimesFailed
	}

	t.counters.idleTime = uint64(idle)
	t.counters.kernelTime = uint64(kernel)
	t.counters.userTime = uint64(user)
	t.counters.lastSample = time.Now()

	// Memory using GlobalMemoryStatusEx
	memStatus := &syscall.MemoryStatusEx{
		MemoryLength: uint32(unsafe.Sizeof(syscall.MemoryStatusEx{})),
	}
	ret2, _, _ := kernel32.NewProc("GlobalMemoryStatusEx").Call(
		uintptr(unsafe.Pointer(memStatus)),
	)
	if ret2 == 0 {
		return nil, ErrGlobalMemoryStatusExFailed
	}

	cpuPct := ComputeCPUPercent(t.counters.idleTime, t.counters.kernelTime, t.counters.userTime)

	return &providers.TelemetrySnapshot{
		CPU: map[string]float64{
			"percent": cpuPct,
		},
		Memory: map[string]float64{
			"working_set_mb": float64(memStatus.ullAvailPhys) / (1024 * 1024),
		},
	}, nil
}

func (t *windowsTelemetry) StreamDeltas(ctx context.Context, interval time.Duration) (<-chan providers.TelemetrySnapshot, error) {
	ch := make(chan providers.TelemetrySnapshot)
	go func() {
		defer close(ch)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				snap, err := t.GetSnapshot(ctx)
				if err != nil {
					continue
				}
				ch <- *snap
			}
		}
	}()
	return ch, nil
}

func (t *windowsTelemetry) Subscribe(channel string) error {
	return nil
}

func (t *windowsTelemetry) Unsubscribe(channel string) error {
	return nil
}

var ErrGetSystemTimesFailed = syscall.Errno(0x57) // ERROR_INVALID_FUNCTION as sentinel
var ErrGlobalMemoryStatusExFailed = syscall.Errno(0x57)
