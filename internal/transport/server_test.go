package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
)

func startTestServer(t *testing.T) (*Server, *security.LaunchSecret, func()) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.New(dir, 5)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	ms, err := store.OpenMetricStore(dir, 20)
	if err != nil {
		t.Fatalf("OpenMetricStore: %v", err)
	}
	esc, _, _, err := store.OpenSecretEscrow(dir)
	if err != nil {
		t.Fatalf("OpenSecretEscrow: %v", err)
	}
	id, err := security.LoadOrCreateIdentity(dir, nil)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity: %v", err)
	}
	sec, err := security.GenerateLaunchSecret(dir)
	if err != nil {
		t.Fatalf("GenerateLaunchSecret: %v", err)
	}
	signer, err := security.NewHMACSigner(esc.HMACKey())
	if err != nil {
		t.Fatalf("NewHMACSigner: %v", err)
	}
	hub := NewHub(64)
	srv := NewServer(Config{
		Version:         "test",
		AdminAddr:       "127.0.0.1:0",
		PublicAddr:      "127.0.0.1:0",
		AllowLegacyHTTP: true, // simplifies unit test HTTP client; TLS covered separately
		PingInterval:    2 * time.Second,
		PongTimeout:     1 * time.Second,
	}, st, ms, esc, id, sec, signer, hub)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Start(ctx)
	}()

	// Wait until both listeners report bound ephemeral addresses.
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if srv.AdminAddr() != "" && srv.PublicAddr() != "" {
			break
		}
		<-poll.C
	}
	if srv.AdminAddr() == "" || srv.PublicAddr() == "" {
		cancel()
		t.Fatal("server listeners failed to start")
	}

	cleanup := func() {
		cancel()
		<-done
		_ = ms.Close()
	}
	return srv, sec, cleanup
}

func TestIdleReadDeadlineFormula(t *testing.T) {
	t.Parallel()
	if got := IdleReadDeadline(15*time.Second, 10*time.Second); got != 25*time.Second {
		t.Fatalf("got %v, want 25s (ping_interval + pong_timeout)", got)
	}
}

