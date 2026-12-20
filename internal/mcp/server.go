package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
	"unicode/utf8"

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
	engine  *app.Engine
	store   *store.Store
	version string
}

// NewServer creates an MCP server backed by the authoritative engine and store.
func NewServer(engine *app.Engine, st *store.Store) *Server {
	return &Server{engine: engine, store: st, version: "dev"}
}

// SetVersion sets the reported MCP serverInfo version. Empty values keep the default.
func (s *Server) SetVersion(v string) {
	if v != "" {
		s.version = v
	}
}

// Handler returns the HTTP handler for /mcp.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mcp", s.handleRPC)
	mux.HandleFunc("GET /mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"protocolVersion": "2025-03-26",
			"serverInfo":      map[string]string{"name": "cyberdeck-mcp", "version": s.version},
			"transport":       "jsonrpc-http",
		})
	})
	return mux
}

func (s *Server) handleRPC(w http.ResponseWriter, r *http.Request) {
	var req rpcRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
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
				"serverInfo":      map[string]string{"name": "cyberdeck-mcp", "version": s.version},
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
		agentName, _ := params.Arguments["agentName"].(string)
		model, _ := params.Arguments["model"].(string)
		repo, _ := params.Arguments["repo"].(string)
		branch, _ := params.Arguments["branch"].(string)
		currentTool, _ := params.Arguments["currentTool"].(string)
		prog := 0
		if p, ok := params.Arguments["progress"].(float64); ok {
			prog = int(p)
		}
		var tokensUsed, tokenLimit int64
		if tu, ok := params.Arguments["tokensUsed"].(float64); ok && tu >= 0 {
			tokensUsed = int64(tu)
		}
		if tl, ok := params.Arguments["tokenLimit"].(float64); ok && tl >= 0 {
			tokenLimit = int64(tl)
		}
		var costUSD float64
		if c, ok := params.Arguments["costUsd"].(float64); ok && c >= 0 {
			costUSD = c
		}
		payload = s.engine.SetTileStatus(domain.AgentTileStatus{
			TileID:      tileID,
			State:       state,
			Progress:    prog,
			Message:     msg,
			Badge:       badge,
			AgentName:   agentName,
			Model:       model,
			Repo:        repo,
			Branch:      branch,
			CurrentTool: currentTool,
			TokensUsed:  tokensUsed,
			TokenLimit:  tokenLimit,
			CostUSD:     costUSD,
		})
		s.engine.FireEvent(ctx, "on_mcp_event", map[string]any{"tool": params.Name, "tileId": tileID, "state": state})

	case "cyberdeck_report_step":
		tileID, _ := params.Arguments["tileId"].(string)
		label, _ := params.Arguments["label"].(string)
		status, _ := params.Arguments["status"].(string)
		if tileID == "" || label == "" {
			toolErr = fmt.Errorf("tileId and label are required")
			break
		}
		if status == "" {
			status = "done"
		}
		switch status {
		case "running", "done", "error", "info":
		default:
			toolErr = fmt.Errorf("invalid step status %q", status)
			break
		}
		payload = s.engine.AppendTileStep(tileID, label, status)
		s.engine.FireEvent(ctx, "on_mcp_event", map[string]any{"tool": params.Name, "tileId": tileID, "status": status})

	case "cyberdeck_list_tiles":
		includeStale, _ := params.Arguments["includeStale"].(bool)
		tiles := s.engine.AgentTiles()
		if !includeStale {
			cutoff := time.Now().UTC().Add(-15 * time.Minute)
			filtered := make(map[string]domain.AgentTileStatus, len(tiles))
			for k, t := range tiles {
				if t.UpdatedAt.IsZero() || t.UpdatedAt.After(cutoff) || t.State == "running" || t.State == "blocked" {
					filtered[k] = t
				}
			}
			tiles = filtered
		}
		payload = map[string]any{"tiles": tiles}

	case "cyberdeck_clear_tile":
		tileID, _ := params.Arguments["tileId"].(string)
		if tileID == "" {
			toolErr = fmt.Errorf("tileId is required")
			break
		}
		cleared := s.engine.ClearTileStatus(tileID)
		payload = map[string]any{"tileId": tileID, "cleared": cleared}

	case "cyberdeck_send_notification":
		message, _ := params.Arguments["message"].(string)
		title, _ := params.Arguments["title"].(string)
		level, _ := params.Arguments["level"].(string)
		if message == "" {
			toolErr = fmt.Errorf("message is required")
			break
		}
		message = truncateUTF8(message, 512)
		title = truncateUTF8(title, 120)
		if level == "" {
			level = "info"
		}
		switch level {
		case "info", "ok", "warn", "alert":
		default:
			level = "info"
		}
		s.engine.SendNotification(title, message, level)
		payload = map[string]any{"sent": true}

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
			"diskPct":     snap.DiskPercent,
			"diskPercent": snap.DiskPercent,
			"gpuPercent": snap.GPUPercent,
			"gpuTempC":   snap.GPUTempC,
			"batteryPct": snap.BatteryPct,
			"hostState":  s.engine.HostState(),
			"netRxBps":   snap.NetRxBps,
			"netTxBps":   snap.NetTxBps,
			"fanRpm":     snap.FanRPM,
			"gpuName":    snap.GPUName,
			"containers": snap.Containers,
			"uptimeSec":  snap.UptimeSec,
			"load1":      snap.Load1,
			"topProcs":   snap.TopProcs,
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

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "cyberdeck_set_tile_status",
			"description": "Update an agent_status tile badge, progress, state, message, and optional agent context on paired decks.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tileId":      map[string]any{"type": "string"},
					"state":       map[string]any{"type": "string", "enum": []string{"idle", "running", "blocked", "done", "error"}},
					"progress":    map[string]any{"type": "integer", "minimum": 0, "maximum": 100},
					"message":     map[string]any{"type": "string"},
					"badge":       map[string]any{"type": "string"},
					"agentName":   map[string]any{"type": "string"},
					"model":       map[string]any{"type": "string"},
					"repo":        map[string]any{"type": "string"},
					"branch":      map[string]any{"type": "string"},
					"currentTool": map[string]any{"type": "string"},
					"tokensUsed":  map[string]any{"type": "integer", "minimum": 0},
					"tokenLimit":  map[string]any{"type": "integer", "minimum": 0},
					"costUsd":     map[string]any{"type": "number", "minimum": 0},
				},
				"required": []string{"tileId", "state"},
			},
		},
		{
			"name":        "cyberdeck_report_step",
			"description": "Append a concise milestone step to an agent tile's bounded 5-step history ring.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tileId": map[string]any{"type": "string"},
					"label":  map[string]any{"type": "string"},
					"status": map[string]any{"type": "string", "enum": []string{"running", "done", "error", "info"}},
				},
				"required": []string{"tileId", "label"},
			},
		},
		{
			"name":        "cyberdeck_list_tiles",
			"description": "List live agent_status tiles currently tracked by Cyberdeck.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"includeStale": map[string]any{"type": "boolean"},
				},
			},
		},
		{
			"name":        "cyberdeck_clear_tile",
			"description": "Clear a finished agent_status tile and broadcast agent.cleared to paired decks.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tileId": map[string]any{"type": "string"},
				},
				"required": []string{"tileId"},
			},
		},
		{
			"name":        "cyberdeck_send_notification",
			"description": "Send a non-blocking operator notification toast to paired decks with hud:view.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":   map[string]any{"type": "string"},
					"message": map[string]any{"type": "string"},
					"level":   map[string]any{"type": "string", "enum": []string{"info", "ok", "warn", "alert"}},
				},
				"required": []string{"message"},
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
