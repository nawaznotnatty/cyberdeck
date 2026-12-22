package transport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

func TestEInkServiceCachesAcrossDisplayAndPNG(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	hostState := "active"
	var renders atomic.Int32

	svc := NewEInkService(
		func(r *http.Request) EInkOptions {
			w, h, theme, layout := ParseEInkQuery(r)
			return EInkOptions{
				Width:     w,
				Height:    h,
				Theme:     theme,
				Layout:    layout,
				HostState: hostState,
				Now:       fixedNow,
			}
		},
		func(opts EInkOptions) ([]byte, string, string, error) {
			renders.Add(1)
			return RenderEInkFrameWithMeta(opts)
		},
		nil,
	)

	// /api/v1/display followed by /api/v1/render/frame.png must only render once.
	recDisp := httptest.NewRecorder()
	svc.ServeDisplayJSON(recDisp, httptest.NewRequest("GET", "/api/v1/display?layout=hud", nil))
	if recDisp.Code != http.StatusOK {
		t.Fatalf("display status=%d", recDisp.Code)
	}
	var disp struct {
		ETag        string `json:"etag"`
		FullRefresh bool   `json:"full_refresh"`
	}
	if err := json.Unmarshal(recDisp.Body.Bytes(), &disp); err != nil {
		t.Fatalf("decode display: %v", err)
	}
	if disp.ETag == "" {
		t.Fatal("expected non-empty etag")
	}

	recPNG := httptest.NewRecorder()
	svc.ServePNG(recPNG, httptest.NewRequest("GET", "/api/v1/render/frame.png?layout=hud", nil))
	if recPNG.Code != http.StatusOK || renders.Load() != 1 {
		t.Fatalf("expected cached single render, status=%d renders=%d", recPNG.Code, renders.Load())
	}

	// Matching If-None-Match returns 304 without re-rendering.
	req304 := httptest.NewRequest("GET", "/api/v1/render/frame.png?layout=hud", nil)
	req304.Header.Set("If-None-Match", disp.ETag)
	rec304 := httptest.NewRecorder()
	svc.ServePNG(rec304, req304)
	if rec304.Code != http.StatusNotModified || renders.Load() != 1 {
		t.Fatalf("expected 304 with renders=1, got code=%d renders=%d", rec304.Code, renders.Load())
	}

	// Host state change invalidates cache and triggers full_refresh=true.
	hostState = "locked"
	recLocked := httptest.NewRecorder()
	svc.ServeDisplayJSON(recLocked, httptest.NewRequest("GET", "/api/v1/display?layout=hud", nil))
	if err := json.Unmarshal(recLocked.Body.Bytes(), &disp); err != nil {
		t.Fatalf("decode locked display: %v", err)
	}
	if !disp.FullRefresh || renders.Load() != 2 {
		t.Fatalf("expected full_refresh=true renders=2, got full=%v renders=%d", disp.FullRefresh, renders.Load())
	}
}

