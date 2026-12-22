package transport

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

// EInkServiceStatus carries a cached Service Radar probe result for the e-ink renderer.
type EInkServiceStatus struct {
	Name      string
	Up        bool
	LatencyMs int64
}

// EInkOptions configures pure-Go paletted PNG dashboard rendering (<= 16 colors, <= 90 KB).
type EInkOptions struct {
	Width         int
	Height        int
	Theme         string // eink | 6color | bw | light | dark
	Layout        string // hud (default) | focus | agent | radar | quad | playlist | auto
	HostState     string // active | locked | sleeping
	Now           time.Time
	Telemetry     domain.TelemetrySnapshot
	AgentTile     domain.AgentTileStatus
	Tiles         map[string]domain.AgentTileStatus
	Approvals     []domain.ApprovalPrompt
	Services      []EInkServiceStatus
	MediaTitle    string
	InMeeting     bool
	NextMeeting   string
	Tally         domain.TallyState
	ActiveGlyph   *domain.GlyphAnimation
	ActiveBeacon  *domain.BeaconStatus
	SplitFlapRows []string
	DailyBudget   *domain.DailyAgentBudget
}

// DirtyRect describes a changed bounding box within a named e-ink layout region.
type DirtyRect struct {
	Region string `json:"region"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	W      int    `json:"w"`
	H      int    `json:"h"`
}

// DisplayResponse models the TRMNL-compatible /api/v1/display JSON payload.
type DisplayResponse struct {
	Filename        string      `json:"filename"`
	ImageURL        string      `json:"image_url"`
	RefreshRate     int         `json:"refresh_rate"`
	HostState       string      `json:"host_state"`
	ETag            string      `json:"etag"`
	FullRefresh     bool        `json:"full_refresh"`
	DirtyRects      []DirtyRect `json:"dirty_rects"`
	ResolvedLayout  string      `json:"resolved_layout,omitempty"`
	PlaylistSlot    string      `json:"playlist_slot,omitempty"`
	ResetFirmware   bool        `json:"reset_firmware"`
	UpdateFirmware  bool        `json:"update_firmware"`
	FirmwareURL     string      `json:"firmware_url,omitempty"`
	FirmwareVersion string      `json:"firmware_version,omitempty"`
	FirmwareSHA256  string      `json:"firmware_sha256,omitempty"`
	FirmwareSize    int64       `json:"firmware_size,omitempty"`
}

// NormalizeEInkLayout returns a valid layout mode, defaulting unknown values to "hud".
func NormalizeEInkLayout(layout string) string {
	switch strings.ToLower(strings.TrimSpace(layout)) {
	case "focus", "agent", "radar", "quad":
		return strings.ToLower(strings.TrimSpace(layout))
	case "playlist", "auto":
		return "playlist"
	default:
		return "hud"
	}
}

// NormalizeEInkTheme returns a valid e-ink theme ("eink", "bw", "light", "dark"),
// mapping "6color" and unknown values to "eink".
func NormalizeEInkTheme(theme string) string {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "bw":
		return "bw"
	case "light":
		return "light"
	case "dark":
		return "dark"
	case "6color", "eink", "":
		return "eink"
	default:
		return "eink"
	}
}

func isCriticalAgentState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "blocked", "error":
		return true
	default:
		return false
	}
}

// ResolveEInkPlaylistLayout deterministically chooses a layout and playlist slot
// based on urgent overrides (pending approvals / critical agents), meetings, and local hour.
func ResolveEInkPlaylistLayout(now time.Time, opts EInkOptions) (layout string, slot string) {
	if now.IsZero() {
		now = time.Now()
	}
	if countPendingApprovals(opts.Approvals) > 0 || isCriticalAgentState(opts.AgentTile.State) {
		return "agent", "urgent"
	}
	for _, t := range opts.Tiles {
		if isCriticalAgentState(t.State) {
			return "agent", "urgent"
		}
	}
	if opts.InMeeting {
		return "focus", "meeting"
	}
	h := now.Hour()
	switch {
	case h >= 5 && h <= 9:
		return "quad", "morning"
	case h >= 10 && h <= 17:
		return "hud", "workday"
	case h >= 18 && h <= 21:
		return "radar", "evening"
	default:
		return "focus", "night"
	}
}

func resolveEffectiveEInkLayout(opts EInkOptions) (resolvedLayout, playlistSlot string) {
	norm := NormalizeEInkLayout(opts.Layout)
	if norm == "playlist" {
		now := opts.Now
		if now.IsZero() {
			now = time.Now()
		}
		return ResolveEInkPlaylistLayout(now, opts)
	}
	return norm, ""
}

// ETagMatches reports whether an HTTP If-None-Match header matches etag (handling weak W/ prefixes and lists).
func ETagMatches(ifNoneMatch, etag string) bool {
	if strings.TrimSpace(ifNoneMatch) == "" || strings.TrimSpace(etag) == "" {
		return false
	}
	norm := func(s string) string {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(s, "W/")
		s = strings.TrimSpace(s)
		s = strings.Trim(s, `"`)
		return s
	}
	want := norm(etag)
	for _, part := range strings.Split(ifNoneMatch, ",") {
		p := strings.TrimSpace(part)
		if p == "*" {
			return true
		}
		if norm(p) == want {
			return true
		}
	}
	return false
}

