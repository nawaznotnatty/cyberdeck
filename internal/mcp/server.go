package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"unicode/utf8"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/engine"
	"cyberdeck/internal/infra/store"
	"cyberdeck/internal/providers"
)

const (
	errCodeParseError     = -32700
	errCodeInvalidRequest = -32600
	errCodeMethodNotFound = -32601
	errCodeInvalidParams  = -32602
	errCodeInternalError  = -32603
)

// HubPublisher broadcasts state deltas to connected clients without import cycles.
type HubPublisher interface {
	PublishStateDelta(pageID string, deltas any) error
}

// Config configures the loopback MCP JSON-RPC 2.0 server.
type Config struct {
	Store      *store.Store
	Providers  *providers.ProviderRegistry
	Hub        HubPublisher
	Dispatcher engine.ActionDispatcher
	SafeMode   bool
}

// Server serves MCP JSON-RPC 2.0 tool requests on the loopback admin listener.
type Server struct {
	mu  sync.RWMutex
	cfg Config
}

// NewServer constructs a configured MCP Server.
func NewServer(cfg Config) *Server {
	return &Server{cfg: cfg}
}

// SetHub attaches or replaces the HubPublisher after ServerSet creation.
func (s *Server) SetHub(h HubPublisher) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.Hub = h
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.HandleJSONRPC(w, r)
}

// HandleJSONRPC processes POST /mcp/v1 JSON-RPC 2.0 requests.
func (s *Server) HandleJSONRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, MCPResponse{
			JSONRPC: "2.0",
			Error:   &MCPError{Code: errCodeInvalidRequest, Message: "method must be POST"},
		})
		return
	}

	var req MCPRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusOK, MCPResponse{
			JSONRPC: "2.0",
			Error:   &MCPError{Code: errCodeParseError, Message: "invalid JSON body"},
		})
		return
	}

	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		writeRPCError(w, req.ID, errCodeInvalidRequest, "jsonrpc must be 2.0", nil)
		return
	}

	switch req.Method {
	case "initialize":
		writeRPCResult(w, req.ID, map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "cyberdeck",
				"version": "1.0.0",
			},
		})
	case "tools/list":
		writeRPCResult(w, req.ID, map[string]any{
			"tools": toolDefinitions(),
		})
	case "tools/call":
		s.handleToolCall(w, r.Context(), req)
	default:
		writeRPCError(w, req.ID, errCodeMethodNotFound, fmt.Sprintf("unknown method %q", req.Method), nil)
	}
}

func (s *Server) handleToolCall(w http.ResponseWriter, ctx context.Context, req MCPRequest) {
	var call struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if len(req.Params) == 0 || json.Unmarshal(req.Params, &call) != nil || strings.TrimSpace(call.Name) == "" {
		writeRPCError(w, req.ID, errCodeInvalidParams, "params must contain tool name", nil)
		return
	}

	switch call.Name {
	case "cyberdeck_set_tile_status":
		s.callSetTileStatus(w, req.ID, call.Arguments)
	case "cyberdeck_request_approval":
		s.callRequestApproval(w, req.ID, call.Arguments)
	case "cyberdeck_get_telemetry":
		s.callGetTelemetry(w, ctx, req.ID, call.Arguments)
	case "cyberdeck_list_pages":
		s.callListPages(w, req.ID)
	case "cyberdeck_trigger_action":
		s.callTriggerAction(w, ctx, req.ID, call.Arguments)
	default:
		writeRPCError(w, req.ID, errCodeInvalidParams, fmt.Sprintf("unknown tool %q", call.Name), nil)
	}
}

var validTileStatuses = map[string]struct{}{
	"idle":    {},
	"ok":      {},
	"warning": {},
	"error":   {},
	"pending": {},
}

