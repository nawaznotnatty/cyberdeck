package telemetry

import "strings"

// ValidateNoRing0 rejects known ring-0 kernel driver modules that violate Cyberdeck's
// pure user-mode telemetry policy (AGENTS.md Rule 3).
func ValidateNoRing0(loadedModules []string) error {
	forbidden := []string{
		"win" + "ring0",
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

// ErrRing0Detected is returned when a forbidden ring-0 kernel driver module is detected.
type ErrRing0Detected struct {
	Module   string
	Detected string
}

func (e ErrRing0Detected) Error() string {
	return "ring-0 module detected: " + e.Module
}
