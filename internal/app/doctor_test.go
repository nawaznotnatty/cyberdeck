package app

import (
	"context"
	"runtime"
	"testing"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

type stubTelemetryProvider struct{}

func (stubTelemetryProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "stub-tel", Detail: "ok"}
}

func (stubTelemetryProvider) Collect(context.Context) (providers.TelemetryData, error) {
	return providers.TelemetryData{}, nil
}

func TestBuildDoctorReportAndCapabilities(t *testing.T) {
	t.Parallel()

	lan := []string{"192.168.1.10"}
	rep := BuildDoctorReport(DoctorInput{
		Version:           "1.1.0",
		ConfigDir:         "/tmp/cyberdeck",
		SafeMode:          true,
		LegacyHTTPEnabled: false,
		LANIPs:            lan,
		TailscaleIPs:      nil,
		Capabilities:      nil,
	})
	lan[0] = "mutated"

	if rep.OS != runtime.GOOS || rep.Arch != runtime.GOARCH {
		t.Fatalf("unexpected OS/Arch: %s/%s", rep.OS, rep.Arch)
	}
	if rep.GeneratedAt.IsZero() {
		t.Fatal("expected GeneratedAt to be set")
	}
	if rep.LANIPs[0] != "192.168.1.10" {
		t.Fatalf("expected cloned LANIPs, got %v", rep.LANIPs)
	}
	if rep.TailscaleIPs == nil || len(rep.TailscaleIPs) != 0 {
		t.Fatalf("expected non-nil empty TailscaleIPs, got %#v", rep.TailscaleIPs)
	}
	if rep.Capabilities == nil || len(rep.Capabilities) != 0 {
		t.Fatalf("expected non-nil empty Capabilities, got %#v", rep.Capabilities)
	}

	caps := CapabilitiesFromBundle(
		providers.Bundle{Telemetry: stubTelemetryProvider{}},
		providers.CapabilityInfo{Available: false, Backend: "none", Detail: "no hid"},
	)
	if len(caps) != 11 {
		t.Fatalf("expected 11 canonical capabilities, got %d", len(caps))
	}
	if caps[0].Name != "Telemetry" || !caps[0].Available || caps[0].Backend != "stub-tel" {
		t.Fatalf("unexpected Telemetry capability: %+v", caps[0])
	}
	if caps[1].Name != "Audio" || caps[1].Available || caps[1].Backend != "none" {
		t.Fatalf("expected nil Audio provider to report unavailable/none: %+v", caps[1])
	}
	if caps[len(caps)-1].Name != "StreamDeck" || caps[len(caps)-1].Detail != "no hid" {
		t.Fatalf("unexpected StreamDeck capability: %+v", caps[len(caps)-1])
	}
}
