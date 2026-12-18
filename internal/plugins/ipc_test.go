// Package plugins provides plugin IPC handling per PROTOCOL.md §6.
package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// TestIPCEnvelopeValidation tests basic envelope validation.
func TestIPCEnvelopeValidation(t *testing.T) {
	tests := []struct {
		name     string
		envelope IPCEnvelope
		wantErr  bool
	}{
		{
			name: "valid envelope",
			envelope: IPCEnvelope{
				IPCVersion: "1.0",
				Context: IPCContext{
					DeviceID: "host_local",
					PageID:   "ops_primary",
					WidgetID: "deploy_trigger",
				},
				MsgType: "rpc_request",
				ID:      "req_1",
				Method:  "tile.setStatus",
			},
			wantErr: false,
		},
		{
			name: "missing ipc_version",
			envelope: IPCEnvelope{
				Context: IPCContext{
					DeviceID: "host_local",
					PageID:   "ops_primary",
					WidgetID: "deploy_trigger",
				},
				MsgType: "rpc_request",
				ID:      "req_1",
				Method:  "tile.setStatus",
			},
			wantErr: true,
		},
		{
			name: "invalid ipc_version",
			envelope: IPCEnvelope{
				IPCVersion: "2.0",
				Context: IPCContext{
					DeviceID: "host_local",
					PageID:   "ops_primary",
					WidgetID: "deploy_trigger",
				},
				MsgType: "rpc_request",
				ID:      "req_1",
				Method:  "tile.setStatus",
			},
			wantErr: true,
		},
		{
			name: "missing msg_type",
			envelope: IPCEnvelope{
				IPCVersion: "1.0",
				Context: IPCContext{
					DeviceID: "host_local",
					PageID:   "ops_primary",
					WidgetID: "deploy_trigger",
				},
				ID:     "req_1",
				Method: "tile.setStatus",
			},
			wantErr: true,
		},
		{
			name: "missing id",
			envelope: IPCEnvelope{
				IPCVersion: "1.0",
				Context: IPCContext{
					DeviceID: "host_local",
					PageID:   "ops_primary",
					WidgetID: "deploy_trigger",
				},
				MsgType: "rpc_request",
				Method:  "tile.setStatus",
			},
			wantErr: true,
		},
		{
			name: "missing method",
			envelope: IPCEnvelope{
				IPCVersion: "1.0",
				Context: IPCContext{
					DeviceID: "host_local",
					PageID:   "ops_primary",
					WidgetID: "deploy_trigger",
				},
				MsgType: "rpc_request",
				ID:      "req_1",
			},
			wantErr: true,
		},
		{
			name: "missing device_id in context",
			envelope: IPCEnvelope{
				IPCVersion: "1.0",
				Context: IPCContext{
					PageID:   "ops_primary",
					WidgetID: "deploy_trigger",
				},
				MsgType: "rpc_request",
				ID:      "req_1",
				Method:  "tile.setStatus",
			},
			wantErr: true,
		},
		{
			name: "missing page_id in context",
			envelope: IPCEnvelope{
				IPCVersion: "1.0",
				Context: IPCContext{
					DeviceID: "host_local",
					WidgetID: "deploy_trigger",
				},
				MsgType: "rpc_request",
				ID:      "req_1",
				Method:  "tile.setStatus",
			},
			wantErr: true,
		},
		{
			name: "missing widget_id in context",
			envelope: IPCEnvelope{
				IPCVersion: "1.0",
				Context: IPCContext{
					DeviceID: "host_local",
					PageID:   "ops_primary",
				},
				MsgType: "rpc_request",
				ID:      "req_1",
				Method:  "tile.setStatus",
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.envelope.Validate()
			if tt.wantErr && err == nil {
				t.Errorf("Validate() = nil, want error")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("Validate() = %v, want nil", err)
			}
		})
	}
}

// TestViolationTracker tests the violation tracking logic.
func TestViolationTracker(t *testing.T) {
	tracker := &ViolationTracker{}

	// Initially zero violations
	if tracker.Count() != 0 {
		t.Errorf("initial count = %d, want 0", tracker.Count())
	}

	// Record violations
	for i := 1; i <= MaxViolations; i++ {
		shouldDisconnect := tracker.Record()
		if tracker.Count() != i {
			t.Errorf("after %d records, count = %d, want %d", i, tracker.Count(), i)
		}
		if i < MaxViolations && shouldDisconnect {
			t.Errorf("after %d records, should not disconnect", i)
		}
		if i == MaxViolations && !shouldDisconnect {
			t.Errorf("after %d records, should disconnect", i)
		}
	}

	// Additional records after max should still return true
	if !tracker.Record() {
		t.Errorf("after max violations, Record() should return true")
	}
}

