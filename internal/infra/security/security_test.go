package security

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"log/slog"
	"math/big"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

func TestLaunchSecretPermissionsAndVerify(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sec, err := GenerateLaunchSecret(dir)
	if err != nil {
		t.Fatalf("GenerateLaunchSecret: %v", err)
	}
	if len(sec.Raw) != 32 || len(sec.Hex) != 64 {
		t.Fatalf("expected 32-byte secret, got %d bytes / %d hex", len(sec.Raw), len(sec.Hex))
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(sec.Path)
		if err != nil {
			t.Fatalf("stat secret: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected mode 0600, got %o", perm)
		}
	}
	if !sec.Verify(sec.Hex) {
		t.Fatal("expected valid secret to verify")
	}
	if sec.Verify("deadbeef") || sec.Verify("") {
		t.Fatal("expected invalid secret to fail verification")
	}
}

func TestIdentityPersistence(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	id1, err := LoadOrCreateIdentity(dir, []net.IP{net.ParseIP("192.168.1.50")})
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity #1: %v", err)
	}
	id2, err := LoadOrCreateIdentity(dir, nil)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity #2: %v", err)
	}
	if id1.HostID != id2.HostID || id1.CertFP != id2.CertFP {
		t.Fatalf("expected persistent identity across reload, got %s/%s vs %s/%s", id1.HostID, id2.HostID, id1.CertFP, id2.CertFP)
	}
}

func TestHMACSigner(t *testing.T) {
	t.Parallel()
	signer, err := NewHMACSigner([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("NewHMACSigner: %v", err)
	}
	now := time.Now()
	tok, err := signer.Sign(LegacyTokenPayload{
		DeviceID: "dev-1",
		Scopes:   domain.DefaultNonOwnerScopes(),
		IssuedAt: now.Unix(),
		Exp:      now.Add(time.Minute).Unix(),
	})
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	got, err := signer.Verify(tok, now)
	if err != nil || got.DeviceID != "dev-1" {
		t.Fatalf("Verify failed: got=%+v err=%v", got, err)
	}
	if _, err := signer.Verify(tok+"x", now); err == nil {
		t.Fatal("expected tampered token to fail")
	}
	if _, err := signer.Verify(tok, now.Add(2*time.Minute)); err == nil {
		t.Fatal("expected expired token to fail")
	}
}

func TestArmManager(t *testing.T) {
	t.Parallel()
	arm := NewArmManager(200 * time.Millisecond)
	tok, _, err := arm.Arm("dev-1", domain.ScopeTerminalPTY)
	if err != nil {
		t.Fatalf("Arm: %v", err)
	}
	if !arm.Verify(tok, "dev-1", domain.ScopeTerminalPTY) {
		t.Fatal("expected valid arm token")
	}
	if arm.Verify(tok, "dev-2", domain.ScopeTerminalPTY) {
		t.Fatal("expected wrong device to fail arm verify")
	}
	if arm.Verify(tok, "dev-1", domain.ScopeOpsAdmin) {
		t.Fatal("expected wrong scope to fail arm verify")
	}
	arm.Disarm("dev-1")
	if arm.Verify(tok, "dev-1", domain.ScopeTerminalPTY) {
		t.Fatal("expected disarmed token to fail")
	}
	tok2, _, _ := arm.Arm("dev-1", domain.ScopeOpsAdmin)
	if !arm.Consume(tok2, "dev-1", domain.ScopeOpsAdmin) {
		t.Fatal("expected first Consume to succeed")
	}
	if arm.Consume(tok2, "dev-1", domain.ScopeOpsAdmin) {
		t.Fatal("expected second Consume of single-use armToken to fail")
	}
}

func TestPairingOneTimeQRAndRateLimit(t *testing.T) {
	t.Parallel()
	pm := NewPairManager()
	win, err := pm.Open(time.Minute)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	usedQR, ok, err := pm.ValidatePINOrToken("10.0.0.1", "", win.Token)
	if !usedQR || !ok || err != nil {
		t.Fatalf("first QR use failed: usedQR=%v ok=%v err=%v", usedQR, ok, err)
	}
	// Replay of one-time QR token must fail.
	_, ok, _ = pm.ValidatePINOrToken("10.0.0.1", "", win.Token)
	if ok {
		t.Fatal("expected replayed QR token to be rejected")
	}
	// Trigger per-IP lockout after 5 failures (1 already happened above).
	for i := 0; i < 4; i++ {
		_, _, _ = pm.ValidatePINOrToken("10.0.0.1", "000000", "")
	}
	_, _, err = pm.ValidatePINOrToken("10.0.0.1", win.PIN, "")
	if !errors.Is(err, ErrPairingRateLimited) {
		t.Fatalf("expected ErrPairingRateLimited, got %v", err)
	}
}

func TestLogRedactor(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := slog.New(NewRedactingHandler(slog.NewJSONHandler(&buf, nil)))
	logger.Info("auth check pin=123456 armToken=arm999 pairToken=pair888 Bearer supersecret999",
		"token", "tok-xyz",
		"launch_secret", "sec-abc",
		"recovery_key", "rec-999",
		"x-api-key", "api-secret-77",
		"Authorization", "Bearer headersecret",
		"Cookie", "cyberdeck_session=cookieval",
		"pin", "654321",
		"err", errors.New("upstream failed: Bearer errsecret123"),
		"safe", "visible",
	)
	out := buf.String()
	for _, leaked := range []string{"123456", "arm999", "pair888", "supersecret999", "tok-xyz", "sec-abc", "rec-999", "api-secret-77", "headersecret", "cookieval", "654321", "errsecret123"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("sensitive value %q leaked in logs: %s", leaked, out)
		}
	}
	if !strings.Contains(out, "visible") {
		t.Fatalf("expected non-sensitive field to remain visible: %s", out)
	}
}

