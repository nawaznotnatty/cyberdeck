package transport

import (
	"bytes"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

var (
	cardURLRe           = regexp.MustCompile(`(?i)\b(?:https?|wss?|tcp|caldavs?)://[^\s"'<>]+`)
	cardBracketedIPv6Re = regexp.MustCompile(`\[(?:[0-9A-Fa-f]{0,4}:){2,7}(?:[0-9A-Fa-f]{1,4}|(?:\d{1,3}\.){3}\d{1,3})?(?:%[A-Za-z0-9_.-]+)?\](?::\d+)?`)
	cardIPv6CandidateRe = regexp.MustCompile(`(?:[0-9A-Fa-f]{0,4}:){2,7}(?:[0-9A-Fa-f]{1,4}|(?:\d{1,3}\.){3}\d{1,3})?(?:%[A-Za-z0-9_.-]+)?(?:/\d{1,3})?`)
	cardIPv4Re          = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b`)
	cardMACRe           = regexp.MustCompile(`\b(?:[0-9A-Fa-f]{2}[:-]){5}[0-9A-Fa-f]{2}\b`)
	cardHostnameRe      = regexp.MustCompile(`(?i)\b[a-z0-9-]+(?:\.[a-z0-9-]+)*\.(?:local|lan|home|internal|ts\.net|localdomain|arpa|localhost)\b(?::\d+)?`)
	cardPrefixedTokenRe = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]+|github_pat_[A-Za-z0-9_]+|sk-[A-Za-z0-9_-]{6,}|xox[baprs]-[A-Za-z0-9-]+|AKIA[0-9A-Z]{16}|ASIA[0-9A-Z]{16}|glpat-[A-Za-z0-9_-]+|npm_[A-Za-z0-9]+|AIza[0-9A-Za-z_-]{20,}|eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)\b`)
	cardTokenRe         = regexp.MustCompile(`\b[0-9A-Fa-f]{24,}\b`)
	cardBearerRe        = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9\-._~+/]+=*`)
)

type deckCardSummary struct {
	Name        string
	ThemeLabel  string
	AccentHex   string
	PageCount   int
	WidgetCount int
	SnippetCnt  int
	Pages       []string
	TypeCounts  []string
}

func sanitizeCardText(raw string, maxLen int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = cardURLRe.ReplaceAllString(s, "")
	s = cardBearerRe.ReplaceAllString(s, "")
	s = cardMACRe.ReplaceAllString(s, "")
	s = cardBracketedIPv6Re.ReplaceAllString(s, "")
	s = cardIPv6CandidateRe.ReplaceAllStringFunc(s, func(match string) string {
		core := match
		if idx := strings.IndexByte(core, '/'); idx >= 0 {
			core = core[:idx]
		}
		if idx := strings.IndexByte(core, '%'); idx >= 0 {
			core = core[:idx]
		}
		if core == "::" {
			return match
		}
		if ip := net.ParseIP(core); ip != nil && strings.Contains(core, ":") {
			return ""
		}
		return match
	})
	s = cardIPv4Re.ReplaceAllString(s, "")
	s = cardHostnameRe.ReplaceAllString(s, "")
	s = cardPrefixedTokenRe.ReplaceAllString(s, "")
	s = cardTokenRe.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	if maxLen > 0 && len(s) > maxLen {
		cut := maxLen
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = strings.TrimSpace(s[:cut])
	}
	return s
}

func buildDeckCardSummary(d domain.Deck) deckCardSummary {
	name := sanitizeCardText(d.Name, 40)
	if name == "" {
		name = "CYBERDECK"
	}
	accent := "#D71921"
	themeLabel := strings.ToUpper(sanitizeCardText(d.Theme, 24))
	if themeLabel == "" {
		themeLabel = "DARK"
	}
	if d.ThemePack != nil {
		if tpName := sanitizeCardText(d.ThemePack.Name, 24); tpName != "" {
			themeLabel = strings.ToUpper(tpName)
		}
		if d.ThemePack.AccentHex != "" {
			accent = d.ThemePack.AccentHex
		}
	}

	typeMap := make(map[string]int)
	totalWidgets := len(d.StickyWidgets)
	for _, w := range d.StickyWidgets {
		typeMap[w.Type]++
	}
	pages := make([]string, 0, len(d.Pages))
	for _, p := range d.Pages {
		title := sanitizeCardText(p.Title, 18)
		if title == "" {
			title = "PAGE"
		}
		pages = append(pages, strings.ToUpper(title))
		totalWidgets += len(p.Widgets)
		for _, w := range p.Widgets {
			typeMap[w.Type]++
		}
	}

	type kv struct {
		k string
		v int
	}
	pairs := make([]kv, 0, len(typeMap))
	for k, v := range typeMap {
		pairs = append(pairs, kv{k: k, v: v})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].v != pairs[j].v {
			return pairs[i].v > pairs[j].v
		}
		return pairs[i].k < pairs[j].k
	})
	topTypes := make([]string, 0, 6)
	for i, p := range pairs {
		if i >= 6 {
			break
		}
		topTypes = append(topTypes, fmt.Sprintf("%s:%d", strings.ToUpper(p.k), p.v))
	}

	return deckCardSummary{
		Name:        strings.ToUpper(name),
		ThemeLabel:  themeLabel,
		AccentHex:   accent,
		PageCount:   len(d.Pages),
		WidgetCount: totalWidgets,
		SnippetCnt:  len(d.Snippets),
		Pages:       pages,
		TypeCounts:  topTypes,
	}
}

func renderDeckCardSVG(sum deckCardSummary) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="800" height="420" viewBox="0 0 800 420">` + "\n")
	b.WriteString(`<rect width="800" height="420" fill="#0A0A0A"/>` + "\n")
	b.WriteString(`<rect x="16" y="16" width="768" height="388" rx="14" fill="#141414" stroke="#2A2A2A" stroke-width="2"/>` + "\n")
	b.WriteString(fmt.Sprintf(`<circle cx="48" cy="52" r="7" fill="%s"/>`, html.EscapeString(sum.AccentHex)) + "\n")
	b.WriteString(fmt.Sprintf(`<text x="68" y="58" fill="#F4F4F4" font-family="ui-monospace,Menlo,Consolas,monospace" font-size="22" font-weight="700" letter-spacing="2">%s</text>`, html.EscapeString(sum.Name)) + "\n")
	b.WriteString(fmt.Sprintf(`<text x="756" y="57" text-anchor="end" fill="#8E8E8E" font-family="ui-monospace,Menlo,Consolas,monospace" font-size="13" letter-spacing="2">THEME: %s</text>`, html.EscapeString(sum.ThemeLabel)) + "\n")
	b.WriteString(`<line x1="36" y1="84" x2="764" y2="84" stroke="#2A2A2A" stroke-width="1" stroke-dasharray="6 6"/>` + "\n")

	stats := []struct {
		lbl string
		val string
	}{
		{"PAGES", fmt.Sprintf("%d", sum.PageCount)},
		{"WIDGETS", fmt.Sprintf("%d", sum.WidgetCount)},
		{"SNIPPETS", fmt.Sprintf("%d", sum.SnippetCnt)},
	}
	for i, st := range stats {
		x := 36 + i*248
		b.WriteString(fmt.Sprintf(`<rect x="%d" y="108" width="232" height="92" rx="10" fill="#0A0A0A" stroke="#2A2A2A" stroke-width="1.5"/>`, x) + "\n")
		b.WriteString(fmt.Sprintf(`<text x="%d" y="136" fill="#8E8E8E" font-family="ui-monospace,Menlo,Consolas,monospace" font-size="12" letter-spacing="2">%s</text>`, x+18, st.lbl) + "\n")
		b.WriteString(fmt.Sprintf(`<text x="%d" y="180" fill="#F4F4F4" font-family="ui-monospace,Menlo,Consolas,monospace" font-size="34" font-weight="700">%s</text>`, x+18, st.val) + "\n")
	}

	b.WriteString(`<text x="36" y="238" fill="#8E8E8E" font-family="ui-monospace,Menlo,Consolas,monospace" font-size="12" letter-spacing="2">PAGES</text>` + "\n")
	px := 36
	for i, p := range sum.Pages {
		if i >= 5 {
			break
		}
		pillW := len(p)*10 + 28
		if px+pillW > 764 {
			break
		}
		b.WriteString(fmt.Sprintf(`<rect x="%d" y="250" width="%d" height="32" rx="16" fill="#0A0A0A" stroke="#2A2A2A"/>`, px, pillW) + "\n")
		b.WriteString(fmt.Sprintf(`<text x="%d" y="271" fill="#F4F4F4" font-family="ui-monospace,Menlo,Consolas,monospace" font-size="13">%s</text>`, px+14, html.EscapeString(p)) + "\n")
		px += pillW + 10
	}

	b.WriteString(`<text x="36" y="318" fill="#8E8E8E" font-family="ui-monospace,Menlo,Consolas,monospace" font-size="12" letter-spacing="2">WIDGET MIX</text>` + "\n")
	mix := strings.Join(sum.TypeCounts, "  //  ")
	if mix == "" {
		mix = "EMPTY DECK"
	}
	b.WriteString(fmt.Sprintf(`<text x="36" y="346" fill="#F4F4F4" font-family="ui-monospace,Menlo,Consolas,monospace" font-size="14">%s</text>`, html.EscapeString(mix)) + "\n")
	b.WriteString(`<text x="36" y="384" fill="#8E8E8E" font-family="ui-monospace,Menlo,Consolas,monospace" font-size="11" letter-spacing="1.5">CYBERDECK EXPORT CARD // SANITIZED SNAPSHOT (ZERO SECRETS OR HOSTS)</text>` + "\n")
	b.WriteString(`</svg>` + "\n")
	return []byte(b.String())
}

