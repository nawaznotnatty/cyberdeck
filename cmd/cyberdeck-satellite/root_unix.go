//go:build !windows

package main

import (
	"fmt"
	"os"
)

// verifyExecutionPrivileges checks whether the process is executing with root/superuser privileges.
// This is Invariant 8: refuse to run as root (euid 0) unless --allow-root is explicitly passed.
func verifyExecutionPrivileges(allowRoot bool) error {
	if os.Geteuid() == 0 && !allowRoot {
		return fmt.Errorf("SECURITY ERROR: refusing to run with root privileges (EUID 0) without --allow-root\n" +
			"Cyberdeck satellite is designed to run under an unprivileged user account to enforce system safety\n" +
			"and preserve isolation boundaries between the host machine and connected client surfaces.\n" +
			"If executing inside an isolated container, appliance, or dedicated edge node, pass --allow-root explicitly.")
	}
	return nil
}
