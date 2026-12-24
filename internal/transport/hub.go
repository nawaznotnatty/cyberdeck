package transport

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

// Envelope is the canonical wire message across WebSocket, SSE, and XHR polling.
type Envelope struct {
	Type    string `json:"type"`
	ID      string `json:"id,omitempty"`
	TS      int64  `json:"ts"`
	Seq     uint64 `json:"seq,omitempty"`
	Payload any    `json:"payload,omitempty"`
}

// ClientSession represents a single connected remote device stream (WS or SSE).
type ClientSession struct {
	ID        string
	DeviceID  string
	Scopes    []domain.Scope
	Transport string // ws | sse
	send      chan Envelope
	dropped   uint64
	cancel    context.CancelFunc
}

func (c *ClientSession) hasScope(s domain.Scope) bool {
	if s == "" {
		return true
	}
	return slices.Contains(c.Scopes, s)
}

type historyEntry struct {
	env           Envelope
	requiredScope domain.Scope
}

type ptySessionEntry struct {
	deviceID string
	cancel   context.CancelFunc
}

// Hub multiplexes events to WebSocket, SSE, and XHR polling clients with bounded history.
type Hub struct {
	mu           sync.RWMutex
	seq          uint64
	history      []historyEntry
	historyCap   int
	clients      map[string]*ClientSession
	ptySessions  map[string]*ptySessionEntry
	notifyCh     chan struct{}
	sessionCount atomic.Int64
	onConnect    func(deviceID string)
	onDisconnect func(deviceID string)
}

// NewHub creates a new transport hub with bounded XHR polling history.
func NewHub(historyCap int) *Hub {
	if historyCap <= 0 {
		historyCap = 256
	}
	return &Hub{
		historyCap:  historyCap,
		history:     make([]historyEntry, 0, historyCap),
		clients:     make(map[string]*ClientSession),
		ptySessions: make(map[string]*ptySessionEntry),
		notifyCh:    make(chan struct{}),
	}
}

// SetLifecycleHooks registers callbacks fired on remote client connect/disconnect.
func (h *Hub) SetLifecycleHooks(onConnect, onDisconnect func(deviceID string)) {
	h.mu.Lock()
	h.onConnect = onConnect
	h.onDisconnect = onDisconnect
	h.mu.Unlock()
}

// Register adds a client session and returns it with a buffered outbound channel.
// Returns nil if id collides with an already registered session.
func (h *Hub) Register(id, deviceID, transport string, scopes []domain.Scope, cancel context.CancelFunc) *ClientSession {
	sess := &ClientSession{
		ID:        id,
		DeviceID:  deviceID,
		Scopes:    append([]domain.Scope(nil), scopes...),
		Transport: transport,
		send:      make(chan Envelope, 64),
		cancel:    cancel,
	}
	h.mu.Lock()
	if _, exists := h.clients[id]; exists {
		h.mu.Unlock()
		return nil
	}
	h.clients[id] = sess
	h.sessionCount.Add(1)
	cb := h.onConnect
	h.mu.Unlock()
	if cb != nil {
		cb(deviceID)
	}
	return sess
}

// RegisterPTY tracks an active PTY session so device revocation or terminal:pty removal cancels it immediately.
func (h *Hub) RegisterPTY(id, deviceID string, cancel context.CancelFunc) bool {
	if id == "" || deviceID == "" {
		return false
	}
	h.mu.Lock()
	if h.ptySessions == nil {
		h.ptySessions = make(map[string]*ptySessionEntry)
	}
	if _, exists := h.ptySessions[id]; exists {
		h.mu.Unlock()
		return false
	}
	h.ptySessions[id] = &ptySessionEntry{deviceID: deviceID, cancel: cancel}
	h.mu.Unlock()
	return true
}

// UnregisterPTY removes a tracked PTY session.
func (h *Hub) UnregisterPTY(id string) {
	h.mu.Lock()
	delete(h.ptySessions, id)
	h.mu.Unlock()
}

// ConnectedDeviceIDs returns unique device IDs across active WS, SSE, and PTY sessions.
func (h *Hub) ConnectedDeviceIDs() []string {
	h.mu.RLock()
	seen := make(map[string]struct{}, len(h.clients)+len(h.ptySessions))
	for _, s := range h.clients {
		seen[s.DeviceID] = struct{}{}
	}
	for _, p := range h.ptySessions {
		seen[p.deviceID] = struct{}{}
	}
	h.mu.RUnlock()
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	return out
}

// Unregister removes a client session and closes its outbound channel.
func (h *Hub) Unregister(id string) {
	h.mu.Lock()
	sess, ok := h.clients[id]
	if ok {
		delete(h.clients, id)
		h.sessionCount.Add(-1)
		close(sess.send)
	}
	cb := h.onDisconnect
	h.mu.Unlock()
	if ok && cb != nil {
		cb(sess.DeviceID)
	}
}

