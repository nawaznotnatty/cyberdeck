//go:build linux

package streamdeck

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"golang.org/x/sys/unix"
)

var hidrawPathRE = regexp.MustCompile(`^/dev/hidraw[0-9]+$`)

const maxHIDFeatureReportBytes = 0x3FFF

type linuxBackend struct{}

func newOSBackend() HIDBackend {
	return &linuxBackend{}
}

func osBackendCapability() providers.CapabilityInfo {
	return providers.CapabilityInfo{
		Available: true,
		Backend:   "linux-hidraw",
		Detail:    "Pure-Go /dev/hidraw discovery and HIDIOCSFEATURE ioctl (CGO_ENABLED=0)",
	}
}

func (b *linuxBackend) Capability() providers.CapabilityInfo {
	return osBackendCapability()
}

func (b *linuxBackend) Enumerate() ([]DeviceInfo, error) {
	matches, err := filepath.Glob("/sys/class/hidraw/hidraw*")
	if err != nil {
		return nil, fmt.Errorf("glob hidraw: %w", err)
	}
	sort.Strings(matches)

	var devices []DeviceInfo
	for _, sysPath := range matches {
		ueventBytes, err := os.ReadFile(filepath.Join(sysPath, "device", "uevent"))
		if err != nil {
			continue
		}
		vid, pid, name, uniq, ok := parseLinuxUevent(string(ueventBytes))
		if !ok || vid != ElgatoVID {
			continue
		}
		spec, known := LookupModel(pid)
		if !known {
			continue
		}
		if name == "" {
			name = spec.Name
		}
		devices = append(devices, DeviceInfo{
			Path:         "/dev/" + filepath.Base(sysPath),
			VendorID:     vid,
			ProductID:    pid,
			Serial:       uniq,
			ProductName:  name,
			Manufacturer: "Elgato",
			Model:        spec,
		})
	}
	return devices, nil
}

func parseLinuxUevent(content string) (vid, pid uint16, name, uniq string, ok bool) {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		k, v, hasEq := strings.Cut(line, "=")
		if !hasEq {
			continue
		}
		switch k {
		case "HID_ID":
			parts := strings.Split(v, ":")
			if len(parts) == 3 {
				v64, err1 := strconv.ParseUint(parts[1], 16, 16)
				p64, err2 := strconv.ParseUint(parts[2], 16, 16)
				if err1 == nil && err2 == nil {
					vid = uint16(v64)
					pid = uint16(p64)
					ok = true
				}
			}
		case "HID_NAME":
			name = strings.TrimSpace(v)
		case "HID_UNIQ":
			uniq = strings.TrimSpace(v)
		}
	}
	return vid, pid, name, uniq, ok
}

func (b *linuxBackend) Open(path string) (HIDDevice, error) {
	if !hidrawPathRE.MatchString(path) {
		return nil, fmt.Errorf("invalid hidraw path %q", path)
	}
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	var wake [2]int
	if err := unix.Pipe2(wake[:], unix.O_NONBLOCK|unix.O_CLOEXEC); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("create wakeup pipe: %w", err)
	}
	return &linuxHIDDevice{
		fd:    fd,
		wakeR: wake[0],
		wakeW: wake[1],
	}, nil
}

type linuxHIDDevice struct {
	mu     sync.RWMutex
	writeM sync.Mutex
	fd     int
	wakeR  int
	wakeW  int
	closed atomic.Bool
}

func (d *linuxHIDDevice) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed.Load() || d.fd < 0 {
		return 0, io.EOF
	}
	for {
		if d.closed.Load() {
			return 0, io.EOF
		}
		fds := []unix.PollFd{
			{Fd: int32(d.fd), Events: unix.POLLIN},
			{Fd: int32(d.wakeR), Events: unix.POLLIN},
		}
		_, err := unix.Poll(fds, -1)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return 0, err
		}
		if d.closed.Load() || fds[1].Revents != 0 {
			return 0, io.EOF
		}
		if fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 && fds[0].Revents&unix.POLLIN == 0 {
			return 0, io.EOF
		}
		n, err := unix.Read(d.fd, p)
		if err != nil {
			if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EINTR) {
				continue
			}
			return 0, err
		}
		return n, nil
	}
}

func (d *linuxHIDDevice) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed.Load() || d.fd < 0 {
		return 0, os.ErrClosed
	}
	d.writeM.Lock()
	defer d.writeM.Unlock()

	written := 0
	for written < len(p) {
		n, err := unix.Write(d.fd, p[written:])
		if n > 0 {
			written += n
			continue
		}
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EWOULDBLOCK) {
				fds := []unix.PollFd{
					{Fd: int32(d.fd), Events: unix.POLLOUT},
					{Fd: int32(d.wakeR), Events: unix.POLLIN},
				}
				if _, perr := unix.Poll(fds, 500); perr != nil && !errors.Is(perr, unix.EINTR) {
					return written, perr
				}
				if d.closed.Load() || fds[1].Revents != 0 {
					return written, os.ErrClosed
				}
				continue
			}
			return written, err
		}
		break
	}
	return written, nil
}

func (d *linuxHIDDevice) SendFeatureReport(report []byte) error {
	if len(report) == 0 {
		return errors.New("feature report is empty")
	}
	if len(report) > maxHIDFeatureReportBytes {
		return fmt.Errorf("feature report length %d exceeds max %d", len(report), maxHIDFeatureReportBytes)
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed.Load() || d.fd < 0 {
		return os.ErrClosed
	}
	// HIDIOCSFEATURE(len): _IOC(_IOC_WRITE|_IOC_READ, 'H', 0x06, len)
	req := uintptr(0xC0004806) | (uintptr(len(report)) << 16)
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(d.fd), req, uintptr(unsafe.Pointer(&report[0])))
	if errno != 0 {
		return errno
	}
	return nil
}

func (d *linuxHIDDevice) Close() error {
	if !d.closed.CompareAndSwap(false, true) {
		return nil
	}
	// Signal any blocked Poll in Read/Write before acquiring the write lock.
	_, _ = unix.Write(d.wakeW, []byte{1})

	d.mu.Lock()
	defer d.mu.Unlock()
	var firstErr error
	if d.fd >= 0 {
		if err := unix.Close(d.fd); err != nil {
			firstErr = err
		}
		d.fd = -1
	}
	if d.wakeR >= 0 {
		_ = unix.Close(d.wakeR)
		d.wakeR = -1
	}
	if d.wakeW >= 0 {
		_ = unix.Close(d.wakeW)
		d.wakeW = -1
	}
	return firstErr
}
