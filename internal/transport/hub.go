// Package transport provides the unified client session hub and the
// transports that stream store deltas to paired clients.
package transport

import (
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/store"
)

// SessionKind identifies the transport a client session is attached to.
type SessionKind string

const (
	// KindWS marks a session attached to the WebSocket transport.
	KindWS SessionKind = "ws"
	// KindSSE marks a session attached to the server-sent events transport.
	KindSSE SessionKind = "sse"
	// KindPoll marks a session attached to a long-polling client.
	KindPoll SessionKind = "poll"
)

// Envelope types pushed onto the session stream.
const (
	// TypeStateDelta announces a deck change (store.DeltaDeck).
	TypeStateDelta = "state_delta"
	// TypeDevicesDelta announces a device map change (store.DeltaDevices).
	TypeDevicesDelta = "devices_delta"
	// TypeConfigDelta announces a configuration change (store.DeltaConfig).
	TypeConfigDelta = "config_delta"
)

// SendBufferSize is the capacity of each session's outbound envelope buffer.
// A session that lets this fill up is evicted as a slow consumer.
const SendBufferSize = 256

// Envelope is the wire frame pushed to every live session.
type Envelope struct {
	Seq       uint64          `json:"seq"`
	Timestamp int64           `json:"timestamp"` // unix milliseconds
	Type      string          `json:"type"`
	Data      json.RawMessage `json:"data,omitempty"`
}

// ClientSession is one live subscriber to the hub's delta stream.
type ClientSession struct {
	id     uint64
	kind   SessionKind
	key    string
	device domain.Device
	scopes []domain.Scope

	send   chan Envelope // buffered SendBufferSize; never closed
	done   chan struct{} // closed exactly once on unregister
	once   sync.Once     // guards done
	seq    atomic.Uint64 // per-session sequence numbers
	logger *slog.Logger  // set by the hub; used for eviction notices
}

// ID returns the hub-assigned session identifier, starting at 1.
func (cs *ClientSession) ID() uint64 { return cs.id }

// Kind returns the transport this session is attached to.
func (cs *ClientSession) Kind() SessionKind { return cs.kind }

// Device returns the session's device identity.
func (cs *ClientSession) Device() domain.Device { return cs.device }

// Scopes returns the session's capability scopes.
func (cs *ClientSession) Scopes() []domain.Scope { return cs.scopes }

// NextSeq returns the next strictly monotonic sequence number. The first
// number is 1 and numbers are unique per session even under concurrency.
func (cs *ClientSession) NextSeq() uint64 { return cs.seq.Add(1) }

// Events returns the outbound envelope channel. It is never closed; consumers
// must stop draining once Done is closed.
func (cs *ClientSession) Events() <-chan Envelope { return cs.send }

// Done is closed exactly once when the session leaves the hub.
func (cs *ClientSession) Done() <-chan struct{} { return cs.done }

// Enqueue attempts to buffer an envelope without ever blocking the caller.
// It reports false when the session is done or the buffer is full.
func (cs *ClientSession) Enqueue(e Envelope) bool {
	select {
	case <-cs.done:
		return false
	default:
	}
	select {
	case cs.send <- e:
		return true
	default:
		return false
	}
}

// Hub tracks every live client session and fans store deltas out to them.
// One hub instance serves the WebSocket, SSE and polling transports.
type Hub struct {
	store  *store.Store
	logger *slog.Logger

	mu       sync.Mutex
	nextID   uint64
	sessions map[uint64]*ClientSession
	polls    map[string]*ClientSession

	unsubOnce sync.Once
	unsub     func()
}

// NewHub creates a hub bound to the given store and immediately subscribes to
// its delta stream. A nil logger falls back to slog.Default.
func NewHub(st *store.Store, logger *slog.Logger) *Hub {
	if logger == nil {
		logger = slog.Default()
	}
	h := &Hub{
		store:    st,
		logger:   logger,
		sessions: make(map[uint64]*ClientSession),
		polls:    make(map[string]*ClientSession),
	}
	h.unsub = st.Subscribe(h.onDelta)
	return h
}

// PublishStateDelta broadcasts a PROTOCOL.md §4.1 state_delta payload to all
// live sessions across WebSocket, SSE, and long-polling transports.
func (h *Hub) PublishStateDelta(pageID string, deltas any) error {
	data, err := json.Marshal(struct {
		PageID string `json:"page_id,omitempty"`
		Deltas any    `json:"deltas,omitempty"`
	}{
		PageID: pageID,
		Deltas: deltas,
	})
	if err != nil {
		return err
	}
	timestamp := time.Now().UnixMilli()

	h.mu.Lock()
	sessions := make([]*ClientSession, 0, len(h.sessions))
	for _, cs := range h.sessions {
		sessions = append(sessions, cs)
	}
	h.mu.Unlock()

	for _, cs := range sessions {
		env := Envelope{
			Seq:       cs.NextSeq(),
			Timestamp: timestamp,
			Type:      TypeStateDelta,
			Data:      data,
		}
		if !cs.Enqueue(env) {
			cs.logger.Debug("transport: slow consumer evicted",
				slog.String("session_kind", string(cs.Kind())),
				slog.Uint64("session_id", cs.ID()))
			h.Unregister(cs)
		}
	}
	return nil
}