// RenderEInkFrameWithMeta renders the PNG frame and returns its deterministic SHA-256 ETag and 8-char hash.
func RenderEInkFrameWithMeta(opts EInkOptions) (pngBytes []byte, etag string, shortHash string, err error) {
	_, pngBytes, etag, shortHash, err = renderEInkFrameAll(opts)
	return pngBytes, etag, shortHash, err
}

func renderEInkFrameAll(opts EInkOptions) (img *image.Paletted, pngBytes []byte, etag string, shortHash string, err error) {
	img, err = renderEInkPaletted(opts)
	if err != nil {
		return nil, nil, "", "", err
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, nil, "", "", err
	}
	pngBytes = buf.Bytes()
	sum := sha256.Sum256(pngBytes)
	hx := hex.EncodeToString(sum[:])
	shortHash = hx[:8]
	etag = fmt.Sprintf(`"sha256-%s"`, hx[:16])
	return img, pngBytes, etag, shortHash, nil
}

// ComputeRefreshRate adapts TRMNL/e-ink refresh interval by time-of-day, day-of-week, and host state.
func ComputeRefreshRate(now time.Time, hostState string) int {
	switch strings.ToLower(hostState) {
	case "sleeping":
		return 300
	case "locked":
		return 180
	}
	h := now.Hour()
	if h >= 23 || h < 7 {
		return 180
	}
	wd := now.Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return 90
	}
	return 30
}

