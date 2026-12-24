package streamdeck

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// --- Synthetic HID Backend for deterministic unit tests ---

type syntheticHIDDevice struct {
	mu       sync.Mutex
	reports  chan []byte
	written  [][]byte
	features [][]byte
	closed   bool
	closeCh  chan struct{}
}

func newSyntheticHIDDevice() *syntheticHIDDevice {
	return &syntheticHIDDevice{
		reports: make(chan []byte, 32),
		closeCh: make(chan struct{}),
	}
}

func (d *syntheticHIDDevice) pushReport(r []byte) {
	cp := append([]byte(nil), r...)
	d.reports <- cp
}

func (d *syntheticHIDDevice) Read(p []byte) (int, error) {
	select {
	case <-d.closeCh:
		return 0, io.EOF
	case r, ok := <-d.reports:
		if !ok {
			return 0, io.EOF
		}
		n := copy(p, r)
		return n, nil
	}
}

func (d *syntheticHIDDevice) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return 0, os.ErrClosed
	}
	d.written = append(d.written, append([]byte(nil), p...))
	return len(p), nil
}

func (d *syntheticHIDDevice) SendFeatureReport(report []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return os.ErrClosed
	}
	d.features = append(d.features, append([]byte(nil), report...))
	return nil
}

func (d *syntheticHIDDevice) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.closed {
		d.closed = true
		close(d.closeCh)
	}
	return nil
}

func (d *syntheticHIDDevice) snapshotWritten() [][]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([][]byte, len(d.written))
	copy(out, d.written)
	return out
}

func (d *syntheticHIDDevice) snapshotFeatures() [][]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([][]byte, len(d.features))
	copy(out, d.features)
	return out
}

type syntheticHIDBackend struct {
	mu      sync.Mutex
	devices []DeviceInfo
	handles map[string]*syntheticHIDDevice
}

func (b *syntheticHIDBackend) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{
		Available: true,
		Backend:   "synthetic-hid",
		Detail:    "Synthetic test HID backend",
	}
}

func (b *syntheticHIDBackend) Enumerate() ([]DeviceInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]DeviceInfo, len(b.devices))
	copy(out, b.devices)
	return out, nil
}

func (b *syntheticHIDBackend) Open(path string) (HIDDevice, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	dev, ok := b.handles[path]
	if !ok {
		return nil, errors.New("device not found")
	}
	// Reset closed state if re-opened across calls in same test.
	dev.mu.Lock()
	if dev.closed {
		dev.closed = false
		dev.closeCh = make(chan struct{})
	}
	dev.mu.Unlock()
	return dev, nil
}

// --- Protocol Tests ---

func TestAllModelsCatalog(t *testing.T) {
	expected := []struct {
		pid     uint16
		cols    int
		rows    int
		w, h    int
		format  ImageFormat
		gen     int
		pktSize int
	}{
		{PIDOriginalV1, 5, 3, 72, 72, FormatBMP, 1, 8191},
		{PIDOriginalV2, 5, 3, 72, 72, FormatJPEG, 2, 1024},
		{PIDMiniV1, 3, 2, 80, 80, FormatBMP, 1, 8191},
		{PIDMiniV2, 3, 2, 80, 80, FormatBMP, 1, 8191},
		{PIDXLV1, 8, 4, 96, 96, FormatJPEG, 2, 1024},
		{PIDXLV2, 8, 4, 96, 96, FormatJPEG, 2, 1024},
		{PIDMK2, 5, 3, 72, 72, FormatJPEG, 2, 1024},
		{PIDPlus, 4, 2, 120, 120, FormatJPEG, 2, 1024},
		{PIDPedal, 3, 1, 0, 0, FormatNone, 2, 0},
		{PIDNeo, 4, 2, 96, 96, FormatJPEG, 2, 1024},
	}
	all := AllModels()
	if len(all) != len(expected) {
		t.Fatalf("expected %d models, got %d", len(expected), len(all))
	}
	for _, tc := range expected {
		spec, ok := LookupModel(tc.pid)
		if !ok {
			t.Fatalf("missing PID 0x%04X", tc.pid)
		}
		if spec.Cols != tc.cols || spec.Rows != tc.rows || spec.KeyCount != tc.cols*tc.rows {
			t.Errorf("PID 0x%04X grid mismatch: got %dx%d (%d)", tc.pid, spec.Cols, spec.Rows, spec.KeyCount)
		}
		if spec.KeyWidth != tc.w || spec.KeyHeight != tc.h || spec.ImageFormat != tc.format {
			t.Errorf("PID 0x%04X format mismatch: got %dx%d %s", tc.pid, spec.KeyWidth, spec.KeyHeight, spec.ImageFormat)
		}
		if spec.Gen != tc.gen || spec.PacketSize != tc.pktSize {
			t.Errorf("PID 0x%04X framing mismatch: gen=%d pkt=%d", tc.pid, spec.Gen, spec.PacketSize)
		}
	}
}

