// Package streamdeck provides pure-Go (CGO_ENABLED=0) Elgato Stream Deck USB HID
// protocol framing, hardware discovery/management, and Marketplace pack import.
package streamdeck

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"strings"
)

// ElgatoVID is the USB Vendor ID for Elgato Systems.
const ElgatoVID uint16 = 0x0FD9

// Stream Deck USB Product IDs supported natively.
const (
	PIDOriginalV1 uint16 = 0x0060
	PIDMiniV1     uint16 = 0x0063
	PIDXLV1       uint16 = 0x006C
	PIDOriginalV2 uint16 = 0x006D
	PIDMK2        uint16 = 0x0080
	PIDPlus       uint16 = 0x0084
	PIDPedal      uint16 = 0x0086
	PIDXLV2       uint16 = 0x008F
	PIDMiniV2     uint16 = 0x0090
	PIDNeo        uint16 = 0x009A
)

// ImageFormat describes the hardware pixel encoding expected by a Stream Deck model.
type ImageFormat string

const (
	FormatNone ImageFormat = "none"
	FormatBMP  ImageFormat = "bmp"
	FormatJPEG ImageFormat = "jpeg"
)

// ModelSpec defines the physical layout, HID framing, and image format for a Stream Deck model.
type ModelSpec struct {
	PID             uint16      `json:"pid"`
	Name            string      `json:"name"`
	Cols            int         `json:"cols"`
	Rows            int         `json:"rows"`
	KeyCount        int         `json:"keyCount"`
	KeyWidth        int         `json:"keyWidth"`
	KeyHeight       int         `json:"keyHeight"`
	ImageFormat     ImageFormat `json:"imageFormat"`
	Gen             int         `json:"gen"`
	PacketSize      int         `json:"packetSize"`
	HeaderSize      int         `json:"headerSize"`
	KeyReportOffset int         `json:"keyReportOffset"`
	FlipH           bool        `json:"flipH"`
	FlipV           bool        `json:"flipV"`
	Rotate90        bool        `json:"rotate90"`
}

var models = []ModelSpec{
	{
		PID: PIDOriginalV1, Name: "Stream Deck (Original v1)",
		Cols: 5, Rows: 3, KeyCount: 15, KeyWidth: 72, KeyHeight: 72,
		ImageFormat: FormatBMP, Gen: 1, PacketSize: 8191, HeaderSize: 16, KeyReportOffset: 1,
		FlipH: true,
	},
	{
		PID: PIDOriginalV2, Name: "Stream Deck (Original v2)",
		Cols: 5, Rows: 3, KeyCount: 15, KeyWidth: 72, KeyHeight: 72,
		ImageFormat: FormatJPEG, Gen: 2, PacketSize: 1024, HeaderSize: 8, KeyReportOffset: 4,
		FlipH: true, FlipV: true,
	},
	{
		PID: PIDMiniV1, Name: "Stream Deck Mini (v1)",
		Cols: 3, Rows: 2, KeyCount: 6, KeyWidth: 80, KeyHeight: 80,
		ImageFormat: FormatBMP, Gen: 1, PacketSize: 8191, HeaderSize: 16, KeyReportOffset: 1,
		FlipV: true, Rotate90: true,
	},
	{
		PID: PIDMiniV2, Name: "Stream Deck Mini (v2)",
		Cols: 3, Rows: 2, KeyCount: 6, KeyWidth: 80, KeyHeight: 80,
		ImageFormat: FormatBMP, Gen: 1, PacketSize: 8191, HeaderSize: 16, KeyReportOffset: 1,
		FlipV: true, Rotate90: true,
	},
	{
		PID: PIDXLV1, Name: "Stream Deck XL (v1)",
		Cols: 8, Rows: 4, KeyCount: 32, KeyWidth: 96, KeyHeight: 96,
		ImageFormat: FormatJPEG, Gen: 2, PacketSize: 1024, HeaderSize: 8, KeyReportOffset: 4,
		FlipH: true, FlipV: true,
	},
	{
		PID: PIDXLV2, Name: "Stream Deck XL (v2)",
		Cols: 8, Rows: 4, KeyCount: 32, KeyWidth: 96, KeyHeight: 96,
		ImageFormat: FormatJPEG, Gen: 2, PacketSize: 1024, HeaderSize: 8, KeyReportOffset: 4,
		FlipH: true, FlipV: true,
	},
	{
		PID: PIDMK2, Name: "Stream Deck MK.2",
		Cols: 5, Rows: 3, KeyCount: 15, KeyWidth: 72, KeyHeight: 72,
		ImageFormat: FormatJPEG, Gen: 2, PacketSize: 1024, HeaderSize: 8, KeyReportOffset: 4,
		FlipH: true, FlipV: true,
	},
	{
		PID: PIDPlus, Name: "Stream Deck +",
		Cols: 4, Rows: 2, KeyCount: 8, KeyWidth: 120, KeyHeight: 120,
		ImageFormat: FormatJPEG, Gen: 2, PacketSize: 1024, HeaderSize: 8, KeyReportOffset: 4,
	},
	{
		PID: PIDPedal, Name: "Stream Deck Pedal",
		Cols: 3, Rows: 1, KeyCount: 3, KeyWidth: 0, KeyHeight: 0,
		ImageFormat: FormatNone, Gen: 2, PacketSize: 0, HeaderSize: 0, KeyReportOffset: 4,
	},
	{
		PID: PIDNeo, Name: "Stream Deck Neo",
		Cols: 4, Rows: 2, KeyCount: 8, KeyWidth: 96, KeyHeight: 96,
		ImageFormat: FormatJPEG, Gen: 2, PacketSize: 1024, HeaderSize: 8, KeyReportOffset: 4,
		FlipH: true, FlipV: true,
	},
}

