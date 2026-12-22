package transport

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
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

		// SplitFlapRows update when < 3 agent tiles are shown must cover [386, h-62).
		sfBase := EInkOptions{
			Width: 800, Height: 480, Theme: "eink", Layout: "agent", HostState: "active", Now: fixed,
			Tiles: map[string]domain.AgentTileStatus{
				"a1": {TileID: "a1", AgentName: "Coder", State: "running", Progress: 40},
				"a2": {TileID: "a2", AgentName: "Audit", State: "idle", Progress: 10},
			},
			SplitFlapRows: []string{"ROW 1 ALPHA", "ROW 2 BETA", "ROW 3 GAMMA", "ROW 4 DELTA"},
		}
		sf0 := renderTestPaletted(t, sfBase)
		sfNext := sfBase
		sfNext.SplitFlapRows = []string{"ROW 1 ALPHA", "ROW 2 BETA", "ROW 3 GAMMA", "ROW 4 OMEGA-CHANGED"}
		sf1 := renderTestPaletted(t, sfNext)
		sfRects := ComputeEInkDirtyRects(sf0, sf1, "agent", false)
		if _, ok := hasDirtyRegion(sfRects, "agent-extra"); !ok {
			t.Fatalf("expected agent-extra dirty rect for SplitFlapRows row 4 update, got %+v", sfRects)
		}
		assertAllChangedPixelsCovered(t, sf0, sf1, sfRects)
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

		// SplitFlapRows update when < 3 agent tiles are shown must cover [386, h-62).
		sfBase := EInkOptions{
			Width: 800, Height: 480, Theme: "eink", Layout: "agent", HostState: "active", Now: fixed,
			Tiles: map[string]domain.AgentTileStatus{
				"a1": {TileID: "a1", AgentName: "Coder", State: "running", Progress: 40},
				"a2": {TileID: "a2", AgentName: "Audit", State: "idle", Progress: 10},
			},
			SplitFlapRows: []string{"ROW 1 ALPHA", "ROW 2 BETA", "ROW 3 GAMMA", "ROW 4 DELTA"},
		}
		sf0 := renderTestPaletted(t, sfBase)
		sfNext := sfBase
		sfNext.SplitFlapRows = []string{"ROW 1 ALPHA", "ROW 2 BETA", "ROW 3 GAMMA", "ROW 4 OMEGA-CHANGED"}
		sf1 := renderTestPaletted(t, sfNext)
		sfRects := ComputeEInkDirtyRects(sf0, sf1, "agent", false)
		if _, ok := hasDirtyRegion(sfRects, "agent-extra"); !ok {
			t.Fatalf("expected agent-extra dirty rect for SplitFlapRows row 4 update, got %+v", sfRects)
		}
		assertAllChangedPixelsCovered(t, sf0, sf1, sfRects)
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

