//go:build windows

package main

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

func enableRawTerminal(in io.Reader, out io.Writer) (restore func(), isTTY bool) {
	fIn, ok := in.(*os.File)
	if !ok {
		return func() {}, false
	}
	hIn := windows.Handle(fIn.Fd())
	var oldInMode uint32
	if err := windows.GetConsoleMode(hIn, &oldInMode); err != nil {
		return func() {}, false
	}

	rawIn := oldInMode &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT)
	rawIn |= windows.ENABLE_VIRTUAL_TERMINAL_INPUT
	if err := windows.SetConsoleMode(hIn, rawIn); err != nil {
		return func() {}, false
	}

	var restoreOut func()
	if fOut, ok := out.(*os.File); ok {
		hOut := windows.Handle(fOut.Fd())
		var oldOutMode uint32
		if err := windows.GetConsoleMode(hOut, &oldOutMode); err == nil {
			_ = windows.SetConsoleMode(hOut, oldOutMode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
			restoreOut = func() {
				_ = windows.SetConsoleMode(hOut, oldOutMode)
			}
		}
	}

	return func() {
		_ = windows.SetConsoleMode(hIn, oldInMode)
		if restoreOut != nil {
			restoreOut()
		}
	}, true
}

func queryTerminalSize(out io.Writer) (cols, rows int) {
	if fOut, ok := out.(*os.File); ok {
		var info windows.ConsoleScreenBufferInfo
		if err := windows.GetConsoleScreenBufferInfo(windows.Handle(fOut.Fd()), &info); err == nil {
			cols = int(info.Window.Right - info.Window.Left + 1)
			rows = int(info.Window.Bottom - info.Window.Top + 1)
			if cols > 0 && rows > 0 {
				return cols, rows
			}
		}
	}
	return 80, 24
}
