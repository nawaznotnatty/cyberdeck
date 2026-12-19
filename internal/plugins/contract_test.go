package plugins

import (
"context"
"net/http/httptest"
"strings"
"sync/atomic"
"testing"
"time"

"github.com/coder/websocket"
"github.com/coder/websocket/wsjson"
)

func TestContractIPCDisconnectAndEnvelopeValidation(t *testing.T) {
var disconnected atomic.Bool
h := NewHandler(
WithDenyContext(func(IPCContext) error { return nil }),
WithStateSnapshot(func(IPCContext) (any, error) { return map[string]any{"ok": true}, nil }),
WithOnDisconnect(func() { disconnected.Store(true) }),
)
srv := httptest.NewServer(h)
defer srv.Close()

ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
defer cancel()

wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
conn, _, err := websocket.Dial(ctx, wsURL, nil)
if err != nil {
t.Fatalf("Dial: %v", err)
}
defer conn.Close(websocket.StatusNormalClosure, "")

bad := IPCEnvelope{
IPCVersion: "1.0",
Context:    IPCContext{DeviceID: "d1", PageID: "p1", WidgetID: "w1"},
Method:     "state.snapshot",
}

for i := 0; i < MaxViolations; i++ {
if err := wsjson.Write(ctx, conn, bad); err != nil {
t.Fatalf("Write #%d: %v", i+1, err)
}
var resp IPCEnvelope
if err := wsjson.Read(ctx, conn, &resp); err != nil {
t.Fatalf("Read #%d: %v", i+1, err)
}
if resp.Error == nil || resp.Error["code"] != "invalid_envelope" {
t.Fatalf("resp #%d error = %+v, want code=invalid_envelope", i+1, resp.Error)
}
}

var extra IPCEnvelope
if err := wsjson.Read(ctx, conn, &extra); err == nil {
t.Fatalf("expected disconnect after %d invalid_envelope violations, got %+v", MaxViolations, extra)
}

deadline := time.Now().Add(time.Second)
for !disconnected.Load() && time.Now().Before(deadline) {
time.Sleep(10 * time.Millisecond)
}
if !disconnected.Load() {
t.Fatal("WithOnDisconnect callback did not fire on policy-violation disconnect")
}
}
