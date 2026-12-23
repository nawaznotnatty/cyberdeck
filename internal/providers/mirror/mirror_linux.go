//go:build linux

package mirror

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

const maxCapturedFrameBytes = 16 << 20 // 16 MiB cap on captured screenshot bytes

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
		cmd := exec.CommandContext(ctx, "grim", "-t", "jpeg", "-q", intStr(quality), "-")
		out := &limitedFrameBuf{limit: maxCapturedFrameBytes}
		cmd.Stdout = out
		if err := cmd.Run(); err != nil {
			return nil, err
		}
		if out.overflow {
			return nil, fmt.Errorf("captured frame exceeds %d bytes", maxCapturedFrameBytes)
		}
		return DownscaleJPEG(out.buf.Bytes(), maxWidth, quality)
	case "x11-scrot":
		tmp, err := os.CreateTemp("", "cyberdeck-cap-*.jpg")
		if err != nil {
			return nil, err
		}
		path := tmp.Name()
		if err := tmp.Close(); err != nil {
			_ = os.Remove(path)
			return nil, err
		}
		defer os.Remove(path)
		if err := exec.CommandContext(ctx, "scrot", "-o", "-q", intStr(quality), path).Run(); err != nil {
			return nil, err
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxCapturedFrameBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxCapturedFrameBytes {
			return nil, fmt.Errorf("captured frame exceeds %d bytes", maxCapturedFrameBytes)
		}
		return DownscaleJPEG(data, maxWidth, quality)
	default:
		return nil, errors.New("screen mirror capture unavailable (no grim/scrot or display server)")
	}
}

type limitedFrameBuf struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedFrameBuf) Write(p []byte) (int, error) {
	rem := b.limit - b.buf.Len()
	if rem <= 0 {
		b.overflow = true
		return len(p), nil
	}
	if len(p) > rem {
		_, _ = b.buf.Write(p[:rem])
		b.overflow = true
		return len(p), nil
	}
	_, _ = b.buf.Write(p)
	return len(p), nil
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
