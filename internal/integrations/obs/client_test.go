package obs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestIdleReadDeadlineFormula(t *testing.T) {
	t.Parallel()
	if got := IdleReadDeadline(15*time.Second, 10*time.Second); got != 25*time.Second {
		t.Fatalf("IdleReadDeadline(15s, 10s) = %v, want 25s", got)
	}
	if got := IdleReadDeadline(0, 0); got != 25*time.Second {
		t.Fatalf("IdleReadDeadline(0, 0) = %v, want 25s", got)
	}
}

func TestOBSClientHandshakeCommandsAndEvents(t *testing.T) {
	t.Parallel()

	const password = "obs-super-secret-password"
	const salt = "test-salt-123"
	const challenge = "test-challenge-456"

	var (
		mu       sync.Mutex
		requests []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "done") }()

		ctx := r.Context()
		hello := map[string]any{
			"obsWebSocketVersion": "5.4.0",
			"rpcVersion":          1,
			"authentication": map[string]string{
				"challenge": challenge,
				"salt":      salt,
			},
		}
		if err := writeEnvelope(ctx, conn, opHello, hello); err != nil {
			return
		}

		identEnv, err := readEnvelope(ctx, conn)
		if err != nil || identEnv.Op != opIdentify {
			return
		}
		var ident identifyPayload
		if err := json.Unmarshal(identEnv.D, &ident); err != nil {
			return
		}
		wantAuth := computeOBSAuth(password, salt, challenge)
		if ident.Authentication != wantAuth {
			_ = conn.Close(websocket.StatusPolicyViolation, "bad auth")
			return
		}

		if err := writeEnvelope(ctx, conn, opIdentified, map[string]int{"negotiatedRpcVersion": 1}); err != nil {
			return
		}

		streaming := false
		recording := false

		for {
			env, err := readEnvelope(ctx, conn)
			if err != nil {
				return
			}
			if env.Op != opRequest {
				continue
			}
			var req requestPayload
			if err := json.Unmarshal(env.D, &req); err != nil {
				continue
			}
			mu.Lock()
			requests = append(requests, req.RequestType)
			mu.Unlock()

			respData := map[string]any{}
			switch req.RequestType {
			case "ToggleStream":
				streaming = !streaming
				respData["outputActive"] = streaming
			case "ToggleRecord":
				recording = !recording
				respData["outputActive"] = recording
			case "SetCurrentProgramScene":
				// Push an event as well to test event handling + callback.
				_ = writeEnvelope(ctx, conn, opEvent, map[string]any{
					"eventType": "CurrentProgramSceneChanged",
					"eventData": req.RequestData,
				})
			case "SetInputMute":
				_ = writeEnvelope(ctx, conn, opEvent, map[string]any{
					"eventType": "InputMuteStateChanged",
					"eventData": req.RequestData,
				})
			}

			resp := map[string]any{
				"requestType": req.RequestType,
				"requestId":   req.RequestID,
				"requestStatus": map[string]any{
					"result": true,
					"code":   100,
				},
				"responseData": respData,
			}
			if err := writeEnvelope(ctx, conn, opRequestResponse, resp); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	eventCh := make(chan Event, 4)
	client := NewClient(ClientConfig{
		URL:            wsURL,
		Password:       password,
		PingInterval:   500 * time.Millisecond,
		PongTimeout:    500 * time.Millisecond,
		RequestTimeout: 2 * time.Second,
		OnEvent: func(ev Event, snap StateSnapshot) {
			eventCh <- ev
		},
	})
	defer func() { _ = client.Close() }()

	if err := client.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	if err := client.SwitchScene(context.Background(), "Coding"); err != nil {
		t.Fatalf("SwitchScene: %v", err)
	}
	if err := client.ToggleStream(context.Background()); err != nil {
		t.Fatalf("ToggleStream: %v", err)
	}
	if err := client.ToggleRecord(context.Background()); err != nil {
		t.Fatalf("ToggleRecord: %v", err)
	}
	if err := client.SaveReplayBuffer(context.Background()); err != nil {
		t.Fatalf("SaveReplayBuffer: %v", err)
	}
	if err := client.SetInputMute(context.Background(), "Mic/Aux", true); err != nil {
		t.Fatalf("SetInputMute: %v", err)
	}

	snap := client.State()
	if !snap.Connected || snap.CurrentScene != "Coding" || !snap.Streaming || !snap.Recording || !snap.MutedInputs["Mic/Aux"] {
		t.Fatalf("unexpected OBS state snapshot: %+v", snap)
	}

	select {
	case ev := <-eventCh:
		if ev.Type == "" {
			t.Fatal("received empty OBS event type")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OBS event callback")
	}

	mu.Lock()
	gotReqs := append([]string(nil), requests...)
	mu.Unlock()
	if len(gotReqs) != 5 {
		t.Fatalf("server received %d requests (%v), want 5", len(gotReqs), gotReqs)
	}
}

func TestOBSClientBadPasswordRejected(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "done") }()
		_ = writeEnvelope(r.Context(), conn, opHello, map[string]any{
			"rpcVersion": 1,
			"authentication": map[string]string{
				"challenge": "c1",
				"salt":      "s1",
			},
		})
		_, _ = readEnvelope(r.Context(), conn)
		_ = conn.Close(websocket.StatusPolicyViolation, "auth failed")
	}))
	defer srv.Close()

	client := NewClient(ClientConfig{
		URL:      "ws" + strings.TrimPrefix(srv.URL, "http"),
		Password: "wrong",
	})
	defer func() { _ = client.Close() }()

	if err := client.Connect(context.Background()); err == nil {
		t.Fatal("expected bad password to fail handshake")
	}
}

