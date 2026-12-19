package darwin

import (
	"cyberdeck/internal/providers"
)

// NewRegistry creates a ProviderRegistry with darwin-specific implementations
// for Telemetry, Audio, Media, Input, WindowMgr, and Ops.
func NewRegistry() *providers.ProviderRegistry {
	return &providers.ProviderRegistry{
		Telemetry: &darwinTelemetry{},
		Audio:     &darwinAudio{},
		Media:     &darwinMedia{},
		Input:     &darwinInput{},
		WindowMgr: &darwinWindowMgr{},
		Ops:       &darwinOps{},
	}
}