// RenderEInkPNG generates a crisp <= 16-color, <= 90 KB monochrome + crimson industrial PNG frame.
func RenderEInkPNG(opts EInkOptions) ([]byte, error) {
	img, err := renderEInkPaletted(opts)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderEInkPaletted(opts EInkOptions) (*image.Paletted, error) {
	w, h := opts.Width, opts.Height
	if w < 240 {
		w = 800
	}
	if w > 1600 {
		w = 1600
	}
	if h < 160 {
		h = 480
	}
	if h > 1200 {
		h = 1200
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	hostState := strings.ToUpper(opts.HostState)
	if hostState == "" {
		hostState = "ACTIVE"
	}

	// Strictly 6-color palette (well under 16-color e-ink limit).
	bgPaper := color.RGBA{R: 244, G: 244, B: 244, A: 255}
	fgInk := color.RGBA{R: 10, G: 10, B: 10, A: 255}
	midDark := color.RGBA{R: 20, G: 20, B: 20, A: 255}
	midGray := color.RGBA{R: 120, G: 120, B: 120, A: 255}
	hairline := color.RGBA{R: 200, G: 200, B: 200, A: 255}
	crimson := color.RGBA{R: 215, G: 25, B: 33, A: 255}

	var pal color.Palette
	bgIdx, fgIdx, trackIdx, borderIdx, accentIdx, mutedIdx := uint8(0), uint8(1), uint8(4), uint8(3), uint8(5), uint8(2)
	switch NormalizeEInkTheme(opts.Theme) {
	case "dark":
		pal = color.Palette{fgInk, bgPaper, midGray, color.RGBA{42, 42, 42, 255}, midDark, crimson}
		bgIdx, fgIdx, borderIdx, trackIdx, accentIdx, mutedIdx = 0, 1, 3, 4, 5, 2
	case "bw":
		pal = color.Palette{bgPaper, fgInk}
		bgIdx, fgIdx, borderIdx, trackIdx, accentIdx, mutedIdx = 0, 1, 1, 0, 1, 1
	default:
		pal = color.Palette{bgPaper, fgInk, midGray, midDark, hairline, crimson}
		bgIdx, fgIdx, borderIdx, trackIdx, accentIdx, mutedIdx = 0, 1, 1, 4, 5, 2
	}

	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	fillRect(img, 0, 0, w, h, bgIdx)
	// Outer Nothing OS hairline frame with corner registration dots.
	strokeRect(img, 12, 12, w-24, h-24, 2, borderIdx)
	fillCircle(img, 24, h-24, 3, borderIdx)
	fillCircle(img, w-24, h-24, 3, borderIdx)

	// Header band with circular crimson status indicator.
	opts.Now = now
	layout, _ := resolveEffectiveEInkLayout(opts)
	headerH := 50
	headerLeft := 14
	headerRight := w - 14
	fillRect(img, headerLeft, 14, w-28, headerH, fgIdx)
	headerAccentIdx := accentIdx
	if headerAccentIdx == fgIdx {
		headerAccentIdx = bgIdx
	}
	fillCircle(img, 34, 39, 6, headerAccentIdx)
	badgeColor := bgIdx
	if hostState == "LOCKED" || hostState == "SLEEPING" {
		badgeColor = headerAccentIdx
	}
	rightLabel := hostState
	if w >= 420 {
		dateStr := strings.ToUpper(now.Format("Mon 02 Jan 2006"))
		rightLabel = hostState + "  " + dateStr
	}
	rightX := w - 28 - len(rightLabel)*12
	if rightX < headerLeft {
		rightX = headerLeft
	}
	leftMaxX := headerRight
	if rightX-8 < leftMaxX {
		leftMaxX = rightX - 8
	}
	titleStr := "CYBERDECK // " + strings.ToUpper(layout)
	drawText5x7Bounded(img, 50, 32, titleStr, 2, bgIdx, headerLeft, leftMaxX)
	renderEInkHeaderBadges(img, opts, 50+len(titleStr)*12, leftMaxX, headerAccentIdx)
	drawText5x7Bounded(img, rightX, 32, rightLabel, 2, badgeColor, headerLeft, headerRight)

	primaryTile := resolvePrimaryAgentTile(opts)
	pendingApprovals := countPendingApprovals(opts.Approvals)

	switch layout {
	case "focus":
		renderEInkFocus(img, w, h, now, opts, primaryTile, pendingApprovals, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx)
	case "agent":
		renderEInkAgent(img, w, h, opts, primaryTile, pendingApprovals, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx)
	case "radar":
		renderEInkRadar(img, w, h, opts, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx)
	case "quad":
		renderEInkQuad(img, w, h, now, opts, primaryTile, pendingApprovals, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx)
	default:
		renderEInkHUD(img, w, h, now, opts, primaryTile, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx)
	}

	return img, nil
}

type einkRegion struct {
	name string
	rect image.Rectangle
}

func einkLayoutRegions(w, h int, layout string) []einkRegion {
	switch NormalizeEInkLayout(layout) {
	case "focus":
		pitch := 18
		if w < 640 {
			pitch = 10
		}
		divY := 98 + 7*pitch + 28
		return []einkRegion{
			{name: "header", rect: image.Rect(14, 14, w-14, 64)},
			{name: "clock", rect: image.Rect(14, 64, w-14, divY)},
			{name: "agent", rect: image.Rect(14, divY, w-14, h-14)},
		}
	case "agent":
		footY := h - 62
		if footY < 86 {
			footY = 86
		}
		regions := []einkRegion{
			{name: "header", rect: image.Rect(14, 14, w-14, 64)},
			{name: "agent-0", rect: image.Rect(14, 86, w-14, 186)},
			{name: "agent-1", rect: image.Rect(14, 186, w-14, 286)},
			{name: "agent-2", rect: image.Rect(14, 286, w-14, 386)},
		}
		if footY > 386 {
			regions = append(regions, einkRegion{name: "agent-extra", rect: image.Rect(14, 386, w-14, footY)})
		}
		regions = append(regions, einkRegion{name: "approvals", rect: image.Rect(14, footY, w-14, h-14)})
		return regions
	case "radar":
		divX := w / 2
		return []einkRegion{
			{name: "header", rect: image.Rect(14, 14, w-14, 64)},
			{name: "telemetry", rect: image.Rect(14, 64, divX, h-14)},
			{name: "services", rect: image.Rect(divX, 64, w-14, h-14)},
		}
	case "quad":
		q1, q2, q3, q4 := quadBoxes(w, h)
		return []einkRegion{
			{name: "header", rect: image.Rect(14, 14, w-14, 64)},
			{name: "q1", rect: q1},
			{name: "q2", rect: q2},
			{name: "q3", rect: q3},
			{name: "q4", rect: q4},
		}
	default:
		footY := h - 108
		if footY < 84 {
			footY = 84
		}
		divX := w/2 - 28
		if w < 600 {
			return []einkRegion{
				{name: "header", rect: image.Rect(14, 14, w-14, 64)},
				{name: "clock", rect: image.Rect(14, 64, w-14, footY)},
				{name: "telemetry", rect: image.Rect(14, 64, w-14, footY)},
				{name: "footer", rect: image.Rect(14, footY, w-14, h-14)},
			}
		}
		return []einkRegion{
			{name: "header", rect: image.Rect(14, 14, w-14, 64)},
			{name: "clock", rect: image.Rect(14, 64, divX, footY)},
			{name: "telemetry", rect: image.Rect(divX, 64, w-14, footY)},
			{name: "footer", rect: image.Rect(14, footY, w-14, h-14)},
		}
	}
}

func palettesEqual(a, b color.Palette) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		r1, g1, b1, a1 := a[i].RGBA()
		r2, g2, b2, a2 := b[i].RGBA()
		if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
			return false
		}
	}
	return true
}

