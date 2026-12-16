package transport

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/security"
	"cyberdeck/internal/infra/store"
)

func setupTestServerSet(t *testing.T) (*ServerSet, string, *store.Store, *security.SessionManager) {
	t.Helper()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	sm, err := security.NewSessionManager(st)
	if err != nil {
		t.Fatalf("security.NewSessionManager: %v", err)
	}

	pm := security.NewPairingManager(st)
	secret := "test-launch-secret-32-chars-long-123456"

	cfg := ServerConfig{
		Store:        st,
		Sessions:     sm,
		Pairing:      pm,
		LaunchSecret: secret,
	}

	ss := NewServerSet(cfg)
	t.Cleanup(func() {
		ss.Close()
	})

	return ss, secret, st, sm
}

func TestAdminLaunchSecretProtection(t *testing.T) {
	ss, secret, _, _ := setupTestServerSet(t)

	// Test 1: No secret header -> 401
	req := httptest.NewRequest(http.MethodPost, "/api/v1/pairing/start", nil)
	rec := httptest.NewRecorder()
	ss.AdminHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 status for missing launch secret, got %d", rec.Code)
	}

	var errBody map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil {
		t.Fatalf("failed to decode error body: %v", err)
	}
	if errBody["error"] != "unauthorized" {
		t.Fatalf("expected error='unauthorized', got %v", errBody["error"])
	}

	// Test 2: Wrong secret header -> 401
	req = httptest.NewRequest(http.MethodPost, "/api/v1/pairing/start", nil)
	req.Header.Set(security.LaunchSecretHeader, "wrong-secret")
	rec = httptest.NewRecorder()
	ss.AdminHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 status for wrong launch secret, got %d", rec.Code)
	}

	// Test 3: Correct secret header -> 200 OK
	req = httptest.NewRequest(http.MethodPost, "/api/v1/pairing/start", nil)
	req.Header.Set(security.LaunchSecretHeader, secret)
	rec = httptest.NewRecorder()
	ss.AdminHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK with correct launch secret, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPublicListener404ForAdminRoutes(t *testing.T) {
	ss, _, _, _ := setupTestServerSet(t)

	adminRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/pairing/start"},
		{http.MethodGet, "/api/v1/pairing/status"},
		{http.MethodGet, "/api/v1/devices"},
		{http.MethodPost, "/api/v1/devices/scope"},
		{http.MethodPost, "/api/v1/devices/revoke"},
		{http.MethodPost, "/api/v1/backup/export"},
		{http.MethodGet, "/api/v1/backup/list"},
		{http.MethodPost, "/api/v1/backup/restore"},
		{http.MethodPost, "/api/v1/backup/import"},
		{http.MethodGet, "/api/v1/recovery-key/status"},
	}

	for _, route := range adminRoutes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			req := httptest.NewRequest(route.method, route.path, nil)
			rec := httptest.NewRecorder()
			ss.PublicHandler.ServeHTTP(rec, req)

			if rec.Code != http.StatusNotFound {
				t.Fatalf("expected 404 Not Found on public listener for admin route %s %s, got %d",
					route.method, route.path, rec.Code)
			}
		})
	}
}

func TestUnauthorizedAccessDenialOnPairedRoutes(t *testing.T) {
	ss, _, _, _ := setupTestServerSet(t)

	pairedRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/manifest"},
		{http.MethodPost, "/api/v1/actions"},
	}

	for _, route := range pairedRoutes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			req := httptest.NewRequest(route.method, route.path, bytes.NewBufferString("{}"))
			rec := httptest.NewRecorder()
			ss.PublicHandler.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401 Unauthorized for unauthenticated request on %s %s, got %d",
					route.method, route.path, rec.Code)
			}
		})
	}
}

func TestPublicHealthCheck(t *testing.T) {
	ss, _, _, _ := setupTestServerSet(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	rec := httptest.NewRecorder()
	ss.PublicHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for /api/v1/health, got %d", rec.Code)
	}

	var res map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("failed to unmarshal health response: %v", err)
	}

	if res["status"] != "ok" {
		t.Fatalf("expected status='ok', got %q", res["status"])
	}
}

