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
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

const maxTrackedEInkFrames = 8

type cachedEInkEntry struct {
	pngBytes []byte
	img      *image.Paletted
	etag     string
	hash     string
}

// EInkService encapsulates e-ink query parsing, bounded multi-slot render caching,
// per-layout dirty-rect diffing, ETag/If-None-Match handling, and TRMNL OTA metadata.
type EInkService struct {
	buildOpts     func(r *http.Request) EInkOptions
	render        func(opts EInkOptions) ([]byte, string, string, error)
	defaultRender bool
	logger        *slog.Logger

	mu                sync.Mutex
	renderCache       map[string]cachedEInkEntry
	renderCacheOrder  []string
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
		renderCache:       make(map[string]cachedEInkEntry),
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
	if r == nil || r.URL == nil {
		return 800, 480, "eink", "hud"
	}
	q := r.URL.Query()
	width, _ = strconv.Atoi(q.Get("w"))
	if width < 240 {
		width = 800
	} else if width > 1600 {
		width = 1600
	}
	height, _ = strconv.Atoi(q.Get("h"))
	if height < 160 {
		height = 480
	} else if height > 1200 {
		height = 1200
	}
	theme = NormalizeEInkTheme(q.Get("theme"))
	layout = NormalizeEInkLayout(q.Get("layout"))
	return width, height, theme, layout
}

// ParseEInkPlaylistTime parses optional simulated time overrides (?at=HH:MM or ?hour=0..23)
// against fallback's date and location.
func ParseEInkPlaylistTime(r *http.Request, fallback time.Time) time.Time {
	if fallback.IsZero() {
		fallback = time.Now()
	}
	if r == nil || r.URL == nil {
		return fallback
	}
	q := r.URL.Query()
	if at := strings.TrimSpace(q.Get("at")); at != "" {
		if parts := strings.Split(at, ":"); len(parts) == 2 && len(parts[0]) <= 2 && len(parts[1]) <= 2 {
			hh, err1 := strconv.Atoi(parts[0])
			mm, err2 := strconv.Atoi(parts[1])
			if err1 == nil && err2 == nil && hh >= 0 && hh <= 23 && mm >= 0 && mm <= 59 {
				return time.Date(fallback.Year(), fallback.Month(), fallback.Day(), hh, mm, 0, 0, fallback.Location())
			}
		}
	}
	if hourStr := strings.TrimSpace(q.Get("hour")); hourStr != "" {
		if hh, err := strconv.Atoi(hourStr); err == nil && hh >= 0 && hh <= 23 {
			return time.Date(fallback.Year(), fallback.Month(), fallback.Day(), hh, 0, 0, 0, fallback.Location())
		}
	}
	return fallback
}

