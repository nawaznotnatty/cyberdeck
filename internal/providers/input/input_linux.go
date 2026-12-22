//go:build linux

package input

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"golang.org/x/sys/unix"
)

const (
	evSyn     = 0x00
	evKey     = 0x01
	evRel     = 0x02
	relX      = 0x00
	relY      = 0x01
	relWheel  = 0x08
	btnLeft   = 0x110
	btnRight  = 0x111
	btnMiddle = 0x112
	synReport = 0x00

	// Linux uinput ioctl numbers (UINPUT_IOCTL_BASE = 'U' = 0x55).
	uiDevCreate  = 0x5501     // _IO('U', 1)
	uiDevDestroy = 0x5502     // _IO('U', 2)
	uiDevSetup   = 0x405C5503 // _IOW('U', 3, struct uinput_setup [92 bytes])
	uiSetEvBit   = 0x40045564 // _IOW('U', 100, int)
	uiSetKeyBit  = 0x40045565 // _IOW('U', 101, int)
	uiSetRelBit  = 0x40045566 // _IOW('U', 102, int)

	busUSB = 0x03
)

type uinputID struct {
	Bustype uint16
	Vendor  uint16
	Product uint16
	Version uint16
}

type uinputSetup struct {
	ID           uinputID
	Name         [80]byte
	FFEffectsMax uint32
}

// Provider supports non-root /dev/uinput and xdotool/ydotool fallback
// with actionable diagnostics for --doctor.
type Provider struct {
	mu      sync.Mutex
	uinput  *os.File
	backend string
	detail  string
}

func New() *Provider {
	p := &Provider{}
	// 1. Check writable non-root /dev/uinput and register virtual mouse device.
	// Note: Wayland RemoteDesktop/libei portal injection is not yet implemented, so do not
	// advertise it as an active backend; fall through directly to uinput/ydotool/xdotool.
	if f, err := os.OpenFile("/dev/uinput", os.O_WRONLY, 0); err == nil {
		if setupErr := setupUinputDevice(f.Fd()); setupErr == nil {
			p.uinput = f
			p.backend = "uinput"
			return p
		} else {
			_ = f.Close()
			p.detail = fmt.Sprintf("uinput setup failed: %v", setupErr)
		}
	}
	// 2. Fallback tools.
	if _, err := exec.LookPath("ydotool"); err == nil {
		p.backend = "ydotool"
		return p
	}
	if os.Getenv("DISPLAY") != "" {
		if _, err := exec.LookPath("xdotool"); err == nil {
			p.backend = "xdotool"
			return p
		}
	}
	p.backend = "none"
	if p.detail == "" {
		p.detail = `no input backend available; grant non-root access with udev rule: KERNEL=="uinput", GROUP="input", MODE="0660" and add user to group "input"`
	}
	return p
}

func setupUinputDevice(fd uintptr) error {
	for _, bit := range []uintptr{evSyn, evKey, evRel} {
		if _, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, uiSetEvBit, bit); errno != 0 {
			return fmt.Errorf("UI_SET_EVBIT(0x%x): %w", bit, errno)
		}
	}
	for _, bit := range []uintptr{btnLeft, btnRight, btnMiddle} {
		if _, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, uiSetKeyBit, bit); errno != 0 {
			return fmt.Errorf("UI_SET_KEYBIT(0x%x): %w", bit, errno)
		}
	}
	for _, bit := range []uintptr{relX, relY, relWheel} {
		if _, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, uiSetRelBit, bit); errno != 0 {
			return fmt.Errorf("UI_SET_RELBIT(0x%x): %w", bit, errno)
		}
	}
	var setup uinputSetup
	setup.ID = uinputID{Bustype: busUSB, Vendor: 0x1D6B, Product: 0x0104, Version: 1}
	copy(setup.Name[:], "cyberdeck-virtual-input")
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, uiDevSetup, uintptr(unsafe.Pointer(&setup))); errno != 0 {
		return fmt.Errorf("UI_DEV_SETUP: %w", errno)
	}
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, uiDevCreate, 0); errno != 0 {
		return fmt.Errorf("UI_DEV_CREATE: %w", errno)
	}
	return nil
}

func (p *Provider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{
		Available: p.backend != "none",
		Backend:   p.backend,
		Detail:    p.detail,
	}
}

func (p *Provider) Inject(ctx context.Context, ev providers.InputEvent) error {
	p.mu.Lock()
	if p.uinput != nil {
		err := writeUinputEvent(p.uinput, ev)
		p.mu.Unlock()
		return err
	}
	p.mu.Unlock()

	if p.backend == "xdotool" {
		return runXdotool(ctx, ev)
	}
	if p.backend == "ydotool" {
		return runYdotool(ctx, ev)
	}
	return fmt.Errorf("input injection unavailable (%s): %s", p.backend, p.detail)
}

