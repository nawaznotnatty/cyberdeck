package security

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/store"
)

func newTestManager(t *testing.T) (*store.Store, *SessionManager) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	sm, err := NewSessionManager(st)
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}
	return st, sm
}

func upsertTestDevice(t *testing.T, st *store.Store, id string, scopes ...domain.Scope) domain.Device {
	t.Helper()
	dev := domain.Device{
		DeviceID:      id,
		DeviceName:    "test-device",
		PublicKey:     "ed25519:test",
		GrantedScopes: scopes,
		PinnedAt:      time.Now(),
		ClientTier:    "modern",
	}
	if err := st.UpsertDevice(dev); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}
	return dev
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}

func TestRequireLaunchSecret(t *testing.T) {
	const secret = "test-launch-secret"
	h := RequireLaunchSecret(secret)(okHandler())

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no header: got %d, want 401", rec.Code)
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(LaunchSecretHeader, "wrong")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong secret: got %d, want 401", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(LaunchSecretHeader, secret)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("correct secret: got %d, want 200", rec.Code)
	}
}

func TestRequireScopeAllows(t *testing.T) {
	st, sm := newTestManager(t)
	dev := upsertTestDevice(t, st, "dev-1", domain.ScopeHUDView, domain.ScopeTelemetryRead, domain.ScopeMacrosExec)

	token, _, err := sm.Issue(dev.DeviceID, []domain.Scope{domain.ScopeMacrosExec}, 0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	var gotDev domain.Device
	h := RequireScope(sm, domain.ScopeMacrosExec)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d, ok := DeviceFromContext(r.Context())
		if !ok {
			t.Error("DeviceFromContext: not found in context")
		}
		gotDev = d
		w.WriteHeader(http.StatusOK)
	}))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	if gotDev.DeviceID != dev.DeviceID {
		t.Errorf("context device = %q, want %q", gotDev.DeviceID, dev.DeviceID)
	}
}

