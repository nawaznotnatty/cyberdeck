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