func TestRenderEInkParityExpansionFeatures(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, 12, 20, 14, 35, 0, 0, time.UTC)
	glyph := &domain.GlyphAnimation{
		TileID: "g1",
		Name:   "rocket",
		Frames: []domain.GlyphFrame{{
			Pixels: []string{
				".......##.......",
				"......####......",
				".....######.....",
				".....##RR##.....",
				"....###RR###....",
				"....########....",
				"....########....",
				"...##########...",
				"..############..",
				"..###.####.###..",
				".###..####..###.",
				".##...####...##.",
				"......R..R......",
				".....RR..RR.....",
				"......RRRR......",
				".......RR.......",
			},
		}},
	}
	beacon := &domain.BeaconStatus{
		TileID:   "b1",
		State:    "fail",
		Command:  "go test ./...",
		ExitCode: 1,
	}
	budget := &domain.DailyAgentBudget{
		Day:          "2026-12-20",
		TotalTokens:  12400,
		TotalCostUSD: 1.45,
	}

	base := EInkOptions{
		Width:         800,
		Height:        480,
		Theme:         "eink",
		HostState:     "active",
		Now:           fixed,
		InMeeting:     true,
		NextMeeting:   "15:00 DESIGN",
		Tally:         domain.TallyState{OnAir: true, OnCall: true},
		ActiveGlyph:   glyph,
		ActiveBeacon:  beacon,
		SplitFlapRows: []string{"CPU 45% MEM 52%", "CLAUDE RUNNING", "STATUS: IN MEETING", "MAIN +12/-4"},
		DailyBudget:   budget,
		Telemetry: domain.TelemetrySnapshot{
			CPUPercent: 45, MemPercent: 52, GPUPercent: 30, DiskPercent: 40,
			CPUCores: []float64{20, 40, 95, 60, 15, 33, 92, 50},
		},
	}

	var prevKey string
	for _, layout := range []string{"hud", "focus", "agent", "radar"} {
		opts := base
		opts.Layout = layout
		data, etag, _, err := RenderEInkFrameWithMeta(opts)
		if err != nil {
			t.Fatalf("layout %s failed: %v", layout, err)
		}
		if len(data) > 90*1024 {
			t.Fatalf("layout %s PNG size %d > 90KB", layout, len(data))
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("layout %s decode failed: %v", layout, err)
		}
		pal, ok := img.ColorModel().(color.Palette)
		if !ok || len(pal) != 6 {
			t.Fatalf("layout %s expected 6-color palette, got ok=%v len=%d", layout, ok, len(pal))
		}
		k := einkCacheKey(opts)
		if k == prevKey || etag == "" {
			t.Fatalf("expected distinct cache key and non-empty etag for layout %s", layout)
		}
		prevKey = k
	}

	// Cache key must invalidate when new EInkOptions fields change.
	k0 := einkCacheKey(base)
	changed := base
	changed.InMeeting = false
	if einkCacheKey(changed) == k0 {
		t.Fatal("einkCacheKey did not invalidate on InMeeting change")
	}
	changed = base
	changed.NextMeeting = "16:00 SYNC"
	if einkCacheKey(changed) == k0 {
		t.Fatal("einkCacheKey did not invalidate on NextMeeting change")
	}
	changed = base
	changed.Tally.OnAir = false
	if einkCacheKey(changed) == k0 {
		t.Fatal("einkCacheKey did not invalidate on Tally change")
	}
	changed = base
	changed.SplitFlapRows = []string{"ROW1"}
	if einkCacheKey(changed) == k0 {
		t.Fatal("einkCacheKey did not invalidate on SplitFlapRows change")
	}
}

func TestRenderEInkHeaderBadgesFitBothActive(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, 12, 20, 14, 35, 0, 0, time.UTC)
	dateStr := "SUN 20 DEC 2026"

	countAccent := func(img *image.Paletted, x0, x1, y0, y1 int) int {
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if img.ColorIndexAt(x, y) == 5 {
					n++
				}
			}
		}
		return n
	}

	for _, hostState := range []string{"active", "sleeping"} {
		rightLabel := strings.ToUpper(hostState) + "  " + dateStr
		rightX := 800 - 28 - len(rightLabel)*12
		leftMaxX := rightX - 8

		for _, layout := range []string{"hud", "focus", "agent", "radar"} {
			titleEndX := 50 + (len("CYBERDECK // ")+len(layout))*12
			base := EInkOptions{
				Width: 800, Height: 480, Theme: "eink", Layout: layout, HostState: hostState, Now: fixed,
			}
			imgNone := renderTestPaletted(t, base)

			meetOpts := base
			meetOpts.InMeeting = true
			imgMeet := renderTestPaletted(t, meetOpts)

			airOpts := base
			airOpts.Tally.OnAir = true
			imgAir := renderTestPaletted(t, airOpts)

			bothOpts := base
			bothOpts.InMeeting = true
			bothOpts.Tally.OnAir = true
			imgBoth := renderTestPaletted(t, bothOpts)

			noneAcc := countAccent(imgNone, titleEndX, leftMaxX, 14, 64)
			meetAcc := countAccent(imgMeet, titleEndX, leftMaxX, 14, 64)
			airAcc := countAccent(imgAir, titleEndX, leftMaxX, 14, 64)
			bothAcc := countAccent(imgBoth, titleEndX, leftMaxX, 14, 64)

			if meetAcc <= noneAcc || airAcc <= noneAcc {
				t.Fatalf("layout=%s state=%s expected individual badge pixels > none (none=%d meet=%d air=%d)",
					layout, hostState, noneAcc, meetAcc, airAcc)
			}
			// Verify both badges rendered as distinct non-empty accent clusters separated by a >= 8px gap.
			gapFound := false
			firstClusterAcc := 0
			secondClusterAcc := 0
			inGap := false
			gapRun := 0
			seenFirst := false
			for x := titleEndX; x < leftMaxX; x++ {
				colAcc := countAccent(imgBoth, x, x+1, 14, 64)
				if colAcc > 0 {
					if !seenFirst {
						seenFirst = true
					}
					if inGap && gapRun >= 8 {
						gapFound = true
					}
					inGap = false
					gapRun = 0
					if gapFound {
						secondClusterAcc += colAcc
					} else {
						firstClusterAcc += colAcc
					}
				} else if seenFirst && !gapFound {
					inGap = true
					gapRun++
				}
			}
			if !gapFound || firstClusterAcc == 0 || secondClusterAcc == 0 {
				t.Fatalf("layout=%s state=%s expected both [IN MEETING] and ON AIR clusters (first=%d second=%d gap=%v total=%d)",
					layout, hostState, firstClusterAcc, secondClusterAcc, gapFound, bothAcc)
			}

			for y := 14; y < 64; y++ {
				for x := leftMaxX; x < 800-14; x++ {
					if imgBoth.ColorIndexAt(x, y) != imgNone.ColorIndexAt(x, y) {
						t.Fatalf("layout=%s state=%s header badge overflowed leftMaxX=%d at (%d,%d)", layout, hostState, leftMaxX, x, y)
					}
				}
			}
		}
	}
}

