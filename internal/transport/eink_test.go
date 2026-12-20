package transport

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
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

func TestRenderEInkLayoutsAndETag(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, 12, 20, 14, 35, 0, 0, time.UTC)
	for _, layout := range []string{"hud", "focus", "agent", "radar"} {
		data, etag, shortHash, err := RenderEInkFrameWithMeta(EInkOptions{
			Width:     800,
			Height:    480,
			Theme:     "eink",
			Layout:    layout,
			HostState: "active",
			Now:       fixed,
			Telemetry: domain.TelemetrySnapshot{
				CPUPercent: 51, CPUTempC: 60, MemPercent: 48, GPUPercent: 22, GPUTempC: 55,
				DiskPercent: 39, FanRPM: 1200, NetRxBps: 204800, NetTxBps: 65536, UptimeSec: 7200, Load1: 0.72,
			},
			Tiles: map[string]domain.AgentTileStatus{
				"a1": {TileID: "a1", AgentName: "Coder", State: "running", Progress: 60, Model: "gemini-4-carbon", CurrentTool: "go test", Steps: []domain.AgentStep{{Label: "compiled", Status: "done"}}},
				"a2": {TileID: "a2", AgentName: "Audit", State: "blocked", Progress: 30, Message: "awaiting approval"},
			},
			Approvals: []domain.ApprovalPrompt{{ID: "ap1", Title: "Merge?", Status: "pending"}},
			Services: []EInkServiceStatus{
				{Name: "DNS", Up: true, LatencyMs: 2},
				{Name: "API", Up: false, LatencyMs: 500},
			},
			MediaTitle: "Aphex Twin - Xtal",
		})
		if err != nil {
			t.Fatalf("layout %s failed: %v", layout, err)
		}
		if len(data) > 90*1024 {
			t.Fatalf("layout %s PNG size %d > 90KB", layout, len(data))
		}
		if len(shortHash) != 8 || !bytes.HasPrefix([]byte(etag), []byte(`"sha256-`)) {
			t.Fatalf("layout %s invalid metadata etag=%q shortHash=%q", layout, etag, shortHash)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("layout %s decode error: %v", layout, err)
		}
		pal, ok := img.ColorModel().(color.Palette)
		if !ok || len(pal) > 16 {
			t.Fatalf("layout %s palette invalid: ok=%v len=%d", layout, ok, len(pal))
		}
		if !ETagMatches(etag, etag) || !ETagMatches("W/"+etag, etag) || !ETagMatches(`"other", `+etag, etag) || !ETagMatches("*", etag) {
			t.Fatalf("ETagMatches failed positive checks for %s", etag)
		}
		if ETagMatches(`"sha256-0000000000000000"`, etag) || ETagMatches("", etag) {
			t.Fatalf("ETagMatches failed negative checks for %s", etag)
		}
	}
	if NormalizeEInkLayout("unknown") != "hud" {
		t.Fatal("expected unknown layout to normalize to hud")
	}
}
