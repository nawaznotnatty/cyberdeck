package transport

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/plugins"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/mirror"
	"github.com/nawaznotnatty/cyberdeck/internal/providers/streamdeck"
	"github.com/pion/webrtc/v4"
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

func testPairDevice(t *testing.T, client *http.Client, adminBase, pubBase, secret, name string, scopes []domain.Scope) security.PairResult {
	t.Helper()
	reqOpen, _ := http.NewRequest("POST", adminBase+"/admin/v1/pairing/open", bytes.NewReader([]byte(`{}`)))
	reqOpen.Header.Set(security.LaunchSecretHeader, secret)
	rOpen, err := client.Do(reqOpen)
	if err != nil {
		t.Fatalf("open pairing: %v", err)
	}
	var openRes struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(rOpen.Body).Decode(&openRes)
	rOpen.Body.Close()

	pairBody, _ := json.Marshal(map[string]any{"deviceName": name, "pairToken": openRes.Token})
	rPair, err := client.Post(pubBase+"/api/v1/pair/request", "application/json", bytes.NewReader(pairBody))
	if err != nil {
		t.Fatalf("pair request: %v", err)
	}
	var out security.PairResult
	_ = json.NewDecoder(rPair.Body).Decode(&out)
	rPair.Body.Close()

	if len(scopes) > 0 {
		grantJSON, _ := json.Marshal(map[string]any{"scopes": scopes})
		reqGrant, _ := http.NewRequest("POST", adminBase+"/admin/v1/devices/"+out.DeviceID+"/scopes", bytes.NewReader(grantJSON))
		reqGrant.Header.Set(security.LaunchSecretHeader, secret)
		rGrant, err := client.Do(reqGrant)
		if err != nil {
			t.Fatalf("grant scopes: %v", err)
		}
		rGrant.Body.Close()
		if rGrant.StatusCode != http.StatusOK {
			t.Fatalf("grant scopes status=%d", rGrant.StatusCode)
		}
		out.Scopes = scopes
	}
	return out
}

