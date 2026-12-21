package transport

import (
	"bytes"
	"encoding/json"
	"image"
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

func renderTestPaletted(t *testing.T, opts EInkOptions) *image.Paletted {
	t.Helper()
	img, err := renderEInkPaletted(opts)
	if err != nil {
		t.Fatalf("renderEInkPaletted: %v", err)
	}
	return img
}

func hasDirtyRegion(rects []DirtyRect, region string) (DirtyRect, bool) {
	for _, r := range rects {
		if r.Region == region {
			return r, true
		}
	}
	return DirtyRect{}, false
}

func assertAllChangedPixelsCovered(t *testing.T, prev, cur *image.Paletted, rects []DirtyRect) {
	t.Helper()
	b := cur.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if prev.ColorIndexAt(x, y) == cur.ColorIndexAt(x, y) {
				continue
			}
			covered := false
			for _, r := range rects {
				if x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H {
					covered = true
					break
				}
			}
			if !covered {
				t.Fatalf("changed pixel (%d,%d) not covered by any dirty rect %+v", x, y, rects)
			}
		}
	}
}

func TestComputeEInkDirtyRectsEdgeCases(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, 12, 20, 14, 35, 0, 0, time.UTC)
	baseOpts := EInkOptions{
		Width:     800,
		Height:    480,
		Theme:     "eink",
		Layout:    "hud",
		HostState: "active",
		Now:       fixed,
		Telemetry: domain.TelemetrySnapshot{CPUPercent: 25, MemPercent: 50},
	}
	cur := renderTestPaletted(t, baseOpts)

	// nil prev -> full
	rects := ComputeEInkDirtyRects(nil, cur, "hud", false)
	if len(rects) != 1 || rects[0] != (DirtyRect{Region: "full", X: 0, Y: 0, W: 800, H: 480}) {
		t.Fatalf("expected full rect for nil prev, got %+v", rects)
	}

	// fullRefresh=true on identical frame -> full
	rects = ComputeEInkDirtyRects(cur, cur, "hud", true)
	if len(rects) != 1 || rects[0].Region != "full" {
		t.Fatalf("expected full rect when fullRefresh=true, got %+v", rects)
	}

	// identical frame with fullRefresh=false -> non-nil empty slice serializing to []
	rects = ComputeEInkDirtyRects(cur, cur, "hud", false)
	if rects == nil || len(rects) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", rects)
	}
	raw, err := json.Marshal(rects)
	if err != nil || string(raw) != "[]" {
		t.Fatalf("expected [] JSON, got %q err=%v", string(raw), err)
	}

	// bounds mismatch -> full
	smallerOpts := baseOpts
	smallerOpts.Width = 640
	smaller := renderTestPaletted(t, smallerOpts)
	rects = ComputeEInkDirtyRects(smaller, cur, "hud", false)
	if len(rects) != 1 || rects[0] != (DirtyRect{Region: "full", X: 0, Y: 0, W: 800, H: 480}) {
		t.Fatalf("expected full rect on bounds change, got %+v", rects)
	}
}

