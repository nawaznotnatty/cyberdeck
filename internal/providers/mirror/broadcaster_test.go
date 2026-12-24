package mirror

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

type countingMirrorProvider struct {
	jpg   []byte
	calls atomic.Int32
}

func (p *countingMirrorProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "counting-mock"}
}

func (p *countingMirrorProvider) Displays() []string { return []string{"disp-0"} }

func (p *countingMirrorProvider) CaptureJPEG(_ context.Context, _, _ int) ([]byte, error) {
	p.calls.Add(1)
	time.Sleep(15 * time.Millisecond)
	return p.jpg, nil
}

func TestDownscaleJPEGAndBroadcasterDedup(t *testing.T) {
	t.Parallel()

	img := image.NewRGBA(image.Rect(0, 0, 100, 50))
	for y := 0; y < 50; y++ {
		for x := 0; x < 100; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 20, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("encode jpg: %v", err)
	}
	scaled, err := DownscaleJPEG(buf.Bytes(), 50, 75)
	if err != nil {
		t.Fatalf("DownscaleJPEG: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(scaled))
	if err != nil || cfg.Width != 50 || cfg.Height != 25 {
		t.Fatalf("unexpected scaled dimensions: %dx%d err=%v", cfg.Width, cfg.Height, err)
	}

	mock := &countingMirrorProvider{jpg: buf.Bytes()}
	b := NewFrameBroadcaster()
	w1, rel1 := b.Subscribe(mock, "disp-0", 50, 75, 5)
	w2, rel2 := b.Subscribe(mock, "disp-0", 50, 75, 5)
	defer rel1()
	defer rel2()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	f1, ok1 := w1(ctx, 0)
	f2, ok2 := w2(ctx, 0)
	if !ok1 || !ok2 || f1.err != nil || f2.err != nil || f1.seq != f2.seq {
		t.Fatalf("expected shared frame across viewers: ok=(%v,%v) seq=(%d,%d)", ok1, ok2, f1.seq, f2.seq)
	}
	if calls := mock.calls.Load(); calls != 1 {
		t.Fatalf("expected 1 shared capture call for 2 viewers, got %d", calls)
	}
	rel1()
	rel2()
	b.mu.Lock()
	remaining := len(b.streams)
	b.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected broadcaster stream cleanup after last viewer released, got %d", remaining)
	}
}
