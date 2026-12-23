//go:build windows

package main

import (
	"os"
	"syscall"
)

const attachParentProcess = ^uint32(0) // ATTACH_PARENT_PROCESS = -1

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procAttachConsole = kernel32.NewProc("AttachConsole")
)

func init() {
	// Windows release builds use -H=windowsgui; attach parent console when stdout
	// is unattached (not redirected to a pipe/file) so CLI flags emit output.
	if _, err := os.Stdout.Stat(); err != nil {
		if r1, _, _ := procAttachConsole.Call(uintptr(attachParentProcess)); r1 != 0 {
			if f, openErr := os.OpenFile("CONOUT$", os.O_WRONLY, 0); openErr == nil {
				os.Stdout = f
				os.Stderr = f
			}
		}
	}
}

func checkRoot(allowRoot bool) error {
	_ = allowRoot
	return nil
}
