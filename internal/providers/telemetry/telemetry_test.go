package telemetry

import (
	"context"
	"testing"
)

func TestTelemetryCollect(t *testing.T) {
	t.Parallel()
	p := New("")
	capInfo := p.Capability()
	if !capInfo.Available {
		t.Fatalf("expected telemetry available, got %+v", capInfo)
	}
	snap, err := p.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if snap.MemTotalBytes == 0 {
		t.Fatalf("expected non-zero MemTotalBytes, got %+v", snap)
	}
}
