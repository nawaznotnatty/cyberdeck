package satellite

import (
	"fmt"
	"os"
	"runtime"
)

// HardwareStatus describes optional SBC/edge hardware hook availability.
// Hooks are always disabled unless explicitly opted in via --satellite-hardware.
type HardwareStatus struct {
	Enabled            bool   `json:"enabled"`
	Reason             string `json:"reason,omitempty"`
	UInputAvailable    bool   `json:"uinput_available"`
	GPIOAvailable      bool   `json:"gpio_available"`
	BacklightAvailable bool   `json:"backlight_available"`
}

// ProbeHardware inspects optional edge/SBC device hooks only when optIn is true.
func ProbeHardware(optIn bool) HardwareStatus {
	if !optIn {
		return HardwareStatus{
			Enabled: false,
			Reason:  "disabled_by_default_opt_in_required",
		}
	}

	st := HardwareStatus{
		Enabled: true,
	}
	if runtime.GOOS != "linux" {
		st.Reason = "sbc_hardware_hooks_linux_only"
		return st
	}

	if _, err := os.Stat("/dev/uinput"); err == nil {
		st.UInputAvailable = true
	}
	if _, err := os.Stat("/dev/gpiochip0"); err == nil {
		st.GPIOAvailable = true
	}
	if _, err := os.Stat("/sys/class/backlight"); err == nil {
		st.BacklightAvailable = true
	}
	return st
}

// VerifyPrivilegePolicy refuses direct root execution (euid == 0) unless --allow-root is passed.
func VerifyPrivilegePolicy(euid int, allowRoot bool) error {
	if euid == 0 && !allowRoot {
		return fmt.Errorf("SECURITY ERROR: refusing to run cyberdeck-satellite as root (euid=0) without --allow-root")
	}
	return nil
}