func TestEInkServiceDirtyRectsAndOTA(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	cpu := 22.0
	var renders atomic.Int32

	svc := NewEInkService(
		func(r *http.Request) EInkOptions {
			w, h, theme, layout := ParseEInkQuery(r)
			return EInkOptions{
				Width:     w,
				Height:    h,
				Theme:     theme,
				Layout:    layout,
				HostState: "active",
				Now:       fixedNow,
				Telemetry: domain.TelemetrySnapshot{CPUPercent: cpu, MemPercent: 45},
			}
		},
		func(opts EInkOptions) ([]byte, string, string, error) {
			renders.Add(1)
			return RenderEInkFrameWithMeta(opts)
		},
		nil,
	)

	// 1. First poll -> full dirty rect.
	rec1 := httptest.NewRecorder()
	svc.ServeDisplayJSON(rec1, httptest.NewRequest("GET", "/api/v1/display?layout=hud", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("first poll status=%d", rec1.Code)
	}
	var resp1 DisplayResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("unmarshal resp1: %v", err)
	}
	if len(resp1.DirtyRects) != 1 || resp1.DirtyRects[0].Region != "full" {
		t.Fatalf("expected full dirty rect on first poll, got %+v", resp1.DirtyRects)
	}

	// 2. Second unchanged poll -> dirty_rects: [] (not null), zero extra render.
	rec2 := httptest.NewRecorder()
	svc.ServeDisplayJSON(rec2, httptest.NewRequest("GET", "/api/v1/display?layout=hud", nil))
	if rec2.Code != http.StatusOK || renders.Load() != 1 {
		t.Fatalf("expected cached unchanged poll with renders=1, got code=%d renders=%d", rec2.Code, renders.Load())
	}
	if !strings.Contains(rec2.Body.String(), `"dirty_rects":[]`) {
		t.Fatalf("expected explicit empty array dirty_rects:[], got %s", rec2.Body.String())
	}

	// 3. Telemetry change -> single render, tight telemetry dirty rect, PNG cached <= 90KB.
	cpu = 91.0
	rec3 := httptest.NewRecorder()
	svc.ServeDisplayJSON(rec3, httptest.NewRequest("GET", "/api/v1/display?layout=hud", nil))
	var resp3 DisplayResponse
	if err := json.Unmarshal(rec3.Body.Bytes(), &resp3); err != nil {
		t.Fatalf("unmarshal resp3: %v", err)
	}
	if renders.Load() != 2 {
		t.Fatalf("expected renders=2, got %d", renders.Load())
	}
	if len(resp3.DirtyRects) != 1 || resp3.DirtyRects[0].Region != "telemetry" {
		t.Fatalf("expected telemetry dirty rect, got %+v", resp3.DirtyRects)
	}
	if resp3.DirtyRects[0].W <= 0 || resp3.DirtyRects[0].H <= 0 || resp3.DirtyRects[0].W >= 800 {
		t.Fatalf("expected tight telemetry bounding box, got %+v", resp3.DirtyRects[0])
	}

	recPNG := httptest.NewRecorder()
	svc.ServePNG(recPNG, httptest.NewRequest("GET", "/api/v1/render/frame.png?layout=hud", nil))
	if recPNG.Code != http.StatusOK || renders.Load() != 2 {
		t.Fatalf("expected cached PNG after display poll, status=%d renders=%d", recPNG.Code, renders.Load())
	}
	if recPNG.Header().Get("ETag") != resp3.ETag {
		t.Fatalf("PNG ETag %q != Display ETag %q", recPNG.Header().Get("ETag"), resp3.ETag)
	}
	if recPNG.Header().Get("X-Content-Type-Options") != "nosniff" || recPNG.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected PNG security headers: %v", recPNG.Header())
	}
	if recPNG.Body.Len() > 90*1024 {
		t.Fatalf("PNG exceeded 90KB: %d", recPNG.Body.Len())
	}
	img, err := png.Decode(bytes.NewReader(recPNG.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode PNG: %v", err)
	}
	if pal, ok := img.ColorModel().(color.Palette); !ok || len(pal) > 16 {
		t.Fatalf("expected <=16 color paletted PNG, ok=%v len=%d", ok, len(pal))
	}

	// 4. Attach FirmwareStore and verify OTA metadata + client version skip.
	fw, err := NewFirmwareStore(t.TempDir(), nil)
	if err != nil {
		t.Fatalf("NewFirmwareStore: %v", err)
	}
	rel, err := fw.SaveUpload("trmnl-og.bin", "1.4.0", "", true, true, []byte("firmware-image-bytes"))
	if err != nil {
		t.Fatalf("SaveUpload: %v", err)
	}
	svc.SetFirmwareStore(fw)

	recOTA := httptest.NewRecorder()
	svc.ServeDisplayJSON(recOTA, httptest.NewRequest("GET", "/api/v1/display?layout=hud", nil))
	var respOTA DisplayResponse
	if err := json.Unmarshal(recOTA.Body.Bytes(), &respOTA); err != nil {
		t.Fatalf("unmarshal respOTA: %v", err)
	}
	if !respOTA.UpdateFirmware || !respOTA.ResetFirmware {
		t.Fatalf("expected update_firmware=true reset_firmware=true, got %+v", respOTA)
	}
	if respOTA.FirmwareURL != "/api/v1/display/firmware/trmnl-og.bin" ||
		respOTA.FirmwareVersion != "1.4.0" ||
		respOTA.FirmwareSHA256 != rel.SHA256 ||
		respOTA.FirmwareSize != rel.Size {
		t.Fatalf("unexpected OTA fields: %+v", respOTA)
	}

	// Query param fw_version matching release suppresses update_firmware.
	recMatchQuery := httptest.NewRecorder()
	svc.ServeDisplayJSON(recMatchQuery, httptest.NewRequest("GET", "/api/v1/display?layout=hud&fw_version=1.4.0", nil))
	var respMatchQuery DisplayResponse
	if err := json.Unmarshal(recMatchQuery.Body.Bytes(), &respMatchQuery); err != nil {
		t.Fatalf("unmarshal respMatchQuery: %v", err)
	}
	if respMatchQuery.UpdateFirmware || respMatchQuery.FirmwareURL != "" {
		t.Fatalf("expected update_firmware=false when fw_version matches, got %+v", respMatchQuery)
	}

	// Header X-TRMNL-Version matching release suppresses update_firmware; older version keeps it true.
	reqHeaderMatch := httptest.NewRequest("GET", "/api/v1/display?layout=hud", nil)
	reqHeaderMatch.Header.Set("X-TRMNL-Version", "1.4.0")
	recHeaderMatch := httptest.NewRecorder()
	svc.ServeDisplayJSON(recHeaderMatch, reqHeaderMatch)
	var respHeaderMatch DisplayResponse
	if err := json.Unmarshal(recHeaderMatch.Body.Bytes(), &respHeaderMatch); err != nil {
		t.Fatalf("unmarshal respHeaderMatch: %v", err)
	}
	if respHeaderMatch.UpdateFirmware {
		t.Fatalf("expected update_firmware=false for matching X-TRMNL-Version, got %+v", respHeaderMatch)
	}

	reqHeaderOld := httptest.NewRequest("GET", "/api/v1/display?layout=hud", nil)
	reqHeaderOld.Header.Set("X-TRMNL-Version", "1.3.9")
	recHeaderOld := httptest.NewRecorder()
	svc.ServeDisplayJSON(recHeaderOld, reqHeaderOld)
	var respHeaderOld DisplayResponse
	if err := json.Unmarshal(recHeaderOld.Body.Bytes(), &respHeaderOld); err != nil {
		t.Fatalf("unmarshal respHeaderOld: %v", err)
	}
	if !respHeaderOld.UpdateFirmware {
		t.Fatalf("expected update_firmware=true for older X-TRMNL-Version, got %+v", respHeaderOld)
	}
}