func TestScopeDenial(t *testing.T) {
	ss, _, st, sm := setupTestServerSet(t)

	deviceID := "test-device-limited-scope"
	scopes := []domain.Scope{domain.ScopeHUDView}

	dev := domain.Device{
		DeviceID:      deviceID,
		GrantedScopes: scopes,
	}
	if err := st.UpsertDevice(dev); err != nil {
		t.Fatalf("UpsertDevice failed: %v", err)
	}

	token, _, err := sm.Issue(deviceID, scopes, time.Hour)
	if err != nil {
		t.Fatalf("SessionManager.Issue failed: %v", err)
	}

	actionPayload := map[string]any{
		"type":   "terminal",
		"action": "run_command",
		"armed":  true,
	}
	bodyBytes, _ := json.Marshal(actionPayload)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/actions", bytes.NewReader(bodyBytes))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()

	ss.PublicHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for missing scope, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse error response: %v", err)
	}

	if resp["error"] != "scope_denied" {
		t.Fatalf("expected error='scope_denied', got %q", resp["error"])
	}
	if resp["reason"] != "missing_required_scope" {
		t.Fatalf("expected reason='missing_required_scope', got %q", resp["reason"])
	}
	if resp["required_scope"] != string(domain.ScopeTerminalPTY) {
		t.Fatalf("expected required_scope=%q, got %q", domain.ScopeTerminalPTY, resp["required_scope"])
	}
}

func TestArmedInterlockBehavior(t *testing.T) {
	ss, _, st, sm := setupTestServerSet(t)

	deviceID := "test-device-pty-scope"
	scopes := []domain.Scope{domain.ScopeTerminalPTY}

	dev := domain.Device{
		DeviceID:      deviceID,
		GrantedScopes: scopes,
	}
	if err := st.UpsertDevice(dev); err != nil {
		t.Fatalf("UpsertDevice failed: %v", err)
	}

	token, _, err := sm.Issue(deviceID, scopes, time.Hour)
	if err != nil {
		t.Fatalf("SessionManager.Issue failed: %v", err)
	}

	// 1. Send action requiring armed interlock with armed=false -> 403 armed_interlock
	actionUnarmed := map[string]any{
		"type":   "terminal",
		"action": "execute_pty",
		"armed":  false,
	}
	bodyUnarmed, _ := json.Marshal(actionUnarmed)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/actions", bytes.NewReader(bodyUnarmed))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()

	ss.PublicHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for unarmed interlock action, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse error response: %v", err)
	}
	if resp["error"] != "armed_interlock" {
		t.Fatalf("expected error='armed_interlock', got %q", resp["error"])
	}
	if resp["reason"] != "action requires armed: true" {
		t.Fatalf("expected reason='action requires armed: true', got %q", resp["reason"])
	}

	// 2. Send same action with armed=true -> 200 OK
	actionArmed := map[string]any{
		"type":   "terminal",
		"action": "execute_pty",
		"armed":  true,
	}
	bodyArmed, _ := json.Marshal(actionArmed)

	req = httptest.NewRequest(http.MethodPost, "/api/v1/actions", bytes.NewReader(bodyArmed))
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()

	ss.PublicHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for armed interlock action, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSafeModeDeniesArmedActions(t *testing.T) {
	// setupTestServerSet hardcodes a config without SafeMode, so build the
	// ServerConfig literal here to control the flag directly.
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	sm, err := security.NewSessionManager(st)
	if err != nil {
		t.Fatalf("security.NewSessionManager: %v", err)
	}

	newSet := func(safeMode bool) *ServerSet {
		ss := NewServerSet(ServerConfig{
			Store:        st,
			Sessions:     sm,
			Pairing:      security.NewPairingManager(st),
			LaunchSecret: "test-launch-secret-32-chars-long-123456",
			SafeMode:     safeMode,
		})
		t.Cleanup(ss.Close)
		return ss
	}

	deviceID := "test-device-safe-mode"
	scopes := []domain.Scope{domain.ScopeTerminalPTY}
	if err := st.UpsertDevice(domain.Device{
		DeviceID:      deviceID,
		GrantedScopes: scopes,
	}); err != nil {
		t.Fatalf("UpsertDevice failed: %v", err)
	}

	token, _, err := sm.Issue(deviceID, scopes, time.Hour)
	if err != nil {
		t.Fatalf("SessionManager.Issue failed: %v", err)
	}

	action := map[string]any{
		"type":   "terminal",
		"action": "execute_pty",
		"armed":  true,
	}
	body, _ := json.Marshal(action)

	// SafeMode=true: armed-class action denied even when armed=true -> 403 safe_mode_denied
	safe := newSet(true)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/actions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	safe.PublicHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden under safe mode, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse error response: %v", err)
	}
	if resp["error"] != "safe_mode_denied" {
		t.Fatalf("expected error='safe_mode_denied', got %q", resp["error"])
	}

	// SafeMode=false: same armed action follows the normal armed interlock -> 200 OK
	normal := newSet(false)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/actions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	normal.PublicHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK without safe mode, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestActionsUnknownActionType(t *testing.T) {
	ss, _, st, sm := setupTestServerSet(t)

	deviceID := "test-device-unknown-action"
	scopes := []domain.Scope{domain.ScopeHUDView}
	if err := st.UpsertDevice(domain.Device{
		DeviceID:      deviceID,
		GrantedScopes: scopes,
	}); err != nil {
		t.Fatalf("UpsertDevice failed: %v", err)
	}

	token, _, err := sm.Issue(deviceID, scopes, time.Hour)
	if err != nil {
		t.Fatalf("SessionManager.Issue failed: %v", err)
	}

	body, _ := json.Marshal(map[string]any{"type": "warp:core"})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/actions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	ss.PublicHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for unknown action type, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse error response: %v", err)
	}
	if resp["error"] != "unknown_action_type" {
		t.Fatalf("expected error='unknown_action_type', got %q", resp["error"])
	}
}

