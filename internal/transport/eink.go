package transport

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"time"

	"github.com/cyberdeck-app/cyberdeck/internal/domain"
)

// EInkOptions configures pure-Go paletted PNG dashboard rendering (<= 16 colors, <= 90 KB).
type EInkOptions struct {
	Width      int
	Height     int
	Theme      string // eink | light | dark
	HostState  string // active | locked | sleeping
	Now        time.Time
	Telemetry  domain.TelemetrySnapshot
	AgentTile  domain.AgentTileStatus
	MediaTitle string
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
	if opts.Theme == "dark" {
		pal = color.Palette{fgInk, bgPaper, midGray, color.RGBA{42, 42, 42, 255}, midDark, crimson}
		bgIdx, fgIdx, borderIdx, trackIdx, accentIdx, mutedIdx = 0, 1, 3, 4, 5, 2
	} else {
		pal = color.Palette{bgPaper, fgInk, midGray, midDark, hairline, crimson}
		bgIdx, fgIdx, borderIdx, trackIdx, accentIdx, mutedIdx = 0, 1, 1, 4, 5, 2
	}

	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	fillRect(img, 0, 0, w, h, bgIdx)
	// Outer hairline frame.
	strokeRect(img, 12, 12, w-24, h-24, 2, borderIdx)

	// Header band.
	headerH := 48
	fillRect(img, 14, 14, w-28, headerH, fgIdx)
	drawText5x7(img, 28, 30, "CYBERDECK // HUD", 2, bgIdx)
	badgeColor := bgIdx
	if hostState == "LOCKED" || hostState == "SLEEPING" {
		badgeColor = accentIdx
	}
	dateStr := strings.ToUpper(now.Format("Mon 02 Jan 2006"))
	rightLabel := hostState + "  " + dateStr
	drawText5x7(img, w-28-len(rightLabel)*12, 30, rightLabel, 2, badgeColor)

	// Large dot-matrix clock on left.
	clockStr := now.Format("15:04")
	clockScale := 9
	if w < 600 {
		clockScale = 5
	}
	drawText5x7(img, 36, 94, clockStr, clockScale, fgIdx)
	// Sub-clock crimson accent bar + uptime.
	fillRect(img, 36, 94+clockScale*8+10, 84, 6, accentIdx)
	upH := opts.Telemetry.UptimeSec / 3600
	upM := (opts.Telemetry.UptimeSec % 3600) / 60
	drawText5x7(img, 36, 94+clockScale*8+28, fmt.Sprintf("UP %02dH %02dM  LOAD %.2f", upH, upM, opts.Telemetry.Load1), 2, mutedIdx)

	// Telemetry bar column on right.
	barX := w/2 - 10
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
		y += 22
		fillRect(img, barX, y, barW, 18, trackIdx)
		strokeRect(img, barX, y, barW, 18, 1, borderIdx)
		fillW := int(math.Round(float64(barW-2) * m.val / 100.0))
		barColor := fgIdx
		if m.val >= 85 {
			barColor = accentIdx
		}
		if fillW > 0 {
			fillRect(img, barX+1, y+1, fillW, 16, barColor)
		}
		y += 34
	}

	// Bottom Agent Status & Media strip.
	footY := h - 110
	fillRect(img, 28, footY, w-56, 2, borderIdx)
	agentState := strings.ToUpper(opts.AgentTile.State)
	if agentState == "" {
		agentState = "IDLE"
	}
	agentMsg := opts.AgentTile.Message
	if agentMsg == "" {
		agentMsg = "SYSTEM NOMINAL"
	}
	if len(agentMsg) > 40 {
		agentMsg = agentMsg[:40]
	}
	stateColor := fgIdx
	if agentState == "BLOCKED" || agentState == "ERROR" {
		stateColor = accentIdx
	}
	fillRect(img, 28, footY+18, 12, 14, stateColor)
	drawText5x7(img, 50, footY+18, "AGENT: "+agentState+"  //  "+strings.ToUpper(agentMsg), 2, fgIdx)

	mediaLine := opts.MediaTitle
	if mediaLine == "" {
		mediaLine = "NO ACTIVE MEDIA"
	}
	if len(mediaLine) > 48 {
		mediaLine = mediaLine[:48]
	}
	drawText5x7(img, 28, footY+52, "MEDIA: "+strings.ToUpper(mediaLine), 2, mutedIdx)

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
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

// Crisp embedded 5x7 dot-matrix bitmap font (zero external dependencies).
var font5x7 = map[rune][7]uint8{
	' ':  {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
	'0':  {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1':  {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2':  {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3':  {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4':  {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5':  {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6':  {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7':  {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8':  {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9':  {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'A':  {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B':  {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C':  {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D':  {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E':  {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F':  {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G':  {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H':  {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I':  {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J':  {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K':  {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L':  {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M':  {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N':  {0x11, 0x11, 0x19, 0x15, 0x13, 0x11, 0x11},
	'O':  {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P':  {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q':  {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R':  {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S':  {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T':  {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U':  {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V':  {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W':  {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X':  {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y':  {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z':  {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	':':  {0x00, 0x04, 0x04, 0x00, 0x04, 0x04, 0x00},
	'.':  {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C},
	'-':  {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'+':  {0x00, 0x04, 0x04, 0x1F, 0x04, 0x04, 0x00},
	'/':  {0x01, 0x01, 0x02, 0x04, 0x08, 0x10, 0x10},
	'%':  {0x18, 0x19, 0x02, 0x04, 0x08, 0x13, 0x03},
	'>':  {0x10, 0x08, 0x04, 0x02, 0x04, 0x08, 0x10},
	'<':  {0x02, 0x04, 0x08, 0x10, 0x08, 0x04, 0x02},
	'=':  {0x00, 0x00, 0x1F, 0x00, 0x1F, 0x00, 0x00},
	'_':  {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F},
}