func TestTokenExtractorsAndPendingApprovalLifecycle(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest("GET", "/api/v1/deck?token=qtok", nil)
	if got := ExtractBearerOrCookie(r, false); got != "" {
		t.Fatalf("expected query token ignored when allowQuery=false, got %q", got)
	}
	if got := ExtractBearerOrCookie(r, true); got != "qtok" {
		t.Fatalf("expected query token when allowQuery=true, got %q", got)
	}
	r.Header.Set("Authorization", "Bearer htok")
	if got := ExtractBearerOrCookie(r, true); got != "htok" {
		t.Fatalf("expected Bearer header precedence, got %q", got)
	}
	rd := httptest.NewRequest("GET", "/api/v1/display?displayToken=dt1", nil)
	if got := ExtractDisplayToken(rd); got != "dt1" {
		t.Fatalf("ExtractDisplayToken query = %q", got)
	}
	rd.Header.Set(DisplayTokenHeader, "dt2")
	if got := ExtractDisplayToken(rd); got != "dt2" {
		t.Fatalf("ExtractDisplayToken header precedence = %q", got)
	}

	pm := NewPairManager()
	req, err := pm.AddPending("Wall Tab", "tablet", domain.DefaultNonOwnerScopes(), "", "")
	if err != nil {
		t.Fatalf("AddPending: %v", err)
	}
	if len(pm.ListPending()) != 1 {
		t.Fatalf("expected 1 pending request")
	}
	if _, err := pm.Resolve(req.ID, false, nil); err != nil {
		t.Fatalf("Resolve deny: %v", err)
	}
	if approved, _ := req.Wait(time.Second); approved {
		t.Fatal("expected denied status")
	}
	if _, err := pm.Resolve(req.ID, true, nil); err == nil {
		t.Fatal("expected double resolve to fail")
	}

	// Rotating source IPs cannot grow ipFails beyond maxTrackedIPFails.
	pm.mu.Lock()
	now := time.Now()
	for i := 0; i < maxTrackedIPFails+50; i++ {
		pm.recordFailureLocked("10.0.0."+string(rune('0'+(i%10)))+"-"+time.Duration(i).String(), now)
	}
	count := len(pm.ipFails)
	pm.mu.Unlock()
	if count > maxTrackedIPFails {
		t.Fatalf("ipFails exceeded cap: %d > %d", count, maxTrackedIPFails)
	}
}

