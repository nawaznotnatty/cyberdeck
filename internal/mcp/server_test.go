package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nawaznotnatty/cyberdeck/internal/app"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

func callMCP(t *testing.T, h http.Handler, body map[string]any) rpcResponse {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/mcp", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var resp rpcResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode rpc resp %q: %v", rec.Body.String(), err)
	}
	return resp
}

func TestMCPToolsAndApprovalTimeout(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	hub := transport.NewHub(16)
	eng := app.NewEngine(st, nil, hub, providers.Bundle{}, nil)
	mcpSrv := NewServer(eng, st)
	h := mcpSrv.Handler()

	// Default serverInfo.version before SetVersion is "dev".
	initDefault := callMCP(t, h, map[string]any{"jsonrpc": "2.0", "id": 0, "method": "initialize"})
	if !strings.Contains(string(mustJSON(initDefault.Result)), `"version":"dev"`) {
		t.Fatalf("expected default MCP version dev, got %+v", initDefault.Result)
	}
	mcpSrv.SetVersion("1.2.3")

	// Initialize & list tools.
	initResp := callMCP(t, h, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	if !strings.Contains(string(mustJSON(initResp.Result)), `"version":"1.2.3"`) {
		t.Fatalf("expected propagated MCP version 1.2.3, got %+v", initResp.Result)
	}
	listResp := callMCP(t, h, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	if !strings.Contains(string(mustJSON(listResp.Result)), "cyberdeck_set_tile_status") {
		t.Fatalf("missing tools in tools/list: %+v", listResp.Result)
	}

	// Update agent status tile and confirm event propagated to hub.
	tileResp := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "cyberdeck_set_tile_status",
			"arguments": map[string]any{
				"tileId": "agent-1", "state": "running", "progress": 65, "message": "Compiling", "badge": "GO",
			},
		},
	})
	if tileResp.Error != nil {
		t.Fatalf("set_tile_status error: %+v", tileResp.Error)
	}
	_, evs := hub.PollSince(context.Background(), 0, domain.AllScopes(), 0)
	if len(evs) == 0 || evs[0].Type != "agent.status" {
		t.Fatalf("expected agent.status event in hub, got %+v", evs)
	}

	// Non-allowlisted action must return isError.
	trigResp := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "tools/call",
		"params":  map[string]any{"name": "cyberdeck_trigger_action", "arguments": map[string]any{"actionId": "rm_rf"}},
	})
	if !strings.Contains(string(mustJSON(trigResp.Result)), `"isError":true`) {
		t.Fatalf("expected isError for non-allowlisted action, got %+v", trigResp.Result)
	}

	// Approval timeout test (schema requires timeoutSec >= 1).
	aprResp := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params":  map[string]any{"name": "cyberdeck_request_approval", "arguments": map[string]any{"title": "Deploy?", "timeoutSec": 1}},
	})
	if !strings.Contains(string(mustJSON(aprResp.Result)), `"status":"timeout"`) {
		t.Fatalf("expected approval timeout, got %+v", aprResp.Result)
	}

	// Approval resolved concurrently by a paired device.
	done := make(chan rpcResponse, 1)
	go func() {
		done <- callMCP(t, h, map[string]any{
			"jsonrpc": "2.0",
			"id":      6,
			"method":  "tools/call",
			"params":  map[string]any{"name": "cyberdeck_request_approval", "arguments": map[string]any{"title": "Run tests?", "timeoutSec": 3}},
		})
	}()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		found := false
		for _, p := range eng.ListApprovals() {
			if p.Status == "pending" {
				_, _ = eng.RespondApproval(p.ID, "dev-owner", true, "ok")
				found = true
			}
		}
		if found {
			break
		}
		<-ticker.C
	}
	res := <-done
	if !strings.Contains(string(mustJSON(res.Result)), `"approved":true`) {
		t.Fatalf("expected approved=true, got %+v", res.Result)
	}
}