func TestParseKeyReportGen1AndGen2(t *testing.T) {
	v1, _ := LookupModel(PIDOriginalV1)
	r1 := make([]byte, 1+v1.KeyCount)
	r1[0] = 0x01
	r1[1+0] = 0x01
	r1[1+14] = 0x01
	keys1, err := ParseKeyReport(v1, r1)
	if err != nil {
		t.Fatalf("Gen1 ParseKeyReport: %v", err)
	}
	if len(keys1) != 15 || !keys1[0] || keys1[1] || !keys1[14] {
		t.Fatalf("unexpected Gen1 keys: %v", keys1)
	}

	mk2, _ := LookupModel(PIDMK2)
	r2 := make([]byte, 4+mk2.KeyCount)
	r2[0] = 0x01
	r2[1] = 0x00
	r2[4+3] = 0x01
	r2[4+7] = 0x01
	keys2, err := ParseKeyReport(mk2, r2)
	if err != nil {
		t.Fatalf("Gen2 ParseKeyReport: %v", err)
	}
	if len(keys2) != 15 || !keys2[3] || !keys2[7] || keys2[0] {
		t.Fatalf("unexpected Gen2 keys: %v", keys2)
	}

	// Non-key event on Gen2 (e.g., dial/touch on Plus) returns error.
	plus, _ := LookupModel(PIDPlus)
	dialReport := make([]byte, 16)
	dialReport[0] = 0x01
	dialReport[1] = 0x03
	if _, err := ParseKeyReport(plus, dialReport); err == nil {
		t.Fatal("expected error for non-key Gen2 report")
	}

	// Short report rejected.
	if _, err := ParseKeyReport(mk2, []byte{0x01, 0x00, 0x00}); err == nil {
		t.Fatal("expected error for short report")
	}
	// Wrong report ID rejected.
	if _, err := ParseKeyReport(v1, make([]byte, 20)); err == nil {
		t.Fatal("expected error for report ID 0x00")
	}
}

func TestFeatureReportsAndClamping(t *testing.T) {
	v1, _ := LookupModel(PIDOriginalV1)
	b1 := BuildSetBrightnessFeature(v1, 150)
	if len(b1) != 17 || b1[0] != 0x05 || b1[5] != 100 {
		t.Fatalf("unexpected Gen1 brightness feature: %x", b1)
	}
	b1Neg := BuildSetBrightnessFeature(v1, -10)
	if b1Neg[5] != 0 {
		t.Fatalf("expected clamped 0 brightness, got %d", b1Neg[5])
	}
	r1 := BuildResetFeature(v1)
	if len(r1) != 17 || r1[0] != 0x0B || r1[1] != 0x63 {
		t.Fatalf("unexpected Gen1 reset feature: %x", r1)
	}

	xl, _ := LookupModel(PIDXLV2)
	b2 := BuildSetBrightnessFeature(xl, 65)
	if len(b2) != 32 || b2[0] != 0x03 || b2[1] != 0x08 || b2[2] != 65 {
		t.Fatalf("unexpected Gen2 brightness feature: %x", b2)
	}
	r2 := BuildResetFeature(xl)
	if len(r2) != 32 || r2[0] != 0x03 || r2[1] != 0x02 {
		t.Fatalf("unexpected Gen2 reset feature: %x", r2)
	}
}

func TestRenderKeyImageAndPacketFraming(t *testing.T) {
	icon := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			icon.SetRGBA(x, y, color.RGBA{R: 0xF4, G: 0xF4, B: 0xF4, A: 0xFF})
		}
	}

	// Gen 1 BMP framing
	v1, _ := LookupModel(PIDOriginalV1)
	imgActive := RenderKeyImage(v1, "OBS REC", true, icon)
	if imgActive.Bounds().Dx() != 72 || imgActive.Bounds().Dy() != 72 {
		t.Fatalf("expected 72x72 key image, got %v", imgActive.Bounds())
	}
	// Verify crimson active dot pixel exists on active tile.
	hasCrimson := false
	for y := 0; y < 72; y++ {
		for x := 0; x < 72; x++ {
			r, g, b, _ := imgActive.At(x, y).RGBA()
			if r>>8 == 0xD7 && g>>8 == 0x19 && b>>8 == 0x21 {
				hasCrimson = true
				break
			}
		}
	}
	if !hasCrimson {
		t.Fatal("expected #D71921 crimson active accent on active key image")
	}

	pkts1, err := BuildSetKeyImagePackets(v1, 3, imgActive)
	if err != nil {
		t.Fatalf("Gen1 BuildSetKeyImagePackets: %v", err)
	}
	if len(pkts1) < 2 {
		t.Fatalf("expected >=2 Gen1 BMP packets for 72x72 image, got %d", len(pkts1))
	}
	for i, pkt := range pkts1 {
		if len(pkt) != 8191 {
			t.Fatalf("Gen1 pkt %d size=%d want 8191", i, len(pkt))
		}
		if pkt[0] != 0x02 || pkt[1] != 0x01 || pkt[2] != byte(i+1) || pkt[5] != 4 {
			t.Fatalf("Gen1 pkt %d invalid header: %x", i, pkt[:16])
		}
		expectedLast := byte(0)
		if i == len(pkts1)-1 {
			expectedLast = 1
		}
		if pkt[4] != expectedLast {
			t.Fatalf("Gen1 pkt %d isLast=%d want %d", i, pkt[4], expectedLast)
		}
	}
	if pkts1[0][16] != 'B' || pkts1[0][17] != 'M' {
		t.Fatalf("expected BMP magic 'BM' in Gen1 payload, got %x", pkts1[0][16:18])
	}

	// Gen 2 JPEG framing
	mk2, _ := LookupModel(PIDMK2)
	imgIdle := RenderKeyImage(mk2, "MUTE", false, nil)
	pkts2, err := BuildSetKeyImagePackets(mk2, 2, imgIdle)
	if err != nil {
		t.Fatalf("Gen2 BuildSetKeyImagePackets: %v", err)
	}
	if len(pkts2) < 1 {
		t.Fatal("expected >=1 Gen2 JPEG packet")
	}
	var reassembled []byte
	for i, pkt := range pkts2 {
		if len(pkt) != 1024 {
			t.Fatalf("Gen2 pkt %d size=%d want 1024", i, len(pkt))
		}
		if pkt[0] != 0x02 || pkt[1] != 0x07 || pkt[2] != 2 {
			t.Fatalf("Gen2 pkt %d invalid header: %x", i, pkt[:8])
		}
		chunkLen := int(binary.LittleEndian.Uint16(pkt[4:6]))
		pageIdx := int(binary.LittleEndian.Uint16(pkt[6:8]))
		if pageIdx != i {
			t.Fatalf("Gen2 pkt %d pageIdx=%d", i, pageIdx)
		}
		if chunkLen == 0 || chunkLen > 1016 {
			t.Fatalf("Gen2 pkt %d invalid chunkLen=%d", i, chunkLen)
		}
		reassembled = append(reassembled, pkt[8:8+chunkLen]...)
	}
	if len(reassembled) < 4 || reassembled[0] != 0xFF || reassembled[1] != 0xD8 {
		t.Fatalf("expected JPEG SOI 0xFFD8 in reassembled Gen2 payload, got %x", reassembled[:min(4, len(reassembled))])
	}

	// Pedal has no screens.
	pedal, _ := LookupModel(PIDPedal)
	if _, err := BuildSetKeyImagePackets(pedal, 0, imgIdle); err == nil {
		t.Fatal("expected error building key image packets for Pedal")
	}
}

