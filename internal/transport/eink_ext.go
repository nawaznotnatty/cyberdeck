package transport

import (
	"fmt"
	"image"
	"math"
	"strings"
	"time"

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

func quadBoxes(w, h int) (q1, q2, q3, q4 image.Rectangle) {
	marginX := 18
	if w < 360 {
		marginX = 16
	}
	topY := 68
	botY := h - 30
	if botY <= topY+40 {
		botY = topY + 40
	}
	gap := 4
	midX := w / 2
	midY := topY + (botY-topY)/2
	q1 = image.Rect(marginX, topY, midX-gap/2, midY-gap/2)
	q2 = image.Rect(midX+gap/2, topY, w-marginX, midY-gap/2)
	q3 = image.Rect(marginX, midY+gap/2, midX-gap/2, botY)
	q4 = image.Rect(midX+gap/2, midY+gap/2, w-marginX, botY)
	return q1, q2, q3, q4
}

func drawQuadHeader(img *image.Paletted, q image.Rectangle, title, rightTag string, scale int, fgIdx, tagIdx, borderIdx uint8) int {
	pad := 10
	if scale == 1 {
		pad = 6
	}
	x0 := q.Min.X + pad
	x1 := q.Max.X - pad
	y := q.Min.Y + pad
	charW := 6 * scale
	leftMax := x1
	if rightTag != "" {
		tagW := len(rightTag) * charW
		rx := x1 - tagW
		if rx > x0+len(title)*charW+8 {
			drawText5x7Bounded(img, rx, y, rightTag, scale, tagIdx, x0, x1)
			leftMax = rx - 6
		}
	}
	drawText5x7Bounded(img, x0, y, title, scale, fgIdx, x0, leftMax)
	ruleY := y + 7*scale + 4
	if ruleY+2 < q.Max.Y-2 {
		drawDashedHLine(img, x0, ruleY, x1-x0, 4, 4, borderIdx)
	}
	return ruleY + 6
}

func renderEInkQuad(
	img *image.Paletted,
	w, h int,
	now time.Time,
	opts EInkOptions,
	primaryTile domain.AgentTileStatus,
	pendingApprovals int,
	fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx uint8,
) {
	q1, q2, q3, q4 := quadBoxes(w, h)
	for _, q := range []image.Rectangle{q1, q2, q3, q4} {
		if q.Dx() > 4 && q.Dy() > 4 {
			strokeRect(img, q.Min.X, q.Min.Y, q.Dx(), q.Dy(), 1, borderIdx)
		}
	}

	renderQuadQ1(img, q1, now, opts, fgIdx, mutedIdx, borderIdx, accentIdx)
	renderQuadQ2(img, q2, opts, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx)
	renderQuadQ3(img, q3, opts, primaryTile, pendingApprovals, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx)
	renderQuadQ4(img, q4, opts, fgIdx, mutedIdx, borderIdx, accentIdx)
}

func renderQuadQ1(img *image.Paletted, q image.Rectangle, now time.Time, opts EInkOptions, fgIdx, mutedIdx, borderIdx, accentIdx uint8) {
	compact := q.Dx() < 260 || q.Dy() < 140
	scale := 2
	pad := 10
	lineH := 20
	if compact {
		scale = 1
		pad = 6
		lineH = 12
	}
	x0 := q.Min.X + pad
	x1 := q.Max.X - pad
	hostState := strings.ToUpper(strings.TrimSpace(opts.HostState))
	if hostState == "" {
		hostState = "ACTIVE"
	}
	hostCol := mutedIdx
	if hostState == "LOCKED" || hostState == "SLEEPING" {
		hostCol = accentIdx
	}
	y := drawQuadHeader(img, q, "Q1 // CLOCK", hostState, scale, fgIdx, hostCol, borderIdx)

	clockStr := now.Format("15:04")
	pitch, rad := 0, 0
	switch {
	case q.Dx() >= 320 && q.Dy() >= 170:
		pitch, rad = 7, 3
	case q.Dx() >= 240 && q.Dy() >= 130:
		pitch, rad = 5, 2
	case q.Dx() >= 150 && q.Dy() >= 90:
		pitch, rad = 4, 1
	}
	if pitch > 0 && y+7*pitch+rad+14 <= q.Max.Y {
		drawRoundClock5x7(img, x0, y, clockStr, pitch, rad, fgIdx, accentIdx)
		y += 7*pitch + rad + 6
	} else if y+7*scale <= q.Max.Y-4 {
		drawText5x7Bounded(img, x0, y, clockStr, scale, fgIdx, x0, x1)
		y += lineH
	}

	if y+7*scale <= q.Max.Y-4 {
		dateFmt := "MON 02 JAN 2006"
		if compact {
			dateFmt = "MON 02 JAN"
		}
		drawText5x7Bounded(img, x0, y, strings.ToUpper(now.Format(dateFmt)), scale, mutedIdx, x0, x1)
		y += lineH
	}

	if y+7*scale <= q.Max.Y-4 {
		badge := "FOCUS READY"
		dotCol := fgIdx
		switch {
		case opts.Tally.OnAir && opts.InMeeting:
			badge = "ON AIR / MEETING"
			dotCol = accentIdx
		case opts.Tally.OnAir:
			badge = "ON AIR"
			dotCol = accentIdx
		case opts.InMeeting:
			badge = "IN MEETING"
			dotCol = accentIdx
		case opts.Tally.OnCall:
			badge = "ON CALL"
			dotCol = accentIdx
		case opts.Tally.MicMuted:
			badge = "MIC MUTED"
			dotCol = mutedIdx
		}
		dotR := 4
		if compact {
			dotR = 2
		}
		dotCY := y + (7*scale)/2
		if dotCY-dotR >= q.Min.Y+2 && dotCY+dotR <= q.Max.Y-2 {
			fillCircle(img, x0+dotR, dotCY, dotR, dotCol)
		}
		drawText5x7Bounded(img, x0+dotR*2+6, y, badge, scale, dotCol, x0, x1)
		y += lineH
	}

	if !compact && y+7*scale <= q.Max.Y-4 {
		if strings.TrimSpace(opts.MediaTitle) != "" {
			drawText5x7Bounded(img, x0, y, "MEDIA: "+strings.ToUpper(opts.MediaTitle), scale, mutedIdx, x0, x1)
		} else {
			upH := opts.Telemetry.UptimeSec / 3600
			upM := (opts.Telemetry.UptimeSec % 3600) / 60
			drawText5x7Bounded(img, x0, y, fmt.Sprintf("UP %02dH%02dM  LOAD %.2f", upH, upM, opts.Telemetry.Load1), scale, mutedIdx, x0, x1)
		}
	}
}

func renderQuadQ2(img *image.Paletted, q image.Rectangle, opts EInkOptions, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx uint8) {
	compact := q.Dx() < 260 || q.Dy() < 140
	scale := 2
	pad := 10
	if compact {
		scale = 1
		pad = 6
	}
	x0 := q.Min.X + pad
	x1 := q.Max.X - pad
	innerW := x1 - x0

	tempStr := fmt.Sprintf("CPU %2.0fC", opts.Telemetry.CPUTempC)
	if compact {
		tempStr = fmt.Sprintf("%2.0fC", opts.Telemetry.CPUTempC)
	}
	tempCol := mutedIdx
	if opts.Telemetry.CPUTempC >= 80 {
		tempCol = accentIdx
	}
	y := drawQuadHeader(img, q, "Q2 // VITALS", tempStr, scale, fgIdx, tempCol, borderIdx)

	meters := []struct {
		label string
		val   float64
	}{
		{"CPU", clampPct(opts.Telemetry.CPUPercent)},
		{"MEM", clampPct(opts.Telemetry.MemPercent)},
		{"DSK", clampPct(opts.Telemetry.DiskPercent)},
	}

	if compact {
		for _, m := range meters {
			if y+12 > q.Max.Y-16 {
				break
			}
			valTxt := fmt.Sprintf("%3.0f%%", m.val)
			drawText5x7Bounded(img, x0, y+2, m.label, 1, fgIdx, x0, x0+22)
			drawText5x7Bounded(img, x1-24, y+2, valTxt, 1, fgIdx, x1-26, x1)
			barCol := fgIdx
			if m.val >= 85 {
				barCol = accentIdx
			}
			barX := x0 + 24
			barW := innerW - 52
			if barW >= 30 {
				drawSegmentedDots(img, barX, y+1, barW, 10, m.val, barCol, trackIdx)
			}
			y += 15
		}
		if y+8 <= q.Max.Y-4 {
			netTxt := fmt.Sprintf("RX %s TX %s", fmtRateCompact(opts.Telemetry.NetRxBps), fmtRateCompact(opts.Telemetry.NetTxBps))
			drawText5x7Bounded(img, x0, y+2, netTxt, 1, mutedIdx, x0, x1)
			y += 12
		}
		if y+8 <= q.Max.Y-4 {
			drawText5x7Bounded(img, x0, y+1, fmt.Sprintf("TEMP %2.0fC LOAD %.1f", opts.Telemetry.CPUTempC, opts.Telemetry.Load1), 1, mutedIdx, x0, x1)
		}
		return
	}

	rowStep := 36
	if q.Dy() < 185 {
		rowStep = 33
	}
	netReserve := 24
	for _, m := range meters {
		if y+28 > q.Max.Y-netReserve {
			break
		}
		valTxt := fmt.Sprintf("%3.0f%%", m.val)
		drawText5x7Bounded(img, x0, y, m.label, 2, fgIdx, x0, x1-56)
		drawText5x7Bounded(img, x1-len(valTxt)*12, y, valTxt, 2, fgIdx, x0, x1)
		barCol := fgIdx
		if m.val >= 85 {
			barCol = accentIdx
		}
		drawSegmentedDots(img, x0, y+16, innerW, 18, m.val, barCol, trackIdx)
		y += rowStep
	}
	netY := q.Max.Y - 22
	if netY >= y {
		netTxt := fmt.Sprintf("NET RX %s  TX %s", fmtRateCompact(opts.Telemetry.NetRxBps), fmtRateCompact(opts.Telemetry.NetTxBps))
		drawText5x7Bounded(img, x0, netY, netTxt, 2, mutedIdx, x0, x1)
	}
}

func renderQuadQ3(img *image.Paletted, q image.Rectangle, opts EInkOptions, fallback domain.AgentTileStatus, pendingApprovals int, fgIdx, mutedIdx, borderIdx, trackIdx, accentIdx uint8) {
	compact := q.Dx() < 260 || q.Dy() < 140
	scale := 2
	pad := 10
	lineH := 20
	if compact {
		scale = 1
		pad = 6
		lineH = 12
	}
	x0 := q.Min.X + pad
	x1 := q.Max.X - pad
	innerW := x1 - x0

	keys := sortedTileKeys(opts.Tiles)
	total := len(keys)
	running, critical := 0, 0
	var picked *domain.AgentTileStatus
	for _, k := range keys {
		t := opts.Tiles[k]
		st := strings.ToLower(strings.TrimSpace(t.State))
		if st == "running" {
			running++
		}
		if isCriticalAgentState(st) {
			critical++
			if picked == nil {
				cp := t
				picked = &cp
			}
		}
	}
	if picked == nil {
		for _, k := range keys {
			t := opts.Tiles[k]
			if strings.EqualFold(strings.TrimSpace(t.State), "running") {
				cp := t
				picked = &cp
				break
			}
		}
	}
	primary := fallback
	if picked != nil {
		primary = *picked
	} else if total == 0 && (fallback.AgentName != "" || fallback.State != "" || fallback.Message != "") {
		total = 1
		st := strings.ToLower(strings.TrimSpace(fallback.State))
		if st == "running" {
			running = 1
		}
		if isCriticalAgentState(st) {
			critical = 1
		}
	}

	pending := pendingApprovals
	if opts.Tally.PendingApprovals > pending {
		pending = opts.Tally.PendingApprovals
	}

	fleetTag := fmt.Sprintf("TOT:%d RUN:%d", total, running)
	if critical > 0 {
		fleetTag = fmt.Sprintf("RUN:%d ERR:%d", running, critical)
	}
	if compact {
		fleetTag = fmt.Sprintf("R:%d E:%d", running, critical)
	}
	tagCol := mutedIdx
	if critical > 0 {
		tagCol = accentIdx
	}
	y := drawQuadHeader(img, q, "Q3 // AGENTS", fleetTag, scale, fgIdx, tagCol, borderIdx)

	footH := 7*scale + 8
	footY := q.Max.Y - footH
	if footY-6 > y {
		drawDashedHLine(img, x0, footY-5, innerW, 4, 4, borderIdx)
	}
	apCol := mutedIdx
	if pending > 0 {
		apCol = accentIdx
	}
	dotR := 4
	if compact {
		dotR = 2
	}
	apDotCY := footY + (7*scale)/2
	if apDotCY-dotR >= q.Min.Y+2 && apDotCY+dotR <= q.Max.Y-2 {
		fillCircle(img, x0+dotR, apDotCY, dotR, apCol)
	}
	apTxt := fmt.Sprintf("APPROVALS: %d PENDING", pending)
	if compact {
		apTxt = fmt.Sprintf("APPROVALS: %d", pending)
	}
	drawText5x7Bounded(img, x0+dotR*2+6, footY, apTxt, scale, apCol, x0, x1)

	bodyMaxY := footY - 8
	name := strings.ToUpper(strings.TrimSpace(primary.AgentName))
	if name == "" {
		name = strings.ToUpper(strings.TrimSpace(primary.TileID))
	}
	if name == "" {
		name = "PRIMARY AGENT"
	}
	st := strings.ToUpper(strings.TrimSpace(primary.State))
	if st == "" {
		st = "IDLE"
	}
	dotCol := mutedIdx
	if st == "RUNNING" || st == "BLOCKED" || st == "ERROR" {
		dotCol = accentIdx
	}

	if y+7*scale <= bodyMaxY {
		pctTxt := fmt.Sprintf("%3d%%", primary.Progress)
		pctW := len(pctTxt) * 6 * scale
		dotCY := y + (7*scale)/2
		if dotCY-dotR >= q.Min.Y+2 && dotCY+dotR <= bodyMaxY {
			fillCircle(img, x0+dotR, dotCY, dotR, dotCol)
		}
		drawText5x7Bounded(img, x0+dotR*2+6, y, truncateASCII(name, 14)+" // "+st, scale, fgIdx, x0, x1-pctW-4)
		drawText5x7Bounded(img, x1-pctW, y, pctTxt, scale, fgIdx, x0, x1)
		y += lineH
	}

	if y+12 <= bodyMaxY {
		dots := 18
		if compact {
			dots = 12
		}
		drawSegmentedDots(img, x0, y, innerW, dots, clampPct(float64(primary.Progress)), dotCol, trackIdx)
		y += 18
		if compact {
			y -= 4
		}
	}

	sub := strings.TrimSpace(primary.CurrentTool)
	if sub == "" {
		sub = strings.TrimSpace(primary.Message)
	}
	if sub == "" {
		sub = "SYSTEM NOMINAL"
	}
	if y+7*scale <= bodyMaxY {
		drawText5x7Bounded(img, x0, y, strings.ToUpper(sub), scale, mutedIdx, x0, x1)
		y += lineH
	}
	if !compact && opts.DailyBudget != nil && y+7*scale <= bodyMaxY {
		budTxt := fmt.Sprintf("BUDGET: %s TOK / $%.2f", fmtCompactTokens(opts.DailyBudget.TotalTokens), opts.DailyBudget.TotalCostUSD)
		budCol := mutedIdx
		if opts.DailyBudget.TotalCostUSD >= 10 {
			budCol = accentIdx
		}
		drawText5x7Bounded(img, x0, y, budTxt, scale, budCol, x0, x1)
	}
}

func renderQuadQ4(img *image.Paletted, q image.Rectangle, opts EInkOptions, fgIdx, mutedIdx, borderIdx, accentIdx uint8) {
	compact := q.Dx() < 260 || q.Dy() < 140
	scale := 2
	pad := 10
	lineH := 20
	if compact {
		scale = 1
		pad = 6
		lineH = 12
	}
	x0 := q.Min.X + pad
	x1 := q.Max.X - pad
	innerW := x1 - x0

	upCount := 0
	for _, svc := range opts.Services {
		if svc.Up {
			upCount++
		}
	}
	svcTag := ""
	svcTagCol := mutedIdx
	if len(opts.Services) > 0 {
		svcTag = fmt.Sprintf("%d/%d UP", upCount, len(opts.Services))
		if upCount < len(opts.Services) {
			svcTagCol = accentIdx
		}
	}
	y := drawQuadHeader(img, q, "Q4 // RADAR", svcTag, scale, fgIdx, svcTagCol, borderIdx)

	rowH := 7*scale + 5
	nextY := q.Max.Y - rowH - 2
	beaconY := nextY - rowH
	if beaconY-6 > y {
		drawDashedHLine(img, x0, beaconY-5, innerW, 4, 4, borderIdx)
	}

	dotR := 4
	if compact {
		dotR = 2
	}
	if opts.ActiveBeacon != nil {
		bst := strings.ToUpper(strings.TrimSpace(opts.ActiveBeacon.State))
		if bst == "" {
			bst = "IDLE"
		}
		bCol := mutedIdx
		if bst == "FAIL" || bst == "RUNNING" {
			bCol = accentIdx
		}
		bDotCY := beaconY + (7*scale)/2
		if bDotCY-dotR >= q.Min.Y+2 && bDotCY+dotR <= q.Max.Y-2 {
			fillCircle(img, x0+dotR, bDotCY, dotR, bCol)
		}
		bTxt := "BCN: " + bst
		if cmd := strings.TrimSpace(opts.ActiveBeacon.Command); cmd != "" {
			bTxt += " " + strings.ToUpper(cmd)
		}
		drawText5x7Bounded(img, x0+dotR*2+6, beaconY, bTxt, scale, fgIdx, x0, x1)
	} else {
		drawText5x7Bounded(img, x0, beaconY, "BCN: IDLE", scale, mutedIdx, x0, x1)
	}

	if strings.TrimSpace(opts.NextMeeting) != "" {
		drawText5x7Bounded(img, x0, nextY, "NEXT: "+strings.ToUpper(strings.TrimSpace(opts.NextMeeting)), scale, accentIdx, x0, x1)
	} else {
		drawText5x7Bounded(img, x0, nextY, "CAL: NO EVENTS", scale, mutedIdx, x0, x1)
	}

	listMaxY := beaconY - 8
	rowsDrawn := 0
	for _, svc := range opts.Services {
		if y+7*scale > listMaxY || rowsDrawn >= 3 {
			break
		}
		col := fgIdx
		tag := "UP"
		if !svc.Up {
			col = accentIdx
			tag = "DN"
		}
		dotCY := y + (7*scale)/2
		if dotCY-dotR >= q.Min.Y+2 && dotCY+dotR <= listMaxY {
			fillCircle(img, x0+dotR, dotCY, dotR, col)
		}
		statusTxt := fmt.Sprintf("%s %dms", tag, svc.LatencyMs)
		statusW := len(statusTxt) * 6 * scale
		drawText5x7Bounded(img, x0+dotR*2+6, y, strings.ToUpper(svc.Name), scale, fgIdx, x0, x1-statusW-4)
		drawText5x7Bounded(img, x1-statusW, y, statusTxt, scale, col, x0, x1)
		y += lineH
		rowsDrawn++
	}
	for _, flap := range opts.SplitFlapRows {
		if y+7*scale > listMaxY || rowsDrawn >= 4 {
			break
		}
		drawText5x7Bounded(img, x0, y, "> "+strings.ToUpper(flap), scale, mutedIdx, x0, x1)
		y += lineH
		rowsDrawn++
	}
	if rowsDrawn == 0 && y+7*scale <= listMaxY {
		drawText5x7Bounded(img, x0, y, "NO PROBES / FLAPS", scale, mutedIdx, x0, x1)
	}
}
