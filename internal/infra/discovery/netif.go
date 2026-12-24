package discovery

import (
	"bytes"
	"net"
	"sort"
	"strings"
)

var (
	// Tailscale CGNAT range 100.64.0.0/10
	_, tailscaleCGNAT, _ = net.ParseCIDR("100.64.0.0/10")
	// Explicitly excluded sub-ranges inside CGNAT per Cyberdeck discovery invariant.
	_, exclude1, _ = net.ParseCIDR("100.100.0.0/24")
	_, exclude2, _ = net.ParseCIDR("100.100.100.0/24")
	_, exclude3, _ = net.ParseCIDR("100.115.92.0/23")
)

var virtualIfPrefixes = []string{
	"lo",
	"docker",
	"br-",
	"veth",
	"virbr",
	"vmnet",
	"vboxnet",
	"wsl",
	"vethernet",
	"cni",
	"flannel",
	"kube",
	"podman",
	"wg",
	"tun",
	"utun",
	"tap",
}

// InterfaceIP pairs a physical multicast-capable LAN interface with its own IPv4 address.
type InterfaceIP struct {
	Iface net.Interface
	IP    net.IP
}

// NetworkInfo summarizes detected physical LAN and passive Tailscale endpoints.
type NetworkInfo struct {
	LANIPs       []net.IP
	LANIfaces    []net.Interface
	LANEndpoints []InterfaceIP
	TailscaleIPs []net.IP
}

// IsTailscaleIP reports whether ip falls inside 100.64.0.0/10 while explicitly excluding
// 100.100.0.0/24, 100.100.100.0/24, and 100.115.92.0/23.
func IsTailscaleIP(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	if !tailscaleCGNAT.Contains(ip4) {
		return false
	}
	if exclude1.Contains(ip4) || exclude2.Contains(ip4) || exclude3.Contains(ip4) {
		return false
	}
	return true
}

// IsExcludedInterface reports whether an interface name belongs to loopback, Docker, WSL, or virtual NICs.
func IsExcludedInterface(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	for _, p := range virtualIfPrefixes {
		if low == p || strings.HasPrefix(low, p) {
			return true
		}
	}
	return false
}

// DetectNetworks inspects host interfaces to separate physical LAN interfaces from passive Tailscale IPs.
func DetectNetworks() NetworkInfo {
	var info NetworkInfo
	ifaces, err := net.Interfaces()
	if err != nil {
		return info
	}
	seenLAN := make(map[[4]byte]struct{})
	seenTS := make(map[[4]byte]struct{})
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		nameLow := strings.ToLower(iface.Name)
		isTSName := strings.Contains(nameLow, "tailscale")
		excluded := IsExcludedInterface(iface.Name)
		hasLAN := false
		var ifaceLANIPs []net.IP
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil {
				continue
			}
			var key [4]byte
			copy(key[:], ip4)
			if IsTailscaleIP(ip4) {
				if _, dup := seenTS[key]; !dup {
					seenTS[key] = struct{}{}
					info.TailscaleIPs = append(info.TailscaleIPs, ip4)
				}
				continue
			}
			if excluded || isTSName {
				continue
			}
			if _, dup := seenLAN[key]; !dup {
				seenLAN[key] = struct{}{}
				info.LANIPs = append(info.LANIPs, ip4)
			}
			ifaceLANIPs = append(ifaceLANIPs, ip4)
			hasLAN = true
		}
		if hasLAN && iface.Flags&net.FlagMulticast != 0 {
			info.LANIfaces = append(info.LANIfaces, iface)
			sortIPv4s(ifaceLANIPs)
			seenIfIP := make(map[[4]byte]struct{}, len(ifaceLANIPs))
			for _, ip4 := range ifaceLANIPs {
				var key [4]byte
				copy(key[:], ip4)
				if _, dup := seenIfIP[key]; dup {
					continue
				}
				seenIfIP[key] = struct{}{}
				info.LANEndpoints = append(info.LANEndpoints, InterfaceIP{Iface: iface, IP: ip4})
			}
		}
	}
	sortIPv4s(info.LANIPs)
	sortIPv4s(info.TailscaleIPs)
	return info
}

// AllAdvertisedIPs returns combined deduplicated LAN + Tailscale IPs suitable for TLS SANs and QR payloads.
func (n NetworkInfo) AllAdvertisedIPs() []net.IP {
	out := make([]net.IP, 0, len(n.LANIPs)+len(n.TailscaleIPs))
	seen := make(map[string]struct{}, len(n.LANIPs)+len(n.TailscaleIPs))
	appendDedup := func(ips []net.IP) {
		for _, ip := range ips {
			if ip == nil {
				continue
			}
			if v4 := ip.To4(); v4 != nil {
				ip = v4
			}
			k := ip.String()
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			out = append(out, ip)
		}
	}
	lan := append([]net.IP(nil), n.LANIPs...)
	ts := append([]net.IP(nil), n.TailscaleIPs...)
	sortIPv4s(lan)
	sortIPv4s(ts)
	appendDedup(lan)
	appendDedup(ts)
	return out
}

func sortIPv4s(ips []net.IP) {
	sort.Slice(ips, func(i, j int) bool {
		a := ips[i].To4()
		b := ips[j].To4()
		if a == nil && b == nil {
			return bytes.Compare(ips[i], ips[j]) < 0
		}
		if a == nil {
			return false
		}
		if b == nil {
			return true
		}
		return bytes.Compare(a, b) < 0
	})
}
