package transport

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/security"
	"cyberdeck/internal/infra/store"
	"cyberdeck/internal/providers"
	"cyberdeck/internal/render"
	"cyberdeck/internal/ui/legacy"
	"cyberdeck/internal/ui/modern"
)

func TestContractPhase4ClientTiersEInkAndPromotion(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := st.UpdateDeck(func(d *domain.Deck) error {
		*d = domain.Deck{
			ID:         "d1",
			ActivePage: "ops_primary",
			Pages: []domain.Page{{
				ID:       "ops_primary",
				Title:    "Ops Primary",
				GridCols: 4,
				GridRows: 2,
				Widgets: []domain.MultiSpanWidget{{
					ID:    "w1",
					Title: "CPU",
					Coord: domain.Coordinate{Col: 0, Row: 0},
					Span:  domain.Span{Cols: 2, Rows: 1},
				}},
			}},
		}
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck: %v", err)
	}

	sm, err := security.NewSessionManager(st)
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}
	pm := security.NewPairingManager(st)
	secret := "p4-launch-secret-0123456789abcdef"
	dm := render.NewDisplayManager()

	ss := NewServerSet(ServerConfig{
		Store:        st,
		Sessions:     sm,
		Pairing:      pm,
		Providers:    &providers.ProviderRegistry{},
		LaunchSecret: secret,
		ModernUI:     modern.Handler(),
		LegacyUI:     legacy.Handler(),
		Displays:     dm,
	})
	defer ss.Close()

	// 1. Tier 1 (/app/) and Tier 2 (/legacy/) static bundles serve 200 on PublicHandler
	for _, path := range []string{"/app/", "/app/app.js", "/legacy/", "/legacy/app.js"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		ss.PublicHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || len(rec.Body.Bytes()) == 0 {
			t.Fatalf("Public GET %s = %d (%d bytes), want 200 non-empty", path, rec.Code, len(rec.Body.Bytes()))
		}
	}

	// 2. E-Ink endpoints require pairing + hud:view scope on PublicHandler
	for _, path := range []string{"/api/render/frame.png?page=ops_primary&palette=1bit", "/api/display?display_id=eink_01"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		ss.PublicHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("Unauthenticated GET %s = %d, want 401", path, rec.Code)
		}
	}

	// Issue paired token with hud:view
	if err := st.UpsertDevice(domain.Device{
		DeviceID:      "eink_dev_1",
		ClientTier:    "legacy",
		GrantedScopes: []domain.Scope{domain.ScopeHUDView},
	}); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}
	tok, _, err := sm.Issue("eink_dev_1", []domain.Scope{domain.ScopeHUDView}, time.Hour)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	// Paired GET /api/render/frame.png returns valid PNG <= 90KB
	req := httptest.NewRequest(http.MethodGet, "/api/render/frame.png?page=ops_primary&palette=1bit&orientation=landscape", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	ss.PublicHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Paired GET /api/render/frame.png = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Fatalf("Content-Type = %q, want image/png", ct)
	}
	if len(rec.Body.Bytes()) > render.MaxFrameBytes {
		t.Fatalf("PNG size %d exceeds MaxFrameBytes %d", len(rec.Body.Bytes()), render.MaxFrameBytes)
	}
	if _, err := png.Decode(bytes.NewReader(rec.Body.Bytes())); err != nil {
		t.Fatalf("invalid PNG response: %v", err)
	}

	// Paired GET /api/display returns 200 JSON
	req = httptest.NewRequest(http.MethodGet, "/api/display?display_id=eink_01", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	ss.PublicHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Paired GET /api/display = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// 3. Admin-only mutations (tier promotion & display schedule/lock/sleep/unlock)
	// MUST be 401 without secret on Admin and 404 on Public (Invariant 2).
	adminMutRoutes := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v1/devices/tier", `{"device_id":"eink_dev_1","client_tier":"modern"}`},
		{http.MethodPost, "/api/display/schedule", `{"display_id":"eink_01","schedules":[{"cron":"0 8 * * *","page_id":"ops_primary"}]}`},
		{http.MethodPost, "/api/display/lock/eink_01", `{}`},
		{http.MethodPost, "/api/display/sleep/eink_01", `{}`},
		{http.MethodPost, "/api/display/unlock/eink_01", `{}`},
	}
	for _, rt := range adminMutRoutes {
		req = httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body))
		rec = httptest.NewRecorder()
		ss.AdminHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("Admin %s %s without secret = %d, want 401", rt.method, rt.path, rec.Code)
		}

		req = httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body))
		rec = httptest.NewRecorder()
		ss.PublicHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("Public %s %s = %d, want 404 (Invariant 2)", rt.method, rt.path, rec.Code)
		}
	}

	// Admin tier promotion works with valid tier and rejects invalid tier
	req = httptest.NewRequest(http.MethodPost, "/api/v1/devices/tier", strings.NewReader(`{"device_id":"eink_dev_1","client_tier":"invalid_tier"}`))
	req.Header.Set(security.LaunchSecretHeader, secret)
	rec = httptest.NewRecorder()
	ss.AdminHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid tier promotion = %d, want 400", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/devices/tier", strings.NewReader(`{"device_id":"eink_dev_1","client_tier":"modern"}`))
	req.Header.Set(security.LaunchSecretHeader, secret)
	rec = httptest.NewRecorder()
	ss.AdminHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid tier promotion = %d %s, want 200", rec.Code, rec.Body.String())
	}
	dev, ok := st.Device("eink_dev_1")
	if !ok || dev.ClientTier != "modern" {
		t.Fatalf("persisted ClientTier = %q, want modern", dev.ClientTier)
	}

	// Admin display lock/sleep/unlock round-trip
	req = httptest.NewRequest(http.MethodPost, "/api/display/lock/eink_01", nil)
	req.Header.Set(security.LaunchSecretHeader, secret)
	rec = httptest.NewRecorder()
	ss.AdminHandler.ServeHTTP(rec, req)
	var lockRes map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &lockRes); rec.Code != http.StatusOK || err != nil || lockRes["status"] != "locked" {
		t.Fatalf("Admin lock = %d %s, want 200 locked", rec.Code, rec.Body.String())
	}
}
