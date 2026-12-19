//go:build linux

package main

import (
	"fmt"
	"strings"

	"cyberdeck/internal/providers"
	"cyberdeck/internal/providers/linux"
)

func newPlatformProviders() *providers.ProviderRegistry {
	return fillMissingProviders(linux.NewRegistry(), "unsupported_on_linux")
}

func platformDoctorChecks() []doctorCheck {
	report := linux.SelectionReport()
	parts := make([]string, 0, len(report))
	for _, entry := range report {
		parts = append(parts, fmt.Sprintf("%+v", entry))
	}
	detail := "no providers reported"
	if len(parts) > 0 {
		detail = strings.Join(parts, "; ")
	}
	return []doctorCheck{
		{
			Name:   "Linux Provider Selection Order (ADR 0006)",
			OK:     len(report) > 0,
			Detail: detail,
		},
	}
}
