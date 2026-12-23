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
	// Innocent LAN peer must NOT be locked out even after 20 failures from an offending IP.
	for i := 0; i < 15; i++ {
		_, _, _ = pm.ValidatePINOrToken("10.0.0.99", "000000", "")
	}
	_, ok, err = pm.ValidatePINOrToken("10.0.0.2", win.PIN, "")
	if err != nil || !ok {
		t.Fatalf("innocent peer locked out unexpectedly: ok=%v err=%v", ok, err)
	}
	// Offending IP gets strike 1 (5s backoff), escalating to strike 2 (10s) after expiry.
	pm.mu.Lock()
	st := pm.ipFails["10.0.0.99"]
	if st == nil || st.strikes != 1 {
		pm.mu.Unlock()
		t.Fatalf("expected strike 1 for offending IP, got %+v", st)
	}
	firstDur := st.lockedUntil.Sub(st.lastFail)
	st.lockedUntil = time.Now().Add(-time.Second)
	pm.mu.Unlock()
	for i := 0; i < 5; i++ {
		_, _, _ = pm.ValidatePINOrToken("10.0.0.99", "000000", "")
	}
	pm.mu.Lock()
	st = pm.ipFails["10.0.0.99"]
	secondDur := st.lockedUntil.Sub(st.lastFail)
	strikes := st.strikes
	pm.mu.Unlock()
	if strikes != 2 || secondDur <= firstDur {
		t.Fatalf("expected escalating exponential backoff (strike 2 > strike 1): strikes=%d first=%v second=%v", strikes, firstDur, secondDur)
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

type secretValuer struct{ val string }

func (s secretValuer) LogValue() slog.Value {
	return slog.GroupValue(slog.String("secret", s.val), slog.String("ok", "kept"))
}

type cycleNode struct {
	Label  string
	SSHKey string
	Next   *cycleNode
}

func TestIdentityCorruptKeysFailClosed(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"host_ed25519.key", "host_tls.key", "host_tls.pem"} {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if _, err := LoadOrCreateIdentity(dir, nil); err != nil {
				t.Fatalf("baseline LoadOrCreateIdentity: %v", err)
			}
			p := filepath.Join(dir, name)
			corrupt := []byte("corrupt-not-pem-data")
			if err := os.WriteFile(p, corrupt, 0o600); err != nil {
				t.Fatalf("write corrupt %s: %v", name, err)
			}
			if _, err := LoadOrCreateIdentity(dir, nil); err == nil {
				t.Fatalf("expected LoadOrCreateIdentity to fail closed on corrupt %s", name)
			}
			got, _ := os.ReadFile(p)
			if string(got) != string(corrupt) {
				t.Fatalf("corrupt %s was overwritten", name)
			}
		})
	}
}

