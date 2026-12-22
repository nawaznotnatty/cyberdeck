package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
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

type toolSpec struct {
	name        string
	description string
	inputSchema map[string]any
	call        func(ctx context.Context, rawArgs json.RawMessage) (any, error)
}

// Server exposes a loopback-only, policy-gated Model Context Protocol (JSON-RPC 2.0) server.
// Mount exclusively behind the Loopback Admin secret middleware.
type Server struct {
	engine  *app.Engine
	store   *store.Store
	version string
	tools   []toolSpec
	byName  map[string]toolSpec
}

// NewServer creates an MCP server backed by the authoritative engine and store.
func NewServer(engine *app.Engine, st *store.Store) *Server {
	s := &Server{engine: engine, store: st, version: "dev"}
	s.tools = s.buildTools()
	s.byName = make(map[string]toolSpec, len(s.tools))
	for _, spec := range s.tools {
		s.byName[spec.name] = spec
	}
	return s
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
	if req.JSONRPC != "2.0" {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32600, Message: "invalid request: jsonrpc must be \"2.0\""}})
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
			Result:  map[string]any{"tools": s.toolDefinitions()},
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

func (s *Server) toolDefinitions() []map[string]any {
	out := make([]map[string]any, 0, len(s.tools))
	for _, spec := range s.tools {
		out = append(out, map[string]any{
			"name":        spec.name,
			"description": spec.description,
			"inputSchema": spec.inputSchema,
		})
	}
	return out
}

func (s *Server) handleToolCall(w http.ResponseWriter, ctx context.Context, req rpcRequest) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid params"}})
		return
	}
	spec, ok := s.byName[params.Name]
	if !ok {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: fmt.Sprintf("unknown tool %q", params.Name)}})
		return
	}
	args := params.Arguments
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	payload, toolErr := spec.call(ctx, args)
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

func decodeArgs[T any](raw json.RawMessage) (T, error) {
	var v T
	if len(raw) == 0 || string(raw) == "null" {
		return v, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, fmt.Errorf("invalid arguments: %w", err)
	}
	return v, nil
}

