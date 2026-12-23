package mqtt

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"
)

func TestValidateAndResolveLANBroker(t *testing.T) {
	t.Parallel()

	// Valid loopback & RFC1918 & Tailscale CGNAT & IPv6 ULA literals.
	valid := []string{
		"127.0.0.1:1883",
		"tcp://192.168.1.50:1883",
		"mqtts://127.0.0.1:8883",
		"tls://192.168.1.50:8883",
		"10.0.0.12:1883",
		"172.16.4.10:1883",
		"100.100.10.2:1883",
		"[fc00::1]:1883",
		"[::1]:1883",
	}
	for _, b := range valid {
		if _, _, err := ValidateAndResolveLANBroker(b); err != nil {
			t.Errorf("ValidateAndResolveLANBroker(%q) unexpectedly failed: %v", b, err)
		}
	}

	// Reject public, metadata, multicast, unspecified, and public domain names.
	rejected := []string{
		"8.8.8.8:1883",
		"1.1.1.1:1883",
		"169.254.169.254:1883",
		"0.0.0.0:1883",
		"224.0.0.1:1883",
		"[fe80::1]:1883",
		"broker.hivemq.com:1883",
		"ssl://192.168.1.10:8883",
		"tcp://user:pass@192.168.1.10:1883",
	}
	for _, b := range rejected {
		if _, _, err := ValidateAndResolveLANBroker(b); err == nil {
			t.Errorf("ValidateAndResolveLANBroker(%q) should have been rejected", b)
		}
	}

	// DNS rebinding defense: even if hostname looks local (e.g. home.lan), reject if ANY resolved IP is public/metadata.
	_, _, err := validateAndResolveLANBrokerWithLookup("home.lan:1883", func(host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("192.168.1.20"), net.ParseIP("8.8.8.8")}, nil
	})
	if err == nil {
		t.Fatal("expected mixed LAN + public DNS response to be rejected")
	}

	ip, port, err := validateAndResolveLANBrokerWithLookup("home.lan:1883", func(host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("192.168.1.20")}, nil
	})
	if err != nil || ip.String() != "192.168.1.20" || port != "1883" {
		t.Fatalf("resolved = (%v, %q, %v), want (192.168.1.20, 1883, nil)", ip, port, err)
	}
}

