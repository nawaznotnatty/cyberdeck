package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func TestWSLiveScopeRevocationAndDeviceDelete(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	var seenHasMacros atomic.Bool
	srv.OnCommand = func(_ context.Context, dev DeviceContext, req CommandRequest) (any, int, error) {
		seenHasMacros.Store(dev.HasScope(domain.ScopeMacrosExec))
		return map[string]any{"ok": true, "action": req.Action}, http.StatusOK, nil
	}

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}
	dev := testPairDevice(t, client, adminBase, pubBase, sec.Hex, "WS Device", []domain.Scope{domain.ScopeHUDView, domain.ScopeMacrosExec})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws://"+srv.PublicAddr()+"/api/v1/ws?token="+dev.Credential, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatalf("read hello: %v", err)
	}

	// Command sees macros:exec initially.
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"id":"1","action":"macro.exec","target":"x"}`)); err != nil {
		t.Fatalf("write cmd 1: %v", err)
	}
	if _, msg, err := conn.Read(ctx); err != nil || !strings.Contains(string(msg), `"type":"cmd.ack"`) {
		t.Fatalf("read ack 1: %q err=%v", string(msg), err)
	}
	if !seenHasMacros.Load() {
		t.Fatal("expected macros:exec scope on first WS command")
	}

	// Downgrade scopes live via admin API.
	downBody, _ := json.Marshal(map[string]any{"scopes": []domain.Scope{domain.ScopeHUDView}})
	req, _ := http.NewRequest("POST", adminBase+"/admin/v1/devices/"+dev.DeviceID+"/scopes", bytes.NewReader(downBody))
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("scope downgrade failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	// Next command over the same open WS must see the downgraded live scopes.
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"id":"2","action":"macro.exec","target":"x"}`)); err != nil {
		t.Fatalf("write cmd 2: %v", err)
	}
	if _, msg, err := conn.Read(ctx); err != nil || !strings.Contains(string(msg), `"type":"cmd.ack"`) {
		t.Fatalf("read ack 2: %q err=%v", string(msg), err)
	}
	if seenHasMacros.Load() {
		t.Fatal("expected live scope downgrade to remove macros:exec on open WS")
	}

	// Revoke device and verify WS closes promptly.
	reqDel, _ := http.NewRequest("DELETE", adminBase+"/admin/v1/devices/"+dev.DeviceID, nil)
	reqDel.Header.Set(security.LaunchSecretHeader, sec.Hex)
	rDel, err := client.Do(reqDel)
	if err != nil || rDel.StatusCode != http.StatusOK {
		t.Fatalf("revoke device failed: err=%v resp=%v", err, rDel)
	}
	rDel.Body.Close()

	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("expected revoked WS connection to close")
	}
}

type fakePTYSession struct {
	mu      sync.Mutex
	written []byte
	closed  atomic.Bool
	block   chan struct{}
}

func (f *fakePTYSession) Read(p []byte) (int, error) {
	<-f.block
	return 0, io.EOF
}
func (f *fakePTYSession) Write(p []byte) (int, error) {
	f.mu.Lock()
	f.written = append(f.written, p...)
	f.mu.Unlock()
	return len(p), nil
}
func (f *fakePTYSession) Resize(_, _ uint16) error { return nil }
func (f *fakePTYSession) Close() error {
	if f.closed.CompareAndSwap(false, true) {
		close(f.block)
	}
	return nil
}

type fakePTYProvider struct {
	mu      sync.Mutex
	session *fakePTYSession
}

func (p *fakePTYProvider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "fake"}
}
func (p *fakePTYProvider) Start(context.Context, string, uint16, uint16) (providers.PTYSession, error) {
	s := &fakePTYSession{block: make(chan struct{})}
	p.mu.Lock()
	p.session = s
	p.mu.Unlock()
	return s, nil
}

