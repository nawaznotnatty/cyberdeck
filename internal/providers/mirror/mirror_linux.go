//go:build linux

package mirror

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"os/exec"

	"github.com/cyberdeck-app/cyberdeck/internal/providers"
)

// Provider captures Linux desktop frames via grim (Wayland), import/ffmpeg (X11), with clean headless reporting.
type Provider struct {
	backend string
}

func New() *Provider {
	p := &Provider{backend: "none"}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if _, err := exec.LookPath("grim"); err == nil {
			p.backend = "wayland-grim"
			return p
		}
	}
	if os.Getenv("DISPLAY") != "" {
		if _, err := exec.LookPath("scrot"); err == nil {
			p.backend = "x11-scrot"
			return p
		}
	}
	return p
}

func (p *Provider) Capability() providers.CapabilityInfo {
	if p.backend == "none" {
		return providers.CapabilityInfo{Available: false, Backend: "none", Detail: "install grim (Wayland) or scrot (X11) for screen mirror capture"}
	}
	return providers.CapabilityInfo{Available: true, Backend: p.backend}
}

func (p *Provider) Displays() []string {
	if d := os.Getenv("WAYLAND_DISPLAY"); d != "" {
		return []string{d}
	}
	if d := os.Getenv("DISPLAY"); d != "" {
		return []string{d}
	}
	return nil
}

func (p *Provider) CaptureJPEG(ctx context.Context, maxWidth, quality int) ([]byte, error) {
	if quality <= 0 || quality > 95 {
		quality = 60
	}
	switch p.backend {
	case "wayland-grim":
		return exec.CommandContext(ctx, "grim", "-t", "jpeg", "-q", intStr(quality), "-").Output()
	case "x11-scrot":
		tmp, err := os.CreateTemp("", "cyberdeck-cap-*.jpg")
		if err != nil {
			return nil, err
		}
		path := tmp.Name()
		_ = tmp.Close()
		defer os.Remove(path)
		if err := exec.CommandContext(ctx, "scrot", "-o", "-q", intStr(quality), path).Run(); err != nil {
			return nil, err
		}
		return os.ReadFile(path)
	default:
		_ = maxWidth
		_ = image.Rect
		_ = bytes.Buffer{}
		_ = jpeg.Options{}
		return nil, errors.New("screen mirror capture unavailable (no grim/scrot or display server)")
	}
}

func intStr(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