var modelByPID = func() map[uint16]ModelSpec {
	m := make(map[uint16]ModelSpec, len(models))
	for _, spec := range models {
		m[spec.PID] = spec
	}
	return m
}()

// LookupModel returns the ModelSpec for an Elgato USB Product ID.
func LookupModel(pid uint16) (ModelSpec, bool) {
	spec, ok := modelByPID[pid]
	return spec, ok
}

// AllModels returns a copy of all supported Stream Deck model specifications.
func AllModels() []ModelSpec {
	out := make([]ModelSpec, len(models))
	copy(out, models)
	return out
}

// ParseKeyReport decodes a raw HID input report into per-key pressed booleans.
func ParseKeyReport(spec ModelSpec, report []byte) ([]bool, error) {
	if spec.KeyCount <= 0 {
		return nil, errors.New("invalid model key count")
	}
	if len(report) == 0 {
		return nil, errors.New("empty HID key report")
	}
	if report[0] != 0x01 {
		return nil, fmt.Errorf("unexpected HID report ID 0x%02X", report[0])
	}
	offset := spec.KeyReportOffset
	if offset <= 0 {
		if spec.Gen == 1 {
			offset = 1
		} else {
			offset = 4
		}
	}
	if spec.Gen >= 2 && len(report) >= 2 && report[1] != 0x00 {
		return nil, fmt.Errorf("non-key Gen2 HID event type 0x%02X", report[1])
	}
	if len(report) < offset+spec.KeyCount {
		return nil, fmt.Errorf("HID report length %d shorter than required %d", len(report), offset+spec.KeyCount)
	}
	keys := make([]bool, spec.KeyCount)
	for i := 0; i < spec.KeyCount; i++ {
		keys[i] = report[offset+i] != 0
	}
	return keys, nil
}

// BuildSetBrightnessFeature builds the HID feature report to set LCD brightness (0..100%).
func BuildSetBrightnessFeature(spec ModelSpec, pct int) []byte {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	if spec.Gen == 1 {
		buf := make([]byte, 17)
		buf[0] = 0x05
		buf[1] = 0x55
		buf[2] = 0xAA
		buf[3] = 0xD1
		buf[4] = 0x01
		buf[5] = byte(pct)
		return buf
	}
	buf := make([]byte, 32)
	buf[0] = 0x03
	buf[1] = 0x08
	buf[2] = byte(pct)
	return buf
}