func TestComputeEInkDirtyRectsAllLayouts(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, 12, 20, 14, 35, 0, 0, time.UTC)

	t.Run("hud_desktop", func(t *testing.T) {
		t.Parallel()
		base := EInkOptions{
			Width: 800, Height: 480, Theme: "eink", Layout: "hud", HostState: "active", Now: fixed,
			Telemetry:  domain.TelemetrySnapshot{CPUPercent: 20, CPUTempC: 50, MemPercent: 40, GPUPercent: 10, GPUTempC: 45, DiskPercent: 30},
			AgentTile:  domain.AgentTileStatus{State: "idle", Message: "READY"},
			MediaTitle: "Track A",
		}
		img0 := renderTestPaletted(t, base)

		// Telemetry change only -> telemetry rect only.
		telOpts := base
		telOpts.Telemetry.CPUPercent = 92
		telOpts.Telemetry.CPUTempC = 81
		imgTel := renderTestPaletted(t, telOpts)
		rects := ComputeEInkDirtyRects(img0, imgTel, "hud", false)
		if _, ok := hasDirtyRegion(rects, "telemetry"); !ok || len(rects) != 1 {
			t.Fatalf("expected only telemetry dirty rect, got %+v", rects)
		}
		assertAllChangedPixelsCovered(t, img0, imgTel, rects)

		// Clock minute change only -> clock rect only.
		clkOpts := base
		clkOpts.Now = fixed.Add(1 * time.Minute)
		imgClk := renderTestPaletted(t, clkOpts)
		rects = ComputeEInkDirtyRects(img0, imgClk, "hud", false)
		if _, ok := hasDirtyRegion(rects, "clock"); !ok || len(rects) != 1 {
			t.Fatalf("expected only clock dirty rect, got %+v", rects)
		}
		assertAllChangedPixelsCovered(t, img0, imgClk, rects)

		// Footer media change only -> footer rect only.
		footOpts := base
		footOpts.MediaTitle = "Track B"
		imgFoot := renderTestPaletted(t, footOpts)
		rects = ComputeEInkDirtyRects(img0, imgFoot, "hud", false)
		if _, ok := hasDirtyRegion(rects, "footer"); !ok || len(rects) != 1 {
			t.Fatalf("expected only footer dirty rect, got %+v", rects)
		}
		assertAllChangedPixelsCovered(t, img0, imgFoot, rects)

		// Header host state change -> header rect only.
		hdrOpts := base
		hdrOpts.HostState = "locked"
		imgHdr := renderTestPaletted(t, hdrOpts)
		rects = ComputeEInkDirtyRects(img0, imgHdr, "hud", false)
		if _, ok := hasDirtyRegion(rects, "header"); !ok || len(rects) != 1 {
			t.Fatalf("expected only header dirty rect, got %+v", rects)
		}
		assertAllChangedPixelsCovered(t, img0, imgHdr, rects)
	})

	t.Run("hud_narrow_w_lt_600", func(t *testing.T) {
		t.Parallel()
		base := EInkOptions{
			Width: 480, Height: 320, Theme: "eink", Layout: "hud", HostState: "active", Now: fixed,
			Telemetry: domain.TelemetrySnapshot{CPUPercent: 15, MemPercent: 35, GPUPercent: 10, DiskPercent: 20},
		}
		img0 := renderTestPaletted(t, base)
		next := base
		next.Telemetry.CPUPercent = 95
		next.Telemetry.MemPercent = 88
		img1 := renderTestPaletted(t, next)

		rects := ComputeEInkDirtyRects(img0, img1, "hud", false)
		if len(rects) == 0 {
			t.Fatal("expected dirty rects for narrow hud telemetry change")
		}
		if _, ok := hasDirtyRegion(rects, "telemetry"); !ok {
			t.Fatalf("expected telemetry region in narrow hud, got %+v", rects)
		}
		assertAllChangedPixelsCovered(t, img0, img1, rects)
	})

	t.Run("focus", func(t *testing.T) {
		t.Parallel()
		base := EInkOptions{
			Width: 800, Height: 480, Theme: "eink", Layout: "focus", HostState: "active", Now: fixed,
			AgentTile: domain.AgentTileStatus{AgentName: "Coder", State: "running", Progress: 25, Message: "Step 1"},
		}
		img0 := renderTestPaletted(t, base)

		nextClock := base
		nextClock.Now = fixed.Add(2 * time.Minute)
		imgClock := renderTestPaletted(t, nextClock)
		rects := ComputeEInkDirtyRects(img0, imgClock, "focus", false)
		if _, ok := hasDirtyRegion(rects, "clock"); !ok || len(rects) != 1 {
			t.Fatalf("expected focus clock dirty rect, got %+v", rects)
		}
		assertAllChangedPixelsCovered(t, img0, imgClock, rects)

		nextAgent := base
		nextAgent.AgentTile.Progress = 85
		nextAgent.Approvals = []domain.ApprovalPrompt{{ID: "a1", Status: "pending"}}
		imgAgent := renderTestPaletted(t, nextAgent)
		rects = ComputeEInkDirtyRects(img0, imgAgent, "focus", false)
		if _, ok := hasDirtyRegion(rects, "agent"); !ok || len(rects) != 1 {
			t.Fatalf("expected focus agent dirty rect, got %+v", rects)
		}
		assertAllChangedPixelsCovered(t, img0, imgAgent, rects)
	})

	t.Run("agent", func(t *testing.T) {
		t.Parallel()
		base := EInkOptions{
			Width: 800, Height: 480, Theme: "eink", Layout: "agent", HostState: "active", Now: fixed,
			Tiles: map[string]domain.AgentTileStatus{
				"a1": {TileID: "a1", AgentName: "Coder", State: "running", Progress: 40},
				"a2": {TileID: "a2", AgentName: "Audit", State: "idle", Progress: 10},
				"a3": {TileID: "a3", AgentName: "Deploy", State: "idle", Progress: 0},
			},
		}
		img0 := renderTestPaletted(t, base)

		next := base
		next.Tiles = map[string]domain.AgentTileStatus{
			"a1": base.Tiles["a1"],
			"a2": {TileID: "a2", AgentName: "Audit", State: "blocked", Progress: 75, Message: "WAIT"},
			"a3": base.Tiles["a3"],
		}
		next.Approvals = []domain.ApprovalPrompt{{ID: "ap1", Status: "pending"}}
		img1 := renderTestPaletted(t, next)
		rects := ComputeEInkDirtyRects(img0, img1, "agent", false)
		if _, ok := hasDirtyRegion(rects, "agent-1"); !ok {
			t.Fatalf("expected agent-1 dirty rect, got %+v", rects)
		}
		if _, ok := hasDirtyRegion(rects, "approvals"); !ok {
			t.Fatalf("expected approvals dirty rect, got %+v", rects)
		}
		if _, ok := hasDirtyRegion(rects, "agent-0"); ok {
			t.Fatalf("did not expect agent-0 dirty rect, got %+v", rects)
		}
		assertAllChangedPixelsCovered(t, img0, img1, rects)
	})

	t.Run("radar", func(t *testing.T) {
		t.Parallel()
		base := EInkOptions{
			Width: 800, Height: 480, Theme: "eink", Layout: "radar", HostState: "active", Now: fixed,
			Telemetry: domain.TelemetrySnapshot{CPUPercent: 15, MemPercent: 30},
			Services: []EInkServiceStatus{
				{Name: "DNS", Up: true, LatencyMs: 4},
				{Name: "API", Up: true, LatencyMs: 12},
			},
		}
		img0 := renderTestPaletted(t, base)

		nextTel := base
		nextTel.Telemetry.CPUPercent = 91
		imgTel := renderTestPaletted(t, nextTel)
		rects := ComputeEInkDirtyRects(img0, imgTel, "radar", false)
		if _, ok := hasDirtyRegion(rects, "telemetry"); !ok || len(rects) != 1 {
			t.Fatalf("expected radar telemetry dirty rect, got %+v", rects)
		}
		assertAllChangedPixelsCovered(t, img0, imgTel, rects)

		nextSvc := base
		nextSvc.Services = []EInkServiceStatus{
			{Name: "DNS", Up: true, LatencyMs: 4},
			{Name: "API", Up: false, LatencyMs: 999},
		}
		imgSvc := renderTestPaletted(t, nextSvc)
		rects = ComputeEInkDirtyRects(img0, imgSvc, "radar", false)
		if _, ok := hasDirtyRegion(rects, "services"); !ok || len(rects) != 1 {
			t.Fatalf("expected radar services dirty rect, got %+v", rects)
		}
		assertAllChangedPixelsCovered(t, img0, imgSvc, rects)
	})
}

