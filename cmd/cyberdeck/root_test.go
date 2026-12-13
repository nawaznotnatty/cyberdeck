package main

import (
	"os"
	"runtime"
	"testing"
)

func TestVerifyExecutionPrivileges(t *testing.T) {
	// If running as non-root, verifyExecutionPrivileges(false) should always pass.
	// If running as root, verifyExecutionPrivileges(true) must pass while verifyExecutionPrivileges(false) must fail on unix.
	isRoot := false
	if runtime.GOOS != "windows" {
		isRoot = (os.Geteuid() == 0)
	}

	errWithoutAllowRoot := verifyExecutionPrivileges(false)
	errWithAllowRoot := verifyExecutionPrivileges(true)

	if isRoot {
		if errWithoutAllowRoot == nil {
			t.Errorf("expected error when running as root without --allow-root, got nil")
		}
		if errWithAllowRoot != nil {
			t.Errorf("expected success when running as root with --allow-root, got %v", errWithAllowRoot)
		}
	} else {
		if errWithoutAllowRoot != nil {
			t.Errorf("expected success when running as non-root, got %v", errWithoutAllowRoot)
		}
		if errWithAllowRoot != nil {
			t.Errorf("expected success when running as non-root with allow-root flag, got %v", errWithAllowRoot)
		}
	}
}
