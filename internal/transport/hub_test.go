package transport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/security"
	"cyberdeck/internal/infra/store"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestClientSessionNextSeqMonotonicConcurrent(t *testing.T) {
	cs := &ClientSession{
		send: make(chan Envelope, SendBufferSize),
		done: make(chan struct{}),
	}

	const goroutines = 8
	const perGoroutine = 500

	results := make([][]uint64, goroutines)
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			seqs := make([]uint64, 0, perGoroutine)
			for i := 0; i < perGoroutine; i++ {
				seqs = append(seqs, cs.NextSeq())
			}
			results[g] = seqs
		}(g)
	}
	wg.Wait()

	seen := make(map[uint64]int, goroutines*perGoroutine)
	for _, seqs := range results {
		for _, s := range seqs {
			seen[s]++
		}
	}
	if len(seen) != goroutines*perGoroutine {
		t.Fatalf("got %d unique sequence numbers, want %d", len(seen), goroutines*perGoroutine)
	}
	for s := uint64(1); s <= goroutines*perGoroutine; s++ {
		if seen[s] != 1 {
			t.Fatalf("sequence number %d seen %d times, want exactly once", s, seen[s])
		}
	}
}

func TestEnqueueNonBlockingWhenFull(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	h := NewHub(st, nil)

	cs := h.Register(KindWS, "", domain.Device{DeviceID: "dev_enqueue"}, nil)
	for i := 0; i < SendBufferSize; i++ {
		env := Envelope{Seq: uint64(i + 1), Type: TypeStateDelta}
		if !cs.Enqueue(env) {
			t.Fatalf("Enqueue #%d failed, want success while the buffer has room", i+1)
		}
	}

	extra := Envelope{Seq: SendBufferSize + 1, Type: TypeStateDelta}
	if cs.Enqueue(extra) {
		t.Fatal("Enqueue succeeded on a full buffer, want false")
	}

	// Freeing one slot makes room for exactly one more envelope.
	<-cs.Events()
	if !cs.Enqueue(extra) {
		t.Fatal("Enqueue failed after draining one envelope, want success")
	}

	// After unregister the done channel is closed and Enqueue refuses forever.
	h.Unregister(cs)
	if cs.Enqueue(Envelope{Type: TypeStateDelta}) {
		t.Fatal("Enqueue succeeded after Unregister, want false")
	}
}

func TestRegisterUnregisterIdempotent(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	h := NewHub(st, nil)

	ws := h.Register(KindWS, "", domain.Device{DeviceID: "dev_ws"}, nil)
	poll := h.Register(KindPoll, "poll/dev_poll", domain.Device{DeviceID: "dev_poll"}, nil)
	if got := h.Count(); got != 2 {
		t.Fatalf("Count() = %d, want 2 after ws + poll registration", got)
	}

	pollAgain := h.Register(KindPoll, "poll/dev_poll", domain.Device{DeviceID: "dev_poll"}, nil)
	if pollAgain != poll {
		t.Fatal("re-Register with the same live poll key returned a different session")
	}
	if got := h.Count(); got != 2 {
		t.Fatalf("Count() = %d, want 2 after poll key reuse", got)
	}

	// Double unregister must not panic (a second close would) and must leave
	// the hub empty.
	h.Unregister(ws)
	h.Unregister(poll)
	h.Unregister(ws)
	h.Unregister(poll)
	if got := h.Count(); got != 0 {
		t.Fatalf("Count() = %d, want 0 after unregistering both sessions", got)
	}
	for _, cs := range []*ClientSession{ws, poll} {
		select {
		case <-cs.Done():
		default:
			t.Fatalf("session %d: Done() not closed after Unregister", cs.ID())
		}
	}

	pollNew := h.Register(KindPoll, "poll/dev_poll", domain.Device{DeviceID: "dev_poll"}, nil)
	if pollNew == poll {
		t.Fatal("re-Register after Unregister reused the dead session")
	}
}

