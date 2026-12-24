package discovery

import (
	"bytes"
	"image/png"
	"net"
	"strings"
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
	for _, excluded := range []string{"lo", "docker0", "br-1234", "veth98ab", "virbr0", "wsl0", "vEthernet (WSL)", "utun3"} {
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
	for _, badPort := range []int{-1, 65536, 70000} {
		bad := ann
		bad.Port = badPort
		if _, err := BuildMDNSPacket(bad); err == nil {
			t.Errorf("BuildMDNSPacket(port=%d) expected error, got nil", badPort)
		}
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

func TestTailscaleCGNATBoundaryAndDedupSort(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		ip   net.IP
		want bool
	}{
		{"nil", nil, false},
		{"range lower bound", net.ParseIP("100.64.0.0"), true},
		{"range upper bound", net.ParseIP("100.127.255.255"), true},
		{"below range", net.ParseIP("100.63.255.255"), false},
		{"above range", net.ParseIP("100.128.0.0"), false},
		{"excluded metadata lower", net.ParseIP("100.100.0.0"), false},
		{"excluded metadata upper", net.ParseIP("100.100.0.255"), false},
		{"excluded resolver lower", net.ParseIP("100.100.100.0"), false},
		{"excluded resolver upper", net.ParseIP("100.100.100.255"), false},
		{"excluded block lower", net.ParseIP("100.115.92.0"), false},
		{"excluded block upper", net.ParseIP("100.115.93.255"), false},
		{"tailscale ipv6", net.ParseIP("fd7a:115c:a1e0::1"), false},
	}
	for _, tc := range cases {
		if got := IsTailscaleIP(tc.ip); got != tc.want {
			t.Errorf("IsTailscaleIP(%s: %v) = %v, want %v", tc.name, tc.ip, got, tc.want)
		}
	}

	info := NetworkInfo{
		LANIPs: []net.IP{
			net.ParseIP("192.168.1.20"),
			net.ParseIP("192.168.1.5"),
			net.ParseIP("192.168.1.20").To16(), // duplicate in 16-byte form
			nil,
		},
		TailscaleIPs: []net.IP{
			net.ParseIP("100.80.1.1"),
			net.ParseIP("100.64.0.2"),
			net.ParseIP("100.80.1.1"),
			net.ParseIP("192.168.1.5"), // cross-list duplicate
		},
	}
	got := info.AllAdvertisedIPs()
	want := []string{"192.168.1.5", "192.168.1.20", "100.64.0.2", "100.80.1.1"}
	if len(got) != len(want) {
		t.Fatalf("AllAdvertisedIPs len = %d (%v), want %v", len(got), got, want)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Fatalf("AllAdvertisedIPs[%d] = %s, want %s (full=%v)", i, got[i], want[i], got)
		}
	}

	// DetectNetworks must never emit duplicate LAN/Tailscale IPs on host interfaces.
	detected := DetectNetworks()
	seen := make(map[string]struct{})
	for _, ip := range detected.AllAdvertisedIPs() {
		k := ip.String()
		if _, dup := seen[k]; dup {
			t.Fatalf("DetectNetworks().AllAdvertisedIPs() emitted duplicate %s", k)
		}
		seen[k] = struct{}{}
	}
	for _, ip := range detected.TailscaleIPs {
		if !IsTailscaleIP(ip) {
			t.Fatalf("DetectNetworks().TailscaleIPs returned non-Tailscale IP %s", ip)
		}
	}
}

func TestQRTerminalQuietZone(t *testing.T) {
	t.Parallel()
	term, err := RenderQRTerminal(`{"v":1,"hostId":"abc","token":"tok"}`)
	if err != nil {
		t.Fatalf("RenderQRTerminal: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(term, "\n"), "\n")
	if len(lines) < 5 {
		t.Fatalf("expected >= 5 terminal QR lines, got %d", len(lines))
	}
	// Top row packs two quiet-zone rows -> every cell must be light full block "█".
	if strings.Trim(lines[0], "█") != "" {
		t.Fatalf("expected solid light quiet-zone top row, got %q", lines[0])
	}
	// Every row must preserve the 2-module light quiet-zone border on left & right.
	for i, line := range lines {
		runes := []rune(line)
		if len(runes) < 6 {
			t.Fatalf("line %d too short: %q", i, line)
		}
		if runes[0] != '█' || runes[1] != '█' || runes[len(runes)-2] != '█' || runes[len(runes)-1] != '█' {
			t.Fatalf("line %d missing 2-module light quiet-zone border: %q", i, line)
		}
	}
}

func TestTruncStrUTF8AndBeaconOmitsTailscale(t *testing.T) {
	t.Parallel()
	cut := truncStr(strings.Repeat("⌘", 10), 8)
	if len(cut) != 6 || cut != "⌘⌘" {
		t.Fatalf("truncStr split UTF-8 rune: got %q (len=%d)", cut, len(cut))
	}
	adv := NewAdvertiser(Announcement{HostID: "h1", Port: 9443}, BeaconPort)
	raw, err := adv.buildBeaconPayload(NetworkInfo{
		LANIPs:       []net.IP{net.ParseIP("192.168.1.50")},
		TailscaleIPs: []net.IP{net.ParseIP("100.80.1.2")},
	})
	if err != nil {
		t.Fatalf("buildBeaconPayload: %v", err)
	}
	if !strings.Contains(string(raw), "192.168.1.50:9443") || strings.Contains(string(raw), "100.80.1.2") {
		t.Fatalf("unexpected beacon payload hosts: %s", string(raw))
	}
}
