//go:build windows

package main

// verifyExecutionPrivileges on Windows no-ops for UID-based root checks.
func verifyExecutionPrivileges(allowRoot bool) error {
	// Windows user-mode execution is governed by standard token privileges and UAC.
	return nil
}