// ComputeEInkDirtyRects computes tight per-region bounding boxes between prev and cur paletted frames.
func ComputeEInkDirtyRects(prev, cur *image.Paletted, layout string, fullRefresh bool) []DirtyRect {
	if cur == nil {
		return []DirtyRect{}
	}
	curB := cur.Bounds()
	if curB.Empty() {
		return []DirtyRect{}
	}
	if fullRefresh || prev == nil || prev.Bounds() != curB || !palettesEqual(prev.Palette, cur.Palette) {
		return []DirtyRect{{
			Region: "full",
			X:      curB.Min.X,
			Y:      curB.Min.Y,
			W:      curB.Dx(),
			H:      curB.Dy(),
		}}
	}

	regions := einkLayoutRegions(curB.Dx(), curB.Dy(), layout)
	rects := []DirtyRect{}
	for _, reg := range regions {
		clipped := reg.rect.Add(curB.Min).Intersect(curB)
		if clipped.Empty() {
			continue
		}
		found := false
		minX, minY := clipped.Max.X, clipped.Max.Y
		maxX, maxY := clipped.Min.X, clipped.Min.Y
		for y := clipped.Min.Y; y < clipped.Max.Y; y++ {
			for x := clipped.Min.X; x < clipped.Max.X; x++ {
				if prev.ColorIndexAt(x, y) != cur.ColorIndexAt(x, y) {
					if !found {
						found = true
						minX, maxX = x, x
						minY, maxY = y, y
					} else {
						if x < minX {
							minX = x
						}
						if x > maxX {
							maxX = x
						}
						if y < minY {
							minY = y
						}
						if y > maxY {
							maxY = y
						}
					}
				}
			}
		}
		if found {
			rects = append(rects, DirtyRect{
				Region: reg.name,
				X:      minX,
				Y:      minY,
				W:      maxX - minX + 1,
				H:      maxY - minY + 1,
			})
		}
	}
	return rects
}

func resolvePrimaryAgentTile(opts EInkOptions) domain.AgentTileStatus {
	if opts.AgentTile.State != "" || opts.AgentTile.Message != "" || opts.AgentTile.AgentName != "" {
		return opts.AgentTile
	}
	keys := sortedTileKeys(opts.Tiles)
	if len(keys) > 0 {
		return opts.Tiles[keys[0]]
	}
	return domain.AgentTileStatus{State: "idle", Message: "SYSTEM NOMINAL"}
}

func sortedTileKeys(tiles map[string]domain.AgentTileStatus) []string {
	keys := make([]string, 0, len(tiles))
	for k := range tiles {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func countPendingApprovals(approvals []domain.ApprovalPrompt) int {
	n := 0
	for _, a := range approvals {
		if a.Status == "" || a.Status == "pending" {
			n++
		}
	}
	return n
}

func fmtRateCompact(bps float64) string {
	if bps < 0 || math.IsNaN(bps) {
		return "0K"
	}
	if bps >= 1024*1024 {
		return fmt.Sprintf("%.1fM", bps/(1024*1024))
	}
	return fmt.Sprintf("%.0fK", bps/1024)
}

func truncateASCII(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n])
}