func TestRenderEInkQuadAllSizesAndDirtyRects(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, 12, 20, 7, 30, 0, 0, time.UTC)
	base := EInkOptions{
		Width:     800,
		Height:    480,
		Theme:     "eink",
		Layout:    "quad",
		HostState: "active",
		Now:       fixed,
		Telemetry: domain.TelemetrySnapshot{
			CPUPercent: 42, CPUTempC: 61, MemPercent: 68, DiskPercent: 54,
			NetRxBps: 150000, NetTxBps: 32000, UptimeSec: 9420, Load1: 1.24,
		},
		Tiles: map[string]domain.AgentTileStatus{
			"a1": {TileID: "a1", AgentName: "Coder", State: "running", Progress: 60, CurrentTool: "go test"},
			"a2": {TileID: "a2", AgentName: "Audit", State: "idle", Progress: 10},
		},
		Approvals: []domain.ApprovalPrompt{{ID: "ap1", Title: "Merge?", Status: "pending"}},
		Services: []EInkServiceStatus{
			{Name: "DNS", Up: true, LatencyMs: 2},
			{Name: "API", Up: false, LatencyMs: 420},
		},
		SplitFlapRows: []string{"DEPLOY READY", "MAIN +4/-1"},
		ActiveBeacon:  &domain.BeaconStatus{TileID: "b1", State: "running", Command: "verify.sh"},
		NextMeeting:   "09:00 STANDUP",
		Tally:         domain.TallyState{OnAir: true},
		MediaTitle:    "Aphex Twin - Xtal",
		DailyBudget:   &domain.DailyAgentBudget{TotalTokens: 45200, TotalCostUSD: 2.15},
	}

	for _, sz := range [][2]int{{400, 300}, {800, 480}, {1024, 758}, {1600, 1200}} {
		opts := base
		opts.Width, opts.Height = sz[0], sz[1]
		data, etag, shortHash, err := RenderEInkFrameWithMeta(opts)
		if err != nil {
			t.Fatalf("quad %dx%d render failed: %v", sz[0], sz[1], err)
		}
		if len(data) > 90*1024 {
			t.Fatalf("quad %dx%d PNG size %d > 90KB", sz[0], sz[1], len(data))
		}
		if etag == "" || len(shortHash) != 8 {
			t.Fatalf("quad %dx%d invalid meta etag=%q hash=%q", sz[0], sz[1], etag, shortHash)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("quad %dx%d decode failed: %v", sz[0], sz[1], err)
		}
		if img.Bounds().Dx() != sz[0] || img.Bounds().Dy() != sz[1] {
			t.Fatalf("quad %dx%d got bounds %v", sz[0], sz[1], img.Bounds())
		}
		if pal, ok := img.ColorModel().(color.Palette); !ok || len(pal) > 16 {
			t.Fatalf("quad %dx%d expected <=16 color palette, ok=%v len=%d", sz[0], sz[1], ok, len(pal))
		}
	}

	for _, sz := range [][2]int{{400, 300}, {800, 480}} {
		opts := base
		opts.Width, opts.Height = sz[0], sz[1]
		img0 := renderTestPaletted(t, opts)

		// Q1 minute change -> q1 only.
		q1Opts := opts
		q1Opts.Now = fixed.Add(1 * time.Minute)
		imgQ1 := renderTestPaletted(t, q1Opts)
		rects := ComputeEInkDirtyRects(img0, imgQ1, "quad", false)
		if _, ok := hasDirtyRegion(rects, "q1"); !ok || len(rects) != 1 {
			t.Fatalf("quad %dx%d expected only q1 dirty rect, got %+v", sz[0], sz[1], rects)
		}
		assertAllChangedPixelsCovered(t, img0, imgQ1, rects)

		// Q2 telemetry change -> q2 only.
		q2Opts := opts
		q2Opts.Telemetry.CPUPercent = 95
		q2Opts.Telemetry.CPUTempC = 86
		q2Opts.Telemetry.NetRxBps = 2 * 1024 * 1024
		imgQ2 := renderTestPaletted(t, q2Opts)
		rects = ComputeEInkDirtyRects(img0, imgQ2, "quad", false)
		if _, ok := hasDirtyRegion(rects, "q2"); !ok || len(rects) != 1 {
			t.Fatalf("quad %dx%d expected only q2 dirty rect, got %+v", sz[0], sz[1], rects)
		}
		assertAllChangedPixelsCovered(t, img0, imgQ2, rects)

		// Q3 agent/approval change -> q3 only.
		q3Opts := opts
		q3Opts.Tiles = map[string]domain.AgentTileStatus{
			"a1": {TileID: "a1", AgentName: "Coder", State: "error", Progress: 80, CurrentTool: "go vet"},
		}
		q3Opts.Approvals = nil
		imgQ3 := renderTestPaletted(t, q3Opts)
		rects = ComputeEInkDirtyRects(img0, imgQ3, "quad", false)
		if _, ok := hasDirtyRegion(rects, "q3"); !ok || len(rects) != 1 {
			t.Fatalf("quad %dx%d expected only q3 dirty rect, got %+v", sz[0], sz[1], rects)
		}
		assertAllChangedPixelsCovered(t, img0, imgQ3, rects)

		// Q4 service/beacon/calendar change -> q4 only.
		q4Opts := opts
		q4Opts.Services = []EInkServiceStatus{{Name: "DNS", Up: true, LatencyMs: 9}, {Name: "API", Up: true, LatencyMs: 14}}
		q4Opts.NextMeeting = "10:30 SYNC"
		q4Opts.ActiveBeacon = &domain.BeaconStatus{TileID: "b1", State: "fail", Command: "smoke.sh"}
		imgQ4 := renderTestPaletted(t, q4Opts)
		rects = ComputeEInkDirtyRects(img0, imgQ4, "quad", false)
		if _, ok := hasDirtyRegion(rects, "q4"); !ok || len(rects) != 1 {
			t.Fatalf("quad %dx%d expected only q4 dirty rect, got %+v", sz[0], sz[1], rects)
		}
		assertAllChangedPixelsCovered(t, img0, imgQ4, rects)
	}
}

