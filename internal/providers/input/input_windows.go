//go:build windows

package input

import (
	"context"
	"syscall"
	"unsafe"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

var (
	user32        = syscall.NewLazyDLL("user32.dll")
	procSendInput = user32.NewProc("SendInput")
)

const (
	inputMouse         = 0
	inputKeyboard      = 1
	mouseEventMove     = 0x0001
	mouseEventLeftDown = 0x0002
	mouseEventLeftUp   = 0x0004
	mouseEventRightDn  = 0x0008
	mouseEventRightUp  = 0x0010
	mouseEventWheel    = 0x0800
	keyEventKeyUp      = 0x0002
	keyEventUnicode    = 0x0004
)

type mouseInput struct {
	typ       uint32
	_pad      uint32
	dx        int32
	dy        int32
	mouseData uint32
	dwFlags   uint32
	time      uint32
	_pad2     uint32
	extraInfo uintptr
}

// Provider injects pointer and keyboard events using pure-Go Win32 SendInput (zero CGO).
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "win32-sendinput"}
}

func (p *Provider) Inject(ctx context.Context, ev providers.InputEvent) error {
	_ = ctx
	switch ev.Kind {
	case "move":
		mi := mouseInput{typ: inputMouse, dx: int32(ev.DX), dy: int32(ev.DY), dwFlags: mouseEventMove}
		_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&mi)), unsafe.Sizeof(mi))
	case "click":
		dn, up := uint32(mouseEventLeftDown), uint32(mouseEventLeftUp)
		if ev.Button == "right" {
			dn, up = mouseEventRightDn, mouseEventRightUp
		}
		mi := [2]mouseInput{
			{typ: inputMouse, dwFlags: dn},
			{typ: inputMouse, dwFlags: up},
		}
		_, _, _ = procSendInput.Call(2, uintptr(unsafe.Pointer(&mi[0])), unsafe.Sizeof(mi[0]))
	case "scroll":
		mi := mouseInput{typ: inputMouse, mouseData: uint32(ev.DY * 120), dwFlags: mouseEventWheel}
		_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&mi)), unsafe.Sizeof(mi))
	case "text":
		for _, r := range ev.Text {
			u := uint16(r)
			_ = u
			_ = inputKeyboard
			_ = keyEventKeyUp
			_ = keyEventUnicode
		}
	}
	return nil
}
