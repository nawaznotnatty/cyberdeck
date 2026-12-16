package discovery

import (
	"net"
	"strings"
	"testing"

	"github.com/hashicorp/mdns"
)

func TestBuildTXTRecords(t *testing.T) {
	records := BuildTXTRecords(HostInfo{
		HostID:      "cd_9f81a4b2",
		Port:        8443,
		Fingerprint: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		Version:     "0.1.0",
		Tiers:       "modern,legacy,eink",
	})

	want := []string{
		"host_id=cd_9f81a4b2",
		"port=8443",
		"fingerprint=e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"version=0.1.0",
		"tiers=modern,legacy,eink",
	}
	if len(records) != len(want) {
		t.Fatalf("record count mismatch: got %d, want %d", len(records), len(want))
	}
	for i := range want {
		if records[i] != want[i] {
			t.Fatalf("record %d mismatch: got %q, want %q", i, records[i], want[i])
		}
	}
}

func TestBuildTXTRecordsDefaultsTiers(t *testing.T) {
	records := BuildTXTRecords(HostInfo{HostID: "cd_test", Port: 8443})
	found := false
	for _, record := range records {
		if record == "tiers="+DefaultTiers {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected default tier record %q, got %v", "tiers="+DefaultTiers, records)
	}
}

func TestValidateTXTAcceptsSmallPayload(t *testing.T) {
	if err := ValidateTXT([]string{"host_id=cd_test", "port=8443"}); err != nil {
		t.Fatalf("ValidateTXT returned error: %v", err)
	}
}

func TestValidateTXTRejectsPayloadAtLimit(t *testing.T) {
	entries := make([]string, 0, 5)
	for i := 0; i < 5; i++ {
		entries = append(entries, strings.Repeat("x", 100))
	}
	if err := ValidateTXT(entries); err == nil {
		t.Fatal("ValidateTXT expected error for 500 byte payload, got nil")
	}
}

func TestValidateTXTAcceptsPayloadBelowLimit(t *testing.T) {
	entries := []string{
		strings.Repeat("x", 100),
		strings.Repeat("x", 100),
		strings.Repeat("x", 100),
		strings.Repeat("x", 100),
		strings.Repeat("x", 99),
	}
	if err := ValidateTXT(entries); err != nil {
		t.Fatalf("ValidateTXT returned error: %v", err)
	}
}

func TestStartMDNSRejectsInvalidPort(t *testing.T) {
	_, err := StartMDNS(MDNSConfig{HostInfo: HostInfo{HostID: "cd_test"}})
	if err == nil {
		t.Fatal("StartMDNS expected error for invalid port, got nil")
	}
}

func TestStartMDNSRejectsMissingHostID(t *testing.T) {
	_, err := StartMDNS(MDNSConfig{HostInfo: HostInfo{Port: 8443}})
	if err == nil {
		t.Fatal("StartMDNS expected error for missing host id, got nil")
	}
}

func TestStartMDNSRejectsOversizedTXT(t *testing.T) {
	_, err := StartMDNS(MDNSConfig{
		HostInfo: HostInfo{
			HostID:      "cd_test",
			Port:        8443,
			Fingerprint: strings.Repeat("f", 600),
		},
	})
	if err == nil {
		t.Fatal("StartMDNS expected error for oversized TXT records, got nil")
	}
	if !strings.Contains(err.Error(), "TXT") {
		t.Fatalf("expected TXT size error, got %v", err)
	}
}

func TestStartMDNSRejectsOversizedPacket(t *testing.T) {
	_, err := StartMDNS(MDNSConfig{
		HostInfo: HostInfo{
			HostID: "cd_test",
			Port:   8443,
		},
		HostName: strings.Repeat("a", 1300) + ".",
		IPs:      []net.IP{net.ParseIP("192.168.1.50")},
	})
	if err == nil {
		t.Fatal("StartMDNS expected error for oversized packet, got nil")
	}
	if !strings.Contains(err.Error(), "packet") {
		t.Fatalf("expected packet size error, got %v", err)
	}
}

func TestStartMDNSLifecycle(t *testing.T) {
	cfg := MDNSConfig{
		HostInfo: HostInfo{
			HostID:      "cd_9f81a4b2",
			Port:        8443,
			Fingerprint: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
			Version:     "0.1.0",
			Tiers:       "modern,legacy,eink",
		},
		HostName: "cyberdeck-test.local.",
		Domain:   "local.",
		IPs:      []net.IP{net.ParseIP("192.168.1.50")},
	}

	service, err := StartMDNS(cfg)
	if err != nil {
		t.Skipf("mDNS advertising unavailable in this environment: %v", err)
	}

	zone, ok := service.Zone().(*mdns.MDNSService)
	if !ok {
		t.Fatalf("zone has unexpected type %T", service.Zone())
	}
	if zone.Service != ServiceName {
		t.Errorf("service mismatch: got %q, want %q", zone.Service, ServiceName)
	}
	if zone.Port != 8443 {
		t.Errorf("port mismatch: got %d, want %d", zone.Port, 8443)
	}
	want := BuildTXTRecords(cfg.HostInfo)
	if len(zone.TXT) != len(want) {
		t.Fatalf("TXT count mismatch: got %d, want %d", len(zone.TXT), len(want))
	}
	for i := range want {
		if zone.TXT[i] != want[i] {
			t.Errorf("TXT record %d mismatch: got %q, want %q", i, zone.TXT[i], want[i])
		}
	}

	if err := service.Shutdown(); err != nil {
		t.Fatalf("Shutdown returned error: %v", err)
	}
	if err := service.Shutdown(); err != nil {
		t.Fatalf("second Shutdown returned error: %v", err)
	}
}

func TestIsVirtualInterfaceFiltering(t *testing.T) {
	cases := []struct {
		name  string
		iface string
		want  bool
	}{
		{"docker bridge", "docker0", true},
		{"custom bridge", "br-1a2b", true},
		{"veth pair", "veth0a1b2c", true},
		{"libvirt bridge", "virbr0", true},
		{"cni bridge", "cni0", true},
		{"flannel overlay", "flannel.1", true},
		{"kube ipvs", "kube-ipvs0", true},
		{"tailscale", "tailscale0", true},
		{"macos utun", "utun3", true},
		{"wireguard", "wg0", true},
		{"tunnel", "tun0", true},
		{"tap", "tap0", true},
		{"wsl upper", "WSL", true},
		{"windows vethernet", "vEthernet (Default Switch)", true},
		{"macos ethernet", "en0", false},
		{"linux ethernet", "eth0", false},
		{"wireless", "wlan0", false},
		{"predictable ethernet", "enp3s0", false},
		{"wifi mixed case", "Wi-Fi", false},
		{"windows ethernet", "Ethernet", false},
	}
	for _, tc := range cases {
		t.Run(tc.iface, func(t *testing.T) {
			if got := isVirtualInterface(tc.iface); got != tc.want {
				t.Fatalf("isVirtualInterface(%q) = %v, want %v", tc.iface, got, tc.want)
			}
		})
	}
}

func TestEligibleLANIPsNoVirtualLoopback(t *testing.T) {
	ips := EligibleLANIPs()
	for _, ip := range ips {
		if ip == nil {
			t.Fatal("EligibleLANIPs returned a nil IP")
		}
		if ip.IsLoopback() {
			t.Fatalf("EligibleLANIPs returned loopback address %s", ip)
		}
		if ip.IsLinkLocalUnicast() {
			t.Fatalf("EligibleLANIPs returned link-local unicast address %s", ip)
		}
	}
}