func TestRenderEInkBWAnd6ColorThemes(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, 12, 20, 14, 35, 0, 0, time.UTC)
	for _, layout := range []string{"hud", "focus", "agent", "radar", "quad"} {
		bwOpts := EInkOptions{
			Width: 800, Height: 480, Theme: "bw", Layout: layout, HostState: "active", Now: fixed,
			Telemetry: domain.TelemetrySnapshot{CPUPercent: 55, MemPercent: 60, DiskPercent: 40},
			AgentTile: domain.AgentTileStatus{AgentName: "Coder", State: "running", Progress: 50},
			Services:  []EInkServiceStatus{{Name: "DNS", Up: true, LatencyMs: 3}},
		}
		bwBytes, err := RenderEInkPNG(bwOpts)
		if err != nil {
			t.Fatalf("bw layout %s render failed: %v", layout, err)
		}
		if len(bwBytes) > 90*1024 {
			t.Fatalf("bw layout %s size %d > 90KB", layout, len(bwBytes))
		}
		img, err := png.Decode(bytes.NewReader(bwBytes))
		if err != nil {
			t.Fatalf("bw layout %s decode failed: %v", layout, err)
		}
		pal, ok := img.ColorModel().(color.Palette)
		if !ok || len(pal) != 2 {
			t.Fatalf("bw layout %s expected strict 2-color palette, ok=%v len=%d", layout, ok, len(pal))
		}
	}

	einkBytes, err := RenderEInkPNG(EInkOptions{Width: 800, Height: 480, Theme: "eink", Layout: "quad", Now: fixed})
	if err != nil {
		t.Fatalf("eink render: %v", err)
	}
	sixBytes, err := RenderEInkPNG(EInkOptions{Width: 800, Height: 480, Theme: "6color", Layout: "quad", Now: fixed})
	if err != nil {
		t.Fatalf("6color render: %v", err)
	}
	if !bytes.Equal(einkBytes, sixBytes) {
		t.Fatal("expected 6color theme to map identically to eink 6-color palette")
	}
}