// Close destroys the virtual uinput device and releases its descriptor if opened.
func (p *Provider) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.uinput == nil {
		return nil
	}
	_, _, _ = unix.Syscall(unix.SYS_IOCTL, p.uinput.Fd(), uiDevDestroy, 0)
	err := p.uinput.Close()
	p.uinput = nil
	return err
}

func encodeInputEvent(typ, code uint16, val int32, intBits int) []byte {
	// struct input_event: timeval (16B on 64-bit, 8B on 32-bit) + type (2B) + code (2B) + value (4B).
	if intBits == 32 {
		buf := make([]byte, 16)
		binary.LittleEndian.PutUint16(buf[8:10], typ)
		binary.LittleEndian.PutUint16(buf[10:12], code)
		binary.LittleEndian.PutUint32(buf[12:16], uint32(val))
		return buf
	}
	buf := make([]byte, 24)
	binary.LittleEndian.PutUint16(buf[16:18], typ)
	binary.LittleEndian.PutUint16(buf[18:20], code)
	binary.LittleEndian.PutUint32(buf[20:24], uint32(val))
	return buf
}

func writeUinputEvent(f *os.File, ev providers.InputEvent) error {
	send := func(typ, code uint16, val int32) error {
		_, err := f.Write(encodeInputEvent(typ, code, val, strconv.IntSize))
		return err
	}
	switch ev.Kind {
	case "move":
		if ev.DX != 0 {
			if err := send(evRel, relX, int32(ev.DX)); err != nil {
				return err
			}
		}
		if ev.DY != 0 {
			if err := send(evRel, relY, int32(ev.DY)); err != nil {
				return err
			}
		}
		return send(evSyn, synReport, 0)
	case "scroll":
		if err := send(evRel, relWheel, int32(ev.DY)); err != nil {
			return err
		}
		return send(evSyn, synReport, 0)
	case "click":
		code := uint16(btnLeft)
		if ev.Button == "right" {
			code = btnRight
		} else if ev.Button == "middle" {
			code = btnMiddle
		}
		if ev.Down != nil {
			val := int32(0)
			if *ev.Down {
				val = 1
			}
			if err := send(evKey, code, val); err != nil {
				return err
			}
			return send(evSyn, synReport, 0)
		}
		if err := send(evKey, code, 1); err != nil {
			return err
		}
		if err := send(evSyn, synReport, 0); err != nil {
			return err
		}
		if err := send(evKey, code, 0); err != nil {
			return err
		}
		return send(evSyn, synReport, 0)
	default:
		return errors.New("unsupported uinput event kind")
	}
}

var safeXdotoolKeyRE = regexp.MustCompile(`^[A-Za-z0-9_+:-]{1,64}$`)

func isSafeXdotoolKey(key string) bool {
	return safeXdotoolKeyRE.MatchString(key) && !strings.HasPrefix(key, "-")
}

func runXdotool(ctx context.Context, ev providers.InputEvent) error {
	switch ev.Kind {
	case "move":
		return exec.CommandContext(ctx, "xdotool", "mousemove_relative", "--", fmt.Sprint(ev.DX), fmt.Sprint(ev.DY)).Run()
	case "click":
		btn := "1"
		if ev.Button == "right" {
			btn = "3"
		} else if ev.Button == "middle" {
			btn = "2"
		}
		return exec.CommandContext(ctx, "xdotool", "click", btn).Run()
	case "scroll":
		btn := "4"
		if ev.DY < 0 {
			btn = "5"
		}
		return exec.CommandContext(ctx, "xdotool", "click", btn).Run()
	case "key":
		if !isSafeXdotoolKey(ev.Key) {
			return errors.New("invalid key specification")
		}
		return exec.CommandContext(ctx, "xdotool", "key", "--", ev.Key).Run()
	case "text":
		return exec.CommandContext(ctx, "xdotool", "type", "--clearmodifiers", "--", ev.Text).Run()
	default:
		return errors.New("unsupported input event")
	}
}

func runYdotool(ctx context.Context, ev providers.InputEvent) error {
	switch ev.Kind {
	case "move":
		return exec.CommandContext(ctx, "ydotool", "mousemove", "--", fmt.Sprint(ev.DX), fmt.Sprint(ev.DY)).Run()
	case "click":
		btn := "0xC0"
		if ev.Button == "right" {
			btn = "0xC1"
		}
		return exec.CommandContext(ctx, "ydotool", "click", btn).Run()
	case "text":
		return exec.CommandContext(ctx, "ydotool", "type", "--", ev.Text).Run()
	default:
		return errors.New("unsupported ydotool event")
	}
}
