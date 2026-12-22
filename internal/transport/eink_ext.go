package transport

import (
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

func renderEInkHeaderBadges(img *image.Paletted, w int, opts EInkOptions, leftEndX, rightStartX int, accentIdx uint8) {
	maxX := rightStartX
	if opts.InMeeting && opts.Tally.OnAir {
		const meetText = "[IN MEETING]"
		const airText = "ON AIR"
		// Check if both fit comfortably at scale 2 (pitch 12px/char).
		meetBx2 := leftEndX + 12
		airBx2 := meetBx2 + len(meetText)*12 + 14
		if airBx2+16+len(airText)*12 <= maxX {
			drawText5x7Bounded(img, meetBx2, 32, meetText, 2, accentIdx, 14, maxX)
			fillCircle(img, airBx2+5, 39, 5, accentIdx)
			drawText5x7Bounded(img, airBx2+16, 32, airText, 2, accentIdx, 14, maxX)
			return
		}
		// Scale 1 (6px/char) fits both "[IN MEETING]" and "ON AIR" on w=800 without exceeding leftMaxX.
		meetBx1 := leftEndX + 10
		airBx1 := meetBx1 + len(meetText)*6 + 10
		if airBx1+10+len(airText)*6 <= maxX {
			drawText5x7Bounded(img, meetBx1, 35, meetText, 1, accentIdx, 14, maxX)
			fillCircle(img, airBx1+3, 38, 3, accentIdx)
			drawText5x7Bounded(img, airBx1+9, 35, airText, 1, accentIdx, 14, maxX)
			return
		}
	}
	if opts.InMeeting {
		badge := "[IN MEETING]"
		bx := leftEndX + 12
		if bx+len(badge)*12 <= maxX {
			drawText5x7Bounded(img, bx, 32, badge, 2, accentIdx, 14, maxX)
			leftEndX = bx + len(badge)*12
		} else if bx+len(badge)*6 <= maxX {
			drawText5x7Bounded(img, bx, 35, badge, 1, accentIdx, 14, maxX)
			leftEndX = bx + len(badge)*6
		}
	}
	if opts.Tally.OnAir {
		bx := leftEndX + 14
		if bx+16+6*12 <= maxX {
			fillCircle(img, bx+5, 39, 5, accentIdx)
			drawText5x7Bounded(img, bx+16, 32, "ON AIR", 2, accentIdx, 14, maxX)
		} else if bx+10+6*6 <= maxX {
			fillCircle(img, bx+3, 38, 3, accentIdx)
			drawText5x7Bounded(img, bx+9, 35, "ON AIR", 1, accentIdx, 14, maxX)
		}
	}
	_ = w
}

func renderEInkHUDFooterExtras(img *image.Paletted, w, footY int, opts EInkOptions, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx uint8) int {
	maxTextX := w - 28
	if opts.ActiveGlyph != nil && len(opts.ActiveGlyph.Frames) > 0 {
		gx := w - 82
		gy := footY + 18
		if gx > 200 {
			drawEInkGlyph16(img, gx, gy, opts.ActiveGlyph.Frames[0], 4, fgIdx, trackIdx, accentIdx)
			maxTextX = gx - 12
		}
	}

	if opts.ActiveBeacon != nil {
		st := strings.ToUpper(strings.TrimSpace(opts.ActiveBeacon.State))
		if st == "" {
			st = "IDLE"
		}
		col := mutedIdx
		if st == "FAIL" || st == "RUNNING" {
			col = accentIdx
		}
		cmd := truncateASCII(strings.ToUpper(opts.ActiveBeacon.Command), 28)
		line := "BEACON: " + st
		if cmd != "" {
			line += " // " + cmd
		}
		fillCircle(img, 36, footY+59, 5, col)
		drawText5x7Bounded(img, 50, footY+52, line, 2, fgIdx, 30, maxTextX)
		if opts.NextMeeting != "" {
			drawText5x7Bounded(img, 30, footY+74, "NEXT "+strings.ToUpper(truncateASCII(opts.NextMeeting, 32)), 2, accentIdx, 30, maxTextX)
		}
	} else if opts.NextMeeting != "" {
		drawText5x7Bounded(img, 30, footY+74, "NEXT "+strings.ToUpper(truncateASCII(opts.NextMeeting, 36)), 2, accentIdx, 30, maxTextX)
	}
	_ = borderIdx
	return maxTextX
}

func renderEInkFocusExtras(img *image.Paletted, w int, opts EInkOptions, accentIdx uint8) {
	if !opts.InMeeting {
		return
	}
	text := "IN MEETING"
	pitch := 3
	rad := 1
	textW := len(text)*6*pitch - pitch
	cx := (w - textW) / 2
	if cx < 24 {
		cx = 24
	}
	drawRoundClock5x7(img, cx, 70, text, pitch, rad, accentIdx, accentIdx)
}

func renderEInkAgentExtras(img *image.Paletted, w, h, nextY int, opts EInkOptions, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx uint8) {
	if len(opts.SplitFlapRows) > 0 && nextY+38 <= h-72 {
		drawEInkSplitFlapRows(img, 28, nextY+4, w-56, h-72-nextY, opts.SplitFlapRows, fgIdx, borderIdx, trackIdx)
	}
	if opts.DailyBudget != nil {
		footY := h - 62
		tokStr := fmtCompactTokens(opts.DailyBudget.TotalTokens)
		txt := fmt.Sprintf("TOK %s / $%.2f", tokStr, opts.DailyBudget.TotalCostUSD)
		tx := w - 34 - len(txt)*12
		if tx > 360 {
			col := fgIdx
			if opts.DailyBudget.TotalCostUSD >= 10 {
				col = accentIdx
			}
			drawText5x7Bounded(img, tx, footY+19, txt, 2, col, 340, w-24)
		}
	}
	_ = mutedIdx
}

func renderEInkRadarCoreMatrix(img *image.Paletted, divX, startY, h int, cores []float64, fgIdx, trackIdx, accentIdx uint8) {
	if len(cores) == 0 || startY+36 >= h-24 {
		return
	}
	count := len(cores)
	if count > 24 {
		count = 24
	}
	availW := divX - 48
	availH := h - 24 - startY
	if availW < 64 || availH < 30 {
		return
	}
	rows := 6
	stepX := availW / count
	if stepX > 16 {
		stepX = 16
	}
	if stepX < 4 {
		stepX = 4
	}
	stepY := availH / rows
	if stepY > 12 {
		stepY = 12
	}
	if stepY < 4 {
		stepY = 4
	}
	rad := int(math.Min(float64(stepX), float64(stepY)) * 0.34)
	if rad < 1 {
		rad = 1
	}

	for c := 0; c < count; c++ {
		pct := clampPct(cores[c])
		litRows := int(math.Round((pct / 100.0) * float64(rows)))
		if pct > 0 && litRows == 0 {
			litRows = 1
		}
		colIdx := fgIdx
		if pct >= 90 {
			colIdx = accentIdx
		}
		cx := 32 + c*stepX + stepX/2
		for r := 0; r < rows; r++ {
			fromBottom := rows - 1 - r
			idx := trackIdx
			if fromBottom < litRows {
				idx = colIdx
			}
			cy := startY + r*stepY + stepY/2
			fillCircle(img, cx, cy, rad, idx)
		}
	}
}

func drawEInkGlyph16(img *image.Paletted, x, y int, frame domain.GlyphFrame, cell int, fgIdx, dimIdx, accentIdx uint8) {
	if cell < 2 {
		cell = 2
	}
	for r := 0; r < domain.GlyphGridSize && r < len(frame.Pixels); r++ {
		row := frame.Pixels[r]
		for c := 0; c < domain.GlyphGridSize && c < len(row); c++ {
			ch := row[c]
			idx := dimIdx
			switch ch {
			case 'R', '!', 'A', '2':
				idx = accentIdx
			case '#', '1', '*', 'X', 'W':
				idx = fgIdx
			case '.', '0', ' ':
				idx = dimIdx
			default:
				idx = fgIdx
			}
			if cell >= 4 {
				fillCircle(img, x+c*cell+cell/2, y+r*cell+cell/2, cell/2-1, idx)
			} else {
				fillRect(img, x+c*cell, y+r*cell, cell, cell, idx)
			}
		}
	}
}

func drawEInkSplitFlapRows(img *image.Paletted, x, y, width, maxH int, rows []string, fgIdx, borderIdx, trackIdx uint8) {
	rowH := 30
	for i, row := range rows {
		if i >= 4 || (i+1)*rowH > maxH {
			break
		}
		ry := y + i*rowH
		fillRect(img, x, ry, width, rowH-4, trackIdx)
		strokeRect(img, x, ry, width, rowH-4, 1, borderIdx)
		drawText5x7Bounded(img, x+10, ry+6, strings.ToUpper(truncateASCII(row, 48)), 2, fgIdx, x+4, x+width-4)
	}
}

func fmtCompactTokens(tok int64) string {
	if tok >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(tok)/1_000_000)
	}
	if tok >= 1_000 {
		return fmt.Sprintf("%.1fK", float64(tok)/1_000)
	}
	return fmt.Sprintf("%d", tok)
}
