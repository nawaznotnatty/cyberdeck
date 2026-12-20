package transport

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// ServePTYWS bridges an authenticated & ARMED coder/websocket session to a host PTYSession,
// guaranteeing process-tree cleanup on disconnect and idle read deadline = ping_interval + pong_timeout.
func ServePTYWS(ptyProv providers.PTYProvider, pingInterval, pongTimeout time.Duration, w http.ResponseWriter, r *http.Request) {
	if ptyProv == nil || !ptyProv.Capability().Available {
		WriteError(w, http.StatusServiceUnavailable, "PTY provider unavailable")
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(64 * 1024)
	defer conn.Close(websocket.StatusNormalClosure, "pty closed")

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	sess, err := ptyProv.Start(ctx, "", 80, 24)
	if err != nil {
		_ = conn.Write(ctx, websocket.MessageText, MarshalEnvelope(Envelope{Type: "error", TS: time.Now().UnixMilli(), Payload: map[string]string{"error": err.Error()}}))
		return
	}

	idleTimeout := IdleReadDeadline(pingInterval, pongTimeout)

	// PTY -> WebSocket reader goroutine; wait for exit after closing sess so conn is never written after Close.
	done := make(chan struct{})
	defer func() {
		cancel()
		_ = sess.Close()
		<-done
	}()
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, err := sess.Read(buf)
			if n > 0 {
				wCtx, wCancel := context.WithTimeout(ctx, 5*time.Second)
				wErr := conn.Write(wCtx, websocket.MessageText, MarshalEnvelope(Envelope{
					Type:    "pty.data",
					TS:      time.Now().UnixMilli(),
					Payload: string(buf[:n]),
				}))
				wCancel()
				if wErr != nil {
					cancel()
					return
				}
			}
			if err != nil {
				cancel()
				return
			}
		}
	}()

	// WebSocket -> PTY input/resize loop.
	for {
		rCtx, rCancel := context.WithTimeout(ctx, idleTimeout)
		_, data, err := conn.Read(rCtx)
		rCancel()
		if err != nil {
			return
		}
		var msg struct {
			Type string `json:"type"`
			Data string `json:"data"`
			Cols uint16 `json:"cols"`
			Rows uint16 `json:"rows"`
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			_, _ = sess.Write(data)
			continue
		}
		switch msg.Type {
		case "pty.resize":
			if msg.Cols > 0 && msg.Rows > 0 {
				_ = sess.Resize(msg.Cols, msg.Rows)
			}
		case "pty.data":
			_, _ = sess.Write([]byte(msg.Data))
		case "ping":
			wCtx, wCancel := context.WithTimeout(ctx, 5*time.Second)
			_ = conn.Write(wCtx, websocket.MessageText, MarshalEnvelope(Envelope{Type: "pong", TS: time.Now().UnixMilli()}))
			wCancel()
		}
	}
}
