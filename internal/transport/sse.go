package transport

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/security"
)

// sseHeartbeatInterval is how often a comment keepalive frame is emitted to
// hold the event stream open through idle periods and proxies. Test-shortenable
// override is allowed (white-box var, not a const).
var sseHeartbeatInterval = 15 * time.Second

// SSEHandler serves the Server-Sent Events transport at GET /api/v1/events.
// Every authenticated request becomes a long-lived hub session whose envelopes
// are serialized as SSE frames on a single goroutine.
type SSEHandler struct {
	Hub      *Hub
	Sessions *security.SessionManager
	Logger   *slog.Logger
}

// ServeHTTP authenticates the request, enforces a same-origin policy for
// browser clients, and streams hub envelopes until the client disconnects or
// the session is evicted.
func (h *SSEHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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

	// EventSource sends cookies automatically, so a cross-origin page could
	// stream another origin's deltas; the same-origin check from ws.go applies
	// here too.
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
	cs := h.Hub.Register(KindSSE, "", dev, sess.Scopes)
	// Deferred first so hub cleanup runs after the stream is abandoned.
	defer h.Hub.Unregister(cs)

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "stream_unsupported"})
		return
	}

	// All headers must be set before the first body byte is written.
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// Hint reverse proxies not to buffer the stream.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// Client disconnects cancel r.Context() promptly (net/http aborts the
	// background read), so the loop watches it directly instead of waiting
	// for the next failing write; write errors remain the backstop for
	// half-open connections whose context has not fired yet.
	ticker := time.NewTicker(sseHeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-cs.Done():
			return
		case <-r.Context().Done():
			return
		case env := <-cs.Events():
			payload, err := json.Marshal(env)
			if err != nil {
				// Skip the data on marshal failure; still emit a minimal
				// frame so the client sees the event class.
				payload = nil
			}
			if _, err := fmt.Fprintf(w, "event: %s\nid: %d\ndata: %s\n\n", env.Type, env.Seq, payload); err != nil {
				logger.Debug("transport: sse write failed",
					slog.String("error", err.Error()))
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				logger.Debug("transport: sse keepalive write failed",
					slog.String("error", err.Error()))
				return
			}
			flusher.Flush()
		}
	}
}