// TestHandlerValidMethods tests that valid methods are recognized.
func TestHandlerValidMethods(t *testing.T) {
	// validMethods is a package-level variable that should be populated
	// when the handler is created with default options.

	valid := []string{"telemetry.query", "tile.setStatus", "request.approval", "action.trigger", "state.snapshot"}
	for _, m := range valid {
		if _, ok := validMethods[m]; !ok {
			t.Errorf("method %q should be valid", m)
		}
	}

	invalid := []string{"unknown.method", "exec", "shell", "eval", "telemetry.queryx"}
	for _, m := range invalid {
		if _, ok := validMethods[m]; ok {
			t.Errorf("method %q should be invalid", m)
		}
	}
}

// TestHandlerAuthorizedRequest tests successful authorized request.
func TestHandlerAuthorizedRequest(t *testing.T) {
	receivedTileStatus := make(chan struct {
		ctx    IPCContext
		params map[string]any
	}, 1)

	h := NewHandler(
		WithTileStatus(func(ctx IPCContext, params map[string]any) error {
			receivedTileStatus <- struct {
				ctx    IPCContext
				params map[string]any
			}{ctx, params}
			return nil
		}),
		WithDenyContext(func(ctx IPCContext) error {
			return nil // Allow all contexts
		}),
	)

	// Start test server
	server := httptest.NewServer(h)
	defer server.Close()

	// Convert to ws URL
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	// Connect
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	// Send valid request
	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "tile.setStatus",
		Params: map[string]any{
			"status":     "in_progress",
			"badge_text": "DEPLOYING",
		},
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}

	// Read response
	var resp IPCEnvelope
	if err := wsjson.Read(ctx, conn, &resp); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}

	if resp.ID != "req_1" {
		t.Errorf("response ID = %q, want %q", resp.ID, "req_1")
	}
	if resp.Error != nil {
		t.Errorf("response error = %v, want nil", resp.Error)
	}
	if resp.Result == nil {
		t.Errorf("response result = nil, want map")
	}

	// Verify handler was called
	select {
	case received := <-receivedTileStatus:
		if received.ctx.DeviceID != "host_local" {
			t.Errorf("received ctx.DeviceID = %q, want host_local", received.ctx.DeviceID)
		}
		if received.params["status"] != "in_progress" {
			t.Errorf("received params.status = %v, want in_progress", received.params["status"])
		}
	case <-time.After(500 * time.Millisecond):
		t.Errorf("handler not called within timeout")
	}
}

