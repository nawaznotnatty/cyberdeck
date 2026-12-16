package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"
)

const (
	// DefaultBeaconInterval is the delay between beacon datagrams when no
	// interval is configured.
	DefaultBeaconInterval = 3 * time.Second

	// MaxBeaconPayloadBytes is the maximum permitted size of an encoded
	// beacon payload. A payload reaching this size is rejected.
	MaxBeaconPayloadBytes = 512

	// beaconService identifies Cyberdeck beacons on the wire.
	beaconService = "cyberdeck"

	// beaconVersion is the beacon payload version.
	beaconVersion = 1
)

// BeaconConfig configures the UDP broadcast beacon.
type BeaconConfig struct {
	// Port is the local UDP port the beacon socket binds to. Zero selects
	// an ephemeral port.
	Port int
	// BroadcastAddr is the datagram destination. A bare address uses Port
	// as the destination port.
	BroadcastAddr string
	// Interval is the delay between beacons. Zero selects
	// DefaultBeaconInterval.
	Interval time.Duration
	// HostID identifies the advertising host.
	HostID string
	// PublicPort is the public listener port advertised to clients.
	PublicPort int
	// Fingerprint is the host's public key fingerprint.
	Fingerprint string
}

// beaconPayload is the wire format of a beacon datagram.
type beaconPayload struct {
	Service     string `json:"service"`
	Version     int    `json:"v"`
	HostID      string `json:"host_id"`
	Port        int    `json:"port"`
	Fingerprint string `json:"fingerprint"`
	Timestamp   int64  `json:"timestamp"`
}

// BeaconAdvertiser periodically broadcasts the host discovery beacon.
type BeaconAdvertiser struct {
	cfg      BeaconConfig
	conn     *net.UDPConn
	dst      *net.UDPAddr
	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
	errMu    sync.Mutex
	err      error
}

// StartBeacon binds the beacon socket and starts broadcasting. Broadcasting
// stops when ctx is cancelled or Stop is called.
func StartBeacon(ctx context.Context, cfg BeaconConfig) (*BeaconAdvertiser, error) {
	if cfg.HostID == "" {
		return nil, fmt.Errorf("beacon: host id is required")
	}
	if cfg.PublicPort <= 0 || cfg.PublicPort > 65535 {
		return nil, fmt.Errorf("beacon: invalid public listener port %d", cfg.PublicPort)
	}

	interval := cfg.Interval
	if interval <= 0 {
		interval = DefaultBeaconInterval
	}
	cfg.Interval = interval

	payload, err := encodeBeacon(cfg, time.Now())
	if err != nil {
		return nil, err
	}
	if len(payload) >= MaxBeaconPayloadBytes {
		return nil, fmt.Errorf("beacon: payload is %d bytes (limit %d)", len(payload), MaxBeaconPayloadBytes)
	}

	dst, err := resolveBroadcastAddr(cfg)
	if err != nil {
		return nil, err
	}

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: cfg.Port})
	if err != nil {
		return nil, fmt.Errorf("beacon: bind udp socket: %w", err)
	}

	advertiser := &BeaconAdvertiser{
		cfg:    cfg,
		conn:   conn,
		dst:    dst,
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	go advertiser.run(ctx, interval)
	return advertiser, nil
}

// Stop halts broadcasting, closes the socket and reports the first error
// encountered while sending. It is safe to call more than once.
func (b *BeaconAdvertiser) Stop() error {
	b.stopOnce.Do(func() {
		close(b.stopCh)
	})
	<-b.doneCh
	return b.Err()
}

// Err returns the first error encountered while sending beacons.
func (b *BeaconAdvertiser) Err() error {
	b.errMu.Lock()
	defer b.errMu.Unlock()
	return b.err
}

// run broadcasts until the advertiser is stopped or the context is cancelled.
func (b *BeaconAdvertiser) run(ctx context.Context, interval time.Duration) {
	defer close(b.doneCh)
	defer func() {
		if err := b.conn.Close(); err != nil {
			b.setErr(fmt.Errorf("beacon: close socket: %w", err))
		}
	}()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if err := b.send(); err != nil {
			b.setErr(err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-b.stopCh:
			return
		case <-ticker.C:
		}
	}
}

// send broadcasts a single beacon datagram.
func (b *BeaconAdvertiser) send() error {
	payload, err := encodeBeacon(b.cfg, time.Now())
	if err != nil {
		return err
	}
	if len(payload) >= MaxBeaconPayloadBytes {
		return fmt.Errorf("beacon: payload is %d bytes (limit %d)", len(payload), MaxBeaconPayloadBytes)
	}
	if _, err := b.conn.WriteToUDP(payload, b.dst); err != nil {
		return fmt.Errorf("beacon: send datagram: %w", err)
	}
	return nil
}

// setErr records the first error encountered by the advertiser.
func (b *BeaconAdvertiser) setErr(err error) {
	b.errMu.Lock()
	defer b.errMu.Unlock()
	if b.err == nil {
		b.err = err
	}
}

// encodeBeacon renders the beacon payload for the given configuration.
func encodeBeacon(cfg BeaconConfig, now time.Time) ([]byte, error) {
	payload := beaconPayload{
		Service:     beaconService,
		Version:     beaconVersion,
		HostID:      cfg.HostID,
		Port:        cfg.PublicPort,
		Fingerprint: cfg.Fingerprint,
		Timestamp:   now.Unix(),
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("beacon: encode payload: %w", err)
	}
	return encoded, nil
}

// resolveBroadcastAddr resolves the datagram destination, falling back to the
// configured local port when the address carries no port.
func resolveBroadcastAddr(cfg BeaconConfig) (*net.UDPAddr, error) {
	host := cfg.BroadcastAddr
	if host == "" {
		host = "255.255.255.255"
	}
	if _, _, err := net.SplitHostPort(host); err != nil {
		if cfg.Port <= 0 {
			return nil, fmt.Errorf("beacon: broadcast address %q must include a port", cfg.BroadcastAddr)
		}
		host = net.JoinHostPort(host, strconv.Itoa(cfg.Port))
	}
	addr, err := net.ResolveUDPAddr("udp4", host)
	if err != nil {
		return nil, fmt.Errorf("beacon: resolve broadcast address %q: %w", cfg.BroadcastAddr, err)
	}
	return addr, nil
}
