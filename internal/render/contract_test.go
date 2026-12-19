package render

import (
	"bytes"
	"encoding/json"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cyberdeck/internal/domain"
)

func samplePage() domain.Page {
	return domain.Page{
		ID:       "morning_brief",
		Title:    "Morning Brief",
		GridCols: 4,
		GridRows: 2,
		Widgets: []domain.MultiSpanWidget{
			{
				ID:         "cpu_tile",
				Title:      "CPU",
				WidgetType: "gauge",
				Coord:      domain.Coordinate{Col: 0, Row: 0},
				Span:       domain.Span{Cols: 2, Rows: 1},
			},
			{
				ID:         "mem_tile",
				Title:      "MEM",
				WidgetType: "gauge",
				Coord:      domain.Coordinate{Col: 2, Row: 0},
				Span:       domain.Span{Cols: 2, Rows: 1},
			},
			{
				ID:         "net_tile",
				Title:      "NET",
				WidgetType: "stat",
				Coord:      domain.Coordinate{Col: 0, Row: 1},
				Span:       domain.Span{Cols: 4, Rows: 1},
			},
		},
	}
}

func TestContractRenderFrameConstraints(t *testing.T) {
	page := samplePage()
	snap := &domain.TelemetrySnapshot{
		Timestamp:   time.Now(),
		CPUPercent:  42.5,
		MemoryUsed:  8 * 1024 * 1024 * 1024,
		MemoryTotal: 16 * 1024 * 1024 * 1024,
		DiskUsage:   63.2,
	}

	// 1. Default 800x480 landscape 1bit PNG <= 90 KB, <= 2 colors
	b1, err := RenderFrame(page, snap, RenderOptions{Palette: "1bit", Orientation: "landscape"})
	if err != nil {
		t.Fatalf("RenderFrame(1bit): %v", err)
	}
	if len(b1) == 0 || len(b1) > MaxFrameBytes {
		t.Fatalf("1bit PNG size = %d bytes, want 1..%d (<=90KB)", len(b1), MaxFrameBytes)
	}
	img1, err := png.Decode(bytes.NewReader(b1))
	if err != nil {
		t.Fatalf("png.Decode(1bit): %v", err)
	}
	if img1.Bounds().Dx() != 800 || img1.Bounds().Dy() != 480 {
		t.Fatalf("1bit bounds = %dx%d, want 800x480", img1.Bounds().Dx(), img1.Bounds().Dy())
	}
	pal1, ok := img1.ColorModel().(color.Palette)
	if !ok || len(pal1) > 2 {
		t.Fatalf("1bit PNG must use <=2-color palette, got model %T len=%d", img1.ColorModel(), len(pal1))
	}

	// 2. 1024x758 portrait 4bit PNG <= 90 KB, <= 16 grayscale colors, swapped dimensions
	b4, err := RenderFrame(page, snap, RenderOptions{
		Width:       1024,
		Height:      758,
		Palette:     "4bit",
		Orientation: "portrait",
	})
	if err != nil {
		t.Fatalf("RenderFrame(4bit portrait): %v", err)
	}
	if len(b4) == 0 || len(b4) > MaxFrameBytes {
		t.Fatalf("4bit PNG size = %d bytes, want 1..%d", len(b4), MaxFrameBytes)
	}
	img4, err := png.Decode(bytes.NewReader(b4))
	if err != nil {
		t.Fatalf("png.Decode(4bit): %v", err)
	}
	if img4.Bounds().Dx() != 758 || img4.Bounds().Dy() != 1024 {
		t.Fatalf("portrait bounds = %dx%d, want 758x1024", img4.Bounds().Dx(), img4.Bounds().Dy())
	}
	pal4, ok := img4.ColorModel().(color.Palette)
	if !ok || len(pal4) > 16 {
		t.Fatalf("4bit PNG must use <=16-color palette, got model %T len=%d", img4.ColorModel(), len(pal4))
	}

	// 3. Invalid palette must return error
	if _, err := RenderFrame(page, snap, RenderOptions{Palette: "24bit-rgb"}); err == nil {
		t.Fatal("RenderFrame with unsupported palette must fail")
	}
}

func TestContractDisplayManagerScheduleLockSleep(t *testing.T) {
	dm := NewDisplayManager()
	if dm == nil {
		t.Fatal("NewDisplayManager returned nil")
	}

	sched := DisplaySchedule{
		DisplayID: "eink_desk_01",
		Schedules: []ScheduleEntry{
			{
				Cron:                    "0 8 * * 1-5",
				PageID:                  "morning_brief",
				SleepAfterRenderSeconds: 3600,
				LockDurationSeconds:     7200,
			},
		},
	}
	if err := dm.SetSchedule(sched); err != nil {
		t.Fatalf("SetSchedule: %v", err)
	}
	got, ok := dm.GetSchedule("eink_desk_01")
	if !ok || len(got.Schedules) != 1 || got.Schedules[0].PageID != "morning_brief" {
		t.Fatalf("GetSchedule = (%+v, %v), want morning_brief entry", got, ok)
	}

	// Default status is unlocked
	if st := dm.Status("eink_desk_01"); st.Status != "unlocked" {
		t.Fatalf("initial status = %q, want unlocked", st.Status)
	}

	// Lock -> locked
	if st := dm.Lock("eink_desk_01"); st.Status != "locked" {
		t.Fatalf("after Lock status = %q, want locked", st.Status)
	}
	// Sleep -> sleeping
	if st := dm.Sleep("eink_desk_01"); st.Status != "sleeping" {
		t.Fatalf("after Sleep status = %q, want sleeping", st.Status)
	}
	// Unlock -> unlocked
	if st := dm.Unlock("eink_desk_01"); st.Status != "unlocked" {
		t.Fatalf("after Unlock status = %q, want unlocked", st.Status)
	}

	// HTTP helpers for /api/display and lock/sleep endpoints
	req := httptest.NewRequest(http.MethodGet, "/api/display?display_id=eink_desk_01", nil)
	rec := httptest.NewRecorder()
	dm.HandleGetDisplay(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "eink_desk_01") {
		t.Fatalf("HandleGetDisplay = %d %s, want 200 with display_id", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/display/lock/eink_desk_01", nil)
	rec = httptest.NewRecorder()
	dm.HandleLock(rec, req, "eink_desk_01")
	var lockResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &lockResp); err != nil || lockResp["status"] != "locked" {
		t.Fatalf("HandleLock = %d %s, want status=locked", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/display/sleep/eink_desk_01", nil)
	rec = httptest.NewRecorder()
	dm.HandleSleep(rec, req, "eink_desk_01")
	var sleepResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &sleepResp); err != nil || sleepResp["status"] != "sleeping" {
		t.Fatalf("HandleSleep = %d %s, want status=sleeping", rec.Code, rec.Body.String())
	}
}
