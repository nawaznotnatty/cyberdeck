//go:build linux

package main

import "golang.org/x/sys/unix"

const (
	termiosGetReq = unix.TCGETS
	termiosSetReq = unix.TCSETS
)
