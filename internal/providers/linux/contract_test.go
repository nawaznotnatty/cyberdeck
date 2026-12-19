package linux

import (
	"context"
	"runtime"
	"testing"
	"time"

	"cyberdeck/internal/providers"
)

func TestContractLinuxRegistryInterfaces(t *testing.T) {
	reg := NewRegistry()
	if reg == nil {
		t.Fatal("NewRegistry() returned nil")
	}
	var _ providers.TelemetryProvider = reg.Telemetry
	var _ providers.AudioProvider = reg.Audio
	var _ providers.MediaProvider = reg.Media
	var _ providers.InputProvider = reg.Input
	var _ providers.WindowMgrProvider = reg.WindowMgr
	var _ providers.OpsProvider = reg.Ops

	if reg.Telemetry == nil || reg.Audio == nil || reg.Media == nil || reg.Input == nil || reg.WindowMgr == nil || reg.Ops == nil {
		t.Fatalf("NewRegistry() left required provider nil: %+v", reg)
	}
}

func TestContractLinuxProcParsers(t *testing.T) {
	stat1 := `cpu  100 0 100 800 0 0 0 0 0 0
cpu0 50 0 50 400 0 0 0 0 0 0
cpu1 50 0 50 400 0 0 0 0 0 0
`
	stat2 := `cpu  150 0 150 900 0 0 0 0 0 0
cpu0 80 0 70 450 0 0 0 0 0 0
cpu1 70 0 80 450 0 0 0 0 0 0
`
	total, cores, err := ParseProcStat(stat1, stat2)
	if err != nil {
		t.Fatalf("ParseProcStat: %v", err)
	}
	if total < 49.9 || total > 50.1 {
		t.Fatalf("total CPU = %v, want ~50.0", total)
	}
	if len(cores) != 2 {
		t.Fatalf("len(cores) = %d, want 2", len(cores))
	}

	zeroCPU, _, err := ParseProcStat(stat1, stat1)
	if err != nil || zeroCPU != 0 {
		t.Fatalf("identical ParseProcStat = (%v, %v), want (0, nil)", zeroCPU, err)
	}

	memSample := `MemTotal:       16384000 kB
MemFree:         2048000 kB
MemAvailable:    6144000 kB
`
	used, totalMem, err := ParseProcMemInfo(memSample)
	if err != nil {
		t.Fatalf("ParseProcMemInfo: %v", err)
	}
	if totalMem != 16384000*1024 {
		t.Fatalf("totalMem = %d, want %d", totalMem, 16384000*1024)
	}
	if used != (16384000-6144000)*1024 {
		t.Fatalf("used = %d, want %d", used, (16384000-6144000)*1024)
	}

	netSample := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 9999999     100    0    0    0     0          0         0  9999999     100    0    0    0     0       0          0
  eth0:    1000      10    0    0    0     0          0         0     2000      20    0    0    0     0       0          0
 wlan0:    3000      30    0    0    0     0          0         0     4000      40    0    0    0     0       0          0
`
	rx, tx, err := ParseProcNetDev(netSample)
	if err != nil {
		t.Fatalf("ParseProcNetDev: %v", err)
	}
	if rx != 4000 || tx != 6000 {
		t.Fatalf("ParseProcNetDev = (rx=%d, tx=%d), want (4000, 6000) excluding lo", rx, tx)
	}
}

func TestContractLinuxWaylandFirstSelection(t *testing.T) {
	// Wayland MUST win over X11 when both WAYLAND_DISPLAY and DISPLAY are set (ADR 0006).
	backend, avail, reason := DetectDisplayBackend("wayland-1", ":0")
	if backend != "wayland" || !avail || reason != "" {
		t.Fatalf("DetectDisplayBackend(wayland, x11) = (%q, %v, %q), want (wayland, true, \"\")", backend, avail, reason)
	}

	// X11 is an explicit compatibility fallback only when WAYLAND_DISPLAY is absent.
	backend, avail, reason = DetectDisplayBackend("", ":0")
	if backend != "x11_fallback" || !avail || reason == "" {
		t.Fatalf("DetectDisplayBackend(\"\", :0) = (%q, %v, %q), want (x11_fallback, true, non-empty reason)", backend, avail, reason)
	}

	// Headless is a first-class state with available=false and reason="no_display".
	backend, avail, reason = DetectDisplayBackend("", "")
	if backend != "headless" || avail || reason != "no_display" {
		t.Fatalf("DetectDisplayBackend(\"\", \"\") = (%q, %v, %q), want (headless, false, no_display)", backend, avail, reason)
	}

	report := SelectionReport()
	if len(report) == 0 {
		t.Fatal("SelectionReport() returned empty slice; --doctor requires Linux provider selection order")
	}
}

func TestContractLinuxLiveTelemetryAndOps(t *testing.T) {
	ops := NewOps()
	if _, err := ops.ExecuteAction(context.Background(), "rm -rf /", nil); err == nil {
		t.Fatal("OpsProvider must reject arbitrary non-allowlisted action")
	}
	res, err := ops.ExecuteAction(context.Background(), "ping", nil)
	if err != nil || res == nil {
		t.Fatalf("OpsProvider ping failed: res=%v err=%v", res, err)
	}

	if runtime.GOOS != "linux" {
		return
	}
	tel := NewTelemetry()
	if ok, reason := tel.Available(); !ok {
		t.Fatalf("Linux TelemetryProvider.Available() = false (%q), want true on Linux", reason)
	}
	snap, err := tel.GetSnapshot(context.Background())
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if snap.MemoryTotal == 0 {
		t.Fatal("GetSnapshot returned MemoryTotal == 0 on live Linux host")
	}
	if snap.CPUPercent < 0 || snap.CPUPercent > 100 {
		t.Fatalf("GetSnapshot CPUPercent = %v, out of [0, 100]", snap.CPUPercent)
	}

	ctx, cancel := context.WithCancel(context.Background())
	ch, err := tel.StreamDeltas(ctx, 20*time.Millisecond)
	if err != nil {
		cancel()
		t.Fatalf("StreamDeltas: %v", err)
	}
	select {
	case <-ch:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("timed out waiting for first telemetry stream delta")
	}
	cancel()
	deadline := time.After(time.Second)
	for {
		select {
		case _, open := <-ch:
			if !open {
				return
			}
		case <-deadline:
			t.Fatal("StreamDeltas channel did not close after context cancellation")
		}
	}
}