func TestRequireScopeDenied403(t *testing.T) {
	st, sm := newTestManager(t)
	dev := upsertTestDevice(t, st, "dev-2", domain.ScopeHUDView, domain.ScopeTelemetryRead)

	token, _, err := sm.Issue(dev.DeviceID, []domain.Scope{domain.ScopeHUDView}, 0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	denied := []domain.Scope{
		domain.ScopeMacrosExec,
		domain.ScopeInputPointer,
		domain.ScopeTerminalPTY,
		domain.ScopeOpsAdmin,
	}
	for _, scope := range denied {
		h := RequireScope(sm, scope)(okHandler())
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("scope %s: got %d, want 403", scope, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"error":"scope_denied"`) {
			t.Errorf("scope %s: body %q missing scope_denied", scope, body)
		}
		if !strings.Contains(body, `"reason":"missing_required_scope"`) {
			t.Errorf("scope %s: body %q missing reason:missing_required_scope", scope, body)
		}
		if !strings.Contains(body, `"required_scope":"`+string(scope)+`"`) {
			t.Errorf("scope %s: body %q missing required_scope", scope, body)
		}
	}
}

func TestRequireScopeUnpaired401(t *testing.T) {
	st, sm := newTestManager(t)
	upsertTestDevice(t, st, "dev-3", domain.ScopeHUDView)

	h := RequireScope(sm, domain.ScopeMacrosExec)(okHandler())

	// No Authorization header at all.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no header: got %d, want 401", rec.Code)
	}

	// Garbage token.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer garbage")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("garbage token: got %d, want 401", rec.Code)
	}

	// Valid token with tampered signature (flip last char).
	token, _, err := sm.Issue("dev-3", []domain.Scope{domain.ScopeMacrosExec}, 0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	tampered := token[:len(token)-1]
	if last := token[len(token)-1]; last == 'A' {
		tampered += "B"
	} else {
		tampered += "A"
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+tampered)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("tampered token: got %d, want 401", rec.Code)
	}
}

func TestRevocationInvalidatesImmediately(t *testing.T) {
	st, sm := newTestManager(t)
	dev := upsertTestDevice(t, st, "dev-4", domain.ScopeMacrosExec)

	token, sess, err := sm.Issue(dev.DeviceID, []domain.Scope{domain.ScopeMacrosExec}, 0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if _, err := sm.Validate(token); err != nil {
		t.Fatalf("Validate before revocation: %v", err)
	}

	// Device revocation invalidates immediately.
	if err := st.RevokeDevice(dev.DeviceID, time.Now()); err != nil {
		t.Fatalf("RevokeDevice: %v", err)
	}
	if _, err := sm.Validate(token); err == nil {
		t.Error("Validate after device revocation: want error, got nil")
	}
	h := RequireScope(sm, domain.ScopeMacrosExec)(okHandler())
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("handler after device revocation: got %d, want 401", rec.Code)
	}

	// Token-level revocation also invalidates immediately.
	st2, sm2 := newTestManager(t)
	dev2 := upsertTestDevice(t, st2, "dev-5", domain.ScopeMacrosExec)
	token2, _, err := sm2.Issue(dev2.DeviceID, []domain.Scope{domain.ScopeMacrosExec}, 0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if err := sm2.RevokeToken(token2); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if _, err := sm2.Validate(token2); err == nil {
		t.Error("Validate after RevokeToken: want error, got nil")
	}

	token3, _, err := sm2.Issue(dev2.DeviceID, []domain.Scope{domain.ScopeMacrosExec}, 0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	_ = sess
	sm2.RevokeDeviceSessions(dev2.DeviceID)
	if _, err := sm2.Validate(token3); err == nil {
		t.Error("Validate after RevokeDeviceSessions: want error, got nil")
	}
	h2 := RequireScope(sm2, domain.ScopeMacrosExec)(okHandler())
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+token3)
	h2.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("handler after RevokeDeviceSessions: got %d, want 401", rec.Code)
	}
}

func TestExpiredToken(t *testing.T) {
	st, sm := newTestManager(t)
	dev := upsertTestDevice(t, st, "dev-6", domain.ScopeMacrosExec)

	token, sess, err := sm.Issue(dev.DeviceID, []domain.Scope{domain.ScopeMacrosExec}, 0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	// Advance the clock past expiry (+16 min > default 15 min TTL).
	base := time.Now()
	sm.now = func() time.Time { return base.Add(16 * time.Minute) }
	if _, err := sm.Validate(token); err == nil {
		t.Error("Validate after expiry: want error, got nil")
	}
	h := RequireScope(sm, domain.ScopeMacrosExec)(okHandler())
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("handler with expired token: got %d, want 401 (session exp %v)", rec.Code, sess.ExpiresAt)
	}
}

func TestCookieFallbackOptIn(t *testing.T) {
	st, sm := newTestManager(t)
	dev := upsertTestDevice(t, st, "dev-7", domain.ScopeHUDView)

	token, sess, err := sm.Issue(dev.DeviceID, []domain.Scope{domain.ScopeHUDView}, 0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	rec := httptest.NewRecorder()
	sm.SetSessionCookie(rec, token, sess.ExpiresAt)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected 1 cookie, got %d", len(cookies))
	}
	c := cookies[0]
	if c.Name != SessionCookieName || c.Value != token {
		t.Errorf("cookie = %q=%q, want %q=token", c.Name, c.Value, SessionCookieName)
	}
	if !c.HttpOnly {
		t.Error("cookie not HttpOnly")
	}

	h := RequireScope(sm, domain.ScopeHUDView)(okHandler())

	// Cookie-only request, AllowCookieAuth=false → 401.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(c)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("cookie-only with AllowCookieAuth=false: got %d, want 401", rec.Code)
	}

	// Opt in → 200.
	sm.AllowCookieAuth = true
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(c)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("cookie-only with AllowCookieAuth=true: got %d, want 200", rec.Code)
	}
}

func TestRequireScopeDeviceScopeNarrowing(t *testing.T) {
	st, sm := newTestManager(t)
	dev := upsertTestDevice(t, st, "dev-narrow", domain.ScopeHUDView, domain.ScopeMacrosExec)

	token, _, err := sm.Issue(dev.DeviceID, []domain.Scope{domain.ScopeHUDView, domain.ScopeMacrosExec}, 0)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	h := RequireScope(sm, domain.ScopeMacrosExec)(okHandler())

	// Token has ScopeMacrosExec and device has ScopeMacrosExec -> 200 OK.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("before narrowing: got %d, want 200; body: %s", rec.Code, rec.Body.String())
	}

	// Narrow the device's granted scopes via store to only ScopeHUDView (removing ScopeMacrosExec).
	dev.GrantedScopes = []domain.Scope{domain.ScopeHUDView}
	if err := st.UpsertDevice(dev); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}

	// Request again with the SAME still-valid token -> 403 Forbidden with scope_denied.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("after narrowing: got %d, want 403; body: %s", rec.Code, rec.Body.String())
	}

	body := rec.Body.String()
	if !strings.Contains(body, `"error":"scope_denied"`) {
		t.Errorf("body %q missing scope_denied", body)
	}
	if !strings.Contains(body, `"reason":"missing_required_scope"`) {
		t.Errorf("body %q missing reason:missing_required_scope", body)
	}
	if !strings.Contains(body, `"required_scope":"`+string(domain.ScopeMacrosExec)+`"`) {
		t.Errorf("body %q missing required_scope", body)
	}
}
