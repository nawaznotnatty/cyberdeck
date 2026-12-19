//go:build windows

package main

import (
	"fmt"
	"strings"

	"cyberdeck/internal/providers"
	"cyberdeck/internal/providers/windows"
)

func newPlatformProviders() *providers.ProviderRegistry {
	return fillMissingProviders(windows.NewRegistry(), "unsupported_on_windows")
}

func platformDoctorChecks() []doctorCheck {
	sources := windows.DeclaredSources()
	rows := make([]string, 0, len(sources))
	for _, s := range sources {
		rows = append(rows, fmt.Sprintf("%s(%s@%.1fHz)", s.Metric, s.UserModeAPI, s.RefreshHz))
	}

	// Verify declared user-mode DLL surface contains zero ring-0 drivers.
	ring0Err := windows.ValidateNoRing0([]string{"kernel32.dll", "user32.dll", "iphlpapi.dll", "ole32.dll"})
	ring0Detail := "verified user-mode DLL surface only (zero ring-0 drivers)"
	if ring0Err != nil {
		ring0Detail = ring0Err.Error()
	}

	return []doctorCheck{
		{
			Name:   "Windows Declared Telemetry Table (ADR 0006)",
			OK:     len(sources) >= 5,
			Detail: strings.Join(rows, ", "),
		},
		{
			Name:   "Zero Ring-0 Module Audit (ADR 0006)",
			OK:     ring0Err == nil,
			Detail: ring0Detail,
		},
	}
}
