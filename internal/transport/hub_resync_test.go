package transport

import (
	"testing"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

func TestHubOverflowEmitsResync(t *testing.T) {
	t.Parallel()
	h := NewHub(128)
	sess := h.Register("s1", "dev1", "ws", []domain.Scope{domain.ScopeHUDView}, func() {})
	if sess == nil {
		t.Fatal("expected session registration")
	}
	defer h.Unregister("s1")

	// Fill the 64-slot buffer and overflow by 3 messages.
	for i := 0; i < 67; i++ {
		h.Publish(Envelope{Type: "telemetry.snapshot", Payload: i}, domain.ScopeHUDView)
	}
	// Drain all queued envelopes so room opens for state.resync + next message.
	for len(sess.send) > 0 {
		<-sess.send
	}
	h.Publish(Envelope{Type: "telemetry.snapshot", Payload: 999}, domain.ScopeHUDView)

	first := <-sess.send
	if first.Type != "state.resync" {
		t.Fatalf("expected state.resync after overflow recovery, got %q", first.Type)
	}
	payload, ok := first.Payload.(map[string]any)
	if !ok || payload["dropped"] != uint64(3) {
		t.Fatalf("unexpected resync payload: %#v", first.Payload)
	}
	second := <-sess.send
	if second.Type != "telemetry.snapshot" {
		t.Fatalf("expected normal message after state.resync, got %q", second.Type)
	}
}
