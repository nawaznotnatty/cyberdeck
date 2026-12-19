//go:build windows

package windows

import (
	"context"
	"fmt"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"cyberdeck/internal/providers"
)

var (
	kernel32DLL             = syscall.NewLazyDLL("kernel32.dll")
	procGetSystemTimes      = kernel32DLL.NewProc("GetSystemTimes")
	procGlobalMemoryStatus  = kernel32DLL.NewProc("GlobalMemoryStatusEx")
	procGetDiskFreeSpaceExW = kernel32DLL.NewProc("GetDiskFreeSpaceExW")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type winTelemetryProvider struct {
	mu         sync.Mutex
	hasPrev    bool
	prevIdle   uint64
	prevKernel uint64
	prevUser   uint64
	channels   map[string]bool
}

// NewTelemetry returns the user-mode Windows telemetry provider (ADR 0006).
func NewTelemetry() providers.TelemetryProvider {
	return &winTelemetryProvider{
		channels: make(map[string]bool),
	}
}

func (p *winTelemetryProvider) Name() string { return "windows-telemetry" }

func (p *winTelemetryProvider) Available() (bool, string) { return true, "" }

func (p *winTelemetryProvider) Subscribe(channel string) error {
	p.mu.Lock()
	p.channels[channel] = true
	p.mu.Unlock()
	return nil
}

func (p *winTelemetryProvider) Unsubscribe(channel string) error {
	p.mu.Lock()
	delete(p.channels, channel)
	p.mu.Unlock()
	return nil
}

func (p *winTelemetryProvider) GetSnapshot(ctx context.Context) (*providers.TelemetrySnapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	snap := &providers.TelemetrySnapshot{
		Timestamp: time.Now(),
	}

	var idleFT, kernelFT, userFT syscall.Filetime
	r1, _, err := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idleFT)),
		uintptr(unsafe.Pointer(&kernelFT)),
		uintptr(unsafe.Pointer(&userFT)),
	)
	if r1 == 0 {
		return nil, fmt.Errorf("GetSystemTimes failed: %w", err)
	}
	idle := filetimeToUint64(idleFT)
	kernel := filetimeToUint64(kernelFT)
	user := filetimeToUint64(userFT)

	p.mu.Lock()
	if p.hasPrev && idle >= p.prevIdle && kernel >= p.prevKernel && user >= p.prevUser {
		snap.CPUPercent = ComputeCPUPercent(
			idle-p.prevIdle,
			kernel-p.prevKernel,
			user-p.prevUser,
		)
	}
	p.prevIdle = idle
	p.prevKernel = kernel
	p.prevUser = user
	p.hasPrev = true
	p.mu.Unlock()

	var mem memoryStatusEx
	mem.Length = uint32(unsafe.Sizeof(mem))
	r2, _, err := procGlobalMemoryStatus.Call(uintptr(unsafe.Pointer(&mem)))
	if r2 == 0 {
		return nil, fmt.Errorf("GlobalMemoryStatusEx failed: %w", err)
	}
	snap.MemoryTotal = mem.TotalPhys
	if mem.TotalPhys >= mem.AvailPhys {
		snap.MemoryUsed = mem.TotalPhys - mem.AvailPhys
	}

	if rootPtr, err := syscall.UTF16PtrFromString("C:/"); err == nil {
		var freeAvail, totalBytes, totalFree uint64
		r3, _, _ := procGetDiskFreeSpaceExW.Call(
			uintptr(unsafe.Pointer(rootPtr)),
			uintptr(unsafe.Pointer(&freeAvail)),
			uintptr(unsafe.Pointer(&totalBytes)),
			uintptr(unsafe.Pointer(&totalFree)),
		)
		if r3 != 0 {
			snap.DiskUsage = ComputeDiskUsagePercent(totalBytes, totalFree)
		}
	}

	return snap, nil
}

func (p *winTelemetryProvider) StreamDeltas(ctx context.Context, interval time.Duration) (<-chan providers.TelemetrySnapshot, error) {
	if interval <= 0 {
		interval = time.Second
	}
	out := make(chan providers.TelemetrySnapshot, 1)
	go func() {
		defer close(out)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			if snap, err := p.GetSnapshot(ctx); err == nil && snap != nil {
				select {
				case out <- *snap:
				case <-ctx.Done():
					return
				default:
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return out, nil
}

func filetimeToUint64(ft syscall.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}