// --- Manager Tests (Edge Detection, SyncPage, Brightness) ---

func TestManagerStartEdgeDetectionSyncAndBrightness(t *testing.T) {
	mk2, _ := LookupModel(PIDMK2)
	devHandle := newSyntheticHIDDevice()
	backend := &syntheticHIDBackend{
		devices: []DeviceInfo{
			{
				Path:         "/dev/hidraw-synth0",
				VendorID:     ElgatoVID,
				ProductID:    PIDMK2,
				Serial:       "SN123456",
				ProductName:  mk2.Name,
				Manufacturer: "Elgato",
				Model:        mk2,
			},
		},
		handles: map[string]*syntheticHIDDevice{
			"/dev/hidraw-synth0": devHandle,
		},
	}

	mgr := NewManager(backend, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if devs := mgr.Devices(); len(devs) != 1 || devs[0].ProductID != PIDMK2 {
		t.Fatalf("unexpected enumerated devices: %+v", devs)
	}
	capInfo := mgr.Capability()
	if !capInfo.Available || capInfo.Backend != "synthetic-hid" {
		t.Fatalf("unexpected capability: %+v", capInfo)
	}

	pressCh := make(chan int, 16)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := mgr.Start(ctx, func(keyIdx int) {
		pressCh <- keyIdx
	}); err != nil {
		t.Fatalf("Manager.Start: %v", err)
	}
	defer mgr.Stop()

	if err := mgr.SetBrightness("", 80); err != nil {
		t.Fatalf("SetBrightness: %v", err)
	}
	features := devHandle.snapshotFeatures()
	if len(features) < 2 {
		t.Fatalf("expected reset + brightness feature reports, got %d", len(features))
	}
	lastFeat := features[len(features)-1]
	if lastFeat[0] != 0x03 || lastFeat[1] != 0x08 || lastFeat[2] != 80 {
		t.Fatalf("unexpected brightness feature report: %x", lastFeat)
	}

	page := domain.Page{
		ID:      "p1",
		Title:   "MAIN",
		Columns: 6,
		Rows:    4,
		Widgets: []domain.MultiSpanWidget{
			{ID: "w0", Type: "button", Title: "REC", Col: 0, Row: 0, ColSpan: 1, RowSpan: 1, Config: map[string]any{"active": true}},
			{ID: "w4", Type: "button", Title: "MUTE", Col: 4, Row: 0, ColSpan: 1, RowSpan: 1},
		},
	}
	if err := mgr.SyncPage(page); err != nil {
		t.Fatalf("SyncPage: %v", err)
	}
	written := devHandle.snapshotWritten()
	if len(written) < mk2.KeyCount {
		t.Fatalf("expected at least %d packets written for 15 keys, got %d", mk2.KeyCount, len(written))
	}
	if w, ok := mgr.WidgetAtKey("", 4); !ok || w.ID != "w4" {
		t.Fatalf("expected widget w4 mapped to key 4, got ok=%v w=%+v", ok, w)
	}

	// Simulate key press edge detection:
	// 1) Press key 2
	r1 := make([]byte, 4+mk2.KeyCount)
	r1[0] = 0x01
	r1[4+2] = 0x01
	devHandle.pushReport(r1)

	// 2) Hold key 2 (must NOT emit duplicate press)
	devHandle.pushReport(r1)

	// 3) Release all keys
	rRelease := make([]byte, 4+mk2.KeyCount)
	rRelease[0] = 0x01
	devHandle.pushReport(rRelease)

	// 4) Press key 2 again and key 5 simultaneously
	r2 := make([]byte, 4+mk2.KeyCount)
	r2[0] = 0x01
	r2[4+2] = 0x01
	r2[4+5] = 0x01
	devHandle.pushReport(r2)

	var got []int
	deadline := time.After(2 * time.Second)
	for len(got) < 3 {
		select {
		case idx := <-pressCh:
			got = append(got, idx)
		case <-deadline:
			t.Fatalf("timed out waiting for key press events; got=%v", got)
		}
	}
	if got[0] != 2 || got[1] != 2 || got[2] != 5 {
		t.Fatalf("unexpected edge-detected key presses: got %v, want [2 2 5]", got)
	}
	select {
	case extra := <-pressCh:
		t.Fatalf("unexpected duplicate key press event: %d", extra)
	case <-time.After(50 * time.Millisecond):
	}
}

// --- Marketplace Archive Import Tests ---

func makeTestPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func buildZipArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestImportMarketplaceProfileAndMerge(t *testing.T) {
	stateDir := t.TempDir()
	pngBytes := makeTestPNG(t, color.RGBA{R: 0xD7, G: 0x19, B: 0x21, A: 0xFF})

	rootManifest, _ := json.Marshal(map[string]any{
		"Name": "Creator Studio",
		"Pages": map[string]any{
			"Current": "page-one",
			"Pages":   []string{"page-one", "page-two"},
		},
	})
	page1Manifest, _ := json.Marshal(map[string]any{
		"Name": "Main Controls",
		"Controllers": []map[string]any{
			{
				"Type": "Keypad",
				"Actions": map[string]any{
					"0,0": map[string]any{
						"Name":     "Play Pause",
						"UUID":     "com.elgato.streamdeck.system.multimedia",
						"Settings": map[string]any{"action": "play_pause"},
						"States":   []map[string]any{{"Title": "PLAY", "Image": "Images/play.png"}},
					},
					"1,0": map[string]any{
						"Name":   "Next Page",
						"UUID":   "com.elgato.streamdeck.profile.rotate",
						"States": []map[string]any{{"Title": "NEXT"}},
					},
					"2,0": map[string]any{
						"Name":   "OBS Scene",
						"UUID":   "com.obsproject.studio.scene",
						"States": []map[string]any{{"Title": "LIVE", "Image": "Images/play.png"}},
					},
				},
			},
		},
	})
	page2Manifest, _ := json.Marshal(map[string]any{
		"Name": "Audio Controls",
		"Actions": map[string]any{
			"0,0": map[string]any{
				"Name":   "Mic Mute",
				"UUID":   "com.elgato.audio.mute",
				"States": []map[string]any{{"Title": "MIC"}},
			},
		},
	})

	archive := buildZipArchive(t, map[string][]byte{
		"Creator.sdProfile/manifest.json":                     rootManifest,
		"Creator.sdProfile/Profiles/page-one/manifest.json":   page1Manifest,
		"Creator.sdProfile/Profiles/page-two/manifest.json":   page2Manifest,
		"Creator.sdProfile/Profiles/page-one/Images/play.png": pngBytes,
	})

	baseDeck := domain.Deck{
		Version:       1,
		Name:          "Existing Deck",
		Theme:         "dark",
		ClockMode:     "dotmatrix",
		Columns:       6,
		Rows:          4,
		ActivePageID:  "overview",
		AudioProfiles: domain.DefaultAudioProfiles(),
		Pages: []domain.Page{
			{
				ID:      "overview",
				Title:   "OVERVIEW",
				Columns: 6,
				Rows:    4,
				Widgets: []domain.MultiSpanWidget{
					{ID: "existing-btn", Type: "button", Title: "KEEP ME", Col: 0, Row: 0, ColSpan: 1, RowSpan: 1},
				},
			},
		},
	}

	merged, report, err := ImportMarketplaceArchive(baseDeck, archive, ImportOptions{
		Mode:     ImportModeMerge,
		StateDir: stateDir,
	})
	if err != nil {
		t.Fatalf("ImportMarketplaceArchive(profile): %v", err)
	}
	if report.Kind != "profile" || report.PagesAdded != 2 || report.WidgetsAdded != 4 || report.IconsImported != 1 {
		t.Fatalf("unexpected import report: %+v", report)
	}
	if len(merged.Pages) != 3 {
		t.Fatalf("expected 3 total pages after merge, got %d", len(merged.Pages))
	}
	if merged.Pages[0].ID != "overview" {
		t.Fatalf("existing page was overwritten: %+v", merged.Pages[0])
	}

	// Verify mapped widgets on imported page 1.
	p1 := merged.Pages[1]
	var sawMedia, sawPage, sawStub bool
	for _, w := range p1.Widgets {
		if w.Type == "media" && w.Action != nil && w.Action.Kind == "media" {
			sawMedia = true
			if w.Config["iconUrl"] != "/api/v1/icons/creator-studio/play.png" {
				t.Fatalf("unexpected iconUrl on media widget: %v", w.Config["iconUrl"])
			}
		}
		if w.Action != nil && w.Action.Kind == "page" && w.Action.Target == merged.Pages[2].ID {
			sawPage = true
		}
		if w.Type == "button" && w.Action != nil && w.Action.Kind == "none" && w.Config["importedUuid"] == "com.obsproject.studio.scene" {
			sawStub = true
		}
	}
	if !sawMedia || !sawPage || !sawStub {
		t.Fatalf("missing expected mapped widget types: media=%v page=%v stub=%v", sawMedia, sawPage, sawStub)
	}

	// Verify icon file was atomically written under <stateDir>/icons/creator-studio/play.png.
	iconDiskPath := filepath.Join(stateDir, "icons", "creator-studio", "play.png")
	if info, err := os.Stat(iconDiskPath); err != nil || info.Size() == 0 {
		t.Fatalf("expected icon written on disk at %s: %v", iconDiskPath, err)
	}
}

func TestImportMarketplacePluginWithExecutablesAndReplaceGuard(t *testing.T) {
	stateDir := t.TempDir()
	pngBytes := makeTestPNG(t, color.RGBA{R: 0xF4, G: 0xF4, B: 0xF4, A: 0xFF})

	pluginManifestBytes, _ := json.Marshal(map[string]any{
		"Name":     "Wave Link Helper",
		"Author":   "Elgato",
		"Version":  "1.2.0",
		"UUID":     "com.elgato.wavelink",
		"Icon":     "Images/plugin.png",
		"CodePath": "bin/wavelink.exe",
		"Actions": []map[string]any{
			{"Name": "Set Output", "UUID": "com.elgato.wavelink.setoutput", "Icon": "Images/action.png"},
			{"Name": "Toggle Effect", "UUID": "com.elgato.wavelink.effect"},
		},
	})

	archive := buildZipArchive(t, map[string][]byte{
		"com.elgato.wavelink.sdPlugin/manifest.json":     pluginManifestBytes,
		"com.elgato.wavelink.sdPlugin/Images/plugin.png": pngBytes,
		"com.elgato.wavelink.sdPlugin/Images/action.png": pngBytes,
		"com.elgato.wavelink.sdPlugin/bin/wavelink.exe":  []byte("MZ_NOT_EXECUTED"),
		"com.elgato.wavelink.sdPlugin/scripts/helper.py": []byte("print('ignored')"),
		"com.elgato.wavelink.sdPlugin/scripts/run.sh":    []byte("#!/bin/sh\nexit 0\n"),
	})

	baseDeck := domain.Deck{
		Version:       1,
		Name:          "Custom",
		Theme:         "dark",
		ClockMode:     "dotmatrix",
		Columns:       6,
		Rows:          4,
		ActivePageID:  "overview",
		AudioProfiles: domain.DefaultAudioProfiles(),
		Pages: []domain.Page{
			{ID: "overview", Title: "OVERVIEW", Columns: 6, Rows: 4},
		},
	}

	// Replace mode without confirmOverwrite must be rejected with ErrOverwriteConfirmRequired.
	if _, _, err := ImportMarketplaceArchive(baseDeck, archive, ImportOptions{
		Mode:             ImportModeReplace,
		ConfirmOverwrite: false,
		StateDir:         stateDir,
	}); !errors.Is(err, ErrOverwriteConfirmRequired) {
		t.Fatalf("expected ErrOverwriteConfirmRequired, got %v", err)
	}

	// Replace mode with confirmOverwrite=true succeeds and records executable warnings.
	replaced, report, err := ImportMarketplaceArchive(baseDeck, archive, ImportOptions{
		Mode:             ImportModeReplace,
		ConfirmOverwrite: true,
		StateDir:         stateDir,
	})
	if err != nil {
		t.Fatalf("ImportMarketplaceArchive(plugin replace): %v", err)
	}
	if report.Kind != "plugin" || report.PagesAdded != 1 || report.WidgetsAdded != 2 || report.IconsImported != 2 {
		t.Fatalf("unexpected plugin report: %+v", report)
	}
	if len(report.Warnings) != 3 {
		t.Fatalf("expected 3 executable payload warnings, got %v", report.Warnings)
	}
	if len(replaced.Pages) != 1 || len(replaced.Pages[0].Widgets) != 2 {
		t.Fatalf("unexpected replaced pages: %+v", replaced.Pages)
	}
	for _, w := range replaced.Pages[0].Widgets {
		if w.Action == nil || w.Action.Kind != "none" {
			t.Fatalf("expected safe non-shell button stub, got %+v", w.Action)
		}
		if _, ok := w.Config["importedUuid"].(string); !ok {
			t.Fatalf("expected Config.importedUuid on plugin widget: %+v", w.Config)
		}
		if !strings.HasPrefix(w.Config["iconUrl"].(string), "/api/v1/icons/wave-link-helper/") {
			t.Fatalf("unexpected iconUrl: %v", w.Config["iconUrl"])
		}
	}
}

func TestImportMarketplaceSecurityRejections(t *testing.T) {
	stateDir := t.TempDir()
	base := domain.Deck{}

	// 1) Path traversal (..)
	traversalZip := buildZipArchive(t, map[string][]byte{
		"../evil.png": []byte("nope"),
	})
	if _, _, err := ImportMarketplaceArchive(base, traversalZip, ImportOptions{StateDir: stateDir}); err == nil {
		t.Fatal("expected path traversal rejection")
	}

	// 2) Absolute path (leading /)
	absZip := buildZipArchive(t, map[string][]byte{
		"/etc/passwd": []byte("nope"),
	})
	if _, _, err := ImportMarketplaceArchive(base, absZip, ImportOptions{StateDir: stateDir}); err == nil {
		t.Fatal("expected leading slash rejection")
	}

	// 3) Backslash path
	backslashZip := buildZipArchive(t, map[string][]byte{
		`pack\manifest.json`: []byte("{}"),
	})
	if _, _, err := ImportMarketplaceArchive(base, backslashZip, ImportOptions{StateDir: stateDir}); err == nil {
		t.Fatal("expected backslash rejection")
	}

	// 4) NUL byte in name
	nulZip := buildZipArchive(t, map[string][]byte{
		"pack/bad\x00.png": []byte("nope"),
	})
	if _, _, err := ImportMarketplaceArchive(base, nulZip, ImportOptions{StateDir: stateDir}); err == nil {
		t.Fatal("expected NUL byte rejection")
	}

	// 5) Symlink entry in zip
	var symBuf bytes.Buffer
	zw := zip.NewWriter(&symBuf)
	hdr := &zip.FileHeader{Name: "pack.sdPlugin/link.png", Method: zip.Deflate}
	hdr.SetMode(os.ModeSymlink | 0o777)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		t.Fatalf("create symlink header: %v", err)
	}
	_, _ = w.Write([]byte("/etc/passwd"))
	_ = zw.Close()
	if _, _, err := ImportMarketplaceArchive(base, symBuf.Bytes(), ImportOptions{StateDir: stateDir}); err == nil {
		t.Fatal("expected symlink zip entry rejection")
	}

	// 6) Oversized single entry (> 5 MiB)
	oversizedEntry := make([]byte, MaxEntryBytes+1)
	oversizedZip := buildZipArchive(t, map[string][]byte{
		"big.sdPlugin/big.png": oversizedEntry,
	})
	if _, _, err := ImportMarketplaceArchive(base, oversizedZip, ImportOptions{StateDir: stateDir}); err == nil {
		t.Fatal("expected oversized entry rejection")
	}

	// 7) Entry count > 512
	manyFiles := make(map[string][]byte, MaxArchiveEntries+2)
	for i := 0; i < MaxArchiveEntries+1; i++ {
		manyFiles[filepath.ToSlash(filepath.Join("many.sdPlugin", "f"+string(rune('a'+i%26))+time.Now().Format("150405")+string(rune('0'+i%10))+string(rune('a'+(i/26)%26))+".txt"))] = []byte("x")
	}
	// Ensure exact >512 unique names deterministically:
	manyExact := make(map[string][]byte, MaxArchiveEntries+5)
	for i := 0; i < MaxArchiveEntries+1; i++ {
		manyExact["many.sdPlugin/entry-"+strconvItoa(i)+".txt"] = []byte("x")
	}
	manyZip := buildZipArchive(t, manyExact)
	if _, _, err := ImportMarketplaceArchive(base, manyZip, ImportOptions{StateDir: stateDir}); err == nil {
		t.Fatal("expected >512 entries rejection")
	}

	// 8) Total uncompressed > 32 MiB (7 entries x 5 MiB = 35 MiB)
	bombFiles := make(map[string][]byte, 7)
	chunk := bytes.Repeat([]byte("A"), MaxEntryBytes)
	for i := 0; i < 7; i++ {
		bombFiles["bomb.sdPlugin/chunk-"+strconvItoa(i)+".png"] = chunk
	}
	bombZip := buildZipArchive(t, bombFiles)
	if _, _, err := ImportMarketplaceArchive(base, bombZip, ImportOptions{StateDir: stateDir}); err == nil {
		t.Fatal("expected >32 MiB uncompressed zip bomb rejection")
	}

	// 9) Archive size > 25 MiB
	oversizedArchive := make([]byte, MaxArchiveBytes+1)
	if _, _, err := ImportMarketplaceArchive(base, oversizedArchive, ImportOptions{StateDir: stateDir}); err == nil {
		t.Fatal("expected >25 MiB archive size rejection")
	}
}

