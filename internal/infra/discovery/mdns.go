package discovery

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"
)

const (
	MDNSServiceType  = "_cyberdeck._tcp.local."
	MDNSAddr         = "224.0.0.251:5353"
	MaxMDNSTXTBytes  = 499  // strictly < 500 bytes
	MaxMDNSPacketLen = 1199 // strictly < 1,200 bytes
	BeaconPort       = 9445
	BeaconMagic      = "CYBERDECK_DISCOVER"
)

// Announcement describes the host advertised via mDNS and UDP broadcast beacon.
type Announcement struct {
	HostID   string
	Hostname string
	Port     int
	Version  string
	TLS      bool
	CertFP   string
	IPv4     net.IP
}

// BuildTXTRecord encodes strictly bounded (< 500 byte) DNS-SD TXT entries.
func BuildTXTRecord(a Announcement) ([]byte, error) {
	fpShort := a.CertFP
	if len(fpShort) > 16 {
		fpShort = fpShort[:16]
	}
	idShort := a.HostID
	if len(idShort) > 16 {
		idShort = idShort[:16]
	}
	tlsFlag := "0"
	if a.TLS {
		tlsFlag = "1"
	}
	pairs := []string{
		"v=1",
		"id=" + idShort,
		"ver=" + truncStr(a.Version, 16),
		"tls=" + tlsFlag,
		"fp=" + fpShort,
	}
	var buf bytes.Buffer
	for _, p := range pairs {
		if len(p) > 255 {
			p = p[:255]
		}
		if buf.Len()+1+len(p) >= MaxMDNSTXTBytes {
			break
		}
		buf.WriteByte(byte(len(p)))
		buf.WriteString(p)
	}
	if buf.Len() >= MaxMDNSTXTBytes {
		return nil, fmt.Errorf("TXT record %d bytes exceeds limit %d", buf.Len(), MaxMDNSTXTBytes)
	}
	return buf.Bytes(), nil
}

// BuildMDNSPacket builds an MTU-safe mDNS response packet (< 1,200 bytes total) containing PTR, SRV, TXT, and A records.
func BuildMDNSPacket(a Announcement) ([]byte, error) {
	txt, err := BuildTXTRecord(a)
	if err != nil {
		return nil, err
	}
	host := sanitizeDNSLabel(a.Hostname)
	if host == "" {
		host = "cyberdeck-host"
	}
	instanceName := host + "._cyberdeck._tcp.local."
	hostFQDN := host + ".local."

	var pkt bytes.Buffer
	// DNS Header: ID=0, Flags=0x8400 (QR=1, AA=1), QD=0, AN=4, NS=0, AR=0
	var hdr [12]byte
	binary.BigEndian.PutUint16(hdr[2:4], 0x8400)
	binary.BigEndian.PutUint16(hdr[6:8], 4)
	pkt.Write(hdr[:])

	// 1. PTR: _cyberdeck._tcp.local. -> <instance>
	writeDNSName(&pkt, MDNSServiceType)
	writeRRHeader(&pkt, 12, 0x0001, 120)
	var ptrData bytes.Buffer
	writeDNSName(&ptrData, instanceName)
	writeRData(&pkt, ptrData.Bytes())

	// 2. SRV: <instance> -> host:port
	writeDNSName(&pkt, instanceName)
	writeRRHeader(&pkt, 33, 0x8001, 120)
	var srvData bytes.Buffer
	var pri [6]byte
	binary.BigEndian.PutUint16(pri[4:6], uint16(a.Port))
	srvData.Write(pri[:])
	writeDNSName(&srvData, hostFQDN)
	writeRData(&pkt, srvData.Bytes())

	// 3. TXT: <instance>
	writeDNSName(&pkt, instanceName)
	writeRRHeader(&pkt, 16, 0x8001, 120)
	writeRData(&pkt, txt)

	// 4. A: <host>.local. -> IPv4
	ip4 := a.IPv4.To4()
	if ip4 == nil {
		ip4 = net.IPv4(127, 0, 0, 1).To4()
	}
	writeDNSName(&pkt, hostFQDN)
	writeRRHeader(&pkt, 1, 0x8001, 120)
	writeRData(&pkt, ip4)

	if pkt.Len() > MaxMDNSPacketLen {
		return nil, fmt.Errorf("mDNS packet %d bytes exceeds MTU-safe limit %d", pkt.Len(), MaxMDNSPacketLen)
	}
	return pkt.Bytes(), nil
}

