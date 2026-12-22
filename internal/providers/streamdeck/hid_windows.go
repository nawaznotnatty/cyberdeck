//go:build windows

package streamdeck

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

var (
	setupapi                      = syscall.NewLazyDLL("setupapi.dll")
	procSetupDiGetClassDevsW      = setupapi.NewProc("SetupDiGetClassDevsW")
	procSetupDiEnumDeviceIfaces   = setupapi.NewProc("SetupDiEnumDeviceInterfaces")
	procSetupDiGetDeviceIfaceDetW = setupapi.NewProc("SetupDiGetDeviceInterfaceDetailW")
	procSetupDiDestroyDeviceInfo  = setupapi.NewProc("SetupDiDestroyDeviceInfoList")

	hiddll                        = syscall.NewLazyDLL("hid.dll")
	procHidDGetHidGuid            = hiddll.NewProc("HidD_GetHidGuid")
	procHidDGetAttributes         = hiddll.NewProc("HidD_GetAttributes")
	procHidDGetProductString      = hiddll.NewProc("HidD_GetProductString")
	procHidDGetSerialNumberString = hiddll.NewProc("HidD_GetSerialNumberString")
	procHidDSetFeature            = hiddll.NewProc("HidD_SetFeature")

	kernel32        = syscall.NewLazyDLL("kernel32.dll")
	procCreateFileW = kernel32.NewProc("CreateFileW")
	procCloseHandle = kernel32.NewProc("CloseHandle")
	procCancelIoEx  = kernel32.NewProc("CancelIoEx")
	procReadFile    = kernel32.NewProc("ReadFile")
	procWriteFile   = kernel32.NewProc("WriteFile")
)

const (
	digcfPresent         = 0x00000002
	digcfDeviceInterface = 0x00000010
	genericRead          = 0x80000000
	genericWrite         = 0x40000000
	fileShareRead        = 0x00000001
	fileShareWrite       = 0x00000002
	openExisting         = 3
	invalidHandleValue   = ^uintptr(0)
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type spDeviceInterfaceData struct {
	cbSize             uint32
	interfaceClassGuid guid
	flags              uint32
	reserved           uintptr
}

type hiddAttributes struct {
	Size          uint32
	VendorID      uint16
	ProductID     uint16
	VersionNumber uint16
}

type windowsBackend struct{}

func newOSBackend() HIDBackend {
	return &windowsBackend{}
}

func osBackendCapability() providers.CapabilityInfo {
	return providers.CapabilityInfo{
		Available: true,
		Backend:   "win32-hid-dll",
		Detail:    "Pure-Go Win32 setupapi.dll/hid.dll HID discovery and I/O (CGO_ENABLED=0)",
	}
}

func (b *windowsBackend) Capability() providers.CapabilityInfo {
	return osBackendCapability()
}

func (b *windowsBackend) Enumerate() ([]DeviceInfo, error) {
	var hidGUID guid
	_, _, _ = procHidDGetHidGuid.Call(uintptr(unsafe.Pointer(&hidGUID)))

	devInfo, _, err := procSetupDiGetClassDevsW.Call(
		uintptr(unsafe.Pointer(&hidGUID)),
		0,
		0,
		uintptr(digcfPresent|digcfDeviceInterface),
	)
	if devInfo == invalidHandleValue || devInfo == 0 {
		return nil, fmt.Errorf("SetupDiGetClassDevsW failed: %w", err)
	}
	defer func() {
		_, _, _ = procSetupDiDestroyDeviceInfo.Call(devInfo)
	}()

	var devices []DeviceInfo
	var ifaceData spDeviceInterfaceData
	ifaceData.cbSize = uint32(unsafe.Sizeof(ifaceData))

	detailCbSize := uint32(6)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		detailCbSize = 8
	}

	for idx := uint32(0); ; idx++ {
		r1, _, _ := procSetupDiEnumDeviceIfaces.Call(
			devInfo,
			0,
			uintptr(unsafe.Pointer(&hidGUID)),
			uintptr(idx),
			uintptr(unsafe.Pointer(&ifaceData)),
		)
		if r1 == 0 {
			break
		}

		var reqSize uint32
		_, _, _ = procSetupDiGetDeviceIfaceDetW.Call(
			devInfo,
			uintptr(unsafe.Pointer(&ifaceData)),
			0,
			0,
			uintptr(unsafe.Pointer(&reqSize)),
			0,
		)
		if reqSize < 8 || reqSize > 4096 {
			continue
		}

		buf := make([]byte, reqSize)
		*(*uint32)(unsafe.Pointer(&buf[0])) = detailCbSize
		r2, _, _ := procSetupDiGetDeviceIfaceDetW.Call(
			devInfo,
			uintptr(unsafe.Pointer(&ifaceData)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(reqSize),
			0,
			0,
		)
		if r2 == 0 {
			continue
		}

		devPath := decodeUTF16Z(buf[4:])
		if devPath == "" {
			continue
		}

		info, ok := inspectWindowsHIDDevice(devPath)
		if ok {
			devices = append(devices, info)
		}
	}
	return devices, nil
}

func inspectWindowsHIDDevice(devPath string) (DeviceInfo, bool) {
	pathPtr, err := syscall.UTF16PtrFromString(devPath)
	if err != nil {
		return DeviceInfo{}, false
	}
	h, _, _ := procCreateFileW.Call(
		uintptr(unsafe.Pointer(pathPtr)),
		0, // Metadata query only so active devices still enumerate.
		uintptr(fileShareRead|fileShareWrite),
		0,
		uintptr(openExisting),
		0,
		0,
	)
	if h == invalidHandleValue || h == 0 {
		return DeviceInfo{}, false
	}
	defer func() {
		_, _, _ = procCloseHandle.Call(h)
	}()

	var attrs hiddAttributes
	attrs.Size = uint32(unsafe.Sizeof(attrs))
	r1, _, _ := procHidDGetAttributes.Call(h, uintptr(unsafe.Pointer(&attrs)))
	if r1 == 0 || attrs.VendorID != ElgatoVID {
		return DeviceInfo{}, false
	}
	spec, known := LookupModel(attrs.ProductID)
	if !known {
		return DeviceInfo{}, false
	}

	product := readHIDString(procHidDGetProductString, h)
	if product == "" {
		product = spec.Name
	}
	serial := readHIDString(procHidDGetSerialNumberString, h)

	return DeviceInfo{
		Path:         devPath,
		VendorID:     attrs.VendorID,
		ProductID:    attrs.ProductID,
		Serial:       serial,
		ProductName:  product,
		Manufacturer: "Elgato",
		Model:        spec,
	}, true
}

func readHIDString(proc *syscall.LazyProc, handle uintptr) string {
	var buf [256]uint16
	r1, _, _ := proc.Call(handle, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2))
	if r1 == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}