func (s *Server) callSetTileStatus(w http.ResponseWriter, id any, raw json.RawMessage) {
	var args struct {
		PageID    string `json:"page_id"`
		WidgetID  string `json:"widget_id"`
		Status    string `json:"status"`
		BadgeText string `json:"badge_text"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		writeRPCError(w, id, errCodeInvalidParams, "invalid arguments for cyberdeck_set_tile_status", nil)
		return
	}
	if strings.TrimSpace(args.PageID) == "" || strings.TrimSpace(args.WidgetID) == "" {
		writeRPCError(w, id, errCodeInvalidParams, "page_id and widget_id are required", nil)
		return
	}
	if _, ok := validTileStatuses[args.Status]; !ok {
		writeRPCError(w, id, errCodeInvalidParams, fmt.Sprintf("invalid status %q", args.Status), nil)
		return
	}
	if utf8.RuneCountInString(args.BadgeText) > 16 {
		writeRPCError(w, id, errCodeInvalidParams, "badge_text exceeds maxLength 16", nil)
		return
	}

	s.mu.RLock()
	hub := s.cfg.Hub
	s.mu.RUnlock()

	if hub != nil {
		deltas := []map[string]any{
			{"widget_id": args.WidgetID, "path": "status", "value": args.Status},
		}
		if args.BadgeText != "" {
			deltas = append(deltas, map[string]any{"widget_id": args.WidgetID, "path": "badge_text", "value": args.BadgeText})
		}
		if err := hub.PublishStateDelta(args.PageID, deltas); err != nil {
			writeRPCError(w, id, errCodeInternalError, err.Error(), nil)
			return
		}
	}

	writeRPCResult(w, id, map[string]any{
		"status":     "ok",
		"page_id":    args.PageID,
		"widget_id":  args.WidgetID,
		"tile_state": args.Status,
		"badge_text": args.BadgeText,
	})
}

func (s *Server) callRequestApproval(w http.ResponseWriter, id any, raw json.RawMessage) {
	var args struct {
		Prompt         string   `json:"prompt"`
		Actions        []string `json:"actions"`
		TimeoutSeconds *int     `json:"timeout_seconds"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		writeRPCError(w, id, errCodeInvalidParams, "invalid arguments for cyberdeck_request_approval", nil)
		return
	}
	if strings.TrimSpace(args.Prompt) == "" || utf8.RuneCountInString(args.Prompt) > 140 {
		writeRPCError(w, id, errCodeInvalidParams, "prompt is required and must be <= 140 characters", nil)
		return
	}
	if len(args.Actions) < 1 || len(args.Actions) > 4 {
		writeRPCError(w, id, errCodeInvalidParams, "actions must contain between 1 and 4 items", nil)
		return
	}
	for _, a := range args.Actions {
		if strings.TrimSpace(a) == "" {
			writeRPCError(w, id, errCodeInvalidParams, "actions items must be non-empty", nil)
			return
		}
	}

	timeout := 60
	if args.TimeoutSeconds != nil {
		if *args.TimeoutSeconds <= 0 {
			writeRPCError(w, id, errCodeInvalidParams, "timeout_seconds must be positive", nil)
			return
		}
		timeout = *args.TimeoutSeconds
	}

	approvalID := newApprovalID()

	s.mu.RLock()
	hub := s.cfg.Hub
	s.mu.RUnlock()

	if hub != nil {
		_ = hub.PublishStateDelta("", []map[string]any{{
			"path": "approval.request",
			"value": map[string]any{
				"approval_id":     approvalID,
				"prompt":          args.Prompt,
				"actions":         args.Actions,
				"timeout_seconds": timeout,
			},
		}})
	}

	writeRPCResult(w, id, map[string]any{
		"approval_id":     approvalID,
		"status":          "pending",
		"timeout_seconds": timeout,
	})
}

var validTelemetryChannels = map[string]struct{}{
	"cpu":     {},
	"memory":  {},
	"network": {},
	"disk":    {},
	"audio":   {},
}

func (s *Server) callGetTelemetry(w http.ResponseWriter, ctx context.Context, id any, raw json.RawMessage) {
	var args struct {
		Channels []string `json:"channels"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || len(args.Channels) == 0 {
		writeRPCError(w, id, errCodeInvalidParams, "channels array is required", nil)
		return
	}
	for _, ch := range args.Channels {
		if _, ok := validTelemetryChannels[ch]; !ok {
			writeRPCError(w, id, errCodeInvalidParams, fmt.Sprintf("invalid telemetry channel %q", ch), nil)
			return
		}
	}

	s.mu.RLock()
	provs := s.cfg.Providers
	s.mu.RUnlock()

	if provs == nil || provs.Telemetry == nil {
		writeRPCResult(w, id, map[string]any{
			"available": false,
			"reason":    "telemetry_provider_unavailable",
			"channels":  map[string]any{},
		})
		return
	}

	snap, err := provs.Telemetry.GetSnapshot(ctx)
	if err != nil {
		writeRPCError(w, id, errCodeInternalError, err.Error(), nil)
		return
	}

	out := make(map[string]any, len(args.Channels))
	for _, ch := range args.Channels {
		switch ch {
		case "cpu":
			out["cpu"] = snap.CPUPercent
		case "memory":
			out["memory"] = map[string]any{"used_bytes": snap.MemoryUsed, "total_bytes": snap.MemoryTotal}
		case "network":
			out["network"] = map[string]any{"rx_bytes_per_sec": snap.NetworkRx, "tx_bytes_per_sec": snap.NetworkTx}
		case "disk":
			out["disk"] = snap.DiskUsage
		case "audio":
			if provs.Audio != nil {
				eps, err := provs.Audio.ListEndpoints(ctx)
				if err == nil {
					out["audio"] = eps
				}
			}
		}
	}

	writeRPCResult(w, id, map[string]any{
		"available": true,
		"channels":  out,
	})
}

func (s *Server) callListPages(w http.ResponseWriter, id any) {
	s.mu.RLock()
	st := s.cfg.Store
	s.mu.RUnlock()

	pages := []domain.Page{}
	if st != nil {
		deck := st.Deck()
		if deck.Pages != nil {
			pages = deck.Pages
		}
	}

	writeRPCResult(w, id, map[string]any{
		"pages": pages,
	})
}

func (s *Server) callTriggerAction(w http.ResponseWriter, ctx context.Context, id any, raw json.RawMessage) {
	var args struct {
		PageID   string         `json:"page_id"`
		WidgetID string         `json:"widget_id"`
		Action   string         `json:"action"`
		Params   map[string]any `json:"params"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		writeRPCError(w, id, errCodeInvalidParams, "invalid arguments for cyberdeck_trigger_action", nil)
		return
	}
	if strings.TrimSpace(args.PageID) == "" || strings.TrimSpace(args.WidgetID) == "" || strings.TrimSpace(args.Action) == "" {
		writeRPCError(w, id, errCodeInvalidParams, "page_id, widget_id, and action are required", nil)
		return
	}

	s.mu.RLock()
	safeMode := s.cfg.SafeMode
	dispatcher := s.cfg.Dispatcher
	s.mu.RUnlock()

	if safeMode && engine.IsArmedScope(resolveActionScope(args.Action)) {
		writeRPCError(w, id, errCodeInternalError, "safe_mode_denied", map[string]any{
			"reason": "safe mode blocks armed-class actions",
		})
		return
	}

	if dispatcher == nil {
		writeRPCError(w, id, errCodeInternalError, "no action dispatcher configured", nil)
		return
	}

	if err := dispatcher.Dispatch(ctx, args.Action, args.Params); err != nil {
		writeRPCError(w, id, errCodeInternalError, err.Error(), nil)
		return
	}

	writeRPCResult(w, id, map[string]any{
		"status":    "ok",
		"triggered": true,
		"page_id":   args.PageID,
		"widget_id": args.WidgetID,
		"action":    args.Action,
	})
}

