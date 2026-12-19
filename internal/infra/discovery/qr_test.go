package discovery

import (
	"bytes"
	"image/png"
	"strings"
	"testing"
)

func TestBuildPairingURI(t *testing.T) {
	got := BuildPairingURI(
		"https://192.168.1.50:8443",
		"cd_9f81a4b2",
		"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	)
	want := "cyberdeck://pair?endpoint=https%3A%2F%2F192.168.1.50%3A8443&host_id=cd_9f81a4b2&fingerprint=e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got != want {
		t.Fatalf("URI mismatch: got %q, want %q", got, want)
	}
}

func TestGeneratePairingQR(t *testing.T) {
	data, err := GeneratePairingQR("https://192.168.1.50:8443", "cd_9f81a4b2", "abc123", 256)
	if err != nil {
		t.Fatalf("GeneratePairingQR returned error: %v", err)
	}

	header := []byte("\x89PNG\r\n\x1a\n")
	if len(data) < len(header) || !bytes.Equal(data[:len(header)], header) {
		t.Fatalf("expected PNG header, got %x", data[:min(len(data), len(header))])
	}

	image, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode returned error: %v", err)
	}
	bounds := image.Bounds()
	if bounds.Dx() < 256 || bounds.Dy() < 256 {
		t.Fatalf("unexpected image size %dx%d", bounds.Dx(), bounds.Dy())
	}
}

func TestGeneratePairingQRRejectsInvalidSize(t *testing.T) {
	if _, err := GeneratePairingQR("https://192.168.1.50:8443", "cd_9f81a4b2", "abc123", 0); err == nil {
		t.Fatal("GeneratePairingQR expected error for zero size, got nil")
	}
}

func TestGeneratePairingQRASCII(t *testing.T) {
	ascii, err := GeneratePairingQRASCII("https://192.168.1.50:8443", "cd_9f81a4b2", "abc123")
	if err != nil {
		t.Fatalf("GeneratePairingQRASCII returned error: %v", err)
	}

	lines := strings.Split(strings.TrimRight(ascii, "\n"), "\n")
	if len(lines) < 16 {
		t.Fatalf("expected a multi-line QR code, got %d lines", len(lines))
	}
	if !strings.ContainsAny(ascii, "█▀▄") {
		t.Fatal("expected block characters in the ASCII QR code")
	}
}