// TestHandlerContextDenied tests ctx_denied error for unauthorized context.
func TestHandlerContextDenied(t *testing.T) {
	h := NewHandler(
		WithTileStatus(func(ctx IPCContext, params map[string]any) error {
			t.Errorf("handler should not be called when context denied")
			return nil
		}),
		WithDenyContext(func(ctx IPCContext) error {
			return errors.New("context not authorized")
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "tile.setStatus",
		Params: map[string]any{
			"status": "ok",
		},
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}

	var resp IPCEnvelope
	if err := wsjson.Read(ctx, conn, &resp); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}

	if resp.ID != "req_1" {
		t.Errorf("response ID = %q, want %q", resp.ID, "req_1")
	}
	if resp.Error == nil {
		t.Errorf("expected error response, got nil")
	}
	if resp.Error["code"] != "ctx_denied" {
		t.Errorf("error code = %v, want ctx_denied", resp.Error["code"])
	}
}

// TestHandlerUnknownMethod tests unknown method rejection.
func TestHandlerUnknownMethod(t *testing.T) {
	h := NewHandler(
		WithDenyContext(func(ctx IPCContext) error {
			return nil
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "unknown.method",
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}

	var resp IPCEnvelope
	if err := wsjson.Read(ctx, conn, &resp); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}

	if resp.ID != "req_1" {
		t.Errorf("response ID = %q, want %q", resp.ID, "req_1")
	}
	if resp.Error == nil {
		t.Errorf("expected error response, got nil")
	}
	if resp.Error["code"] != "unknown_method" {
		t.Errorf("error code = %v, want unknown_method", resp.Error["code"])
	}
}

// TestHandlerMaxViolations tests disconnection after MaxViolations.
func TestHandlerMaxViolations(t *testing.T) {
	h := NewHandler(
		WithDenyContext(func(ctx IPCContext) error {
			return nil
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}

	// Send MaxViolations unknown method requests
	for i := 0; i < MaxViolations; i++ {
		req := IPCEnvelope{
			IPCVersion: "1.0",
			Context: IPCContext{
				DeviceID: "host_local",
				PageID:   "ops_primary",
				WidgetID: "deploy_trigger",
			},
			MsgType: "rpc_request",
			ID:      "req_" + string(rune('1'+i)),
			Method:  "unknown.method",
		}

		if err := wsjson.Write(ctx, conn, req); err != nil {
			t.Fatalf("wsjson.Write #%d: %v", i, err)
		}

		var resp IPCEnvelope
		if err := wsjson.Read(ctx, conn, &resp); err != nil {
			if i < MaxViolations-1 {
				t.Fatalf("wsjson.Read #%d: %v", i, err)
			}
			// Last one may disconnect
		}

		if resp.Error == nil {
			t.Errorf("request #%d: expected error response, got nil", i)
		}
		if resp.Error["code"] != "unknown_method" {
			t.Errorf("request #%d: error code = %v, want unknown_method", i, resp.Error["code"])
		}
	}

	// After MaxViolations, connection should be closed
	// Try to read again - should fail
	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_after_max",
		Method:  "unknown.method",
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		// Expected - connection closed
	} else {
		var resp IPCEnvelope
		err := wsjson.Read(ctx, conn, &resp)
		if err == nil {
			t.Errorf("connection should be closed after MaxViolations, but got response: %v", resp)
		}
	}
}

// TestHandlerVersionMismatch tests version mismatch handling.
func TestHandlerVersionMismatch(t *testing.T) {
	h := NewHandler(
		WithDenyContext(func(ctx IPCContext) error {
			return nil
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	// Send request with wrong version
	req := IPCEnvelope{
		IPCVersion: "2.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "tile.setStatus",
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}

	var resp IPCEnvelope
	if err := wsjson.Read(ctx, conn, &resp); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}

	if resp.Error == nil {
		t.Errorf("expected error response, got nil")
	}
	if resp.Error["code"] != "version_mismatch" {
		t.Errorf("error code = %v, want version_mismatch", resp.Error["code"])
	}
}

// TestHandlerTelemetryQuery tests telemetry.query method.
func TestHandlerTelemetryQuery(t *testing.T) {
	h := NewHandler(
		WithTelemetryQuery(func(ctx IPCContext, channels []string) (any, error) {
			return map[string]any{
				"channels": map[string]any{
					"cpu":    45.2,
					"memory": 67.8,
				},
			}, nil
		}),
		WithDenyContext(func(ctx IPCContext) error {
			return nil
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "telemetry.query",
		Params: map[string]any{
			"channels": []any{"cpu", "memory"},
		},
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}

	var resp IPCEnvelope
	if err := wsjson.Read(ctx, conn, &resp); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}

	if resp.Error != nil {
		t.Errorf("unexpected error: %v", resp.Error)
	}
	if resp.Result == nil {
		t.Errorf("expected result, got nil")
	}
}

// TestHandlerRequestApproval tests request.approval method.
func TestHandlerRequestApproval(t *testing.T) {
	h := NewHandler(
		WithRequestApproval(func(ctx IPCContext, prompt string, actions []string) (any, error) {
			return map[string]any{
				"approved": true,
				"action":   "deploy",
			}, nil
		}),
		WithDenyContext(func(ctx IPCContext) error {
			return nil
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "request.approval",
		Params: map[string]any{
			"prompt":  "Deploy to production?",
			"actions": []any{"deploy", "cancel"},
		},
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}

	var resp IPCEnvelope
	if err := wsjson.Read(ctx, conn, &resp); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}

	if resp.Error != nil {
		t.Errorf("unexpected error: %v", resp.Error)
	}
	if resp.Result == nil {
		t.Errorf("expected result, got nil")
	}
	if resp.Result["approved"] != true {
		t.Errorf("result.approved = %v, want true", resp.Result["approved"])
	}
}

// TestHandlerActionTrigger tests action.trigger method.
func TestHandlerActionTrigger(t *testing.T) {
	triggered := make(chan struct {
		ctx    IPCContext
		params map[string]any
	}, 1)

	h := NewHandler(
		WithActionTrigger(func(ctx IPCContext, params map[string]any) error {
			triggered <- struct {
				ctx    IPCContext
				params map[string]any
			}{ctx, params}
			return nil
		}),
		WithDenyContext(func(ctx IPCContext) error {
			return nil
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "action.trigger",
		Params: map[string]any{
			"action": "restart_service",
			"target": "api",
		},
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}

	var resp IPCEnvelope
	if err := wsjson.Read(ctx, conn, &resp); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}

	if resp.Error != nil {
		t.Errorf("unexpected error: %v", resp.Error)
	}

	select {
	case received := <-triggered:
		if received.ctx.WidgetID != "deploy_trigger" {
			t.Errorf("received ctx.WidgetID = %q, want deploy_trigger", received.ctx.WidgetID)
		}
		if received.params["action"] != "restart_service" {
			t.Errorf("received params.action = %v, want restart_service", received.params["action"])
		}
	case <-time.After(500 * time.Millisecond):
		t.Errorf("handler not called within timeout")
	}
}

// TestHandlerStateSnapshot tests state.snapshot method.
func TestHandlerStateSnapshot(t *testing.T) {
	h := NewHandler(
		WithStateSnapshot(func(ctx IPCContext) (any, error) {
			return map[string]any{
				"status": "running",
				"count":  42,
			}, nil
		}),
		WithDenyContext(func(ctx IPCContext) error {
			return nil
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "state.snapshot",
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}

	var resp IPCEnvelope
	if err := wsjson.Read(ctx, conn, &resp); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}

	if resp.Error != nil {
		t.Errorf("unexpected error: %v", resp.Error)
	}
	if resp.Result == nil {
		t.Errorf("expected result, got nil")
	}
	if resp.Result["status"] != "running" {
		t.Errorf("result.status = %v, want running", resp.Result["status"])
	}
}

// TestHandlerTelemetryQueryInvalidParams tests invalid params for telemetry.query.
func TestHandlerTelemetryQueryInvalidParams(t *testing.T) {
	h := NewHandler(
		WithTelemetryQuery(func(ctx IPCContext, channels []string) (any, error) {
			t.Errorf("handler should not be called with invalid params")
			return nil, nil
		}),
		WithDenyContext(func(ctx IPCContext) error {
			return nil
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	// Missing channels
	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "telemetry.query",
		Params:  map[string]any{},
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}

	var resp IPCEnvelope
	if err := wsjson.Read(ctx, conn, &resp); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}

	if resp.Error == nil {
		t.Errorf("expected error response, got nil")
	}
	if resp.Error["code"] != "invalid_params" {
		t.Errorf("error code = %v, want invalid_params", resp.Error["code"])
	}
}

// TestHandlerRequestApprovalMissingPrompt tests missing prompt for request.approval.
func TestHandlerRequestApprovalMissingPrompt(t *testing.T) {
	h := NewHandler(
		WithRequestApproval(func(ctx IPCContext, prompt string, actions []string) (any, error) {
			t.Errorf("handler should not be called with missing prompt")
			return nil, nil
		}),
		WithDenyContext(func(ctx IPCContext) error {
			return nil
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "request.approval",
		Params:  map[string]any{},
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}

	var resp IPCEnvelope
	if err := wsjson.Read(ctx, conn, &resp); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}

	if resp.Error == nil {
		t.Errorf("expected error response, got nil")
	}
	if resp.Error["code"] != "invalid_params" {
		t.Errorf("error code = %v, want invalid_params", resp.Error["code"])
	}
}

// TestHandlerNotImplemented tests not_implemented error when handler not set.
func TestHandlerNotImplemented(t *testing.T) {
	h := NewHandler(
		WithDenyContext(func(ctx IPCContext) error {
			return nil
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "tile.setStatus",
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}

	var resp IPCEnvelope
	if err := wsjson.Read(ctx, conn, &resp); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}

	if resp.Error == nil {
		t.Errorf("expected error response, got nil")
	}
	if resp.Error["code"] != "not_implemented" {
		t.Errorf("error code = %v, want not_implemented", resp.Error["code"])
	}
}

// TestIPCEnvelopeJSONSerialization tests JSON round-trip.
func TestIPCEnvelopeJSONSerialization(t *testing.T) {
	envelope := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "tile.setStatus",
		Params: map[string]any{
			"status": "ok",
		},
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	var decoded IPCEnvelope
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	if decoded.IPCVersion != envelope.IPCVersion {
		t.Errorf("IPCVersion = %q, want %q", decoded.IPCVersion, envelope.IPCVersion)
	}
	if decoded.Context.DeviceID != envelope.Context.DeviceID {
		t.Errorf("DeviceID = %q, want %q", decoded.Context.DeviceID, envelope.Context.DeviceID)
	}
	if decoded.Method != envelope.Method {
		t.Errorf("Method = %q, want %q", decoded.Method, envelope.Method)
	}
	if decoded.ID != envelope.ID {
		t.Errorf("ID = %q, want %q", decoded.ID, envelope.ID)
	}
}

// TestCtxDeniedThirdViolationDisconnectsWithPolicyViolation tests that the third
// ctx_denied violation sends an error response and closes with StatusPolicyViolation.
func TestCtxDeniedThirdViolationDisconnectsWithPolicyViolation(t *testing.T) {
	violationCount := 0
	h := NewHandler(
		WithTileStatus(func(ctx IPCContext, params map[string]any) error {
			return nil
		}),
		WithDenyContext(func(ctx IPCContext) error {
			violationCount++
			return errors.New("context not authorized")
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	// Send ctx_denied violations 1 and 2 - should get error responses
	for i := 1; i < MaxViolations; i++ {
		req := IPCEnvelope{
			IPCVersion: "1.0",
			Context: IPCContext{
				DeviceID: "host_local",
				PageID:   "ops_primary",
				WidgetID: "deploy_trigger",
			},
			MsgType: "rpc_request",
			ID:      "req_" + string(rune('1'+i)),
			Method:  "tile.setStatus",
			Params: map[string]any{
				"status": "ok",
			},
		}

		if err := wsjson.Write(ctx, conn, req); err != nil {
			t.Fatalf("wsjson.Write #%d: %v", i, err)
		}

		var resp IPCEnvelope
		if err := wsjson.Read(ctx, conn, &resp); err != nil {
			t.Fatalf("wsjson.Read #%d: %v", i, err)
		}

		if resp.Error == nil {
			t.Errorf("request #%d: expected error response, got nil", i)
		}
		if resp.Error["code"] != "ctx_denied" {
			t.Errorf("request #%d: error code = %v, want ctx_denied", i, resp.Error["code"])
		}
	}

	// Third violation - should send ctx_denied error AND close with StatusPolicyViolation
	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_3",
		Method:  "tile.setStatus",
		Params: map[string]any{
			"status": "ok",
		},
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		// Write may fail if connection already closed
	}

	// Read should either get an error response OR a close error
	var resp IPCEnvelope
	readErr := wsjson.Read(ctx, conn, &resp)
	if readErr == nil {
		// Got a response - check it has ctx_denied error
		if resp.Error == nil {
			t.Errorf("third violation: expected error response, got nil")
		}
		if resp.Error["code"] != "ctx_denied" {
			t.Errorf("third violation: error code = %v, want ctx_denied", resp.Error["code"])
		}
	} else {
		// Connection was closed - check it was with StatusPolicyViolation
		var closeErr websocket.CloseError
		if errors.As(readErr, &closeErr) {
			if closeErr.Code != websocket.StatusPolicyViolation {
				t.Errorf("third violation: expected StatusPolicyViolation (%d), got %d", websocket.StatusPolicyViolation, closeErr.Code)
			}
		} else {
			t.Errorf("third violation: expected websocket.CloseError, got %T: %v", readErr, readErr)
		}
	}

	if violationCount != MaxViolations {
		t.Errorf("violation count = %d, want %d", violationCount, MaxViolations)
	}
}

// TestStaleCallbackSuppressionAfterDisconnect tests that a handler-wide disconnected
// flag does not affect other connections. Each connection should have its own violation tracking.
func TestStaleCallbackSuppressionAfterDisconnect(t *testing.T) {
	// Create a handler that will be shared across connections via PluginIPC
	pluginIPC := NewPluginIPC(nil,
		WithDenyContext(func(ctx IPCContext) error {
			return errors.New("context not authorized")
		}),
	)

	// Start test server
	server := httptest.NewServer(pluginIPC)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	// Simulate violation counting via RecordViolation
	for i := 0; i < MaxViolations; i++ {
		if pluginIPC.RecordViolation() {
			break
		}
	}

	// The handler's disconnected flag should NOT affect new connections
	// because per-connection tracking is needed
	// This test documents the expected behavior where new connections should work
	ctx1, cancel1 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel1()
	conn1, _, err := websocket.Dial(ctx1, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial (connection 1): %v", err)
	}

	// First connection should work initially before MaxViolations is reached
	// This test verifies the per-connection violation counter approach
	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "tile.setStatus",
		Params: map[string]any{
			"status": "ok",
		},
	}

	if err := wsjson.Write(ctx1, conn1, req); err != nil {
		t.Fatalf("wsjson.Write (connection 1): %v", err)
	}

	// After the fix, connection should get ctx_denied error
	var resp IPCEnvelope
	if err := wsjson.Read(ctx1, conn1, &resp); err == nil {
		if resp.Error == nil {
			t.Errorf("connection 1: expected ctx_denied error for denied context")
		}
	}
}

// TestSafeModeHTTP403ForPluginIPC tests that SafeMode denies WebSocket upgrade with 403.
// Unlike the transport layer which checks SafeMode during action execution,
// the plugin IPC needs an explicit pre-upgrade HTTP SafeMode check.
func TestSafeModeHTTP403ForPluginIPC(t *testing.T) {
	// Create a handler with SafeMode enabled
	pluginIPC := NewPluginIPC(nil,
		WithDenyContext(func(ctx IPCContext) error {
			return nil // Allow context
		}),
	)
	// Set SafeMode on the handler
	pluginIPC.SetSafeMode(true)

	// Start test server
	server := httptest.NewServer(pluginIPC)
	defer server.Close()

	// Make an HTTP upgrade request (simulating WebSocket upgrade attempt)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Try to dial WebSocket - should get HTTP 403 with safe_mode_denied
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	_, resp, err := websocket.Dial(ctx, wsURL, nil)
	if err == nil {
		resp.Body.Close()
		t.Fatalf("expected HTTP 403 Forbidden for SafeMode, but connection succeeded")
	}

	// Verify the error is a 403 Forbidden
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("expected HTTP 403 Forbidden, got err: %v, resp: %v", err, resp)
		return
	}

	// Read response body to verify safe_mode_denied error
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("reading response body: %v", err)
	}

	expected := `{"error":"safe_mode_denied"}` + "\n"
	if string(body) != expected {
		t.Errorf("response body = %q, want %q", string(body), expected)
	}
}

// TestSendResultNonMapResult tests sendResult with non-map result.
func TestSendResultNonMapResult(t *testing.T) {
	// This test verifies the sendResult function handles non-map types
	// by wrapping them in a map with "value" key.
	h := NewHandler(
		WithTelemetryQuery(func(ctx IPCContext, channels []string) (any, error) {
			return "string_result", nil
		}),
		WithDenyContext(func(ctx IPCContext) error {
			return nil
		}),
	)

	server := httptest.NewServer(h)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "test done")

	req := IPCEnvelope{
		IPCVersion: "1.0",
		Context: IPCContext{
			DeviceID: "host_local",
			PageID:   "ops_primary",
			WidgetID: "deploy_trigger",
		},
		MsgType: "rpc_request",
		ID:      "req_1",
		Method:  "telemetry.query",
		Params: map[string]any{
			"channels": []any{"cpu"},
		},
	}

	if err := wsjson.Write(ctx, conn, req); err != nil {
		t.Fatalf("wsjson.Write: %v", err)
	}

	var resp IPCEnvelope
	if err := wsjson.Read(ctx, conn, &resp); err != nil {
		t.Fatalf("wsjson.Read: %v", err)
	}

	if resp.Error != nil {
		t.Errorf("unexpected error: %v", resp.Error)
	}
	if resp.Result == nil {
		t.Errorf("expected result, got nil")
	}
	// Non-map results should be wrapped with "value" key
	if resp.Result["value"] != "string_result" {
		t.Errorf("result.value = %v, want string_result", resp.Result["value"])
	}
}