func TestImportMarketplaceLongStemIconCollisions(t *testing.T) {
	stateDir := t.TempDir()
	longPrefix := strings.Repeat("a", 72)
	iconName1 := longPrefix + "-alpha.png"
	iconName2 := longPrefix + "-beta.png"
	iconName3 := longPrefix + "-gamma.png"

	png1 := makeTestPNG(t, color.RGBA{R: 0xD7, G: 0x19, B: 0x21, A: 0xFF})
	png2 := makeTestPNG(t, color.RGBA{R: 0x19, G: 0xD7, B: 0x21, A: 0xFF})
	png3 := makeTestPNG(t, color.RGBA{R: 0x21, G: 0x19, B: 0xD7, A: 0xFF})

	rootManifest, _ := json.Marshal(map[string]any{
		"Name": "Long Stem Pack",
		"Pages": map[string]any{
			"Current": "page-one",
			"Pages":   []string{"page-one", "page-two", "page-three"},
		},
	})
	makePage := func(title, img string) []byte {
		b, _ := json.Marshal(map[string]any{
			"Name": title,
			"Actions": map[string]any{
				"0,0": map[string]any{
					"Name":   title + " Action",
					"UUID":   "com.example.action",
					"States": []map[string]any{{"Title": title, "Image": "Images/" + img}},
				},
			},
		})
		return b
	}

	archive := buildZipArchive(t, map[string][]byte{
		"Long.sdProfile/manifest.json":                           rootManifest,
		"Long.sdProfile/Profiles/page-one/manifest.json":         makePage("P1", iconName1),
		"Long.sdProfile/Profiles/page-two/manifest.json":         makePage("P2", iconName2),
		"Long.sdProfile/Profiles/page-three/manifest.json":       makePage("P3", iconName3),
		"Long.sdProfile/Profiles/page-one/Images/" + iconName1:   png1,
		"Long.sdProfile/Profiles/page-two/Images/" + iconName2:   png2,
		"Long.sdProfile/Profiles/page-three/Images/" + iconName3: png3,
	})

	type importOut struct {
		deck   domain.Deck
		report ImportReport
		err    error
	}
	done := make(chan importOut, 1)
	go func() {
		d, r, err := ImportMarketplaceArchive(domain.Deck{}, archive, ImportOptions{
			Mode:     ImportModeMerge,
			StateDir: stateDir,
		})
		done <- importOut{deck: d, report: r, err: err}
	}()

	var out importOut
	select {
	case out = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("ImportMarketplaceArchive hung on long-stem icon collision")
	}
	if out.err != nil {
		t.Fatalf("ImportMarketplaceArchive(long stem): %v", out.err)
	}
	if out.report.IconsImported != 3 || out.report.PagesAdded != 3 {
		t.Fatalf("unexpected report: %+v", out.report)
	}

	expectedPrefix := "/api/v1/icons/" + out.report.PackSlug + "/"
	expectedBytes := [][]byte{png1, png2, png3}
	seenURLs := make(map[string]bool, 3)

	for i := 0; i < 3; i++ {
		w := out.deck.Pages[i].Widgets[0]
		urlStr, _ := w.Config["iconUrl"].(string)
		if !strings.HasPrefix(urlStr, expectedPrefix) {
			t.Fatalf("page %d iconUrl=%q missing prefix %q", i, urlStr, expectedPrefix)
		}
		if seenURLs[urlStr] {
			t.Fatalf("duplicate iconUrl %q across colliding long-stem icons", urlStr)
		}
		seenURLs[urlStr] = true

		filename := strings.TrimPrefix(urlStr, expectedPrefix)
		if filename == "" || strings.Contains(filename, "/") {
			t.Fatalf("invalid sanitized icon filename %q from url %q", filename, urlStr)
		}
		diskBytes, err := os.ReadFile(filepath.Join(stateDir, "icons", out.report.PackSlug, filename))
		if err != nil {
			t.Fatalf("read icon %s: %v", filename, err)
		}
		if !bytes.Equal(diskBytes, expectedBytes[i]) {
			t.Fatalf("icon %s content mismatch on page %d", filename, i)
		}
	}
}

