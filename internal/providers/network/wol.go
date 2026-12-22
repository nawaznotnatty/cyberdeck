package network

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

var globalBroadcastIPv4 = netip.MustParseAddr("255.255.255.255")

// ParseMAC parses a 48-bit Ethernet MAC address formatted as AA:BB:CC:DD:EE:FF or AA-BB-CC-DD-EE-FF.
func ParseMAC(mac string) ([6]byte, error) {
	var out [6]byte
	s := strings.TrimSpace(mac)
	if len(s) != 17 {
		return out, fmt.Errorf("invalid MAC address length: %q", mac)
	}
	sep := s[2]
	if sep != ':' && sep != '-' {
		return out, fmt.Errorf("invalid MAC separator in %q", mac)
	}
	for i := 0; i < 6; i++ {
		if i > 0 && s[i*3-1] != sep {
			return out, fmt.Errorf("inconsistent MAC separator in %q", mac)
		}
		b, err := hex.DecodeString(s[i*3 : i*3+2])
		if err != nil || len(b) != 1 {
			return out, fmt.Errorf("invalid MAC hex byte in %q", mac)
		}
		out[i] = b[0]
	}
	return out, nil
}

// BuildMagicPacket constructs a 102-byte IEEE 802.3 Wake-on-LAN magic packet:
// 6 bytes of 0xFF followed by 16 repetitions of the target 6-byte MAC address.
func BuildMagicPacket(mac [6]byte) [102]byte {
	var pkt [102]byte
	for i := 0; i < 6; i++ {
		pkt[i] = 0xFF
	}
	for i := 0; i < 16; i++ {
		copy(pkt[6+i*6:6+(i+1)*6], mac[:])
	}
	return pkt
}

// ValidateWoLBroadcastIP verifies that ipStr is 255.255.255.255 or a LAN/RFC1918/CGNAT/loopback IPv4 address.
func ValidateWoLBroadcastIP(ipStr string) (net.IP, error) {
	trimmed := strings.TrimSpace(ipStr)
	if trimmed == "" {
		return net.IPv4bcast, nil
	}
	addr, err := netip.ParseAddr(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid broadcast IP %q: %w", ipStr, err)
	}
	addr = addr.Unmap()
	if !addr.Is4() {
		return nil, fmt.Errorf("wol broadcast IP %q must be IPv4", ipStr)
	}
	if addr != globalBroadcastIPv4 && !domain.IsLANAddr(addr) {
		return nil, fmt.Errorf("wol broadcast IP %s rejected (must be 255.255.255.255 or LAN/loopback IPv4)", addr.String())
	}
	b := addr.As4()
	return net.IPv4(b[0], b[1], b[2], b[3]), nil
}

// SendMagicPacket sends a Wake-on-LAN magic packet over UDPv4 to broadcastIP:port.
// Empty broadcastIP defaults to 255.255.255.255 and port 0 defaults to 9.
func SendMagicPacket(ctx context.Context, macStr, broadcastIP string, port int) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	mac, err := ParseMAC(macStr)
	if err != nil {
		return err
	}
	ip, err := ValidateWoLBroadcastIP(broadcastIP)
	if err != nil {
		return err
	}
	if port == 0 {
		port = 9
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("wol port %d out of range [1..65535]", port)
	}

	pkt := BuildMagicPacket(mac)
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: ip, Port: port})
	if err != nil {
		return fmt.Errorf("dial wol udp4: %w", err)
	}
	defer func() { _ = conn.Close() }()

	deadline := time.Now().Add(2 * time.Second)
	if ctx != nil {
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
	}
	_ = conn.SetWriteDeadline(deadline)

	n, err := conn.Write(pkt[:])
	if err != nil {
		return fmt.Errorf("write wol packet: %w", err)
	}
	if n != len(pkt) {
		return errors.New("short write sending wol magic packet")
	}
	return nil
}
