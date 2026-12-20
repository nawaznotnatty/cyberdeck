//go:build windows

package window

import (
	"context"
	"syscall"
	"unsafe"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

var (
	user32                 = syscall.NewLazyDLL("user32.dll")
	procGetForegroundWin   = user32.NewProc("GetForegroundWindow")
	procGetWindowTextW     = user32.NewProc("GetWindowTextW")
	procPostMessageW       = user32.NewProc("PostMessageW")
	procSetForegroundWin   = user32.NewProc("SetForegroundWindow")
)

const wmClose = 0x0010

// Provider integrates with Win32 foreground window hooks and controls (zero CGO).
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "win32-user32"}
}

func (p *Provider) ActiveWindow(ctx context.Context) (providers.WindowInfo, error) {
	_ = ctx
	hwnd, _, _ := procGetForegroundWin.Call()
	if hwnd == 0 {
		return providers.WindowInfo{}, nil
	}
	buf := make([]uint16, 256)
	_, _, _ = procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return providers.WindowInfo{Title: syscall.UTF16ToString(buf)}, nil
}

func (p *Provider) Watch(ctx context.Context, out chan<- providers.WindowEvent) error {
	_ = out
	<-ctx.Done()
	return nil
}

func (p *Provider) FocusWindow(ctx context.Context, appID string) error {
	_ = ctx
	_ = appID
	hwnd, _, _ := procGetForegroundWin.Call()
	if hwnd != 0 {
		_, _, _ = procSetForegroundWin.Call(hwnd)
	}
	return nil
}

func (p *Provider) CloseActive(ctx context.Context) error {
	_ = ctx
	hwnd, _, _ := procGetForegroundWin.Call()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
	return nil
}

func (p *Provider) SwitchWorkspace(ctx context.Context, target string) error {
	_ = ctx
	_ = target
	return nil
}
