package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/app"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server exposes a loopback-only, policy-gated Model Context Protocol (JSON-RPC 2.0) server.
// Mount exclusively behind the Loopback Admin secret middleware.
type Server struct {
	engine *app.Engine
	store  *store.Store
}

// NewServer creates an MCP server backed by the authoritative engine and store.
func NewServer(engine *app.Engine, st *store.Store) *Server {
	return &Server{engine: engine, store: st}
}

// Handler returns the HTTP handler for /mcp.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mcp", s.handleRPC)
	mux.HandleFunc("GET /mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"protocolVersion": "2025-03-26",
			"serverInfo":      map[string]string{"name": "cyberdeck-mcp", "version": "1.0.0"},
			"transport":       "jsonrpc-http",
		})
	})
	return mux
}

func (s *Server) handleRPC(w http.ResponseWriter, r *http.Request) {
	var req rpcRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error"}})
		return
	}
	switch req.Method {
	case "initialize":
		writeRPC(w, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2025-03-26",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]string{"name": "cyberdeck-mcp", "version": "1.0.0"},
			},
		})
	case "notifications/initialized":
		w.WriteHeader(http.StatusNoContent)
	case "tools/list":
		writeRPC(w, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": toolDefinitions()},
		})
	case "tools/call":
		s.handleToolCall(w, r.Context(), req)
	default:
		writeRPC(w, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("unknown method %q", req.Method)},
		})
	}
}

func (s *Server) handleToolCall(w http.ResponseWriter, ctx context.Context, req rpcRequest) {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid params"}})
		return
	}
	if params.Arguments == nil {
		params.Arguments = map[string]any{}
	}

	var payload any
	var toolErr error
	switch params.Name {
	case "cyberdeck_set_tile_status":
		tileID, _ := params.Arguments["tileId"].(string)
		state, _ := params.Arguments["state"].(string)
		msg, _ := params.Arguments["message"].(string)
		badge, _ := params.Arguments["badge"].(string)
		prog := 0
		if p, ok := params.Arguments["progress"].(float64); ok {
			prog = int(p)
		}
		payload = s.engine.SetTileStatus(domain.AgentTileStatus{
			TileID:   tileID,
			State:    state,
			Progress: prog,
			Message:  msg,
			Badge:    badge,
		})
		s.engine.FireEvent(ctx, "on_mcp_event", map[string]any{"tool": params.Name, "tileId": tileID, "state": state})

	case "cyberdeck_request_approval":
		title, _ := params.Arguments["title"].(string)
		detail, _ := params.Arguments["detail"].(string)
		timeoutSec := 30.0
		if t, ok := params.Arguments["timeoutSec"].(float64); ok && t > 0 {
			timeoutSec = t
		}
		if timeoutSec > 120 {
			timeoutSec = 120
		}
		if title == "" {
			title = "Agent Approval Requested"
		}
		res, err := s.engine.RequestApproval(ctx, title, detail, "mcp", time.Duration(timeoutSec*float64(time.Second)))
		if err != nil {
			toolErr = err
		} else {
			payload = map[string]any{
				"id":       res.ID,
				"approved": res.Status == "approved",
				"status":   res.Status,
				"deviceId": res.DeviceID,
				"reason":   res.Reason,
			}
		}

	case "cyberdeck_get_telemetry":
		snap := s.engine.LatestTelemetry()
		payload = map[string]any{
			"timestamp":  snap.Timestamp,
			"cpuPercent": snap.CPUPercent,
			"cpuTempC":   snap.CPUTempC,
			"memPercent": snap.MemPercent,
			"diskPct":    snap.DiskPercent,
			"gpuPercent": snap.GPUPercent,
			"gpuTempC":   snap.GPUTempC,
			"batteryPct": snap.BatteryPct,
			"hostState":  s.engine.HostState(),
		}

	case "cyberdeck_list_pages":
		deck := s.store.GetDeck()
		pages := make([]map[string]any, 0, len(deck.Pages))
		for _, p := range deck.Pages {
			pages = append(pages, map[string]any{
				"id":          p.ID,
				"title":       p.Title,
				"widgetCount": len(p.Widgets),
				"active":      p.ID == deck.ActivePageID,
			})
		}
		payload = map[string]any{"activePageId": deck.ActivePageID, "pages": pages}

	case "cyberdeck_trigger_action":
		actionID, _ := params.Arguments["actionId"].(string)
		out, err := s.engine.ExecuteAllowlistedAction(ctx, actionID)
		if err != nil {
			toolErr = err
		} else {
			payload = map[string]any{"actionId": actionID, "result": out}
		}

	default:
		writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: fmt.Sprintf("unknown tool %q", params.Name)}})
		return
	}

	if toolErr != nil {
		writeRPC(w, rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"isError": true,
				"content": []map[string]string{{"type": "text", "text": toolErr.Error()}},
			},
		})
		return
	}
	raw, _ := json.Marshal(payload)
	writeRPC(w, rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"content": []map[string]string{{"type": "text", "text": string(raw)}},
			"data":    payload,
		},
	})
}

func writeRPC(w http.ResponseWriter, resp rpcResponse) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "cyberdeck_set_tile_status",
			"description": "Update an agent_status tile badge, progress, state, and message on paired decks.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tileId":   map[string]any{"type": "string"},
					"state":    map[string]any{"type": "string", "enum": []string{"idle", "running", "blocked", "done", "error"}},
					"progress": map[string]any{"type": "integer", "minimum": 0, "maximum": 100},
					"message":  map[string]any{"type": "string"},
					"badge":    map[string]any{"type": "string"},
				},
				"required": []string{"tileId", "state"},
			},
		},
		{
			"name":        "cyberdeck_request_approval",
			"description": "Push a one-tap Approve/Deny prompt to paired decks with a bounded timeout.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":      map[string]any{"type": "string"},
					"detail":     map[string]any{"type": "string"},
					"timeoutSec": map[string]any{"type": "number", "minimum": 1, "maximum": 120},
				},
				"required": []string{"title"},
			},
		},
		{
			"name":        "cyberdeck_get_telemetry",
			"description": "Return a sanitized snapshot of cached host hardware telemetry.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "cyberdeck_list_pages",
			"description": "List deck pages and active page state.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "cyberdeck_trigger_action",
			"description": "Execute a strictly allowlisted macro/action ID configured in the deck.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"actionId": map[string]any{"type": "string"},
				},
				"required": []string{"actionId"},
			},
		},
	}
}