func TestOBSClientIdleKeepaliveAndDeadPeerDisconnect(t *testing.T) {
	t.Parallel()

	t.Run("healthy_idle_stays_connected_with_pong", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = conn.Close(websocket.StatusNormalClosure, "done") }()

			ctx := r.Context()
			if err := writeEnvelope(ctx, conn, opHello, map[string]any{"obsWebSocketVersion": "5.4.0", "rpcVersion": 1}); err != nil {
				return
			}
			if env, err := readEnvelope(ctx, conn); err != nil || env.Op != opIdentify {
				return
			}
			if err := writeEnvelope(ctx, conn, opIdentified, map[string]int{"negotiatedRpcVersion": 1}); err != nil {
				return
			}
			for {
				env, err := readEnvelope(ctx, conn)
				if err != nil {
					return
				}
				if env.Op != opRequest {
					continue
				}
				var req requestPayload
				if json.Unmarshal(env.D, &req) != nil {
					continue
				}
				_ = writeEnvelope(ctx, conn, opRequestResponse, map[string]any{
					"requestType": req.RequestType,
					"requestId":   req.RequestID,
					"requestStatus": map[string]any{
						"result": true,
						"code":   100,
					},
					"responseData": map[string]any{},
				})
			}
		}))
		defer srv.Close()

		client := NewClient(ClientConfig{
			URL:            "ws" + strings.TrimPrefix(srv.URL, "http"),
			PingInterval:   60 * time.Millisecond,
			PongTimeout:    40 * time.Millisecond,
			RequestTimeout: time.Second,
		})
		defer func() { _ = client.Close() }()

		if err := client.Connect(context.Background()); err != nil {
			t.Fatalf("Connect: %v", err)
		}

		// Stay idle >2x IdleReadDeadline (100ms) with zero application frames.
		time.Sleep(250 * time.Millisecond)

		snap := client.State()
		if !snap.Connected {
			t.Fatalf("healthy idle OBS client disconnected unexpectedly: lastError=%q", snap.LastError)
		}
		if err := client.SaveReplayBuffer(context.Background()); err != nil {
			t.Fatalf("request after idle keepalive failed: %v", err)
		}
	})

	t.Run("non_ponging_peer_disconnects", func(t *testing.T) {
		t.Parallel()

		releaseServer := make(chan struct{})
		defer close(releaseServer)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = conn.Close(websocket.StatusNormalClosure, "done") }()

			ctx := r.Context()
			if err := writeEnvelope(ctx, conn, opHello, map[string]any{"obsWebSocketVersion": "5.4.0", "rpcVersion": 1}); err != nil {
				return
			}
			if env, err := readEnvelope(ctx, conn); err != nil || env.Op != opIdentify {
				return
			}
			if err := writeEnvelope(ctx, conn, opIdentified, map[string]int{"negotiatedRpcVersion": 1}); err != nil {
				return
			}
			// Stop reading so coder/websocket never processes incoming Ping frames or sends Pongs.
			select {
			case <-ctx.Done():
			case <-releaseServer:
			}
		}))
		defer srv.Close()

		client := NewClient(ClientConfig{
			URL:          "ws" + strings.TrimPrefix(srv.URL, "http"),
			PingInterval: 60 * time.Millisecond,
			PongTimeout:  40 * time.Millisecond,
		})
		defer func() { _ = client.Close() }()

		if err := client.Connect(context.Background()); err != nil {
			t.Fatalf("Connect: %v", err)
		}

		deadline := time.Now().Add(500 * time.Millisecond)
		for time.Now().Before(deadline) {
			if !client.State().Connected {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal("expected non-ponging OBS connection to disconnect within pingInterval + pongTimeout")
	})
}