func TestComputeEInkDirtyRectsNarrowW240HeaderBounds(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, 12, 20, 14, 35, 0, 0, time.UTC)
	base := EInkOptions{
		Width:     240,
		Height:    160,
		Theme:     "eink",
		Layout:    "hud",
		HostState: "active",
		Now:       fixed,
		Telemetry: domain.TelemetrySnapshot{CPUPercent: 20, MemPercent: 40},
	}
	prev := renderTestPaletted(t, base)

	for _, nextState := range []string{"locked", "sleeping"} {
		nextOpts := base
		nextOpts.HostState = nextState
		cur := renderTestPaletted(t, nextOpts)

		rects := ComputeEInkDirtyRects(prev, cur, "hud", false)
		hdr, ok := hasDirtyRegion(rects, "header")
		if !ok || len(rects) != 1 {
			t.Fatalf("state=%s expected single header dirty rect, got %+v", nextState, rects)
		}
		if hdr.X < 14 || hdr.X+hdr.W > 240-14 {
			t.Fatalf("state=%s header dirty rect %+v escaped [14, %d)", nextState, hdr, 240-14)
		}
		if hdr.Y < 14 || hdr.Y+hdr.H > 64 {
			t.Fatalf("state=%s header dirty rect %+v escaped y [14, 64)", nextState, hdr)
		}
		assertAllChangedPixelsCovered(t, prev, cur, rects)
	}
}
