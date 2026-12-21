//go:build !windows

package main

import (
	"os"

	"github.com/nawaznotnatty/cyberdeck/internal/satellite"
)

func verifyExecutionPrivileges(allowRoot bool) error {
	return satellite.VerifyPrivilegePolicy(os.Geteuid(), allowRoot)
}