func TestHMACSignerRejectsNonPositiveExp(t *testing.T) {
	t.Parallel()
	signer, err := NewHMACSigner([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("NewHMACSigner: %v", err)
	}
	now := time.Now()
	for _, exp := range []int64{0, -100} {
		tok, err := signer.Sign(LegacyTokenPayload{DeviceID: "d1", IssuedAt: now.Unix(), Exp: exp})
		if err != nil {
			t.Fatalf("Sign(exp=%d): %v", exp, err)
		}
		if _, err := signer.Verify(tok, now); err == nil {
			t.Fatalf("expected Verify to reject exp=%d", exp)
		}
	}
}

func TestArmManagerCapAndDisarmAll(t *testing.T) {
	t.Parallel()
	arm := NewArmManager(time.Minute)
	var toks []string
	for i := 0; i < maxArmTokensPerDevice+4; i++ {
		tok, _, err := arm.Arm("dev-1", domain.ScopeOpsAdmin)
		if err != nil {
			t.Fatalf("Arm #%d: %v", i, err)
		}
		toks = append(toks, tok)
	}
	// Oldest 4 should have been evicted; newest 16 should still verify.
	validCount := 0
	for _, tok := range toks {
		if arm.Verify(tok, "dev-1", domain.ScopeOpsAdmin) {
			validCount++
		}
	}
	if validCount != maxArmTokensPerDevice {
		t.Fatalf("expected %d active tokens after cap, got %d", maxArmTokensPerDevice, validCount)
	}
	_, _, _ = arm.Arm("dev-2", domain.ScopeTerminalPTY)
	arm.DisarmAll()
	for _, tok := range toks {
		if arm.Verify(tok, "dev-1", domain.ScopeOpsAdmin) {
			t.Fatal("expected DisarmAll to revoke dev-1 tokens")
		}
	}
}

func TestPairingClaimUnclaimExpiryAndEviction(t *testing.T) {
	t.Parallel()
	pm := NewPairManager()
	req, err := pm.AddPending("Phone", "phone", domain.DefaultNonOwnerScopes(), "", "")
	if err != nil {
		t.Fatalf("AddPending: %v", err)
	}
	claimed, err := pm.ClaimPending(req.ID)
	if err != nil || claimed.Status != "claiming" {
		t.Fatalf("ClaimPending failed: claimed=%+v err=%v", claimed, err)
	}
	// Mutating returned copy must not affect internal state.
	claimed.RequestedScopes[0] = domain.ScopeOpsAdmin
	if _, err := pm.ClaimPending(req.ID); err == nil {
		t.Fatal("expected double ClaimPending to fail")
	}
	// GetPending sees claiming requests.
	if got, ok := pm.GetPending(req.ID); !ok || got.Status != "claiming" {
		t.Fatalf("expected GetPending to return claiming request, got %+v ok=%v", got, ok)
	}
	pm.UnclaimPending(req.ID)
	got, ok := pm.GetPending(req.ID)
	if !ok || got.Status != "pending" || got.RequestedScopes[0] == domain.ScopeOpsAdmin {
		t.Fatalf("unexpected request after UnclaimPending: %+v ok=%v", got, ok)
	}
	if _, err := pm.ClaimPending(req.ID); err != nil {
		t.Fatalf("re-ClaimPending after unclaim: %v", err)
	}
	if _, err := pm.Resolve(req.ID, true, &PairResult{DeviceID: "d1", Credential: "c1"}); err != nil {
		t.Fatalf("Resolve claiming request: %v", err)
	}
	if _, ok := pm.GetPending(req.ID); ok {
		t.Fatal("expected GetPending to return false for resolved request")
	}

	// Simulate retention expiry: resolved entry evicted and Result nilled.
	pm.mu.Lock()
	entry := pm.pending[req.ID]
	entry.resolvedAt = time.Now().Add(-resolvedRetention - time.Second)
	pm.gcLocked(time.Now())
	_, stillExists := pm.pending[req.ID]
	pm.mu.Unlock()
	if stillExists || entry.Result != nil {
		t.Fatalf("expected resolved entry evicted and Result cleared, exists=%v result=%v", stillExists, entry.Result)
	}

	// UnclaimPending on an expired claiming request denies and removes it.
	expReq, _ := pm.AddPending("Expired", "phone", domain.DefaultNonOwnerScopes(), "", "")
	if _, err := pm.ClaimPending(expReq.ID); err != nil {
		t.Fatalf("ClaimPending expReq: %v", err)
	}
	pm.mu.Lock()
	pm.pending[expReq.ID].ExpiresAt = time.Now().Add(-time.Second)
	pm.mu.Unlock()
	pm.UnclaimPending(expReq.ID)
	if approved, _ := expReq.Wait(time.Second); approved {
		t.Fatal("expected expired unclaimed request to resolve denied")
	}

	// Pending queue cap (maxPendingPairs).
	capPM := NewPairManager()
	for i := 0; i < maxPendingPairs; i++ {
		if _, err := capPM.AddPending("d", "phone", domain.DefaultNonOwnerScopes(), "", ""); err != nil {
			t.Fatalf("AddPending #%d failed unexpectedly: %v", i, err)
		}
	}
	if _, err := capPM.AddPending("overflow", "phone", domain.DefaultNonOwnerScopes(), "", ""); err == nil {
		t.Fatal("expected AddPending beyond cap to fail")
	}

	// ipFails evicts stale single-failure entries after pairingLockoutPeriod.
	ipPM := NewPairManager()
	ipPM.mu.Lock()
	oldTime := time.Now().Add(-pairingLockoutPeriod - time.Second)
	for i := 0; i < maxTrackedIPFails; i++ {
		ipPM.recordFailureLocked("198.51.100."+string(rune(i))+string(rune(i>>8)), oldTime)
	}
	ipPM.recordFailureLocked("203.0.113.1", time.Now())
	_, keptNew := ipPM.ipFails["203.0.113.1"]
	ipPM.mu.Unlock()
	if !keptNew {
		t.Fatal("expected stale ipFails entries to be evicted so new IP can be tracked")
	}
}

func TestLogRedactorStructuredJSONAndCycles(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := slog.New(NewRedactingHandler(slog.NewJSONHandler(&buf, nil)))

	node := &cycleNode{Label: "root", SSHKey: "ssh-ed25519-secret"}
	node.Next = node

	logger.Info(`json {"password": "my secret pass", "pin_code": "4321", "pair_pin":"8765", "pincode": 1122, "session": "sid with spaces", "private-key": "priv-val", "ssh_key": "ssh-inline"} mqtts://alice:mqttpass@broker redis://:redispass@cache socks5://bob:sockpass@proxy`,
		"valuer", secretValuer{val: "logvaluer-secret"},
		"map_any", map[string]any{"token": "map-tok", "ssh_key": "map-ssh", "note": "public"},
		"map_str", map[string]string{"pair_pin": "9900", "ok": "yes"},
		"slice_str", []string{`{"secret": "slice secret"}`},
		"raw_bytes", []byte(`password="byte pass"`),
		"cycle", node,
	)

	out := buf.String()
	for _, leaked := range []string{
		"my secret pass", "4321", "8765", "1122", "sid with spaces", "priv-val", "ssh-inline",
		"mqttpass", "redispass", "sockpass",
		"logvaluer-secret", "map-tok", "map-ssh", "9900", "slice secret", "byte pass", "ssh-ed25519-secret",
	} {
		if strings.Contains(out, leaked) {
			t.Fatalf("secret %q leaked in structured log: %s", leaked, out)
		}
	}
	for _, kept := range []string{"kept", "public", "yes", "root"} {
		if !strings.Contains(out, kept) {
			t.Fatalf("expected non-sensitive field %q preserved in log: %s", kept, out)
		}
	}
}