// BuildResetFeature builds the HID feature report to reset the Stream Deck display/state.
func BuildResetFeature(spec ModelSpec) []byte {
	if spec.Gen == 1 {
		buf := make([]byte, 17)
		buf[0] = 0x0B
		buf[1] = 0x63
		return buf
	}
	buf := make([]byte, 32)
	buf[0] = 0x03
	buf[1] = 0x02
	return buf
}

// BuildSetKeyImagePackets encodes img for spec's hardware format and splits it into HID output packets.
func BuildSetKeyImagePackets(spec ModelSpec, keyIdx int, img image.Image) ([][]byte, error) {
	if spec.ImageFormat == FormatNone || spec.KeyWidth <= 0 || spec.KeyHeight <= 0 || spec.PacketSize <= spec.HeaderSize {
		return nil, fmt.Errorf("model %q does not support key images", spec.Name)
	}
	if keyIdx < 0 || keyIdx >= spec.KeyCount {
		return nil, fmt.Errorf("key index %d out of range [0..%d)", keyIdx, spec.KeyCount)
	}
	if img == nil {
		return nil, errors.New("key image is nil")
	}

	scaled := resizeImageNearest(img, spec.KeyWidth, spec.KeyHeight)
	transformed := transformForHardware(scaled, spec)

	var encoded []byte
	var err error
	switch spec.ImageFormat {
	case FormatBMP:
		encoded = encodeBMP24(transformed)
	case FormatJPEG:
		var buf bytes.Buffer
		if err = jpeg.Encode(&buf, transformed, &jpeg.Options{Quality: 90}); err != nil {
			return nil, fmt.Errorf("encode key jpeg: %w", err)
		}
		encoded = buf.Bytes()
	default:
		return nil, fmt.Errorf("unsupported image format %q", spec.ImageFormat)
	}

	payloadCap := spec.PacketSize - spec.HeaderSize
	total := len(encoded)
	if total == 0 {
		return nil, errors.New("encoded key image is empty")
	}

	var packets [][]byte
	for pageIdx, offset := 0, 0; offset < total; pageIdx++ {
		end := offset + payloadCap
		if end > total {
			end = total
		}
		chunk := encoded[offset:end]
		isLast := byte(0)
		if end == total {
			isLast = 1
		}

		pkt := make([]byte, spec.PacketSize)
		if spec.Gen == 1 {
			pkt[0] = 0x02
			pkt[1] = 0x01
			pkt[2] = byte(pageIdx + 1)
			pkt[3] = 0x00
			pkt[4] = isLast
			pkt[5] = byte(keyIdx + 1)
		} else {
			pkt[0] = 0x02
			pkt[1] = 0x07
			pkt[2] = byte(keyIdx)
			pkt[3] = isLast
			binary.LittleEndian.PutUint16(pkt[4:6], uint16(len(chunk)))
			binary.LittleEndian.PutUint16(pkt[6:8], uint16(pageIdx))
		}
		copy(pkt[spec.HeaderSize:], chunk)
		packets = append(packets, pkt)
		offset = end
	}
	return packets, nil
}