func einkCacheKey(opts EInkOptions) string {
	// e-ink layouts display date and HH:MM clock granularity.
	normTheme := NormalizeEInkTheme(opts.Theme)
	normLayout := NormalizeEInkLayout(opts.Layout)
	resolvedLayout, playlistSlot := resolveEffectiveEInkLayout(opts)
	tel := opts.Telemetry
	tel.Timestamp = time.Time{}
	agentTile := opts.AgentTile
	agentTile.UpdatedAt = time.Time{}
	var tiles map[string]domain.AgentTileStatus
	if len(opts.Tiles) > 0 {
		tiles = make(map[string]domain.AgentTileStatus, len(opts.Tiles))
		for k, v := range opts.Tiles {
			v.UpdatedAt = time.Time{}
			tiles[k] = v
		}
	}
	tally := opts.Tally
	tally.UpdatedAt = time.Time{}
	var activeGlyph *domain.GlyphAnimation
	if opts.ActiveGlyph != nil {
		cp := *opts.ActiveGlyph
		cp.UpdatedAt = time.Time{}
		activeGlyph = &cp
	}
	var activeBeacon *domain.BeaconStatus
	if opts.ActiveBeacon != nil {
		cp := *opts.ActiveBeacon
		cp.StartedAt = time.Time{}
		cp.UpdatedAt = time.Time{}
		activeBeacon = &cp
	}
	keyObj := struct {
		Width          int
		Height         int
		Theme          string
		Layout         string
		ResolvedLayout string
		PlaylistSlot   string
		HostState      string
		Minute         string
		Telemetry      domain.TelemetrySnapshot
		AgentTile      domain.AgentTileStatus
		Tiles          map[string]domain.AgentTileStatus
		Approvals      []domain.ApprovalPrompt
		Services       []EInkServiceStatus
		MediaTitle     string
		InMeeting      bool
		NextMeeting    string
		Tally          domain.TallyState
		ActiveGlyph    *domain.GlyphAnimation
		ActiveBeacon   *domain.BeaconStatus
		SplitFlapRows  []string
		DailyBudget    *domain.DailyAgentBudget
	}{
		Width:          opts.Width,
		Height:         opts.Height,
		Theme:          normTheme,
		Layout:         normLayout,
		ResolvedLayout: resolvedLayout,
		PlaylistSlot:   playlistSlot,
		HostState:      opts.HostState,
		Minute:         opts.Now.Format("2006-01-02T15:04"),
		Telemetry:      tel,
		AgentTile:      agentTile,
		Tiles:          tiles,
		Approvals:      opts.Approvals,
		Services:       opts.Services,
		MediaTitle:     opts.MediaTitle,
		InMeeting:      opts.InMeeting,
		NextMeeting:    opts.NextMeeting,
		Tally:          tally,
		ActiveGlyph:    activeGlyph,
		ActiveBeacon:   activeBeacon,
		SplitFlapRows:  opts.SplitFlapRows,
		DailyBudget:    opts.DailyBudget,
	}
	raw, err := json.Marshal(keyObj)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func einkFrameKey(opts EInkOptions) string {
	resolvedLayout, _ := resolveEffectiveEInkLayout(opts)
	return fmt.Sprintf("%dx%d|%s|%s", opts.Width, opts.Height, NormalizeEInkTheme(opts.Theme), resolvedLayout)
}

func (e *EInkService) prepareRequestOpts(r *http.Request) EInkOptions {
	opts := e.buildOpts(r)
	baseNow := opts.Now
	if baseNow.IsZero() {
		baseNow = time.Now()
	}
	opts.Now = ParseEInkPlaylistTime(r, baseNow)
	opts.Theme = NormalizeEInkTheme(opts.Theme)
	return opts
}

func promoteKey(order []string, key string) []string {
	for i, k := range order {
		if k == key {
			order = append(order[:i], order[i+1:]...)
			break
		}
	}
	return append(order, key)
}

func (e *EInkService) putRenderCacheLocked(key string, entry cachedEInkEntry) {
	if _, exists := e.renderCache[key]; !exists {
		for len(e.renderCache) >= maxTrackedEInkFrames && len(e.renderCacheOrder) > 0 {
			evict := e.renderCacheOrder[0]
			e.renderCacheOrder = e.renderCacheOrder[1:]
			delete(e.renderCache, evict)
		}
	}
	e.renderCacheOrder = promoteKey(e.renderCacheOrder, key)
	e.renderCache[key] = entry
}

func (e *EInkService) renderCached(opts EInkOptions) ([]byte, *image.Paletted, string, string, error) {
	key := einkCacheKey(opts)
	resolvedLayout, _ := resolveEffectiveEInkLayout(opts)
	resolvedKey := ""
	if resolvedLayout != NormalizeEInkLayout(opts.Layout) {
		resolvedOpts := opts
		resolvedOpts.Layout = resolvedLayout
		resolvedKey = einkCacheKey(resolvedOpts)
	}
	e.mu.Lock()
	if key != "" {
		if entry, ok := e.renderCache[key]; ok && len(entry.pngBytes) > 0 {
			e.renderCacheOrder = promoteKey(e.renderCacheOrder, key)
			e.mu.Unlock()
			return entry.pngBytes, entry.img, entry.etag, entry.hash, nil
		}
	}
	if resolvedKey != "" {
		if entry, ok := e.renderCache[resolvedKey]; ok && len(entry.pngBytes) > 0 {
			e.renderCacheOrder = promoteKey(e.renderCacheOrder, resolvedKey)
			e.mu.Unlock()
			return entry.pngBytes, entry.img, entry.etag, entry.hash, nil
		}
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

	entry := cachedEInkEntry{
		pngBytes: pngBytes,
		img:      img,
		etag:     etag,
		hash:     shortHash,
	}
	e.mu.Lock()
	if key != "" {
		e.putRenderCacheLocked(key, entry)
	}
	if resolvedKey != "" {
		e.putRenderCacheLocked(resolvedKey, entry)
	}
	e.mu.Unlock()
	return pngBytes, img, etag, shortHash, nil
}

func (e *EInkService) rememberFrameLocked(frameKey string, img *image.Paletted, shortHash string, rects []DirtyRect) {
	if _, exists := e.lastFrames[frameKey]; !exists {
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
	e.lastFrameOrder = promoteKey(e.lastFrameOrder, frameKey)
	e.lastFrames[frameKey] = img
	e.lastFrameHashes[frameKey] = shortHash
	e.lastDirtyRects[frameKey] = rects
}

// ServePNG handles GET /api/v1/render/frame.png with ETag and If-None-Match support.
func (e *EInkService) ServePNG(w http.ResponseWriter, r *http.Request) {
	opts := e.prepareRequestOpts(r)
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
	opts := e.prepareRequestOpts(r)
	_, curImg, etag, shortHash, err := e.renderCached(opts)
	if err != nil {
		e.logger.Error("render e-ink failed", "error", err)
		WriteError(w, http.StatusInternalServerError, "render failed")
		return
	}
	hostState := opts.HostState
	refresh := ComputeRefreshRate(opts.Now, hostState)
	layout, playlistSlot := resolveEffectiveEInkLayout(opts)
	frameKey := einkFrameKey(opts)

	e.mu.Lock()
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

	imageURL := fmt.Sprintf("/api/v1/render/frame.png?w=%d&h=%d&theme=%s&layout=%s", opts.Width, opts.Height, opts.Theme, layout)
	if r != nil && r.URL != nil {
		q := r.URL.Query()
		if at := strings.TrimSpace(q.Get("at")); at != "" {
			imageURL += "&at=" + url.QueryEscape(at)
		} else if hr := strings.TrimSpace(q.Get("hour")); hr != "" {
			imageURL += "&hour=" + url.QueryEscape(hr)
		}
	}

	resp := DisplayResponse{
		Filename:       "cyberdeck-" + shortHash + ".png",
		ImageURL:       imageURL,
		RefreshRate:    refresh,
		HostState:      hostState,
		ETag:           etag,
		FullRefresh:    fullRefresh,
		DirtyRects:     dirtyRects,
		ResolvedLayout: layout,
		PlaylistSlot:   playlistSlot,
	}
	if fw != nil {
		fw.ApplyDisplayMetadata(&resp, ClientFirmwareVersion(r))
	}

	WriteJSON(w, http.StatusOK, resp)
}