func TestEInkServiceFrameCacheCapAt8(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	svc := NewEInkService(
		func(r *http.Request) EInkOptions {
			w, h, theme, layout := ParseEInkQuery(r)
			return EInkOptions{
				Width:     w,
				Height:    h,
				Theme:     theme,
				Layout:    layout,
				HostState: "active",
				Now:       fixedNow,
			}
		},
		nil,
		nil,
	)

	// Poll 10 distinct (w, h, theme, layout) keys.
	for i := 0; i < 10; i++ {
		w := 400 + i*20
		req := httptest.NewRequest("GET", fmt.Sprintf("/api/v1/display?w=%d&h=300&layout=hud", w), nil)
		rec := httptest.NewRecorder()
		svc.ServeDisplayJSON(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("poll %d status=%d", i, rec.Code)
		}
	}

	svc.mu.Lock()
	count := len(svc.lastFrames)
	svc.mu.Unlock()
	if count != maxTrackedEInkFrames {
		t.Fatalf("expected lastFrames capped at %d, got %d", maxTrackedEInkFrames, count)
	}

	// Evicted oldest key (w=400) should re-emit "full" on next poll.
	recEvicted := httptest.NewRecorder()
	svc.ServeDisplayJSON(recEvicted, httptest.NewRequest("GET", "/api/v1/display?w=400&h=300&layout=hud", nil))
	var resp DisplayResponse
	if err := json.Unmarshal(recEvicted.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal evicted: %v", err)
	}
	if len(resp.DirtyRects) != 1 || resp.DirtyRects[0].Region != "full" {
		t.Fatalf("expected full dirty rect for evicted key, got %+v", resp.DirtyRects)
	}
}

