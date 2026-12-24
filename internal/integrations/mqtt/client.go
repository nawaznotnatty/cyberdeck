package mqtt

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

const (
	pktConnect    byte = 1
	pktConnack    byte = 2
	pktPublish    byte = 3
	pktPuback     byte = 4
	pktSubscribe  byte = 8
	pktSuback     byte = 9
	pktPingreq    byte = 12
	pktPingresp   byte = 13
	pktDisconnect byte = 14

	defaultKeepAliveSec      = 30
	defaultOpTimeout         = 3 * time.Second
	maxMQTTRemainingSize     = 1 << 20 // 1 MiB inbound cap
	maxMQTTProtocolRemaining = 268435455
	maxMQTTStringLen         = 65535
)

// StateSnapshot reports the current MQTT client status and connection metadata.
type StateSnapshot struct {
	Connected bool      `json:"connected"`
	Broker    string    `json:"broker,omitempty"`
	ClientID  string    `json:"clientId,omitempty"`
	LastError string    `json:"lastError,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
}

// ClientConfig configures the pure-Go LAN-only MQTT v3.1.1 client.
type ClientConfig struct {
	Broker       string
	ClientID     string
	Username     string
	Password     string
	KeepAliveSec uint16
	OpTimeout    time.Duration
	TLSConfig    *tls.Config
	OnMessage    func(topic string, payload []byte)
}

// Client is a pure-Go TCP MQTT v3.1.1 client restricted to LAN/Tailscale/loopback brokers.
type Client struct {
	cfg       ClientConfig
	keepAlive time.Duration
	opTimeout time.Duration
	lookupFn  func(string) ([]net.IP, error)

	connectMu  sync.Mutex
	mu         sync.Mutex
	conn       net.Conn
	connCtx    context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	writeMu    sync.Mutex
	nextPktID  atomic.Uint32
	pubackWait map[uint16]chan error
	subackWait map[uint16]chan byte
	state      StateSnapshot
}

// NewClient creates a new LAN-only MQTT v3.1.1 client.
func NewClient(cfg ClientConfig) *Client {
	ka := cfg.KeepAliveSec
	if ka == 0 {
		ka = defaultKeepAliveSec
	}
	cfg.KeepAliveSec = ka
	if strings.TrimSpace(cfg.ClientID) == "" {
		cfg.ClientID = "cyberdeck"
	}
	opTO := cfg.OpTimeout
	if opTO <= 0 {
		opTO = defaultOpTimeout
	}
	return &Client{
		cfg:        cfg,
		keepAlive:  time.Duration(ka) * time.Second,
		opTimeout:  opTO,
		lookupFn:   net.LookupIP,
		pubackWait: make(map[uint16]chan error),
		subackWait: make(map[uint16]chan byte),
		state: StateSnapshot{
			Broker:   cfg.Broker,
			ClientID: cfg.ClientID,
		},
	}
}

// ValidateAndResolveLANBroker parses host:port or tcp://host:port, validates LAN-only policy,
// resolves host IPs, rejects if ANY resolved IP is non-LAN (public, link-local, multicast, unspecified),
// and returns the pinned IP and port string for direct-IP dialing (DNS-rebinding safe).
func ValidateAndResolveLANBroker(broker string) (net.IP, string, error) {
	return validateAndResolveLANBrokerWithLookup(broker, net.LookupIP)
}

func validateAndResolveLANBrokerWithLookup(broker string, lookupIP func(string) ([]net.IP, error)) (net.IP, string, error) {
	if err := domain.ValidateLANBroker(broker); err != nil {
		return nil, "", err
	}
	host, portStr, err := parseBrokerHostPort(broker)
	if err != nil {
		return nil, "", err
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if !domain.IsLANAddr(addr) {
			return nil, "", fmt.Errorf("mqtt broker ip %s rejected by LAN-only policy", addr.String())
		}
		return net.IP(addr.AsSlice()), portStr, nil
	}
	if lookupIP == nil {
		lookupIP = net.LookupIP
	}
	ips, err := lookupIP(host)
	if err != nil {
		return nil, "", fmt.Errorf("resolve mqtt broker %q: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, "", fmt.Errorf("resolve mqtt broker %q: no addresses returned", host)
	}
	var chosen net.IP
	for _, rawIP := range ips {
		addr, ok := netip.AddrFromSlice(rawIP)
		if !ok {
			return nil, "", fmt.Errorf("mqtt broker %q resolved invalid address", host)
		}
		addr = addr.Unmap()
		if !domain.IsLANAddr(addr) {
			return nil, "", fmt.Errorf("mqtt broker %q resolved non-LAN IP %s (blocked)", host, addr.String())
		}
		if chosen == nil || (chosen.To4() == nil && addr.Is4()) {
			chosen = net.IP(addr.AsSlice())
		}
	}
	return chosen, portStr, nil
}

func parseBrokerSchemeHostPort(broker string) (scheme, host, portStr string, err error) {
	raw := strings.TrimSpace(broker)
	scheme = "tcp"
	hostPort := raw
	if strings.Contains(raw, "://") {
		u, parseErr := url.Parse(raw)
		if parseErr != nil {
			return "", "", "", parseErr
		}
		scheme = strings.ToLower(u.Scheme)
		hostPort = u.Host
	}
	host, portStr, err = net.SplitHostPort(hostPort)
	if err != nil {
		return "", "", "", err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", "", "", fmt.Errorf("invalid mqtt port %q", portStr)
	}
	return scheme, host, portStr, nil
}

func parseBrokerHostPort(broker string) (string, string, error) {
	_, host, portStr, err := parseBrokerSchemeHostPort(broker)
	return host, portStr, err
}

// Connect validates and resolves the LAN broker immediately before dialing the validated IP directly,
// completes the MQTT v3.1.1 CONNECT/CONNACK handshake, and starts keepalive and read loops.
func (c *Client) Connect(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	c.connectMu.Lock()
	defer c.connectMu.Unlock()

	connectPkt, err := encodeConnectPacket(c.cfg.ClientID, c.cfg.Username, c.cfg.Password, c.cfg.KeepAliveSec)
	if err != nil {
		c.setError(err.Error())
		return err
	}
	ip, port, err := validateAndResolveLANBrokerWithLookup(c.cfg.Broker, c.lookupFn)
	if err != nil {
		c.setError(err.Error())
		return err
	}

	_ = c.Close()

	dialAddr := net.JoinHostPort(ip.String(), port)
	dialCtx, cancel := context.WithTimeout(ctx, c.opTimeout)
	defer cancel()

	conn, err := (&net.Dialer{Timeout: c.opTimeout}).DialContext(dialCtx, "tcp", dialAddr)
	if err != nil {
		c.setError(err.Error())
		return fmt.Errorf("mqtt dial %s: %w", dialAddr, err)
	}

	scheme, host, _, err := parseBrokerSchemeHostPort(c.cfg.Broker)
	if err != nil {
		_ = conn.Close()
		c.setError(err.Error())
		return err
	}
	if scheme == "mqtts" || scheme == "tls" {
		var tlsCfg *tls.Config
		if c.cfg.TLSConfig != nil {
			tlsCfg = c.cfg.TLSConfig.Clone()
		} else {
			tlsCfg = &tls.Config{}
		}
		if tlsCfg.MinVersion < tls.VersionTLS12 {
			tlsCfg.MinVersion = tls.VersionTLS12
		}
		if tlsCfg.ServerName == "" {
			tlsCfg.ServerName = host
		}
		tlsConn := tls.Client(conn, tlsCfg)
		if err := tlsConn.HandshakeContext(dialCtx); err != nil {
			_ = tlsConn.Close()
			c.setError(err.Error())
			return fmt.Errorf("mqtt tls handshake %s: %w", dialAddr, err)
		}
		conn = tlsConn
	}

	deadline := time.Now().Add(c.opTimeout)
	if d, ok := dialCtx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		_ = conn.Close()
		c.setError(err.Error())
		return fmt.Errorf("mqtt set handshake deadline: %w", err)
	}
	if _, err := conn.Write(connectPkt); err != nil {
		_ = conn.Close()
		c.setError(err.Error())
		return fmt.Errorf("mqtt write CONNECT: %w", err)
	}

	br := bufio.NewReader(conn)
	pktType, _, payload, err := readMQTTPacket(br)
	if err != nil {
		_ = conn.Close()
		c.setError(err.Error())
		return fmt.Errorf("mqtt read CONNACK: %w", err)
	}
	if pktType != pktConnack || len(payload) < 2 {
		_ = conn.Close()
		err := fmt.Errorf("mqtt expected CONNACK, got packet type %d", pktType)
		c.setError(err.Error())
		return err
	}
	if payload[1] != 0 {
		_ = conn.Close()
		err := fmt.Errorf("mqtt CONNACK refused with code %d", payload[1])
		c.setError(err.Error())
		return err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		c.setError(err.Error())
		return fmt.Errorf("mqtt clear handshake deadline: %w", err)
	}

	connCtx, connCancel := context.WithCancel(context.Background())

	c.mu.Lock()
	c.conn = conn
	c.connCtx = connCtx
	c.cancel = connCancel
	c.state.Connected = true
	c.state.Broker = c.cfg.Broker
	c.state.ClientID = c.cfg.ClientID
	c.state.LastError = ""
	c.state.UpdatedAt = time.Now().UTC()
	c.wg.Add(2)
	c.mu.Unlock()

	go c.readLoop(conn, br, connCtx)
	go c.pingLoop(conn, connCtx)
	return nil
}

// State returns a thread-safe snapshot of the MQTT client state.
func (c *Client) State() StateSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// Publish sends an MQTT PUBLISH packet with QoS 0 or 1.
func (c *Client) Publish(ctx context.Context, topic string, payload []byte, qos int, retain bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(topic) == "" {
		return errors.New("mqtt topic is required")
	}
	if len(topic) > maxMQTTStringLen {
		return fmt.Errorf("mqtt topic length %d exceeds max %d", len(topic), maxMQTTStringLen)
	}
	if qos != 0 && qos != 1 {
		return fmt.Errorf("mqtt qos %d must be 0 or 1", qos)
	}

	var pktID uint16
	var waitCh chan error
	if qos == 1 {
		pktID = c.allocPacketID()
		waitCh = make(chan error, 1)
	}

	c.mu.Lock()
	conn := c.conn
	if conn == nil {
		c.mu.Unlock()
		return errors.New("mqtt not connected")
	}
	if qos == 1 {
		c.pubackWait[pktID] = waitCh
	}
	c.mu.Unlock()

	if qos == 1 {
		defer func() {
			c.mu.Lock()
			delete(c.pubackWait, pktID)
			c.mu.Unlock()
		}()
	}

	raw, err := encodePublishPacketChecked(topic, payload, byte(qos), retain, pktID)
	if err != nil {
		return err
	}
	if err := c.writePacket(ctx, conn, raw); err != nil {
		return err
	}
	if qos == 0 {
		return nil
	}

	timer := time.NewTimer(c.opTimeout)
	defer timer.Stop()
	select {
	case err := <-waitCh:
		return err
	case <-timer.C:
		return errors.New("mqtt PUBACK timeout")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Subscribe sends an MQTT SUBSCRIBE packet for a single topic filter at QoS 0 or 1 and awaits SUBACK.
func (c *Client) Subscribe(ctx context.Context, topic string, qos int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(topic) == "" {
		return errors.New("mqtt subscribe topic is required")
	}
	if len(topic) > maxMQTTStringLen {
		return fmt.Errorf("mqtt subscribe topic length %d exceeds max %d", len(topic), maxMQTTStringLen)
	}
	if qos != 0 && qos != 1 {
		return fmt.Errorf("mqtt subscribe qos %d must be 0 or 1", qos)
	}

	pktID := c.allocPacketID()
	waitCh := make(chan byte, 1)

	c.mu.Lock()
	conn := c.conn
	if conn == nil {
		c.mu.Unlock()
		return errors.New("mqtt not connected")
	}
	c.subackWait[pktID] = waitCh
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.subackWait, pktID)
		c.mu.Unlock()
	}()

	raw, err := encodeSubscribePacket(pktID, topic, byte(qos))
	if err != nil {
		return err
	}
	if err := c.writePacket(ctx, conn, raw); err != nil {
		return err
	}

	timer := time.NewTimer(c.opTimeout)
	defer timer.Stop()
	select {
	case code, ok := <-waitCh:
		if !ok {
			return errors.New("mqtt disconnected while awaiting SUBACK")
		}
		if code == 0x80 {
			return fmt.Errorf("mqtt subscription to %q rejected by broker", topic)
		}
		return nil
	case <-timer.C:
		return errors.New("mqtt SUBACK timeout")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close sends DISCONNECT best-effort, closes the TCP socket, and waits for loops to exit.
func (c *Client) Close() error {
	c.mu.Lock()
	conn := c.conn
	cancel := c.cancel
	c.conn = nil
	c.cancel = nil
	c.connCtx = nil
	c.state.Connected = false
	c.failAllWaitersLocked(errors.New("mqtt client closed"))
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	var err error
	if conn != nil {
		c.writeMu.Lock()
		_ = conn.SetWriteDeadline(time.Now().Add(250 * time.Millisecond))
		_, _ = conn.Write([]byte{pktDisconnect << 4, 0})
		c.writeMu.Unlock()
		err = conn.Close()
	}
	c.wg.Wait()
	return err
}

func (c *Client) writePacket(ctx context.Context, conn net.Conn, data []byte) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	deadline := time.Now().Add(c.opTimeout)
	if ctx != nil {
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
	}
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	_, err := conn.Write(data)
	if clrErr := conn.SetWriteDeadline(time.Time{}); err == nil && clrErr != nil {
		return clrErr
	}
	return err
}

func (c *Client) readLoop(conn net.Conn, br *bufio.Reader, connCtx context.Context) {
	defer c.wg.Done()
	readTimeout := c.keepAlive + (c.keepAlive / 2)
	if readTimeout < 3*time.Second {
		readTimeout = 3 * time.Second
	}

	for {
		if connCtx.Err() != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(readTimeout))
		pktType, flags, payload, err := readMQTTPacket(br)
		if err != nil {
			c.handleDisconnect(conn, err)
			return
		}

		switch pktType {
		case pktPublish:
			topic, body, pktID, qos, err := decodePublishPayload(flags, payload)
			if err != nil {
				continue
			}
			if qos == 1 && pktID != 0 {
				if err := c.writePacket(connCtx, conn, encodePubackPacket(pktID)); err != nil {
					c.handleDisconnect(conn, err)
					return
				}
			}
			c.mu.Lock()
			cb := c.cfg.OnMessage
			c.mu.Unlock()
			if cb != nil {
				cp := make([]byte, len(body))
				copy(cp, body)
				cb(topic, cp)
			}
		case pktPuback:
			if len(payload) >= 2 {
				pktID := binary.BigEndian.Uint16(payload[:2])
				c.mu.Lock()
				ch, ok := c.pubackWait[pktID]
				if ok {
					delete(c.pubackWait, pktID)
				}
				c.mu.Unlock()
				if ok {
					ch <- nil
				}
			}
		case pktSuback:
			if len(payload) >= 3 {
				pktID := binary.BigEndian.Uint16(payload[:2])
				code := payload[2]
				c.mu.Lock()
				ch, ok := c.subackWait[pktID]
				if ok {
					delete(c.subackWait, pktID)
				}
				c.mu.Unlock()
				if ok {
					ch <- code
				}
			}
		case pktPingresp:
			// Keepalive acknowledged.
		}
	}
}

func (c *Client) pingLoop(conn net.Conn, connCtx context.Context) {
	defer c.wg.Done()
	interval := c.keepAlive / 2
	if interval < 200*time.Millisecond {
		interval = 200 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-connCtx.Done():
			return
		case <-ticker.C:
			if err := c.writePacket(connCtx, conn, []byte{pktPingreq << 4, 0}); err != nil {
				c.handleDisconnect(conn, err)
				return
			}
		}
	}
}

func (c *Client) handleDisconnect(conn net.Conn, err error) {
	c.mu.Lock()
	if c.conn != conn {
		c.mu.Unlock()
		return
	}
	cancel := c.cancel
	c.conn = nil
	c.cancel = nil
	c.connCtx = nil
	c.state.Connected = false
	if err != nil && !errors.Is(err, context.Canceled) {
		c.state.LastError = err.Error()
	}
	c.state.UpdatedAt = time.Now().UTC()
	c.failAllWaitersLocked(err)
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	_ = conn.Close()
}

func (c *Client) failAllWaitersLocked(err error) {
	if err == nil {
		err = errors.New("mqtt disconnected")
	}
	for id, ch := range c.pubackWait {
		ch <- err
		delete(c.pubackWait, id)
	}
	for id, ch := range c.subackWait {
		close(ch)
		delete(c.subackWait, id)
	}
}

func (c *Client) setError(msg string) {
	c.mu.Lock()
	c.state.LastError = msg
	c.state.UpdatedAt = time.Now().UTC()
	c.mu.Unlock()
}

func (c *Client) allocPacketID() uint16 {
	for {
		v := uint16(c.nextPktID.Add(1))
		if v != 0 {
			return v
		}
	}
}

// --- Pure-Go MQTT v3.1.1 wire codec ---

func encodeConnectPacket(clientID, username, password string, keepAliveSec uint16) ([]byte, error) {
	var vh bytes.Buffer
	if err := writeMQTTString(&vh, "MQTT"); err != nil {
		return nil, err
	}
	vh.WriteByte(0x04) // Protocol Level 4 (3.1.1)

	var flags byte = 0x02 // Clean Session
	if username != "" || password != "" {
		flags |= 0x80
	}
	if password != "" {
		flags |= 0x40
	}
	vh.WriteByte(flags)
	_ = binary.Write(&vh, binary.BigEndian, keepAliveSec)

	var payload bytes.Buffer
	if err := writeMQTTString(&payload, clientID); err != nil {
		return nil, fmt.Errorf("mqtt clientId: %w", err)
	}
	if flags&0x80 != 0 {
		if err := writeMQTTString(&payload, username); err != nil {
			return nil, fmt.Errorf("mqtt username: %w", err)
		}
	}
	if flags&0x40 != 0 {
		if err := writeMQTTString(&payload, password); err != nil {
			return nil, fmt.Errorf("mqtt password: %w", err)
		}
	}

	return wrapMQTTPacket(pktConnect<<4, vh.Bytes(), payload.Bytes())
}

func encodePublishPacketChecked(topic string, body []byte, qos byte, retain bool, pktID uint16) ([]byte, error) {
	header := pktPublish << 4
	header |= (qos & 0x03) << 1
	if retain {
		header |= 0x01
	}
	var vh bytes.Buffer
	if err := writeMQTTString(&vh, topic); err != nil {
		return nil, fmt.Errorf("mqtt topic: %w", err)
	}
	if qos > 0 {
		_ = binary.Write(&vh, binary.BigEndian, pktID)
	}
	return wrapMQTTPacket(header, vh.Bytes(), body)
}

func encodePublishPacket(topic string, body []byte, qos byte, retain bool, pktID uint16) []byte {
	pkt, _ := encodePublishPacketChecked(topic, body, qos, retain, pktID)
	return pkt
}

func encodePubackPacket(pktID uint16) []byte {
	return []byte{pktPuback << 4, 2, byte(pktID >> 8), byte(pktID)}
}

func encodeSubscribePacket(pktID uint16, topic string, qos byte) ([]byte, error) {
	var vh [2]byte
	binary.BigEndian.PutUint16(vh[:], pktID)
	var payload bytes.Buffer
	if err := writeMQTTString(&payload, topic); err != nil {
		return nil, fmt.Errorf("mqtt subscribe topic: %w", err)
	}
	payload.WriteByte(qos & 0x03)
	return wrapMQTTPacket((pktSubscribe<<4)|0x02, vh[:], payload.Bytes())
}

func wrapMQTTPacket(fixedHeader byte, varHeader, payload []byte) ([]byte, error) {
	remLen := len(varHeader) + len(payload)
	if remLen < 0 || remLen > maxMQTTProtocolRemaining {
		return nil, fmt.Errorf("mqtt remaining length %d exceeds protocol max %d", remLen, maxMQTTProtocolRemaining)
	}
	var out bytes.Buffer
	out.Grow(1 + 4 + remLen)
	out.WriteByte(fixedHeader)
	writeRemainingLength(&out, remLen)
	out.Write(varHeader)
	out.Write(payload)
	return out.Bytes(), nil
}

func writeMQTTString(buf *bytes.Buffer, s string) error {
	if len(s) > maxMQTTStringLen {
		return fmt.Errorf("mqtt string length %d exceeds max %d", len(s), maxMQTTStringLen)
	}
	_ = binary.Write(buf, binary.BigEndian, uint16(len(s)))
	buf.WriteString(s)
	return nil
}

func writeRemainingLength(buf *bytes.Buffer, length int) {
	for {
		encodedByte := byte(length % 128)
		length /= 128
		if length > 0 {
			encodedByte |= 128
		}
		buf.WriteByte(encodedByte)
		if length == 0 {
			break
		}
	}
}

func readMQTTPacket(r *bufio.Reader) (pktType byte, flags byte, payload []byte, err error) {
	first, err := r.ReadByte()
	if err != nil {
		return 0, 0, nil, err
	}
	pktType = first >> 4
	flags = first & 0x0F

	remLen, err := readRemainingLength(r)
	if err != nil {
		return 0, 0, nil, err
	}
	if remLen < 0 || remLen > maxMQTTRemainingSize {
		return 0, 0, nil, fmt.Errorf("mqtt packet size %d exceeds limit", remLen)
	}
	if remLen == 0 {
		return pktType, flags, nil, nil
	}
	payload = make([]byte, remLen)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, 0, nil, err
	}
	return pktType, flags, payload, nil
}

func readRemainingLength(r *bufio.Reader) (int, error) {
	multiplier := 1
	value := 0
	for i := 0; i < 4; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		value += int(b&127) * multiplier
		if b&128 == 0 {
			return value, nil
		}
		multiplier *= 128
	}
	return 0, errors.New("malformed mqtt remaining length")
}

func decodePublishPayload(flags byte, payload []byte) (topic string, body []byte, pktID uint16, qos byte, err error) {
	if len(payload) < 2 {
		return "", nil, 0, 0, errors.New("truncated mqtt publish")
	}
	tLen := int(binary.BigEndian.Uint16(payload[:2]))
	offset := 2 + tLen
	if offset > len(payload) {
		return "", nil, 0, 0, errors.New("truncated mqtt publish topic")
	}
	topic = string(payload[2:offset])
	qos = (flags >> 1) & 0x03
	if qos > 0 {
		if offset+2 > len(payload) {
			return "", nil, 0, 0, errors.New("truncated mqtt publish packet id")
		}
		pktID = binary.BigEndian.Uint16(payload[offset : offset+2])
		offset += 2
	}
	return topic, payload[offset:], pktID, qos, nil
}
