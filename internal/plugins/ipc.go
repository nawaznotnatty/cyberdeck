// Package plugins provides plugin IPC handling per PROTOCOL.md §6.
package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// MaxViolations is the number of protocol violations before disconnect.
const MaxViolations = 3

// ViolationTracker tracks protocol violations for a connection.
type ViolationTracker struct {
	mu           sync.Mutex
	violations   int
	disconnected bool
}

// Record increments the violation count and returns whether to disconnect.
func (v *ViolationTracker) Record() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.disconnected {
		return true
	}
	v.violations++
	if v.violations >= MaxViolations {
		v.disconnected = true
		return true
	}
	return false
}

// Count returns the current violation count.
func (v *ViolationTracker) Count() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.violations
}

// IsDisconnected returns whether the connection has been terminated.
func (v *ViolationTracker) IsDisconnected() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.disconnected
}

// Valid methods from PROTOCOL.md §6.2 closed surface.
var validMethods = map[string]struct{}{
	"telemetry.query":  {},
	"tile.setStatus":   {},
	"request.approval": {},
	"action.trigger":   {},
	"state.snapshot":   {},
}

// IPCEnvelope is the protocol message format from PROTOCOL.md §6.1.
type IPCEnvelope struct {
	IPCVersion string         `json:"ipc_version"`
	Context    IPCContext     `json:"context"`
	MsgType    string         `json:"msg_type"`
	ID         string         `json:"id"`
	Method     string         `json:"method"`
	Params     map[string]any `json:"params,omitempty"`
	Result     map[string]any `json:"result,omitempty"`
	Error      map[string]any `json:"error,omitempty"`
}

// IPCContext identifies the target for plugin messages.
type IPCContext struct {
	DeviceID string `json:"device_id"`
	PageID   string `json:"page_id"`
	WidgetID string `json:"widget_id"`
}

// IPCError represents a protocol error.
type IPCError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Context string `json:"context,omitempty"`
}

