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
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

const maxWSCommandWorkers = 4

func (s *Server) liveDeviceContext(deviceID string, fallback DeviceContext) (DeviceContext, bool) {
	if s.store == nil {
		return fallback, true
	}
	dev, ok := s.store.GetDevice(deviceID)
	if !ok || dev.Revoked {
		return DeviceContext{}, false
	}
	return DeviceContext{
		Device: dev,
		Scopes: append([]domain.Scope(nil), dev.Scopes...),
	}, true
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	sessID, err := security.RandomHex(8)
	if err != nil {
		s.logger.Error("generate ws session id failed", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(64 * 1024)
	defer conn.Close(websocket.StatusNormalClosure, "bye")

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	idleTimeout := IdleReadDeadline(s.cfg.PingInterval, s.cfg.PongTimeout)
	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())

	sess := s.hub.Register(sessID, dc.Device.ID, "ws", dc.Scopes, cancel)
	if sess == nil {
		_ = conn.Close(websocket.StatusInternalError, "session id collision")
		return
	}
	defer func() {
		s.hub.Unregister(sessID)
		if snap, ok := s.satellites.MarkDisconnected(dc.Device.ID); ok {
			s.hub.Publish(Envelope{Type: "satellite.updated", Payload: snap}, domain.ScopeHUDView)
		}
	}()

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
	if err := writeWSJSON(ctx, conn, hello); err != nil {
		return
	}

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

	cmdSem := make(chan struct{}, maxWSCommandWorkers)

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
			if wErr := writeWSJSON(ctx, conn, Envelope{Type: "error", TS: time.Now().UnixMilli(), Payload: map[string]string{"error": "invalid command JSON"}}); wErr != nil {
				cancel()
				return
			}
			continue
		}
		if req.Action == "ping" {
			if _, ok := s.liveDeviceContext(dc.Device.ID, dc); !ok {
				_ = conn.Close(websocket.StatusPolicyViolation, "device revoked")
				cancel()
				return
			}
			if wErr := writeWSJSON(ctx, conn, Envelope{Type: "pong", ID: req.ID, TS: time.Now().UnixMilli()}); wErr != nil {
				cancel()
				return
			}
			continue
		}
		if req.Action != "satellite.report" && req.Action != "satellite.event" && s.OnCommand == nil {
			continue
		}
		select {
		case cmdSem <- struct{}{}:
			wg.Add(1)
			go func(cmdReq CommandRequest) {
				defer wg.Done()
				defer func() { <-cmdSem }()
				liveDC, ok := s.liveDeviceContext(dc.Device.ID, dc)
				if !ok {
					_ = conn.Close(websocket.StatusPolicyViolation, "device revoked")
					cancel()
					return
				}
				var (
					res    any
					code   int
					cmdErr error
				)
				if handled, sRes, sCode, sErr := s.handleSatelliteCommand(ctx, liveDC, cmdReq); handled {
					res, code, cmdErr = sRes, sCode, sErr
				} else {
					res, code, cmdErr = s.OnCommand(ctx, liveDC, cmdReq)
				}
				if ctx.Err() != nil {
					return
				}
				var env Envelope
				if cmdErr != nil {
					env = Envelope{Type: "error", ID: cmdReq.ID, TS: time.Now().UnixMilli(), Payload: map[string]any{"code": code, "error": cmdErr.Error()}}
				} else {
					env = Envelope{Type: "cmd.ack", ID: cmdReq.ID, TS: time.Now().UnixMilli(), Payload: res}
				}
				if wErr := writeWSJSON(ctx, conn, env); wErr != nil {
					cancel()
				}
			}(req)
		default:
			if wErr := writeWSJSON(ctx, conn, Envelope{Type: "error", ID: req.ID, TS: time.Now().UnixMilli(), Payload: map[string]any{"code": http.StatusTooManyRequests, "error": "too many concurrent commands"}}); wErr != nil {
				cancel()
				return
			}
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
	sessID, err := security.RandomHex(8)
	if err != nil {
		s.logger.Error("generate sse session id failed", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to create session")
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	sess := s.hub.Register(sessID, dc.Device.ID, "sse", dc.Scopes, cancel)
	if sess == nil {
		WriteError(w, http.StatusInternalServerError, "session id collision")
		return
	}
	defer func() {
		s.hub.Unregister(sessID)
		if snap, ok := s.satellites.MarkDisconnected(dc.Device.ID); ok {
			s.hub.Publish(Envelope{Type: "satellite.updated", Payload: snap}, domain.ScopeHUDView)
		}
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	hello := Envelope{Type: "hello", TS: time.Now().UnixMilli(), Payload: map[string]any{"deviceId": dc.Device.ID, "scopes": dc.Scopes}}
	if _, err := fmt.Fprintf(w, "event: cyberdeck\ndata: %s\n\n", MarshalEnvelope(hello)); err != nil {
		return
	}
	flusher.Flush()

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-keepalive.C:
			if _, err := fmt.Fprintf(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case env, ok := <-sess.send:
			if !ok {
				return
			}
			if _, err := fmt.Fprintf(w, "event: cyberdeck\ndata: %s\n\n", MarshalEnvelope(env)); err != nil {
				return
			}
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
	if handled, sRes, sCode, sErr := s.handleSatelliteCommand(r.Context(), dc, req); handled {
		if sErr != nil {
			if sCode == 0 {
				sCode = http.StatusBadRequest
			}
			WriteError(w, sCode, sErr.Error())
			return
		}
		WriteJSON(w, http.StatusOK, sRes)
		return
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
