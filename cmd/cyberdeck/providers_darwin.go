//go:build darwin

package main

import (
	"cyberdeck/internal/providers"
	"cyberdeck/internal/providers/darwin"
)

func newPlatformProviders() *providers.ProviderRegistry {
	return fillMissingProviders(darwin.NewRegistry(), "unsupported_on_darwin")
}

func platformDoctorChecks() []doctorCheck {
	return []doctorCheck{
		{
			Name:   "macOS User-Mode Providers (ADR 0006)",
			OK:     true,
			Detail: "telemetry(vm_stat/sysctl/df/netstat), desktop(osascript), ops(allowlist)",
		},
	}
}
