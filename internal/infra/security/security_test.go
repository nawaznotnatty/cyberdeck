package security

import (
	"bytes"
	"errors"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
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
