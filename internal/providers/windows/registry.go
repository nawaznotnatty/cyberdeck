package windows

import (
	"cyberdeck/internal/providers"
)

// NewRegistry creates a ProviderRegistry with Windows user-mode implementations.
func NewRegistry() *providers.ProviderRegistry {
	return &providers.ProviderRegistry{
		Telemetry: NewTelemetry(),
		Audio:     NewAudio(),
		Media:     NewMedia(),
		Input:     NewInput(),
		WindowMgr: NewWindowMgr(),
		Ops:       NewOps(),
		Tray:      NewTray(),
	}
}