// deltaType maps a store delta kind to its envelope type.
func deltaType(kind store.DeltaKind) (string, bool) {
	switch kind {
	case store.DeltaDeck, store.DeltaFeedback:
		return TypeStateDelta, true
	case store.DeltaDevices:
		return TypeDevicesDelta, true
	case store.DeltaConfig:
		return TypeConfigDelta, true
	default:
		return "", false
	}
}

// onDelta fans a store delta out to every live session. It runs synchronously
// on the store's mutation goroutine, so it must only enqueue and evict —
// never call back into the store.
func (h *Hub) onDelta(d store.Delta) {
	envType, ok := deltaType(d.Kind)
	if !ok {
		return
	}
	timestamp := time.Now().UnixMilli()
	var data []byte
	var err error
	if d.Kind == store.DeltaFeedback {
		data, err = json.Marshal(struct {
			Kind    string           `json:"kind"`
			PageID  string           `json:"page_id,omitempty"`
			Deltas  []map[string]any `json:"deltas,omitempty"`
			Payload map[string]any   `json:"payload,omitempty"`
		}{
			Kind:    string(d.Kind),
			PageID:  d.PageID,
			Deltas:  []map[string]any{d.Payload},
			Payload: d.Payload,
		})
	} else {
		data, err = json.Marshal(struct {
			Kind     string `json:"kind"`
			DeviceID string `json:"device_id,omitempty"`
		}{
			Kind:     string(d.Kind),
			DeviceID: d.DeviceID,
		})
	}
	if err != nil {
		data = nil
	}

	h.mu.Lock()
	sessions := make([]*ClientSession, 0, len(h.sessions))
	for _, cs := range h.sessions {
		sessions = append(sessions, cs)
	}
	h.mu.Unlock()

	for _, cs := range sessions {
		env := Envelope{
			Seq:       cs.NextSeq(),
			Timestamp: timestamp,
			Type:      envType,
			Data:      data,
		}
		if !cs.Enqueue(env) {
			cs.logger.Debug("transport: slow consumer evicted",
				slog.String("session_kind", string(cs.Kind())),
				slog.Uint64("session_id", cs.ID()))
			h.Unregister(cs)
		}
	}
}

// Register adds a new client session to the hub. WebSocket and SSE sessions
// are always distinct; a poll session keyed by key reuses the live session
// registered under the same key.
func (h *Hub) Register(kind SessionKind, key string, dev domain.Device, scopes []domain.Scope) *ClientSession {
	h.mu.Lock()
	defer h.mu.Unlock()

	if kind == KindPoll {
		if existing, ok := h.polls[key]; ok {
			select {
			case <-existing.done:
				// A dead session lingering between eviction and map cleanup;
				// drop it and register fresh.
				delete(h.sessions, existing.id)
				delete(h.polls, key)
			default:
				return existing
			}
		}
	}

	h.nextID++
	cs := &ClientSession{
		id:     h.nextID,
		kind:   kind,
		key:    key,
		device: dev,
		scopes: scopes,
		send:   make(chan Envelope, SendBufferSize),
		done:   make(chan struct{}),
		logger: h.logger,
	}
	h.sessions[cs.id] = cs
	if kind == KindPoll {
		h.polls[key] = cs
	}
	return cs
}

// Unregister removes a session from the hub, closing its done channel exactly
// once. It is safe from any goroutine, idempotent, and nil-safe.
func (h *Hub) Unregister(cs *ClientSession) {
	if cs == nil {
		return
	}
	cs.once.Do(func() { close(cs.done) })

	h.mu.Lock()
	defer h.mu.Unlock()

	if cur, ok := h.sessions[cs.id]; ok && cur == cs {
		delete(h.sessions, cs.id)
	}
	if cs.kind == KindPoll {
		if cur, ok := h.polls[cs.key]; ok && cur == cs {
			delete(h.polls, cs.key)
		}
	}
}

// Count returns the number of live sessions across all transports.
func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.sessions)
}

// Close unsubscribes the hub from the store and evicts every live session.
// It is idempotent.
func (h *Hub) Close() {
	h.unsubOnce.Do(func() {
		if h.unsub != nil {
			h.unsub()
		}
	})

	h.mu.Lock()
	sessions := make([]*ClientSession, 0, len(h.sessions))
	for _, cs := range h.sessions {
		sessions = append(sessions, cs)
	}
	h.sessions = make(map[uint64]*ClientSession)
	h.polls = make(map[string]*ClientSession)
	h.mu.Unlock()

	for _, cs := range sessions {
		h.Unregister(cs)
	}
}

// Device returns the pinned device with the given id.
func (h *Hub) Device(id string) (domain.Device, bool) {
	return h.store.Device(id)
}
