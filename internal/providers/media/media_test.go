package media

import (
	"context"
	"strings"
	"testing"
)

func TestMediaProviderBasics(t *testing.T) {
	t.Parallel()
	p := New()
	if p == nil {
		t.Fatal("New() returned nil")
	}
	capInfo := p.Capability()
	if capInfo.Backend == "" {
		t.Fatal("expected non-empty media backend name")
	}
	// Unsupported commands must return an explicit error when a backend is reachable or fail cleanly.
	err := p.Command(context.Background(), "NotARealCommand", 0)
	if err == nil {
		t.Fatal("expected error for unsupported media command")
	}
	// State must always return a bounded/non-panicking snapshot (even headless with no D-Bus session).
	st, stateErr := p.State(context.Background())
	if stateErr == nil && strings.TrimSpace(st.Status) == "" {
		t.Fatalf("expected non-empty playback status when State succeeds, got %+v", st)
	}
}