func renderEInkHUD(img *image.Paletted, w, h int, now time.Time, opts EInkOptions, agentTile domain.AgentTileStatus, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx uint8) {
	// Subtle vertical dashed divider between clock and telemetry columns.
	divX := w/2 - 28
	footY := h - 108
	if footY < 84 {
		footY = 84
	}
	if w >= 600 {
		drawDashedVLine(img, divX, 82, footY-96, 6, 6, trackIdx)
	}

	// Large Nothing OS circular-dot matrix clock on left.
	clockStr := now.Format("15:04")
	clockPitch := 10
	clockRad := 4
	if w < 600 {
		clockPitch = 6
		clockRad = 2
	}
	drawRoundClock5x7(img, 38, 108, clockStr, clockPitch, clockRad, fgIdx, accentIdx)
	// Sub-clock crimson indicator dot + short rule + uptime + network rate.
	subY := 108 + clockPitch*7 + 22
	fillCircle(img, 42, subY+3, 4, accentIdx)
	drawDashedHLine(img, 54, subY+3, 180, 5, 5, borderIdx)
	upH := opts.Telemetry.UptimeSec / 3600
	upM := (opts.Telemetry.UptimeSec % 3600) / 60
	drawText5x7(img, 38, subY+20, fmt.Sprintf("UP %02dH %02dM  LOAD %.2f", upH, upM, opts.Telemetry.Load1), 2, mutedIdx)
	netStr := fmt.Sprintf("RX %s  TX %s", fmtRateCompact(opts.Telemetry.NetRxBps), fmtRateCompact(opts.Telemetry.NetTxBps))
	drawText5x7(img, 38, subY+46, netStr, 2, mutedIdx)

	// Segmented 20-dot Nothing OS telemetry column on right.
	barX := w/2 - 8
	barW := w - barX - 36
	if barW < 180 {
		barX = 36
		barW = w - 72
	}
	type meter struct {
		label string
		val   float64
		text  string
	}
	meters := []meter{
		{"CPU", clampPct(opts.Telemetry.CPUPercent), fmt.Sprintf("%3.0f%%  %2.0fC", clampPct(opts.Telemetry.CPUPercent), opts.Telemetry.CPUTempC)},
		{"RAM", clampPct(opts.Telemetry.MemPercent), fmt.Sprintf("%3.0f%%", clampPct(opts.Telemetry.MemPercent))},
		{"GPU", clampPct(opts.Telemetry.GPUPercent), fmt.Sprintf("%3.0f%%  %2.0fC", clampPct(opts.Telemetry.GPUPercent), opts.Telemetry.GPUTempC)},
		{"DSK", clampPct(opts.Telemetry.DiskPercent), fmt.Sprintf("%3.0f%%", clampPct(opts.Telemetry.DiskPercent))},
	}
	if opts.Telemetry.HasBattery {
		chg := ""
		if opts.Telemetry.BatteryCharge {
			chg = "+"
		}
		meters = append(meters, meter{"BAT", clampPct(opts.Telemetry.BatteryPct), fmt.Sprintf("%3.0f%%%s", clampPct(opts.Telemetry.BatteryPct), chg)})
	}

	y := 92
	for _, m := range meters {
		drawText5x7(img, barX, y, m.label, 2, fgIdx)
		drawText5x7(img, barX+barW-len(m.text)*12, y, m.text, 2, fgIdx)
		y += 26
		barColor := fgIdx
		if m.label == "BAT" {
			if m.val <= 20 {
				barColor = accentIdx
			}
		} else if m.val >= 85 {
			barColor = accentIdx
		}
		drawSegmentedDots(img, barX, y, barW, 20, m.val, barColor, trackIdx)
		y += 30
	}

	// Bottom Agent Status & Media strip with dashed Nothing OS divider.
	drawDashedHLine(img, 30, footY, w-60, 6, 5, borderIdx)
	agentState := strings.ToUpper(agentTile.State)
	if agentState == "" {
		agentState = "IDLE"
	}
	agentMsg := truncateASCII(agentTile.Message, 40)
	if agentMsg == "" {
		agentMsg = "SYSTEM NOMINAL"
	}
	stateColor := mutedIdx
	if agentState == "RUNNING" || agentState == "BLOCKED" || agentState == "ERROR" {
		stateColor = accentIdx
	}
	fillCircle(img, 36, footY+27, 6, stateColor)
	maxTextX := renderEInkHUDFooterExtras(img, w, footY, opts, fgIdx, mutedIdx, trackIdx, accentIdx)
	drawText5x7Bounded(img, 52, footY+20, "AGENT: "+agentState+"  //  "+strings.ToUpper(agentMsg), 2, fgIdx, 30, maxTextX)

	if opts.ActiveBeacon == nil {
		mediaLine := truncateASCII(opts.MediaTitle, 48)
		if mediaLine == "" {
			mediaLine = "NO ACTIVE MEDIA"
		}
		drawText5x7Bounded(img, 30, footY+52, "MEDIA: "+strings.ToUpper(mediaLine), 2, mutedIdx, 30, maxTextX)
	}
}

