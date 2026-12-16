// Package discovery provides local network service discovery for Cyberdeck
// hosts: an mDNS advertiser for the _cyberdeck._tcp service, a UDP broadcast
// beacon, Tailscale address detection and pairing code rendering.
package discovery

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/hashicorp/mdns"
)

const (
	// ServiceName is the mDNS service type advertised by Cyberdeck hosts.
	ServiceName = "_cyberdeck._tcp"

	// DefaultTiers lists the client tiers a Cyberdeck host advertises when
	// no explicit tier list is configured.
	DefaultTiers = "modern,legacy,eink"

	// MaxTXTRecordBytes is the maximum permitted combined size of the mDNS
	// TXT entries. A payload reaching this size is rejected.
	MaxTXTRecordBytes = 500

	// MaxMDNSPacketBytes is the maximum permitted size of a single mDNS
	// packet.
	MaxMDNSPacketBytes = 1200

	// defaultMDNSDomain is the DNS-SD domain used when none is configured.
	defaultMDNSDomain = "local."

	// dnsHeaderBytes is the size of a DNS message header.
	dnsHeaderBytes = 12

	// dnsRecordOverhead is the size of the fixed part of a resource record:
	// type, class, TTL and RDLENGTH.
	dnsRecordOverhead = 10
)

// HostInfo carries the host identity advertised in mDNS TXT records.
type HostInfo struct {
	// HostID is the stable host identifier, for example cd_9f81a4b2.
	HostID string
	// Port is the public network listener port clients connect to.
	Port int
	// Fingerprint is the host's public key fingerprint.
	Fingerprint string
	// Version is the host software version.
	Version string
	// Tiers lists the supported client tiers, comma separated.
	Tiers string
}

// BuildTXTRecords renders the host identity as mDNS TXT key/value entries.
func BuildTXTRecords(info HostInfo) []string {
	tiers := info.Tiers
	if tiers == "" {
		tiers = DefaultTiers
	}
	return []string{
		"host_id=" + info.HostID,
		"port=" + strconv.Itoa(info.Port),
		"fingerprint=" + info.Fingerprint,
		"version=" + info.Version,
		"tiers=" + tiers,
	}
}

// ValidateTXT rejects TXT payloads whose combined entry size reaches
// MaxTXTRecordBytes.
func ValidateTXT(txt []string) error {
	total := 0
	for _, entry := range txt {
		total += len(entry)
	}
	if total >= MaxTXTRecordBytes {
		return fmt.Errorf("mdns TXT records too large: %d bytes (limit %d)", total, MaxTXTRecordBytes)
	}
	return nil
}

// MDNSConfig configures the mDNS advertiser.
type MDNSConfig struct {
	HostInfo

	// Instance overrides the advertised instance label.
	Instance string
	// HostName is the fully qualified host name (trailing dot) advertised
	// for the service. It defaults to the operating system host name.
	HostName string
	// Domain is the DNS-SD domain. It defaults to "local.".
	Domain string
	// IPs are the addresses advertised for the host. When empty the
	// addresses of the selected interface are used.
	IPs []net.IP
	// LANOnly restricts the advertiser to non-loopback interfaces.
	LANOnly bool
	// Iface pins the advertiser to a single network interface.
	Iface *net.Interface
}

// MDNSService advertises a Cyberdeck host over mDNS.
type MDNSService struct {
	server *mdns.Server
	zone   mdns.Zone
}

// StartMDNS starts advertising the Cyberdeck service over mDNS. The returned
// service must be shut down with Shutdown to release the multicast listeners.
func StartMDNS(cfg MDNSConfig) (*MDNSService, error) {
	if cfg.Port <= 0 || cfg.Port > 65535 {
		return nil, fmt.Errorf("mdns: invalid public listener port %d", cfg.Port)
	}
	if cfg.HostID == "" {
		return nil, errors.New("mdns: host id is required")
	}

	txt := BuildTXTRecords(cfg.HostInfo)
	if err := ValidateTXT(txt); err != nil {
		return nil, err
	}

	hostName, err := resolveHostName(cfg.HostName)
	if err != nil {
		return nil, err
	}

	domain := cfg.Domain
	if domain == "" {
		domain = defaultMDNSDomain
	}

	iface, err := selectInterface(cfg)
	if err != nil {
		return nil, err
	}

	ips := cfg.IPs
	if len(ips) == 0 {
		ips = interfaceAddresses(iface)
	}
	if len(ips) == 0 {
		return nil, errors.New("mdns: no IP addresses available to advertise")
	}

	instance := cfg.Instance
	if instance == "" {
		instance = "Cyberdeck-" + cfg.HostID
	}

	if size := estimatePacketSize(instance, hostName, domain, ips, txt); size >= MaxMDNSPacketBytes {
		return nil, fmt.Errorf("mdns: estimated packet size %d bytes exceeds limit %d", size, MaxMDNSPacketBytes)
	}

	zone, err := mdns.NewMDNSService(instance, ServiceName, domain, hostName, cfg.Port, ips, txt)
	if err != nil {
		return nil, fmt.Errorf("mdns: build service: %w", err)
	}

	server, err := mdns.NewServer(&mdns.Config{Zone: zone, Iface: iface})
	if err != nil && iface != nil {
		// The selected interface could not join the multicast group. Fall
		// back to the system default multicast interface.
		server, err = mdns.NewServer(&mdns.Config{Zone: zone})
	}
	if err != nil {
		return nil, fmt.Errorf("mdns: start server: %w", err)
	}

	return &MDNSService{server: server, zone: zone}, nil
}

