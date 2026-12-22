package network

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"
)

func TestParseMACAndMagicPacket(t *testing.T) {
	t.Parallel()

	macColon, err := ParseMAC("AA:BB:CC:DD:EE:FF")
	if err != nil {
		t.Fatalf("ParseMAC colon failed: %v", err)
	}
	macDash, err := ParseMAC("aa-bb-cc-dd-ee-ff")
	if err != nil {
		t.Fatalf("ParseMAC dash failed: %v", err)
	}
	if macColon != macDash {
		t.Fatalf("colon %v != dash %v", macColon, macDash)
	}
	wantMAC := [6]byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF}
	if macColon != wantMAC {
		t.Fatalf("parsed MAC = %x, want %x", macColon, wantMAC)
	}

	for _, bad := range []string{"", "AA:BB:CC:DD:EE", "AA:BB-CC:DD:EE:FF", "GG:BB:CC:DD:EE:FF", "AABBCCDDEEFF"} {
		if _, err := ParseMAC(bad); err == nil {
			t.Errorf("expected ParseMAC(%q) to fail", bad)
		}
	}

	pkt := BuildMagicPacket(wantMAC)
	if len(pkt) != 102 {
		t.Fatalf("packet length = %d, want 102", len(pkt))
	}
	for i := 0; i < 6; i++ {
		if pkt[i] != 0xFF {
			t.Fatalf("pkt[%d] = %#x, want 0xFF", i, pkt[i])
		}
	}
	for i := 0; i < 16; i++ {
		chunk := pkt[6+i*6 : 6+(i+1)*6]
		if !bytes.Equal(chunk, wantMAC[:]) {
			t.Fatalf("repetition %d = %x, want %x", i, chunk, wantMAC)
		}
	}
}

func TestSendMagicPacketLoopbackAndPublicRejection(t *testing.T) {
	t.Parallel()

	for _, badIP := range []string{"8.8.8.8", "1.1.1.1", "169.254.1.1", "0.0.0.0", "224.0.0.1", "::1"} {
		if err := SendMagicPacket(context.Background(), "00:11:22:33:44:55", badIP, 9); err == nil {
			t.Errorf("expected SendMagicPacket to reject IP %q", badIP)
		}
	}

	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}
	defer func() { _ = pc.Close() }()

	addr := pc.LocalAddr().(*net.UDPAddr)
	if err := SendMagicPacket(context.Background(), "00:11:22:33:44:55", "127.0.0.1", addr.Port); err != nil {
		t.Fatalf("SendMagicPacket loopback failed: %v", err)
	}

	_ = pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 256)
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if n != 102 {
		t.Fatalf("received %d bytes, want 102", n)
	}
	want := BuildMagicPacket([6]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55})
	if !bytes.Equal(buf[:n], want[:]) {
		t.Fatalf("received magic packet mismatch")
	}
}
