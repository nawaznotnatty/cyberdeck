package mirror

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

type streamKey struct {
	display string
	maxW    int
	quality int
}

type sharedFrame struct {
	jpg []byte
	err error
	seq uint64
}

type streamHub struct {
	key      streamKey
	provider providers.MirrorProvider
	refs     int
	fps      int
	cancel   context.CancelFunc
	mu       sync.Mutex
	latest   sharedFrame
	cond     chan struct{}
}

// FrameBroadcaster deduplicates capture calls across concurrent viewers sharing the same
// (display, maxW, quality) tuple using reference-counted capture goroutines.
type FrameBroadcaster struct {
	mu      sync.Mutex
	streams map[streamKey]*streamHub
}

var defaultBroadcaster = NewFrameBroadcaster()

// NewFrameBroadcaster creates a new reference-counted mirror frame broadcaster.
func NewFrameBroadcaster() *FrameBroadcaster {
	return &FrameBroadcaster{streams: make(map[streamKey]*streamHub)}
}

// DownscaleJPEG resizes a JPEG image proportionally when its width exceeds maxWidth.
// Returns the original bytes unchanged if maxWidth <= 0 or the image is already within bounds.
func DownscaleJPEG(jpg []byte, maxWidth, quality int) ([]byte, error) {
	if maxWidth <= 0 || len(jpg) == 0 {
		return jpg, nil
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(jpg))
	if err != nil || cfg.Width <= maxWidth || cfg.Width <= 0 || cfg.Height <= 0 {
		return jpg, nil
	}
	src, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		return nil, err
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= maxWidth || sw <= 0 || sh <= 0 {
		return jpg, nil
	}
	dw := maxWidth
	dh := (sh * dw) / sw
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := sb.Min.Y + (y*sh)/dh
		for x := 0; x < dw; x++ {
			sx := sb.Min.X + (x*sw)/dw
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	if quality <= 0 || quality > 95 {
		quality = 60
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Subscribe attaches a viewer to the ref-counted stream for (display, maxW, quality)
// and returns a channel-based frame wait helper plus an idempotent release func.
func (b *FrameBroadcaster) Subscribe(p providers.MirrorProvider, display string, maxW, quality, fps int) (func(ctx context.Context, lastSeq uint64) (sharedFrame, bool), func()) {
	if fps <= 0 || fps > 15 {
		fps = 5
	}
	key := streamKey{display: display, maxW: maxW, quality: quality}
	b.mu.Lock()
	hub, ok := b.streams[key]
	if !ok {
		ctx, cancel := context.WithCancel(context.Background())
		hub = &streamHub{
			key:      key,
			provider: p,
			refs:     1,
			fps:      fps,
			cancel:   cancel,
			cond:     make(chan struct{}),
		}
		b.streams[key] = hub
		go b.runLoop(ctx, hub)
	} else {
		hub.refs++
		hub.mu.Lock()
		if fps > hub.fps {
			hub.fps = fps
		}
		hub.mu.Unlock()
	}
	b.mu.Unlock()

	var once sync.Once
	release := func() {
		once.Do(func() {
			b.mu.Lock()
			hub.refs--
			if hub.refs <= 0 {
				delete(b.streams, key)
				hub.cancel()
			}
			b.mu.Unlock()
		})
	}
	wait := func(ctx context.Context, lastSeq uint64) (sharedFrame, bool) {
		for {
			hub.mu.Lock()
			if hub.latest.seq > lastSeq {
				f := hub.latest
				hub.mu.Unlock()
				return f, true
			}
			ch := hub.cond
			hub.mu.Unlock()
			select {
			case <-ctx.Done():
				return sharedFrame{}, false
			case <-ch:
			}
		}
	}
	return wait, release
}

func (b *FrameBroadcaster) runLoop(ctx context.Context, hub *streamHub) {
	var seq uint64
	for {
		jpg, err := hub.provider.CaptureJPEG(ctx, hub.key.maxW, hub.key.quality)
		if err == nil && hub.key.maxW > 0 {
			if scaled, sErr := DownscaleJPEG(jpg, hub.key.maxW, hub.key.quality); sErr == nil {
				jpg = scaled
			}
		}
		if ctx.Err() != nil {
			return
		}
		seq++
		hub.mu.Lock()
		hub.latest = sharedFrame{jpg: jpg, err: err, seq: seq}
		close(hub.cond)
		hub.cond = make(chan struct{})
		fps := hub.fps
		hub.mu.Unlock()

		if fps <= 0 || fps > 15 {
			fps = 5
		}
		t := time.NewTimer(time.Second / time.Duration(fps))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
