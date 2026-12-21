package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(64 * 1024)
	defer conn.Close(websocket.StatusNormalClosure, "bye")

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	sessID, _ := security.RandomHex(8)
	idleTimeout := IdleReadDeadline(s.cfg.PingInterval, s.cfg.PongTimeout)
	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())

	sess := s.hub.Register(sessID, dc.Device.ID, "ws", dc.Scopes, cancel)
	defer s.hub.Unregister(sessID)

	// Send initial welcome + deck snapshot.
	hello := Envelope{
		Type: "hello",
		TS:   time.Now().UnixMilli(),
		Payload: map[string]any{
			"deviceId":     dc.Device.ID,
			"scopes":       dc.Scopes,
			"pingInterval": int(s.cfg.PingInterval / time.Millisecond),
			"pongTimeout":  int(s.cfg.PongTimeout / time.Millisecond),
			"idleDeadline": int(idleTimeout / time.Millisecond),
		},
	}
	_ = writeWSJSON(ctx, conn, hello)

	// LIFO defer order guarantees cancel() -> wg.Wait() -> conn.Close().
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()

	// Keepalive ping loop enforcing idle read deadline = ping_interval + pong_timeout.
	wg.Add(1)
	go func() {
		defer wg.Done()
		pingTicker := time.NewTicker(s.cfg.PingInterval)
		defer pingTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-pingTicker.C:
				if time.Since(time.Unix(0, lastActivity.Load())) > idleTimeout {
					cancel()
					return
				}
				pingCtx, pingCancel := context.WithTimeout(ctx, s.cfg.PongTimeout)
				err := conn.Ping(pingCtx)
				pingCancel()
				if err != nil {
					if time.Since(time.Unix(0, lastActivity.Load())) > idleTimeout {
						cancel()
						return
					}
				} else {
					lastActivity.Store(time.Now().UnixNano())
				}
			}
		}
	}()

	// Writer goroutine draining hub outbound queue.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case env, ok := <-sess.send:
				if !ok {
					return
				}
				if err := writeWSJSON(ctx, conn, env); err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// Reader loop with strict idle deadline = ping_interval + pong_timeout.
	for {
		readCtx, readCancel := context.WithTimeout(ctx, idleTimeout)
		_, data, err := conn.Read(readCtx)
		readCancel()
		if err != nil {
			return
		}
		lastActivity.Store(time.Now().UnixNano())
		var req CommandRequest
		if err := json.Unmarshal(data, &req); err != nil {
			_ = writeWSJSON(ctx, conn, Envelope{Type: "error", TS: time.Now().UnixMilli(), Payload: map[string]string{"error": "invalid command JSON"}})
			continue
		}
		if req.Action == "ping" {
			_ = writeWSJSON(ctx, conn, Envelope{Type: "pong", ID: req.ID, TS: time.Now().UnixMilli()})
			continue
		}
		if s.OnCommand != nil {
			res, code, cmdErr := s.OnCommand(ctx, dc, req)
			if cmdErr != nil {
				_ = writeWSJSON(ctx, conn, Envelope{Type: "error", ID: req.ID, TS: time.Now().UnixMilli(), Payload: map[string]any{"code": code, "error": cmdErr.Error()}})
				continue
			}
			_ = writeWSJSON(ctx, conn, Envelope{Type: "cmd.ack", ID: req.ID, TS: time.Now().UnixMilli(), Payload: res})
		}
	}
}

func writeWSJSON(ctx context.Context, conn *websocket.Conn, env Envelope) error {
	wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return conn.Write(wCtx, websocket.MessageText, MarshalEnvelope(env))
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	flusher, ok := w.(http.Flusher)
	if !ok {
		WriteError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	sessID, _ := security.RandomHex(8)
	sess := s.hub.Register(sessID, dc.Device.ID, "sse", dc.Scopes, cancel)
	defer s.hub.Unregister(sessID)

	hello := Envelope{Type: "hello", TS: time.Now().UnixMilli(), Payload: map[string]any{"deviceId": dc.Device.ID, "scopes": dc.Scopes}}
	fmt.Fprintf(w, "event: cyberdeck\ndata: %s\n\n", MarshalEnvelope(hello))
	flusher.Flush()

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-keepalive.C:
			fmt.Fprintf(w, ": keepalive\n\n")
			flusher.Flush()
		case env, ok := <-sess.send:
			if !ok {
				return
			}
			fmt.Fprintf(w, "event: cyberdeck\ndata: %s\n\n", MarshalEnvelope(env))
			flusher.Flush()
		}
	}
}

func (s *Server) handlePoll(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	timeoutMs, _ := strconv.Atoi(r.URL.Query().Get("timeout"))
	if timeoutMs < 0 {
		timeoutMs = 0
	}
	if timeoutMs > 15000 {
		timeoutMs = 15000
	}
	seq, events := s.hub.PollSince(r.Context(), since, dc.Scopes, time.Duration(timeoutMs)*time.Millisecond)
	if events == nil {
		events = []Envelope{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"seq": seq, "events": events})
}

func (s *Server) handleCommand(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	var req CommandRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid command JSON")
		return
	}
	if req.ArmToken == "" {
		req.ArmToken = r.Header.Get(security.ArmTokenHeader)
	}
	if s.OnCommand == nil {
		WriteJSON(w, http.StatusOK, map[string]any{"status": "noop"})
		return
	}
	res, code, err := s.OnCommand(r.Context(), dc, req)
	if err != nil {
		if code == 0 {
			code = http.StatusBadRequest
		}
		WriteError(w, code, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, res)
}
