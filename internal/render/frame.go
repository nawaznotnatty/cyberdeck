package render

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"

	"cyberdeck/internal/domain"
)

// MaxFrameBytes is the hard cap per PROTOCOL.md §4: 90 KB for Tier 3 e-ink frames.
const MaxFrameBytes = 90 * 1024

// RenderOptions configures frame rendering.
type RenderOptions struct {
	Width       int
	Height      int
	Palette     string
	Orientation string
}

// validPalettes for e-ink output.
var validPalettes = map[string]color.Palette{
	"1bit": {color.Black, color.White},
	"4bit": sixteenGrayscale,
}

// sixteenGrayscale is a 16-level grayscale palette.
var sixteenGrayscale = color.Palette{
	color.Black,
	color.Gray{Y: 230}, color.Gray{Y: 205}, color.Gray{Y: 180},
	color.Gray{Y: 155}, color.Gray{Y: 130}, color.Gray{Y: 106}, color.Gray{Y: 81},
	color.Gray{Y: 56}, color.Gray{Y: 31}, color.Gray{Y: 100},
	color.Gray{Y: 150}, color.Gray{Y: 175}, color.Gray{Y: 200},
	color.Gray{Y: 225}, color.White,
}

// builtinFont is a 5x7 bitmap font for ASCII characters.
// Each character is 5 pixels wide, 7 pixels tall.
var builtinFont [128][7][5]bool

func init() {
	buildFont()
}