func renderEInkFocus(img *image.Paletted, w, h int, now time.Time, opts EInkOptions, tile domain.AgentTileStatus, pendingApprovals int, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx uint8) {
	clockStr := now.Format("15:04")
	pitch := 18
	rad := 7
	if w < 640 {
		pitch = 10
		rad = 4
	}
	clockW := 5*6*pitch - pitch
	cx := (w - clockW) / 2
	if cx < 24 {
		cx = 24
	}
	drawRoundClock5x7(img, cx, 98, clockStr, pitch, rad, fgIdx, accentIdx)
	renderEInkFocusExtras(img, w, opts, accentIdx)

	divY := 98 + 7*pitch + 28
	drawDashedHLine(img, 36, divY, w-72, 6, 5, borderIdx)

	name := strings.ToUpper(truncateASCII(tile.AgentName, 20))
	if name == "" {
		name = "PRIMARY AGENT"
	}
	state := strings.ToUpper(tile.State)
	if state == "" {
		state = "IDLE"
	}
	dotCol := mutedIdx
	if state == "RUNNING" || state == "BLOCKED" || state == "ERROR" {
		dotCol = accentIdx
	}
	fillCircle(img, 46, divY+34, 7, dotCol)
	drawText5x7(img, 64, divY+26, name+" // "+state, 2, fgIdx)
	if pendingApprovals > 0 {
		apLabel := fmt.Sprintf("APPROVALS: %d", pendingApprovals)
		drawText5x7(img, w-36-len(apLabel)*12, divY+26, apLabel, 2, accentIdx)
	}

	meta := strings.TrimSpace(strings.Join(nonEmpty(tile.Model, tile.CurrentTool, tile.Branch), "  /  "))
	if meta == "" {
		meta = truncateASCII(tile.Message, 52)
	}
	if meta == "" {
		meta = "AWAITING TASK"
	}
	drawText5x7(img, 40, divY+62, truncateASCII(strings.ToUpper(meta), 54), 2, mutedIdx)
	drawSegmentedDots(img, 40, divY+96, w-80, 24, clampPct(float64(tile.Progress)), dotCol, trackIdx)
	if len(tile.Steps) > 0 {
		last := tile.Steps[len(tile.Steps)-1]
		drawText5x7(img, 40, divY+132, "STEP: "+truncateASCII(strings.ToUpper(last.Label), 46), 2, fgIdx)
	}
	_ = h
	_ = opts
}

func renderEInkAgent(img *image.Paletted, w, h int, opts EInkOptions, fallback domain.AgentTileStatus, pendingApprovals int, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx uint8) {
	keys := sortedTileKeys(opts.Tiles)
	tiles := make([]domain.AgentTileStatus, 0, 3)
	for _, k := range keys {
		tiles = append(tiles, opts.Tiles[k])
		if len(tiles) == 3 {
			break
		}
	}
	if len(tiles) == 0 && len(opts.SplitFlapRows) == 0 {
		tiles = append(tiles, fallback)
	}

	y := 86
	for _, t := range tiles {
		rowH := 100
		if y+rowH > h-72 {
			break
		}
		strokeRect(img, 28, y, w-56, rowH-8, 2, borderIdx)
		st := strings.ToUpper(t.State)
		if st == "" {
			st = "IDLE"
		}
		dotCol := mutedIdx
		if st == "RUNNING" || st == "BLOCKED" || st == "ERROR" {
			dotCol = accentIdx
		}
		title := t.AgentName
		if title == "" {
			title = t.TileID
		}
		if title == "" {
			title = "AGENT-1"
		}
		fillCircle(img, 48, y+24, 6, dotCol)
		drawText5x7(img, 64, y+17, truncateASCII(strings.ToUpper(title), 18)+" // "+st, 2, fgIdx)
		pctTxt := fmt.Sprintf("%3d%%", t.Progress)
		drawText5x7(img, w-44-len(pctTxt)*12, y+17, pctTxt, 2, fgIdx)

		sub := t.CurrentTool
		if sub == "" {
			sub = t.Message
		}
		if sub == "" {
			sub = "NOMINAL"
		}
		drawText5x7(img, 44, y+44, truncateASCII(strings.ToUpper(sub), 44), 2, mutedIdx)
		drawSegmentedDots(img, 44, y+68, w-88, 20, clampPct(float64(t.Progress)), dotCol, trackIdx)
		y += rowH
	}

	footY := h - 62
	if footY < 86 {
		footY = 86
	}
	renderEInkAgentExtras(img, w, h, y, opts, fgIdx, borderIdx, trackIdx, accentIdx)
	drawDashedHLine(img, 28, footY, w-56, 6, 5, borderIdx)
	apCol := mutedIdx
	if pendingApprovals > 0 {
		apCol = accentIdx
	}
	fillCircle(img, 40, footY+26, 5, apCol)
	drawText5x7(img, 54, footY+19, fmt.Sprintf("APPROVAL QUEUE: %d PENDING", pendingApprovals), 2, apCol)
}

