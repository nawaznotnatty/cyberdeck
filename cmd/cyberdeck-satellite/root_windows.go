//go:build windows

package main

// verifyExecutionPrivileges on Windows no-ops for UID-based root checks.
// Windows user-mode execution is governed by standard token privileges and UAC.
func verifyExecutionPrivileges(allowRoot bool) error {
	return nil
}
