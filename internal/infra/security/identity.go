package security

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	"cyberdeck/internal/infra/fsutil"
)

// hostKeyFileName is the file name of the persisted Ed25519 host key.
const hostKeyFileName = "host.key"

// Identity is the persistent Ed25519 host identity: the private key, the
// derived self-signed TLS certificate, and the public fingerprint/host ID.
type Identity struct {
	priv        ed25519.PrivateKey
	cert        tls.Certificate
	fingerprint string
	hostID      string
}

// LoadOrCreateIdentity loads the host key from dir/host.key, creating a new
// Ed25519 key pair when the file is empty, and derives the self-signed TLS
// certificate, fingerprint, and host ID.
func LoadOrCreateIdentity(dir string) (*Identity, error) {
	path := filepath.Join(dir, hostKeyFileName)
	if err := fsutil.EnsurePrivateFile(path); err != nil {
		return nil, fmt.Errorf("ensure host key file: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read host key: %w", err)
	}

	var priv ed25519.PrivateKey
	if len(data) > 0 {
		key, err := x509.ParsePKCS8PrivateKey(data)
		if err != nil {
			return nil, fmt.Errorf("parse host key: %w", err)
		}
		parsed, ok := key.(ed25519.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("host key is %T, want ed25519.PrivateKey", key)
		}
		priv = parsed
	} else {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("generate host key: %w", err)
		}
		priv = key
		der, err := x509.MarshalPKCS8PrivateKey(priv)
		if err != nil {
			return nil, fmt.Errorf("marshal host key: %w", err)
		}
		if err := fsutil.WriteFileAtomic(path, der, 0o600); err != nil {
			return nil, fmt.Errorf("persist host key: %w", err)
		}
	}

	pub := priv.Public().(ed25519.PublicKey)
	sum := sha256.Sum256(pub)

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("generate certificate serial: %w", err)
	}
	if serial.Sign() == 0 {
		serial = big.NewInt(1)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: "cyberdeck-host",
		},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		BasicConstraintsValid: true,
		SignatureAlgorithm:    x509.PureEd25519,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return nil, fmt.Errorf("create host certificate: %w", err)
	}

	return &Identity{
		priv:        priv,
		cert:        tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv},
		fingerprint: hex.EncodeToString(sum[:]),
		hostID:      "cd_" + hex.EncodeToString(sum[:4]),
	}, nil
}

// TLSCertificate returns the self-signed TLS certificate for the host.
func (id *Identity) TLSCertificate() tls.Certificate {
	return id.cert
}

// Fingerprint returns the hex-encoded SHA-256 of the host public key.
func (id *Identity) Fingerprint() string {
	return id.fingerprint
}

// HostID returns the short public host identifier derived from the key.
func (id *Identity) HostID() string {
	return id.hostID
}

// PublicKeyBase64 returns the raw-URL-base64 encoding of the host public key.
func (id *Identity) PublicKeyBase64() string {
	return base64.RawURLEncoding.EncodeToString(id.priv.Public().(ed25519.PublicKey))
}