func renderDeckCardPNG(sum deckCardSummary) ([]byte, error) {
	const w, h = 800, 420
	pal := color.Palette{
		color.RGBA{R: 10, G: 10, B: 10, A: 255},    // 0: bg
		color.RGBA{R: 20, G: 20, B: 20, A: 255},    // 1: card
		color.RGBA{R: 42, G: 42, B: 42, A: 255},    // 2: border
		color.RGBA{R: 142, G: 142, B: 142, A: 255}, // 3: muted
		color.RGBA{R: 244, G: 244, B: 244, A: 255}, // 4: fg
		color.RGBA{R: 215, G: 25, B: 33, A: 255},   // 5: crimson
	}
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	fillRect(img, 0, 0, w, h, 0)
	fillRect(img, 16, 16, w-32, h-32, 1)
	strokeRect(img, 16, 16, w-32, h-32, 2, 2)

	fillCircle(img, 46, 48, 7, 5)
	drawText5x7Bounded(img, 64, 38, sum.Name, 3, 4, 64, 560)
	themeTxt := "THEME: " + sum.ThemeLabel
	drawText5x7Bounded(img, w-36-len(themeTxt)*12, 42, themeTxt, 2, 3, 400, w-24)
	drawDashedHLine(img, 36, 82, w-72, 6, 6, 2)

	cards := []struct {
		lbl string
		val string
	}{
		{"PAGES", fmt.Sprintf("%d", sum.PageCount)},
		{"WIDGETS", fmt.Sprintf("%d", sum.WidgetCount)},
		{"SNIPPETS", fmt.Sprintf("%d", sum.SnippetCnt)},
	}
	for i, c := range cards {
		x := 36 + i*248
		fillRect(img, x, 108, 232, 92, 0)
		strokeRect(img, x, 108, 232, 92, 2, 2)
		drawText5x7(img, x+16, 122, c.lbl, 2, 3)
		drawText5x7(img, x+16, 152, c.val, 4, 4)
	}

	drawText5x7(img, 36, 224, "PAGES: "+strings.Join(sum.Pages, " / "), 2, 4)
	mix := strings.Join(sum.TypeCounts, " // ")
	if mix == "" {
		mix = "EMPTY DECK"
	}
	drawText5x7Bounded(img, 36, 272, "WIDGETS: "+mix, 2, 4, 36, w-36)
	drawDashedHLine(img, 36, 344, w-72, 6, 6, 2)
	drawText5x7(img, 36, 366, "CYBERDECK EXPORT CARD // SANITIZED SNAPSHOT", 2, 3)

	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Server) handleDeckCardSVG(w http.ResponseWriter, _ *http.Request) {
	sum := buildDeckCardSummary(s.store.GetDeck())
	svg := renderDeckCardSVG(sum)
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(svg)
}

func (s *Server) handleDeckCardPNG(w http.ResponseWriter, _ *http.Request) {
	sum := buildDeckCardSummary(s.store.GetDeck())
	pngBytes, err := renderDeckCardPNG(sum)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "failed to render deck card")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}