// BeaconPayload is returned over UDP broadcast beacon responses.
type BeaconPayload struct {
	HostID   string   `json:"hostId"`
	Hostname string   `json:"hostname"`
	Port     int      `json:"port"`
	TLS      bool     `json:"tls"`
	CertFP   string   `json:"certFp"`
	Version  string   `json:"version"`
	Hosts    []string `json:"hosts"`
}

// Advertiser runs MTU-safe mDNS announcements on filtered physical LAN interfaces plus UDP beacon responder.
type Advertiser struct {
	ann        Announcement
	beaconPort int
}

// NewAdvertiser builds a discovery advertiser.
func NewAdvertiser(ann Announcement, beaconPort int) *Advertiser {
	if beaconPort <= 0 {
		beaconPort = BeaconPort
	}
	return &Advertiser{ann: ann, beaconPort: beaconPort}
}

// Run starts mDNS announcements and the companion UDP broadcast beacon until ctx is cancelled.
func (adv *Advertiser) Run(ctx context.Context) error {
	netInfo := DetectNetworks()
	go adv.runBeacon(ctx, netInfo)
	go adv.runMDNS(ctx, netInfo)
	<-ctx.Done()
	return nil
}

func (adv *Advertiser) runMDNS(ctx context.Context, netInfo NetworkInfo) {
	if len(netInfo.LANIfaces) == 0 || len(netInfo.LANIPs) == 0 {
		return
	}
	dst, err := net.ResolveUDPAddr("udp4", MDNSAddr)
	if err != nil {
		return
	}
	send := func() {
		for i, iface := range netInfo.LANIfaces {
			ip := netInfo.LANIPs[0]
			if i < len(netInfo.LANIPs) {
				ip = netInfo.LANIPs[i]
			}
			ann := adv.ann
			ann.IPv4 = ip
			pkt, err := BuildMDNSPacket(ann)
			if err != nil {
				continue
			}
			conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: 0})
			if err != nil {
				continue
			}
			_, _ = conn.WriteToUDP(pkt, dst)
			_ = conn.Close()
			_ = iface
		}
	}
	send()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			send()
		}
	}
}

func (adv *Advertiser) runBeacon(ctx context.Context, netInfo NetworkInfo) {
	addr := &net.UDPAddr{IP: net.IPv4zero, Port: adv.beaconPort}
	conn, err := net.ListenUDP("udp4", addr)
	if err != nil {
		return
	}
	defer conn.Close()
	bCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-bCtx.Done()
		_ = conn.Close()
	}()

	var hosts []string
	for _, ip := range netInfo.AllAdvertisedIPs() {
		hosts = append(hosts, fmt.Sprintf("%s:%d", ip.String(), adv.ann.Port))
	}
	resp, err := json.Marshal(BeaconPayload{
		HostID:   adv.ann.HostID,
		Hostname: adv.ann.Hostname,
		Port:     adv.ann.Port,
		TLS:      adv.ann.TLS,
		CertFP:   adv.ann.CertFP,
		Version:  adv.ann.Version,
		Hosts:    hosts,
	})
	if err != nil {
		return
	}

	buf := make([]byte, 256)
	for {
		n, remote, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		if strings.TrimSpace(string(buf[:n])) == BeaconMagic {
			_, _ = conn.WriteToUDP(resp, remote)
		}
	}
}

func writeDNSName(b *bytes.Buffer, name string) {
	name = strings.TrimSuffix(name, ".")
	for _, label := range strings.Split(name, ".") {
		if label == "" {
			continue
		}
		if len(label) > 63 {
			label = label[:63]
		}
		b.WriteByte(byte(len(label)))
		b.WriteString(label)
	}
	b.WriteByte(0)
}

func writeRRHeader(b *bytes.Buffer, rrType, rrClass uint16, ttl uint32) {
	var h [8]byte
	binary.BigEndian.PutUint16(h[0:2], rrType)
	binary.BigEndian.PutUint16(h[2:4], rrClass)
	binary.BigEndian.PutUint32(h[4:8], ttl)
	b.Write(h[:])
}

func writeRData(b *bytes.Buffer, data []byte) {
	var lenBuf [2]byte
	binary.BigEndian.PutUint16(lenBuf[:], uint16(len(data)))
	b.Write(lenBuf[:])
	b.Write(data)
}

func sanitizeDNSLabel(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else if r == '.' || r == ' ' || r == '_' {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

func truncStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
