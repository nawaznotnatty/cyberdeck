//go:build darwin

package audio

import (
	"context"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

var _ providers.AudioPeakProvider = (*Provider)(nil)

// OutputPeak returns an unavailable peak reading on macOS without CGO or microphone capture.
func (p *Provider) OutputPeak(ctx context.Context) (providers.AudioPeak, error) {
	if ctx != nil && ctx.Err() != nil {
		return providers.AudioPeak{}, ctx.Err()
	}
	return providers.AudioPeak{
		Available: false,
		Source:    "macos-coreaudio-no-capture",
		UpdatedAt: time.Now().UTC(),
	}, nil
}

// Close releases any held peak monitor resources (no-op on macOS).
func (p *Provider) Close() error {
	return nil
}
