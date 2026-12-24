//go:build !linux && !windows && !darwin

package streamdeck

import (
	"errors"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

type stubBackend struct{}

func newOSBackend() HIDBackend {
	return &stubBackend{}
}

func osBackendCapability() providers.CapabilityInfo {
	return providers.CapabilityInfo{
		Available: false,
		Backend:   "unsupported",
		Detail:    "USB HID Stream Deck backend is not supported on this platform",
	}
}

func (b *stubBackend) Capability() providers.CapabilityInfo {
	return osBackendCapability()
}

func (b *stubBackend) Enumerate() ([]DeviceInfo, error) {
	return nil, nil
}

func (b *stubBackend) Open(path string) (HIDDevice, error) {
	_ = path
	return nil, errors.New("streamdeck HID backend unsupported on this platform")
}
