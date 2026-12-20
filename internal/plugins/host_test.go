package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPluginQueuesAndContextAuth(t *testing.T) {
	t.Parallel()
	h := NewHost(false)
	defer h.Close()

	// Missing Context must fail immediately.
	if _, err := h.Invoke(context.Background(), "obs", "toggle_rec", InvokeContext{Device: "dev-1"}, nil); err == nil {
		t.Fatal("expected missing page/widgetId context to fail")
	}

	// Invoke before registration buffers inside PLUGIN_QUEUES.
	res, err := h.Invoke(context.Background(), "obs", "toggle_rec", InvokeContext{Device: "dev-1", Page: "main", WidgetID: "w-1"}, map[string]any{"scene": "A"})
	if err != nil {
		t.Fatalf("pre-reg invoke failed: %v", err)
	}
	if m, ok := res.(map[string]any); !ok || m["status"] != "queued" {
		t.Fatalf("expected queued response, got %#v", res)
	}
	if h.QueuedCount("obs") != 1 {
		t.Fatalf("expected queue depth 1, got %d", h.QueuedCount("obs"))
	}

	done := make(chan QueuedMessage, 2)
	h.SetDispatchHandler(func(ctx context.Context, pluginID string, msg QueuedMessage) (any, error) {
		done <- msg
		return "ok", nil
	})

	if err := h.Register(context.Background(), Manifest{
		ID:          "obs",
		Name:        "OBS Bridge",
		Version:     "1.0.0",
		MinProtocol: ProtocolVersion,
		Actions:     []string{"toggle_rec"},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	select {
	case msg := <-done:
		if msg.Action != "toggle_rec" || msg.Context.WidgetID != "w-1" {
			t.Fatalf("unexpected flushed message: %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for PLUGIN_QUEUES flush")
	}

	if err := h.SetEnabled("obs", false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	if _, err := h.Invoke(context.Background(), "obs", "toggle_rec", InvokeContext{Device: "dev-1", Page: "main", WidgetID: "w-1"}, nil); err == nil {
		t.Fatal("expected disabled plugin invocation to fail")
	}
}

func TestSafeModeBypassesPlugins(t *testing.T) {
	t.Parallel()
	h := NewHost(true)
	if err := h.Register(context.Background(), Manifest{ID: "x", MinProtocol: ProtocolVersion}); err == nil {
		t.Fatal("expected Register to be blocked in safe mode")
	}
	if len(h.List()) != 0 {
		t.Fatal("expected empty plugin list in safe mode")
	}
}

func TestPluginHandlerJSONEscapingAndBodyLimit(t *testing.T) {
	t.Parallel()
	h := NewHost(false)
	defer h.Close()

	// Special quotes in protocol error must still emit valid JSON with application/json content-type.
	req := httptest.NewRequest("POST", "/plugin/v1/register", strings.NewReader(`{"id":"p1","minProtocol":"bad\"proto\nline"}`))
	rec := httptest.NewRecorder()
	h.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("expected application/json, got %q", ct)
	}
	var parsed map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil || parsed["error"] == "" {
		t.Fatalf("invalid error JSON %q: %v", rec.Body.String(), err)
	}

	// Oversized payload (> 256 KiB) must be rejected cleanly.
	big := `{"id":"` + strings.Repeat("a", 300*1024) + `"}`
	recBig := httptest.NewRecorder()
	h.Handler().ServeHTTP(recBig, httptest.NewRequest("POST", "/plugin/v1/register", strings.NewReader(big)))
	if recBig.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on oversized plugin manifest, got %d", recBig.Code)
	}
}