func TestResolveEInkPlaylistLayout(t *testing.T) {
	t.Parallel()
	mkTime := func(hour, min int) time.Time {
		return time.Date(2026, 12, 20, hour, min, 0, 0, time.UTC)
	}

	cases := []struct {
		name       string
		now        time.Time
		opts       EInkOptions
		wantLayout string
		wantSlot   string
	}{
		{
			name:       "pending_approval_overrides_morning_and_meeting",
			now:        mkTime(7, 0),
			opts:       EInkOptions{InMeeting: true, Approvals: []domain.ApprovalPrompt{{ID: "ap1", Status: "pending"}}},
			wantLayout: "agent", wantSlot: "urgent",
		},
		{
			name:       "empty_status_approval_is_pending",
			now:        mkTime(14, 0),
			opts:       EInkOptions{Approvals: []domain.ApprovalPrompt{{ID: "ap1"}}},
			wantLayout: "agent", wantSlot: "urgent",
		},
		{
			name:       "resolved_approval_not_urgent",
			now:        mkTime(7, 0),
			opts:       EInkOptions{Approvals: []domain.ApprovalPrompt{{ID: "ap1", Status: "approved"}}},
			wantLayout: "quad", wantSlot: "morning",
		},
		{
			name:       "critical_agent_tile_blocked",
			now:        mkTime(13, 0),
			opts:       EInkOptions{AgentTile: domain.AgentTileStatus{State: "blocked"}},
			wantLayout: "agent", wantSlot: "urgent",
		},
		{
			name:       "critical_fleet_tile_error",
			now:        mkTime(20, 0),
			opts:       EInkOptions{Tiles: map[string]domain.AgentTileStatus{"a1": {State: "running"}, "a2": {State: "error"}}},
			wantLayout: "agent", wantSlot: "urgent",
		},
		{
			name:       "in_meeting_override",
			now:        mkTime(13, 30),
			opts:       EInkOptions{InMeeting: true},
			wantLayout: "focus", wantSlot: "meeting",
		},
		{name: "morning_05", now: mkTime(5, 0), wantLayout: "quad", wantSlot: "morning"},
		{name: "morning_09", now: mkTime(9, 59), wantLayout: "quad", wantSlot: "morning"},
		{name: "workday_10", now: mkTime(10, 0), wantLayout: "hud", wantSlot: "workday"},
		{name: "workday_17", now: mkTime(17, 59), wantLayout: "hud", wantSlot: "workday"},
		{name: "evening_18", now: mkTime(18, 0), wantLayout: "radar", wantSlot: "evening"},
		{name: "evening_21", now: mkTime(21, 59), wantLayout: "radar", wantSlot: "evening"},
		{name: "night_22", now: mkTime(22, 0), wantLayout: "focus", wantSlot: "night"},
		{name: "night_04", now: mkTime(4, 59), wantLayout: "focus", wantSlot: "night"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotLayout, gotSlot := ResolveEInkPlaylistLayout(tc.now, tc.opts)
			if gotLayout != tc.wantLayout || gotSlot != tc.wantSlot {
				t.Fatalf("got (%q, %q), want (%q, %q)", gotLayout, gotSlot, tc.wantLayout, tc.wantSlot)
			}
		})
	}

	if NormalizeEInkLayout("quad") != "quad" {
		t.Fatal("expected quad layout preserved")
	}
	if NormalizeEInkLayout("playlist") != "playlist" || NormalizeEInkLayout("auto") != "playlist" {
		t.Fatal("expected playlist and auto layouts to normalize to playlist")
	}

	// Render with layout=playlist / auto must match resolved layout render.
	morn := mkTime(7, 30)
	pBytes, pETag, _, err := RenderEInkFrameWithMeta(EInkOptions{Width: 800, Height: 480, Theme: "eink", Layout: "playlist", Now: morn})
	if err != nil {
		t.Fatalf("playlist render: %v", err)
	}
	aBytes, aETag, _, err := RenderEInkFrameWithMeta(EInkOptions{Width: 800, Height: 480, Theme: "eink", Layout: "auto", Now: morn})
	if err != nil {
		t.Fatalf("auto render: %v", err)
	}
	qBytes, qETag, _, err := RenderEInkFrameWithMeta(EInkOptions{Width: 800, Height: 480, Theme: "eink", Layout: "quad", Now: morn})
	if err != nil {
		t.Fatalf("quad render: %v", err)
	}
	if !bytes.Equal(pBytes, qBytes) || !bytes.Equal(aBytes, qBytes) || pETag != qETag || aETag != qETag {
		t.Fatal("expected playlist/auto morning frame to match quad frame byte-for-byte")
	}

	kMorn := einkCacheKey(EInkOptions{Width: 800, Height: 480, Theme: "eink", Layout: "playlist", Now: mkTime(7, 30)})
	kWork := einkCacheKey(EInkOptions{Width: 800, Height: 480, Theme: "eink", Layout: "playlist", Now: mkTime(13, 30)})
	kMeet := einkCacheKey(EInkOptions{Width: 800, Height: 480, Theme: "eink", Layout: "playlist", Now: mkTime(13, 30), InMeeting: true})
	if kMorn == kWork || kWork == kMeet {
		t.Fatal("expected distinct einkCacheKey across playlist slots")
	}
}

