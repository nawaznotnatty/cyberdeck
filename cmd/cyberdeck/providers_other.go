//go:build !linux && !windows && !darwin

package main

import (
	"fmt"
	"runtime"

	"cyberdeck/internal/providers"
	"cyberdeck/internal/providers/fallback"
)

func newPlatformProviders() *providers.ProviderRegistry {
	return fallback.NewRegistry("unsupported_os")
}

func platformDoctorChecks() []doctorCheck {
	return []doctorCheck{
		{
			Name:   "Platform Providers",
			OK:     true,
			Detail: fmt.Sprintf("fallback providers active on %s", runtime.GOOS),
		},
	}
}
