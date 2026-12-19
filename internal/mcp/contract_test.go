package mcp

import (
"bytes"
"context"
"encoding/json"
"net/http"
"net/http/httptest"
"strings"
"testing"

"cyberdeck/internal/domain"
"cyberdeck/internal/infra/store"
"cyberdeck/internal/providers"
)

type mockHub struct {
calls int
page  string
}

func (m *mockHub) PublishStateDelta(pageID string, deltas any) error {
m.calls++
m.page = pageID
return nil
}

type mockDispatcher struct {
actions []string
}

func (m *mockDispatcher) Dispatch(ctx context.Context, action string, params map[string]interface{}) error {
m.actions = append(m.actions, action)
return nil
}

func callRPC(t *testing.T, h http.Handler, body map[string]any) MCPResponse {
t.Helper()
b, _ := json.Marshal(body)
req := httptest.NewRequest(http.MethodPost, "/mcp/v1", bytes.NewReader(b))
rec := httptest.NewRecorder()
h.ServeHTTP(rec, req)
var resp MCPResponse
if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
t.Fatalf("decode MCPResponse (status=%d body=%q): %v", rec.Code, rec.Body.String(), err)
}
return resp
}

func TestContractMCPServer(t *testing.T) {
st, err := store.Open(t.TempDir())
if err != nil {
t.Fatalf("store.Open: %v", err)
}
_ = st.UpdateDeck(func(d *domain.Deck) error {
*d = domain.Deck{ID: "d1", Pages: []domain.Page{{ID: "ops_primary", Title: "Ops"}}}
return nil
})
hub := &mockHub{}
disp := &mockDispatcher{}
srv := NewServer(Config{
Store:      st,
Providers:  &providers.ProviderRegistry{},
Hub:        hub,
Dispatcher: disp,
SafeMode:   true,
})

// 1. initialize
r := callRPC(t, srv, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
if r.Error != nil || len(r.Result) == 0 {
t.Fatalf("initialize failed: %+v", r)
}

// 2. tools/list returns all 5 PROTOCOL.md §8.1 tools
r = callRPC(t, srv, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
if r.Error != nil {
t.Fatalf("tools/list error: %+v", r.Error)
}
rawList := string(r.Result)
for _, name := range []string{
"cyberdeck_set_tile_status",
"cyberdeck_request_approval",
"cyberdeck_get_telemetry",
"cyberdeck_list_pages",
"cyberdeck_trigger_action",
} {
if !strings.Contains(rawList, name) {
t.Fatalf("tools/list missing tool %q: %s", name, rawList)
}
}

// 3. Invalid params -> -32602
invalidCalls := []map[string]any{
{"name": "cyberdeck_set_tile_status", "arguments": map[string]any{"page_id": "ops_primary", "widget_id": "w1", "status": "bogus"}},
{"name": "cyberdeck_set_tile_status", "arguments": map[string]any{"page_id": "ops_primary", "widget_id": "w1", "status": "ok", "badge_text": strings.Repeat("A", 17)}},
{"name": "cyberdeck_request_approval", "arguments": map[string]any{"prompt": strings.Repeat("x", 141), "actions": []string{"ok"}}},
{"name": "cyberdeck_request_approval", "arguments": map[string]any{"prompt": "Deploy?", "actions": []string{}}},
}
for i, params := range invalidCalls {
r = callRPC(t, srv, map[string]any{"jsonrpc": "2.0", "id": 10 + i, "method": "tools/call", "params": params})
if r.Error == nil || r.Error.Code != -32602 {
t.Fatalf("invalid case #%d: got %+v, want JSON-RPC error -32602", i, r)
}
}

// 4. Valid set_tile_status broadcasts via Hub
r = callRPC(t, srv, map[string]any{
"jsonrpc": "2.0", "id": 20, "method": "tools/call",
"params": map[string]any{
"name":      "cyberdeck_set_tile_status",
"arguments": map[string]any{"page_id": "ops_primary", "widget_id": "w1", "status": "ok", "badge_text": "READY"},
},
})
if r.Error != nil || hub.calls != 1 || hub.page != "ops_primary" {
t.Fatalf("set_tile_status failed: resp=%+v hub=%+v", r, hub)
}

// 5. Valid list_pages reads real store
r = callRPC(t, srv, map[string]any{
"jsonrpc": "2.0", "id": 21, "method": "tools/call",
"params": map[string]any{"name": "cyberdeck_list_pages", "arguments": map[string]any{}},
})
if r.Error != nil || !strings.Contains(string(r.Result), "ops_primary") {
t.Fatalf("list_pages did not return store page: %+v", r)
}

// 6. get_telemetry handles nil provider cleanly
r = callRPC(t, srv, map[string]any{
"jsonrpc": "2.0", "id": 22, "method": "tools/call",
"params": map[string]any{"name": "cyberdeck_get_telemetry", "arguments": map[string]any{"channels": []string{"cpu"}}},
})
if r.Error != nil {
t.Fatalf("get_telemetry returned error on nil provider: %+v", r.Error)
}

// 7. trigger_action respects SafeMode on armed scopes, allows non-armed
r = callRPC(t, srv, map[string]any{
"jsonrpc": "2.0", "id": 23, "method": "tools/call",
"params": map[string]any{
"name":      "cyberdeck_trigger_action",
"arguments": map[string]any{"page_id": "ops_primary", "widget_id": "w1", "action": "terminal:open"},
},
})
if r.Error == nil || len(disp.actions) != 0 {
t.Fatalf("SafeMode failed to block terminal:open: resp=%+v actions=%v", r, disp.actions)
}

r = callRPC(t, srv, map[string]any{
"jsonrpc": "2.0", "id": 24, "method": "tools/call",
"params": map[string]any{
"name":      "cyberdeck_trigger_action",
"arguments": map[string]any{"page_id": "ops_primary", "widget_id": "w1", "action": "hud:refresh"},
},
})
if r.Error != nil || len(disp.actions) != 1 || disp.actions[0] != "hud:refresh" {
t.Fatalf("non-armed action failed: resp=%+v actions=%v", r, disp.actions)
}
}
