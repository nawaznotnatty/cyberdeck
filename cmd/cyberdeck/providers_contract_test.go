package main

import (
	"context"
	"os"
	"runtime"
	"testing"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/store"
)

func TestContractPlatformProvidersWired(t *testing.T) {
	reg := newPlatformProviders()
	if reg == nil {
		t.Fatal("newPlatformProviders() returned nil")
	}
	if reg.Telemetry == nil || reg.Audio == nil || reg.Media == nil ||
		reg.Input == nil || reg.Mirror == nil || reg.PTY == nil ||
		reg.WindowMgr == nil || reg.Feeds == nil || reg.Ops == nil || reg.Tray == nil {
		t.Fatalf("newPlatformProviders() left nil provider slot: %+v", reg)
	}

	manifest := reg.BuildManifest(domain.HostMetadata{
		OS:   runtime.GOOS,
		Arch: runtime.GOARCH,
		CGO:  false,
	})
	if manifest == nil || len(manifest.Providers) != 10 {
		t.Fatalf("BuildManifest returned %+v, want 10 provider statuses", manifest)
	}

	// Verify ActionDispatcher bridge works for allowlisted ping and rejects arbitrary commands.
	disp := &providerActionDispatcher{ops: reg.Ops}
	if err := disp.Dispatch(context.Background(), "rm -rf /", nil); err == nil {
		t.Fatal("providerActionDispatcher must reject non-allowlisted command")
	}
	if runtime.GOOS == "linux" {
		if err := disp.Dispatch(context.Background(), "ping", nil); err != nil {
			t.Fatalf("providerActionDispatcher ping failed on Linux: %v", err)
		}
		if ok, reason := reg.Telemetry.Available(); !ok {
			t.Fatalf("Linux Telemetry.Available() = false (%q), want true", reason)
		}
		snap, err := reg.Telemetry.GetSnapshot(context.Background())
		if err != nil || snap.MemoryTotal == 0 {
			t.Fatalf("Linux Telemetry.GetSnapshot() = (%+v, %v), want MemoryTotal > 0", snap, err)
		}
	}

	// Verify runDoctorChecks includes platform ADR 0006 checks.
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")
	dir := t.TempDir()
	_ = os.Chmod(dir, 0o700)
	cfg := store.DefaultConfig()
	cfg.PublicBind = "127.0.0.1:0"
	cfg.AdminBind = "127.0.0.1:0"
	checks := runDoctorChecks(dir, cfg)

	if runtime.GOOS == "linux" {
		c, ok := findCheck(checks, "Linux Provider Selection Order (ADR 0006)")
		if !ok || !c.OK || c.Detail == "" {
			t.Fatalf("missing or failing Linux ADR 0006 doctor check: %+v", c)
		}
	}
}