func TestIdentityTLSAndEd25519TOFUSeparation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ip1 := net.ParseIP("192.168.1.50")
	id1, err := LoadOrCreateIdentity(dir, []net.IP{ip1})
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity #1: %v", err)
	}

	ecPriv, ok := id1.TLSCert.PrivateKey.(*ecdsa.PrivateKey)
	if !ok {
		t.Fatalf("expected TLSCert.PrivateKey *ecdsa.PrivateKey, got %T", id1.TLSCert.PrivateKey)
	}
	if len(id1.PublicKey) != ed25519.PublicKeySize {
		t.Fatalf("expected Ed25519 PublicKey size %d, got %d", ed25519.PublicKeySize, len(id1.PublicKey))
	}
	wantHostSum := sha256.Sum256(id1.PublicKey)
	if wantHostID := hex.EncodeToString(wantHostSum[:16]); id1.HostID != wantHostID {
		t.Fatalf("HostID = %q, want %q", id1.HostID, wantHostID)
	}

	pair, err := tls.X509KeyPair(id1.CertPEM, id1.KeyPEM)
	if err != nil {
		t.Fatalf("Identity.CertPEM/KeyPEM failed tls.X509KeyPair: %v", err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	leafECPub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok || !leafECPub.Equal(&ecPriv.PublicKey) {
		t.Fatalf("leaf cert public key does not match ECDSA TLS private key")
	}
	leafFP := sha256.Sum256(leaf.Raw)
	if id1.CertFP != hex.EncodeToString(leafFP[:]) {
		t.Fatalf("CertFP = %q, want %q", id1.CertFP, hex.EncodeToString(leafFP[:]))
	}

	if runtime.GOOS != "windows" {
		for _, fname := range []string{"host_ed25519.key", "host_tls.key"} {
			info, err := os.Stat(filepath.Join(dir, fname))
			if err != nil {
				t.Fatalf("stat %s: %v", fname, err)
			}
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Fatalf("%s mode = %04o, want 0600", fname, perm)
			}
		}
	}

	// Expanding extraIPs regenerates TLS cert SANs while preserving Ed25519 HostID.
	ip2 := net.ParseIP("100.80.1.2")
	id2, err := LoadOrCreateIdentity(dir, []net.IP{ip1, ip2})
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity #2 (expanded SANs): %v", err)
	}
	if id2.HostID != id1.HostID {
		t.Fatalf("HostID changed across SAN update: %q vs %q", id1.HostID, id2.HostID)
	}
	if id2.CertFP == id1.CertFP {
		t.Fatal("expected CertFP to rotate when new SAN IP added")
	}
	leaf2, err := x509.ParseCertificate(id2.TLSCert.Certificate[0])
	if err != nil {
		t.Fatalf("ParseCertificate #2: %v", err)
	}
	if !ipSliceContains(leaf2.IPAddresses, ip1) || !ipSliceContains(leaf2.IPAddresses, ip2) {
		t.Fatalf("updated cert SANs missing expected IPs: %v", leaf2.IPAddresses)
	}

	// Reloading with IPv4-mapped 16-byte form must match via net.IP.Equal and reuse cert.
	id3, err := LoadOrCreateIdentity(dir, []net.IP{ip1.To16(), ip2.To16()})
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity #3: %v", err)
	}
	if id3.CertFP != id2.CertFP {
		t.Fatalf("expected cert reuse via net.IP.Equal, CertFP changed %q -> %q", id2.CertFP, id3.CertFP)
	}

	// Pre-existing Ed25519 host_tls.pem must cleanly upgrade to ECDSA P-256 while preserving HostID.
	upgradeDir := t.TempDir()
	baseID, err := LoadOrCreateIdentity(upgradeDir, nil)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity upgrade baseline: %v", err)
	}
	legacyTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(42),
		Subject:      pkix.Name{CommonName: "legacy-ed25519"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(24 * time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	edDER, err := x509.CreateCertificate(rand.Reader, legacyTmpl, legacyTmpl, baseID.PublicKey, baseID.PrivateKey)
	if err != nil {
		t.Fatalf("CreateCertificate ed25519: %v", err)
	}
	edPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: edDER})
	if err := os.WriteFile(filepath.Join(upgradeDir, "host_tls.pem"), edPEM, 0o644); err != nil {
		t.Fatalf("write legacy host_tls.pem: %v", err)
	}
	upgraded, err := LoadOrCreateIdentity(upgradeDir, nil)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity after Ed25519 cert: %v", err)
	}
	if upgraded.HostID != baseID.HostID {
		t.Fatalf("HostID changed during Ed25519->ECDSA TLS upgrade: %q vs %q", baseID.HostID, upgraded.HostID)
	}
	if _, ok := upgraded.TLSCert.PrivateKey.(*ecdsa.PrivateKey); !ok {
		t.Fatalf("expected upgraded TLS private key to be *ecdsa.PrivateKey, got %T", upgraded.TLSCert.PrivateKey)
	}
}