func TestMCPExtendedTools(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	hub := transport.NewHub(32)
	eng := app.NewEngine(st, nil, hub, providers.Bundle{}, nil)
	eng.UpdateTelemetry(context.Background(), domain.TelemetrySnapshot{
		CPUPercent: 44.5,
		NetRxBps:   12345,
		NetTxBps:   6789,
		FanRPM:     1400,
		GPUName:    "RTX Test",
		Containers: 3,
		UptimeSec:  7200,
		Load1:      0.8,
		TopProcs:   []domain.ProcessStat{{PID: 42, Name: "go", CPUPct: 21.0, MemMB: 128}},
	})
	h := NewServer(eng, st).Handler()

	// tools/list exposes all new tools.
	listRaw := string(mustJSON(callMCP(t, h, map[string]any{"jsonrpc": "2.0", "id": 10, "method": "tools/list"}).Result))
	for _, name := range []string{"cyberdeck_report_step", "cyberdeck_list_tiles", "cyberdeck_clear_tile", "cyberdeck_send_notification"} {
		if !strings.Contains(listRaw, name) {
			t.Fatalf("tools/list missing %s", name)
		}
	}

	// Extended telemetry fields present.
	telRaw := string(mustJSON(callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 11, "method": "tools/call",
		"params": map[string]any{"name": "cyberdeck_get_telemetry"},
	}).Result))
	for _, key := range []string{`"diskPct":`, `"diskPercent":`, `"netRxBps":12345`, `"netTxBps":6789`, `"fanRpm":1400`, `"gpuName":"RTX Test"`, `"containers":3`, `"uptimeSec":7200`, `"topProcs"`} {
		if !strings.Contains(telRaw, key) {
			t.Fatalf("cyberdeck_get_telemetry missing %s in %s", key, telRaw)
		}
	}

	// Rich agent tile fields + 5-step ring cap.
	callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 12, "method": "tools/call",
		"params": map[string]any{
			"name": "cyberdeck_set_tile_status",
			"arguments": map[string]any{
				"tileId": "fleet-1", "state": "running", "progress": 50,
				"agentName": "Reviewer", "model": "gemini-4-carbon", "repo": "cyberdeck", "branch": "main",
				"currentTool": "go test", "tokensUsed": 12000, "tokenLimit": 100000, "costUsd": 0.42,
			},
		},
	})
	for i := 1; i <= 7; i++ {
		callMCP(t, h, map[string]any{
			"jsonrpc": "2.0", "id": 20 + i, "method": "tools/call",
			"params": map[string]any{
				"name":      "cyberdeck_report_step",
				"arguments": map[string]any{"tileId": "fleet-1", "label": "step", "status": "done"},
			},
		})
	}
	listTiles := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 30, "method": "tools/call",
		"params": map[string]any{"name": "cyberdeck_list_tiles", "arguments": map[string]any{"includeStale": true}},
	})
	tilesRaw := string(mustJSON(listTiles.Result))
	if !strings.Contains(tilesRaw, `"agentName":"Reviewer"`) || !strings.Contains(tilesRaw, `"model":"gemini-4-carbon"`) {
		t.Fatalf("expected rich agent metadata in %s", tilesRaw)
	}
	if got := len(eng.AgentTiles()["fleet-1"].Steps); got != 5 {
		t.Fatalf("expected 5-step cap, got %d", got)
	}

	// Send notification broadcasts notify envelope.
	notif := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 31, "method": "tools/call",
		"params": map[string]any{"name": "cyberdeck_send_notification", "arguments": map[string]any{"title": "CI", "message": "Green", "level": "ok"}},
	})
	if !strings.Contains(string(mustJSON(notif.Result)), `"sent":true`) {
		t.Fatalf("expected sent=true, got %+v", notif.Result)
	}

	// Clear tile removes tile and emits agent.cleared.
	clr := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 32, "method": "tools/call",
		"params": map[string]any{"name": "cyberdeck_clear_tile", "arguments": map[string]any{"tileId": "fleet-1"}},
	})
	if !strings.Contains(string(mustJSON(clr.Result)), `"cleared":true`) {
		t.Fatalf("expected cleared=true, got %+v", clr.Result)
	}
	_, evs := hub.PollSince(context.Background(), 0, domain.AllScopes(), 0)
	sawNotify, sawCleared := false, false
	for _, ev := range evs {
		if ev.Type == "notify" {
			sawNotify = true
		}
		if ev.Type == "agent.cleared" {
			sawCleared = true
		}
	}
	if !sawNotify || !sawCleared {
		t.Fatalf("expected notify=%v and agent.cleared=%v in hub events", sawNotify, sawCleared)
	}
	if cut := app.TruncateUTF8(strings.Repeat("é", 400), 512); !utf8.ValidString(cut) || len(cut) > 512 {
		t.Fatalf("TruncateUTF8 produced invalid UTF-8 or exceeded cap: valid=%v len=%d", utf8.ValidString(cut), len(cut))
	}

	// Regression: invalid step status must fail without mutating tile steps.
	badStep := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 33, "method": "tools/call",
		"params": map[string]any{"name": "cyberdeck_report_step", "arguments": map[string]any{"tileId": "bad-step-tile", "label": "should not save", "status": "bogus"}},
	})
	if !strings.Contains(string(mustJSON(badStep.Result)), `"isError":true`) {
		t.Fatalf("expected isError for invalid step status, got %+v", badStep.Result)
	}
	if _, exists := eng.AgentTiles()["bad-step-tile"]; exists {
		t.Fatal("invalid cyberdeck_report_step status mutated agentTiles")
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestMCPExpansionTools(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.New(dir, 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	ms, err := store.OpenMetricStore(dir, 20)
	if err != nil {
		t.Fatalf("OpenMetricStore: %v", err)
	}
	defer ms.Close()

	hub := transport.NewHub(64)
	eng := app.NewEngine(st, ms, hub, providers.Bundle{}, nil)
	h := NewServer(eng, st).Handler()

	// tools/list includes all 4 new tools.
	listRaw := string(mustJSON(callMCP(t, h, map[string]any{"jsonrpc": "2.0", "id": 100, "method": "tools/list"}).Result))
	for _, name := range []string{"cyberdeck_set_glyph", "cyberdeck_set_beacon", "cyberdeck_get_budget", "cyberdeck_set_focus"} {
		if !strings.Contains(listRaw, name) {
			t.Fatalf("tools/list missing %s", name)
		}
	}

	// cyberdeck_set_glyph preset succeeds and emits glyph.updated.
	gPreset := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 101, "method": "tools/call",
		"params": map[string]any{
			"name":      "cyberdeck_set_glyph",
			"arguments": map[string]any{"tileId": "glyph-1", "preset": "rocket"},
		},
	})
	if strings.Contains(string(mustJSON(gPreset.Result)), `"isError":true`) {
		t.Fatalf("cyberdeck_set_glyph preset failed: %+v", gPreset.Result)
	}

	// cyberdeck_set_glyph rejects invalid non-16x16 frame.
	gBad := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 102, "method": "tools/call",
		"params": map[string]any{
			"name": "cyberdeck_set_glyph",
			"arguments": map[string]any{
				"tileId": "glyph-bad",
				"frames": []map[string]any{{"pixels": []string{"...."}}},
			},
		},
	})
	if !strings.Contains(string(mustJSON(gBad.Result)), `"isError":true`) {
		t.Fatalf("expected isError for invalid 16x16 glyph, got %+v", gBad.Result)
	}

	// cyberdeck_set_beacon updates beacon and emits beacon.updated.
	bResp := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 103, "method": "tools/call",
		"params": map[string]any{
			"name": "cyberdeck_set_beacon",
			"arguments": map[string]any{
				"tileId": "b1", "state": "fail", "command": "go test ./...", "exitCode": 1, "lastLine": "FAIL",
			},
		},
	})
	if strings.Contains(string(mustJSON(bResp.Result)), `"isError":true`) {
		t.Fatalf("cyberdeck_set_beacon failed: %+v", bResp.Result)
	}

	// cyberdeck_set_tile_status records usage into SQLite WAL, read back by cyberdeck_get_budget.
	callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 104, "method": "tools/call",
		"params": map[string]any{
			"name": "cyberdeck_set_tile_status",
			"arguments": map[string]any{
				"tileId": "agent-budget", "state": "running", "agentName": "Claude", "model": "claude-sonnet",
				"tokensUsed": 2400, "costUsd": 0.12,
			},
		},
	})
	budgetResp := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 105, "method": "tools/call",
		"params": map[string]any{"name": "cyberdeck_get_budget"},
	})
	budgetRaw := string(mustJSON(budgetResp.Result))
	if !strings.Contains(budgetRaw, `"totalTokens":2400`) {
		t.Fatalf("expected totalTokens=2400 in cyberdeck_get_budget, got %s", budgetRaw)
	}

	// cyberdeck_set_focus updates Pomodoro and meeting state.
	fStart := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 106, "method": "tools/call",
		"params": map[string]any{
			"name":      "cyberdeck_set_focus",
			"arguments": map[string]any{"action": "start", "workMin": 20, "breakMin": 5},
		},
	})
	if !strings.Contains(string(mustJSON(fStart.Result)), `"mode":"work"`) {
		t.Fatalf("expected mode=work, got %+v", fStart.Result)
	}
	fMeet := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0", "id": 107, "method": "tools/call",
		"params": map[string]any{"name": "cyberdeck_set_focus", "arguments": map[string]any{"action": "call_mode"}},
	})
	if !strings.Contains(string(mustJSON(fMeet.Result)), `"inMeeting":true`) {
		t.Fatalf("expected inMeeting=true, got %+v", fMeet.Result)
	}

	_, evs := hub.PollSince(context.Background(), 0, domain.AllScopes(), 0)
	seen := map[string]bool{}
	for _, ev := range evs {
		seen[ev.Type] = true
	}
	for _, want := range []string{"glyph.updated", "beacon.updated", "budget.updated", "focus.update"} {
		if !seen[want] {
			t.Fatalf("missing hub event %q (got %v)", want, seen)
		}
	}
}

