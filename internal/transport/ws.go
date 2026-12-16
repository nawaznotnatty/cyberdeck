package transport

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/security"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// WebSocket transport timing knobs.
const (
	// WSPingInterval is how often the server pings the client.
	WSPingInterval = 5 * time.Second
	// WSPongTimeout is how long the server waits for a pong reply.
	WSPongTimeout = 3 * time.Second
	// WSIdleReadDeadline bounds every read. It must stay the sum of the ping
	// interval and pong timeout so a dead peer is noticed within one ping
	// cycle.
	WSIdleReadDeadline = WSPingInterval + WSPongTimeout
	// WSWriteTimeout bounds every outbound write.
	WSWriteTimeout = 5 * time.Second
)

// WSHandler upgrades authenticated requests to WebSocket sessions that stream
// hub deltas.
type WSHandler struct {
	Hub      *Hub
	Sessions *security.SessionManager
	Logger   *slog.Logger
}

// keepaliveReply is the pong frame answering a client ping. It bypasses the
// session sequence numbers (protocol §4.2).
type keepaliveReply struct {
	Type      string `json:"type"`
	Timestamp int64  `json:"timestamp"`
}

// writeJSON writes a JSON error body. Encode failures are terminal for the
// response: the status line is already written, so the write is simply
// abandoned.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ServeHTTP authenticates the request, enforces a same-origin policy for
// browser clients, and bridges the connection into the hub.
func (h *WSHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	logger := h.Logger
	if logger == nil {
		logger = slog.Default()
	}

	token := h.Sessions.TokenFromRequest(r)
	if token == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	sess, err := h.Sessions.Validate(token)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "origin_denied"})
			return
		}
	}

	dev, ok := h.Hub.Device(sess.DeviceID)
	if !ok {
		dev = domain.Device{DeviceID: sess.DeviceID}
	}
	cs := h.Hub.Register(KindWS, "", dev, sess.Scopes)
	// Deferred first so hub cleanup runs after the connection is closed.
	defer h.Hub.Unregister(cs)

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "server shutting down")

	// Writer goroutine: the only source of data frames, so envelope ordering
	// is preserved. coder/websocket serializes concurrent writes internally,
	// but a single writer keeps the ordering deterministic.
	go func() {
		for {
			select {
			case <-cs.Done():
				if err := conn.Close(websocket.StatusNormalClosure, "server shutting down"); err != nil {
					logger.Debug("transport: websocket close failed",
						slog.String("error", err.Error()))
				}
				return
			case env := <-cs.Events():
				ctx, cancel := context.WithTimeout(r.Context(), WSWriteTimeout)
				err := wsjson.Write(ctx, conn, env)
				cancel()
				if err != nil {
					logger.Debug("transport: websocket write failed",
						slog.String("error", err.Error()))
					h.Hub.Unregister(cs)
					return
				}
			}
		}
	}()

	// Ping goroutine: keeps the connection alive and bounds how long a dead
	// peer can go unnoticed between reads.
	go func() {
		ticker := time.NewTicker(WSPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-cs.Done():
				return
			case <-ticker.C:
				pingCtx, cancel := context.WithTimeout(r.Context(), WSPongTimeout)
				err := conn.Ping(pingCtx)
				cancel()
				if err != nil {
					h.Hub.Unregister(cs)
					return
				}
			}
		}
	}()

	// Read loop: the connection must always be read or control frames (pong
	// replies, close handshake) are never processed. Only client pings are
	// acted on; any other valid JSON message is ignored.
	for {
		readCtx, cancel := context.WithTimeout(r.Context(), WSIdleReadDeadline)
		var msg struct {
			Type      string `json:"type"`
			Timestamp int64  `json:"timestamp"`
		}
		err := wsjson.Read(readCtx, conn, &msg)
		cancel()
		if err != nil {
			h.Hub.Unregister(cs)
			return
		}
		if msg.Type != "ping" {
			continue
		}
		// Pongs bypass session sequence numbers per protocol §4.2.
		reply := keepaliveReply{Type: "pong", Timestamp: time.Now().UnixMilli()}
		writeCtx, cancelWrite := context.WithTimeout(r.Context(), WSWriteTimeout)
		err = wsjson.Write(writeCtx, conn, reply)
		cancelWrite()
		if err != nil {
			h.Hub.Unregister(cs)
			return
		}
	}
}
