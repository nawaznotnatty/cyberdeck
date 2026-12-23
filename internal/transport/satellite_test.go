package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

func TestSatelliteFederationEndToEnd(t *testing.T) {
	t.Parallel()
	srv, sec, cleanup := startTestServer(t)
	defer cleanup()

	adminBase := "http://" + srv.AdminAddr()
	pubBase := "http://" + srv.PublicAddr()
	client := &http.Client{Timeout: 5 * time.Second}

	satID, satCred := issuePairedTestDevice(t, srv, "pi-zero-deck", false, []domain.Scope{
		domain.ScopeHUDView,
		domain.ScopeTelemetryRead,
		domain.ScopeMacrosExec,
	})
	_, viewerCred := issuePairedTestDevice(t, srv, "viewer", false, []domain.Scope{domain.ScopeHUDView})

	// Mock OnCommand enforcing single-use ARMED interlock on high-risk macro.
	srv.OnCommand = func(_ context.Context, dev DeviceContext, req CommandRequest) (any, int, error) {
		if req.Action == "macro.exec" && req.Target == "reboot-lab" {
			if !srv.arm.Consume(req.ArmToken, dev.Device.ID, domain.ScopeOpsAdmin) {
				return nil, http.StatusForbidden, errors.New("high-risk macro requires ARMED interlock")
			}
			return map[string]any{"ran": req.Target}, http.StatusOK, nil
		}
		if req.Action == "macro.exec" && req.Target == "ping-desk" {
			return map[string]any{"ran": req.Target}, http.StatusOK, nil
		}
		return nil, http.StatusBadRequest, errors.New("unknown action")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Connect satellite over WebSocket and send satellite.report.
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+satCred)
	conn, _, err := websocket.Dial(ctx, "ws://"+srv.PublicAddr()+"/api/v1/ws", &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "bye")

	// Read welcome hello frame.
	var hello Envelope
	if err := wsjson.Read(ctx, conn, &hello); err != nil {
		t.Fatalf("read hello: %v", err)
	}

	if err := wsjson.Write(ctx, conn, CommandRequest{
		ID:     "r1",
		Action: "satellite.report",
		Params: map[string]any{
			"name":              "pi-zero-deck",
			"arch":              "linux/arm64",
			"batteryPct":        84,
			"tempC":             42.5,
			"dnsSinkholeActive": true,
			"dnsBlockedCount":   17,
			"buttons":           []string{"event0"},
		},
	}); err != nil {
		t.Fatalf("write satellite.report: %v", err)
	}

	// Drain until cmd.ack for r1 arrives.
	gotAck := false
	for i := 0; i < 6 && !gotAck; i++ {
		var env Envelope
		if err := wsjson.Read(ctx, conn, &env); err != nil {
			t.Fatalf("read ws frame: %v", err)
		}
		if env.Type == "cmd.ack" && env.ID == "r1" {
			gotAck = true
		}
	}
	if !gotAck {
		t.Fatal("did not receive cmd.ack for satellite.report")
	}

	// 2. Verify safe satellite.event executes macro and records event without armToken leak.
	req, _ := http.NewRequest("POST", pubBase+"/api/v1/satellites/event", strings.NewReader(`{"kind":"button","control":"key:1","macroId":"ping-desk"}`))
	req.Header.Set("Authorization", "Bearer "+satCred)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST safe satellite event: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on safe satellite macro event, got %d", resp.StatusCode)
	}

	// 3. Verify high-risk macro via satellite.event fails 403 without ARMED token, succeeds with single-use ARMED token.
	req, _ = http.NewRequest("POST", pubBase+"/api/v1/satellites/event", strings.NewReader(`{"kind":"button","control":"key:2","macroId":"reboot-lab"}`))
	req.Header.Set("Authorization", "Bearer "+satCred)
	resp, _ = client.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on unarmed high-risk satellite macro event, got %d", resp.StatusCode)
	}

	armTok, _, err := srv.arm.Arm(satID, domain.ScopeOpsAdmin)
	if err != nil {
		t.Fatalf("Arm: %v", err)
	}
	bodyArmed, _ := json.Marshal(map[string]any{"kind": "button", "control": "key:2", "macroId": "reboot-lab", "armToken": armTok})
	req, _ = http.NewRequest("POST", pubBase+"/api/v1/satellites/event", bytes.NewReader(bodyArmed))
	req.Header.Set("Authorization", "Bearer "+satCred)
	resp, _ = client.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on armed high-risk satellite macro event, got %d", resp.StatusCode)
	}

	// 4. Verify public and admin listings show node health & recent events without leaking armToken.
	for _, tc := range []struct {
		url string
		hdr string
		val string
	}{
		{pubBase + "/api/v1/satellites", "Authorization", "Bearer " + viewerCred},
		{adminBase + "/admin/v1/satellites", security.LaunchSecretHeader, sec.Hex},
	} {
		req, _ = http.NewRequest("GET", tc.url, nil)
		req.Header.Set(tc.hdr, tc.val)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.url, err)
		}
		var out struct {
			Satellites []domain.SatelliteNodeSnapshot `json:"satellites"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(out.Satellites) != 1 || !out.Satellites[0].Connected {
			t.Fatalf("unexpected %s response: status=%d sats=%+v", tc.url, resp.StatusCode, out.Satellites)
		}
		if out.Satellites[0].Report.BatteryPct != 84 || out.Satellites[0].Report.DNSBlockedCount != 17 {
			t.Fatalf("unexpected satellite report: %+v", out.Satellites[0].Report)
		}
		for _, ev := range out.Satellites[0].RecentEvents {
			if ev.ArmToken != "" {
				t.Fatalf("armToken leaked in satellite recentEvents: %+v", ev)
			}
		}
	}

	// 5. Downgrading scopes to remove hud:view disconnects the active satellite WS session promptly.
	req, _ = http.NewRequest("POST", adminBase+"/admin/v1/devices/"+satID+"/scopes", strings.NewReader(`{"scopes":["macros:exec"]}`))
	req.Header.Set(security.LaunchSecretHeader, sec.Hex)
	resp, _ = client.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("scope downgrade status=%d", resp.StatusCode)
	}
	readCtx, readCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer readCancel()
	closed := false
	for i := 0; i < 16; i++ {
		var dropped Envelope
		if err := wsjson.Read(readCtx, conn, &dropped); err != nil {
			closed = true
			break
		}
	}
	if !closed {
		t.Fatal("expected satellite WS connection to close after hud:view removal")
	}
}