// Zone returns the advertised mDNS zone.
func (s *MDNSService) Zone() mdns.Zone {
	if s == nil {
		return nil
	}
	return s.zone
}

// Shutdown stops the advertiser and releases its multicast listeners. It is
// safe to call more than once.
func (s *MDNSService) Shutdown() error {
	if s == nil || s.server == nil {
		return nil
	}
	if err := s.server.Shutdown(); err != nil {
		return fmt.Errorf("mdns: shutdown: %w", err)
	}
	return nil
}

// resolveHostName returns the fully qualified host name to advertise.
func resolveHostName(hostName string) (string, error) {
	if hostName != "" {
		if !strings.HasSuffix(hostName, ".") {
			hostName += "."
		}
		return hostName, nil
	}
	name, err := os.Hostname()
	if err != nil {
		return "", fmt.Errorf("mdns: determine host name: %w", err)
	}
	if name == "" {
		name = "cyberdeck"
	}
	return name + ".", nil
}

// selectInterface picks the single interface the advertiser binds to. The
// mDNS server supports exactly one interface, so the first eligible one is
// used. A nil interface lets the server use the system default.
func selectInterface(cfg MDNSConfig) (*net.Interface, error) {
	if cfg.Iface != nil {
		if cfg.Iface.Flags&net.FlagUp == 0 {
			return nil, fmt.Errorf("mdns: interface %s is down", cfg.Iface.Name)
		}
		return cfg.Iface, nil
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("mdns: enumerate interfaces: %w", err)
	}
	for i := range ifaces {
		ifc := &ifaces[i]
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagMulticast == 0 {
			continue
		}
		if isVirtualInterface(ifc.Name) {
			continue
		}
		if cfg.LANOnly && ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		if cfg.LANOnly && len(interfaceAddresses(ifc)) == 0 {
			continue
		}
		return ifc, nil
	}
	return nil, nil
}

// isVirtualInterface reports whether the interface name looks like a virtual
// container/VPN/tunnel adapter that should never be used for LAN advertising.
func isVirtualInterface(name string) bool {
	lower := strings.ToLower(name)
	for _, token := range []string{
		"docker", "br-", "veth", "virbr", "cni", "flannel", "kube",
		"tailscale", "utun", "wg", "tun", "tap", "wsl", "vethernet",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

// EligibleLANIPs returns non-loopback global unicast IPs collected strictly
// from non-virtual, up, multicast-capable interfaces.
func EligibleLANIPs() []net.IP {
	var ips []net.IP
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || isVirtualInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		ips = append(ips, usableAddresses(addrs)...)
	}
	return ips
}

// interfaceAddresses returns the globally routable addresses of an interface,
// or of every interface when iface is nil.
func interfaceAddresses(iface *net.Interface) []net.IP {
	if iface != nil {
		addrs, err := iface.Addrs()
		if err != nil {
			return nil
		}
		return usableAddresses(addrs)
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var ips []net.IP
	for i := range ifaces {
		addrs, err := ifaces[i].Addrs()
		if err != nil {
			continue
		}
		ips = append(ips, usableAddresses(addrs)...)
	}
	return ips
}

// usableAddresses extracts the globally routable addresses from an address
// list, dropping loopback, link-local and unspecified addresses.
func usableAddresses(addrs []net.Addr) []net.IP {
	var ips []net.IP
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
		if ip == nil || !ip.IsGlobalUnicast() {
			continue
		}
		ips = append(ips, ip)
	}
	return ips
}

// estimatePacketSize conservatively estimates the size of the mDNS response
// carrying the advertised records. Name compression is ignored, so the
// estimate is an upper bound of the encoded packet.
func estimatePacketSize(instance, hostName, domain string, ips []net.IP, txt []string) int {
	instanceName := instance + "." + ServiceName + "." + domain
	enumName := "_services._dns-sd._udp." + domain

	size := dnsHeaderBytes
	// PTR record advertising the service.
	size += dnsRecordOverhead + len(enumName) + 1 + len(instanceName) + 1
	// SRV record pointing at the host.
	size += dnsRecordOverhead + len(instanceName) + 1 + 6 + len(hostName) + 1
	// TXT record holding the host identity.
	txtBytes := 0
	for _, entry := range txt {
		txtBytes += len(entry) + 1
	}
	size += dnsRecordOverhead + len(instanceName) + 1 + txtBytes
	// Address records for the host.
	for _, ip := range ips {
		switch {
		case ip.To4() != nil:
			size += dnsRecordOverhead + len(hostName) + 1 + 4
		case ip.To16() != nil:
			size += dnsRecordOverhead + len(hostName) + 1 + 16
		}
	}
	return size
}
