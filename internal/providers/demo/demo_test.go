package demo

import (
	"bytes"
	"context"
	"image/jpeg"
	"testing"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func TestDemoBundleProviders(t *testing.T) {
	t.Parallel()

	bundle := NewBundle(t.TempDir())
	ctx := context.Background()

	// Telemetry: 8 oscillating CPU cores + valid percentages.
	t1, err := bundle.Telemetry.Collect(ctx)
	if err != nil {
		t.Fatalf("Collect(1): %v", err)
	}
	t2, err := bundle.Telemetry.Collect(ctx)
	if err != nil {
		t.Fatalf("Collect(2): %v", err)
	}
	if len(t1.CPUCores) != 8 || len(t2.CPUCores) != 8 {
		t.Fatalf("expected 8 CPU cores, got %d / %d", len(t1.CPUCores), len(t2.CPUCores))
	}
	if t1.CPUPercent == t2.CPUPercent {
		t.Fatalf("expected oscillating CPUPercent across calls, got %v == %v", t1.CPUPercent, t2.CPUPercent)
	}

	// Audio + AudioPeakProvider.
	peakProv, ok := bundle.Audio.(providers.AudioPeakProvider)
	if !ok {
		t.Fatal("demo Audio provider must implement AudioPeakProvider")
	}
	pk, err := peakProv.OutputPeak(ctx)
	if err != nil || !pk.Available || pk.Peak <= 0 {
		t.Fatalf("expected positive available demo peak, got %+v (err=%v)", pk, err)
	}
	if err := bundle.Audio.SetMasterMute(ctx, true); err != nil {
		t.Fatalf("SetMasterMute: %v", err)
	}
	mutedPeak, err := peakProv.OutputPeak(ctx)
	if err != nil || mutedPeak.Peak != 0 {
		t.Fatalf("expected zero peak when muted, got %+v (err=%v)", mutedPeak, err)
	}

	// Media state & commands.
	ms, err := bundle.Media.State(ctx)
	if err != nil || ms.Title == "" || ms.Status != "Playing" {
		t.Fatalf("unexpected media state: %+v (err=%v)", ms, err)
	}
	if err := bundle.Media.Command(ctx, "PlayPause", 0); err != nil {
		t.Fatalf("Media.Command(PlayPause): %v", err)
	}
	ms2, _ := bundle.Media.State(ctx)
	if ms2.Status != "Paused" {
		t.Fatalf("expected Paused after PlayPause, got %q", ms2.Status)
	}

	// Mirror synthetic JPEG.
	jpg, err := bundle.Mirror.CaptureJPEG(ctx, 320, 75)
	if err != nil {
		t.Fatalf("Mirror.CaptureJPEG: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(jpg))
	if err != nil || cfg.Width != 320 {
		t.Fatalf("unexpected synthetic JPEG dims %+v (err=%v)", cfg, err)
	}

	// Window, Input, PTY, Feeds, Sandbox files, Macros.
	if err := bundle.Window.SwitchWorkspace(ctx, "3"); err != nil {
		t.Fatalf("SwitchWorkspace: %v", err)
	}
	win, err := bundle.Window.ActiveWindow(ctx)
	if err != nil || win.Workspace != "3" {
		t.Fatalf("unexpected active window: %+v (err=%v)", win, err)
	}

	if err := bundle.Input.Inject(ctx, providers.InputEvent{Kind: "key", Key: "Return"}); err != nil {
		t.Fatalf("Input.Inject: %v", err)
	}

	sess, err := bundle.PTY.Start(ctx, "", 80, 24)
	if err != nil {
		t.Fatalf("PTY.Start: %v", err)
	}
	_, _ = sess.Write([]byte("status\n"))
	buf := make([]byte, 64)
	n, err := sess.Read(buf)
	if err != nil || n == 0 {
		t.Fatalf("PTY.Read: n=%d err=%v", n, err)
	}
	_ = sess.Close()

	if err := bundle.Feeds.WriteClipboard(ctx, "hello-demo"); err != nil {
		t.Fatalf("WriteClipboard: %v", err)
	}
	clip, err := bundle.Feeds.ReadClipboard(ctx)
	if err != nil || clip != "hello-demo" {
		t.Fatalf("ReadClipboard = %q (err=%v)", clip, err)
	}
	out, err := bundle.Feeds.RunMacro(ctx, providers.MacroAction{ID: "m1", Command: "echo"})
	if err != nil || out == "" {
		t.Fatalf("RunMacro: out=%q err=%v", out, err)
	}
	if _, err := bundle.Feeds.SaveFile("note.txt", []byte("demo")); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	files, err := bundle.Feeds.ListFiles()
	if err != nil || len(files) != 1 || files[0].Name != "note.txt" {
		t.Fatalf("ListFiles = %+v (err=%v)", files, err)
	}
	if setter, ok := bundle.Feeds.(providers.ServiceProbeSetter); ok {
		setter.SetServiceProbes([]providers.ServiceProbe{{Name: "Custom", Target: "tcp://127.0.0.1:9000"}})
	}
	snap, err := bundle.Feeds.Fetch(ctx)
	if err != nil || len(snap.Services) != 1 || snap.Services[0].Name != "Custom" {
		t.Fatalf("Feeds.Fetch = %+v (err=%v)", snap, err)
	}
}