func renderEInkRadar(img *image.Paletted, w, h int, opts EInkOptions, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx uint8) {
	colW := w/2 - 44
	// Left column: dense system telemetry + temps + net + uptime.
	y := 88
	drawText5x7(img, 32, y, "SYSTEM TELEMETRY", 2, fgIdx)
	y += 28
	rows := []struct {
		lbl string
		pct float64
		val string
	}{
		{"CPU", clampPct(opts.Telemetry.CPUPercent), fmt.Sprintf("%3.0f%% %2.0fC", clampPct(opts.Telemetry.CPUPercent), opts.Telemetry.CPUTempC)},
		{"RAM", clampPct(opts.Telemetry.MemPercent), fmt.Sprintf("%3.0f%%", clampPct(opts.Telemetry.MemPercent))},
		{"GPU", clampPct(opts.Telemetry.GPUPercent), fmt.Sprintf("%3.0f%% %2.0fC", clampPct(opts.Telemetry.GPUPercent), opts.Telemetry.GPUTempC)},
		{"DSK", clampPct(opts.Telemetry.DiskPercent), fmt.Sprintf("%3.0f%%", clampPct(opts.Telemetry.DiskPercent))},
	}
	for _, r := range rows {
		drawText5x7(img, 32, y, r.lbl, 2, fgIdx)
		drawText5x7(img, 32+colW-len(r.val)*12, y, r.val, 2, fgIdx)
		y += 22
		barCol := fgIdx
		if r.pct >= 85 {
			barCol = accentIdx
		}
		drawSegmentedDots(img, 32, y, colW, 14, r.pct, barCol, trackIdx)
		y += 26
	}
	upH := opts.Telemetry.UptimeSec / 3600
	upM := (opts.Telemetry.UptimeSec % 3600) / 60
	divX := w / 2
	drawText5x7(img, 32, y+8, fmt.Sprintf("FAN %dRPM  UP %02dH%02dM", opts.Telemetry.FanRPM, upH, upM), 2, mutedIdx)
	drawText5x7(img, 32, y+34, fmt.Sprintf("RX %s  TX %s", fmtRateCompact(opts.Telemetry.NetRxBps), fmtRateCompact(opts.Telemetry.NetTxBps)), 2, mutedIdx)
	renderEInkRadarCoreMatrix(img, divX, y+60, h, opts.Telemetry.CPUCores, fgIdx, trackIdx, accentIdx)

	drawDashedVLine(img, divX, 82, h-120, 6, 6, borderIdx)

	// Right column: Service Radar probe statuses.
	rx := divX + 20
	sy := 88
	drawText5x7(img, rx, sy, "SERVICE RADAR", 2, fgIdx)
	sy += 32
	if len(opts.Services) == 0 {
		drawText5x7(img, rx, sy, "NO PROBES CACHED", 2, mutedIdx)
	} else {
		for i, svc := range opts.Services {
			if i >= 8 || sy > h-64 {
				break
			}
			col := fgIdx
			tag := "UP"
			if !svc.Up {
				col = accentIdx
				tag = "DN"
			}
			fillCircle(img, rx+6, sy+7, 5, col)
			drawText5x7(img, rx+20, sy, truncateASCII(strings.ToUpper(svc.Name), 14), 2, fgIdx)
			statusTxt := fmt.Sprintf("%s %dms", tag, svc.LatencyMs)
			drawText5x7(img, w-30-len(statusTxt)*12, sy, statusTxt, 2, col)
			sy += 34
		}
	}
}

func nonEmpty(vals ...string) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return out
}

func fillCircle(img *image.Paletted, cx, cy, r int, idx uint8) {
	b := img.Bounds()
	r2 := r * r
	for dy := -r; dy <= r; dy++ {
		yy := cy + dy
		if yy < b.Min.Y || yy >= b.Max.Y {
			continue
		}
		for dx := -r; dx <= r; dx++ {
			xx := cx + dx
			if xx < b.Min.X || xx >= b.Max.X {
				continue
			}
			if dx*dx+dy*dy <= r2 {
				img.SetColorIndex(xx, yy, idx)
			}
		}
	}
}

func drawDashedHLine(img *image.Paletted, x, y, width, dash, gap int, idx uint8) {
	for dx := 0; dx < width; dx += dash + gap {
		seg := dash
		if dx+seg > width {
			seg = width - dx
		}
		fillRect(img, x+dx, y, seg, 2, idx)
	}
}

func drawDashedVLine(img *image.Paletted, x, y, height, dash, gap int, idx uint8) {
	for dy := 0; dy < height; dy += dash + gap {
		seg := dash
		if dy+seg > height {
			seg = height - dy
		}
		fillRect(img, x, y+dy, 2, seg, idx)
	}
}

func drawSegmentedDots(img *image.Paletted, x, y, width, count int, pct float64, fgIdx, dimIdx uint8) {
	if count <= 0 {
		return
	}
	lit := int(math.Round(pct / 100.0 * float64(count)))
	step := float64(width) / float64(count)
	rad := int(math.Min(6, step*0.34))
	if rad < 2 {
		rad = 2
	}
	cy := y + rad + 1
	for i := 0; i < count; i++ {
		cx := x + int(math.Round((float64(i)+0.5)*step))
		col := dimIdx
		if i < lit {
			col = fgIdx
		}
		fillCircle(img, cx, cy, rad, col)
	}
}