func TestMCPRequestApprovalToolMetadataAndArgsCap(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	hub := transport.NewHub(32)
	eng := app.NewEngine(st, nil, hub, providers.Bundle{}, nil)
	h := NewServer(eng, st).Handler()

	waitAndInspect := func(wantTool string, check func(domain.ApprovalPrompt)) {
		t.Helper()
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			for _, p := range eng.ListApprovals() {
				if p.Status == "pending" && p.ToolName == wantTool {
					check(p)
					if _, err := eng.RespondApproval(p.ID, "dev-owner", true, "ok"); err != nil {
						t.Fatalf("RespondApproval: %v", err)
					}
					return
				}
			}
			<-ticker.C
		}
		t.Fatalf("timed out waiting for pending approval with toolName=%q", wantTool)
	}

	// 1. Normal toolName + toolArgs captured in ListApprovals().
	doneNormal := make(chan rpcResponse, 1)
	go func() {
		doneNormal <- callMCP(t, h, map[string]any{
			"jsonrpc": "2.0",
			"id":      201,
			"method":  "tools/call",
			"params": map[string]any{
				"name": "cyberdeck_request_approval",
				"arguments": map[string]any{
					"title":      "Deploy service?",
					"detail":     "Promote staging build",
					"toolName":   "deploy_ctl",
					"toolArgs":   map[string]any{"env": "staging", "replicas": 2},
					"timeoutSec": 3,
				},
			},
		})
	}()
	waitAndInspect("deploy_ctl", func(p domain.ApprovalPrompt) {
		args, ok := p.ToolArgs.(map[string]any)
		if !ok || args["env"] != "staging" {
			t.Fatalf("expected deploy_ctl toolArgs in ListApprovals(), got %#v", p.ToolArgs)
		}
	})
	resNormal := <-doneNormal
	if !strings.Contains(string(mustJSON(resNormal.Result)), `"approved":true`) {
		t.Fatalf("expected approved=true for normal tool approval, got %+v", resNormal.Result)
	}

	// 2. Oversized (> 8 KiB) escape-heavy toolArgs capped to <= 8192 bytes in ListApprovals().
	doneBig := make(chan rpcResponse, 1)
	go func() {
		doneBig <- callMCP(t, h, map[string]any{
			"jsonrpc": "2.0",
			"id":      202,
			"method":  "tools/call",
			"params": map[string]any{
				"name": "cyberdeck_request_approval",
				"arguments": map[string]any{
					"title":      "Apply large patch?",
					"toolName":   "apply_patch",
					"toolArgs":   map[string]any{"patch": strings.Repeat("\"\\\n", 5000)},
					"timeoutSec": 3,
				},
			},
		})
	}()
	waitAndInspect("apply_patch", func(p domain.ApprovalPrompt) {
		rawArgs, err := json.Marshal(p.ToolArgs)
		if err != nil {
			t.Fatalf("marshal p.ToolArgs: %v", err)
		}
		if len(rawArgs) > 8192 {
			t.Fatalf("expected capped ToolArgs <= 8192 bytes, got %d", len(rawArgs))
		}
		args, ok := p.ToolArgs.(map[string]any)
		if !ok || args["_truncated"] != true {
			t.Fatalf("expected _truncated=true for oversized toolArgs, got %#v", p.ToolArgs)
		}
	})
	resBig := <-doneBig
	if !strings.Contains(string(mustJSON(resBig.Result)), `"approved":true`) {
		t.Fatalf("expected approved=true for oversized tool approval, got %+v", resBig.Result)
	}
}