func TestMQTTClientConnectPublishSubscribeWithMockBroker(t *testing.T) {
	t.Parallel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	var (
		mu             sync.Mutex
		gotConnectUser string
		gotConnectPass string
		gotPubTopic    string
		gotPubPayload  string
	)
	done := make(chan struct{})

	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		br := bufio.NewReader(conn)

		// 1. Expect CONNECT
		pktType, _, payload, err := readMQTTPacket(br)
		if err != nil || pktType != pktConnect {
			return
		}
		// Parse CONNECT username/password to verify wire format.
		// Protocol name len (2) + "MQTT" (4) + level (1) + flags (1) + keepalive (2) = 10 bytes.
		if len(payload) > 12 {
			flags := payload[7]
			off := 10
			cidLen := int(binary.BigEndian.Uint16(payload[off : off+2]))
			off += 2 + cidLen
			if flags&0x80 != 0 && off+2 <= len(payload) {
				uLen := int(binary.BigEndian.Uint16(payload[off : off+2]))
				off += 2
				gotConnectUser = string(payload[off : off+uLen])
				off += uLen
			}
			if flags&0x40 != 0 && off+2 <= len(payload) {
				pLen := int(binary.BigEndian.Uint16(payload[off : off+2]))
				off += 2
				gotConnectPass = string(payload[off : off+pLen])
			}
		}
		_, _ = conn.Write([]byte{pktConnack << 4, 2, 0, 0})

		for {
			pt, fl, pl, err := readMQTTPacket(br)
			if err != nil {
				return
			}
			switch pt {
			case pktSubscribe:
				pktID := binary.BigEndian.Uint16(pl[:2])
				_, _ = conn.Write([]byte{pktSuback << 4, 3, byte(pktID >> 8), byte(pktID), 1})
				// Push a server-to-client PUBLISH message to verify inbound dispatch.
				_, _ = conn.Write(encodePublishPacket("cyberdeck/ack", []byte("ready"), 0, false, 0))
			case pktPublish:
				topic, body, pktID, qos, err := decodePublishPayload(fl, pl)
				if err == nil {
					mu.Lock()
					gotPubTopic = topic
					gotPubPayload = string(body)
					mu.Unlock()
					if qos == 1 {
						_, _ = conn.Write(encodePubackPacket(pktID))
					}
				}
			case pktPingreq:
				_, _ = conn.Write([]byte{pktPingresp << 4, 0})
			case pktDisconnect:
				return
			}
		}
	}()

	msgCh := make(chan string, 2)
	client := NewClient(ClientConfig{
		Broker:       ln.Addr().String(),
		ClientID:     "deck-test",
		Username:     "mqtt-user",
		Password:     "mqtt-secret",
		KeepAliveSec: 2,
		OpTimeout:    2 * time.Second,
		OnMessage: func(topic string, payload []byte) {
			msgCh <- topic + "=" + string(payload)
		},
	})
	defer func() { _ = client.Close() }()

	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if !client.State().Connected {
		t.Fatal("expected Connected=true")
	}

	if err := client.Subscribe(context.Background(), "cyberdeck/ack", 1); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	select {
	case msg := <-msgCh:
		if msg != "cyberdeck/ack=ready" {
			t.Fatalf("unexpected inbound message: %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for inbound PUBLISH")
	}

	if err := client.Publish(context.Background(), "desk/scene", []byte("focus"), 1, false); err != nil {
		t.Fatalf("Publish QoS 1: %v", err)
	}

	if err := client.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("mock broker goroutine did not exit")
	}

	mu.Lock()
	defer mu.Unlock()
	if gotConnectUser != "mqtt-user" || gotConnectPass != "mqtt-secret" {
		t.Fatalf("CONNECT creds = (%q, %q), want (mqtt-user, mqtt-secret)", gotConnectUser, gotConnectPass)
	}
	if gotPubTopic != "desk/scene" || gotPubPayload != "focus" {
		t.Fatalf("PUBLISH = (%q, %q), want (desk/scene, focus)", gotPubTopic, gotPubPayload)
	}
}

func TestMQTTClientConnectRejectsDNSRebindingBeforeDial(t *testing.T) {
	t.Parallel()

	client := NewClient(ClientConfig{Broker: "mosquitto.lan:1883"})
	client.lookupFn = func(host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("169.254.169.254")}, nil
	}
	err := client.Connect(context.Background())
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected immediate LAN-policy rejection, got %v", err)
	}
}

func TestMQTTClientConnectTLS(t *testing.T) {
	t.Parallel()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)

	srvTLS := &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MinVersion:   tls.VersionTLS12,
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", srvTLS)
	if err != nil {
		t.Fatalf("tls.Listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			func() {
				defer func() { _ = conn.Close() }()
				br := bufio.NewReader(conn)
				pktType, _, _, err := readMQTTPacket(br)
				if err != nil || pktType != pktConnect {
					return
				}
				_, _ = conn.Write([]byte{pktConnack << 4, 2, 0, 0})
				_, _, _, _ = readMQTTPacket(br)
			}()
		}
	}()

	// Default TLS client without trusting self-signed cert must fail closed.
	untrusted := NewClient(ClientConfig{Broker: "mqtts://" + ln.Addr().String(), OpTimeout: 2 * time.Second})
	if err := untrusted.Connect(context.Background()); err == nil {
		_ = untrusted.Close()
		t.Fatal("expected mqtts client to reject untrusted certificate by default")
	}

	// Trusted cert succeeds over mqtts://.
	trusted := NewClient(ClientConfig{
		Broker:    "mqtts://" + ln.Addr().String(),
		OpTimeout: 2 * time.Second,
		TLSConfig: &tls.Config{RootCAs: pool},
	})
	if err := trusted.Connect(context.Background()); err != nil {
		t.Fatalf("expected mqtts Connect with trusted RootCAs to succeed, got %v", err)
	}
	if !trusted.State().Connected {
		t.Fatal("expected connected=true over mqtts://")
	}
	_ = trusted.Close()
	_ = ln.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("mock tls broker goroutine did not exit")
	}
}