func TestLogRedactorNestedGroupAndHeaders(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	base := NewRedactingHandler(slog.NewJSONHandler(&buf, nil))
	logger := slog.New(base).WithGroup("req").With(slog.String("api_key", "nested-api-secret"))

	logger.Warn("request failed Authorization: Bearer inline-bearer-999",
		slog.Group("http",
			slog.String("method", "POST"),
			slog.String("Authorization", "Bearer top-secret-hdr"),
			slog.String("Set-Cookie", "cyberdeck_session=sess-secret-1; HttpOnly"),
			slog.Group("auth",
				slog.String("x-cyberdeck-arm-token", "arm-secret-hdr"),
				slog.String("x-cyberdeck-launch-secret", "launch-secret-hdr"),
				slog.String("note", "pin=445566 display_token=disp-secret-2"),
				slog.Any("err", errors.New("upstream rejected Bearer err-bearer-xyz")),
			),
		),
		slog.Int("status", 401),
	)

	out := buf.String()
	for _, leaked := range []string{
		"nested-api-secret",
		"inline-bearer-999",
		"top-secret-hdr",
		"sess-secret-1",
		"arm-secret-hdr",
		"launch-secret-hdr",
		"445566",
		"disp-secret-2",
		"err-bearer-xyz",
	} {
		if strings.Contains(out, leaked) {
			t.Fatalf("nested slog redaction leaked %q in %s", leaked, out)
		}
	}
	if !strings.Contains(out, `"method":"POST"`) || !strings.Contains(out, `"status":401`) {
		t.Fatalf("expected non-sensitive fields preserved, got: %s", out)
	}
}

func TestLogRedactorExpansionSecretKeys(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := slog.New(NewRedactingHandler(slog.NewJSONHandler(&buf, nil)))

	logger.Info("integration auth check obs_password=obs-inline mqtt_password=mqtt-inline caldav_password=cal-inline bootstrap_token=boot-inline share_token=share-inline url=https://alice:urlpass123@cal.example.com/dav?bootstrap=qsboot",
		"obs_password", "obs-attr-secret",
		"mqtt_password", "mqtt-attr-secret",
		"caldav_password", "caldav-attr-secret",
		"bootstrap_token", "bootstrap-attr-secret",
		"share_token", "share-attr-secret",
		"armToken", "arm-attr-secret",
		"displayToken", "display-attr-secret",
		"launch_secret", "launch-attr-secret",
		"fleet_cred_node1", "fleet-attr-secret",
		"x-cyberdeck-onboard-token", "onboard-attr-secret",
		"pin", "998877",
		"Authorization", "Basic dXNlcjpwYXNz",
		"Cookie", "session=cookie-attr-secret",
		"safe_host", "192.168.1.10",
	)

	out := buf.String()
	leaks := []string{
		"obs-inline", "mqtt-inline", "cal-inline", "boot-inline", "share-inline",
		"urlpass123", "qsboot",
		"obs-attr-secret", "mqtt-attr-secret", "caldav-attr-secret",
		"bootstrap-attr-secret", "share-attr-secret", "arm-attr-secret",
		"display-attr-secret", "launch-attr-secret", "fleet-attr-secret",
		"onboard-attr-secret", "998877", "dXNlcjpwYXNz", "cookie-attr-secret",
	}
	for _, leaked := range leaks {
		if strings.Contains(out, leaked) {
			t.Fatalf("secret %q leaked in log output: %s", leaked, out)
		}
	}
	if !strings.Contains(out, "192.168.1.10") {
		t.Fatalf("expected non-sensitive safe_host preserved, got: %s", out)
	}
}
