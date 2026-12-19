package transport

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"
	"time"

	"github.com/cyberdeck-app/cyberdeck/internal/domain"
)

func TestRenderEInkPNGConstraints(t *testing.T) {
	t.Parallel()
	data, err := RenderEInkPNG(EInkOptions{
		Width:     800,
		Height:    480,
		Theme:     "eink",
		HostState: "active",
		Now:       time.Date(2026, 12, 20, 14, 35, 0, 0, time.UTC),
		Telemetry: domain.TelemetrySnapshot{
			CPUPercent: 42, CPUTempC: 61, MemPercent: 68, GPUPercent: 88, GPUTempC: 72,
			DiskPercent: 54, HasBattery: true, BatteryPct: 81, BatteryCharge: true, UptimeSec: 9420, Load1: 1.24,
		},
		AgentTile:  domain.AgentTileStatus{State: "running", Message: "Building Cyberdeck v1"},
		MediaTitle: "Boards of Canada - Roygbiv",
	})
	if err != nil {
		t.Fatalf("RenderEInkPNG: %v", err)
	}
	if !bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		t.Fatal("invalid PNG magic bytes")
	}
	if len(data) > 90*1024 {
		t.Fatalf("PNG size %d exceeds 90 KB limit", len(data))
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	if img.Bounds().Dx() != 800 || img.Bounds().Dy() != 480 {
		t.Fatalf("unexpected dimensions %v", img.Bounds())
	}
	pal, ok := img.ColorModel().(color.Palette)
	if !ok || len(pal) > 16 {
		t.Fatalf("expected paletted PNG with <= 16 colors, got ok=%v len=%d", ok, len(pal))
	}
	if ComputeRefreshRate(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC), "active") >= ComputeRefreshRate(time.Date(2026, 12, 21, 2, 0, 0, 0, time.UTC), "active") {
		t.Fatal("expected slower refresh rate overnight")
	}
	if ComputeRefreshRate(time.Now(), "sleeping") <= ComputeRefreshRate(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC), "active") {
		t.Fatal("expected slower refresh rate while sleeping")
	}
}
