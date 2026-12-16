package transport

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/security"
	"cyberdeck/internal/infra/store"
)

// streamEnv bundles everything a streaming/polling test needs: a store with a
// paired device, a hub wired to it, a valid session token, and an httptest
// server exposing both handlers.
type streamEnv struct {
	st    *store.Store
	hub   *Hub
	token string
	ts    *httptest.Server
}

// startStreamEnv builds a streamEnv for deviceID. Both handlers are mounted on
// a plain ServeMux without method restriction so requests that skip mux-level
// method checks (e.g. POST to the poll endpoint) reach the handlers and
// produce the handlers' own error responses.
func startStreamEnv(t *testing.T, deviceID string) *streamEnv {
	t.Helper()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	scopes := []domain.Scope{domain.ScopeHUDView, domain.ScopeTelemetryRead}
	if err := st.UpsertDevice(domain.Device{DeviceID: deviceID, GrantedScopes: scopes}); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}
	sm, err := security.NewSessionManager(st)
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}
	token, _, err := sm.Issue(deviceID, scopes, time.Hour)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	hub := NewHub(st, nil)
	mux := http.NewServeMux()
	mux.Handle("/api/v1/events", &SSEHandler{Hub: hub, Sessions: sm})
	mux.Handle("/api/v1/poll", &PollHandler{Hub: hub, Sessions: sm})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	return &streamEnv{st: st, hub: hub, token: token, ts: ts}
}

// waitHubSessions polls hub.Count() until it reaches want or fails after 2s.
func waitHubSessions(t *testing.T, hub *Hub, want int) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hub.Count() == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("hub.Count() = %d, want %d", hub.Count(), want)
}

// pollGet issues one authenticated long-poll GET with the given timeout_ms and
// a context guard, so a wedged handler fails the test instead of hanging it.
func pollGet(t *testing.T, env *streamEnv, timeoutMS string, ctxTimeout time.Duration) pollResponse {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), ctxTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.ts.URL+"/api/v1/poll?timeout_ms="+timeoutMS, nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.token)
	resp, err := env.ts.Client().Do(req)
	if err != nil {
		t.Fatalf("poll GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll GET status = %d, want 200", resp.StatusCode)
	}
	var pr pollResponse
	if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
		t.Fatalf("poll GET decode: %v", err)
	}
	return pr
}

// decodeErrorBody reads a JSON error response and returns its error field.
func decodeErrorBody(t *testing.T, resp *http.Response) string {
	t.Helper()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var got struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode error body %q: %v", string(body), err)
	}
	return got.Error
}

func TestSSERoundTrip(t *testing.T) {
	env := startStreamEnv(t, "dev_sse_roundtrip")

	reqCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, env.ts.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.token)

	type sseResult struct {
		headers http.Header
		lines   []string
		err     error
	}
	// Buffered send: a timeout path must not leak the reader goroutine.
	results := make(chan sseResult, 1)
	go func() {
		resp, err := env.ts.Client().Do(req)
		if err != nil {
			results <- sseResult{err: err}
			return
		}
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		var lines []string
		for sc.Scan() {
			lines = append(lines, sc.Text())
			if strings.HasPrefix(sc.Text(), "data:") {
				break // complete event frame received
			}
		}
		results <- sseResult{headers: resp.Header, lines: lines, err: sc.Err()}
	}()

	waitHubSessions(t, env.hub, 1)
	if err := env.st.UpdateConfig(func(*store.Config) error { return nil }); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}

	select {
	case res := <-results:
		if res.err != nil {
			t.Fatalf("SSE stream: %v", res.err)
		}
		if got := res.headers.Get("Content-Type"); got != "text/event-stream" {
			t.Fatalf("Content-Type = %q, want %q", got, "text/event-stream")
		}
		if got := res.headers.Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("Cache-Control = %q, want %q", got, "no-cache")
		}
		frame := strings.Join(res.lines, "\n")
		if !strings.Contains(frame, "event: "+TypeConfigDelta) {
			t.Fatalf("frame %q missing event line for %q", frame, TypeConfigDelta)
		}
		if !strings.Contains(frame, "id: 1") {
			t.Fatalf("frame %q missing id line for seq 1", frame)
		}
		if !strings.Contains(frame, `"seq":1`) {
			t.Fatalf("frame %q missing seq in data payload", frame)
		}
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("timed out waiting for SSE config_delta frame")
	}

	// Cancelling the client request must end the stream promptly and
	// unregister the session.
	cancel()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if env.hub.Count() == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("hub.Count() = %d, want 0 after client cancel", env.hub.Count())
}

func TestSSEHeartbeat(t *testing.T) {
	prev := sseHeartbeatInterval
	sseHeartbeatInterval = 50 * time.Millisecond
	t.Cleanup(func() { sseHeartbeatInterval = prev })

	env := startStreamEnv(t, "dev_sse_heartbeat")

	reqCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, env.ts.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.token)

	// Buffered send: a timeout path must not leak the reader goroutine.
	keepalive := make(chan error, 1)
	go func() {
		resp, err := env.ts.Client().Do(req)
		if err != nil {
			keepalive <- err
			return
		}
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if sc.Text() == ": keepalive" {
				keepalive <- nil
				return
			}
		}
		keepalive <- sc.Err()
	}()

	// Registration implies the stream reached its select loop, so the
	// shortened heartbeat ticker is already armed.
	waitHubSessions(t, env.hub, 1)

	select {
	case err := <-keepalive:
		if err != nil {
			t.Fatalf("keepalive read: %v", err)
		}
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("timed out waiting for keepalive comment")
	}
}