func TestHubBroadcastFanout(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	h := NewHub(st, nil)

	ws := h.Register(KindWS, "", domain.Device{DeviceID: "dev_ws"}, nil)
	sse := h.Register(KindSSE, "", domain.Device{DeviceID: "dev_sse"}, nil)

	if err := st.UpdateConfig(func(*store.Config) error { return nil }); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}

	for _, cs := range []*ClientSession{ws, sse} {
		select {
		case env := <-cs.Events():
			if env.Type != TypeConfigDelta {
				t.Fatalf("session %d: envelope type = %q, want %q", cs.ID(), env.Type, TypeConfigDelta)
			}
			if env.Seq != 1 {
				t.Fatalf("session %d: envelope seq = %d, want 1", cs.ID(), env.Seq)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("session %d: no envelope within 2s", cs.ID())
		}
	}

	h.Close()
	for _, cs := range []*ClientSession{ws, sse} {
		select {
		case <-cs.Done():
		case <-time.After(2 * time.Second):
			t.Fatalf("session %d: Done() not closed after Hub.Close", cs.ID())
		}
	}

	// Post-Close mutations must not reach the unsubscribed hub.
	if err := st.UpdateConfig(func(*store.Config) error { return nil }); err != nil {
		t.Fatalf("post-Close UpdateConfig: %v", err)
	}
	select {
	case env := <-ws.Events():
		t.Fatalf("unexpected envelope after Close: %+v", env)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestHubEvictsSlowConsumer(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	h := NewHub(st, nil)

	cs := h.Register(KindWS, "", domain.Device{DeviceID: "dev_slow"}, nil)

	for i := 0; i < SendBufferSize+10; i++ {
		if err := st.UpdateDeck(func(*domain.Deck) error { return nil }); err != nil {
			t.Fatalf("UpdateDeck #%d: %v", i+1, err)
		}
	}

	select {
	case <-cs.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("slow consumer not evicted within 2s")
	}
	if got := h.Count(); got != 0 {
		t.Fatalf("Count() = %d, want 0 after eviction", got)
	}
}

func TestWSRoundTrip(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	scopes := []domain.Scope{domain.ScopeHUDView, domain.ScopeTelemetryRead}
	if err := st.UpsertDevice(domain.Device{DeviceID: "dev_test", GrantedScopes: scopes}); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}
	sm, err := security.NewSessionManager(st)
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}
	token, _, err := sm.Issue("dev_test", scopes, time.Hour)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	hub := NewHub(st, nil)
	ts := httptest.NewServer(&WSHandler{Hub: hub, Sessions: sm})
	defer ts.Close()

	dialCtx, cancelDial := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelDial()
	conn, _, err := websocket.Dial(dialCtx, "ws://"+ts.Listener.Addr().String()+"/api/v1/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
	})
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "bye") }()

	// The server-side config delta arrives as the session's first envelope.
	if err := st.UpdateConfig(func(*store.Config) error { return nil }); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	readCtx, cancelRead := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelRead()
	var env Envelope
	if err := wsjson.Read(readCtx, conn, &env); err != nil {
		t.Fatalf("wsjson.Read envelope: %v", err)
	}
	if env.Type != TypeConfigDelta {
		t.Fatalf("envelope type = %q, want %q", env.Type, TypeConfigDelta)
	}
	if env.Seq != 1 {
		t.Fatalf("envelope seq = %d, want 1", env.Seq)
	}

	// A client ping is answered by a pong.
	if err := wsjson.Write(dialCtx, conn, map[string]any{"type": "ping"}); err != nil {
		t.Fatalf("wsjson.Write ping: %v", err)
	}
	var pong struct {
		Type      string `json:"type"`
		Timestamp int64  `json:"timestamp"`
	}
	if err := wsjson.Read(readCtx, conn, &pong); err != nil {
		t.Fatalf("wsjson.Read pong: %v", err)
	}
	if pong.Type != "pong" {
		t.Fatalf("reply type = %q, want %q", pong.Type, "pong")
	}

	_ = conn.Close(websocket.StatusNormalClosure, "bye")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hub.Count() == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("hub.Count() = %d, want 0 after client close", hub.Count())
}

func TestWSUnauthorized(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	sm, err := security.NewSessionManager(st)
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}
	hub := NewHub(st, nil)
	ts := httptest.NewServer(&WSHandler{Hub: hub, Sessions: sm})
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// On a failed handshake Dial returns a non-nil response carrying the
	// failure status; coder/websocket v1.8.12 has no ErrBadHandshake.
	conn, resp, err := websocket.Dial(ctx, "ws://"+ts.Listener.Addr().String()+"/api/v1/ws", nil)
	if err == nil {
		_ = conn.Close(websocket.StatusNormalClosure, "unexpected success")
		t.Fatal("websocket.Dial succeeded without a token, want handshake failure")
	}
	if resp == nil {
		t.Fatal("websocket.Dial returned a nil response on handshake failure")
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("handshake status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
	}
}

func TestWSOriginMismatch(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	scopes := []domain.Scope{domain.ScopeHUDView}
	if err := st.UpsertDevice(domain.Device{DeviceID: "dev_origin", GrantedScopes: scopes}); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}
	sm, err := security.NewSessionManager(st)
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}
	token, _, err := sm.Issue("dev_origin", scopes, time.Hour)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	hub := NewHub(st, nil)
	ts := httptest.NewServer(&WSHandler{Hub: hub, Sessions: sm})
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, "ws://"+ts.Listener.Addr().String()+"/api/v1/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization": []string{"Bearer " + token},
			"Origin":        []string{"http://evil.example"},
		},
	})
	if err == nil {
		_ = conn.Close(websocket.StatusNormalClosure, "unexpected success")
		t.Fatal("websocket.Dial succeeded with a mismatched Origin, want 403")
	}
	if resp == nil {
		t.Fatal("websocket.Dial returned a nil response on handshake failure")
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("handshake status = %d, want %d", resp.StatusCode, http.StatusForbidden)
	}
}
