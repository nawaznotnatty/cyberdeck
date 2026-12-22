package transport

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const maxTrackedEInkFrames = 8

// EInkService encapsulates e-ink query parsing, single-frame render caching,
// per-layout dirty-rect diffing, ETag/If-None-Match handling, and TRMNL OTA metadata.
type EInkService struct {
	buildOpts     func(r *http.Request) EInkOptions
	render        func(opts EInkOptions) ([]byte, string, string, error)
	defaultRender bool
	logger        *slog.Logger

	mu                sync.Mutex
	cachedKey         string
	cachedPNG         []byte
	cachedImg         *image.Paletted
	cachedETag        string
	cachedHash        string
	lastFrames        map[string]*image.Paletted
	lastFrameHashes   map[string]string
	lastFrameStates   map[string]string
	lastFrameCounters map[string]uint64
	lastDirtyRects    map[string][]DirtyRect
	lastFrameOrder    []string
	firmwareStore     *FirmwareStore
}

// NewEInkService constructs an EInkService. If render is nil, RenderEInkFrameWithMeta is used.
func NewEInkService(
	buildOpts func(r *http.Request) EInkOptions,
	render func(opts EInkOptions) ([]byte, string, string, error),
	logger *slog.Logger,
) *EInkService {
	defaultRender := false
	if render == nil {
		render = RenderEInkFrameWithMeta
		defaultRender = true
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &EInkService{
		buildOpts:         buildOpts,
		render:            render,
		defaultRender:     defaultRender,
		logger:            logger,
		lastFrames:        make(map[string]*image.Paletted),
		lastFrameHashes:   make(map[string]string),
		lastFrameStates:   make(map[string]string),
		lastFrameCounters: make(map[string]uint64),
		lastDirtyRects:    make(map[string][]DirtyRect),
	}
}

// SetFirmwareStore attaches a local FirmwareStore for /api/v1/display OTA metadata.
func (e *EInkService) SetFirmwareStore(fw *FirmwareStore) {
	e.mu.Lock()
	e.firmwareStore = fw
	e.mu.Unlock()
}

// ParseEInkQuery extracts normalized width, height, theme, and layout parameters from r.
func ParseEInkQuery(r *http.Request) (width, height int, theme, layout string) {
	width, _ = strconv.Atoi(r.URL.Query().Get("w"))
	if width <= 0 {
		width = 800
	}
	height, _ = strconv.Atoi(r.URL.Query().Get("h"))
	if height <= 0 {
		height = 480
	}
	theme = r.URL.Query().Get("theme")
	if theme == "" {
		theme = "eink"
	}
	layout = NormalizeEInkLayout(r.URL.Query().Get("layout"))
	return width, height, theme, layout
}

func einkCacheKey(opts EInkOptions) string {
	// e-ink layouts display date and HH:MM clock granularity.
	keyObj := struct {
		Width         int
		Height        int
		Theme         string
		Layout        string
		HostState     string
		Minute        string
		Telemetry     any
		AgentTile     any
		Tiles         any
		Approvals     any
		Services      any
		MediaTitle    string
		InMeeting     bool
		NextMeeting   string
		Tally         any
		ActiveGlyph   any
		ActiveBeacon  any
		SplitFlapRows []string
		DailyBudget   any
	}{
		Width:         opts.Width,
		Height:        opts.Height,
		Theme:         opts.Theme,
		Layout:        opts.Layout,
		HostState:     opts.HostState,
		Minute:        opts.Now.Format("2006-01-02T15:04"),
		Telemetry:     opts.Telemetry,
		AgentTile:     opts.AgentTile,
		Tiles:         opts.Tiles,
		Approvals:     opts.Approvals,
		Services:      opts.Services,
		MediaTitle:    opts.MediaTitle,
		InMeeting:     opts.InMeeting,
		NextMeeting:   opts.NextMeeting,
		Tally:         opts.Tally,
		ActiveGlyph:   opts.ActiveGlyph,
		ActiveBeacon:  opts.ActiveBeacon,
		SplitFlapRows: opts.SplitFlapRows,
		DailyBudget:   opts.DailyBudget,
	}
	raw, _ := json.Marshal(keyObj)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func einkFrameKey(opts EInkOptions) string {
	return fmt.Sprintf("%dx%d|%s|%s", opts.Width, opts.Height, opts.Theme, NormalizeEInkLayout(opts.Layout))
}

func (e *EInkService) renderCached(opts EInkOptions) ([]byte, *image.Paletted, string, string, error) {
	key := einkCacheKey(opts)
	e.mu.Lock()
	if e.cachedKey == key && len(e.cachedPNG) > 0 {
		pngBytes := e.cachedPNG
		img := e.cachedImg
		etag := e.cachedETag
		hash := e.cachedHash
		e.mu.Unlock()
		return pngBytes, img, etag, hash, nil
	}
	e.mu.Unlock()

	var (
		img       *image.Paletted
		pngBytes  []byte
		etag      string
		shortHash string
		err       error
	)
	if e.defaultRender {
		img, pngBytes, etag, shortHash, err = renderEInkFrameAll(opts)
	} else {
		pngBytes, etag, shortHash, err = e.render(opts)
		if err == nil && len(pngBytes) > 0 {
			if decoded, decErr := png.Decode(bytes.NewReader(pngBytes)); decErr == nil {
				if palImg, ok := decoded.(*image.Paletted); ok {
					img = palImg
				}
			}
		}
	}
	if err != nil {
		return nil, nil, "", "", err
	}

	e.mu.Lock()
	e.cachedKey = key
	e.cachedPNG = pngBytes
	e.cachedImg = img
	e.cachedETag = etag
	e.cachedHash = shortHash
	e.mu.Unlock()
	return pngBytes, img, etag, shortHash, nil
}

func (e *EInkService) rememberFrameLocked(frameKey string, img *image.Paletted, shortHash string, rects []DirtyRect) {
	if e.lastFrames == nil {
		e.lastFrames = make(map[string]*image.Paletted)
	}
	if e.lastFrameHashes == nil {
		e.lastFrameHashes = make(map[string]string)
	}
	if e.lastFrameStates == nil {
		e.lastFrameStates = make(map[string]string)
	}
	if e.lastFrameCounters == nil {
		e.lastFrameCounters = make(map[string]uint64)
	}
	if e.lastDirtyRects == nil {
		e.lastDirtyRects = make(map[string][]DirtyRect)
	}

	if _, exists := e.lastFrames[frameKey]; exists {
		for i, k := range e.lastFrameOrder {
			if k == frameKey {
				e.lastFrameOrder = append(e.lastFrameOrder[:i], e.lastFrameOrder[i+1:]...)
				break
			}
		}
	} else {
		for len(e.lastFrames) >= maxTrackedEInkFrames && len(e.lastFrameOrder) > 0 {
			evict := e.lastFrameOrder[0]
			e.lastFrameOrder = e.lastFrameOrder[1:]
			delete(e.lastFrames, evict)
			delete(e.lastFrameHashes, evict)
			delete(e.lastFrameStates, evict)
			delete(e.lastFrameCounters, evict)
			delete(e.lastDirtyRects, evict)
		}
	}
	e.lastFrameOrder = append(e.lastFrameOrder, frameKey)
	e.lastFrames[frameKey] = img
	e.lastFrameHashes[frameKey] = shortHash
	e.lastDirtyRects[frameKey] = rects
}

// ServePNG handles GET /api/v1/render/frame.png with ETag and If-None-Match support.
func (e *EInkService) ServePNG(w http.ResponseWriter, r *http.Request) {
	opts := e.buildOpts(r)
	pngBytes, _, etag, _, err := e.renderCached(opts)
	if err != nil {
		e.logger.Error("render e-ink failed", "error", err)
		WriteError(w, http.StatusInternalServerError, "render failed")
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if ETagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}

// ClientFirmwareVersion extracts the optional TRMNL client firmware version from query or header.
func ClientFirmwareVersion(r *http.Request) string {
	if r == nil {
		return ""
	}
	if v := strings.TrimSpace(r.URL.Query().Get("fw_version")); v != "" {
		return v
	}
	return strings.TrimSpace(r.Header.Get("X-TRMNL-Version"))
}

// ServeDisplayJSON handles GET /api/v1/display returning TRMNL-compatible metadata.
// Reuses the cached rendered PNG so the subsequent /api/v1/render/frame.png fetch does not re-render.
func (e *EInkService) ServeDisplayJSON(w http.ResponseWriter, r *http.Request) {
	opts := e.buildOpts(r)
	_, curImg, etag, shortHash, err := e.renderCached(opts)
	if err != nil {
		e.logger.Error("render e-ink failed", "error", err)
		WriteError(w, http.StatusInternalServerError, "render failed")
		return
	}
	hostState := opts.HostState
	refresh := ComputeRefreshRate(opts.Now, hostState)
	layout := NormalizeEInkLayout(opts.Layout)
	frameKey := einkFrameKey(opts)

	e.mu.Lock()
	if e.lastFrameStates == nil {
		e.lastFrameStates = make(map[string]string)
	}
	if e.lastFrameCounters == nil {
		e.lastFrameCounters = make(map[string]uint64)
	}
	prevState, hasPrevState := e.lastFrameStates[frameKey]
	stateChanged := hasPrevState && prevState != hostState

	prevImg, hasPrev := e.lastFrames[frameKey]
	prevHash := e.lastFrameHashes[frameKey]
	var fullRefresh bool
	var dirtyRects []DirtyRect
	if !hasPrev || prevImg == nil {
		fullRefresh = stateChanged
		if curImg != nil {
			dirtyRects = ComputeEInkDirtyRects(nil, curImg, layout, true)
		} else {
			dirtyRects = []DirtyRect{{Region: "full", X: 0, Y: 0, W: opts.Width, H: opts.Height}}
		}
		e.lastFrameStates[frameKey] = hostState
		e.rememberFrameLocked(frameKey, curImg, shortHash, dirtyRects)
	} else if shortHash == prevHash && !stateChanged {
		fullRefresh = false
		dirtyRects = []DirtyRect{}
	} else {
		e.lastFrameCounters[frameKey]++
		fullRefresh = stateChanged || (e.lastFrameCounters[frameKey]%10 == 0)
		dirtyRects = ComputeEInkDirtyRects(prevImg, curImg, layout, fullRefresh)
		e.lastFrameStates[frameKey] = hostState
		e.rememberFrameLocked(frameKey, curImg, shortHash, dirtyRects)
	}
	if dirtyRects == nil {
		dirtyRects = []DirtyRect{}
	}
	fw := e.firmwareStore
	e.mu.Unlock()

	resp := DisplayResponse{
		Filename:    "cyberdeck-" + shortHash + ".png",
		ImageURL:    fmt.Sprintf("/api/v1/render/frame.png?w=%d&h=%d&theme=%s&layout=%s", opts.Width, opts.Height, opts.Theme, layout),
		RefreshRate: refresh,
		HostState:   hostState,
		ETag:        etag,
		FullRefresh: fullRefresh,
		DirtyRects:  dirtyRects,
	}
	if fw != nil {
		fw.ApplyDisplayMetadata(&resp, ClientFirmwareVersion(r))
	}

	WriteJSON(w, http.StatusOK, resp)
}
