package discovery

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"sort"
)

var (
	// tailscaleRange is the CGNAT range Tailscale allocates addresses from.
	tailscaleRange = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

	// tailscaleExclusions are CGNAT blocks Tailscale reserves for other
	// services and therefore never assigns to a node.
	tailscaleExclusions = []*net.IPNet{
		{IP: net.IPv4(100, 100, 0, 0), Mask: net.CIDRMask(24, 32)},
		{IP: net.IPv4(100, 100, 100, 0), Mask: net.CIDRMask(24, 32)},
		{IP: net.IPv4(100, 115, 92, 0), Mask: net.CIDRMask(23, 32)},
	}
)

// IsTailscaleIP reports whether ip is an address Tailscale can assign. Only
// IPv4 addresses inside the CGNAT range qualify, and the blocks Tailscale
// reserves for other services are excluded.
func IsTailscaleIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	if !tailscaleRange.Contains(v4) {
		return false
	}
	for _, exclusion := range tailscaleExclusions {
		if exclusion.Contains(v4) {
			return false
		}
	}
	return true
}

// DetectTailscaleIPs returns the Tailscale addresses assigned to the local
// interfaces. Interface lookup failures are reported alongside the addresses
// that were found.
func DetectTailscaleIPs() ([]net.IP, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("tailscale: enumerate interfaces: %w", err)
	}

	var (
		found []net.IP
		errs  []error
		seen  = map[string]struct{}{}
	)
	for i := range ifaces {
		addrs, err := ifaces[i].Addrs()
		if err != nil {
			errs = append(errs, fmt.Errorf("tailscale: read addresses of %s: %w", ifaces[i].Name, err))
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch value := addr.(type) {
			case *net.IPNet:
				ip = value.IP
			case *net.IPAddr:
				ip = value.IP
			default:
				continue
			}
			if !IsTailscaleIP(ip) {
				continue
			}
			key := ip.String()
			if _, duplicate := seen[key]; duplicate {
				continue
			}
			seen[key] = struct{}{}
			found = append(found, ip)
		}
	}

	sort.Slice(found, func(i, j int) bool {
		return bytes.Compare(found[i].To4(), found[j].To4()) < 0
	})
	return found, errors.Join(errs...)
}
