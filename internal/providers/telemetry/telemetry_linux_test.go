//go:build linux

package telemetry

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func TestReadHwmonSensorsPrefersCPUSensorOverHotterNVMe(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	// hwmon0 sorts earlier and is hotter, simulating an NVMe sensor.
	nvmeDir := filepath.Join(base, "hwmon0")
	cpuDir := filepath.Join(base, "hwmon1")
	if err := os.MkdirAll(nvmeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cpuDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(nvmeDir, "name"), []byte("nvme\n"), 0o600)
	_ = os.WriteFile(filepath.Join(nvmeDir, "temp1_input"), []byte("72000\n"), 0o600)
	_ = os.WriteFile(filepath.Join(cpuDir, "name"), []byte("k10temp\n"), 0o600)
	_ = os.WriteFile(filepath.Join(cpuDir, "temp1_input"), []byte("48500\n"), 0o600)

	var out providers.TelemetryData
	readHwmonSensorsFrom(base, &out)
	if out.CPUTempC != 48.5 {
		t.Fatalf("CPUTempC = %v, want 48.5 (k10temp must not be masked by nvme)", out.CPUTempC)
	}
}
