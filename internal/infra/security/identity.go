package security

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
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

// hostKeyFileName is the file name of the persisted Ed25519 host identity key.
const hostKeyFileName = "host.key"

// tlsKeyFileName is the file name of the persisted ECDSA P-256 TLS server key.
// Browsers do not advertise Ed25519 in TLS signature_algorithms, so TLS uses
// ECDSA P-256 while TOFU host identity remains Ed25519.
const tlsKeyFileName = "tls.key"

// tlsCertFileName is the file name of the persisted DER-encoded self-signed TLS
// certificate so browsers keep their accepted exception across daemon restarts.
const tlsCertFileName = "tls.crt"

// Identity is the persistent host identity: the Ed25519 private key (for TOFU
// fingerprint and HostID), plus a browser-compatible ECDSA P-256 self-signed
// TLS certificate for the public HTTPS listener.
type Identity struct {
	priv        ed25519.PrivateKey
	cert        tls.Certificate
	fingerprint string
	hostID      string
}

// LoadOrCreateIdentity loads the Ed25519 host key from dir/host.key and the
// ECDSA P-256 TLS key/cert from dir/tls.key and dir/tls.crt (creating any when
// missing or expired), and derives the fingerprint and host ID.
func LoadOrCreateIdentity(dir string) (*Identity, error) {
	priv, err := loadOrCreateEd25519Key(filepath.Join(dir, hostKeyFileName))
	if err != nil {
		return nil, err
	}
	tlsPriv, err := loadOrCreateECDSAKey(filepath.Join(dir, tlsKeyFileName))
	if err != nil {
		return nil, err
	}

	pub := priv.Public().(ed25519.PublicKey)
	sum := sha256.Sum256(pub)
	hostID := "cd_" + hex.EncodeToString(sum[:4])

	certPath := filepath.Join(dir, tlsCertFileName)
	der, err := loadOrCreateTLSCert(certPath, tlsPriv, hostID)
	if err != nil {
		return nil, err
	}

	return &Identity{
		priv:        priv,
		cert:        tls.Certificate{Certificate: [][]byte{der}, PrivateKey: tlsPriv},
		fingerprint: hex.EncodeToString(sum[:]),
		hostID:      hostID,
	}, nil
}

func loadOrCreateTLSCert(path string, tlsPriv *ecdsa.PrivateKey, hostID string) ([]byte, error) {
	if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
		if parsed, parseErr := x509.ParseCertificate(raw); parseErr == nil {
			now := time.Now()
			if pub, ok := parsed.PublicKey.(*ecdsa.PublicKey); ok &&
				pub.Equal(&tlsPriv.PublicKey) &&
				now.After(parsed.NotBefore) &&
				now.Before(parsed.NotAfter.Add(-24*time.Hour)) {
				return raw, nil
			}
		}
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("generate certificate serial: %w", err)
	}
	if serial.Sign() == 0 {
		serial = big.NewInt(1)
	}

	dnsNames, ipAddrs := collectLocalSANs()
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "cyberdeck-host",
			Organization: []string{"Cyberdeck"},
			SerialNumber: hostID,
		},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              dnsNames,
		IPAddresses:           ipAddrs,
		BasicConstraintsValid: true,
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &tlsPriv.PublicKey, tlsPriv)
	if err != nil {
		return nil, fmt.Errorf("create host certificate: %w", err)
	}
	if err := fsutil.WriteFileAtomic(path, der, 0o600); err != nil {
		return nil, fmt.Errorf("persist host certificate: %w", err)
	}
	return der, nil
}

func loadOrCreateEd25519Key(path string) (ed25519.PrivateKey, error) {
	if err := fsutil.EnsurePrivateFile(path); err != nil {
		return nil, fmt.Errorf("ensure host key file: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read host key: %w", err)
	}
	if len(data) > 0 {
		key, err := x509.ParsePKCS8PrivateKey(data)
		if err != nil {
			return nil, fmt.Errorf("parse host key: %w", err)
		}
		parsed, ok := key.(ed25519.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("host key is %T, want ed25519.PrivateKey", key)
		}
		return parsed, nil
	}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate host key: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("marshal host key: %w", err)
	}
	if err := fsutil.WriteFileAtomic(path, der, 0o600); err != nil {
		return nil, fmt.Errorf("persist host key: %w", err)
	}
	return priv, nil
}

func loadOrCreateECDSAKey(path string) (*ecdsa.PrivateKey, error) {
	if err := fsutil.EnsurePrivateFile(path); err != nil {
		return nil, fmt.Errorf("ensure tls key file: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read tls key: %w", err)
	}
	if len(data) > 0 {
		key, err := x509.ParsePKCS8PrivateKey(data)
		if err != nil {
			return nil, fmt.Errorf("parse tls key: %w", err)
		}
		parsed, ok := key.(*ecdsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("tls key is %T, want *ecdsa.PrivateKey", key)
		}
		return parsed, nil
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate tls key: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("marshal tls key: %w", err)
	}
	if err := fsutil.WriteFileAtomic(path, der, 0o600); err != nil {
		return nil, fmt.Errorf("persist tls key: %w", err)
	}
	return priv, nil
}

func collectLocalSANs() ([]string, []net.IP) {
	dnsNames := []string{"localhost"}
	if host, err := os.Hostname(); err == nil && host != "" && host != "localhost" {
		dnsNames = append(dnsNames, host)
	}

	seen := map[string]bool{
		"127.0.0.1": true,
		"::1":       true,
	}
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}

	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil || ipNet.IP.IsUnspecified() {
				continue
			}
			ip := ipNet.IP
			if v4 := ip.To4(); v4 != nil {
				ip = v4
			}
			s := ip.String()
			if !seen[s] {
				seen[s] = true
				ips = append(ips, ip)
			}
		}
	}
	return dnsNames, ips
}

// TLSCertificate returns the self-signed ECDSA P-256 TLS certificate for the host.
func (id *Identity) TLSCertificate() tls.Certificate {
	return id.cert
}

// Fingerprint returns the hex-encoded SHA-256 of the host Ed25519 public key.
func (id *Identity) Fingerprint() string {
	return id.fingerprint
}

// HostID returns the short public host identifier derived from the Ed25519 key.
func (id *Identity) HostID() string {
	return id.hostID
}

// PublicKeyBase64 returns the raw-URL-base64 encoding of the host Ed25519 public key.
func (id *Identity) PublicKeyBase64() string {
	return base64.RawURLEncoding.EncodeToString(id.priv.Public().(ed25519.PublicKey))
}
