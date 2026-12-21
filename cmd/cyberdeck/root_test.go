package main

import (
	"os"
	"runtime"
	"testing"
)

func TestVerifyExecutionPrivileges(t *testing.T) {
	t.Parallel()
	isRoot := runtime.GOOS != "windows" && os.Geteuid() == 0

	errWithoutAllowRoot := checkRoot(false)
	errWithAllowRoot := checkRoot(true)

	if isRoot {
		if errWithoutAllowRoot == nil {
			t.Fatal("expected error when running as root without --allow-root, got nil")
		}
		if errWithAllowRoot != nil {
			t.Fatalf("expected success when running as root with --allow-root, got %v", errWithAllowRoot)
		}
	} else {
		if errWithoutAllowRoot != nil {
			t.Fatalf("expected success when running as non-root, got %v", errWithoutAllowRoot)
		}
		if errWithAllowRoot != nil {
			t.Fatalf("expected success when running as non-root with --allow-root, got %v", errWithAllowRoot)
		}
	}
}
