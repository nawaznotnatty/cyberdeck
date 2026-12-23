//go:build linux || windows

package tray

import (
	"bytes"
	"context"
	"image/png"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func TestTrayProviderHeadlessAndIcon(t *testing.T) {
	t.Parallel()

	p := New(true, nil)
	capInfo := p.Capability()
	if capInfo.Available || capInfo.Backend != "headless" {
		t.Fatalf("unexpected headless capability: %+v", capInfo)
	}
	// SetStatus before Run must be a safe no-op.
	p.SetStatus("ready")

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := p.Run(ctx, providers.TrayCallbacks{}); err != nil {
		t.Fatalf("headless Run returned error: %v", err)
	}

	// Verify active provider reports zero-cgo backend without starting GUI loop.
	active := New(false, nil)
	if !active.Capability().Available || active.Capability().Backend != "gogpu-systray-zero-cgo" {
		t.Fatalf("unexpected active capability: %+v", active.Capability())
	}

	// Verify monochrome tray icon encodes as valid PNG.
	raw := monochromeIconPNG()
	if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
		t.Fatalf("monochromeIconPNG produced invalid PNG: %v", err)
	}
}
