package windows

import (
	"strings"
)

// TelemetrySource describes a user-mode telemetry source.
type TelemetrySource struct {
	Metric          string  `json:"metric"`
	UserModeAPI     string  `json:"user_mode_api"`
	PermissionClass string  `json:"permission_class"`
	RefreshHz       float64 `json:"refresh_hz"`
}

// DeclaredSources returns the ADR 0006 closed table of user-mode Windows APIs.
func DeclaredSources() []TelemetrySource {
	return []TelemetrySource{
		{
			Metric:          "cpu",
			UserModeAPI:     "GetSystemTimes",
			PermissionClass: "user",
			RefreshHz:       10.0,
		},
		{
			Metric:          "memory",
			UserModeAPI:     "GlobalMemoryStatusEx",
			PermissionClass: "user",
			RefreshHz:       10.0,
		},
		{
			Metric:          "network",
			UserModeAPI:     "GetIfTable2",
			PermissionClass: "user",
			RefreshHz:       5.0,
		},
		{
			Metric:          "disk",
			UserModeAPI:     "GetDiskFreeSpaceExW",
			PermissionClass: "user",
			RefreshHz:       5.0,
		},
		{
			Metric:          "audio",
			UserModeAPI:     "Core Audio COM user-mode",
			PermissionClass: "user",
			RefreshHz:       1.0,
		},
		{
			Metric:          "media",
			UserModeAPI:     "WinRT Media Session API",
			PermissionClass: "user",
			RefreshHz:       1.0,
		},
		{
			Metric:          "tray",
			UserModeAPI:     "Shell_NotifyIconW",
			PermissionClass: "user",
			RefreshHz:       0.5,
		},
	}
}

// ValidateNoRing0 rejects known ring-0 modules that would violate ADR 0006.
func ValidateNoRing0(loadedModules []string) error {
	forbidden := []string{
		"winring0",
		"inpout",
		"rtcore",
		"eneio",
		"msio",
		"asusgio",
	}
	for _, mod := range loadedModules {
		lowerMod := strings.ToLower(mod)
		for _, bad := range forbidden {
			if strings.Contains(lowerMod, bad) {
				return ErrRing0Detected{Module: mod, Detected: bad}
			}
		}
	}
	return nil
}

// ErrRing0Detected is returned when a ring-0 module is detected.
type ErrRing0Detected struct {
	Module   string
	Detected string
}

func (e ErrRing0Detected) Error() string {
	return "ring-0 module detected: " + e.Module
}

// ComputeCPUPercent calculates CPU usage from Windows GetSystemTimes deltas.
// Windows kernelDelta includes idleDelta, so total = kernelDelta + userDelta.
// Returns clamped value [0, 100].
func ComputeCPUPercent(idleDelta, kernelDelta, userDelta uint64) float64 {
	total := kernelDelta + userDelta
	if total == 0 {
		return 0
	}
	busy := total - idleDelta
	if idleDelta >= total {
		return 0
	}
	pct := float64(busy) / float64(total) * 100
	if pct > 100 {
		return 100
	}
	return pct
}

// ComputeDiskUsagePercent calculates disk usage percentage.
// Returns 0 if totalBytes is 0 or freeBytes >= totalBytes.
// Returns clamped value [0, 100].
func ComputeDiskUsagePercent(totalBytes, freeBytes uint64) float64 {
	if totalBytes == 0 {
		return 0
	}
	if freeBytes >= totalBytes {
		return 0
	}
	used := totalBytes - freeBytes
	pct := float64(used) / float64(totalBytes) * 100
	if pct > 100 {
		return 100
	}
	return pct
}