// Error implements the error interface.
func (e IPCError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Handler processes plugin IPC messages.
type Handler struct {
	onTelemetryQuery  func(ctx IPCContext, channels []string) (any, error)
	onTileStatus      func(ctx IPCContext, params map[string]any) error
	onRequestApproval func(ctx IPCContext, prompt string, actions []string) (any, error)
	onActionTrigger   func(ctx IPCContext, params map[string]any) error
	onStateSnapshot   func(ctx IPCContext) (any, error)
	denyContext       func(ctx IPCContext) error
	onDisconnect      func()
}

// HandlerOption configures a Handler.
type HandlerOption func(*Handler)

// WithTelemetryQuery sets the telemetry.query handler.
func WithTelemetryQuery(fn func(ctx IPCContext, channels []string) (any, error)) HandlerOption {
	return func(h *Handler) {
		h.onTelemetryQuery = fn
	}
}

// WithTileStatus sets the tile.setStatus handler.
func WithTileStatus(fn func(ctx IPCContext, params map[string]any) error) HandlerOption {
	return func(h *Handler) {
		h.onTileStatus = fn
	}
}

// WithRequestApproval sets the request.approval handler.
func WithRequestApproval(fn func(ctx IPCContext, prompt string, actions []string) (any, error)) HandlerOption {
	return func(h *Handler) {
		h.onRequestApproval = fn
	}
}

// WithActionTrigger sets the action.trigger handler.
func WithActionTrigger(fn func(ctx IPCContext, params map[string]any) error) HandlerOption {
	return func(h *Handler) {
		h.onActionTrigger = fn
	}
}

// WithStateSnapshot sets the state.snapshot handler.
func WithStateSnapshot(fn func(ctx IPCContext) (any, error)) HandlerOption {
	return func(h *Handler) {
		h.onStateSnapshot = fn
	}
}

// WithDenyContext sets the context denial callback.
func WithDenyContext(fn func(ctx IPCContext) error) HandlerOption {
	return func(h *Handler) {
		h.denyContext = fn
	}
}

// WithOnDisconnect sets a callback invoked when a plugin IPC connection terminates.
func WithOnDisconnect(fn func()) HandlerOption {
	return func(h *Handler) {
		h.onDisconnect = fn
	}
}

// NewHandler creates a new IPC handler with the given options.
func NewHandler(opts ...HandlerOption) *Handler {
	h := &Handler{
		denyContext: defaultDenyContext,
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

func defaultDenyContext(ctx IPCContext) error {
	return errors.New("context denied")
}

// writeJSON writes a JSON response with the given status code.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ServeHTTP handles WebSocket connections for plugin IPC.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() {
		conn.Close(websocket.StatusNormalClosure, "close")
		if h.onDisconnect != nil {
			h.onDisconnect()
		}
	}()

	// Create per-connection violation tracker for isolation
	tracker := &ViolationTracker{}

	// Read loop
	for {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		var envelope IPCEnvelope
		if err := wsjson.Read(ctx, conn, &envelope); err != nil {
			cancel()
			// Connection closed or error
			return
		}
		cancel()

		// Validate IPC version
		if envelope.IPCVersion != "1.0" {
			if tracker.Record() {
				sendError(conn, envelope.ID, IPCError{
					Code:    "version_mismatch",
					Message: "ipc_version must be 1.0",
				})
				conn.Close(websocket.StatusPolicyViolation, "protocol violation")
				return
			}
			sendError(conn, envelope.ID, IPCError{
				Code:    "version_mismatch",
				Message: "ipc_version must be 1.0",
			})
			continue
		}

		// Validate required envelope fields (msg_type and id)
		if strings.TrimSpace(envelope.MsgType) == "" || strings.TrimSpace(envelope.ID) == "" {
			if tracker.Record() {
				sendError(conn, envelope.ID, IPCError{
					Code:    "invalid_envelope",
					Message: "msg_type and id are required",
				})
				conn.Close(websocket.StatusPolicyViolation, "protocol violation")
				return
			}
			sendError(conn, envelope.ID, IPCError{
				Code:    "invalid_envelope",
				Message: "msg_type and id are required",
			})
			continue
		}

		// Validate method against closed surface
		if _, ok := validMethods[envelope.Method]; !ok {
			if tracker.Record() {
				sendError(conn, envelope.ID, IPCError{
					Code:    "unknown_method",
					Message: fmt.Sprintf("method %q not in closed surface", envelope.Method),
				})
				conn.Close(websocket.StatusPolicyViolation, "protocol violation")
				return
			}
			sendError(conn, envelope.ID, IPCError{
				Code:    "unknown_method",
				Message: fmt.Sprintf("method %q not in closed surface", envelope.Method),
			})
			continue
		}

		// Check context authorization
		if h.denyContext != nil {
			if err := h.denyContext(envelope.Context); err != nil {
				if tracker.Record() {
					sendError(conn, envelope.ID, IPCError{
						Code:    "ctx_denied",
						Message: "context not authorized for this plugin",
						Context: fmt.Sprintf("%s/%s/%s", envelope.Context.DeviceID, envelope.Context.PageID, envelope.Context.WidgetID),
					})
					conn.Close(websocket.StatusPolicyViolation, "protocol violation")
					return
				}
				sendError(conn, envelope.ID, IPCError{
					Code:    "ctx_denied",
					Message: "context not authorized for this plugin",
					Context: fmt.Sprintf("%s/%s/%s", envelope.Context.DeviceID, envelope.Context.PageID, envelope.Context.WidgetID),
				})
				continue
			}
		}

		// Route to method handler (check for per-connection disconnected state)
		if tracker.IsDisconnected() {
			sendError(conn, envelope.ID, IPCError{
				Code:    "ctx_denied",
				Message: "handler connection disconnected",
			})
			continue
		}
		h.routeMethod(conn, envelope, tracker)
	}
}

func (h *Handler) routeMethod(conn *websocket.Conn, env IPCEnvelope, tracker *ViolationTracker) {
	ctx := context.Background()

	switch env.Method {
	case "telemetry.query":
		h.handleTelemetryQuery(ctx, conn, env, tracker)
	case "tile.setStatus":
		h.handleTileStatus(ctx, conn, env, tracker)
	case "request.approval":
		h.handleRequestApproval(ctx, conn, env, tracker)
	case "action.trigger":
		h.handleActionTrigger(ctx, conn, env, tracker)
	case "state.snapshot":
		h.handleStateSnapshot(ctx, conn, env, tracker)
	}
}

func (h *Handler) handleTelemetryQuery(ctx context.Context, conn *websocket.Conn, env IPCEnvelope, tracker *ViolationTracker) {
	if tracker.IsDisconnected() {
		sendError(conn, env.ID, IPCError{
			Code:    "ctx_denied",
			Message: "handler connection disconnected",
		})
		return
	}
	params := env.Params
	if params == nil {
		sendError(conn, env.ID, IPCError{
			Code:    "invalid_params",
			Message: "params.channel required for telemetry.query",
		})
		return
	}

	channels, ok := params["channels"].([]any)
	if !ok {
		sendError(conn, env.ID, IPCError{
			Code:    "invalid_params",
			Message: "channels must be an array",
		})
		return
	}

	if h.onTelemetryQuery == nil {
		sendError(conn, env.ID, IPCError{
			Code:    "not_implemented",
			Message: "telemetry.query not implemented",
		})
		return
	}

	channelStrs := make([]string, 0, len(channels))
	for _, c := range channels {
		if s, ok := c.(string); ok {
			channelStrs = append(channelStrs, s)
		}
	}

	result, err := h.onTelemetryQuery(env.Context, channelStrs)
	if err != nil {
		sendError(conn, env.ID, IPCError{
			Code:    "handler_error",
			Message: err.Error(),
		})
		return
	}

	sendResult(conn, env.ID, result)
}

func (h *Handler) handleTileStatus(ctx context.Context, conn *websocket.Conn, env IPCEnvelope, tracker *ViolationTracker) {
	if tracker.IsDisconnected() {
		sendError(conn, env.ID, IPCError{
			Code:    "ctx_denied",
			Message: "handler connection disconnected",
		})
		return
	}
	if h.onTileStatus == nil {
		sendError(conn, env.ID, IPCError{
			Code:    "not_implemented",
			Message: "tile.setStatus not implemented",
		})
		return
	}

	if err := h.onTileStatus(env.Context, env.Params); err != nil {
		sendError(conn, env.ID, IPCError{
			Code:    "handler_error",
			Message: err.Error(),
		})
		return
	}

	// Success response
	result := map[string]any{"status": "ok"}
	sendResult(conn, env.ID, result)
}

func (h *Handler) handleRequestApproval(ctx context.Context, conn *websocket.Conn, env IPCEnvelope, tracker *ViolationTracker) {
	if tracker.IsDisconnected() {
		sendError(conn, env.ID, IPCError{
			Code:    "ctx_denied",
			Message: "handler connection disconnected",
		})
		return
	}
	params := env.Params
	if params == nil {
		sendError(conn, env.ID, IPCError{
			Code:    "invalid_params",
			Message: "params.prompt required for request.approval",
		})
		return
	}

	prompt, _ := params["prompt"].(string)
	actions, _ := params["actions"].([]any)

	actionStrs := make([]string, 0, len(actions))
	for _, a := range actions {
		if s, ok := a.(string); ok {
			actionStrs = append(actionStrs, s)
		}
	}

	if h.onRequestApproval == nil {
		sendError(conn, env.ID, IPCError{
			Code:    "not_implemented",
			Message: "request.approval not implemented",
		})
		return
	}

	result, err := h.onRequestApproval(env.Context, prompt, actionStrs)
	if err != nil {
		sendError(conn, env.ID, IPCError{
			Code:    "handler_error",
			Message: err.Error(),
		})
		return
	}

	sendResult(conn, env.ID, result)
}

func (h *Handler) handleActionTrigger(ctx context.Context, conn *websocket.Conn, env IPCEnvelope, tracker *ViolationTracker) {
	if tracker.IsDisconnected() {
		sendError(conn, env.ID, IPCError{
			Code:    "ctx_denied",
			Message: "handler connection disconnected",
		})
		return
	}
	if h.onActionTrigger == nil {
		sendError(conn, env.ID, IPCError{
			Code:    "not_implemented",
			Message: "action.trigger not implemented",
		})
		return
	}

	if err := h.onActionTrigger(env.Context, env.Params); err != nil {
		sendError(conn, env.ID, IPCError{
			Code:    "handler_error",
			Message: err.Error(),
		})
		return
	}

	result := map[string]any{"status": "ok"}
	sendResult(conn, env.ID, result)
}

func (h *Handler) handleStateSnapshot(ctx context.Context, conn *websocket.Conn, env IPCEnvelope, tracker *ViolationTracker) {
	if tracker.IsDisconnected() {
		sendError(conn, env.ID, IPCError{
			Code:    "ctx_denied",
			Message: "handler connection disconnected",
		})
		return
	}
	if h.onStateSnapshot == nil {
		sendError(conn, env.ID, IPCError{
			Code:    "not_implemented",
			Message: "state.snapshot not implemented",
		})
		return
	}

	result, err := h.onStateSnapshot(env.Context)
	if err != nil {
		sendError(conn, env.ID, IPCError{
			Code:    "handler_error",
			Message: err.Error(),
		})
		return
	}

	sendResult(conn, env.ID, result)
}

// sendError sends an error response to the client.
func sendError(conn *websocket.Conn, id string, err IPCError) {
	resp := IPCEnvelope{
		ID: id,
		Error: map[string]any{
			"code":    err.Code,
			"message": err.Message,
		},
	}
	if err.Context != "" {
		resp.Error["context"] = err.Context
	}
	_ = wsjson.Write(context.Background(), conn, resp)
}

// sendResult sends a success response to the client.
func sendResult(conn *websocket.Conn, id string, result any) {
	var resultMap map[string]any
	if result != nil {
		if m, ok := result.(map[string]any); ok {
			resultMap = m
		} else {
			// Wrap non-map results
			resultMap = map[string]any{"value": result}
		}
	}
	resp := IPCEnvelope{
		ID:     id,
		Result: resultMap,
	}
	_ = wsjson.Write(context.Background(), conn, resp)
}

// PluginIPC wraps the Handler with plugin-specific logic.
type PluginIPC struct {
	handler    *Handler
	mu         sync.Mutex
	violations map[string]int // pluginName -> violation count
	safeMode   bool
}

// NewPluginIPC creates a new PluginIPC.
func NewPluginIPC(plugin *Plugin, opts ...HandlerOption) *PluginIPC {
	return &PluginIPC{
		handler:    NewHandler(opts...),
		violations: make(map[string]int),
	}
}

// SetSafeMode enables or disables SafeMode.
// When enabled, ServeHTTP returns HTTP 403 with safe_mode_denied error
// before any WebSocket upgrade attempt.
func (p *PluginIPC) SetSafeMode(enabled bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.safeMode = enabled
}

// Handler returns the underlying HTTP handler.
func (p *PluginIPC) Handler() http.Handler {
	return p
}

// ServeHTTP implements http.Handler.
func (p *PluginIPC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	if p.safeMode {
		p.mu.Unlock()
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "safe_mode_denied"})
		return
	}
	p.mu.Unlock()
	p.handler.ServeHTTP(w, r)
}