func TestRenderEInkBWHeaderContrastAndQuadBottomMargin(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, 12, 20, 14, 35, 0, 0, time.UTC)
	img := renderTestPaletted(t, EInkOptions{
		Width:     800,
		Height:    480,
		Theme:     "bw",
		Layout:    "hud",
		HostState: "locked",
		Now:       fixed,
		InMeeting: true,
		Tally:     domain.TallyState{OnAir: true},
	})

	// In bw theme, bgIdx=0 (paper) and fgIdx=1 (ink). Header bar is filled with fgIdx=1,
	// so status dot, header badges ([IN MEETING], ON AIR), and LOCKED right-label must render in bgIdx=0.
	const bgIdx uint8 = 0
	countBG := func(x0, x1, y0, y1 int) int {
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if img.ColorIndexAt(x, y) == bgIdx {
					n++
				}
			}
		}
		return n
	}

	titleEndX := 50 + len("CYBERDECK // HUD")*12
	rightLabel := "LOCKED  " + strings.ToUpper(fixed.Format("Mon 02 Jan 2006"))
	rightX := 800 - 28 - len(rightLabel)*12
	leftMaxX := rightX - 8

	badgeBG := countBG(titleEndX, leftMaxX, 14, 64)
	if badgeBG == 0 {
		t.Fatalf("expected non-zero bgIdx pixels in bw header badge region [%d,%d), got 0", titleEndX, leftMaxX)
	}
	rightBG := countBG(rightX, 800-14, 14, 64)
	if rightBG == 0 {
		t.Fatalf("expected non-zero bgIdx pixels in bw header right-label region [%d,%d), got 0", rightX, 800-14)
	}

	// Verify 400x300 quad Q3/Q4 bottom bounds clear the bottom corner registration dots at (24, h-24) and (w-24, h-24).
	_, _, q3, q4 := quadBoxes(400, 300)
	if q3.Max.Y > 300-27 || q4.Max.Y > 300-27 {
		t.Fatalf("expected 400x300 quad bottom Max.Y <= %d to clear registration dots at y=%d, got q3=%v q4=%v", 300-27, 300-24, q3, q4)
	}
}
