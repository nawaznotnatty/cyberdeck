//go:build windows

package main

func verifyExecutionPrivileges(allowRoot bool) error {
	_ = allowRoot
	return nil
}
