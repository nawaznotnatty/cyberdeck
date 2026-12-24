package transport

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

func TestAdminCSPStrictAndStaticScripts(t *testing.T) {
	t.Parallel()
	srv, _, cleanup := startTestServer(t)
	defer cleanup()

	if strings.Contains(adminCSP, "script-src 'self' 'unsafe-inline'") {
		t.Fatalf("adminCSP must not allow unsafe-inline scripts: %q", adminCSP)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	base := "http://" + srv.AdminAddr()

	for _, p := range []string{"/admin/v1/ui", "/admin/v1/ui.js", "/admin/v1/onboard.js"} {
		resp, err := client.Get(base + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d want 200", p, resp.StatusCode)
		}
		csp := resp.Header.Get("Content-Security-Policy")
		if !strings.Contains(csp, "script-src 'self';") {
			t.Fatalf("GET %s unexpected CSP header: %q", p, csp)
		}
		if p == "/admin/v1/ui" && strings.Contains(string(body), "<script>") {
			t.Fatalf("GET %s still contains inline <script> tag", p)
		}
	}
}

func TestPTYOpeningFrameArmToken(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	// Pair a device with terminal:pty scope.
	devID, cred := issuePairedTestDevice(t, srv, "pty-tester", true, []domain.Scope{domain.ScopeHUDView, domain.ScopeTerminalPTY})
	_ = sec
	srv.OnPTY = func(w http.ResponseWriter, r *http.Request, dev DeviceContext) {
		armCheck := ptyArmCheckFromContext(r.Context())
		if armCheck == nil {
			WriteError(w, http.StatusInternalServerError, "missing arm check")
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var frame struct {
			Type     string `json:"type"`
			ArmToken string `json:"armToken"`
		}
		if json.Unmarshal(raw, &frame) != nil || frame.Type != "pty.auth" || !armCheck(frame.ArmToken) {
			_ = conn.Write(ctx, websocket.MessageText, MarshalEnvelope(Envelope{Type: "error", Payload: map[string]string{"error": "denied"}}))
			return
		}
		_ = conn.Write(ctx, websocket.MessageText, MarshalEnvelope(Envelope{Type: "pty.data", Payload: "ok"}))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Bad opening frame token is rejected.
	cBad, _, err := websocket.Dial(ctx, "ws://"+srv.PublicAddr()+"/api/v1/pty/ws?token="+cred, nil)
	if err != nil {
		t.Fatalf("dial bad pty ws: %v", err)
	}
	_ = cBad.Write(ctx, websocket.MessageText, []byte(`{"type":"pty.auth","armToken":"wrong"}`))
	_, msg, err := cBad.Read(ctx)
	_ = cBad.Close(websocket.StatusNormalClosure, "bye")
	if err != nil || !strings.Contains(string(msg), `"type":"error"`) {
		t.Fatalf("expected error on bad opening-frame armToken, msg=%q err=%v", string(msg), err)
	}

	// 2. Valid opening frame armToken succeeds and consumes token (replay denied).
	armTok, _, err := srv.arm.Arm(devID, domain.ScopeTerminalPTY)
	if err != nil {
		t.Fatalf("Arm: %v", err)
	}
	cOk, _, err := websocket.Dial(ctx, "ws://"+srv.PublicAddr()+"/api/v1/pty/ws?token="+cred, nil)
	if err != nil {
		t.Fatalf("dial ok pty ws: %v", err)
	}
	_ = cOk.Write(ctx, websocket.MessageText, []byte(`{"type":"pty.auth","armToken":"`+armTok+`"}`))
	_, msg, err = cOk.Read(ctx)
	_ = cOk.Close(websocket.StatusNormalClosure, "bye")
	if err != nil || !strings.Contains(string(msg), `"type":"pty.data"`) {
		t.Fatalf("expected pty.data on valid opening-frame armToken, msg=%q err=%v", string(msg), err)
	}
	if srv.arm.Consume(armTok, devID, domain.ScopeTerminalPTY) {
		t.Fatal("expected armToken to be single-use and already consumed")
	}
	_ = security.ArmTokenHeader
}
