package streamdeck

import (
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// DeviceInfo describes a discovered Elgato Stream Deck HID device.
type DeviceInfo struct {
	Path         string    `json:"path"`
	VendorID     uint16    `json:"vendorId"`
	ProductID    uint16    `json:"productId"`
	Serial       string    `json:"serial,omitempty"`
	ProductName  string    `json:"productName,omitempty"`
	Manufacturer string    `json:"manufacturer,omitempty"`
	Model        ModelSpec `json:"model"`
}

// HIDDevice represents an opened Stream Deck USB HID interface.
type HIDDevice interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	SendFeatureReport(report []byte) error
	Close() error
}

// HIDBackend abstracts OS-specific USB HID enumeration and device open.
type HIDBackend interface {
	Enumerate() ([]DeviceInfo, error)
	Open(path string) (HIDDevice, error)
}

// CapabilityReporter is optionally implemented by HIDBackend implementations
// to expose OS-specific availability and diagnostics.
type CapabilityReporter interface {
	Capability() providers.CapabilityInfo
}

// NewOSBackend returns the native pure-Go HID backend for the current OS.
func NewOSBackend() HIDBackend {
	return newOSBackend()
}

// OSBackendCapability returns capability metadata for the current OS HID backend.
func OSBackendCapability() providers.CapabilityInfo {
	return osBackendCapability()
}
