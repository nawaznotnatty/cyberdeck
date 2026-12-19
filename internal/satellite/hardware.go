package satellite

import (
	"fmt"
	"os"
	"runtime"
)

// HardwareStatus represents the result of hardware capability probing.
type HardwareStatus struct {
	Enabled      bool
	Reason       string
	Capabilities map[string]bool
}

// ProbeHardware probes available hardware capabilities.
// When enabled is false, returns disabled status with reason (ADR 0006 opt-in).
// When enabled is true, probes for uinput, gpiochip, backlight without requiring root.
func ProbeHardware(enabled bool) HardwareStatus {
	if !enabled {
		return HardwareStatus{
			Enabled: false,
			Reason:  "hardware access not enabled; pass --enable-hardware to opt in (ADR 0006)",
			Capabilities: map[string]bool{
				"uinput":    false,
				"gpiochip":  false,
				"backlight": false,
			},
		}
	}

	caps := map[string]bool{
		"uinput":    false,
		"gpiochip":  false,
		"backlight": false,
	}

	// Probe /dev/uinput (Linux input injection)
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/dev/uinput"); err == nil {
			caps["uinput"] = true
		}

		// Probe /dev/gpiochip* (Linux GPIO)
		for i := 0; i < 8; i++ {
			if _, err := os.Stat(fmt.Sprintf("/dev/gpiochip%d", i)); err == nil {
				caps["gpiochip"] = true
				break
			}
		}

		// Probe /sys/class/backlight (backlight control)
		entries, err := os.ReadDir("/sys/class/backlight")
		if err == nil && len(entries) > 0 {
			caps["backlight"] = true
		}
	}

	return HardwareStatus{
		Enabled:      true,
		Reason:       "",
		Capabilities: caps,
	}
}

// VerifyPrivilegePolicy enforces Invariant 8: refuse to run as root (euid 0)
// unless allowRoot is explicitly true.
func VerifyPrivilegePolicy(euid int, allowRoot bool) error {
	if euid == 0 && !allowRoot {
		return fmt.Errorf("SECURITY ERROR: refusing to run with root privileges (EUID 0) without --allow-root\n" +
			"Cyberdeck satellite is designed to run under an unprivileged user account to enforce system safety\n" +
			"and preserve isolation boundaries between the host machine and connected client surfaces.\n" +
			"If executing inside an isolated container, appliance, or dedicated edge node, pass --allow-root explicitly.")
	}
	return nil
}