func (s *Server) buildTools() []toolSpec {
	return []toolSpec{
		{
			name:        "cyberdeck_set_tile_status",
			description: "Update an agent_status tile badge, progress, state, message, and optional agent context on paired decks.",
			inputSchema: map[string]any{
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
			call: func(ctx context.Context, raw json.RawMessage) (any, error) {
				type args struct {
					TileID      string  `json:"tileId"`
					State       string  `json:"state"`
					Progress    float64 `json:"progress"`
					Message     string  `json:"message"`
					Badge       string  `json:"badge"`
					AgentName   string  `json:"agentName"`
					Model       string  `json:"model"`
					Repo        string  `json:"repo"`
					Branch      string  `json:"branch"`
					CurrentTool string  `json:"currentTool"`
					TokensUsed  float64 `json:"tokensUsed"`
					TokenLimit  float64 `json:"tokenLimit"`
					CostUSD     float64 `json:"costUsd"`
				}
				a, err := decodeArgs[args](raw)
				if err != nil {
					return nil, err
				}
				a.TileID = strings.TrimSpace(a.TileID)
				if a.TileID == "" {
					return nil, fmt.Errorf("tileId is required")
				}
				switch a.State {
				case "idle", "running", "blocked", "done", "error":
				default:
					return nil, fmt.Errorf("invalid tile state %q", a.State)
				}
				progress, err := parseBoundedInt(a.Progress, "progress", 0, 100)
				if err != nil {
					return nil, err
				}
				tokensUsed, err := parseBoundedInt64(a.TokensUsed, "tokensUsed")
				if err != nil {
					return nil, err
				}
				tokenLimit, err := parseBoundedInt64(a.TokenLimit, "tokenLimit")
				if err != nil {
					return nil, err
				}
				if math.IsNaN(a.CostUSD) || math.IsInf(a.CostUSD, 0) || a.CostUSD < 0 {
					return nil, fmt.Errorf("costUsd must be a non-negative finite number")
				}
				out := s.engine.SetTileStatusContext(ctx, domain.AgentTileStatus{
					TileID:      a.TileID,
					State:       a.State,
					Progress:    progress,
					Message:     a.Message,
					Badge:       a.Badge,
					AgentName:   a.AgentName,
					Model:       a.Model,
					Repo:        a.Repo,
					Branch:      a.Branch,
					CurrentTool: a.CurrentTool,
					TokensUsed:  tokensUsed,
					TokenLimit:  tokenLimit,
					CostUSD:     a.CostUSD,
				})
				s.engine.FireEvent(ctx, "on_mcp_event", map[string]any{"tool": "cyberdeck_set_tile_status", "tileId": a.TileID, "state": a.State})
				return out, nil
			},
		},
		{
			name:        "cyberdeck_report_step",
			description: "Append a concise milestone step to an agent tile's bounded 5-step history ring.",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tileId": map[string]any{"type": "string"},
					"label":  map[string]any{"type": "string"},
					"status": map[string]any{"type": "string", "enum": []string{"running", "done", "error", "info"}},
				},
				"required": []string{"tileId", "label"},
			},
			call: func(ctx context.Context, raw json.RawMessage) (any, error) {
				type args struct {
					TileID string `json:"tileId"`
					Label  string `json:"label"`
					Status string `json:"status"`
				}
				a, err := decodeArgs[args](raw)
				if err != nil {
					return nil, err
				}
				a.TileID = strings.TrimSpace(a.TileID)
				a.Label = strings.TrimSpace(a.Label)
				if a.TileID == "" || a.Label == "" {
					return nil, fmt.Errorf("tileId and label are required")
				}
				if a.Status == "" {
					a.Status = "done"
				}
				switch a.Status {
				case "running", "done", "error", "info":
				default:
					return nil, fmt.Errorf("invalid step status %q", a.Status)
				}
				out := s.engine.AppendTileStep(a.TileID, a.Label, a.Status)
				s.engine.FireEvent(ctx, "on_mcp_event", map[string]any{"tool": "cyberdeck_report_step", "tileId": a.TileID, "status": a.Status})
				return out, nil
			},
		},
		{
			name:        "cyberdeck_list_tiles",
			description: "List live agent_status tiles currently tracked by Cyberdeck.",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"includeStale": map[string]any{"type": "boolean"},
				},
			},
			call: func(_ context.Context, raw json.RawMessage) (any, error) {
				type args struct {
					IncludeStale bool `json:"includeStale"`
				}
				a, err := decodeArgs[args](raw)
				if err != nil {
					return nil, err
				}
				var tiles map[string]domain.AgentTileStatus
				if a.IncludeStale {
					tiles = s.engine.AgentTiles()
				} else {
					tiles = s.engine.ActiveAgentTiles(15 * time.Minute)
				}
				return map[string]any{"tiles": tiles}, nil
			},
		},
		{
			name:        "cyberdeck_clear_tile",
			description: "Clear a finished agent_status tile and broadcast agent.cleared to paired decks.",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tileId": map[string]any{"type": "string"},
				},
				"required": []string{"tileId"},
			},
			call: func(_ context.Context, raw json.RawMessage) (any, error) {
				type args struct {
					TileID string `json:"tileId"`
				}
				a, err := decodeArgs[args](raw)
				if err != nil {
					return nil, err
				}
				a.TileID = strings.TrimSpace(a.TileID)
				if a.TileID == "" {
					return nil, fmt.Errorf("tileId is required")
				}
				return map[string]any{"tileId": a.TileID, "cleared": s.engine.ClearTileStatus(a.TileID)}, nil
			},
		},
		{
			name:        "cyberdeck_send_notification",
			description: "Send a non-blocking operator notification toast to paired decks with hud:view.",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":   map[string]any{"type": "string"},
					"message": map[string]any{"type": "string"},
					"level":   map[string]any{"type": "string", "enum": []string{"info", "ok", "warn", "alert"}},
				},
				"required": []string{"message"},
			},
			call: func(_ context.Context, raw json.RawMessage) (any, error) {
				type args struct {
					Title   string `json:"title"`
					Message string `json:"message"`
					Level   string `json:"level"`
				}
				a, err := decodeArgs[args](raw)
				if err != nil {
					return nil, err
				}
				if strings.TrimSpace(a.Message) == "" {
					return nil, fmt.Errorf("message is required")
				}
				if a.Level == "" {
					a.Level = "info"
				}
				switch a.Level {
				case "info", "ok", "warn", "alert":
				default:
					return nil, fmt.Errorf("invalid notification level %q", a.Level)
				}
				s.engine.SendNotification(a.Title, a.Message, a.Level)
				return map[string]any{"sent": true}, nil
			},
		},
		{
			name:        "cyberdeck_request_approval",
			description: "Push a one-tap Approve/Deny prompt to paired decks with a bounded timeout.",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":      map[string]any{"type": "string"},
					"detail":     map[string]any{"type": "string"},
					"toolName":   map[string]any{"type": "string"},
					"toolArgs":   map[string]any{"description": "Optional tool-call arguments payload (object or JSON value, capped at 8 KiB)."},
					"timeoutSec": map[string]any{"type": "number", "minimum": 1, "maximum": 120},
				},
				"required": []string{"title"},
			},
			call: func(ctx context.Context, raw json.RawMessage) (any, error) {
				type args struct {
					Title      string   `json:"title"`
					Detail     string   `json:"detail"`
					ToolName   string   `json:"toolName"`
					ToolArgs   any      `json:"toolArgs"`
					TimeoutSec *float64 `json:"timeoutSec"`
				}
				a, err := decodeArgs[args](raw)
				if err != nil {
					return nil, err
				}
				timeoutSec := 30.0
				if a.TimeoutSec != nil {
					if math.IsNaN(*a.TimeoutSec) || math.IsInf(*a.TimeoutSec, 0) || *a.TimeoutSec < 1 {
						return nil, fmt.Errorf("timeoutSec must be a finite number >= 1")
					}
					timeoutSec = *a.TimeoutSec
				}
				if timeoutSec > 120 {
					timeoutSec = 120
				}
				if a.Title == "" {
					a.Title = "Agent Approval Requested"
				}
				res, err := s.engine.RequestApprovalWithTool(
					ctx,
					a.Title,
					a.Detail,
					"mcp",
					a.ToolName,
					a.ToolArgs,
					time.Duration(timeoutSec*float64(time.Second)),
				)
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"id":       res.ID,
					"approved": res.Status == "approved",
					"status":   res.Status,
					"deviceId": res.DeviceID,
					"reason":   res.Reason,
				}, nil
			},
		},
		{
			name:        "cyberdeck_get_telemetry",
			description: "Return a sanitized snapshot of cached host hardware telemetry.",
			inputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			call: func(_ context.Context, _ json.RawMessage) (any, error) {
				snap := s.engine.LatestTelemetry()
				return map[string]any{
					"timestamp":   snap.Timestamp,
					"cpuPercent":  snap.CPUPercent,
					"cpuTempC":    snap.CPUTempC,
					"memPercent":  snap.MemPercent,
					"diskPct":     snap.DiskPercent,
					"diskPercent": snap.DiskPercent,
					"gpuPercent":  snap.GPUPercent,
					"gpuTempC":    snap.GPUTempC,
					"batteryPct":  snap.BatteryPct,
					"hostState":   s.engine.HostState(),
					"netRxBps":    snap.NetRxBps,
					"netTxBps":    snap.NetTxBps,
					"fanRpm":      snap.FanRPM,
					"gpuName":     snap.GPUName,
					"containers":  snap.Containers,
					"uptimeSec":   snap.UptimeSec,
					"load1":       snap.Load1,
					"topProcs":    snap.TopProcs,
				}, nil
			},
		},
		{
			name:        "cyberdeck_list_pages",
			description: "List deck pages and active page state.",
			inputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			call: func(_ context.Context, _ json.RawMessage) (any, error) {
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
				return map[string]any{"activePageId": deck.ActivePageID, "pages": pages}, nil
			},
		},
		{
			name:        "cyberdeck_trigger_action",
			description: "Execute a strictly allowlisted macro/action ID configured in the deck.",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"actionId": map[string]any{"type": "string"},
				},
				"required": []string{"actionId"},
			},
			call: func(ctx context.Context, raw json.RawMessage) (any, error) {
				type args struct {
					ActionID string `json:"actionId"`
				}
				a, err := decodeArgs[args](raw)
				if err != nil {
					return nil, err
				}
				out, err := s.engine.ExecuteAllowlistedAction(ctx, a.ActionID)
				if err != nil {
					return nil, err
				}
				return map[string]any{"actionId": a.ActionID, "result": out}, nil
			},
		},
		{
			name:        "cyberdeck_set_glyph",
			description: "Update a 16x16 dot-matrix glyph sprite tile using a built-in preset or custom frames.",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tileId": map[string]any{"type": "string"},
					"name":   map[string]any{"type": "string"},
					"loop":   map[string]any{"type": "boolean"},
					"preset": map[string]any{"type": "string", "enum": []string{"pulse", "check", "warn", "rocket", "heart"}},
					"frames": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"pixels":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
								"palette":    map[string]any{"type": "object"},
								"durationMs": map[string]any{"type": "integer", "minimum": 50, "maximum": 5000},
							},
						},
					},
				},
				"required": []string{"tileId"},
			},
			call: func(_ context.Context, raw json.RawMessage) (any, error) {
				type args struct {
					TileID string              `json:"tileId"`
					Name   string              `json:"name"`
					Loop   *bool               `json:"loop"`
					Preset string              `json:"preset"`
					Frames []domain.GlyphFrame `json:"frames"`
				}
				a, err := decodeArgs[args](raw)
				if err != nil {
					return nil, err
				}
				if a.TileID == "" {
					a.TileID = "default"
				}
				frames := a.Frames
				name := a.Name
				if len(frames) == 0 && a.Preset != "" {
					presetFrames, ok := app.GlyphPreset(a.Preset)
					if !ok {
						return nil, fmt.Errorf("unknown glyph preset %q", a.Preset)
					}
					frames = presetFrames
					if name == "" {
						name = a.Preset
					}
				}
				loop := len(frames) > 1
				if a.Loop != nil {
					loop = *a.Loop
				}
				return s.engine.SetGlyph(domain.GlyphAnimation{
					TileID: a.TileID,
					Name:   name,
					Loop:   loop,
					Frames: frames,
				})
			},
		},
		{
			name:        "cyberdeck_set_beacon",
			description: "Update a build/test traffic-light beacon tile (idle|running|pass|fail).",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tileId":     map[string]any{"type": "string"},
					"state":      map[string]any{"type": "string", "enum": []string{"idle", "running", "pass", "fail"}},
					"command":    map[string]any{"type": "string"},
					"exitCode":   map[string]any{"type": "integer"},
					"durationMs": map[string]any{"type": "integer", "minimum": 0},
					"lastLine":   map[string]any{"type": "string"},
				},
				"required": []string{"state", "command"},
			},
			call: func(_ context.Context, raw json.RawMessage) (any, error) {
				type args struct {
					TileID     string  `json:"tileId"`
					State      string  `json:"state"`
					Command    string  `json:"command"`
					ExitCode   float64 `json:"exitCode"`
					DurationMs float64 `json:"durationMs"`
					LastLine   string  `json:"lastLine"`
				}
				a, err := decodeArgs[args](raw)
				if err != nil {
					return nil, err
				}
				switch a.State {
				case "idle", "running", "pass", "fail":
				default:
					return nil, fmt.Errorf("invalid beacon state %q", a.State)
				}
				a.Command = strings.TrimSpace(a.Command)
				if a.Command == "" {
					return nil, fmt.Errorf("command is required")
				}
				exitCode, err := parseBoundedInt(a.ExitCode, "exitCode", math.MinInt32, math.MaxInt32)
				if err != nil {
					return nil, err
				}
				durationMs, err := parseBoundedInt64(a.DurationMs, "durationMs")
				if err != nil {
					return nil, err
				}
				return s.engine.SetBeacon(domain.BeaconStatus{
					TileID:     strings.TrimSpace(a.TileID),
					State:      a.State,
					Command:    a.Command,
					ExitCode:   exitCode,
					DurationMs: durationMs,
					LastLine:   a.LastLine,
				})
			},
		},
		{
			name:        "cyberdeck_get_budget",
			description: "Return UTC daily AI agent token and USD cost totals aggregated from SQLite WAL history.",
			inputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			call: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return s.engine.DailyAgentBudget(ctx)
			},
		},
		{
			name:        "cyberdeck_set_focus",
			description: "Control Pomodoro focus timer and meeting/call mode status.",
			inputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":   map[string]any{"type": "string", "enum": []string{"start", "pause", "reset", "call_mode", "end_meeting"}},
					"workMin":  map[string]any{"type": "integer", "minimum": 1, "maximum": 120},
					"breakMin": map[string]any{"type": "integer", "minimum": 1, "maximum": 60},
				},
				"required": []string{"action"},
			},
			call: func(ctx context.Context, raw json.RawMessage) (any, error) {
				type args struct {
					Action   string   `json:"action"`
					WorkMin  *float64 `json:"workMin"`
					BreakMin *float64 `json:"breakMin"`
				}
				a, err := decodeArgs[args](raw)
				if err != nil {
					return nil, err
				}
				switch a.Action {
				case "start", "pause", "reset", "call_mode", "end_meeting":
				default:
					return nil, fmt.Errorf("invalid focus action %q", a.Action)
				}
				params := map[string]any{}
				if a.WorkMin != nil {
					workMin, err := parseBoundedInt(*a.WorkMin, "workMin", 1, 120)
					if err != nil {
						return nil, err
					}
					params["workMin"] = workMin
				}
				if a.BreakMin != nil {
					breakMin, err := parseBoundedInt(*a.BreakMin, "breakMin", 1, 60)
					if err != nil {
						return nil, err
					}
					params["breakMin"] = breakMin
				}
				return s.engine.SetFocusAction(ctx, a.Action, params)
			},
		},
	}
}

func writeRPC(w http.ResponseWriter, resp rpcResponse) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

const maxInt64ExclusiveFloat = 9223372036854775808.0 // 2^63, exact in IEEE-754 float64

func parseBoundedInt(v float64, field string, minVal, maxVal int) (int, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
		return 0, fmt.Errorf("%s must be a finite integer", field)
	}
	if v < float64(minVal) || v > float64(maxVal) {
		return 0, fmt.Errorf("%s must be between %d and %d", field, minVal, maxVal)
	}
	return int(v), nil
}

func parseBoundedInt64(v float64, field string) (int64, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
		return 0, fmt.Errorf("%s must be a finite integer", field)
	}
	if v < 0 || v >= maxInt64ExclusiveFloat {
		return 0, fmt.Errorf("%s must be a non-negative int64", field)
	}
	return int64(v), nil
}
