//go:build darwin

package streamdeck

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

const maxIORegOutputBytes = 4 << 20 // 4 MiB cap on ioreg output

// darwinBackend enumerates Elgato Stream Deck devices via `ioreg -r -c IOHIDDevice -l`
// without importing purego or goffi to avoid the Darwin CGO_ENABLED=0 _cgo_init collision.
type darwinBackend struct{}

func newOSBackend() HIDBackend {
	return &darwinBackend{}
}

func osBackendCapability() providers.CapabilityInfo {
	return providers.CapabilityInfo{
		Available: false,
		Backend:   "darwin-ioreg-readonly",
		Detail:    "macOS HID discovery via ioreg only; direct IOKit HID I/O requires signed entitlement and is disabled in CGO_ENABLED=0 binary to avoid goffi/purego _cgo_init collision",
	}
}

func (b *darwinBackend) Capability() providers.CapabilityInfo {
	return osBackendCapability()
}

func (b *darwinBackend) Enumerate() ([]DeviceInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ioreg", "-r", "-c", "IOHIDDevice", "-l")
	out := &boundedBuf{limit: maxIORegOutputBytes}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ioreg IOHIDDevice enumeration: %w", err)
	}
	return parseDarwinIOReg(out.buf.String()), nil
}

type boundedBuf struct {
	buf   bytes.Buffer
	limit int
}

func (b *boundedBuf) Write(p []byte) (int, error) {
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = b.buf.Write(p[:rem])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *darwinBackend) Open(path string) (HIDDevice, error) {
	_ = path
	return nil, errors.New("macOS direct IOKit HID exclusive open is unavailable in CGO_ENABLED=0 single binary without entitlement")
}

func parseDarwinIOReg(output string) []DeviceInfo {
	type node struct {
		vid          uint16
		hasVID       bool
		pid          uint16
		hasPID       bool
		serial       string
		product      string
		manufacturer string
		locationID   string
	}

	var devices []DeviceInfo
	var cur *node
	flush := func() {
		if cur == nil || !cur.hasVID || !cur.hasPID || cur.vid != ElgatoVID {
			cur = nil
			return
		}
		spec, ok := LookupModel(cur.pid)
		if !ok {
			cur = nil
			return
		}
		name := cur.product
		if name == "" {
			name = spec.Name
		}
		mfg := cur.manufacturer
		if mfg == "" {
			mfg = "Elgato"
		}
		idSuffix := cur.serial
		if idSuffix == "" {
			idSuffix = cur.locationID
		}
		if idSuffix == "" {
			idSuffix = strconv.Itoa(len(devices))
		}
		devices = append(devices, DeviceInfo{
			Path:         fmt.Sprintf("ioreg://%04x:%04x:%s", cur.vid, cur.pid, idSuffix),
			VendorID:     cur.vid,
			ProductID:    cur.pid,
			Serial:       cur.serial,
			ProductName:  name,
			Manufacturer: mfg,
			Model:        spec,
		})
		cur = nil
	}

	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.Contains(line, "+-o ") {
			flush()
			cur = &node{}
			continue
		}
		if cur == nil {
			continue
		}
		if line == "}" {
			flush()
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.Trim(strings.TrimSpace(k), `"`)
		v = strings.TrimSpace(v)
		switch k {
		case "VendorID":
			if n, err := strconv.ParseUint(v, 0, 16); err == nil {
				cur.vid = uint16(n)
				cur.hasVID = true
			}
		case "ProductID":
			if n, err := strconv.ParseUint(v, 0, 16); err == nil {
				cur.pid = uint16(n)
				cur.hasPID = true
			}
		case "SerialNumber":
			cur.serial = strings.Trim(v, `"`)
		case "Product":
			cur.product = strings.Trim(v, `"`)
		case "Manufacturer":
			cur.manufacturer = strings.Trim(v, `"`)
		case "LocationID":
			cur.locationID = strings.Trim(v, `"`)
		}
	}
	flush()
	return devices
}