func TestParseMarketplaceArchiveAndApplyModes(t *testing.T) {
	stateDir := t.TempDir()
	pngBytes := makeTestPNG(t, color.RGBA{R: 0xD7, G: 0x19, B: 0x21, A: 0xFF})

	rootManifest, _ := json.Marshal(map[string]any{
		"Name": "Two Phase Pack",
		"Pages": map[string]any{
			"Current": "p1",
			"Pages":   []string{"p1", "p2"},
		},
	})
	page1Manifest, _ := json.Marshal(map[string]any{
		"Name": "Page One",
		"Actions": map[string]any{
			"0,0": map[string]any{
				"Name":   "Button One",
				"UUID":   "com.example.one",
				"States": []map[string]any{{"Title": "ONE", "Image": "Images/btn.png"}},
			},
		},
	})
	page2Manifest, _ := json.Marshal(map[string]any{
		"Name": "Page Two",
		"Actions": map[string]any{
			"0,0": map[string]any{
				"Name":   "Button Two",
				"UUID":   "com.example.two",
				"States": []map[string]any{{"Title": "TWO"}},
			},
		},
	})
	archive := buildZipArchive(t, map[string][]byte{
		"TwoPhase.sdProfile/manifest.json":              rootManifest,
		"TwoPhase.sdProfile/Profiles/p1/manifest.json":  page1Manifest,
		"TwoPhase.sdProfile/Profiles/p2/manifest.json":  page2Manifest,
		"TwoPhase.sdProfile/Profiles/p1/Images/btn.png": pngBytes,
	})

	// Replace mode without ConfirmOverwrite must still fail during ParseMarketplaceArchive.
	if _, _, err := ParseMarketplaceArchive(archive, ImportOptions{
		Mode:             ImportModeReplace,
		ConfirmOverwrite: false,
		StateDir:         stateDir,
	}); !errors.Is(err, ErrOverwriteConfirmRequired) {
		t.Fatalf("expected ErrOverwriteConfirmRequired, got %v", err)
	}

	// ParseMarketplaceArchive must validate & plan without mutating disk yet.
	pack, report, err := ParseMarketplaceArchive(archive, ImportOptions{
		StateDir: stateDir,
	})
	if err != nil {
		t.Fatalf("ParseMarketplaceArchive: %v", err)
	}
	if report.Kind != "profile" || report.PagesAdded != 2 || report.WidgetsAdded != 2 || report.IconsImported != 1 {
		t.Fatalf("unexpected parse report: %+v", report)
	}
	entriesBeforeWrite, err := os.ReadDir(stateDir)
	if err != nil {
		t.Fatalf("ReadDir(stateDir): %v", err)
	}
	if len(entriesBeforeWrite) != 0 {
		t.Fatalf("expected no disk writes during ParseMarketplaceArchive, found %d entries", len(entriesBeforeWrite))
	}

	baseDeck := domain.Deck{
		Version:       1,
		Name:          "Base Deck",
		Theme:         "dark",
		ClockMode:     "dotmatrix",
		Columns:       6,
		Rows:          4,
		ActivePageID:  "overview",
		AudioProfiles: domain.DefaultAudioProfiles(),
		Pages: []domain.Page{
			{
				ID:      "overview",
				Title:   "OVERVIEW",
				Columns: 6,
				Rows:    4,
				Widgets: []domain.MultiSpanWidget{
					{ID: "base-w1", Type: "button", Title: "KEEP", Col: 0, Row: 0, ColSpan: 1, RowSpan: 1},
				},
			},
		},
	}

	// Test Apply in merge mode.
	merged, err := pack.Apply(baseDeck, ImportModeMerge)
	if err != nil {
		t.Fatalf("Apply(merge): %v", err)
	}
	if len(merged.Pages) != 3 || merged.Pages[0].ID != "overview" {
		t.Fatalf("unexpected merged pages: %+v", merged.Pages)
	}
	if merged.Pages[1].Widgets[0].Config["iconUrl"] != "/api/v1/icons/two-phase-pack/btn.png" {
		t.Fatalf("unexpected iconUrl in merged deck: %v", merged.Pages[1].Widgets[0].Config["iconUrl"])
	}

	// Test Apply in replace mode.
	replaced, err := pack.Apply(baseDeck, ImportModeReplace)
	if err != nil {
		t.Fatalf("Apply(replace): %v", err)
	}
	if len(replaced.Pages) != 2 || replaced.ActivePageID != replaced.Pages[0].ID {
		t.Fatalf("unexpected replaced deck: active=%q pages=%+v", replaced.ActivePageID, replaced.Pages)
	}
	if replaced.Name != "Two Phase Pack" {
		t.Fatalf("unexpected replaced deck name: %q", replaced.Name)
	}

	// Mutating replaced deck must not affect subsequent Apply calls.
	replaced.Pages[0].Widgets[0].Title = "MUTATED"
	replacedAgain, err := pack.Apply(baseDeck, ImportModeReplace)
	if err != nil {
		t.Fatalf("Apply(replace second): %v", err)
	}
	if replacedAgain.Pages[0].Widgets[0].Title == "MUTATED" {
		t.Fatal("pack pages aliased across Apply calls")
	}

	// Invalid mode rejected.
	if _, err := pack.Apply(baseDeck, ImportMode("invalid")); err == nil {
		t.Fatal("expected error for invalid mode in Apply")
	}

	// WriteIcons writes planned icons to disk.
	if err := pack.WriteIcons(stateDir); err != nil {
		t.Fatalf("WriteIcons: %v", err)
	}
	diskIcon, err := os.ReadFile(filepath.Join(stateDir, "icons", report.PackSlug, "btn.png"))
	if err != nil || !bytes.Equal(diskIcon, pngBytes) {
		t.Fatalf("expected written icon on disk: err=%v len=%d", err, len(diskIcon))
	}
}