func TestDualListenerIsolationAndScopes(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()
	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. Admin rejects missing/wrong launch secret.
	resp, err := client.Get(adminBase + "/admin/v1/status")
	if err != nil {
		t.Fatalf("admin status req: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without launch secret, got %d", resp.StatusCode)
	}

	req, _ := http.NewRequest("GET", adminBase+"/admin/v1/status", nil)
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("admin status auth req: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with launch secret, got %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		resp.Header.Get("X-Frame-Options") != "DENY" ||
		resp.Header.Get("Referrer-Policy") != "no-referrer" ||
		resp.Header.Get("Permissions-Policy") == "" ||
		!strings.Contains(resp.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("missing security headers: %v", resp.Header)
	}

	// 2. Public listener blocks unpaired requests AND never exposes admin/mcp routes.
	for _, p := range []string{"/admin/v1/status", "/mcp"} {
		r, err := client.Get(pubBase + p)
		if err != nil {
			t.Fatalf("pub %s: %v", p, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 on public %s, got %d", p, r.StatusCode)
		}
		if csp := r.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self';") || strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
			t.Fatalf("expected strict script-src 'self' CSP on public listener, got %q", csp)
		}
	}
	for _, p := range []string{"/api/v1/deck", "/api/v1/telemetry", "/api/v1/render/frame.png", "/api/v1/display"} {
		r, err := client.Get(pubBase + p)
		if err != nil {
			t.Fatalf("pub %s: %v", p, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 unpaired on public %s, got %d", p, r.StatusCode)
		}
	}

	// Rotate display token via Admin and verify /api/v1/display accepts it and rejects after revoke.
	req, _ = http.NewRequest("POST", adminBase+"/admin/v1/display-token/rotate", nil)
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("rotate display token: %v", err)
	}
	var dtRes struct {
		DisplayToken string `json:"displayToken"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&dtRes)
	resp.Body.Close()
	rDisp, _ := client.Get(pubBase + "/api/v1/display?displayToken=" + dtRes.DisplayToken)
	rDisp.Body.Close()
	if rDisp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/display with displayToken, got %d", rDisp.StatusCode)
	}
	req, _ = http.NewRequest("DELETE", adminBase+"/admin/v1/display-token", nil)
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rDel, _ := client.Do(req)
	rDel.Body.Close()
	rDisp2, _ := client.Get(pubBase + "/api/v1/display?displayToken=" + dtRes.DisplayToken)
	rDisp2.Body.Close()
	if rDisp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after displayToken revoke, got %d", rDisp2.StatusCode)
	}

	// 3. Open pairing window via Admin and pair first (owner) device requesting ops:admin.
	req, _ = http.NewRequest("POST", adminBase+"/admin/v1/pairing/open", bytes.NewReader([]byte(`{}`)))
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("open pairing: %v", err)
	}
	var openRes struct {
		PIN   string `json:"pin"`
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&openRes)
	resp.Body.Close()

	pairBody, _ := json.Marshal(map[string]any{
		"deviceName":      "Owner Desk",
		"pairToken":       openRes.Token,
		"requestedScopes": domain.AllScopes(),
	})
	resp, err = client.Post(pubBase+"/api/v1/pair/request", "application/json", bytes.NewReader(pairBody))
	if err != nil {
		t.Fatalf("owner pair: %v", err)
	}
	var owner security.PairResult
	_ = json.NewDecoder(resp.Body).Decode(&owner)
	resp.Body.Close()
	// QR auto-approve must NOT auto-grant high-risk scopes (ops:admin, terminal:pty, input:*).
	if !owner.Owner || len(owner.Scopes) != len(domain.DefaultOwnerSafeScopes()) {
		t.Fatalf("QR auto-approve violated safe scope cap: %+v", owner)
	}

	// Explicitly grant full scopes to owner via Loopback Admin.
	allJSON, _ := json.Marshal(map[string]any{"scopes": domain.AllScopes()})
	req, _ = http.NewRequest("POST", adminBase+"/admin/v1/devices/"+owner.DeviceID+"/scopes", bytes.NewReader(allJSON))
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rGrant, err := client.Do(req)
	if err != nil {
		t.Fatalf("grant owner scopes: %v", err)
	}
	rGrant.Body.Close()

	// Replay of the same QR token must fail with 401.
	rReplay, _ := client.Post(pubBase+"/api/v1/pair/request", "application/json", bytes.NewReader(pairBody))
	rReplay.Body.Close()
	if rReplay.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed QR token, got %d", rReplay.StatusCode)
	}

	// Open a fresh pairing window for the second (non-owner) device.
	req, _ = http.NewRequest("POST", adminBase+"/admin/v1/pairing/open", bytes.NewReader([]byte(`{}`)))
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("open pairing #2: %v", err)
	}
	var openRes2 struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&openRes2)
	resp.Body.Close()

	// 4. Second (non-owner) device MUST strictly default to hud:view + telemetry:read even when asking for all scopes.
	pairBody2, _ := json.Marshal(map[string]any{
		"deviceName":      "Guest Tablet",
		"pairToken":       openRes2.Token,
		"requestedScopes": domain.AllScopes(),
	})
	resp, err = client.Post(pubBase+"/api/v1/pair/request", "application/json", bytes.NewReader(pairBody2))
	if err != nil {
		t.Fatalf("guest pair: %v", err)
	}
	var guest security.PairResult
	_ = json.NewDecoder(resp.Body).Decode(&guest)
	resp.Body.Close()
	if guest.Owner || len(guest.Scopes) != 2 || guest.Scopes[0] != domain.ScopeHUDView || guest.Scopes[1] != domain.ScopeTelemetryRead {
		t.Fatalf("non-owner least-privilege violation: %+v", guest)
	}

	// 5. Guest calling PUT /api/v1/deck (ops:admin) must receive 403.
	req, _ = http.NewRequest("PUT", pubBase+"/api/v1/deck", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Authorization", "Bearer "+guest.LegacySessionToken)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("guest put deck: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for guest ops:admin, got %d", resp.StatusCode)
	}

	// 6. Owner calling PUT /api/v1/deck without ARMED interlock gets 403; armed succeeds.
	deckRaw, _ := json.Marshal(srv.store.GetDeck())
	req, _ = http.NewRequest("PUT", pubBase+"/api/v1/deck", bytes.NewReader(deckRaw))
	req.Header.Set("Authorization", "Bearer "+owner.Credential)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("owner unarmed put deck: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 unarmed ops:admin, got %d", resp.StatusCode)
	}

	req, _ = http.NewRequest("POST", pubBase+"/api/v1/interlock/arm", bytes.NewReader([]byte(`{"scope":"ops:admin"}`)))
	req.Header.Set("Authorization", "Bearer "+owner.Credential)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("arm: %v", err)
	}
	var armRes struct {
		ArmToken string `json:"armToken"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&armRes)
	resp.Body.Close()

	req, _ = http.NewRequest("PUT", pubBase+"/api/v1/deck", bytes.NewReader(deckRaw))
	req.Header.Set("Authorization", "Bearer "+owner.Credential)
	req.Header.Set(security.ArmTokenHeader, armRes.ArmToken)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("owner armed put deck: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 armed ops:admin, got %d", resp.StatusCode)
	}

	// Reusing the same single-use armToken must return 403.
	req, _ = http.NewRequest("PUT", pubBase+"/api/v1/deck", bytes.NewReader(deckRaw))
	req.Header.Set("Authorization", "Bearer "+owner.Credential)
	req.Header.Set(security.ArmTokenHeader, armRes.ArmToken)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("owner reused armToken put deck: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on reused armToken, got %d", resp.StatusCode)
	}

	// Cross-origin WebSocket upgrade must be rejected (403).
	wsURL := "ws://" + srv.PublicAddr() + "/api/v1/ws?token=" + guest.LegacySessionToken
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, badResp, badErr := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if badErr == nil || (badResp != nil && badResp.StatusCode != http.StatusForbidden) {
		t.Fatalf("expected cross-origin WS rejection (403), got resp=%v err=%v", badResp, badErr)
	}

	// 7. WebSocket + XHR poll + device revocation.
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	_, msg, err := conn.Read(ctx)
	if err != nil || !strings.Contains(string(msg), `"type":"hello"`) {
		t.Fatalf("expected hello frame, got %q err=%v", string(msg), err)
	}

	srv.Hub().Publish(Envelope{Type: "telemetry.snapshot", Payload: map[string]any{"cpu": 42}}, domain.ScopeTelemetryRead)
	_, msg, err = conn.Read(ctx)
	if err != nil || !strings.Contains(string(msg), `"cpu":42`) {
		t.Fatalf("expected telemetry frame, got %q err=%v", string(msg), err)
	}

	// XHR poll receives the published event.
	req, _ = http.NewRequest("GET", pubBase+"/api/v1/poll?since=0&timeout=100", nil)
	req.Header.Set("Authorization", "Bearer "+guest.LegacySessionToken)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	var pollRes struct {
		Seq    uint64     `json:"seq"`
		Events []Envelope `json:"events"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&pollRes)
	resp.Body.Close()
	if pollRes.Seq == 0 || len(pollRes.Events) == 0 {
		t.Fatalf("expected poll events, got %+v", pollRes)
	}

	// Revoking guest immediately invalidates HMAC legacy session token.
	req, _ = http.NewRequest("DELETE", adminBase+"/admin/v1/devices/"+guest.DeviceID, nil)
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("revoke: %v", err)
	}
	resp.Body.Close()

	req, _ = http.NewRequest("GET", pubBase+"/api/v1/deck", nil)
	req.Header.Set("Authorization", "Bearer "+guest.LegacySessionToken)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("post-revoke deck: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after revocation, got %d", resp.StatusCode)
	}
}

func TestAdminRefusesNonLoopbackBind(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, _ := store.New(dir, 2)
	ms, _ := store.OpenMetricStore(dir, 10)
	defer ms.Close()
	esc, _, _, _ := store.OpenSecretEscrow(dir)
	id, _ := security.LoadOrCreateIdentity(dir, nil)
	sec, _ := security.GenerateLaunchSecret(dir)
	signer, _ := security.NewHMACSigner(esc.HMACKey())
	srv := NewServer(Config{AdminAddr: "0.0.0.0:0", PublicAddr: "127.0.0.1:0"}, st, ms, esc, id, sec, signer, NewHub(8))
	if err := srv.Start(context.Background()); err == nil {
		t.Fatal("expected non-loopback admin bind to be rejected")
	}
}

func TestLegacyUserAgentAndHubPollScopeFilter(t *testing.T) {
	t.Parallel()
	cases := []struct {
		ua   string
		want bool
	}{
		{"Mozilla/5.0 (Linux; Android 4.4.2; Nexus 7 Build/KOT49H) AppleWebKit/537.36 Chrome/30.0.0.0 Safari/537.36", true},
		{"Mozilla/5.0 (iPad; CPU OS 9_3_5 like Mac OS X) AppleWebKit/601.1.46 Mobile/13G36 Safari/601.1", true},
		{"Mozilla/5.0 (iPad; CPU OS 12_5_7 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1", true},
		{"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36", false},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) Gecko/20100101 Firefox/132.0", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsLegacyUserAgent(tc.ua); got != tc.want {
			t.Errorf("IsLegacyUserAgent(%q) = %v, want %v", tc.ua, got, tc.want)
		}
	}

	hub := NewHub(16)
	hub.Publish(Envelope{Type: "custom.secret", Payload: "ops-only"}, domain.ScopeOpsAdmin)
	hub.Publish(Envelope{Type: "telemetry.snapshot", Payload: "cpu"}, domain.ScopeTelemetryRead)
	hub.Publish(Envelope{Type: "agent.status", Payload: "ok"}, domain.ScopeHUDView)

	_, hudOnly := hub.PollSince(context.Background(), 0, []domain.Scope{domain.ScopeHUDView}, 0)
	if len(hudOnly) != 1 || hudOnly[0].Type != "agent.status" {
		t.Fatalf("PollSince scope filter leaked events to hud:view client: %+v", hudOnly)
	}
}

func TestProfileProjectionApprovalsMirrorDisplaysAndAdminDeck(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()
	srv.OnMirrorDisplays = func() []string { return []string{"DP-1", "HDMI-A-1"} }
	srv.OnListApproval = func() any {
		return map[string]any{"approvals": []map[string]any{{"id": "ap1", "status": "pending"}}}
	}

	// Prepare deck with profile override (including hidden + zero span normalization).
	deck := srv.store.GetDeck()
	if len(deck.Pages) > 0 && len(deck.Pages[0].Widgets) >= 2 {
		deck.Pages[0].Widgets[0].ProfileOverrides = map[string]domain.GridPlacement{
			"phone": {Col: 0, Row: 0, ColSpan: 0, RowSpan: 0},
		}
		deck.Pages[0].Widgets[1].ProfileOverrides = map[string]domain.GridPlacement{
			"phone": {Hidden: true},
		}
		if err := srv.store.SaveDeck(deck); err != nil {
			t.Fatalf("SaveDeck: %v", err)
		}
	}
	origCount := len(srv.store.GetDeck().Pages[0].Widgets)

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}

	// Admin GET /admin/v1/deck requires launch secret and is blocked (404) on public listener.
	rNoSec, _ := client.Get(adminBase + "/admin/v1/deck")
	rNoSec.Body.Close()
	if rNoSec.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /admin/v1/deck without secret, got %d", rNoSec.StatusCode)
	}
	rPub, _ := client.Get(pubBase + "/admin/v1/deck")
	rPub.Body.Close()
	if rPub.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on public /admin/v1/deck, got %d", rPub.StatusCode)
	}
	reqDeck, _ := http.NewRequest("GET", adminBase+"/admin/v1/deck", nil)
	reqDeck.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rAdmDeck, err := client.Do(reqDeck)
	if err != nil || rAdmDeck.StatusCode != http.StatusOK {
		t.Fatalf("admin deck failed: %v %v", rAdmDeck, err)
	}
	rAdmDeck.Body.Close()

	// Admin UI renders new management controls.
	reqUI, _ := http.NewRequest("GET", adminBase+"/admin/v1/ui", nil)
	reqUI.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rUI, err := client.Do(reqUI)
	if err != nil || rUI.StatusCode != http.StatusOK {
		t.Fatalf("admin ui failed: %v %v", rUI, err)
	}
	var uiBuf bytes.Buffer
	_, _ = uiBuf.ReadFrom(rUI.Body)
	rUI.Body.Close()
	for _, needle := range []string{"pending-out", "backups-list", "plugins-list", "probes-list", "btn-export", "btn-probe-save"} {
		if !strings.Contains(uiBuf.String(), needle) {
			t.Fatalf("admin UI missing %q", needle)
		}
	}

	// Pair an owner device first, then a non-owner guest device (strictly hud:view + telemetry:read).
	openPair := func() string {
		reqOpen, _ := http.NewRequest("POST", adminBase+"/admin/v1/pairing/open", bytes.NewReader([]byte(`{}`)))
		reqOpen.Header.Set(security.LaunchSecretHeader, sec.Hex)
		rOpen, _ := client.Do(reqOpen)
		var openRes struct {
			Token string `json:"token"`
		}
		_ = json.NewDecoder(rOpen.Body).Decode(&openRes)
		rOpen.Body.Close()
		return openRes.Token
	}
	pair := func(name, tok string) security.PairResult {
		pairBody, _ := json.Marshal(map[string]any{"deviceName": name, "pairToken": tok})
		rPair, _ := client.Post(pubBase+"/api/v1/pair/request", "application/json", bytes.NewReader(pairBody))
		var out security.PairResult
		_ = json.NewDecoder(rPair.Body).Decode(&out)
		rPair.Body.Close()
		return out
	}
	_ = pair("Owner", openPair())
	dev := pair("Guest Phone", openPair())

	// GET /api/v1/deck?profile=phone omits hidden widget, normalizes 0-span to 1, and does NOT mutate store.
	reqProf, _ := http.NewRequest("GET", pubBase+"/api/v1/deck?profile=phone", nil)
	reqProf.Header.Set("Authorization", "Bearer "+dev.LegacySessionToken)
	rProf, err := client.Do(reqProf)
	if err != nil || rProf.StatusCode != http.StatusOK {
		t.Fatalf("profile deck failed: %v %v", rProf, err)
	}
	var proj domain.Deck
	_ = json.NewDecoder(rProf.Body).Decode(&proj)
	rProf.Body.Close()
	if len(proj.Pages[0].Widgets) != origCount-1 {
		t.Fatalf("expected %d projected widgets, got %d", origCount-1, len(proj.Pages[0].Widgets))
	}
	if proj.Pages[0].Widgets[0].ColSpan < 1 || proj.Pages[0].Widgets[0].RowSpan < 1 {
		t.Fatalf("expected zero span normalized to >= 1, got %+v", proj.Pages[0].Widgets[0])
	}
	if len(srv.store.GetDeck().Pages[0].Widgets) != origCount {
		t.Fatal("profile projection mutated canonical stored deck!")
	}

	// GET /api/v1/approvals succeeds with hud:view.
	reqApr, _ := http.NewRequest("GET", pubBase+"/api/v1/approvals", nil)
	reqApr.Header.Set("Authorization", "Bearer "+dev.LegacySessionToken)
	rApr, err := client.Do(reqApr)
	if err != nil || rApr.StatusCode != http.StatusOK {
		t.Fatalf("approvals endpoint failed: %v %v", rApr, err)
	}
	rApr.Body.Close()

	// GET /api/v1/mirror/displays denied (403) without mirror:view, allowed after grant.
	reqMD, _ := http.NewRequest("GET", pubBase+"/api/v1/mirror/displays", nil)
	reqMD.Header.Set("Authorization", "Bearer "+dev.LegacySessionToken)
	rMD, _ := client.Do(reqMD)
	rMD.Body.Close()
	if rMD.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on /api/v1/mirror/displays without scope, got %d", rMD.StatusCode)
	}
	grantJSON, _ := json.Marshal(map[string]any{"scopes": []domain.Scope{domain.ScopeHUDView, domain.ScopeMirrorView}})
	reqGrant, _ := http.NewRequest("POST", adminBase+"/admin/v1/devices/"+dev.DeviceID+"/scopes", bytes.NewReader(grantJSON))
	reqGrant.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rG, _ := client.Do(reqGrant)
	rG.Body.Close()
	reqMD2, _ := http.NewRequest("GET", pubBase+"/api/v1/mirror/displays", nil)
	reqMD2.Header.Set("Authorization", "Bearer "+dev.LegacySessionToken)
	rMD2, _ := client.Do(reqMD2)
	var mdOut struct {
		Displays []string `json:"displays"`
	}
	_ = json.NewDecoder(rMD2.Body).Decode(&mdOut)
	rMD2.Body.Close()
	if rMD2.StatusCode != http.StatusOK || len(mdOut.Displays) != 2 {
		t.Fatalf("expected 200 with 2 displays, got code=%d out=%+v", rMD2.StatusCode, mdOut)
	}
}

func TestErrorCodesETagIfMatchAndIdempotency(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()
	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. Consistent JSON error envelope with machine-readable code.
	r401, err := client.Get(adminBase + "/admin/v1/status")
	if err != nil {
		t.Fatalf("admin 401 req: %v", err)
	}
	var errBody map[string]string
	_ = json.NewDecoder(r401.Body).Decode(&errBody)
	r401.Body.Close()
	if r401.StatusCode != http.StatusUnauthorized || !strings.Contains(r401.Header.Get("Content-Type"), "application/json") || errBody["code"] == "" || errBody["error"] == "" {
		t.Fatalf("unexpected error envelope: status=%d ct=%q body=%+v", r401.StatusCode, r401.Header.Get("Content-Type"), errBody)
	}

	// 2. Optimistic concurrency via ETag / If-Match on /admin/v1/deck.
	reqGet, _ := http.NewRequest("GET", adminBase+"/admin/v1/deck", nil)
	reqGet.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rGet, err := client.Do(reqGet)
	if err != nil || rGet.StatusCode != http.StatusOK {
		t.Fatalf("get admin deck: %v %v", rGet, err)
	}
	etag := rGet.Header.Get("ETag")
	deckRaw := new(bytes.Buffer)
	_, _ = deckRaw.ReadFrom(rGet.Body)
	rGet.Body.Close()
	if etag == "" {
		t.Fatal("expected ETag header on GET /admin/v1/deck")
	}

	// Stale If-Match returns 412 PRECONDITION_FAILED.
	reqBad, _ := http.NewRequest("POST", adminBase+"/admin/v1/deck", bytes.NewReader(deckRaw.Bytes()))
	reqBad.Header.Set(security.LaunchSecretHeader, sec.Hex)
	reqBad.Header.Set("If-Match", `"deck-0000000000000000"`)
	rBad, _ := client.Do(reqBad)
	var preErr map[string]string
	_ = json.NewDecoder(rBad.Body).Decode(&preErr)
	rBad.Body.Close()
	if rBad.StatusCode != http.StatusPreconditionFailed || preErr["code"] != "PRECONDITION_FAILED" {
		t.Fatalf("expected 412 PRECONDITION_FAILED, got %d %+v", rBad.StatusCode, preErr)
	}

	// Matching If-Match succeeds.
	reqOK, _ := http.NewRequest("POST", adminBase+"/admin/v1/deck", bytes.NewReader(deckRaw.Bytes()))
	reqOK.Header.Set(security.LaunchSecretHeader, sec.Hex)
	reqOK.Header.Set("If-Match", etag)
	rOK, _ := client.Do(reqOK)
	rOK.Body.Close()
	if rOK.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with matching If-Match, got %d", rOK.StatusCode)
	}

	// 3. Idempotency-Key on POST /admin/v1/backups/create.
	bkpReq := func(key string) (*http.Response, []byte) {
		req, _ := http.NewRequest("POST", adminBase+"/admin/v1/backups/create", nil)
		req.Header.Set(security.LaunchSecretHeader, sec.Hex)
		if key != "" {
			req.Header.Set(IdempotencyKeyHeader, key)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("backup req: %v", err)
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		resp.Body.Close()
		return resp, buf.Bytes()
	}
	rB1, bodyB1 := bkpReq("bkp-key-1")
	rB2, bodyB2 := bkpReq("bkp-key-1")
	if rB1.StatusCode != http.StatusOK || rB2.StatusCode != http.StatusOK || rB2.Header.Get("Idempotency-Replayed") != "true" || !bytes.Equal(bytes.TrimSpace(bodyB1), bytes.TrimSpace(bodyB2)) {
		t.Fatalf("backup idempotency replay failed: s1=%d s2=%d replay=%q", rB1.StatusCode, rB2.StatusCode, rB2.Header.Get("Idempotency-Replayed"))
	}

	// 4. Idempotency-Key on POST /api/v1/notes (replay + 422 payload mismatch + atomic in-flight 409).
	reqOpen, _ := http.NewRequest("POST", adminBase+"/admin/v1/pairing/open", bytes.NewReader([]byte(`{}`)))
	reqOpen.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rOpen, _ := client.Do(reqOpen)
	var openRes struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(rOpen.Body).Decode(&openRes)
	rOpen.Body.Close()
	pairBody, _ := json.Marshal(map[string]any{"deviceName": "Owner", "pairToken": openRes.Token})
	rPair, _ := client.Post(pubBase+"/api/v1/pair/request", "application/json", bytes.NewReader(pairBody))
	var dev security.PairResult
	_ = json.NewDecoder(rPair.Body).Decode(&dev)
	rPair.Body.Close()

	noteReq := func(key, payload string) (*http.Response, []byte) {
		req, _ := http.NewRequest("POST", pubBase+"/api/v1/notes", strings.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+dev.LegacySessionToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(IdempotencyKeyHeader, key)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("note req: %v", err)
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		resp.Body.Close()
		return resp, buf.Bytes()
	}
	rN1, bodyN1 := noteReq("note-k1", `{"text":"alpha"}`)
	rN2, bodyN2 := noteReq("note-k1", `{"text":"alpha"}`)
	if rN1.StatusCode != http.StatusOK || rN2.StatusCode != http.StatusOK || rN2.Header.Get("Idempotency-Replayed") != "true" || !bytes.Equal(bytes.TrimSpace(bodyN1), bytes.TrimSpace(bodyN2)) {
		t.Fatalf("note idempotency replay failed: s1=%d s2=%d replay=%q", rN1.StatusCode, rN2.StatusCode, rN2.Header.Get("Idempotency-Replayed"))
	}
	rN3, bodyN3 := noteReq("note-k1", `{"text":"beta"}`)
	if rN3.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(bodyN3), "IDEMPOTENCY_KEY_REUSED") {
		t.Fatalf("expected 422 IDEMPOTENCY_KEY_REUSED, got %d %s", rN3.StatusCode, string(bodyN3))
	}

	// Oversized key rejected with 400.
	rLong, _ := noteReq(strings.Repeat("x", 129), `{"text":"ok"}`)
	if rLong.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on oversized Idempotency-Key, got %d", rLong.StatusCode)
	}

	// Atomic in-flight conflict check + release compaction + control-char key rejection + in-flight eviction guard.
	if _, ok := normalizeIdempotencyKey("bad\nkey"); ok {
		t.Fatal("expected control character in Idempotency-Key to be rejected")
	}
	is := newIdempotencyStore()
	is.maxSize = 1
	st1, _, _ := is.claim("k-flight", "h1")
	st2, _, _ := is.claim("k-flight", "h1")
	st3, _, _ := is.claim("k-other", "h2")
	if st1 != idemNew || st2 != idemInFlight || st3 != idemInFlight {
		t.Fatalf("expected idemNew/idemInFlight/idemInFlight, got %v %v %v", st1, st2, st3)
	}
	is.release("k-flight")
	if len(is.order) != 0 {
		t.Fatalf("expected release to compact order slice, got %v", is.order)
	}
}