func buildFont() {
	// Simple 5x7 font bitmaps for ASCII 32-126
	// Each row is 5 bits (left to right), # = filled, space = empty
	characters := []string{
		// 32 space
		"     ", "     ", "     ", "     ", "     ", "     ", "     ",
		// 33 !
		"     ", "  #  ", "  #  ", "  #  ", "  #  ", "     ", "  #  ",
		// 34 "
		"  ##  ", " ## # ", "     ", "     ", "     ", "     ", "     ",
		// 35 #
		"     ", " # # ", " #####", "#   #", "#####", "#   #", " # # ",
		// 36 $
		"     ", "  ## ", " #  #", " #### ", "    #", " #  #", "  ## ",
		// 37 %
		"     ", "  #  ", " # # ", "  #  ", "  #  ", " # # ", " # # ",
		// 38 &
		"     ", "  ## ", " #  #", "  ## ", " #  #", " #  #", "  ## ",
		// 39 '
		"     ", "  #  ", " #   ", "     ", "     ", "     ", " ### ",
		// 40 (
		"     ", "  #  ", " #   ", " #   ", " #   ", " #   ", "  #  ",
		// 41 )
		"     ", "  #  ", "   # ", "   # ", "   # ", "   # ", "  #  ",
		// 42 *
		"     ", "     ", " # # ", "  #  ", "#####", "  #  ", " # # ",
		// 43 +
		"     ", "     ", "  #  ", "  #  ", " ### ", "  #  ", "  #  ",
		// 44 ,
		"     ", "     ", "     ", "     ", "  #  ", " #   ", "  #  ",
		// 45 -
		"     ", "     ", "     ", " ### ", "     ", "     ", "     ",
		// 46 .
		"     ", "     ", "     ", "     ", "     ", "  #  ", "  #  ",
		// 47 /
		"     ", "    #", "   # ", "  #  ", " #   ", "#    ", "     ",
		// 48 0
		"     ", " ### ", " #  #", " #  #", " #  #", " #  #", " ### ",
		// 49 1
		"     ", "  #  ", " ##  ", "  #  ", "  #  ", "  #  ", " ### ",
		// 4a 2
		"     ", " ### ", "    #", "    #", "  ## ", " #   ", "#### ",
		// 4b 3
		"     ", " ### ", "    #", "  ## ", "    #", "    #", " ### ",
		// 4c 4
		"     ", "  #  ", " ##  ", "# #  ", "#### ", "    #", "    #",
		// 4d 5
		"     ", " ### ", " #  #", " #  #", " ### ", "    #", "    #",
		// 4e 6
		"     ", " ### ", " #  #", " ### ", "    #", "    #", " ### ",
		// 4f 7
		"     ", " ### ", " #  #", " ####", "    #", "    #", " ### ",
		// 50 8
		"     ", " ### ", " #  #", " ### ", " #  #", " #  #", " ### ",
		// 51 9
		"     ", " ### ", " #  #", " ####", "    #", " ### ", "     ",
		// 52 :
		"     ", "     ", "  #  ", "     ", "  #  ", "     ", "  #  ",
		// 53 ;
		"     ", "     ", "  #  ", "     ", "  #  ", " #   ", "  #  ",
		// 54 <
		"     ", "    #", "   # ", "  #  ", "   # ", "    #", "     ",
		// 55 =
		"     ", "     ", "#####", "     ", "#####", "     ", "     ",
		// 56 >
		"     ", " #   ", "  #  ", "   # ", "    #", "   # ", "     ",
		// 57 ?
		"     ", " ### ", " #  #", "    #", "  #  ", "     ", "  #  ",
		// 58 @
		"     ", " ### ", " #  #", "#  # #", "#   #", "    #", " ### ",
		// 59 A
		"     ", "  #  ", " # # ", " # # ", " ####", " #  #", " #  #",
		// 5a B
		"     ", "###  ", "#   #", "###  ", "#   #", "#   #", "###  ",
		// 5b C
		"     ", " ### ", "#    ", "#    ", "#    ", "#    ", " ### ",
		// 5c D
		"     ", "###  ", "#   #", "#   #", "#   #", "#   #", "###  ",
		// 5d E
		"     ", "#####", "#     ", "###  ", "#     ", "#     ", "#####",
		// 5e F
		"     ", "#####", "#     ", "###  ", "#     ", "#     ", "#     ",
		// 5f G
		"     ", " ### ", "#    ", "#    ", "#  ##", "#   #", " ### ",
		// 60 H
		"     ", "#   #", "#   #", "#####", "#   #", "#   #", "#   #",
		// 61 I
		"     ", "#####", "  #  ", "  #  ", "  #  ", "  #  ", "#####",
		// 62 J
		"     ", "    #", "    #", "    #", "    #", "#  # ", " ### ",
		// 63 K
		"     ", "#   #", "#  # ", "# #  ", "##   ", "# #  ", "#   #",
		// 64 L
		"     ", "#     ", "#     ", "#     ", "#     ", "#     ", "#####",
		// 65 M
		"     ", "#   #", "## ##", "# # #", "#   #", "#   #", "#   #",
		// 66 N
		"     ", "#   #", "##  #", "# # #", "# # #", "#   #", "#   #",
		// 67 O
		"     ", " ### ", "#   #", "#   #", "#   #", "#   #", " ### ",
		// 68 P
		"     ", "###  ", "#   #", "#   #", "###  ", "#     ", "#     ",
		// 69 Q
		"     ", " ### ", "#   #", "#   #", "# # #", "##  #", " ### #",
		// 6a R
		"     ", "###  ", "#   #", "#   #", "###  ", "# #  ", "#   #",
		// 6b S
		"     ", " ### ", "#    ", "#    ", " ### ", "    #", "###  ",
		// 6c T
		"     ", "#####", "  #  ", "  #  ", "  #  ", "  #  ", "  #  ",
		// 6d U
		"     ", "#   #", "#   #", "#   #", "#   #", "#   #", " ### ",
		// 6e V
		"     ", "#   #", "#   #", "#   #", " # # ", " # # ", "  #  ",
		// 6f W
		"     ", "#   #", "#   #", "#   #", "# # #", "## ##", "#   #",
		// 70 X
		"     ", "#   #", "#   #", " # # ", "  #  ", " # # ", "#   #",
		// 71 Y
		"     ", "#   #", "#   #", " # # ", "  #  ", "  #  ", "  #  ",
		// 72 Z
		"     ", "#####", "    #", "   # ", "  #  ", " #   ", "#####",
		// 73 [
		"     ", "  ## ", "  #  ", "  #  ", "  #  ", "  #  ", "  ## ",
		// 74 \
		"     ", "#    ", "#    ", " #   ", "  #  ", "   # ", "    #",
		// 75 ]
		"     ", " ##  ", "  #  ", "  #  ", "  #  ", "  #  ", " ##  ",
		// 76 ^
		"     ", "  #  ", " # # ", "#   #", "     ", "     ", "     ",
		// 77 _
		"     ", "     ", "     ", "     ", "     ", "     ", "#####",
		// 78 `
		"     ", "  #  ", " #   ", "     ", "     ", "     ", "     ",
		// 79 a
		"     ", "     ", " ##  ", "    #", " ### ", "#   #", " ### ",
		// 7a b
		"     ", "#    ", "#    ", "###  ", "#   #", "#   #", "###  ",
		// 7b c
		"     ", "     ", " ### ", "#    ", "#    ", "#    ", " ### ",
		// 7c d
		"     ", "    #", "    #", " ### ", "    #", "    #", " ### ",
		// 7d e
		"     ", "     ", " ##  ", "#   #", "#### ", " #   ", " ##  ",
		// 7e f
		"     ", " ##  ", " #   ", " ### ", "  #  ", "  #  ", "  #  ",
		// 7f g
		"     ", " ### ", " #  #", " ### ", "    #", " #  #", " ### ",
		// 80 h
		"     ", "#    ", "#    ", "###  ", "#   #", "#   #", "#   #",
		// 81 i
		"     ", "  #  ", "     ", " ##  ", "  #  ", "  #  ", " ### ",
		// 82 j
		"     ", "   # ", "     ", "  ## ", "   # ", "   # ", "  #  ",
		// 83 k
		"     ", "#    ", "#    ", "#  # ", "# #  ", "##   ", "# #  ",
		// 84 l
		"     ", "##   ", "  #  ", "  #  ", "  #  ", "  #  ", "  #  ",
		// 85 m
		"     ", "     ", "## # ", "# # #", "#   #", "#   #", "#   #",
		// 86 n
		"     ", "     ", "###  ", "#   #", "#   #", "#   #", "#   #",
		// 87 o
		"     ", "     ", " ### ", "#   #", "#   #", "#   #", " ### ",
		// 88 p
		"     ", "     ", "###  ", "#   #", "###  ", "#    ", "#    ",
		// 89 q
		"     ", "     ", " ### ", "#   #", " ### ", "    #", "    #",
		// 8a r
		"     ", "     ", "# #  ", "##   ", "#    ", "#    ", "#    ",
		// 8b s
		"     ", "     ", " ##  ", "#    ", " ##  ", "    #", "###  ",
		// 8c t
		"     ", "#    ", "#    ", "###  ", "  #  ", "  #  ", "  #  ",
		// 8d u
		"     ", "     ", "#   #", "#   #", "#   #", " # # ", "  #  ",
		// 8e v
		"     ", "     ", "#   #", "#   #", " # # ", " # # ", "  #  ",
		// 8f w
		"     ", "     ", "#   #", "#   #", "# # #", "## ##", "#   #",
		// 90 x
		"     ", "     ", "#   #", " # # ", "  #  ", " # # ", "#   #",
		// 91 y
		"     ", "     ", "#   #", " # # ", "  #  ", "  #  ", "  #  ",
		// 92 z
		"     ", "     ", "#####", "    #", "  #  ", " #   ", "#####",
		// 93 [
		"     ", "  ## ", "  #  ", "  #  ", "  #  ", "  #  ", "  ## ",
		// 94 \
		"     ", "#    ", "#    ", " #   ", "  #  ", "   # ", "    #",
		// 95 ]
		"     ", " ##  ", "  #  ", "  #  ", "  #  ", "  #  ", " ##  ",
		// 96 ^
		"     ", "  #  ", " # # ", "#   #", "     ", "     ", "     ",
		// 97 _
		"     ", "     ", "     ", "     ", "     ", "     ", "#####",
		// 98 `
		"     ", "  #  ", " #   ", "     ", "     ", "     ", "     ",
		// 99 a
		"     ", "     ", " ##  ", "    #", " ### ", "#   #", " ### ",
		// 100 b
		"     ", "#    ", "#    ", "###  ", "#   #", "#   #", "###  ",
		// 101 c
		"     ", "     ", " ### ", "#    ", "#    ", "#    ", " ### ",
		// 102 d
		"     ", "    #", "    #", " ### ", "    #", "    #", " ### ",
		// 103 e
		"     ", "     ", " ##  ", "#   #", "#### ", " #   ", " ##  ",
		// 104 f
		"     ", " ##  ", " #   ", " ### ", "  #  ", "  #  ", "  #  ",
		// 105 g
		"     ", " ### ", " #  #", " ### ", "    #", " #  #", " ### ",
		// 106 h
		"     ", "#    ", "#    ", "###  ", "#   #", "#   #", "#   #",
		// 107 i
		"     ", "  #  ", "     ", " ##  ", "  #  ", "  #  ", " ### ",
		// 108 j
		"     ", "   # ", "     ", "  ## ", "   # ", "   # ", "  #  ",
		// 109 k
		"     ", "#    ", "#    ", "#  # ", "# #  ", "##   ", "# #  ",
		// 110 l
		"     ", "##   ", "  #  ", "  #  ", "  #  ", "  #  ", "  #  ",
		// 111 m
		"     ", "     ", "## # ", "# # #", "#   #", "#   #", "#   #",
		// 112 n
		"     ", "     ", "###  ", "#   #", "#   #", "#   #", "#   #",
		// 113 o
		"     ", "     ", " ### ", "#   #", "#   #", "#   #", " ### ",
		// 114 p
		"     ", "     ", "###  ", "#   #", "###  ", "#    ", "#    ",
		// 115 q
		"     ", "     ", " ### ", "#   #", " ### ", "    #", "    #",
		// 116 r
		"     ", "     ", "# #  ", "##   ", "#    ", "#    ", "#    ",
		// 117 s
		"     ", "     ", " ##  ", "#    ", " ##  ", "    #", "###  ",
		// 118 t
		"     ", "#    ", "#    ", "###  ", "  #  ", "  #  ", "  #  ",
		// 119 u
		"     ", "     ", "#   #", "#   #", "#   #", " # # ", "  #  ",
		// 120 v
		"     ", "     ", "#   #", "#   #", " # # ", " # # ", "  #  ",
		// 121 w
		"     ", "     ", "#   #", "#   #", "# # #", "## ##", "#   #",
		// 122 x
		"     ", "     ", "#   #", " # # ", "  #  ", " # # ", "#   #",
		// 123 y
		"     ", "     ", "#   #", " # # ", "  #  ", "  #  ", "  #  ",
		// 124 z
		"     ", "     ", "#####", "    #", "  #  ", " #   ", "#####",
		// 125 [
		"     ", "  ## ", "  #  ", "  #  ", "  #  ", "  #  ", "  ## ",
		// 126 \
		"     ", "#    ", "#    ", " #   ", "  #  ", "   # ", "    #",
	}

	for c := 32; c <= 126; c++ {
		charIdx := (c - 32) * 7
		if charIdx+7 <= len(characters) {
			for r := 0; r < 7; r++ {
				rowStr := strings.ReplaceAll(characters[charIdx+r], "#", "1")
				rowStr = strings.ReplaceAll(rowStr, " ", "0")
				for col := 0; col < 5; col++ {
					b := rowStr[col] - '0'
					builtinFont[c][r][col] = b == 1
				}
			}
		}
	}
}

