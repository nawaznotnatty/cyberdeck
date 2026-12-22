//go:build windows

package input

import (
	"context"
	"fmt"
	"syscall"
	"unicode/utf16"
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
	mouseEventMiddleDn = 0x0020
	mouseEventMiddleUp = 0x0040
	mouseEventWheel    = 0x0800
	keyEventKeyUp      = 0x0002
	keyEventUnicode    = 0x0004
)

// mouseInput matches Win32 INPUT (40 bytes on amd64/arm64).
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

// keybdInput matches Win32 INPUT with KEYBDINPUT union member (40 bytes on amd64/arm64).
type keybdInput struct {
	typ       uint32
	_pad      uint32
	wVk       uint16
	wScan     uint16
	dwFlags   uint32
	time      uint32
	_pad2     uint32
	extraInfo uintptr
	_tail     [8]byte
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
		sent, _, err := procSendInput.Call(1, uintptr(unsafe.Pointer(&mi)), unsafe.Sizeof(mi))
		if sent != 1 {
			return fmt.Errorf("SendInput move sent %d/1: %w", sent, err)
		}
		return nil
	case "click":
		dn, up := uint32(mouseEventLeftDown), uint32(mouseEventLeftUp)
		switch ev.Button {
		case "right":
			dn, up = mouseEventRightDn, mouseEventRightUp
		case "middle":
			dn, up = mouseEventMiddleDn, mouseEventMiddleUp
		}
		if ev.Down != nil {
			flag := up
			if *ev.Down {
				flag = dn
			}
			mi := mouseInput{typ: inputMouse, dwFlags: flag}
			sent, _, err := procSendInput.Call(1, uintptr(unsafe.Pointer(&mi)), unsafe.Sizeof(mi))
			if sent != 1 {
				return fmt.Errorf("SendInput click sent %d/1: %w", sent, err)
			}
			return nil
		}
		mi := [2]mouseInput{
			{typ: inputMouse, dwFlags: dn},
			{typ: inputMouse, dwFlags: up},
		}
		sent, _, err := procSendInput.Call(2, uintptr(unsafe.Pointer(&mi[0])), unsafe.Sizeof(mi[0]))
		if sent != 2 {
			return fmt.Errorf("SendInput click sent %d/2: %w", sent, err)
		}
		return nil
	case "scroll":
		mi := mouseInput{typ: inputMouse, mouseData: uint32(ev.DY * 120), dwFlags: mouseEventWheel}
		sent, _, err := procSendInput.Call(1, uintptr(unsafe.Pointer(&mi)), unsafe.Sizeof(mi))
		if sent != 1 {
			return fmt.Errorf("SendInput scroll sent %d/1: %w", sent, err)
		}
		return nil
	case "text":
		units := utf16.Encode([]rune(ev.Text))
		if len(units) == 0 {
			return nil
		}
		inputs := make([]keybdInput, 0, len(units)*2)
		for _, u := range units {
			inputs = append(inputs,
				keybdInput{typ: inputKeyboard, wScan: u, dwFlags: keyEventUnicode},
				keybdInput{typ: inputKeyboard, wScan: u, dwFlags: keyEventUnicode | keyEventKeyUp},
			)
		}
		sent, _, err := procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
		if sent != uintptr(len(inputs)) {
			return fmt.Errorf("SendInput text sent %d/%d: %w", sent, len(inputs), err)
		}
		return nil
	default:
		return fmt.Errorf("unsupported win32 input event kind %q", ev.Kind)
	}
}
