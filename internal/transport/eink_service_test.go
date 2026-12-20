package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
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
