package security

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
)

const (
	LaunchSecretHeader = "X-Cyberdeck-Launch-Secret"
	ArmTokenHeader     = "X-Cyberdeck-Arm-Token"
	LegacyCookieName   = "cyberdeck_session"
)

// Identity holds the persistent Ed25519 TOFU host identity and an ECDSA P-256 self-signed TLS certificate.
// TLS uses ECDSA P-256 because browsers and legacy WebViews do not advertise Ed25519 in TLS signature_algorithms.
type Identity struct {
	HostID     string
	PublicKey  ed25519.PublicKey
	PrivateKey ed25519.PrivateKey
	CertPEM    []byte
	KeyPEM     []byte
	CertFP     string // SHA-256 hex of leaf DER certificate
	TLSCert    tls.Certificate
}

// LoadOrCreateIdentity loads or generates persistent Ed25519 host keys (for TOFU HostID)
// and a separate ECDSA P-256 TLS key/cert whose SANs cover localhost and all extraIPs.
func LoadOrCreateIdentity(stateDir string, extraIPs []net.IP) (*Identity, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create state dir: %w", err)
	}
	edKeyPath := filepath.Join(stateDir, "host_ed25519.key")
	tlsKeyPath := filepath.Join(stateDir, "host_tls.key")
	certPath := filepath.Join(stateDir, "host_tls.pem")

	priv, pub, err := loadOrCreateEd25519Key(edKeyPath)
	if err != nil {
		return nil, err
	}
	hostSum := sha256.Sum256(pub)
	hostID := hex.EncodeToString(hostSum[:16])

	tlsPriv, tlsKeyPEM, err := loadOrCreateECDSAKey(tlsKeyPath)
	if err != nil {
		return nil, err
	}

	// Reuse existing ECDSA TLS cert only if valid, matches tlsPriv, is not near expiry,
	// and covers loopback + every requested extraIP. Fail closed on unreadable or corrupt certs.
	certPEM, certErr := os.ReadFile(certPath)
	if certErr == nil {
		block, _ := pem.Decode(certPEM)
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("corrupt tls certificate PEM in %s", certPath)
		}
		leaf, parseErr := x509.ParseCertificate(block.Bytes)
		if parseErr != nil {
			return nil, fmt.Errorf("parse tls certificate %s: %w", certPath, parseErr)
		}
		if time.Until(leaf.NotAfter) > 24*time.Hour &&
			certMatchesECDSAKey(leaf, tlsPriv) &&
			certCoversIPs(leaf, extraIPs) {
			if tlsCert, kpErr := tls.X509KeyPair(certPEM, tlsKeyPEM); kpErr == nil && len(tlsCert.Certificate) > 0 {
				fp := sha256.Sum256(tlsCert.Certificate[0])
				return &Identity{
					HostID:     hostID,
					PublicKey:  pub,
					PrivateKey: priv,
					CertPEM:    certPEM,
					KeyPEM:     tlsKeyPEM,
					CertFP:     hex.EncodeToString(fp[:]),
					TLSCert:    tlsCert,
				}, nil
			}
		}
	} else if !errors.Is(certErr, os.ErrNotExist) {
		return nil, fmt.Errorf("read tls certificate %s: %w", certPath, certErr)
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("generate cert serial: %w", err)
	}
	if serial.Sign() == 0 {
		serial = big.NewInt(1)
	}

	ips := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	for _, ip := range extraIPs {
		if ip == nil {
			continue
		}
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		if !ipSliceContains(ips, ip) {
			ips = append(ips, ip)
		}
	}

	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "cyberdeck-" + hostID[:8],
			Organization: []string{"Cyberdeck Local Host"},
		},
		NotBefore:             time.Now().Add(-5 * time.Minute),
		NotAfter:              time.Now().Add(824 * 24 * time.Hour), // <= 825 days for macOS/iOS Security.framework compliance
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
		DNSNames:              []string{"localhost", "cyberdeck.local"},
		IPAddresses:           ips,
	}
	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &tlsPriv.PublicKey, tlsPriv)
	if err != nil {
		return nil, fmt.Errorf("create self-signed cert: %w", err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	if err := fsutil.WriteFileAtomic(certPath, certPEM, 0o644); err != nil {
		return nil, fmt.Errorf("persist tls cert: %w", err)
	}
	tlsCert, err := tls.X509KeyPair(certPEM, tlsKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("load generated tls pair: %w", err)
	}
	fp := sha256.Sum256(derBytes)
	return &Identity{
		HostID:     hostID,
		PublicKey:  pub,
		PrivateKey: priv,
		CertPEM:    certPEM,
		KeyPEM:     tlsKeyPEM,
		CertFP:     hex.EncodeToString(fp[:]),
		TLSCert:    tlsCert,
	}, nil
}

func loadOrCreateEd25519Key(path string) (ed25519.PrivateKey, ed25519.PublicKey, error) {
	rawKey, err := os.ReadFile(path)
	if err == nil {
		block, _ := pem.Decode(rawKey)
		if block == nil {
			return nil, nil, fmt.Errorf("corrupt ed25519 key PEM in %s", path)
		}
		parsed, parseErr := x509.ParsePKCS8PrivateKey(block.Bytes)
		if parseErr != nil {
			return nil, nil, fmt.Errorf("parse ed25519 key %s: %w", path, parseErr)
		}
		edPriv, ok := parsed.(ed25519.PrivateKey)
		if !ok {
			return nil, nil, fmt.Errorf("unexpected key type %T in %s (want ed25519)", parsed, path)
		}
		return edPriv, edPriv.Public().(ed25519.PublicKey), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("read ed25519 key %s: %w", path, err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate ed25519 key: %w", err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal ed25519 key: %w", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
	if err := fsutil.WriteFileAtomic(path, pemBytes, 0o600); err != nil {
		return nil, nil, fmt.Errorf("persist ed25519 key: %w", err)
	}
	return priv, pub, nil
}

func loadOrCreateECDSAKey(path string) (*ecdsa.PrivateKey, []byte, error) {
	rawKey, err := os.ReadFile(path)
	if err == nil {
		block, _ := pem.Decode(rawKey)
		if block == nil {
			return nil, nil, fmt.Errorf("corrupt ecdsa tls key PEM in %s", path)
		}
		parsed, parseErr := x509.ParsePKCS8PrivateKey(block.Bytes)
		if parseErr != nil {
			return nil, nil, fmt.Errorf("parse ecdsa tls key %s: %w", path, parseErr)
		}
		ecPriv, ok := parsed.(*ecdsa.PrivateKey)
		if !ok {
			return nil, nil, fmt.Errorf("unexpected key type %T in %s (want ecdsa)", parsed, path)
		}
		return ecPriv, rawKey, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("read ecdsa tls key %s: %w", path, err)
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate ecdsa tls key: %w", err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal ecdsa tls key: %w", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
	if err := fsutil.WriteFileAtomic(path, pemBytes, 0o600); err != nil {
		return nil, nil, fmt.Errorf("persist ecdsa tls key: %w", err)
	}
	return priv, pemBytes, nil
}

func certMatchesECDSAKey(leaf *x509.Certificate, priv *ecdsa.PrivateKey) bool {
	pub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	return ok && pub.Equal(&priv.PublicKey)
}

func certCoversIPs(leaf *x509.Certificate, extraIPs []net.IP) bool {
	if !ipSliceContains(leaf.IPAddresses, net.IPv4(127, 0, 0, 1)) ||
		!ipSliceContains(leaf.IPAddresses, net.IPv6loopback) {
		return false
	}
	for _, ip := range extraIPs {
		if ip == nil {
			continue
		}
		if !ipSliceContains(leaf.IPAddresses, ip) {
			return false
		}
	}
	return true
}

func ipSliceContains(ips []net.IP, target net.IP) bool {
	for _, candidate := range ips {
		if candidate != nil && candidate.Equal(target) {
			return true
		}
	}
	return false
}

// LaunchSecret holds the per-launch 32-byte secret enforcing Loopback Admin isolation.
type LaunchSecret struct {
	Raw  []byte
	Hex  string
	Path string
}

// GenerateLaunchSecret creates a cryptographically random 32-byte per-launch secret
// and writes it atomically to <stateDir>/launch.secret with mode 0600.
func GenerateLaunchSecret(stateDir string) (*LaunchSecret, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create state dir: %w", err)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("generate launch secret: %w", err)
	}
	secretHex := hex.EncodeToString(raw)
	path := filepath.Join(stateDir, "launch.secret")
	if err := fsutil.WriteFileAtomic(path, []byte(secretHex+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("write launch secret: %w", err)
	}
	return &LaunchSecret{Raw: raw, Hex: secretHex, Path: path}, nil
}

// Verify checks candidate against the per-launch secret in constant time.
func (s *LaunchSecret) Verify(candidate string) bool {
	if s == nil || candidate == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(candidate)), []byte(s.Hex)) == 1
}

// Middleware enforces X-Cyberdeck-Launch-Secret on every Loopback Admin HTTP request.
func (s *LaunchSecret) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cand := r.Header.Get(LaunchSecretHeader)
		if !s.Verify(cand) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid or missing launch secret","code":"UNAUTHORIZED"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// HashToken returns the SHA-256 hex digest of an opaque device credential.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// RandomHex generates n random bytes encoded as lowercase hex.
func RandomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// LegacyTokenPayload is signed with HMAC-SHA256 for explicit opt-in legacy HTTP mode.
type LegacyTokenPayload struct {
	DeviceID string         `json:"did"`
	Scopes   []domain.Scope `json:"scp"`
	IssuedAt int64          `json:"iat"`
	Exp      int64          `json:"exp"`
}

// HMACSigner signs and verifies legacy session tokens in constant time.
type HMACSigner struct {
	key []byte
}

// NewHMACSigner builds a signer keyed from host secret material.
func NewHMACSigner(key []byte) (*HMACSigner, error) {
	if len(key) < 16 {
		return nil, errors.New("hmac key must be at least 16 bytes")
	}
	cp := make([]byte, len(key))
	copy(cp, key)
	return &HMACSigner{key: cp}, nil
}

// Sign encodes and HMAC-signs a LegacyTokenPayload.
func (h *HMACSigner) Sign(p LegacyTokenPayload) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, h.key)
	mac.Write([]byte(body))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return body + "." + sig, nil
}

