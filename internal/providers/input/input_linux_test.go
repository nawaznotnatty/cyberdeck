//go:build linux

package input

import (
	"context"
	"testing"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func TestXdotoolKeyRejectsFlagInjection(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"", "--file=/etc/passwd", "-delay", "a;id", "Return\nexec", "a b"} {
		if isSafeXdotoolKey(bad) {
			t.Errorf("expected key %q to be rejected", bad)
		}
		if err := runXdotool(context.Background(), providers.InputEvent{Kind: "key", Key: bad}); err == nil {
			t.Errorf("expected runXdotool to reject key %q", bad)
		}
	}
	for _, ok := range []string{"Return", "ctrl+c", "XF86AudioMute", "Super_L+1"} {
		if !isSafeXdotoolKey(ok) {
			t.Errorf("expected key %q to be allowed", ok)
		}
	}
}

func TestEncodeInputEventSizes(t *testing.T) {
	t.Parallel()
	b64 := encodeInputEvent(evKey, btnMiddle, 1, 64)
	if len(b64) != 24 || b64[16] != evKey || b64[18] != 0x12 || b64[19] != 0x01 || b64[20] != 1 {
		t.Fatalf("unexpected 64-bit input_event: %x", b64)
	}
	b32 := encodeInputEvent(evRel, relWheel, 1, 32)
	if len(b32) != 16 || b32[8] != evRel || b32[10] != relWheel || b32[12] != 1 {
		t.Fatalf("unexpected 32-bit input_event: %x", b32)
	}
}
