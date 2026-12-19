package transport

import (
"bytes"
"encoding/json"
"net/http"
"net/http/httptest"
"strings"
"testing"
"time"

"cyberdeck/internal/domain"
"cyberdeck/internal/infra/security"
"cyberdeck/internal/infra/store"
"cyberdeck/internal/mcp"
"cyberdeck/internal/plugins"
"cyberdeck/internal/providers"
)

func TestContractPhase2AdminRoutesAndHub(t *testing.T) {
dir := t.TempDir()
st, err := store.Open(dir)
if err != nil {
t.Fatalf("store.Open: %v", err)
}
sm, err := security.NewSessionManager(st)
if err != nil {
t.Fatalf("NewSessionManager: %v", err)
}
pm := security.NewPairingManager(st)
secret := "contract-launch-secret-0123456789abcdef"

plugMgr := plugins.NewManager(dir, false)
plugIPC := plugins.NewPluginIPC(nil)
mcpSrv := mcp.NewServer(mcp.Config{
Store:     st,
Providers: &providers.ProviderRegistry{},
})

ss := NewServerSet(ServerConfig{
Store:        st,
Sessions:     sm,
Pairing:      pm,
Providers:    &providers.ProviderRegistry{},
LaunchSecret: secret,
SafeMode:     true,
Plugins:      plugMgr,
PluginIPC:    plugIPC,
MCP:          mcpSrv,
})
defer ss.Close()

// 1. /api/v1/plugins, /plugin/v1, /mcp/v1 MUST be 401 without secret on Admin and 404 on Public
routes := []struct {
method string
path   string
body   string
}{
{http.MethodGet, "/api/v1/plugins", ""},
{http.MethodGet, "/plugin/v1", ""},
{http.MethodPost, "/mcp/v1", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`},
}
for _, rt := range routes {
req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body))
rec := httptest.NewRecorder()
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

// Admin with secret works for /api/v1/plugins and /mcp/v1
req := httptest.NewRequest(http.MethodGet, "/api/v1/plugins", nil)
req.Header.Set(security.LaunchSecretHeader, secret)
rec := httptest.NewRecorder()
ss.AdminHandler.ServeHTTP(rec, req)
if rec.Code != http.StatusOK {
t.Fatalf("Admin GET /api/v1/plugins with secret = %d, want 200", rec.Code)
}

req = httptest.NewRequest(http.MethodPost, "/mcp/v1", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
req.Header.Set(security.LaunchSecretHeader, secret)
rec = httptest.NewRecorder()
ss.AdminHandler.ServeHTTP(rec, req)
if rec.Code != http.StatusOK {
t.Fatalf("Admin POST /mcp/v1 with secret = %d, want 200", rec.Code)
}

// 2. Hub broadcasts both PublishStateDelta and store.DeltaFeedback
cs := ss.Hub.Register(KindWS, "", domain.Device{DeviceID: "d1"}, []domain.Scope{domain.ScopeHUDView})
defer ss.Hub.Unregister(cs)

if err := ss.Hub.PublishStateDelta("ops_primary", []map[string]any{{"widget_id": "w1"}}); err != nil {
t.Fatalf("PublishStateDelta: %v", err)
}
select {
case env := <-cs.Events():
if env.Type != TypeStateDelta || !strings.Contains(string(env.Data), "ops_primary") {
t.Fatalf("PublishStateDelta envelope = %+v, want state_delta for ops_primary", env)
}
case <-time.After(time.Second):
t.Fatal("timed out waiting for PublishStateDelta envelope")
}

st.EmitDelta(store.Delta{
Kind:    store.DeltaFeedback,
PageID:  "ops_primary",
Payload: map[string]any{"widget_id": "w1", "path": "color", "value": "#ff3333"},
})
select {
case env := <-cs.Events():
if env.Type != TypeStateDelta || !strings.Contains(string(env.Data), "#ff3333") {
t.Fatalf("DeltaFeedback envelope = %+v, want state_delta containing #ff3333", env)
}
case <-time.After(time.Second):
t.Fatal("timed out waiting for DeltaFeedback envelope")
}

// 3. Case-insensitive explicit scope "Terminal:PTY" under SafeMode -> 403 safe_mode_denied
_ = st.UpsertDevice(domain.Device{DeviceID: "d-pty", GrantedScopes: []domain.Scope{domain.ScopeTerminalPTY}})
tok, _, err := sm.Issue("d-pty", []domain.Scope{domain.ScopeTerminalPTY}, time.Hour)
if err != nil {
t.Fatalf("Issue: %v", err)
}
body, _ := json.Marshal(map[string]any{"type": "Terminal:PTY", "action": "exec", "armed": true})
req = httptest.NewRequest(http.MethodPost, "/api/v1/actions", bytes.NewReader(body))
req.Header.Set("Authorization", "Bearer "+tok)
rec = httptest.NewRecorder()
ss.PublicHandler.ServeHTTP(rec, req)
if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "safe_mode_denied") {
t.Fatalf("Terminal:PTY under SafeMode = %d %s, want 403 safe_mode_denied", rec.Code, rec.Body.String())
}
}