func TestPTYLiveScopeRevocationAndMalformedJSON(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	ptyProv := &fakePTYProvider{}
	srv.OnPTY = func(w http.ResponseWriter, r *http.Request, _ DeviceContext) {
		ServePTYWS(ptyProv, 5*time.Second, 2*time.Second, w, r)
	}

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}
	dev := testPairDevice(t, client, adminBase, pubBase, sec.Hex, "PTY Dev", []domain.Scope{domain.ScopeHUDView, domain.ScopeTerminalPTY})
	armTok := testArmScope(t, client, pubBase, dev.Credential, domain.ScopeTerminalPTY)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws://"+srv.PublicAddr()+"/api/v1/pty/ws?token="+dev.Credential+"&armToken="+armTok, nil)
	if err != nil {
		t.Fatalf("pty ws dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")

	// Malformed JSON must return an error frame and NOT be written to PTY stdin.
	if err := conn.Write(ctx, websocket.MessageText, []byte("rm -rf /\n")); err != nil {
		t.Fatalf("write malformed: %v", err)
	}
	if _, msg, err := conn.Read(ctx); err != nil || !strings.Contains(string(msg), `"type":"error"`) {
		t.Fatalf("expected error envelope on malformed PTY JSON, got %q err=%v", string(msg), err)
	}
	time.Sleep(30 * time.Millisecond)
	ptyProv.mu.Lock()
	sess := ptyProv.session
	ptyProv.mu.Unlock()
	if sess == nil {
		t.Fatal("expected PTY session to have started")
	}
	sess.mu.Lock()
	gotWritten := string(sess.written)
	sess.mu.Unlock()
	if gotWritten != "" {
		t.Fatalf("malformed JSON leaked into PTY stdin: %q", gotWritten)
	}

	// Remove terminal:pty scope -> active PTY session must close immediately.
	downBody, _ := json.Marshal(map[string]any{"scopes": []domain.Scope{domain.ScopeHUDView}})
	req, _ := http.NewRequest("POST", adminBase+"/admin/v1/devices/"+dev.DeviceID+"/scopes", bytes.NewReader(downBody))
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("scope downgrade: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !sess.closed.Load() {
		time.Sleep(15 * time.Millisecond)
	}
	if !sess.closed.Load() {
		t.Fatal("expected active PTY session to terminate immediately when terminal:pty scope was revoked")
	}
}

func TestApprovePairingConcurrentClaimNoOrphans(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	adminBase := "http://" + srv.AdminAddr()
	client := &http.Client{Timeout: 5 * time.Second}
	pending, err := srv.pairing.AddPending("Pending Tablet", "tablet", domain.DefaultNonOwnerScopes(), "", "")
	if err != nil {
		t.Fatalf("AddPending: %v", err)
	}

	body, _ := json.Marshal(map[string]any{"requestId": pending.ID})
	statuses := make(chan int, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest("POST", adminBase+"/admin/v1/pairing/approve", bytes.NewReader(body))
			req.Header.Set(security.LaunchSecretHeader, sec.Hex)
			resp, err := client.Do(req)
			if err != nil {
				statuses <- 0
				return
			}
			statuses <- resp.StatusCode
			resp.Body.Close()
		}()
	}
	wg.Wait()
	close(statuses)
	okCount := 0
	for code := range statuses {
		if code == http.StatusOK {
			okCount++
		}
	}
	if okCount != 1 {
		t.Fatalf("expected exactly 1 successful approve, got %d", okCount)
	}
	if got := srv.store.DeviceCount(); got != 1 {
		t.Fatalf("expected exactly 1 paired device (zero orphans), got %d", got)
	}
}

