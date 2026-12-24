//go:build darwin || freebsd || openbsd || netbsd

package main

import "golang.org/x/sys/unix"

const (
	termiosGetReq = unix.TIOCGETA
	termiosSetReq = unix.TIOCSETA
)