func TestMCPInputValidationAndJSONRPCVersion(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	hub := transport.NewHub(16)
	eng := app.NewEngine(st, nil, hub, providers.Bundle{}, nil)
	h := NewServer(eng, st).Handler()

	// Invalid jsonrpc version rejected with -32600.
	badVer := callMCP(t, h, map[string]any{"id": 1, "method": "tools/list"})
	if badVer.Error == nil || badVer.Error.Code != -32600 {
		t.Fatalf("expected -32600 for missing jsonrpc 2.0, got %+v", badVer)
	}

	cases := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"empty_tile_id", "cyberdeck_set_tile_status", map[string]any{"tileId": "  ", "state": "running"}},
		{"invalid_state", "cyberdeck_set_tile_status", map[string]any{"tileId": "a1", "state": "exploded"}},
		{"float_progress", "cyberdeck_set_tile_status", map[string]any{"tileId": "a1", "state": "running", "progress": 12.5}},
		{"progress_oob", "cyberdeck_set_tile_status", map[string]any{"tileId": "a1", "state": "running", "progress": 150}},
		{"tokens_overflow", "cyberdeck_set_tile_status", map[string]any{"tileId": "a1", "state": "running", "tokensUsed": 1e20}},
		{"negative_cost", "cyberdeck_set_tile_status", map[string]any{"tileId": "a1", "state": "running", "costUsd": -0.01}},
		{"invalid_notify_level", "cyberdeck_send_notification", map[string]any{"message": "hi", "level": "critical"}},
		{"approval_sub_second_timeout", "cyberdeck_request_approval", map[string]any{"title": "Deploy?", "timeoutSec": 0.15}},
		{"approval_negative_timeout", "cyberdeck_request_approval", map[string]any{"title": "Deploy?", "timeoutSec": -5}},
		{"beacon_empty_command", "cyberdeck_set_beacon", map[string]any{"state": "pass", "command": " "}},
		{"focus_bad_action", "cyberdeck_set_focus", map[string]any{"action": "nap"}},
		{"focus_bad_workmin", "cyberdeck_set_focus", map[string]any{"action": "start", "workMin": 200}},
	}
	for i, tc := range cases {
		resp := callMCP(t, h, map[string]any{
			"jsonrpc": "2.0",
			"id":      300 + i,
			"method":  "tools/call",
			"params":  map[string]any{"name": tc.tool, "arguments": tc.args},
		})
		if !strings.Contains(string(mustJSON(resp.Result)), `"isError":true`) {
			t.Fatalf("%s: expected isError=true, got %+v", tc.name, resp.Result)
		}
	}
}
