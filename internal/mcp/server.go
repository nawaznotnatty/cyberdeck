package mcp

import (
	"encoding/json"
	"net/http"
	"sync"
)

// RawMessageJSON wraps []byte as json.RawMessage.
// This is a convenience helper for creating RawMessage values from JSON literals.
func RawMessageJSON(v []byte) json.RawMessage {
	return json.RawMessage(v)
}

type Server struct {
	mu      sync.Mutex
	plugins []any
}

// NewServer creates a new MCP server.
func NewServer(plugins []any) *Server {
	return &Server{plugins: plugins}
}

// Plugins returns the list of available plugins.
func (s *Server) Plugins() []any {
	if s.plugins != nil {
		return s.plugins
	}
	return []any{}
}

func (s *Server) HandleJSONRPC(w http.ResponseWriter, r *http.Request) {
	var req MCPRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteJSONError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func WriteJSONError(w http.ResponseWriter, code int, message string, data any) {
	writeJSON(w, code, map[string]any{"code": code, "message": message, "data": data})
}