// RecordViolation increments violations for a plugin and returns whether max reached.
func (p *PluginIPC) RecordViolation() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.violations["default"]++
	return p.violations["default"] >= MaxViolations
}

// Violations returns the current violation count.
func (p *PluginIPC) Violations() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.violations["default"]
}

// String returns a debug representation.
func (e IPCEnvelope) String() string {
	return fmt.Sprintf("IPCEnvelope{Version:%s Method:%s ID:%s}", e.IPCVersion, e.Method, e.ID)
}

// Validate performs basic envelope validation.
func (e *IPCEnvelope) Validate() error {
	if strings.TrimSpace(e.IPCVersion) == "" {
		return errors.New("ipc_version required")
	}
	if e.IPCVersion != "1.0" {
		return errors.New("ipc_version must be 1.0")
	}
	if e.MsgType == "" {
		return errors.New("msg_type required")
	}
	if e.ID == "" {
		return errors.New("id required")
	}
	if strings.TrimSpace(e.Method) == "" {
		return errors.New("method required")
	}
	// Validate context
	if e.Context.DeviceID == "" {
		return errors.New("context.device_id required")
	}
	if e.Context.PageID == "" {
		return errors.New("context.page_id required")
	}
	if e.Context.WidgetID == "" {
		return errors.New("context.widget_id required")
	}
	return nil
}
