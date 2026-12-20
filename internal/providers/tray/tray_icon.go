package tray

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

// monochromeIconPNG generates a crisp 24x24 obsidian rounded mark featuring the
// circular N-Dot C-arc glyph and centered #D71921 crimson live dot.
func monochromeIconPNG() []byte {
	const sz = 24
	img := image.NewNRGBA(image.Rect(0, 0, sz, sz))
	bg := color.NRGBA{R: 10, G: 10, B: 10, A: 255}
	border := color.NRGBA{R: 42, G: 42, B: 42, A: 255}
	ink := color.NRGBA{R: 244, G: 244, B: 244, A: 255}
	dot := color.NRGBA{R: 215, G: 25, B: 33, A: 255}

	for y := 0; y < sz; y++ {
		for x := 0; x < sz; x++ {
			if x == 0 || y == 0 || x == sz-1 || y == sz-1 {
				img.SetNRGBA(x, y, border)
			} else {
				img.SetNRGBA(x, y, bg)
			}
		}
	}

	fillDot := func(cx, cy, r float64, c color.NRGBA) {
		for y := 0; y < sz; y++ {
			for x := 0; x < sz; x++ {
				dx := float64(x) + 0.5 - cx
				dy := float64(y) + 0.5 - cy
				if dx*dx+dy*dy <= r*r {
					img.SetNRGBA(x, y, c)
				}
			}
		}
	}

	// 9-dot C-arc opening to the right + crimson live dot.
	const cx, cy, rad = 12.0, 12.0, 7.2
	for i := 0; i < 9; i++ {
		ang := (44.0 + (316.0-44.0)*float64(i)/8.0) * math.Pi / 180.0
		fillDot(cx+math.Cos(ang)*rad, cy+math.Sin(ang)*rad, 1.55, ink)
	}
	fillDot(cx+rad*0.22, cy, 2.4, dot)

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
