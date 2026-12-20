package discovery

import (
	"bytes"
	"image/png"
	"net"
	"testing"
)

func TestTailscaleCGNATExclusions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		ip   string
		want bool
	}{
		{"100.64.0.1", true},
		{"100.80.12.34", true},
		{"100.127.255.254", true},
		{"100.100.0.1", false},     // excluded /24
		{"100.100.100.100", false}, // excluded MagicDNS /24
		{"100.115.92.1", false},    // excluded /23
		{"100.115.93.254", false},  // excluded /23
		{"192.168.1.10", false},
		{"127.0.0.1", false},
	}
	for _, tc := range cases {
		got := IsTailscaleIP(net.ParseIP(tc.ip))
		if got != tc.want {
			t.Errorf("IsTailscaleIP(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

func TestVirtualInterfaceFilter(t *testing.T) {
	t.Parallel()
	for _, excluded := range []string{"lo", "docker0", "br-1234", "veth98ab", "virbr0", "wsl0", "vEthernet (WSL)"} {
		if !IsExcludedInterface(excluded) {
			t.Errorf("expected %q to be excluded", excluded)
		}
	}
	for _, allowed := range []string{"eth0", "wlan0", "enp3s0", "en0"} {
		if IsExcludedInterface(allowed) {
			t.Errorf("expected %q to be allowed", allowed)
		}
	}
}

func TestMDNSPacketBounds(t *testing.T) {
	t.Parallel()
	ann := Announcement{
		HostID:   "0123456789abcdef0123456789abcdef",
		Hostname: "very-long-workstation-hostname-for-testing-bounds",
		Port:     9443,
		Version:  "1.0.0",
		TLS:      true,
		CertFP:   "abcdef0123456789abcdef0123456789abcdef0123456789",
		IPv4:     net.ParseIP("192.168.1.42"),
	}
	txt, err := BuildTXTRecord(ann)
	if err != nil {
		t.Fatalf("BuildTXTRecord: %v", err)
	}
	if len(txt) >= 500 {
		t.Fatalf("TXT record %d bytes >= 500", len(txt))
	}
	pkt, err := BuildMDNSPacket(ann)
	if err != nil {
		t.Fatalf("BuildMDNSPacket: %v", err)
	}
	if len(pkt) >= 1200 {
		t.Fatalf("mDNS packet %d bytes >= 1200", len(pkt))
	}
}

func TestQRRendering(t *testing.T) {
	t.Parallel()
	payload, err := EncodePairQRJSON(PairQRPayload{V: 1, HostID: "abc", PIN: "123456", Token: "tok", Hosts: []string{"192.168.1.1:9443"}})
	if err != nil {
		t.Fatalf("EncodePairQRJSON: %v", err)
	}
	pngBytes, err := RenderQRPNG(payload, 256)
	if err != nil {
		t.Fatalf("RenderQRPNG: %v", err)
	}
	if !bytes.HasPrefix(pngBytes, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		t.Fatal("QR output is not a valid PNG")
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("png.Decode QR: %v", err)
	}
	r, g, b, _ := img.At(0, 0).RGBA()
	if r != 0xffff || g != 0xffff || b != 0xffff {
		t.Fatalf("QR quiet-zone corner pixel expected pure white, got rgba=(%x,%x,%x)", r, g, b)
	}
	term, err := RenderQRTerminal(payload)
	if err != nil || len(term) < 50 {
		t.Fatalf("RenderQRTerminal failed: len=%d err=%v", len(term), err)
	}
}