// Verify checks signature in constant time and enforces expiration.
func (h *HMACSigner) Verify(token string, now time.Time) (LegacyTokenPayload, error) {
	var empty LegacyTokenPayload
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return empty, errors.New("malformed session token")
	}
	mac := hmac.New(sha256.New, h.key)
	mac.Write([]byte(parts[0]))
	expectedSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(parts[1]), []byte(expectedSig)) != 1 {
		return empty, errors.New("invalid session signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return empty, errors.New("invalid session encoding")
	}
	var p LegacyTokenPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return empty, errors.New("invalid session payload")
	}
	if p.Exp <= 0 {
		return empty, errors.New("session token missing expiration")
	}
	if now.Unix() > p.Exp {
		return empty, errors.New("session token expired")
	}
	return p, nil
}

// ArmManager issues short-lived LOCKED -> ARMED interlock tokens per device and scope.
type ArmManager struct {
	mu     sync.Mutex
	tokens map[string]armEntry // tokenHash -> entry
	ttl    time.Duration
}

type armEntry struct {
	deviceID  string
	scope     domain.Scope
	expiresAt time.Time
}

// NewArmManager creates an interlock manager with the given token TTL.
func NewArmManager(ttl time.Duration) *ArmManager {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return &ArmManager{
		tokens: make(map[string]armEntry),
		ttl:    ttl,
	}
}

