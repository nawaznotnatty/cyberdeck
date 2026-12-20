package transport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
)

// EInkService encapsulates e-ink query parsing, single-frame render caching,
// ETag/If-None-Match handling, and TRMNL-compatible full-refresh cadence tracking.
type EInkService struct {
	buildOpts func(r *http.Request) EInkOptions
	render    func(opts EInkOptions) ([]byte, string, string, error)
	logger    *slog.Logger

	mu           sync.Mutex
	cachedKey    string
	cachedPNG    []byte
	cachedETag   string
	cachedHash   string
	lastHash     string
	lastState    string
	frameCounter atomic.Uint64
}

// NewEInkService constructs an EInkService. If render is nil, RenderEInkFrameWithMeta is used.
func NewEInkService(
	buildOpts func(r *http.Request) EInkOptions,
	render func(opts EInkOptions) ([]byte, string, string, error),
	logger *slog.Logger,
) *EInkService {
	if render == nil {
		render = RenderEInkFrameWithMeta
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &EInkService{
		buildOpts: buildOpts,
		render:    render,
		logger:    logger,
	}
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
		Width      int
		Height     int
		Theme      string
		Layout     string
		HostState  string
		Minute     string
		Telemetry  any
		AgentTile  any
		Tiles      any
		Approvals  any
		Services   any
		MediaTitle string
	}{
		Width:      opts.Width,
		Height:     opts.Height,
		Theme:      opts.Theme,
		Layout:     opts.Layout,
		HostState:  opts.HostState,
		Minute:     opts.Now.Format("2006-01-02T15:04"),
		Telemetry:  opts.Telemetry,
		AgentTile:  opts.AgentTile,
		Tiles:      opts.Tiles,
		Approvals:  opts.Approvals,
		Services:   opts.Services,
		MediaTitle: opts.MediaTitle,
	}
	raw, _ := json.Marshal(keyObj)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (e *EInkService) renderCached(opts EInkOptions) ([]byte, string, string, error) {
	key := einkCacheKey(opts)
	e.mu.Lock()
	if e.cachedKey == key && len(e.cachedPNG) > 0 {
		png := e.cachedPNG
		etag := e.cachedETag
		hash := e.cachedHash
		e.mu.Unlock()
		return png, etag, hash, nil
	}
	e.mu.Unlock()

	pngBytes, etag, shortHash, err := e.render(opts)
	if err != nil {
		return nil, "", "", err
	}
	e.mu.Lock()
	e.cachedKey = key
	e.cachedPNG = pngBytes
	e.cachedETag = etag
	e.cachedHash = shortHash
	e.mu.Unlock()
	return pngBytes, etag, shortHash, nil
}

// ServePNG handles GET /api/v1/render/frame.png with ETag and If-None-Match support.
func (e *EInkService) ServePNG(w http.ResponseWriter, r *http.Request) {
	opts := e.buildOpts(r)
	pngBytes, etag, _, err := e.renderCached(opts)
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

// ServeDisplayJSON handles GET /api/v1/display returning TRMNL-compatible metadata.
// Reuses the cached rendered PNG so the subsequent /api/v1/render/frame.png fetch does not re-render.
func (e *EInkService) ServeDisplayJSON(w http.ResponseWriter, r *http.Request) {
	opts := e.buildOpts(r)
	_, etag, shortHash, err := e.renderCached(opts)
	if err != nil {
		e.logger.Error("render e-ink failed", "error", err)
		WriteError(w, http.StatusInternalServerError, "render failed")
		return
	}
	hostState := opts.HostState
	refresh := ComputeRefreshRate(opts.Now, hostState)
	fullRefresh := false
	e.mu.Lock()
	stateChanged := e.lastState != "" && e.lastState != hostState
	if shortHash != e.lastHash {
		e.lastHash = shortHash
		if e.frameCounter.Add(1)%10 == 0 {
			fullRefresh = true
		}
	}
	if stateChanged {
		fullRefresh = true
	}
	e.lastState = hostState
	e.mu.Unlock()

	WriteJSON(w, http.StatusOK, map[string]any{
		"filename":        "cyberdeck-" + shortHash + ".png",
		"image_url":       fmt.Sprintf("/api/v1/render/frame.png?w=%d&h=%d&theme=%s&layout=%s", opts.Width, opts.Height, opts.Theme, opts.Layout),
		"refresh_rate":    refresh,
		"host_state":      hostState,
		"etag":            etag,
		"full_refresh":    fullRefresh,
		"reset_firmware":  false,
		"update_firmware": false,
	})
}
