package discovery

import (
	"encoding/json"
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

// RenderQRPNG encodes payload as a crisp monochrome PNG QR image.
func RenderQRPNG(payload string, size int) ([]byte, error) {
	if size <= 0 {
		size = 256
	}
	return qrcode.Encode(payload, qrcode.Medium, size)
}

// RenderQRTerminal renders a compact ASCII QR block representation for CLI/terminal display.
func RenderQRTerminal(payload string) (string, error) {
	qr, err := qrcode.New(payload, qrcode.Low)
	if err != nil {
		return "", err
	}
	bitmap := qr.Bitmap()
	var b strings.Builder
	for y := 0; y < len(bitmap); y += 2 {
		for x := 0; x < len(bitmap[y]); x++ {
			top := bitmap[y][x]
			bot := false
			if y+1 < len(bitmap) {
				bot = bitmap[y+1][x]
			}
			switch {
			case top && bot:
				b.WriteString("█")
			case top && !bot:
				b.WriteString("▀")
			case !top && bot:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}
