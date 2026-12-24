//go:build linux

package audio

import (
	"context"
	"encoding/binary"
	"math"
	"testing"

	"github.com/jfreymuth/pulse/proto"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func TestValidateMonitorSelectionRejectsPhysicalMic(t *testing.T) {
	t.Parallel()

	sink := proto.GetSinkInfoReply{
		SinkIndex:          1,
		SinkName:           "alsa_output.pci-0000_00_1f.3.analog-stereo",
		MonitorSourceIndex: 12,
		MonitorSourceName:  "alsa_output.pci-0000_00_1f.3.analog-stereo.monitor",
	}

	if err := validateMonitorSelection(12, "alsa_output.pci-0000_00_1f.3.analog-stereo.monitor", sink); err != nil {
		t.Fatalf("expected valid sink monitor to pass, got %v", err)
	}

	cases := []struct {
		name string
		idx  uint32
		src  string
		sink proto.GetSinkInfoReply
	}{
		{
			name: "physical alsa_input mic",
			idx:  5,
			src:  "alsa_input.usb-Blue_Microphones-00.analog-stereo",
			sink: sink,
		},
		{
			name: "forged sink monitor with alsa_input name",
			idx:  5,
			src:  "alsa_input.pci-0000_00_1f.3.analog-stereo",
			sink: proto.GetSinkInfoReply{
				MonitorSourceIndex: 5,
				MonitorSourceName:  "alsa_input.pci-0000_00_1f.3.analog-stereo",
			},
		},
		{
			name: "empty monitor source name",
			idx:  12,
			src:  "",
			sink: sink,
		},
		{
			name: "sink lacking monitor source",
			idx:  12,
			src:  "alsa_output.pci.monitor",
			sink: proto.GetSinkInfoReply{MonitorSourceIndex: 12, MonitorSourceName: ""},
		},
		{
			name: "undefined source index",
			idx:  proto.Undefined,
			src:  "alsa_output.pci-0000_00_1f.3.analog-stereo.monitor",
			sink: sink,
		},
		{
			name: "mismatched monitor index",
			idx:  99,
			src:  "alsa_output.pci-0000_00_1f.3.analog-stereo.monitor",
			sink: sink,
		},
		{
			name: "non-monitor source lacking match",
			idx:  12,
			src:  "generic_capture_device",
			sink: sink,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := validateMonitorSelection(tc.idx, tc.src, tc.sink); err == nil {
				t.Fatalf("expected validateMonitorSelection(%d, %q) to reject non-monitor source", tc.idx, tc.src)
			}
		})
	}

	// Custom virtual sink whose MonitorSourceName lacks .monitor suffix but matches MonitorSourceIndex exactly
	// and is not a physical input source should be accepted.
	virtualSink := proto.GetSinkInfoReply{
		SinkIndex:          2,
		SinkName:           "virtual-null-sink",
		MonitorSourceIndex: 22,
		MonitorSourceName:  "virtual-null-sink-loopback",
	}
	if err := validateMonitorSelection(22, "virtual-null-sink-loopback", virtualSink); err != nil {
		t.Fatalf("expected exact MonitorSourceIndex match to pass: %v", err)
	}
}

func TestParseFloat32LEPeak(t *testing.T) {
	t.Parallel()

	if _, _, ok := parseFloat32LEPeak(nil); ok {
		t.Fatal("expected empty slice to return ok=false")
	}
	if _, _, ok := parseFloat32LEPeak([]byte{1, 2, 3}); ok {
		t.Fatal("expected <4 byte slice to return ok=false")
	}

	samples := []float32{0.25, -0.75, 0.5, float32(math.NaN())}
	buf := make([]byte, len(samples)*4)
	for i, s := range samples {
		binary.LittleEndian.PutUint32(buf[i*4:i*4+4], math.Float32bits(s))
	}

	peak, rms, ok := parseFloat32LEPeak(buf)
	if !ok {
		t.Fatal("expected valid samples to parse")
	}
	if math.Abs(peak-0.75) > 1e-6 {
		t.Fatalf("peak = %v, want 0.75", peak)
	}
	wantRMS := math.Sqrt((0.25*0.25 + 0.75*0.75 + 0.5*0.5) / 3.0)
	if math.Abs(rms-wantRMS) > 1e-6 {
		t.Fatalf("rms = %v, want %v", rms, wantRMS)
	}

	// Over-unity sample clamps to 1.0.
	clipBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(clipBuf, math.Float32bits(-1.8))
	peak, rms, ok = parseFloat32LEPeak(clipBuf)
	if !ok || peak != 1.0 || rms != 1.0 {
		t.Fatalf("clipped = (%v, %v, %v), want (1.0, 1.0, true)", peak, rms, ok)
	}
}

func TestLinuxProviderOutputPeakNoPanic(t *testing.T) {
	t.Parallel()

	p := New()
	defer func() { _ = p.Close() }()

	var _ providers.AudioPeakProvider = p
	if !p.Capability().Available {
		t.Skip("PulseAudio/PipeWire session socket unavailable")
	}
	peak, err := p.OutputPeak(context.Background())
	if err != nil {
		t.Skipf("OutputPeak unavailable in test env: %v", err)
	}
	if !peak.Available || peak.Source == "" {
		t.Fatalf("expected available monitor peak, got %+v", peak)
	}
}
