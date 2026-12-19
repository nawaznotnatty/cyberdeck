//go:build linux

package audio

import (
	"context"
	"testing"
)

func TestLinuxAudioStateNoPanic(t *testing.T) {
	t.Parallel()
	p := New()
	if !p.Capability().Available {
		t.Skip("PulseAudio/PipeWire session socket unavailable")
	}
	st, err := p.State(context.Background())
	if err != nil {
		t.Fatalf("State() failed: %v", err)
	}
	if st.MasterVolume < 0 || st.MasterVolume > 1.6 {
		t.Fatalf("unexpected MasterVolume: %v", st.MasterVolume)
	}
}
