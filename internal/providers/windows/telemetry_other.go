//go:build !windows

package windows

import (
	"context"
	"time"

	"cyberdeck/internal/providers"
)

// stubTelemetry is a no-op telemetry implementation for non-Windows platforms.
type stubTelemetry struct{}

func NewTelemetry() *stubTelemetry {
	return &stubTelemetry{}
}

func (t *stubTelemetry) Name() string {
	return "windows_telemetry"
}

func (t *stubTelemetry) Available() (bool, string) {
	return false, "unsupported_os"
}

func (t *stubTelemetry) GetSnapshot(ctx context.Context) (*providers.TelemetrySnapshot, error) {
	return nil, ErrUnavailable
}

func (t *stubTelemetry) StreamDeltas(ctx context.Context, interval time.Duration) (<-chan providers.TelemetrySnapshot, error) {
	ch := make(chan providers.TelemetrySnapshot)
	close(ch)
	return ch, nil
}

func (t *stubTelemetry) Subscribe(channel string) error {
	return nil
}

func (t *stubTelemetry) Unsubscribe(channel string) error {
	return nil
}