// RenderKeyImage renders an industrial monochrome key tile (#0A0A0A / #F4F4F4 + #D71921 active dot)
// with an optional icon image and embedded 5x7 dot-matrix label.
func RenderKeyImage(spec ModelSpec, label string, active bool, icon image.Image) image.Image {
	w, h := spec.KeyWidth, spec.KeyHeight
	if w <= 0 {
		w = 72
	}
	if h <= 0 {
		h = 72
	}

	bg := color.RGBA{R: 0x0A, G: 0x0A, B: 0x0A, A: 0xFF}
	borderCol := color.RGBA{R: 0x2A, G: 0x2A, B: 0x2A, A: 0xFF}
	fg := color.RGBA{R: 0xF4, G: 0xF4, B: 0xF4, A: 0xFF}
	crimson := color.RGBA{R: 0xD7, G: 0x19, B: 0x21, A: 0xFF}

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)

	borderThick := 1
	if active {
		borderCol = crimson
		borderThick = 2
	}
	strokeRectRGBA(dst, 0, 0, w, h, borderThick, borderCol)

	if icon != nil {
		iconMaxW := w - 16
		iconMaxH := h - 24
		if strings.TrimSpace(label) == "" {
			iconMaxH = h - 16
		}
		if iconMaxW < 16 {
			iconMaxW = w
		}
		if iconMaxH < 16 {
			iconMaxH = h
		}
		scaledIcon := resizeFitRGBA(icon, iconMaxW, iconMaxH)
		ib := scaledIcon.Bounds()
		ox := (w - ib.Dx()) / 2
		oy := 6
		if strings.TrimSpace(label) == "" {
			oy = (h - ib.Dy()) / 2
		}
		draw.Draw(dst, image.Rect(ox, oy, ox+ib.Dx(), oy+ib.Dy()), scaledIcon, ib.Min, draw.Over)
	}

	if active {
		r := w / 18
		if r < 3 {
			r = 3
		}
		if r > 6 {
			r = 6
		}
		fillCircleRGBA(dst, w-r-5, r+5, r, crimson)
	}

	cleanLabel := strings.ToUpper(strings.TrimSpace(label))
	if cleanLabel != "" {
		scale := 1
		if w >= 96 {
			scale = 2
		}
		maxChars := (w - 8) / (6 * scale)
		if maxChars < 4 && scale > 1 {
			scale = 1
			maxChars = (w - 8) / 6
		}
		if maxChars < 1 {
			maxChars = 1
		}
		lines := wrapLabel(cleanLabel, maxChars, 2)
		lineH := 7 * scale
		gap := 3
		totalH := len(lines)*lineH + (len(lines)-1)*gap
		startY := (h - totalH) / 2
		if icon != nil {
			startY = h - totalH - 6
			if startY < 2 {
				startY = 2
			}
		}
		for i, line := range lines {
			textW := len(line)*6*scale - scale
			startX := (w - textW) / 2
			if startX < 2 {
				startX = 2
			}
			drawText5x7RGBA(dst, startX, startY+i*(lineH+gap), line, scale, fg)
		}
	}

	return dst
}

func wrapLabel(s string, maxCols, maxLines int) []string {
	if maxCols < 1 {
		maxCols = 1
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return nil
	}
	lines := make([]string, 0, maxLines)
	cur := ""
	for _, word := range words {
		if len(word) > maxCols {
			if cur != "" {
				lines = append(lines, cur)
				cur = ""
				if len(lines) >= maxLines {
					return lines
				}
			}
			for len(word) > maxCols && len(lines) < maxLines {
				lines = append(lines, word[:maxCols])
				word = word[maxCols:]
			}
			if len(lines) >= maxLines {
				return lines
			}
			cur = word
			continue
		}
		if cur == "" {
			cur = word
		} else if len(cur)+1+len(word) <= maxCols {
			cur += " " + word
		} else {
			lines = append(lines, cur)
			if len(lines) >= maxLines {
				return lines
			}
			cur = word
		}
	}
	if cur != "" && len(lines) < maxLines {
		lines = append(lines, cur)
	}
	return lines
}

