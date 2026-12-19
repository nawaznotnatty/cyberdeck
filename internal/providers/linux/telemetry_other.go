//go:build !linux

package linux

import (
	"context"
	"time"

	"cyberdeck/internal/providers"
)

// telemetryProvider is a stub implementation for non-Linux platforms.
type telemetryProvider struct{}

// NewTelemetry creates a stub telemetry provider for non-Linux platforms.
func NewTelemetry() providers.TelemetryProvider {
	return &telemetryProvider{}
}

func (t *telemetryProvider) Name() string {
	return "linux_telemetry"
}

func (t *telemetryProvider) Available() (bool, string) {
	return false, "unsupported_os"
}

func (t *telemetryProvider) GetSnapshot(ctx context.Context) (*providers.TelemetrySnapshot, error) {
	return nil, nil
}

func (t *telemetryProvider) StreamDeltas(ctx context.Context, interval time.Duration) (<-chan providers.TelemetrySnapshot, error) {
	ch := make(chan providers.TelemetrySnapshot)
	close(ch)
	return ch, nil
}

func (t *telemetryProvider) Subscribe(channel string) error {
	return nil
}

func (t *telemetryProvider) Unsubscribe(channel string) error {
	return nil
}