const maxArmTokensPerDevice = 16

// Arm issues a new interlock token bound to deviceID and scope, capping active tokens per device.
func (a *ArmManager) Arm(deviceID string, scope domain.Scope) (string, time.Time, error) {
	tok, err := RandomHex(24)
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now()
	exp := now.Add(a.ttl)
	a.mu.Lock()
	a.gcLocked(now)
	for {
		count := 0
		oldestKey := ""
		var oldestExp time.Time
		for k, v := range a.tokens {
			if v.deviceID != deviceID {
				continue
			}
			count++
			if oldestKey == "" || v.expiresAt.Before(oldestExp) || (v.expiresAt.Equal(oldestExp) && k < oldestKey) {
				oldestKey = k
				oldestExp = v.expiresAt
			}
		}
		if count < maxArmTokensPerDevice || oldestKey == "" {
			break
		}
		delete(a.tokens, oldestKey)
	}
	a.tokens[HashToken(tok)] = armEntry{deviceID: deviceID, scope: scope, expiresAt: exp}
	a.mu.Unlock()
	return tok, exp, nil
}

// Consume atomically validates and invalidates a single-use interlock token for deviceID and scope.
func (a *ArmManager) Consume(token, deviceID string, scope domain.Scope) bool {
	if token == "" {
		return false
	}
	now := time.Now()
	h := HashToken(token)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.gcLocked(now)
	entry, ok := a.tokens[h]
	if !ok {
		return false
	}
	if entry.deviceID != deviceID || entry.scope != scope || !now.Before(entry.expiresAt) {
		return false
	}
	delete(a.tokens, h)
	return true
}

