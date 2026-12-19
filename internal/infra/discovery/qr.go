package discovery

import (
	"fmt"
	"net/url"

	qrcode "github.com/skip2/go-qrcode"
)

// BuildPairingURI renders the pairing URI scanned by clients. The parameter
// order matches the pairing example in docs/PROTOCOL.md.
func BuildPairingURI(endpointURL, hostID, fingerprint string) string {
	return "cyberdeck://pair?endpoint=" + url.QueryEscape(endpointURL) +
		"&host_id=" + url.QueryEscape(hostID) +
		"&fingerprint=" + url.QueryEscape(fingerprint)
}

// GeneratePairingQR renders the pairing URI as a PNG image of the requested
// width and height in pixels.
func GeneratePairingQR(endpointURL, hostID, fingerprint string, size int) ([]byte, error) {
	if size <= 0 {
		return nil, fmt.Errorf("discovery: pairing QR size must be positive, got %d", size)
	}
	image, err := qrcode.Encode(BuildPairingURI(endpointURL, hostID, fingerprint), qrcode.Medium, size)
	if err != nil {
		return nil, fmt.Errorf("discovery: encode pairing QR: %w", err)
	}
	return image, nil
}

// GeneratePairingQRASCII renders the pairing URI as a multi-line ASCII QR
// code suitable for terminal output.
func GeneratePairingQRASCII(endpointURL, hostID, fingerprint string) (string, error) {
	code, err := qrcode.New(BuildPairingURI(endpointURL, hostID, fingerprint), qrcode.Medium)
	if err != nil {
		return "", fmt.Errorf("discovery: build pairing QR: %w", err)
	}
	return code.ToSmallString(false), nil
}