// DisconnectDevice forcefully terminates all active streaming and PTY sessions belonging to deviceID (e.g., on revoke).
func (h *Hub) DisconnectDevice(deviceID string) {
	h.mu.RLock()
	var cancels []context.CancelFunc
	for _, s := range h.clients {
		if s.DeviceID == deviceID && s.cancel != nil {
			cancels = append(cancels, s.cancel)
		}
	}
	for _, p := range h.ptySessions {
		if p.deviceID == deviceID && p.cancel != nil {
			cancels = append(cancels, p.cancel)
		}
	}
	h.mu.RUnlock()
	for _, c := range cancels {
		c()
	}
}

// UpdateDeviceScopes updates cached scopes for active sessions belonging to deviceID,
// disconnects streaming sessions that lose hud:view or telemetry:read,
// and terminates active PTY sessions immediately if terminal:pty is removed.
func (h *Hub) UpdateDeviceScopes(deviceID string, scopes []domain.Scope) {
	var cancels []context.CancelFunc
	hasPTY := slices.Contains(scopes, domain.ScopeTerminalPTY)
	hasHUD := slices.Contains(scopes, domain.ScopeHUDView)
	hasTel := slices.Contains(scopes, domain.ScopeTelemetryRead)
	h.mu.Lock()
	for _, s := range h.clients {
		if s.DeviceID == deviceID {
			hadHUD := slices.Contains(s.Scopes, domain.ScopeHUDView)
			hadTel := slices.Contains(s.Scopes, domain.ScopeTelemetryRead)
			s.Scopes = append([]domain.Scope(nil), scopes...)
			if (hadHUD && !hasHUD) || (hadTel && !hasTel) {
				if s.cancel != nil {
					cancels = append(cancels, s.cancel)
				}
			}
		}
	}
	if !hasPTY {
		for _, p := range h.ptySessions {
			if p.deviceID == deviceID && p.cancel != nil {
				cancels = append(cancels, p.cancel)
			}
		}
	}
	h.mu.Unlock()
	for _, c := range cancels {
		c()
	}
}

// ActiveSessions returns snapshot metadata about connected sessions.
func (h *Hub) ActiveSessions() []map[string]any {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]map[string]any, 0, len(h.clients))
	for _, s := range h.clients {
		out = append(out, map[string]any{
			"id":        s.ID,
			"deviceId":  s.DeviceID,
			"transport": s.Transport,
			"scopes":    append([]domain.Scope(nil), s.Scopes...),
		})
	}
	return out
}

// Count returns the number of active streaming sessions.
func (h *Hub) Count() int64 {
	return h.sessionCount.Load()
}

// Publish records env into history and fans it out non-blockingly to authorized clients.
func (h *Hub) Publish(env Envelope, requiredScope domain.Scope) Envelope {
	if env.TS == 0 {
		env.TS = time.Now().UnixMilli()
	}
	h.mu.Lock()
	h.seq++
	env.Seq = h.seq
	item := historyEntry{env: env, requiredScope: requiredScope}
	if len(h.history) >= h.historyCap {
		copy(h.history, h.history[1:])
		h.history[len(h.history)-1] = item
	} else {
		h.history = append(h.history, item)
	}
	for _, s := range h.clients {
		if !s.hasScope(requiredScope) {
			continue
		}
		if s.dropped > 0 && cap(s.send)-len(s.send) >= 2 {
			resync := Envelope{
				Type: "state.resync",
				TS:   env.TS,
				Seq:  h.seq,
				Payload: map[string]any{
					"dropped":   s.dropped,
					"latestSeq": h.seq,
				},
			}
			select {
			case s.send <- resync:
				s.dropped = 0
			default:
			}
		}
		select {
		case s.send <- env:
		default:
			// Track drop so the client receives a state.resync signal when space opens.
			s.dropped++
		}
	}
	close(h.notifyCh)
	h.notifyCh = make(chan struct{})
	h.mu.Unlock()
	return env
}

// PollSince returns events with Seq > since, waiting up to timeout if none are immediately available.
func (h *Hub) PollSince(ctx context.Context, since uint64, scopes []domain.Scope, timeout time.Duration) (uint64, []Envelope) {
	if timeout < 0 {
		timeout = 0
	}
	if timeout > 25*time.Second {
		timeout = 25 * time.Second
	}
	filter := func() (uint64, []Envelope, chan struct{}) {
		h.mu.RLock()
		defer h.mu.RUnlock()
		var out []Envelope
		for _, item := range h.history {
			if item.env.Seq > since {
				if item.requiredScope != "" && !slices.Contains(scopes, item.requiredScope) {
					continue
				}
				out = append(out, item.env)
			}
		}
		return h.seq, out, h.notifyCh
	}
	seq, events, ch := filter()
	if len(events) > 0 || timeout == 0 {
		return seq, events
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return seq, nil
	case <-timer.C:
		seq, events, _ = filter()
		return seq, events
	case <-ch:
		seq, events, _ = filter()
		return seq, events
	}
}

// MarshalEnvelope serializes env to JSON, falling back to an error envelope on marshal failure.
func MarshalEnvelope(env Envelope) []byte {
	b, err := json.Marshal(env)
	if err != nil {
		slog.Default().Error("marshal envelope failed", "type", env.Type, "error", err)
		return []byte(`{"type":"error","ts":0,"payload":{"error":"marshal failed"}}`)
	}
	return b
}