func TestOSBackendSmoke(t *testing.T) {
	backend := NewOSBackend()
	if backend == nil {
		t.Fatal("NewOSBackend returned nil")
	}
	capInfo := OSBackendCapability()
	if capInfo.Backend == "" {
		t.Fatal("OSBackendCapability returned empty backend")
	}
	mgr := NewManager(nil, nil)
	if mgrCap := mgr.Capability(); mgrCap.Backend == "" {
		t.Fatal("Manager.Capability returned empty backend")
	}
}

func TestMarketplaceIconSanitizationAndBlockedExts(t *testing.T) {
	stateDir := t.TempDir()
	manifest, _ := json.Marshal(map[string]any{
		"Name":     "Icon Test",
		"UUID":     "com.example.icons",
		"CodePath": "bin/x.html",
		"Actions": []map[string]any{
			{"Name": "A", "UUID": "com.example.icons.a", "Icon": "Images/ok.svg"},
		},
	})
	validSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><defs><linearGradient id="g"/></defs><rect width="24" height="24" fill="url(#g)"/><use href="#g"/></svg>`)
	okZip := buildZipArchive(t, map[string][]byte{
		"ok.sdPlugin/manifest.json":   manifest,
		"ok.sdPlugin/Images/ok.svg":   validSVG,
		"ok.sdPlugin/ui/panel.html":   []byte("<html></html>"),
		"ok.sdPlugin/ui/panel.htm":    []byte("<html></html>"),
		"ok.sdPlugin/scripts/run.vbs": []byte("MsgBox 1"),
		"ok.sdPlugin/lib/app.jar":     []byte("PK"),
	})
	_, report, err := ImportMarketplaceArchive(domain.Deck{}, okZip, ImportOptions{StateDir: stateDir})
	if err != nil {
		t.Fatalf("expected valid SVG archive to pass: %v", err)
	}
	if len(report.Warnings) != 4 {
		t.Fatalf("expected 4 ignored extension warnings (.html,.htm,.vbs,.jar), got %v", report.Warnings)
	}

	unsafeSVGs := map[string]string{
		"doctype":       `<!DOCTYPE svg [<!ENTITY xxe "evil">]><svg>&xxe;</svg>`,
		"script":        `<svg><script>alert(1)</script></svg>`,
		"foreignObject": `<svg><foreignObject><div>x</div></foreignObject></svg>`,
		"eventAttr":     `<svg onload="alert(1)"><rect width="1" height="1"/></svg>`,
		"extHref":       `<svg><image href="https://evil.example/x.png"/></svg>`,
		"xlinkHref":     `<svg xmlns:xlink="http://www.w3.org/1999/xlink"><use xlink:href="https://evil.example/x.svg#a"/></svg>`,
		"jsURI":         `<svg><a href="java	script:alert(1)"/></svg>`,
		"dataURI":       `<svg><rect style="fill:data:image/svg+xml,abc"/></svg>`,
		"styleExtURL":   `<svg><rect style="fill:url(https://evil.example/p)"/></svg>`,
	}
	for name, svg := range unsafeSVGs {
		z := buildZipArchive(t, map[string][]byte{
			"bad.sdPlugin/manifest.json":   manifest,
			"bad.sdPlugin/Images/evil.svg": []byte(svg),
		})
		if _, _, err := ImportMarketplaceArchive(domain.Deck{}, z, ImportOptions{StateDir: stateDir}); err == nil {
			t.Errorf("expected unsafe SVG %q to be rejected", name)
		}
	}

	// Spoofed PNG and JPEG magic bytes rejected.
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"bad.sdPlugin/Images/fake.png", []byte("NOT_A_PNG_12345")},
		{"bad.sdPlugin/Images/fake.jpg", []byte("NOT_A_JPEG_1234")},
		{"bad.sdPlugin/Images/fake.jpeg", []byte{0x89, 0x50, 0x4E, 0x47}},
	} {
		z := buildZipArchive(t, map[string][]byte{
			"bad.sdPlugin/manifest.json": manifest,
			tc.name:                      tc.data,
		})
		if _, _, err := ImportMarketplaceArchive(domain.Deck{}, z, ImportOptions{StateDir: stateDir}); err == nil {
			t.Errorf("expected invalid magic bytes for %q to be rejected", tc.name)
		}
	}
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}
