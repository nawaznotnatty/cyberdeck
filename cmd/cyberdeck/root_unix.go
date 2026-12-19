//go:build !windows

package main

import (
	"fmt"
	"os"
)

func checkRoot(allowRoot bool) error {
	if os.Geteuid() == 0 && !allowRoot {
		return fmt.Errorf("refusing to run cyberdeck as root (UID 0); pass --allow-root only if you understand the risk (hardware hooks belong in cyberdeck-satellite)")
	}
	return nil
}