func TestArmedInterlockExplicitScopeType(t *testing.T) {
	ss, _, st, sm := setupTestServerSet(t)

	deviceID := "test-device-pty-explicit-scope"
	scopes := []domain.Scope{domain.ScopeTerminalPTY}
	if err := st.UpsertDevice(domain.Device{
		DeviceID:      deviceID,
		GrantedScopes: scopes,
	}); err != nil {
		t.Fatalf("UpsertDevice failed: %v", err)
	}

	token, _, err := sm.Issue(deviceID, scopes, time.Hour)
	if err != nil {
		t.Fatalf("SessionManager.Issue failed: %v", err)
	}

	// 1. Explicit scope-string type with armed=false -> 403 armed_interlock
	bodyUnarmed, _ := json.Marshal(map[string]any{
		"type":  "terminal:pty",
		"armed": false,
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/actions", bytes.NewReader(bodyUnarmed))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	ss.PublicHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for unarmed explicit-scope action, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse error response: %v", err)
	}
	if resp["error"] != "armed_interlock" {
		t.Fatalf("expected error='armed_interlock', got %q", resp["error"])
	}

	// 2. Same action with armed=true -> not 403, not 400
	bodyArmed, _ := json.Marshal(map[string]any{
		"type":  "terminal:pty",
		"armed": true,
	})

	req = httptest.NewRequest(http.MethodPost, "/api/v1/actions", bytes.NewReader(bodyArmed))
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	ss.PublicHandler.ServeHTTP(rec, req)

	if rec.Code == http.StatusForbidden {
		t.Fatalf("expected non-403 for armed explicit-scope action, got 403: %s", rec.Body.String())
	}
	if rec.Code == http.StatusBadRequest {
		t.Fatalf("expected non-400 for armed explicit-scope action, got 400: %s", rec.Body.String())
	}
}

func TestManifestRequiresHUDScope(t *testing.T) {
	ss, _, st, sm := setupTestServerSet(t)

	deviceID := "test-device-no-hud-scope"
	scopes := []domain.Scope{domain.ScopeTelemetryRead}
	if err := st.UpsertDevice(domain.Device{
		DeviceID:      deviceID,
		GrantedScopes: scopes,
	}); err != nil {
		t.Fatalf("UpsertDevice failed: %v", err)
	}

	token, _, err := sm.Issue(deviceID, scopes, time.Hour)
	if err != nil {
		t.Fatalf("SessionManager.Issue failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/manifest", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	ss.PublicHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for manifest without hud:view scope, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse error response: %v", err)
	}
	if resp["error"] != "scope_denied" {
		t.Fatalf("expected error='scope_denied', got %q", resp["error"])
	}
	if resp["required_scope"] != string(domain.ScopeHUDView) {
		t.Fatalf("expected required_scope=%q, got %q", domain.ScopeHUDView, resp["required_scope"])
	}
}
