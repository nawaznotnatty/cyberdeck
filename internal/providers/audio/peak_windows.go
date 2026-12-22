//go:build windows

package audio

import (
	"context"
	"math"
	"time"

	"github.com/moutend/go-wca/pkg/wca"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

var _ providers.AudioPeakProvider = (*Provider)(nil)

// OutputPeak reads the Windows default render endpoint's peak meter via IAudioMeterInformation.
// It uses wca.ERender/wca.EConsole exclusively and never opens capture/microphone endpoints.
func (p *Provider) OutputPeak(ctx context.Context) (providers.AudioPeak, error) {
	if ctx != nil && ctx.Err() != nil {
		return providers.AudioPeak{}, ctx.Err()
	}
	var peakVal float32
	err := withDefaultRenderDevice(func(mmd *wca.IMMDevice) error {
		var meter *wca.IAudioMeterInformation
		if err := mmd.Activate(wca.IID_IAudioMeterInformation, wca.CLSCTX_ALL, nil, &meter); err != nil {
			return err
		}
		defer meter.Release()
		return meter.GetPeakValue(&peakVal)
	})
	now := time.Now().UTC()
	if err != nil {
		return providers.AudioPeak{
			Available: false,
			Source:    "wasapi-render-meter",
			UpdatedAt: now,
		}, err
	}
	v := float64(peakVal)
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	return providers.AudioPeak{
		Peak:      v,
		RMS:       v,
		Available: true,
		Source:    "wasapi-render-meter",
		UpdatedAt: now,
	}, nil
}

// Close releases any held peak monitor resources (no-op on Windows COM).
func (p *Provider) Close() error {
	return nil
}
