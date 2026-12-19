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
	"github.com/cyberdeck-app/cyberdeck/internal/domain"
	"github.com/cyberdeck-app/cyberdeck/internal/infra/security"
	"github.com/cyberdeck-app/cyberdeck/internal/infra/store"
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

	// Wait until both listeners report addresses.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if srv.AdminAddr() != "" && srv.PublicAddr() != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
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
	}
	for _, p := range []string{"/api/v1/deck", "/api/v1/telemetry"} {
		r, err := client.Get(pubBase + p)
		if err != nil {
			t.Fatalf("pub %s: %v", p, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 unpaired on public %s, got %d", p, r.StatusCode)
		}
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
	if !owner.Owner || len(owner.Scopes) != len(domain.AllScopes()) {
		t.Fatalf("unexpected owner pair result: %+v", owner)
	}

	// 4. Second (non-owner) device MUST strictly default to hud:view + telemetry:read even when asking for all scopes.
	pairBody2, _ := json.Marshal(map[string]any{
		"deviceName":      "Guest Tablet",
		"pairToken":       openRes.Token,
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

	// 7. WebSocket + XHR poll + device revocation.
	wsURL := "ws://" + srv.PublicAddr() + "/api/v1/ws?token=" + guest.LegacySessionToken
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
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
