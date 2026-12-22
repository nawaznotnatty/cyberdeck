package app

import (
	"runtime"
	"slices"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

// DoctorCapability re-exports the canonical diagnostics capability struct for app-layer builders.
type DoctorCapability = transport.DoctorCapability

// DoctorReport re-exports the canonical diagnostics report struct for CLI and HTTP endpoints.
type DoctorReport = transport.DoctorReport

// DoctorInput supplies runtime configuration, network addresses, and provider capabilities to BuildDoctorReport.
type DoctorInput struct {
	Version           string
	ConfigDir         string
	SafeMode          bool
	LegacyHTTPEnabled bool
	LANIPs            []string
	TailscaleIPs      []string
	Capabilities      []DoctorCapability
}

// BuildDoctorReport constructs a normalized DoctorReport for CLI --doctor, /admin/v1/doctor, and /api/v1/ops/doctor.
func BuildDoctorReport(in DoctorInput) DoctorReport {
	lan := slices.Clone(in.LANIPs)
	if lan == nil {
		lan = []string{}
	}
	ts := slices.Clone(in.TailscaleIPs)
	if ts == nil {
		ts = []string{}
	}
	caps := slices.Clone(in.Capabilities)
	if caps == nil {
		caps = []DoctorCapability{}
	}
	return DoctorReport{
		Version:           in.Version,
		OS:                runtime.GOOS,
		Arch:              runtime.GOARCH,
		ConfigDir:         in.ConfigDir,
		SafeMode:          in.SafeMode,
		LegacyHTTPEnabled: in.LegacyHTTPEnabled,
		LANIPs:            lan,
		TailscaleIPs:      ts,
		Capabilities:      caps,
		GeneratedAt:       time.Now().UTC(),
	}
}

// CapabilitiesFromBundle collects host provider capability diagnostics in canonical display order.
func CapabilitiesFromBundle(b providers.Bundle, streamDeckCap providers.CapabilityInfo) []DoctorCapability {
	toCap := func(name string, info providers.CapabilityInfo) DoctorCapability {
		return DoctorCapability{
			Name:      name,
			Available: info.Available,
			Backend:   info.Backend,
			Detail:    info.Detail,
		}
	}
	orNone := func(available bool, fn func() providers.CapabilityInfo) providers.CapabilityInfo {
		if !available {
			return providers.CapabilityInfo{Available: false, Backend: "none"}
		}
		return fn()
	}
	return []DoctorCapability{
		toCap("Telemetry", orNone(b.Telemetry != nil, func() providers.CapabilityInfo { return b.Telemetry.Capability() })),
		toCap("Audio", orNone(b.Audio != nil, func() providers.CapabilityInfo { return b.Audio.Capability() })),
		toCap("Media", orNone(b.Media != nil, func() providers.CapabilityInfo { return b.Media.Capability() })),
		toCap("Input", orNone(b.Input != nil, func() providers.CapabilityInfo { return b.Input.Capability() })),
		toCap("Mirror", orNone(b.Mirror != nil, func() providers.CapabilityInfo { return b.Mirror.Capability() })),
		toCap("PTY", orNone(b.PTY != nil, func() providers.CapabilityInfo { return b.PTY.Capability() })),
		toCap("Window", orNone(b.Window != nil, func() providers.CapabilityInfo { return b.Window.Capability() })),
		toCap("Feeds", orNone(b.Feeds != nil, func() providers.CapabilityInfo { return b.Feeds.Capability() })),
		toCap("Tray", orNone(b.Tray != nil, func() providers.CapabilityInfo { return b.Tray.Capability() })),
		toCap("WebRTC", providers.CapabilityInfo{Available: true, Backend: "pion-webrtc-v4", Detail: "Pure-Go WebRTC DataChannel"}),
		toCap("StreamDeck", streamDeckCap),
	}
}
