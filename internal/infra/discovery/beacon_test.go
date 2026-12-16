package discovery

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"
)

func TestBeaconPayloadJSON(t *testing.T) {
	payload, err := encodeBeacon(BeaconConfig{
		HostID:      "cd_9f81a4b2",
		PublicPort:  8443,
		Fingerprint: "abc123",
	}, time.Unix(1700000000, 0))
	if err != nil {
		t.Fatalf("encodeBeacon returned error: %v", err)
	}

	want := `{"service":"cyberdeck","v":1,"host_id":"cd_9f81a4b2","port":8443,"fingerprint":"abc123","timestamp":1700000000}`
	if string(payload) != want {
		t.Fatalf("payload mismatch: got %s, want %s", payload, want)
	}
}

func TestStartBeaconRejectsOversizedPayload(t *testing.T) {
	_, err := StartBeacon(context.Background(), BeaconConfig{
		BroadcastAddr: "127.0.0.1:9999",
		HostID:        "cd_test",
		PublicPort:    8443,
		Fingerprint:   strings.Repeat("f", 600),
	})
	if err == nil {
		t.Fatal("StartBeacon expected error for oversized payload, got nil")
	}
	if !strings.Contains(err.Error(), "payload") {
		t.Fatalf("expected payload size error, got %v", err)
	}
}

func TestStartBeaconRejectsInvalidAddress(t *testing.T) {
	_, err := StartBeacon(context.Background(), BeaconConfig{
		BroadcastAddr: "256.0.0.1:9999",
		HostID:        "cd_test",
		PublicPort:    8443,
	})
	if err == nil {
		t.Fatal("StartBeacon expected error for invalid broadcast address, got nil")
	}
}

func TestStartBeaconRejectsMissingHostID(t *testing.T) {
	_, err := StartBeacon(context.Background(), BeaconConfig{
		BroadcastAddr: "127.0.0.1:9999",
		PublicPort:    8443,
	})
	if err == nil {
		t.Fatal("StartBeacon expected error for missing host id, got nil")
	}
}

func TestBeaconLoopbackExchange(t *testing.T) {
	receiver, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP returned error: %v", err)
	}
	defer receiver.Close()

	advertiser, err := StartBeacon(context.Background(), BeaconConfig{
		BroadcastAddr: receiver.LocalAddr().String(),
		Interval:      50 * time.Millisecond,
		HostID:        "cd_9f81a4b2",
		PublicPort:    8443,
		Fingerprint:   "abc123",
	})
	if err != nil {
		t.Fatalf("StartBeacon returned error: %v", err)
	}

	if err := receiver.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline returned error: %v", err)
	}
	buf := make([]byte, 1024)
	n, _, err := receiver.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("ReadFromUDP returned error: %v", err)
	}

	var got beaconPayload
	if err := json.Unmarshal(buf[:n], &got); err != nil {
		t.Fatalf("Unmarshal returned error: %v", err)
	}
	if got.Service != beaconService {
		t.Errorf("service mismatch: got %q, want %q", got.Service, beaconService)
	}
	if got.Version != beaconVersion {
		t.Errorf("version mismatch: got %d, want %d", got.Version, beaconVersion)
	}
	if got.HostID != "cd_9f81a4b2" {
		t.Errorf("host id mismatch: got %q, want %q", got.HostID, "cd_9f81a4b2")
	}
	if got.Port != 8443 {
		t.Errorf("port mismatch: got %d, want %d", got.Port, 8443)
	}
	if got.Fingerprint != "abc123" {
		t.Errorf("fingerprint mismatch: got %q, want %q", got.Fingerprint, "abc123")
	}
	if got.Timestamp <= 0 {
		t.Errorf("timestamp mismatch: got %d", got.Timestamp)
	}

	if err := advertiser.Stop(); err != nil {
		t.Fatalf("Stop returned error: %v", err)
	}
	if err := advertiser.Stop(); err != nil {
		t.Fatalf("second Stop returned error: %v", err)
	}
}

func TestBeaconStopReleasesSocket(t *testing.T) {
	advertiser, err := StartBeacon(context.Background(), BeaconConfig{
		BroadcastAddr: "127.0.0.1:9",
		HostID:        "cd_test",
		PublicPort:    8443,
	})
	if err != nil {
		t.Fatalf("StartBeacon returned error: %v", err)
	}
	if advertiser.cfg.Interval != DefaultBeaconInterval {
		t.Fatalf("interval mismatch: got %s, want %s", advertiser.cfg.Interval, DefaultBeaconInterval)
	}
	if err := advertiser.Stop(); err != nil {
		t.Fatalf("Stop returned error: %v", err)
	}
	if err := advertiser.Err(); err != nil {
		t.Fatalf("Err returned error: %v", err)
	}
}