func drawRoundClock5x7(img *image.Paletted, x, y int, text string, pitch, rad int, fgIdx, colonIdx uint8) {
	cx := x
	for _, r := range strings.ToUpper(text) {
		g, ok := font5x7[r]
		if !ok {
			g = font5x7[' ']
		}
		dotCol := fgIdx
		if r == ':' {
			dotCol = colonIdx
		}
		for row := 0; row < 7; row++ {
			bits := g[row]
			for col := 0; col < 5; col++ {
				if (bits>>(4-col))&1 == 1 {
					fillCircle(img, cx+col*pitch+pitch/2, y+row*pitch+pitch/2, rad, dotCol)
				}
			}
		}
		cx += 6 * pitch
	}
}

func clampPct(v float64) float64 {
	if v < 0 || math.IsNaN(v) {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func fillRect(img *image.Paletted, x, y, w, h int, idx uint8) {
	b := img.Bounds()
	for yy := y; yy < y+h; yy++ {
		if yy < b.Min.Y || yy >= b.Max.Y {
			continue
		}
		for xx := x; xx < x+w; xx++ {
			if xx < b.Min.X || xx >= b.Max.X {
				continue
			}
			img.SetColorIndex(xx, yy, idx)
		}
	}
}

func strokeRect(img *image.Paletted, x, y, w, h, thick int, idx uint8) {
	fillRect(img, x, y, w, thick, idx)
	fillRect(img, x, y+h-thick, w, thick, idx)
	fillRect(img, x, y, thick, h, idx)
	fillRect(img, x+w-thick, y, thick, h, idx)
}

func drawText5x7(img *image.Paletted, x, y int, text string, scale int, idx uint8) {
	cx := x
	for _, r := range strings.ToUpper(text) {
		g, ok := font5x7[r]
		if !ok {
			g = font5x7[' ']
		}
		for row := 0; row < 7; row++ {
			bits := g[row]
			for col := 0; col < 5; col++ {
				if (bits>>(4-col))&1 == 1 {
					fillRect(img, cx+col*scale, y+row*scale, scale, scale, idx)
				}
			}
		}
		cx += 6 * scale
	}
}

func drawText5x7Bounded(img *image.Paletted, x, y int, text string, scale int, idx uint8, minX, maxX int) {
	if scale <= 0 {
		return
	}
	cx := x
	glyphW := 5 * scale
	for _, r := range strings.ToUpper(text) {
		if cx+glyphW > maxX {
			break
		}
		if cx >= minX {
			g, ok := font5x7[r]
			if !ok {
				g = font5x7[' ']
			}
			for row := 0; row < 7; row++ {
				bits := g[row]
				for col := 0; col < 5; col++ {
					if (bits>>(4-col))&1 == 1 {
						fillRect(img, cx+col*scale, y+row*scale, scale, scale, idx)
					}
				}
			}
		}
		cx += 6 * scale
	}
}

// Crisp embedded 5x7 dot-matrix bitmap font (zero external dependencies).
var font5x7 = map[rune][7]uint8{
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3': {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x11, 0x19, 0x15, 0x13, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	':': {0x00, 0x04, 0x04, 0x00, 0x04, 0x04, 0x00},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'+': {0x00, 0x04, 0x04, 0x1F, 0x04, 0x04, 0x00},
	'/': {0x01, 0x01, 0x02, 0x04, 0x08, 0x10, 0x10},
	'%': {0x18, 0x19, 0x02, 0x04, 0x08, 0x13, 0x03},
	'>': {0x10, 0x08, 0x04, 0x02, 0x04, 0x08, 0x10},
	'<': {0x02, 0x04, 0x08, 0x10, 0x08, 0x04, 0x02},
	'=': {0x00, 0x00, 0x1F, 0x00, 0x1F, 0x00, 0x00},
	'_': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F},
	'[': {0x0E, 0x08, 0x08, 0x08, 0x08, 0x08, 0x0E},
	']': {0x0E, 0x02, 0x02, 0x02, 0x02, 0x02, 0x0E},
	'$': {0x04, 0x0F, 0x14, 0x0E, 0x05, 0x1E, 0x04},
	'!': {0x04, 0x04, 0x04, 0x04, 0x04, 0x00, 0x04},
	',': {0x00, 0x00, 0x00, 0x00, 0x04, 0x04, 0x08},
	'*': {0x00, 0x15, 0x0E, 0x1F, 0x0E, 0x15, 0x00},
}