func TestRestoreAndImportReconcileHubAndDisarm(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}

	// Snapshot clean state BEFORE pairing device.
	bkp, err := srv.store.CreateBackup()
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}

	dev := testPairDevice(t, client, adminBase, pubBase, sec.Hex, "Temp Dev", domain.AllScopes())
	armTok := testArmScope(t, client, pubBase, dev.Credential, domain.ScopeOpsAdmin)

	var deckUpdated, syncInt, refreshCal atomic.Int32
	srv.OnDeckUpdated = func(domain.Deck) { deckUpdated.Add(1) }
	srv.OnSyncIntegrations = func(context.Context) { syncInt.Add(1) }
	srv.OnRefreshCalendar = func(context.Context) error { refreshCal.Add(1); return nil }

	wsCtx, wsCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer wsCancel()
	conn, _, err := websocket.Dial(wsCtx, "ws://"+srv.PublicAddr()+"/api/v1/ws?token="+dev.Credential, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	_, _, _ = conn.Read(wsCtx)

	// Restore backup -> must disarm all tokens, disconnect missing device, and invoke callbacks.
	restBody, _ := json.Marshal(map[string]string{"name": bkp.Name})
	req, _ := http.NewRequest("POST", adminBase+"/admin/v1/backups/restore", bytes.NewReader(restBody))
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("restore failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	if srv.arm.Verify(armTok, dev.DeviceID, domain.ScopeOpsAdmin) {
		t.Fatal("expected RestoreBackup to disarm all active armTokens")
	}
	if _, _, err := conn.Read(wsCtx); err == nil {
		t.Fatal("expected WS for device absent in restored backup to disconnect")
	}
	if deckUpdated.Load() != 1 || syncInt.Load() != 1 || refreshCal.Load() != 1 {
		t.Fatalf("expected callbacks invoked once on restore, got deck=%d sync=%d cal=%d", deckUpdated.Load(), syncInt.Load(), refreshCal.Load())
	}
}

func TestCookieCSRFProtection(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}
	owner := testPairDevice(t, client, adminBase, pubBase, sec.Hex, "Cookie Owner", domain.AllScopes())
	cookie := &http.Cookie{Name: security.LegacyCookieName, Value: owner.LegacySessionToken}

	// Cross-origin Origin -> 403.
	req, _ := http.NewRequest("POST", pubBase+"/api/v1/notes", strings.NewReader(`{"text":"csrf"}`))
	req.AddCookie(cookie)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("cross-origin cookie req: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin cookie Origin, got %d", resp.StatusCode)
	}

	// Cross-origin Referer -> 403.
	req, _ = http.NewRequest("POST", pubBase+"/api/v1/notes", strings.NewReader(`{"text":"csrf"}`))
	req.AddCookie(cookie)
	req.Header.Set("Referer", "https://evil.example/page")
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("cross-origin referer req: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin cookie Referer, got %d", resp.StatusCode)
	}

	// Missing Origin + non-JSON Content-Type -> 403.
	req, _ = http.NewRequest("POST", pubBase+"/api/v1/notes", strings.NewReader(`{"text":"csrf"}`))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "text/plain")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("non-JSON cookie req: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-JSON cookie request without Origin, got %d", resp.StatusCode)
	}

	// Same-origin Origin + JSON -> 200.
	req, _ = http.NewRequest("POST", pubBase+"/api/v1/notes", strings.NewReader(`{"text":"ok"}`))
	req.AddCookie(cookie)
	req.Header.Set("Origin", pubBase)
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("same-origin cookie req: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for same-origin cookie JSON request, got %d", resp.StatusCode)
	}
}

func TestIdempotencyPanicReleasesKey(t *testing.T) {
	t.Parallel()
	is := newIdempotencyStore()
	rec := httpTestRecorder()
	req, _ := http.NewRequest("POST", "/test", nil)
	req.Header.Set(IdempotencyKeyHeader, "panic-key")

	func() {
		defer func() { _ = recover() }()
		is.run(rec, req, "p:", []byte("{}"), func() (any, bool) {
			panic("boom")
		})
	}()

	rec2 := httpTestRecorder()
	is.run(rec2, req, "p:", []byte("{}"), func() (any, bool) {
		return map[string]string{"ok": "yes"}, true
	})
	if rec2.status != http.StatusOK {
		t.Fatalf("expected retry after panic to succeed with 200, got %d body=%s", rec2.status, rec2.body.String())
	}
}

type miniRecorder struct {
	hdr    http.Header
	status int
	body   bytes.Buffer
}

func httpTestRecorder() *miniRecorder {
	return &miniRecorder{hdr: make(http.Header), status: http.StatusOK}
}
func (m *miniRecorder) Header() http.Header         { return m.hdr }
func (m *miniRecorder) Write(p []byte) (int, error) { return m.body.Write(p) }
func (m *miniRecorder) WriteHeader(code int)        { m.status = code }
