package transport

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

const (
	ptyAuthCheckCtxKey ctxKey = "cyberdeck_pty_auth_check"
	ptyArmCheckCtxKey  ctxKey = "cyberdeck_pty_arm_check"
)

func withPTYAuthCheck(ctx context.Context, fn func() bool) context.Context {
	return context.WithValue(ctx, ptyAuthCheckCtxKey, fn)
}

func withPTYArmCheck(ctx context.Context, fn func(armToken string) bool) context.Context {
	return context.WithValue(ctx, ptyArmCheckCtxKey, fn)
}

func ptyArmCheckFromContext(ctx context.Context) func(armToken string) bool {
	fn, _ := ctx.Value(ptyArmCheckCtxKey).(func(armToken string) bool)
	return fn
}

func ptyAuthCheckFromContext(ctx context.Context) func() bool {
	fn, _ := ctx.Value(ptyAuthCheckCtxKey).(func() bool)
	return fn
}

// ServePTYWS bridges an authenticated & ARMED coder/websocket session to a host PTYSession,
// guaranteeing process-tree cleanup on disconnect, live revocation enforcement, and idle read deadline = ping_interval + pong_timeout.
func ServePTYWS(ptyProv providers.PTYProvider, pingInterval, pongTimeout time.Duration, w http.ResponseWriter, r *http.Request) {
	if ptyProv == nil || !ptyProv.Capability().Available {
		WriteError(w, http.StatusServiceUnavailable, "PTY provider unavailable")
		return
	}
	authCheck := ptyAuthCheckFromContext(r.Context())
	if authCheck != nil && !authCheck() {
		WriteError(w, http.StatusForbidden, "device revoked or missing terminal:pty scope")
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

	// If armToken was not pre-consumed via header/query, require it in the opening WS frame.
	if armCheck := ptyArmCheckFromContext(r.Context()); armCheck != nil {
		authCtx, authCancel := context.WithTimeout(ctx, 5*time.Second)
		_, raw, rErr := conn.Read(authCtx)
		authCancel()
		if rErr != nil {
			_ = conn.Close(websocket.StatusPolicyViolation, "missing opening pty.auth frame")
			return
		}
		var frame struct {
			Type     string `json:"type"`
			ArmToken string `json:"armToken"`
		}
		if err := json.Unmarshal(raw, &frame); err != nil || frame.Type != "pty.auth" || !armCheck(frame.ArmToken) {
			errCtx, errCancel := context.WithTimeout(ctx, 2*time.Second)
			_ = conn.Write(errCtx, websocket.MessageText, MarshalEnvelope(Envelope{
				Type:    "error",
				TS:      time.Now().UnixMilli(),
				Payload: map[string]string{"error": "action requires ARMED interlock for scope terminal:pty"},
			}))
			errCancel()
			_ = conn.Close(websocket.StatusPolicyViolation, "invalid or missing pty armToken")
			return
		}
	}

	sess, err := ptyProv.Start(ctx, "", 80, 24)
	if err != nil {
		errCtx, errCancel := context.WithTimeout(ctx, 2*time.Second)
		_ = conn.Write(errCtx, websocket.MessageText, MarshalEnvelope(Envelope{Type: "error", TS: time.Now().UnixMilli(), Payload: map[string]string{"error": err.Error()}}))
		errCancel()
		return
	}

	idleTimeout := IdleReadDeadline(pingInterval, pongTimeout)

	var wg sync.WaitGroup
	// LIFO defer order: cancel() -> sess.Close() -> wg.Wait() -> conn.Close().
	defer wg.Wait()
	defer func() {
		cancel()
		_ = sess.Close()
	}()

	// Periodic live revocation/scope check so even idle PTY shells terminate promptly.
	if authCheck != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if !authCheck() {
						_ = conn.Close(websocket.StatusPolicyViolation, "device revoked or terminal:pty scope removed")
						cancel()
						_ = sess.Close()
						return
					}
				}
			}
		}()
	}

	// PTY -> WebSocket reader goroutine.
	wg.Add(1)
	go func() {
		defer wg.Done()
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

	writeErr := func(msg string) bool {
		wCtx, wCancel := context.WithTimeout(ctx, 2*time.Second)
		wErr := conn.Write(wCtx, websocket.MessageText, MarshalEnvelope(Envelope{
			Type:    "error",
			TS:      time.Now().UnixMilli(),
			Payload: map[string]string{"error": msg},
		}))
		wCancel()
		return wErr == nil
	}

	// WebSocket -> PTY input/resize loop.
	for {
		rCtx, rCancel := context.WithTimeout(ctx, idleTimeout)
		_, data, err := conn.Read(rCtx)
		rCancel()
		if err != nil {
			return
		}
		if authCheck != nil && !authCheck() {
			_ = conn.Close(websocket.StatusPolicyViolation, "device revoked or terminal:pty scope removed")
			cancel()
			return
		}
		var msg struct {
			Type string `json:"type"`
			Data string `json:"data"`
			Cols uint16 `json:"cols"`
			Rows uint16 `json:"rows"`
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			if !writeErr("invalid pty message JSON") {
				cancel()
				return
			}
			continue
		}
		switch msg.Type {
		case "pty.resize":
			if msg.Cols > 0 && msg.Rows > 0 {
				if err := sess.Resize(msg.Cols, msg.Rows); err != nil {
					if !writeErr("pty resize failed") {
						cancel()
						return
					}
				}
			}
		case "pty.data":
			if _, err := sess.Write([]byte(msg.Data)); err != nil {
				cancel()
				return
			}
		case "ping":
			wCtx, wCancel := context.WithTimeout(ctx, 5*time.Second)
			wErr := conn.Write(wCtx, websocket.MessageText, MarshalEnvelope(Envelope{Type: "pong", TS: time.Now().UnixMilli()}))
			wCancel()
			if wErr != nil {
				cancel()
				return
			}
		}
	}
}