func TestEInkServiceAlternatingLayoutsNoSpuriousFullRefresh(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	svc := NewEInkService(
		func(r *http.Request) EInkOptions {
			w, h, theme, layout := ParseEInkQuery(r)
			return EInkOptions{
				Width:     w,
				Height:    h,
				Theme:     theme,
				Layout:    layout,
				HostState: "active",
				Now:       fixedNow,
				Telemetry: domain.TelemetrySnapshot{CPUPercent: 33, MemPercent: 52},
			}
		},
		nil,
		nil,
	)

	// Warm layout=focus and layout=radar.
	for _, layout := range []string{"focus", "radar"} {
		rec := httptest.NewRecorder()
		svc.ServeDisplayJSON(rec, httptest.NewRequest("GET", "/api/v1/display?layout="+layout, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("warm %s status=%d", layout, rec.Code)
		}
		var resp DisplayResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal warm %s: %v", layout, err)
		}
		if resp.FullRefresh {
			t.Fatalf("warm %s should not set full_refresh=true", layout)
		}
		if len(resp.DirtyRects) != 1 || resp.DirtyRects[0].Region != "full" {
			t.Fatalf("warm %s expected initial full dirty rect, got %+v", layout, resp.DirtyRects)
		}
	}

	// Alternate unchanged polls across both layouts 20 times (>= 16).
	layouts := []string{"focus", "radar"}
	for i := 0; i < 20; i++ {
		layout := layouts[i%len(layouts)]
		rec := httptest.NewRecorder()
		svc.ServeDisplayJSON(rec, httptest.NewRequest("GET", "/api/v1/display?layout="+layout, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("poll %d (%s) status=%d", i, layout, rec.Code)
		}
		var resp DisplayResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal poll %d (%s): %v", i, layout, err)
		}
		if resp.FullRefresh {
			t.Fatalf("poll %d (%s) unexpected full_refresh=true on unchanged frame", i, layout)
		}
		if len(resp.DirtyRects) != 0 || !strings.Contains(rec.Body.String(), `"dirty_rects":[]`) {
			t.Fatalf("poll %d (%s) expected dirty_rects=[], got body=%s", i, layout, rec.Body.String())
		}
	}
}

func TestParseEInkPlaylistTimeAndQuery(t *testing.T) {
	t.Parallel()
	fallback := time.Date(2026, 12, 20, 14, 15, 0, 0, time.UTC)

	if got := ParseEInkPlaylistTime(nil, fallback); !got.Equal(fallback) {
		t.Fatalf("nil req: got %v want %v", got, fallback)
	}
	if got := ParseEInkPlaylistTime(httptest.NewRequest("GET", "/api/v1/display", nil), fallback); !got.Equal(fallback) {
		t.Fatalf("no params: got %v want %v", got, fallback)
	}
	if got := ParseEInkPlaylistTime(httptest.NewRequest("GET", "/api/v1/display?at=07:30", nil), fallback); got.Hour() != 7 || got.Minute() != 30 {
		t.Fatalf("at=07:30: got %v", got)
	}
	if got := ParseEInkPlaylistTime(httptest.NewRequest("GET", "/api/v1/display?at=7:05", nil), fallback); got.Hour() != 7 || got.Minute() != 5 {
		t.Fatalf("at=7:05: got %v", got)
	}
	if got := ParseEInkPlaylistTime(httptest.NewRequest("GET", "/api/v1/display?hour=19", nil), fallback); got.Hour() != 19 || got.Minute() != 0 {
		t.Fatalf("hour=19: got %v", got)
	}
	if got := ParseEInkPlaylistTime(httptest.NewRequest("GET", "/api/v1/display?at=25:99", nil), fallback); !got.Equal(fallback) {
		t.Fatalf("invalid at: got %v want %v", got, fallback)
	}
	if got := ParseEInkPlaylistTime(httptest.NewRequest("GET", "/api/v1/display?hour=24", nil), fallback); !got.Equal(fallback) {
		t.Fatalf("invalid hour: got %v want %v", got, fallback)
	}

	w, h, theme, layout := ParseEInkQuery(httptest.NewRequest("GET", "/api/v1/display?w=400&h=300&theme=bw&layout=quad", nil))
	if w != 400 || h != 300 || theme != "bw" || layout != "quad" {
		t.Fatalf("ParseEInkQuery bw/quad got (%d, %d, %q, %q)", w, h, theme, layout)
	}
	_, _, theme6, layoutAuto := ParseEInkQuery(httptest.NewRequest("GET", "/api/v1/display?theme=6color&layout=auto", nil))
	if theme6 != "eink" || layoutAuto != "playlist" {
		t.Fatalf("ParseEInkQuery 6color/auto got (%q, %q)", theme6, layoutAuto)
	}
}