func resolveActionScope(action string) domain.Scope {
	lower := strings.ToLower(strings.TrimSpace(action))
	if _, ok := domain.ValidScopes[domain.Scope(lower)]; ok {
		return domain.Scope(lower)
	}
	prefix := lower
	if idx := strings.IndexByte(lower, ':'); idx >= 0 {
		prefix = lower[:idx]
	} else if idx := strings.IndexByte(lower, '.'); idx >= 0 {
		prefix = lower[:idx]
	}
	switch prefix {
	case "pty", "terminal":
		return domain.ScopeTerminalPTY
	case "ops", "system":
		return domain.ScopeOpsAdmin
	case "macro", "macros":
		return domain.ScopeMacrosExec
	case "audio":
		return domain.ScopeAudioWrite
	case "pointer", "mouse":
		return domain.ScopeInputPointer
	case "keyboard", "key":
		return domain.ScopeInputKeyboard
	case "hud":
		return domain.ScopeHUDView
	case "telemetry":
		return domain.ScopeTelemetryRead
	case "mirror":
		return domain.ScopeMirrorView
	default:
		return ""
	}
}

func newApprovalID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "apr_" + hex.EncodeToString(b[:])
}

func toolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "cyberdeck_set_tile_status",
			Description: "Sets the status and badge text for a specific widget tile on a Cyberdeck page.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"page_id", "widget_id", "status"},
				"properties": map[string]any{
					"page_id":    map[string]any{"type": "string"},
					"widget_id":  map[string]any{"type": "string"},
					"status":     map[string]any{"type": "string", "enum": []string{"idle", "ok", "warning", "error", "pending"}},
					"badge_text": map[string]any{"type": "string", "maxLength": 16},
				},
			},
		},
		{
			Name:        "cyberdeck_request_approval",
			Description: "Pushes an interactive approval prompt to the operator Cyberdeck screen.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"prompt", "actions"},
				"properties": map[string]any{
					"prompt": map[string]any{"type": "string", "maxLength": 140},
					"actions": map[string]any{
						"type":     "array",
						"items":    map[string]any{"type": "string"},
						"minItems": 1,
						"maxItems": 4,
					},
					"timeout_seconds": map[string]any{"type": "integer", "default": 60},
				},
			},
		},
		{
			Name:        "cyberdeck_get_telemetry",
			Description: "Retrieves instantaneous telemetry snapshot for allowed channels.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"channels"},
				"properties": map[string]any{
					"channels": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string", "enum": []string{"cpu", "memory", "network", "disk", "audio"}},
					},
				},
			},
		},
		{
			Name:        "cyberdeck_list_pages",
			Description: "Lists all configured pages and their widget layouts.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "cyberdeck_trigger_action",
			Description: "Fires a defined action trigger on a page widget.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"page_id", "widget_id", "action"},
				"properties": map[string]any{
					"page_id":   map[string]any{"type": "string"},
					"widget_id": map[string]any{"type": "string"},
					"action":    map[string]any{"type": "string"},
					"params":    map[string]any{"type": "object"},
				},
			},
		},
	}
}

func writeRPCResult(w http.ResponseWriter, id any, result any) {
	raw, err := json.Marshal(result)
	if err != nil {
		writeRPCError(w, id, errCodeInternalError, err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, MCPResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  raw,
	})
}

func writeRPCError(w http.ResponseWriter, id any, code int, message string, data any) {
	writeJSON(w, http.StatusOK, MCPResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &MCPError{
			Code:    code,
			Message: message,
			Data:    data,
		},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
