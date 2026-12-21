package discovery

import (
	"encoding/json"
	"image/color"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// PairQRPayload is encoded inside pairing QR codes.
type PairQRPayload struct {
	V         int      `json:"v"`
	HostID    string   `json:"hostId"`
	CertFP    string   `json:"certFp"`
	Hosts     []string `json:"hosts"`
	PIN       string   `json:"pin"`
	Token     string   `json:"token"`
	TLS       bool     `json:"tls"`
	ExpiresAt string   `json:"expiresAt"`
}

// EncodePairQRJSON marshals a pairing payload.
func EncodePairQRJSON(p PairQRPayload) (string, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// RenderQRPNG encodes payload as a high-contrast monochrome PNG QR image with an explicit white quiet zone.
func RenderQRPNG(payload string, size int) ([]byte, error) {
	if size <= 0 {
		size = 256
	}
	qr, err := qrcode.New(payload, qrcode.Medium)
	if err != nil {
		return nil, err
	}
	qr.DisableBorder = false
	qr.BackgroundColor = color.RGBA{R: 255, G: 255, B: 255, A: 255}
	qr.ForegroundColor = color.RGBA{R: 0, G: 0, B: 0, A: 255}
	return qr.PNG(size)
}

// RenderQRTerminal renders a compact ASCII QR block representation for CLI/terminal display
// with an explicit 2-module light quiet-zone margin on dark terminals.
func RenderQRTerminal(payload string) (string, error) {
	qr, err := qrcode.New(payload, qrcode.Low)
	if err != nil {
		return "", err
	}
	qr.DisableBorder = true
	return renderHalfBlockQR(qr.Bitmap(), 2), nil
}

// renderHalfBlockQR packs 2 vertical QR rows per terminal line using Unicode
// half-blocks with an explicit light quiet-zone margin around all edges.
func renderHalfBlockQR(bitmap [][]bool, margin int) string {
	h := len(bitmap)
	if h == 0 {
		return ""
	}
	w := len(bitmap[0])
	if margin < 0 {
		margin = 0
	}
	totalH := h + 2*margin
	totalW := w + 2*margin

	isDark := func(r, c int) bool {
		br, bc := r-margin, c-margin
		if br < 0 || br >= h || bc < 0 || bc >= w {
			return false
		}
		return bitmap[br][bc]
	}

	var b strings.Builder
	for r := 0; r < totalH; r += 2 {
		for c := 0; c < totalW; c++ {
			topDark := isDark(r, c)
			botDark := false
			if r+1 < totalH {
				botDark = isDark(r+1, c)
			}
			switch {
			case !topDark && !botDark:
				b.WriteString("█")
			case !topDark && botDark:
				b.WriteString("▀")
			case topDark && !botDark:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}