// Verify checks whether token is valid for deviceID and scope without consuming it.
func (a *ArmManager) Verify(token, deviceID string, scope domain.Scope) bool {
	if token == "" {
		return false
	}
	now := time.Now()
	h := HashToken(token)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.gcLocked(now)
	entry, ok := a.tokens[h]
	if !ok {
		return false
	}
	if entry.deviceID != deviceID || entry.scope != scope {
		return false
	}
	return now.Before(entry.expiresAt)
}

// Disarm revokes all interlock tokens for a device.
func (a *ArmManager) Disarm(deviceID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, v := range a.tokens {
		if v.deviceID == deviceID {
			delete(a.tokens, k)
		}
	}
}

// DisarmAll revokes all interlock tokens across all devices.
func (a *ArmManager) DisarmAll() {
	a.mu.Lock()
	a.tokens = make(map[string]armEntry)
	a.mu.Unlock()
}

func (a *ArmManager) gcLocked(now time.Time) {
	for k, v := range a.tokens {
		if !now.Before(v.expiresAt) {
			delete(a.tokens, k)
		}
	}
}

const DisplayTokenHeader = "X-Cyberdeck-Display-Token"

// ExtractBearerOrCookie retrieves auth credentials from Authorization header or HttpOnly cookie.
// Query-parameter tokens (?token=) are only accepted when allowQuery is true (legacy WS/SSE/MJPEG/download routes).
func ExtractBearerOrCookie(r *http.Request, allowQuery bool) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	if c, err := r.Cookie(LegacyCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		return strings.TrimSpace(c.Value)
	}
	if allowQuery {
		if tok := strings.TrimSpace(r.URL.Query().Get("token")); tok != "" {
			return tok
		}
	}
	return ""
}

// ExtractDisplayToken reads a read-only e-ink display token from header or query string.
func ExtractDisplayToken(r *http.Request) string {
	if tok := strings.TrimSpace(r.Header.Get(DisplayTokenHeader)); tok != "" {
		return tok
	}
	return strings.TrimSpace(r.URL.Query().Get("displayToken"))
}