func TestSSEUnauthorized(t *testing.T) {
	env := startStreamEnv(t, "dev_sse_auth")

	resp, err := http.Get(env.ts.URL + "/api/v1/events")
	if err != nil {
		t.Fatalf("GET events: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if got := decodeErrorBody(t, resp); got != "unauthorized" {
		t.Fatalf("error = %q, want %q", got, "unauthorized")
	}
}

func TestSSEOriginMismatch(t *testing.T) {
	env := startStreamEnv(t, "dev_sse_origin")

	req, err := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.token)
	req.Header.Set("Origin", "http://evil.example")
	resp, err := env.ts.Client().Do(req)
	if err != nil {
		t.Fatalf("GET events: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	if got := decodeErrorBody(t, resp); got != "origin_denied" {
		t.Fatalf("error = %q, want %q", got, "origin_denied")
	}
}

func TestPollWaitAndDeliver(t *testing.T) {
	env := startStreamEnv(t, "dev_poll_wait")

	done := make(chan pollResponse, 1)
	go func() {
		done <- pollGet(t, env, "2000", 5*time.Second)
	}()

	// The poll session must be registered before the delta fires so the
	// envelope is buffered into the live session.
	waitHubSessions(t, env.hub, 1)
	if err := env.st.UpdateConfig(func(*store.Config) error { return nil }); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}

	select {
	case pr := <-done:
		if len(pr.Events) != 1 {
			t.Fatalf("len(events) = %d, want 1", len(pr.Events))
		}
		if pr.Events[0].Type != TypeConfigDelta {
			t.Fatalf("event type = %q, want %q", pr.Events[0].Type, TypeConfigDelta)
		}
		if pr.Events[0].Seq != 1 {
			t.Fatalf("event seq = %d, want 1", pr.Events[0].Seq)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for poll response")
	}
}

func TestPollSeqContinuityAcrossPolls(t *testing.T) {
	env := startStreamEnv(t, "dev_poll_cont")

	// Two empty polls: no events, and the per-device session persists.
	for i := 0; i < 2; i++ {
		pr := pollGet(t, env, "200", 3*time.Second)
		if len(pr.Events) != 0 {
			t.Fatalf("poll %d: len(events) = %d, want 0", i, len(pr.Events))
		}
	}
	waitHubSessions(t, env.hub, 1)

	if err := env.st.UpdateConfig(func(*store.Config) error { return nil }); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	pr := pollGet(t, env, "2000", 3*time.Second)
	if len(pr.Events) != 1 || pr.Events[0].Seq != 1 {
		t.Fatalf("events = %+v, want a single seq 1 envelope", pr.Events)
	}

	if err := env.st.UpdateConfig(func(*store.Config) error { return nil }); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	// timeout_ms=0 falls back to the default wait, but the envelope is already
	// buffered in the reused session, so the call returns immediately.
	pr = pollGet(t, env, "0", 3*time.Second)
	if len(pr.Events) != 1 || pr.Events[0].Seq != 2 {
		t.Fatalf("events = %+v, want a single seq 2 envelope", pr.Events)
	}
}

func TestPollTimeoutEmpty(t *testing.T) {
	env := startStreamEnv(t, "dev_poll_empty")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.ts.URL+"/api/v1/poll?timeout_ms=200", nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.token)

	start := time.Now()
	resp, err := env.ts.Client().Do(req)
	if err != nil {
		t.Fatalf("poll GET: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	elapsed := time.Since(start)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("poll elapsed %v, want < 2s", elapsed)
	}
	// writeJSON uses json.Encoder, so the empty batch serializes as [] with a
	// trailing newline — never null.
	if got := strings.TrimSpace(string(body)); got != `{"events":[]}` {
		t.Fatalf("body = %q, want %q", got, `{"events":[]}`)
	}
}

func TestPollUnauthorized(t *testing.T) {
	env := startStreamEnv(t, "dev_poll_auth")

	resp, err := http.Get(env.ts.URL + "/api/v1/poll")
	if err != nil {
		t.Fatalf("GET poll: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if got := decodeErrorBody(t, resp); got != "unauthorized" {
		t.Fatalf("error = %q, want %q", got, "unauthorized")
	}
}

func TestPollMethodNotAllowed(t *testing.T) {
	env := startStreamEnv(t, "dev_poll_method")

	resp, err := http.Post(env.ts.URL+"/api/v1/poll", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("POST poll: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", resp.StatusCode)
	}
	if got := decodeErrorBody(t, resp); got != "method_not_allowed" {
		t.Fatalf("error = %q, want %q", got, "method_not_allowed")
	}
}

func TestPollTimeoutCap(t *testing.T) {
	env := startStreamEnv(t, "dev_poll_cap")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.ts.URL+"/api/v1/poll?timeout_ms=999999", nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.token)

	start := time.Now()
	_, err = env.ts.Client().Do(req)
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("poll GET err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed >= 5*time.Second {
		t.Fatalf("poll elapsed %v, want < 5s", elapsed)
	}

	// The endpoint stays healthy: a normal poll after the abandoned one
	// returns promptly with an empty batch.
	pr := pollGet(t, env, "200", 3*time.Second)
	if len(pr.Events) != 0 {
		t.Fatalf("len(events) = %d, want 0", len(pr.Events))
	}
}

func TestPollTimeoutResolution(t *testing.T) {
	cases := []struct {
		raw  string
		want time.Duration
	}{
		{"", PollDefaultTimeout},
		{"abc", PollDefaultTimeout},
		{"0", PollDefaultTimeout},
		{"-5", PollDefaultTimeout},
		{"200", 200 * time.Millisecond},
		{"999999", PollMaxTimeout},
	}
	for _, tc := range cases {
		if got := resolvePollTimeout(tc.raw); got != tc.want {
			t.Errorf("resolvePollTimeout(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}
