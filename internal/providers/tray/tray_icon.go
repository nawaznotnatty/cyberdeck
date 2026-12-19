package tray

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

// monochromeIconPNG generates a crisp 24x24 obsidian square with a centered #D71921 crimson dot.
func monochromeIconPNG() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 24, 24))
	bg := color.NRGBA{R: 10, G: 10, B: 10, A: 255}
	border := color.NRGBA{R: 42, G: 42, B: 42, A: 255}
	dot := color.NRGBA{R: 215, G: 25, B: 33, A: 255}
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			if x == 0 || y == 0 || x == 23 || y == 23 {
				img.SetNRGBA(x, y, border)
				continue
			}
			dx, dy := x-12, y-12
			if dx*dx+dy*dy <= 25 {
				img.SetNRGBA(x, y, dot)
			} else {
				img.SetNRGBA(x, y, bg)
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
