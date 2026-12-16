package discovery

import (
	"net"
	"testing"
)

func TestIsTailscaleIP(t *testing.T) {
	tests := []struct {
		name string
		ip   string
		want bool
	}{
		{name: "range lower bound", ip: "100.64.0.0", want: true},
		{name: "range middle", ip: "100.100.50.1", want: true},
		{name: "range upper bound", ip: "100.127.255.255", want: true},
		{name: "excluded metadata lower", ip: "100.100.0.0", want: false},
		{name: "excluded metadata upper", ip: "100.100.0.255", want: false},
		{name: "excluded resolver lower", ip: "100.100.100.0", want: false},
		{name: "excluded resolver upper", ip: "100.100.100.255", want: false},
		{name: "excluded block lower", ip: "100.115.92.0", want: false},
		{name: "excluded block upper", ip: "100.115.93.255", want: false},
		{name: "just below range", ip: "100.63.255.255", want: false},
		{name: "just above range", ip: "100.128.0.0", want: false},
		{name: "private lan", ip: "192.168.1.50", want: false},
		{name: "private lan ten", ip: "10.0.0.1", want: false},
		{name: "public dns", ip: "8.8.8.8", want: false},
		{name: "tailscale ipv6", ip: "fd7a:115c:a1e0::1", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ip := net.ParseIP(tt.ip)
			if ip == nil {
				t.Fatalf("invalid test address %q", tt.ip)
			}
			if got := IsTailscaleIP(ip); got != tt.want {
				t.Fatalf("IsTailscaleIP(%s) = %v, want %v", tt.ip, got, tt.want)
			}
		})
	}
}

func TestIsTailscaleIPNil(t *testing.T) {
	if IsTailscaleIP(nil) {
		t.Fatal("IsTailscaleIP(nil) = true, want false")
	}
}

func TestDetectTailscaleIPs(t *testing.T) {
	ips, err := DetectTailscaleIPs()
	if err != nil {
		t.Logf("DetectTailscaleIPs reported interface errors: %v", err)
	}

	seen := map[string]struct{}{}
	for _, ip := range ips {
		if !IsTailscaleIP(ip) {
			t.Fatalf("DetectTailscaleIPs returned non-Tailscale address %s", ip)
		}
		key := ip.String()
		if _, duplicate := seen[key]; duplicate {
			t.Fatalf("DetectTailscaleIPs returned duplicate address %s", ip)
		}
		seen[key] = struct{}{}
	}
}