func TestEInkServicePlaylistQuadAndCacheConsistency(t *testing.T) {
	t.Parallel()
	var renders atomic.Int32
	svc := NewEInkService(
		func(r *http.Request) EInkOptions {
			w, h, theme, layout := ParseEInkQuery(r)
			// Simulate cmd/cyberdeck/main.go passing time.Now() even when ?at= or ?hour= is set.
			return EInkOptions{
				Width:     w,
				Height:    h,
				Theme:     theme,
				Layout:    layout,
				HostState: "active",
				Now:       time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
				Telemetry: domain.TelemetrySnapshot{CPUPercent: 44, MemPercent: 58, DiskPercent: 31},
				Services:  []EInkServiceStatus{{Name: "API", Up: true, LatencyMs: 5}},
			}
		},
		func(opts EInkOptions) ([]byte, string, string, error) {
			renders.Add(1)
			return RenderEInkFrameWithMeta(opts)
		},
		nil,
	)

	slots := []struct {
		query      string
		wantLayout string
		wantSlot   string
		wantParam  string
	}{
		{"layout=playlist&at=07:00", "quad", "morning", "at=07%3A00"},
		{"layout=auto&hour=13", "hud", "workday", "hour=13"},
		{"layout=playlist&at=19:30", "radar", "evening", "at=19%3A30"},
		{"layout=playlist&hour=23", "focus", "night", "hour=23"},
	}

	for _, s := range slots {
		before := renders.Load()
		recDisp := httptest.NewRecorder()
		svc.ServeDisplayJSON(recDisp, httptest.NewRequest("GET", "/api/v1/display?"+s.query, nil))
		if recDisp.Code != http.StatusOK {
			t.Fatalf("%s display status=%d", s.query, recDisp.Code)
		}
		var disp DisplayResponse
		if err := json.Unmarshal(recDisp.Body.Bytes(), &disp); err != nil {
			t.Fatalf("%s decode: %v", s.query, err)
		}
		if disp.ResolvedLayout != s.wantLayout || disp.PlaylistSlot != s.wantSlot {
			t.Fatalf("%s got resolved=(%q, %q), want (%q, %q)", s.query, disp.ResolvedLayout, disp.PlaylistSlot, s.wantLayout, s.wantSlot)
		}
		if !strings.Contains(disp.ImageURL, "layout="+s.wantLayout) || !strings.Contains(disp.ImageURL, s.wantParam) {
			t.Fatalf("%s unexpected image_url=%q", s.query, disp.ImageURL)
		}
		if renders.Load() != before+1 {
			t.Fatalf("%s expected 1 render on display, got %d", s.query, renders.Load()-before)
		}

		// Following ImageURL must reuse the cached PNG (zero re-render) and match ETag.
		recPNG := httptest.NewRecorder()
		svc.ServePNG(recPNG, httptest.NewRequest("GET", disp.ImageURL, nil))
		if recPNG.Code != http.StatusOK {
			t.Fatalf("%s image_url status=%d", s.query, recPNG.Code)
		}
		if renders.Load() != before+1 {
			t.Fatalf("%s expected cached hit on image_url, renders=%d want=%d", s.query, renders.Load(), before+1)
		}
		if recPNG.Header().Get("ETag") != disp.ETag {
			t.Fatalf("%s PNG ETag %q != Display ETag %q", s.query, recPNG.Header().Get("ETag"), disp.ETag)
		}
		if recPNG.Body.Len() > 90*1024 {
			t.Fatalf("%s PNG size %d > 90KB", s.query, recPNG.Body.Len())
		}
	}

	// Verify explicit layout=quad&theme=bw end-to-end.
	recBW := httptest.NewRecorder()
	svc.ServeDisplayJSON(recBW, httptest.NewRequest("GET", "/api/v1/display?w=400&h=300&theme=bw&layout=quad", nil))
	if recBW.Code != http.StatusOK {
		t.Fatalf("bw quad status=%d", recBW.Code)
	}
	var dispBW DisplayResponse
	if err := json.Unmarshal(recBW.Body.Bytes(), &dispBW); err != nil {
		t.Fatalf("bw quad decode: %v", err)
	}
	if dispBW.ResolvedLayout != "quad" || dispBW.PlaylistSlot != "" {
		t.Fatalf("bw quad unexpected resolved/slot: %+v", dispBW)
	}
	recBWPNG := httptest.NewRecorder()
	svc.ServePNG(recBWPNG, httptest.NewRequest("GET", dispBW.ImageURL, nil))
	img, err := png.Decode(bytes.NewReader(recBWPNG.Body.Bytes()))
	if err != nil {
		t.Fatalf("bw quad png decode: %v", err)
	}
	if pal, ok := img.ColorModel().(color.Palette); !ok || len(pal) != 2 {
		t.Fatalf("bw quad expected 2-color palette, ok=%v len=%d", ok, len(pal))
	}

	// Frame cache remains bounded by maxTrackedEInkFrames = 8.
	for i := 0; i < 10; i++ {
		w := 400 + i*20
		rec := httptest.NewRecorder()
		svc.ServeDisplayJSON(rec, httptest.NewRequest("GET", fmt.Sprintf("/api/v1/display?w=%d&h=300&layout=playlist&at=07:00", w), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("cap loop %d status=%d", i, rec.Code)
		}
	}
	svc.mu.Lock()
	frameCount := len(svc.lastFrames)
	svc.mu.Unlock()
	if frameCount != maxTrackedEInkFrames {
		t.Fatalf("expected lastFrames capped at %d, got %d", maxTrackedEInkFrames, frameCount)
	}
}

func TestEInkServiceMultiSlotRenderCache(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var renders atomic.Int32
	svc := NewEInkService(
		func(r *http.Request) EInkOptions {
			w, h, theme, layout := ParseEInkQuery(r)
			return EInkOptions{
				Width:     w,
				Height:    h,
				Theme:     theme,
				Layout:    layout,
				HostState: "active",
				Now:       fixedNow,
			}
		},
		func(opts EInkOptions) ([]byte, string, string, error) {
			renders.Add(1)
			return RenderEInkFrameWithMeta(opts)
		},
		nil,
	)

	// Alternating between two panels must hit the multi-slot render cache without thrashing.
	for i := 0; i < 3; i++ {
		for _, layout := range []string{"hud", "quad"} {
			rec := httptest.NewRecorder()
			svc.ServePNG(rec, httptest.NewRequest("GET", "/api/v1/render/frame.png?w=800&h=480&layout="+layout, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("layout=%s iter=%d status=%d", layout, i, rec.Code)
			}
		}
	}
	if got := renders.Load(); got != 2 {
		t.Fatalf("expected 2 total renders across 6 alternating polls, got %d", got)
	}

	// Render cache stays bounded at maxTrackedEInkFrames = 8.
	for i := 0; i < 10; i++ {
		rec := httptest.NewRecorder()
		svc.ServePNG(rec, httptest.NewRequest("GET", fmt.Sprintf("/api/v1/render/frame.png?w=%d&h=300&layout=hud", 400+i*20), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("evict poll %d status=%d", i, rec.Code)
		}
	}
	svc.mu.Lock()
	rcCount := len(svc.renderCache)
	svc.mu.Unlock()
	if rcCount != maxTrackedEInkFrames {
		t.Fatalf("expected renderCache capped at %d, got %d", maxTrackedEInkFrames, rcCount)
	}
}