func drawChar(img *image.Paletted, x, y int, ch byte, palette color.Palette) {
	if ch < 32 || ch > 126 {
		ch = '?'
	}
	c := builtinFont[ch]
	for r := 0; r < 7; r++ {
		for col := 0; col < 5; col++ {
			coordX := x + col
			coordY := y + r
			if coordX >= 0 && coordX < img.Rect.Dx() && coordY >= 0 && coordY < img.Rect.Dy() {
				if c[r][col] {
					img.Set(coordX, coordY, palette[0]) // Black/filled
				} else {
					img.Set(coordX, coordY, color.White)
				}
			}
		}
	}
}

func drawText(img *image.Paletted, x, y int, txt string, palette color.Palette) {
	currentX := x
	for i, ch := range []byte(txt) {
		if currentX+5 > img.Rect.Dx() {
			break
		}
		if i > 0 {
			drawChar(img, currentX, y, ' ', palette)
			currentX += 6
		}
		drawChar(img, currentX, y, byte(ch), palette)
		currentX += 5
	}
}

func formatMetrics(snap *domain.TelemetrySnapshot) string {
	if snap == nil {
		return ""
	}
	cpu := snap.CPUPercent
	memPct := 0.0
	if snap.MemoryTotal > 0 {
		memPct = float64(snap.MemoryUsed) / float64(snap.MemoryTotal) * 100
	}
	disk := snap.DiskUsage
	return fmt.Sprintf("CPU:%.0f%% MEM:%.0f%% DISK:%.0f%%", cpu, memPct, disk)
}

