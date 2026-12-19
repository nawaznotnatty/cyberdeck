package windows

import (
	"runtime"
	"strings"
	"testing"

	"cyberdeck/internal/providers"
)

func TestContractWindowsRegistryInterfaces(t *testing.T) {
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
	var _ providers.TrayProvider = reg.Tray

	if reg.Telemetry == nil || reg.Audio == nil || reg.Media == nil || reg.Input == nil || reg.WindowMgr == nil || reg.Ops == nil || reg.Tray == nil {
		t.Fatalf("NewRegistry() left required provider nil: %+v", reg)
	}

	if runtime.GOOS != "windows" {
		if ok, reason := reg.Telemetry.Available(); ok || reason != "unsupported_os" {
			t.Fatalf("non-windows Telemetry.Available() = (%v, %q), want (false, unsupported_os)", ok, reason)
		}
	}
}

func TestContractWindowsADR0006ClosedSourcesAndZeroRing0(t *testing.T) {
	sources := DeclaredSources()
	if len(sources) < 5 {
		t.Fatalf("DeclaredSources() returned %d rows, want >= 5 user-mode sources", len(sources))
	}

	seen := map[string]bool{}
	forbidden := []string{"win" + "ring0", "ring-0", "ring0", "kernel driver", "raw_registry"}
	for _, s := range sources {
		if strings.TrimSpace(s.Metric) == "" || strings.TrimSpace(s.UserModeAPI) == "" || strings.TrimSpace(s.PermissionClass) == "" {
			t.Fatalf("incomplete TelemetrySource row: %+v", s)
		}
		if s.RefreshHz <= 0 {
			t.Fatalf("TelemetrySource %q must declare positive RefreshHz, got %v", s.Metric, s.RefreshHz)
		}
		joined := strings.ToLower(s.Metric + " " + s.UserModeAPI + " " + s.PermissionClass)
		for _, bad := range forbidden {
			if strings.Contains(joined, bad) {
				t.Fatalf("ADR 0006 / Invariant 7 violation: source %+v contains %q", s, bad)
			}
		}
		seen[strings.ToLower(s.Metric)] = true
	}

	for _, req := range []string{"cpu", "memory", "network", "disk"} {
		found := false
		for k := range seen {
			if strings.Contains(k, req) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("DeclaredSources() missing required metric family %q (got %v)", req, seen)
		}
	}

	// Ring-0 module guard must pass clean user-mode DLLs and reject ring-0 drivers.
	if err := ValidateNoRing0([]string{"kernel32.dll", "user32.dll", "iphlpapi.dll", "ole32.dll"}); err != nil {
		t.Fatalf("ValidateNoRing0 rejected clean modules: %v", err)
	}
	for _, badMod := range []string{"Win" + "Ring0x64.sys", "Win" + "Ring0.dll", "inpoutx64.dll", "RTCore64.sys"} {
		if err := ValidateNoRing0([]string{"kernel32.dll", badMod}); err == nil {
			t.Fatalf("ValidateNoRing0 failed to reject forbidden ring-0 module %q", badMod)
		}
	}
}

func TestContractWindowsCounterMath(t *testing.T) {
	// Windows GetSystemTimes: kernelDelta includes idleDelta.
	// idle=500, kernel=750, user=250 => total=1000, busy=500 => 50.0%
	pct := ComputeCPUPercent(500, 750, 250)
	if pct < 49.9 || pct > 50.1 {
		t.Fatalf("ComputeCPUPercent(500, 750, 250) = %v, want 50.0", pct)
	}
	if pct := ComputeCPUPercent(0, 0, 0); pct != 0 {
		t.Fatalf("ComputeCPUPercent(0,0,0) = %v, want 0", pct)
	}
	if pct := ComputeCPUPercent(2000, 500, 500); pct != 0 {
		t.Fatalf("ComputeCPUPercent with idle > total = %v, want 0 (clamped)", pct)
	}

	disk := ComputeDiskUsagePercent(1000, 250)
	if disk < 74.9 || disk > 75.1 {
		t.Fatalf("ComputeDiskUsagePercent(1000, 250) = %v, want 75.0", disk)
	}
	if disk := ComputeDiskUsagePercent(0, 0); disk != 0 {
		t.Fatalf("ComputeDiskUsagePercent(0, 0) = %v, want 0", disk)
	}
}