func decodeUTF16Z(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	u16 := make([]uint16, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u16[i/2] = uint16(b[i]) | uint16(b[i+1])<<8
	}
	return syscall.UTF16ToString(u16)
}

func (b *windowsBackend) Open(path string) (HIDDevice, error) {
	if path == "" || !strings.HasPrefix(strings.ToLower(path), `\\?\hid#`) {
		return nil, fmt.Errorf("invalid HID device path %q", path)
	}
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("encode device path: %w", err)
	}
	h, _, callErr := procCreateFileW.Call(
		uintptr(unsafe.Pointer(pathPtr)),
		uintptr(genericRead|genericWrite),
		uintptr(fileShareRead|fileShareWrite),
		0,
		uintptr(openExisting),
		0,
		0,
	)
	if h == invalidHandleValue || h == 0 {
		return nil, fmt.Errorf("CreateFileW %s: %w", path, callErr)
	}
	return &windowsHIDDevice{handle: syscall.Handle(h)}, nil
}

type windowsHIDDevice struct {
	ioMu         sync.RWMutex
	hMu          sync.Mutex
	handle       syscall.Handle
	closed       bool
	closing      atomic.Bool
	closeStarted atomic.Bool
}

func (d *windowsHIDDevice) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if d.closing.Load() {
		return 0, os.ErrClosed
	}
	d.ioMu.RLock()
	defer d.ioMu.RUnlock()
	if d.closed || d.closing.Load() || d.handle == 0 || d.handle == syscall.InvalidHandle {
		return 0, os.ErrClosed
	}
	h := d.handle
	var n uint32
	r1, _, err := procReadFile.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&p[0])),
		uintptr(len(p)),
		uintptr(unsafe.Pointer(&n)),
		0,
	)
	if r1 == 0 {
		return int(n), err
	}
	return int(n), nil
}

func (d *windowsHIDDevice) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if d.closing.Load() {
		return 0, os.ErrClosed
	}
	d.ioMu.RLock()
	defer d.ioMu.RUnlock()
	if d.closed || d.closing.Load() || d.handle == 0 || d.handle == syscall.InvalidHandle {
		return 0, os.ErrClosed
	}
	h := d.handle
	var n uint32
	r1, _, err := procWriteFile.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&p[0])),
		uintptr(len(p)),
		uintptr(unsafe.Pointer(&n)),
		0,
	)
	if r1 == 0 {
		return int(n), err
	}
	return int(n), nil
}

func (d *windowsHIDDevice) SendFeatureReport(report []byte) error {
	if len(report) == 0 {
		return errors.New("feature report is empty")
	}
	if d.closing.Load() {
		return os.ErrClosed
	}
	d.ioMu.RLock()
	defer d.ioMu.RUnlock()
	if d.closed || d.closing.Load() || d.handle == 0 || d.handle == syscall.InvalidHandle {
		return os.ErrClosed
	}
	h := d.handle
	r1, _, err := procHidDSetFeature.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&report[0])),
		uintptr(len(report)),
	)
	if r1 == 0 {
		return fmt.Errorf("HidD_SetFeature: %w", err)
	}
	return nil
}

func (d *windowsHIDDevice) Close() error {
	d.closing.Store(true)
	if !d.closeStarted.CompareAndSwap(false, true) {
		d.ioMu.Lock()
		d.ioMu.Unlock()
		return nil
	}
	d.hMu.Lock()
	h := d.handle
	d.hMu.Unlock()

	// Cancel pending synchronous I/O before waiting for ioMu.Lock so blocked
	// ReadFile/WriteFile calls return cleanly without closing the handle underneath them.
	for spins := 0; !d.ioMu.TryLock(); spins++ {
		if h != 0 && h != syscall.InvalidHandle {
			_, _, _ = procCancelIoEx.Call(uintptr(h), 0)
		}
		if spins < 4 {
			runtime.Gosched()
		} else {
			time.Sleep(time.Millisecond)
		}
	}
	defer d.ioMu.Unlock()
	if d.closed {
		return nil
	}
	d.closed = true
	d.hMu.Lock()
	h = d.handle
	d.handle = syscall.InvalidHandle
	d.hMu.Unlock()
	if h != 0 && h != syscall.InvalidHandle {
		r1, _, err := procCloseHandle.Call(uintptr(h))
		if r1 == 0 && err != nil && !errors.Is(err, syscall.Errno(0)) {
			return err
		}
	}
	return nil
}
