//go:build !windows

package main

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

func enableRawTerminal(in io.Reader, _ io.Writer) (restore func(), isTTY bool) {
	f, ok := in.(*os.File)
	if !ok {
		return func() {}, false
	}
	fd := int(f.Fd())
	oldState, err := unix.IoctlGetTermios(fd, termiosGetReq)
	if err != nil {
		return func() {}, false
	}
	raw := *oldState
	raw.Lflag &^= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Iflag &^= unix.IXON | unix.ICRNL
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(fd, termiosSetReq, &raw); err != nil {
		return func() {}, false
	}
	return func() {
		_ = unix.IoctlSetTermios(fd, termiosSetReq, oldState)
	}, true
}

func queryTerminalSize(out io.Writer) (cols, rows int) {
	if f, ok := out.(*os.File); ok {
		if ws, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ); err == nil && ws.Col > 0 && ws.Row > 0 {
			return int(ws.Col), int(ws.Row)
		}
	}
	return 80, 24
}