func resizeImageNearest(src image.Image, w, h int) *image.RGBA {
	sb := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if sb.Dx() <= 0 || sb.Dy() <= 0 {
		return dst
	}
	if sb.Dx() == w && sb.Dy() == h {
		draw.Draw(dst, dst.Bounds(), src, sb.Min, draw.Src)
		return dst
	}
	for y := 0; y < h; y++ {
		sy := sb.Min.Y + (y*sb.Dy())/h
		for x := 0; x < w; x++ {
			sx := sb.Min.X + (x*sb.Dx())/w
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

func resizeFitRGBA(src image.Image, maxW, maxH int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	w, h := sw, sh
	if w > maxW {
		h = (h * maxW) / w
		w = maxW
	}
	if h > maxH {
		w = (w * maxH) / h
		h = maxH
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return resizeImageNearest(src, w, h)
}

func transformForHardware(src *image.RGBA, spec ModelSpec) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if !spec.FlipH && !spec.FlipV && !spec.Rotate90 {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sx, sy := x, y
			if spec.Rotate90 {
				sx, sy = y, w-1-x
			}
			if spec.FlipH {
				sx = w - 1 - sx
			}
			if spec.FlipV {
				sy = h - 1 - sy
			}
			if sx < 0 {
				sx = 0
			} else if sx >= w {
				sx = w - 1
			}
			if sy < 0 {
				sy = 0
			} else if sy >= h {
				sy = h - 1
			}
			dst.SetRGBA(x, y, src.RGBAAt(b.Min.X+sx, b.Min.Y+sy))
		}
	}
	return dst
}

func encodeBMP24(img *image.RGBA) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rowStride := (w*3 + 3) &^ 3
	pixelSize := rowStride * h
	fileSize := 54 + pixelSize

	buf := make([]byte, fileSize)
	buf[0] = 'B'
	buf[1] = 'M'
	binary.LittleEndian.PutUint32(buf[2:6], uint32(fileSize))
	binary.LittleEndian.PutUint32(buf[10:14], 54)

	binary.LittleEndian.PutUint32(buf[14:18], 40)
	binary.LittleEndian.PutUint32(buf[18:22], uint32(w))
	binary.LittleEndian.PutUint32(buf[22:26], uint32(h))
	binary.LittleEndian.PutUint16(buf[26:28], 1)
	binary.LittleEndian.PutUint16(buf[28:30], 24)
	binary.LittleEndian.PutUint32(buf[34:38], uint32(pixelSize))

	off := 54
	for y := h - 1; y >= 0; y-- {
		for x := 0; x < w; x++ {
			c := img.RGBAAt(b.Min.X+x, b.Min.Y+y)
			p := off + x*3
			buf[p] = c.B
			buf[p+1] = c.G
			buf[p+2] = c.R
		}
		off += rowStride
	}
	return buf
}

func fillRectRGBA(img *image.RGBA, x, y, w, h int, c color.RGBA) {
	b := img.Bounds()
	for yy := y; yy < y+h; yy++ {
		if yy < b.Min.Y || yy >= b.Max.Y {
			continue
		}
		for xx := x; xx < x+w; xx++ {
			if xx < b.Min.X || xx >= b.Max.X {
				continue
			}
			img.SetRGBA(xx, yy, c)
		}
	}
}

func strokeRectRGBA(img *image.RGBA, x, y, w, h, thick int, c color.RGBA) {
	fillRectRGBA(img, x, y, w, thick, c)
	fillRectRGBA(img, x, y+h-thick, w, thick, c)
	fillRectRGBA(img, x, y, thick, h, c)
	fillRectRGBA(img, x+w-thick, y, thick, h, c)
}

func fillCircleRGBA(img *image.RGBA, cx, cy, r int, c color.RGBA) {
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
				img.SetRGBA(xx, yy, c)
			}
		}
	}
}

func drawText5x7RGBA(img *image.RGBA, x, y int, text string, scale int, c color.RGBA) {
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
					fillRectRGBA(img, cx+col*scale, y+row*scale, scale, scale, c)
				}
			}
		}
		cx += 6 * scale
	}
}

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
	'!': {0x04, 0x04, 0x04, 0x04, 0x04, 0x00, 0x04},
	'?': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x00, 0x04},
	'[': {0x0E, 0x08, 0x08, 0x08, 0x08, 0x08, 0x0E},
	']': {0x0E, 0x02, 0x02, 0x02, 0x02, 0x02, 0x0E},
	'(': {0x02, 0x04, 0x08, 0x08, 0x08, 0x04, 0x02},
	')': {0x08, 0x04, 0x02, 0x02, 0x02, 0x04, 0x08},
	'*': {0x00, 0x15, 0x0E, 0x1F, 0x0E, 0x15, 0x00},
	'#': {0x0A, 0x0A, 0x1F, 0x0A, 0x1F, 0x0A, 0x0A},
}