func testArmScope(t *testing.T, client *http.Client, pubBase, token string, scope domain.Scope) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"scope": scope})
	req, _ := http.NewRequest("POST", pubBase+"/api/v1/interlock/arm", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("arm scope: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("arm status=%d", resp.StatusCode)
	}
	var res struct {
		ArmToken string `json:"armToken"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&res)
	return res.ArmToken
}

type fakeTestMirrorProvider struct{}

func (f *fakeTestMirrorProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "fake-mirror"}
}

func (f *fakeTestMirrorProvider) CaptureJPEG(_ context.Context, _, _ int) ([]byte, error) {
	return []byte{0xFF, 0xD8, 0xFF, 0xD9}, nil
}

func (f *fakeTestMirrorProvider) Displays() []string { return []string{"TEST-0"} }

func buildTestStreamDeckZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	rootManifest := map[string]any{
		"Name": "Creator Studio",
		"Pages": map[string]any{
			"Current": "page-1",
			"Pages":   []string{"page-1"},
		},
	}
	rb, _ := json.Marshal(rootManifest)
	wRoot, _ := zw.Create("CreatorStudio.sdProfile/manifest.json")
	_, _ = wRoot.Write(rb)

	pageManifest := map[string]any{
		"Name": "Main Studio",
		"Controllers": []map[string]any{
			{
				"Type": "Keypad",
				"Actions": map[string]any{
					"0,0": map[string]any{
						"Name": "Play",
						"UUID": "com.elgato.streamdeck.system.multimedia",
						"States": []map[string]any{
							{"Title": "PLAY", "Image": "Images/play.png"},
						},
					},
				},
			},
		},
	}
	pb, _ := json.Marshal(pageManifest)
	wPage, _ := zw.Create("CreatorStudio.sdProfile/Profiles/page-1/manifest.json")
	_, _ = wPage.Write(pb)

	var imgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(1, 1, color.RGBA{R: 0xD7, G: 0x19, B: 0x21, A: 0xFF})
	_ = png.Encode(&imgBuf, img)
	wIcon, _ := zw.Create("CreatorStudio.sdProfile/Profiles/page-1/Images/play.png")
	_, _ = wIcon.Write(imgBuf.Bytes())

	wExe, _ := zw.Create("CreatorStudio.sdProfile/helper.py")
	_, _ = wExe.Write([]byte("print('ignored')"))

	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestWebRTCMirrorOfferRouteAndFallback(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 10 * time.Second}

	_ = testPairDevice(t, client, adminBase, pubBase, sec.Hex, "Owner", domain.AllScopes())
	guest := testPairDevice(t, client, adminBase, pubBase, sec.Hex, "Guest", nil)
	viewer := testPairDevice(t, client, adminBase, pubBase, sec.Hex, "Viewer", []domain.Scope{domain.ScopeHUDView, domain.ScopeMirrorView})

	// 1. Guest without mirror:view -> 403.
	req403, _ := http.NewRequest("POST", pubBase+"/api/v1/mirror/webrtc/offer", strings.NewReader(`{"type":"offer","sdp":"v=0"}`))
	req403.Header.Set("Authorization", "Bearer "+guest.LegacySessionToken)
	r403, _ := client.Do(req403)
	r403.Body.Close()
	if r403.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without mirror:view, got %d", r403.StatusCode)
	}

	// 2. Unwired OnMirrorOffer -> 501 NOT_IMPLEMENTED.
	req501, _ := http.NewRequest("POST", pubBase+"/api/v1/mirror/webrtc/offer", strings.NewReader(`{"type":"offer","sdp":"v=0"}`))
	req501.Header.Set("Authorization", "Bearer "+viewer.Credential)
	r501, _ := client.Do(req501)
	var err501 map[string]string
	_ = json.NewDecoder(r501.Body).Decode(&err501)
	r501.Body.Close()
	if r501.StatusCode != http.StatusNotImplemented || err501["code"] != "NOT_IMPLEMENTED" {
		t.Fatalf("expected 501 NOT_IMPLEMENTED, got %d %+v", r501.StatusCode, err501)
	}

	// 3. Wire WebRTCManager -> capabilities advertises webrtc, validation 400, valid SDP 200, capacity 503.
	mgr := mirror.NewWebRTCManager(&fakeTestMirrorProvider{}, nil)
	defer mgr.Close()
	srv.OnMirrorOffer = mgr.HandleOffer

	reqCap, _ := http.NewRequest("GET", pubBase+"/api/v1/capabilities", nil)
	reqCap.Header.Set("Authorization", "Bearer "+viewer.Credential)
	rCap, _ := client.Do(reqCap)
	var capMan domain.CapabilityManifest
	_ = json.NewDecoder(rCap.Body).Decode(&capMan)
	rCap.Body.Close()
	if _, ok := capMan.Providers["webrtc"]; !ok {
		t.Fatalf("expected capabilities.providers.webrtc to be populated, got %+v", capMan.Providers)
	}

	// Validation error -> 400.
	reqBad, _ := http.NewRequest("POST", pubBase+"/api/v1/mirror/webrtc/offer", strings.NewReader(`{"type":"offer","sdp":""}`))
	reqBad.Header.Set("Authorization", "Bearer "+viewer.Credential)
	rBad, _ := client.Do(reqBad)
	rBad.Body.Close()
	if rBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on empty sdp, got %d", rBad.StatusCode)
	}

	// Real pion/webrtc offer/answer exchange over HTTP.
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(mirror.NewWebRTCSettingEngine())).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatalf("client NewPeerConnection: %v", err)
	}
	defer pc.Close()
	if _, err := pc.CreateDataChannel(mirror.WebRTCDataChannelLabel, nil); err != nil {
		t.Fatalf("CreateDataChannel: %v", err)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatalf("CreateOffer: %v", err)
	}
	gather := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatalf("SetLocalDescription: %v", err)
	}
	<-gather

	offerBody, _ := json.Marshal(mirror.WebRTCOfferRequest{
		Type: "offer",
		SDP:  pc.LocalDescription().SDP,
		W:    640,
		FPS:  5,
		Q:    60,
	})
	reqOK, _ := http.NewRequest("POST", pubBase+"/api/v1/mirror/webrtc/offer", bytes.NewReader(offerBody))
	reqOK.Header.Set("Authorization", "Bearer "+viewer.Credential)
	reqOK.Header.Set("Content-Type", "application/json")
	rOK, err := client.Do(reqOK)
	if err != nil {
		t.Fatalf("offer request: %v", err)
	}
	var ans mirror.WebRTCAnswerResponse
	_ = json.NewDecoder(rOK.Body).Decode(&ans)
	rOK.Body.Close()
	if rOK.StatusCode != http.StatusOK || ans.Type != "answer" || ans.SDP == "" || ans.Channel != mirror.WebRTCDataChannelLabel {
		t.Fatalf("unexpected webrtc answer: status=%d ans=%+v", rOK.StatusCode, ans)
	}

	// Capacity error -> 503 WEBRTC_CAPACITY_REACHED.
	srv.OnMirrorOffer = func(_ context.Context, _ mirror.WebRTCOfferRequest) (mirror.WebRTCAnswerResponse, error) {
		return mirror.WebRTCAnswerResponse{}, mirror.ErrWebRTCCapacity
	}
	req503, _ := http.NewRequest("POST", pubBase+"/api/v1/mirror/webrtc/offer", bytes.NewReader(offerBody))
	req503.Header.Set("Authorization", "Bearer "+viewer.Credential)
	r503, _ := client.Do(req503)
	var err503 map[string]string
	_ = json.NewDecoder(r503.Body).Decode(&err503)
	r503.Body.Close()
	if r503.StatusCode != http.StatusServiceUnavailable || err503["code"] != "WEBRTC_CAPACITY_REACHED" {
		t.Fatalf("expected 503 WEBRTC_CAPACITY_REACHED, got %d %+v", r503.StatusCode, err503)
	}
}

func TestTemplatesAudioProfilesStreamDeckAndIcons(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}

	owner := testPairDevice(t, client, adminBase, pubBase, sec.Hex, "Owner", domain.AllScopes())
	guest := testPairDevice(t, client, adminBase, pubBase, sec.Hex, "Guest", nil)

	// --- 1. Templates ---
	reqTpls, _ := http.NewRequest("GET", pubBase+"/api/v1/templates", nil)
	reqTpls.Header.Set("Authorization", "Bearer "+guest.LegacySessionToken)
	rTpls, _ := client.Do(reqTpls)
	var tplResp struct {
		Templates []domain.StarterTemplate `json:"templates"`
	}
	_ = json.NewDecoder(rTpls.Body).Decode(&tplResp)
	rTpls.Body.Close()
	if rTpls.StatusCode != http.StatusOK || len(tplResp.Templates) != 4 {
		t.Fatalf("expected 4 starter templates, got status=%d len=%d", rTpls.StatusCode, len(tplResp.Templates))
	}

	// Unarmed template apply -> 403.
	reqUnarmed, _ := http.NewRequest("POST", pubBase+"/api/v1/deck/templates/apply", strings.NewReader(`{"templateId":"obs-broadcast","mode":"merge"}`))
	reqUnarmed.Header.Set("Authorization", "Bearer "+owner.Credential)
	rUnarmed, _ := client.Do(reqUnarmed)
	rUnarmed.Body.Close()
	if rUnarmed.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 unarmed template apply, got %d", rUnarmed.StatusCode)
	}

	// Stale If-Match -> 412 PRECONDITION_FAILED.
	arm1 := testArmScope(t, client, pubBase, owner.Credential, domain.ScopeOpsAdmin)
	req412, _ := http.NewRequest("POST", pubBase+"/api/v1/deck/templates/apply", strings.NewReader(`{"templateId":"obs-broadcast","mode":"merge"}`))
	req412.Header.Set("Authorization", "Bearer "+owner.Credential)
	req412.Header.Set(security.ArmTokenHeader, arm1)
	req412.Header.Set("If-Match", `"deck-0000000000000000"`)
	r412, _ := client.Do(req412)
	var err412 map[string]string
	_ = json.NewDecoder(r412.Body).Decode(&err412)
	r412.Body.Close()
	if r412.StatusCode != http.StatusPreconditionFailed || err412["code"] != "PRECONDITION_FAILED" {
		t.Fatalf("expected 412 PRECONDITION_FAILED, got %d %+v", r412.StatusCode, err412)
	}

	// Replace without confirmOverwrite -> 409 TEMPLATE_OVERWRITE_CONFIRM_REQUIRED.
	arm2 := testArmScope(t, client, pubBase, owner.Credential, domain.ScopeOpsAdmin)
	req409, _ := http.NewRequest("POST", pubBase+"/api/v1/deck/templates/apply", strings.NewReader(`{"templateId":"obs-broadcast","mode":"replace"}`))
	req409.Header.Set("Authorization", "Bearer "+owner.Credential)
	req409.Header.Set(security.ArmTokenHeader, arm2)
	r409, _ := client.Do(req409)
	var err409 map[string]string
	_ = json.NewDecoder(r409.Body).Decode(&err409)
	r409.Body.Close()
	if r409.StatusCode != http.StatusConflict || err409["code"] != "TEMPLATE_OVERWRITE_CONFIRM_REQUIRED" {
		t.Fatalf("expected 409 TEMPLATE_OVERWRITE_CONFIRM_REQUIRED, got %d %+v", r409.StatusCode, err409)
	}

	// Merge with matching If-Match + ARMED -> 200 OK, ETag set, deck.updated published.
	origETag := DeckETag(srv.store.GetDeck())
	origPages := len(srv.store.GetDeck().Pages)
	arm3 := testArmScope(t, client, pubBase, owner.Credential, domain.ScopeOpsAdmin)
	reqMerge, _ := http.NewRequest("POST", pubBase+"/api/v1/deck/templates/apply", strings.NewReader(`{"templateId":"obs-broadcast","mode":"merge"}`))
	reqMerge.Header.Set("Authorization", "Bearer "+owner.Credential)
	reqMerge.Header.Set(security.ArmTokenHeader, arm3)
	reqMerge.Header.Set("If-Match", origETag)
	rMerge, _ := client.Do(reqMerge)
	var mergeRes TemplateApplyResponse
	_ = json.NewDecoder(rMerge.Body).Decode(&mergeRes)
	rMerge.Body.Close()
	if rMerge.StatusCode != http.StatusOK || rMerge.Header.Get("ETag") == "" || len(mergeRes.Deck.Pages) <= origPages {
		t.Fatalf("expected 200 merge with more pages, got status=%d pages=%d etag=%q", rMerge.StatusCode, len(mergeRes.Deck.Pages), rMerge.Header.Get("ETag"))
	}

	// Verify deck.updated event published to hub.
	_, polled := srv.Hub().PollSince(context.Background(), 0, []domain.Scope{domain.ScopeHUDView}, 0)
	foundDeckUpdated := false
	for _, ev := range polled {
		if ev.Type == "deck.updated" {
			foundDeckUpdated = true
			break
		}
	}
	if !foundDeckUpdated {
		t.Fatalf("expected deck.updated event in hub, got %+v", polled)
	}

	// Replace with confirmOverwrite=true via Admin endpoint creates rolling backup and replaces deck.
	reqAdmTpl, _ := http.NewRequest("POST", adminBase+"/admin/v1/templates/apply", strings.NewReader(`{"templateId":"ai-coding-fleet","mode":"replace","confirmOverwrite":true}`))
	reqAdmTpl.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rAdmTpl, _ := client.Do(reqAdmTpl)
	var admTplRes TemplateApplyResponse
	_ = json.NewDecoder(rAdmTpl.Body).Decode(&admTplRes)
	rAdmTpl.Body.Close()
	if rAdmTpl.StatusCode != http.StatusOK || admTplRes.Backup == nil || admTplRes.Deck.Name != "AI Coding Fleet" {
		t.Fatalf("expected 200 admin replace with backup, got status=%d res=%+v", rAdmTpl.StatusCode, admTplRes)
	}

	// --- 2. Audio Profiles ---
	reqAPList, _ := http.NewRequest("GET", pubBase+"/api/v1/audio/profiles", nil)
	reqAPList.Header.Set("Authorization", "Bearer "+guest.LegacySessionToken)
	rAPList, _ := client.Do(reqAPList)
	var apListRes struct {
		Profiles []domain.AudioRoutingProfile `json:"profiles"`
	}
	_ = json.NewDecoder(rAPList.Body).Decode(&apListRes)
	rAPList.Body.Close()
	if rAPList.StatusCode != http.StatusOK || len(apListRes.Profiles) < 3 {
		t.Fatalf("expected 200 with default audio profiles, got %d %+v", rAPList.StatusCode, apListRes)
	}

	// Guest lacks audio:write -> 403 on PUT/POST/DELETE.
	reqAPForbid, _ := http.NewRequest("PUT", pubBase+"/api/v1/audio/profiles/gaming", strings.NewReader(`{"name":"Gaming","masterVolume":0.6}`))
	reqAPForbid.Header.Set("Authorization", "Bearer "+guest.LegacySessionToken)
	rAPForbid, _ := client.Do(reqAPForbid)
	rAPForbid.Body.Close()
	if rAPForbid.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 guest audio profile PUT, got %d", rAPForbid.StatusCode)
	}

	// Owner PUT / POST snapshot / POST apply / DELETE.
	reqAPPut, _ := http.NewRequest("PUT", pubBase+"/api/v1/audio/profiles/gaming", strings.NewReader(`{"name":"Gaming","masterVolume":0.65,"masterMuted":false}`))
	reqAPPut.Header.Set("Authorization", "Bearer "+owner.Credential)
	rAPPut, _ := client.Do(reqAPPut)
	rAPPut.Body.Close()
	if rAPPut.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 PUT audio profile, got %d", rAPPut.StatusCode)
	}

	srv.OnSaveAudioProfile = func(_ context.Context, id, name, _ string, _ *domain.AudioRoutingProfile) (domain.AudioRoutingProfile, int, error) {
		return domain.AudioRoutingProfile{ID: id, Name: name, MasterVolume: 0.5}, http.StatusOK, nil
	}
	srv.OnApplyAudioProfile = func(_ context.Context, _, profileID string) (any, int, error) {
		return map[string]any{"profileId": profileID, "audioState": providers.AudioState{MasterVolume: 0.65}, "warnings": []string{}}, http.StatusOK, nil
	}
	reqAPSnap, _ := http.NewRequest("POST", pubBase+"/api/v1/audio/profiles/custom/snapshot", strings.NewReader(`{"name":"Custom"}`))
	reqAPSnap.Header.Set("Authorization", "Bearer "+owner.Credential)
	rAPSnap, _ := client.Do(reqAPSnap)
	rAPSnap.Body.Close()
	if rAPSnap.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 POST snapshot, got %d", rAPSnap.StatusCode)
	}

	reqAPApply, _ := http.NewRequest("POST", pubBase+"/api/v1/audio/profiles/gaming/apply", nil)
	reqAPApply.Header.Set("Authorization", "Bearer "+owner.Credential)
	rAPApply, _ := client.Do(reqAPApply)
	rAPApply.Body.Close()
	if rAPApply.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 POST apply, got %d", rAPApply.StatusCode)
	}

	reqAPDel, _ := http.NewRequest("DELETE", pubBase+"/api/v1/audio/profiles/gaming", nil)
	reqAPDel.Header.Set("Authorization", "Bearer "+owner.Credential)
	rAPDel, _ := client.Do(reqAPDel)
	rAPDel.Body.Close()
	if rAPDel.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 DELETE audio profile, got %d", rAPDel.StatusCode)
	}

	// --- 3. Stream Deck HID, Marketplace Import & Icon Serving ---
	var gotBrightness int
	srv.OnListStreamDeckDevices = func() ([]streamdeck.DeviceInfo, providers.CapabilityInfo) {
		return []streamdeck.DeviceInfo{{Path: "/dev/hidraw9", VendorID: streamdeck.ElgatoVID, ProductID: streamdeck.PIDMK2, ProductName: "MK.2"}},
			providers.CapabilityInfo{Available: true, Backend: "synthetic-hid", Detail: "1 device"}
	}
	srv.OnSetStreamDeckBrightness = func(_ string, pct int) error {
		gotBrightness = pct
		return nil
	}

	reqSDDevs, _ := http.NewRequest("GET", pubBase+"/api/v1/streamdeck/devices", nil)
	reqSDDevs.Header.Set("Authorization", "Bearer "+guest.LegacySessionToken)
	rSDDevs, _ := client.Do(reqSDDevs)
	var sdDevsRes struct {
		Devices []streamdeck.DeviceInfo `json:"devices"`
	}
	_ = json.NewDecoder(rSDDevs.Body).Decode(&sdDevsRes)
	rSDDevs.Body.Close()
	if rSDDevs.StatusCode != http.StatusOK || len(sdDevsRes.Devices) != 1 {
		t.Fatalf("expected 1 streamdeck device, got %d %+v", rSDDevs.StatusCode, sdDevsRes)
	}

	reqSDBright403, _ := http.NewRequest("POST", pubBase+"/api/v1/streamdeck/brightness", strings.NewReader(`{"brightness":75}`))
	reqSDBright403.Header.Set("Authorization", "Bearer "+guest.LegacySessionToken)
	rSDBright403, _ := client.Do(reqSDBright403)
	rSDBright403.Body.Close()
	if rSDBright403.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 guest brightness, got %d", rSDBright403.StatusCode)
	}

	reqSDBright, _ := http.NewRequest("POST", pubBase+"/api/v1/streamdeck/brightness", strings.NewReader(`{"brightness":75}`))
	reqSDBright.Header.Set("Authorization", "Bearer "+owner.Credential)
	rSDBright, _ := client.Do(reqSDBright)
	rSDBright.Body.Close()
	if rSDBright.StatusCode != http.StatusOK || gotBrightness != 75 {
		t.Fatalf("expected 200 brightness=75, got status=%d b=%d", rSDBright.StatusCode, gotBrightness)
	}

	// Import .streamDeckProfile via multipart/form-data with ARMED interlock.
	zipBytes := buildTestStreamDeckZip(t)
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, _ := mw.CreateFormFile("file", "CreatorStudio.streamDeckProfile")
	_, _ = fw.Write(zipBytes)
	_ = mw.WriteField("mode", "merge")
	_ = mw.Close()

	arm4 := testArmScope(t, client, pubBase, owner.Credential, domain.ScopeOpsAdmin)
	reqImp, _ := http.NewRequest("POST", pubBase+"/api/v1/deck/import/streamdeck", &mpBuf)
	reqImp.Header.Set("Authorization", "Bearer "+owner.Credential)
	reqImp.Header.Set(security.ArmTokenHeader, arm4)
	reqImp.Header.Set("Content-Type", mw.FormDataContentType())
	rImp, err := client.Do(reqImp)
	if err != nil {
		t.Fatalf("import streamdeck: %v", err)
	}
	var impRes StreamDeckImportResponse
	_ = json.NewDecoder(rImp.Body).Decode(&impRes)
	rImp.Body.Close()
	if rImp.StatusCode != http.StatusOK || impRes.Report.IconsImported != 1 || len(impRes.Report.Warnings) != 1 {
		t.Fatalf("unexpected import response: status=%d res=%+v", rImp.StatusCode, impRes)
	}

	// Serve extracted icon via requireScopeQuery (?token=).
	iconURL := pubBase + "/api/v1/icons/" + impRes.Report.PackSlug + "/play.png?token=" + guest.LegacySessionToken
	rIcon, err := client.Get(iconURL)
	if err != nil {
		t.Fatalf("get icon: %v", err)
	}
	iconBody, _ := io.ReadAll(rIcon.Body)
	rIcon.Body.Close()
	if rIcon.StatusCode != http.StatusOK || rIcon.Header.Get("Content-Type") != "image/png" ||
		rIcon.Header.Get("X-Content-Type-Options") != "nosniff" ||
		rIcon.Header.Get("Content-Security-Policy") != "default-src 'none'; sandbox" || len(iconBody) == 0 {
		t.Fatalf("unexpected icon response: status=%d headers=%v len=%d", rIcon.StatusCode, rIcon.Header, len(iconBody))
	}

	// Icon traversal attempt rejected.
	rTrav, _ := client.Get(pubBase + "/api/v1/icons/" + impRes.Report.PackSlug + "/.hidden.png?token=" + guest.LegacySessionToken)
	rTrav.Body.Close()
	if rTrav.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on dotfile icon request, got %d", rTrav.StatusCode)
	}
}

func TestAdminPluginKeysAndTRMLFirmwareOTA(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}

	// --- 1. Trusted Plugin Keys & Ed25519 Verification ---
	tks, err := plugins.NewTrustedKeyStore(srv.store.Dir())
	if err != nil {
		t.Fatalf("NewTrustedKeyStore: %v", err)
	}
	ph := plugins.NewHost(false)
	defer ph.Close()
	ph.SetTrustedKeys(tks)
	srv.MountPluginAndMCP(nil, ph.Handler())
	srv.OnListPluginKeys = tks.List
	srv.OnAddPluginKey = tks.Add
	srv.OnRemovePluginKey = tks.Remove
	srv.OnListPlugins = func() any {
		return map[string]any{"plugins": ph.List(), "safeMode": ph.SafeMode()}
	}

	// Public listener must return 404 on /admin/v1/plugins/keys.
	rPub404, _ := client.Get(pubBase + "/admin/v1/plugins/keys")
	rPub404.Body.Close()
	if rPub404.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on public /admin/v1/plugins/keys, got %d", rPub404.StatusCode)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	addKeyBody, _ := json.Marshal(map[string]string{"label": "CI Signer", "publicKey": pubB64})
	reqAddKey, _ := http.NewRequest("POST", adminBase+"/admin/v1/plugins/keys", bytes.NewReader(addKeyBody))
	reqAddKey.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rAddKey, _ := client.Do(reqAddKey)
	var addedKey plugins.TrustedKey
	_ = json.NewDecoder(rAddKey.Body).Decode(&addedKey)
	rAddKey.Body.Close()
	if rAddKey.StatusCode != http.StatusOK || addedKey.KeyID == "" {
		t.Fatalf("expected 200 adding trusted key, got %d %+v", rAddKey.StatusCode, addedKey)
	}

	// Register a signed plugin via /plugin/v1/register on admin listener.
	manifest := plugins.Manifest{
		ID:          "com.test.signed",
		Name:        "Signed Plugin",
		Version:     "1.0.0",
		MinProtocol: plugins.ProtocolVersion,
		Actions:     []string{"ping"},
	}
	if err := plugins.SignManifest(priv, &manifest); err != nil {
		t.Fatalf("SignManifest: %v", err)
	}
	manBytes, _ := json.Marshal(manifest)
	reqReg, _ := http.NewRequest("POST", adminBase+"/plugin/v1/register", bytes.NewReader(manBytes))
	reqReg.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rReg, _ := client.Do(reqReg)
	var regRes map[string]any
	_ = json.NewDecoder(rReg.Body).Decode(&regRes)
	rReg.Body.Close()
	if rReg.StatusCode != http.StatusOK || regRes["verificationStatus"] != plugins.VerificationStatusVerified {
		t.Fatalf("expected verified plugin registration, got %d %+v", rReg.StatusCode, regRes)
	}

	// Remove trusted key -> subsequent registration must fail with 403.
	reqDelKey, _ := http.NewRequest("DELETE", adminBase+"/admin/v1/plugins/keys/"+addedKey.KeyID, nil)
	reqDelKey.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rDelKey, _ := client.Do(reqDelKey)
	rDelKey.Body.Close()
	if rDelKey.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 removing trusted key, got %d", rDelKey.StatusCode)
	}
	reqReg2, _ := http.NewRequest("POST", adminBase+"/plugin/v1/register", bytes.NewReader(manBytes))
	reqReg2.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rReg2, _ := client.Do(reqReg2)
	rReg2.Body.Close()
	if rReg2.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 after key removal, got %d", rReg2.StatusCode)
	}

	// Admin UI renders all 4 new sections.
	reqUI, _ := http.NewRequest("GET", adminBase+"/admin/v1/ui", nil)
	reqUI.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rUI, _ := client.Do(reqUI)
	uiBytes, _ := io.ReadAll(rUI.Body)
	rUI.Body.Close()
	uiHTML := string(uiBytes)
	for _, needle := range []string{"templates-list", "plugin-keys-list", "sd-devices-list", "fw-status", "btn-pk-add", "btn-sd-import", "btn-fw-upload"} {
		if !strings.Contains(uiHTML, needle) {
			t.Fatalf("admin UI missing %q", needle)
		}
	}

	// --- 2. TRMNL Local OTA Firmware ---
	fwStore, err := NewFirmwareStore(srv.store.Dir(), nil)
	if err != nil {
		t.Fatalf("NewFirmwareStore: %v", err)
	}
	srv.SetFirmwareStore(fwStore)

	// Rotate display token for TRMNL device.
	reqDT, _ := http.NewRequest("POST", adminBase+"/admin/v1/display-token/rotate", nil)
	reqDT.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rDT, _ := client.Do(reqDT)
	var dtRes struct {
		DisplayToken string `json:"displayToken"`
	}
	_ = json.NewDecoder(rDT.Body).Decode(&dtRes)
	rDT.Body.Close()

	fwBytes := []byte("TRMNL-ESP32-LOCAL-OTA-IMAGE-v2.5.0")
	fwSum := sha256.Sum256(fwBytes)
	fwSHA := hex.EncodeToString(fwSum[:])

	// Checksum mismatch -> 400 FIRMWARE_CHECKSUM_MISMATCH.
	reqBadFW, _ := http.NewRequest("POST", adminBase+"/admin/v1/firmware/upload", bytes.NewReader(fwBytes))
	reqBadFW.Header.Set(security.LaunchSecretHeader, sec.Hex)
	reqBadFW.Header.Set("X-Firmware-Filename", "trmnl-2.5.0.bin")
	reqBadFW.Header.Set("X-Firmware-Version", "2.5.0")
	reqBadFW.Header.Set("X-Firmware-SHA256", strings.Repeat("0", 64))
	reqBadFW.Header.Set("X-Firmware-Update", "true")
	rBadFW, _ := client.Do(reqBadFW)
	var fwErr map[string]string
	_ = json.NewDecoder(rBadFW.Body).Decode(&fwErr)
	rBadFW.Body.Close()
	if rBadFW.StatusCode != http.StatusBadRequest || fwErr["code"] != "FIRMWARE_CHECKSUM_MISMATCH" {
		t.Fatalf("expected 400 FIRMWARE_CHECKSUM_MISMATCH, got %d %+v", rBadFW.StatusCode, fwErr)
	}

	// Valid raw firmware upload -> 200 OK.
	reqUpFW, _ := http.NewRequest("POST", adminBase+"/admin/v1/firmware/upload", bytes.NewReader(fwBytes))
	reqUpFW.Header.Set(security.LaunchSecretHeader, sec.Hex)
	reqUpFW.Header.Set("X-Firmware-Filename", "trmnl-2.5.0.bin")
	reqUpFW.Header.Set("X-Firmware-Version", "2.5.0")
	reqUpFW.Header.Set("X-Firmware-SHA256", fwSHA)
	reqUpFW.Header.Set("X-Firmware-Update", "true")
	rUpFW, _ := client.Do(reqUpFW)
	var rel FirmwareRelease
	_ = json.NewDecoder(rUpFW.Body).Decode(&rel)
	rUpFW.Body.Close()
	if rUpFW.StatusCode != http.StatusOK || rel.SHA256 != fwSHA || !rel.UpdateFirmware {
		t.Fatalf("expected 200 firmware upload, got %d %+v", rUpFW.StatusCode, rel)
	}

	// GET /api/v1/display (OnDisplayJSON == nil fallback) advertises firmware metadata.
	rDisp, _ := client.Get(pubBase + "/api/v1/display?displayToken=" + dtRes.DisplayToken)
	var dispMap map[string]any
	_ = json.NewDecoder(rDisp.Body).Decode(&dispMap)
	rDisp.Body.Close()
	if rDisp.StatusCode != http.StatusOK || dispMap["update_firmware"] != true ||
		dispMap["firmware_url"] != "/api/v1/display/firmware/trmnl-2.5.0.bin" ||
		dispMap["firmware_sha256"] != fwSHA {
		t.Fatalf("expected OTA metadata in /api/v1/display fallback, got %d %+v", rDisp.StatusCode, dispMap)
	}

	// GET /api/v1/display/firmware/{name} with mismatched ?sha256= -> 409 Conflict.
	rFW409, _ := client.Get(pubBase + "/api/v1/display/firmware/trmnl-2.5.0.bin?displayToken=" + dtRes.DisplayToken + "&sha256=" + strings.Repeat("f", 64))
	rFW409.Body.Close()
	if rFW409.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on sha256 mismatch, got %d", rFW409.StatusCode)
	}

	// GET /api/v1/display/firmware/{name} valid -> 200 OK with security headers & exact bytes.
	rFWOK, _ := client.Get(pubBase + "/api/v1/display/firmware/trmnl-2.5.0.bin?displayToken=" + dtRes.DisplayToken + "&sha256=" + fwSHA)
	gotFW, _ := io.ReadAll(rFWOK.Body)
	rFWOK.Body.Close()
	if rFWOK.StatusCode != http.StatusOK || !bytes.Equal(gotFW, fwBytes) ||
		rFWOK.Header.Get("Content-Type") != "application/octet-stream" ||
		rFWOK.Header.Get("X-Content-Type-Options") != "nosniff" ||
		rFWOK.Header.Get("Cache-Control") != "no-store" ||
		rFWOK.Header.Get("X-Firmware-SHA256") != fwSHA ||
		rFWOK.Header.Get("X-Firmware-Version") != "2.5.0" ||
		!strings.Contains(rFWOK.Header.Get("Content-Disposition"), "trmnl-2.5.0.bin") {
		t.Fatalf("unexpected firmware download response: status=%d headers=%v len=%d", rFWOK.StatusCode, rFWOK.Header, len(gotFW))
	}

	// POST /admin/v1/firmware/state + DELETE /admin/v1/firmware.
	reqFWState, _ := http.NewRequest("POST", adminBase+"/admin/v1/firmware/state", strings.NewReader(`{"updateFirmware":false,"resetFirmware":true,"version":"2.5.1"}`))
	reqFWState.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rFWState, _ := client.Do(reqFWState)
	rFWState.Body.Close()
	if rFWState.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 firmware state update, got %d", rFWState.StatusCode)
	}

	reqFWDel, _ := http.NewRequest("DELETE", adminBase+"/admin/v1/firmware", nil)
	reqFWDel.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rFWDel, _ := client.Do(reqFWDel)
	rFWDel.Body.Close()
	if rFWDel.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 DELETE firmware, got %d", rFWDel.StatusCode)
	}
	rFWAfter, err := client.Get(pubBase + "/api/v1/display/firmware/trmnl-2.5.0.bin?displayToken=" + dtRes.DisplayToken)
	if err != nil {
		t.Fatalf("post-delete firmware req: %v", err)
	}
	rFWAfter.Body.Close()
	if rFWAfter.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after firmware delete, got %d", rFWAfter.StatusCode)
	}
}

func TestStreamDeckImportPreservesAudioProfilesAndIfMatch(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}

	owner := testPairDevice(t, client, adminBase, pubBase, sec.Hex, "Owner", domain.AllScopes())

	// Add a custom AudioRoutingProfile via API before import.
	reqAP, _ := http.NewRequest("PUT", pubBase+"/api/v1/audio/profiles/podcast", strings.NewReader(`{"name":"Podcast","masterVolume":0.72,"masterMuted":false}`))
	reqAP.Header.Set("Authorization", "Bearer "+owner.Credential)
	rAP, err := client.Do(reqAP)
	if err != nil {
		t.Fatalf("put audio profile: %v", err)
	}
	rAP.Body.Close()
	if rAP.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 putting audio profile, got %d", rAP.StatusCode)
	}

	zipBytes := buildTestStreamDeckZip(t)
	makeMultipart := func(mode, confirm string) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("file", "CreatorStudio.streamDeckProfile")
		_, _ = fw.Write(zipBytes)
		_ = mw.WriteField("mode", mode)
		if confirm != "" {
			_ = mw.WriteField("confirmOverwrite", confirm)
		}
		_ = mw.Close()
		return &buf, mw.FormDataContentType()
	}

	// 1. Stale If-Match must return 412 and write zero icons to disk.
	bufBad, ctBad := makeMultipart("merge", "")
	armBad := testArmScope(t, client, pubBase, owner.Credential, domain.ScopeOpsAdmin)
	reqBad, _ := http.NewRequest("POST", pubBase+"/api/v1/deck/import/streamdeck", bufBad)
	reqBad.Header.Set("Authorization", "Bearer "+owner.Credential)
	reqBad.Header.Set(security.ArmTokenHeader, armBad)
	reqBad.Header.Set("Content-Type", ctBad)
	reqBad.Header.Set("If-Match", `"deck-0000000000000000"`)
	rBad, err := client.Do(reqBad)
	if err != nil {
		t.Fatalf("stale if-match import: %v", err)
	}
	rBad.Body.Close()
	if rBad.StatusCode != http.StatusPreconditionFailed {
		t.Fatalf("expected 412 on stale If-Match, got %d", rBad.StatusCode)
	}
	if _, statErr := os.Stat(filepath.Join(srv.store.Dir(), "icons", "creator-studio")); !os.IsNotExist(statErr) {
		t.Fatalf("expected zero icons written on failed If-Match, got statErr=%v", statErr)
	}

	// 2. Concurrent Store.UpdateDeck audio profile update combined with merge import preserves all profiles.
	if _, err := srv.store.UpdateDeck(func(d *domain.Deck) error {
		d.AudioProfiles = append(d.AudioProfiles, domain.AudioRoutingProfile{
			ID:           "concurrent-studio",
			Name:         "Concurrent Studio",
			MasterVolume: 0.85,
		})
		return nil
	}); err != nil {
		t.Fatalf("concurrent UpdateDeck: %v", err)
	}

	bufMerge, ctMerge := makeMultipart("merge", "")
	armMerge := testArmScope(t, client, pubBase, owner.Credential, domain.ScopeOpsAdmin)
	reqMerge, _ := http.NewRequest("POST", pubBase+"/api/v1/deck/import/streamdeck", bufMerge)
	reqMerge.Header.Set("Authorization", "Bearer "+owner.Credential)
	reqMerge.Header.Set(security.ArmTokenHeader, armMerge)
	reqMerge.Header.Set("Content-Type", ctMerge)
	rMerge, err := client.Do(reqMerge)
	if err != nil {
		t.Fatalf("merge import: %v", err)
	}
	var mergeRes StreamDeckImportResponse
	_ = json.NewDecoder(rMerge.Body).Decode(&mergeRes)
	rMerge.Body.Close()
	if rMerge.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 merge import, got %d", rMerge.StatusCode)
	}

	hasProfile := func(profiles []domain.AudioRoutingProfile, id string) bool {
		for _, p := range profiles {
			if p.ID == id {
				return true
			}
		}
		return false
	}
	if !hasProfile(mergeRes.Deck.AudioProfiles, "podcast") || !hasProfile(mergeRes.Deck.AudioProfiles, "concurrent-studio") {
		t.Fatalf("merge import lost audio profiles: %+v", mergeRes.Deck.AudioProfiles)
	}

	// 3. Replace import also preserves existing AudioProfiles via Store.UpdateDeck.
	bufRep, ctRep := makeMultipart("replace", "true")
	armRep := testArmScope(t, client, pubBase, owner.Credential, domain.ScopeOpsAdmin)
	reqRep, _ := http.NewRequest("POST", pubBase+"/api/v1/deck/import/streamdeck", bufRep)
	reqRep.Header.Set("Authorization", "Bearer "+owner.Credential)
	reqRep.Header.Set(security.ArmTokenHeader, armRep)
	reqRep.Header.Set("Content-Type", ctRep)
	rRep, err := client.Do(reqRep)
	if err != nil {
		t.Fatalf("replace import: %v", err)
	}
	var repRes StreamDeckImportResponse
	_ = json.NewDecoder(rRep.Body).Decode(&repRes)
	rRep.Body.Close()
	if rRep.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 replace import, got %d", rRep.StatusCode)
	}
	if !hasProfile(repRes.Deck.AudioProfiles, "podcast") || !hasProfile(repRes.Deck.AudioProfiles, "concurrent-studio") {
		t.Fatalf("replace import lost audio profiles: %+v", repRes.Deck.AudioProfiles)
	}
}
