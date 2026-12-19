package fallback

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"cyberdeck/internal/providers"
)

func TestContractFallbackRegistry(t *testing.T) {
	reg := NewRegistry("headless_mode")
	if reg == nil {
		t.Fatal("NewRegistry returned nil")
	}

	checks := []struct {
		name string
		fn   func() (bool, string)
	}{
		{"telemetry", reg.Telemetry.Available},
		{"audio", reg.Audio.Available},
		{"media", reg.Media.Available},
		{"input", reg.Input.Available},
		{"mirror", reg.Mirror.Available},
		{"pty", reg.PTY.Available},
		{"window_mgr", reg.WindowMgr.Available},
		{"feeds", reg.Feeds.Available},
		{"ops", reg.Ops.Available},
		{"tray", reg.Tray.Available},
	}
	for _, c := range checks {
		avail, reason := c.fn()
		if avail || reason != "headless_mode" {
			t.Fatalf("fallback %s.Available() = (%v, %q), want (false, headless_mode)", c.name, avail, reason)
		}
	}

	if _, err := reg.Telemetry.GetSnapshot(context.Background()); err == nil {
		t.Fatal("fallback Telemetry.GetSnapshot must return unavailable error")
	}
	if _, err := reg.WindowMgr.ListWindows(context.Background()); err == nil {
		t.Fatal("fallback WindowMgr.ListWindows must return unavailable error")
	}
	if _, err := reg.Ops.ExecuteAction(context.Background(), "ping", nil); err == nil {
		t.Fatal("fallback Ops.ExecuteAction must return unavailable error")
	}
}

func TestContractStreamDeltasLifecycle(t *testing.T) {
	var calls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())

	ch, err := StreamDeltas(ctx, 15*time.Millisecond, func(context.Context) (*providers.TelemetrySnapshot, error) {
		n := calls.Add(1)
		return &providers.TelemetrySnapshot{
			Timestamp:  time.Now(),
			CPUPercent: float64(n),
		}, nil
	})
	if err != nil {
		cancel()
		t.Fatalf("StreamDeltas: %v", err)
	}

	select {
	case snap := <-ch:
		if snap.CPUPercent < 1 {
			t.Fatalf("unexpected first snapshot: %+v", snap)
		}
	case <-time.After(time.Second):
		cancel()
		t.Fatal("timed out waiting for StreamDeltas event")
	}

	cancel()
	deadline := time.After(time.Second)
	for {
		select {
		case _, open := <-ch:
			if !open {
				return
			}
		case <-deadline:
			t.Fatal("StreamDeltas channel did not close after context cancel")
		}
	}
}
