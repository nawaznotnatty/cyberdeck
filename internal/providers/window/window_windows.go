//go:build windows

package window

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	procGetForegroundWin = user32.NewProc("GetForegroundWindow")
	procGetWindowTextW   = user32.NewProc("GetWindowTextW")
	procGetClassNameW    = user32.NewProc("GetClassNameW")
	procEnumWindows      = user32.NewProc("EnumWindows")
	procIsWindowVisible  = user32.NewProc("IsWindowVisible")
	procPostMessageW     = user32.NewProc("PostMessageW")
	procSetForegroundWin = user32.NewProc("SetForegroundWindow")

	focusMu         sync.Mutex
	enumCallbackPtr uintptr
	enumOnce        sync.Once
	enumQueryLower  string
	enumMatchedHWND uintptr
)

const wmClose = 0x0010

// Provider integrates with Win32 foreground window hooks and controls (zero CGO).
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "win32-user32"}
}

func getWindowText(hwnd uintptr) string {
	var buf [256]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	if n > uintptr(len(buf)) {
		n = uintptr(len(buf))
	}
	return syscall.UTF16ToString(buf[:n])
}

func getWindowClass(hwnd uintptr) string {
	var buf [256]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	if n > uintptr(len(buf)) {
		n = uintptr(len(buf))
	}
	return syscall.UTF16ToString(buf[:n])
}

func enumWindowsCallback(hwnd, _ uintptr) uintptr {
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return 1 // continue enumeration
	}
	title := strings.ToLower(getWindowText(hwnd))
	class := strings.ToLower(getWindowClass(hwnd))
	if (title != "" && strings.Contains(title, enumQueryLower)) || (class != "" && strings.Contains(class, enumQueryLower)) {
		enumMatchedHWND = hwnd
		return 0 // stop enumeration
	}
	return 1
}

func (p *Provider) ActiveWindow(ctx context.Context) (providers.WindowInfo, error) {
	_ = ctx
	hwnd, _, _ := procGetForegroundWin.Call()
	if hwnd == 0 {
		return providers.WindowInfo{}, nil
	}
	class := getWindowClass(hwnd)
	return providers.WindowInfo{AppID: class, Class: class, Title: getWindowText(hwnd)}, nil
}

func (p *Provider) Watch(ctx context.Context, out chan<- providers.WindowEvent) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var last providers.WindowInfo
	for {
		if cur, err := p.ActiveWindow(ctx); err == nil && cur != last && (cur.AppID != "" || cur.Title != "") {
			last = cur
			select {
			case out <- providers.WindowEvent{Kind: "active_window", Window: cur}:
			case <-ctx.Done():
				return nil
			default:
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (p *Provider) FocusWindow(ctx context.Context, appID string) error {
	_ = ctx
	query := strings.ToLower(strings.TrimSpace(appID))
	if query == "" {
		return errors.New("appID is required")
	}

	enumOnce.Do(func() {
		enumCallbackPtr = syscall.NewCallback(enumWindowsCallback)
	})

	focusMu.Lock()
	enumQueryLower = query
	enumMatchedHWND = 0
	_, _, _ = procEnumWindows.Call(enumCallbackPtr, 0)
	target := enumMatchedHWND
	enumQueryLower = ""
	enumMatchedHWND = 0
	focusMu.Unlock()

	if target == 0 {
		return fmt.Errorf("no matching visible window found for %q", appID)
	}
	r1, _, err := procSetForegroundWin.Call(target)
	if r1 == 0 {
		return fmt.Errorf("SetForegroundWindow failed: %w", err)
	}
	return nil
}

func (p *Provider) CloseActive(ctx context.Context) error {
	_ = ctx
	hwnd, _, _ := procGetForegroundWin.Call()
	if hwnd == 0 {
		return errors.New("no foreground window")
	}
	r1, _, err := procPostMessageW.Call(hwnd, wmClose, 0, 0)
	if r1 == 0 {
		return fmt.Errorf("PostMessageW WM_CLOSE failed: %w", err)
	}
	return nil
}

func (p *Provider) SwitchWorkspace(ctx context.Context, target string) error {
	_ = ctx
	_ = target
	return nil
}
