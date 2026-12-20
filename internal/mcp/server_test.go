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

	"github.com/cyberdeck-app/cyberdeck/internal/app"
	"github.com/cyberdeck-app/cyberdeck/internal/domain"
	"github.com/cyberdeck-app/cyberdeck/internal/infra/store"
	"github.com/cyberdeck-app/cyberdeck/internal/providers"
	"github.com/cyberdeck-app/cyberdeck/internal/transport"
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
	h := NewServer(eng, st).Handler()

	// Initialize & list tools.
	initResp := callMCP(t, h, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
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

	// Approval timeout test (bounded short timeout).
	aprResp := callMCP(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params":  map[string]any{"name": "cyberdeck_request_approval", "arguments": map[string]any{"title": "Deploy?", "timeoutSec": 0.15}},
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

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