func renderFrame(page domain.Page, snap *domain.TelemetrySnapshot, opts RenderOptions) ([]byte, error) {
	// Apply defaults
	width := opts.Width
	height := opts.Height
	if width <= 0 {
		width = 800
	}
	if height <= 0 {
		height = 480
	}

	orientation := opts.Orientation
	if orientation == "" {
		orientation = "landscape"
	}
	if orientation == "portrait" {
		width, height = height, width
	}

	paletteName := opts.Palette
	if paletteName == "" {
		paletteName = "1bit"
	}

	palette, ok := validPalettes[paletteName]
	if !ok {
		return nil, errors.New("invalid palette: " + paletteName)
	}

	if orientation != "landscape" && orientation != "portrait" {
		return nil, errors.New("invalid orientation: " + orientation)
	}

	// Create paletted image
	img := image.NewPaletted(image.Rect(0, 0, width, height), palette)
	// Fill with white background
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.White)
		}
	}

	cellW := width / page.GridCols
	cellH := height / page.GridRows
	if cellW <= 0 {
		cellW = 100
	}
	if cellH <= 0 {
		cellH = 100
	}

	// Draw header
	headerText := page.Title
	if headerText == "" {
		headerText = "Untitled"
	}
	drawText(img, 5, 2, headerText, palette)

	yPos := 2
	for _, w := range page.Widgets {
		col := w.Coord.Col
		row := w.Coord.Row
		cols := w.Span.Cols
		rows := w.Span.Rows

		if cols <= 0 {
			cols = 1
		}
		if rows <= 0 {
			rows = 1
		}

		x := col * cellW
		y := yPos + 20 + row*cellH

		wCell := cols * cellW
		hCell := rows * cellH

		// Draw widget border (black outline)
		DrawBox(img, x, y, wCell, hCell, palette)

		// Draw widget title
		if w.Title != "" {
			drawText(img, x+2, y+2, w.Title, palette)
		}

		// Draw telemetry metrics if snapshot provided
		if snap != nil {
			metricsY := y + hCell - 20
			metrics := formatMetrics(snap)
			drawText(img, x+2, metricsY, metrics, palette)
		}
	}

	// Encode with best compression
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}

	// Verify size constraint
	if buf.Len() > MaxFrameBytes {
		return nil, errors.New("frame exceeds 90KB limit")
	}

	return buf.Bytes(), nil
}

// DrawBox draws a rectangle outline on the image using the first palette color (black).
func DrawBox(img *image.Paletted, x, y, w, h int, palette color.Palette) {
	c := palette[0] // Black
	for cx := x; cx < x+w; cx++ {
		if cx >= 0 && cx < img.Rect.Dx() && y >= 0 && y < img.Rect.Dy() {
			img.Set(cx, y, c)
			img.Set(cx, y+h-1, c)
		}
	}
	for cy := y; cy < y+h; cy++ {
		if x >= 0 && x < img.Rect.Dx() && cy >= 0 && cy < img.Rect.Dy() {
			img.Set(x, cy, c)
			img.Set(x+w-1, cy, c)
		}
	}
}

func RenderFrame(page domain.Page, snap *domain.TelemetrySnapshot, opts RenderOptions) ([]byte, error) {
	return renderFrame(page, snap, opts)
}
