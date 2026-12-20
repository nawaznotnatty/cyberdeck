package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	// ProtocolVersion is the versioned plugin contract identifier.
	ProtocolVersion = "plugin/v1"
	// MaxQueueSize bounds PLUGIN_QUEUES startup message buffering per plugin.
	MaxQueueSize = 64
)

// InvokeContext carries strict authorization context on every plugin invocation.
type InvokeContext struct {
	Device   string `json:"device"`
	Page     string `json:"page"`
	WidgetID string `json:"widgetId"`
}

// Manifest describes a registered out-of-process /plugin/v1 plugin.
type Manifest struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	MinProtocol string   `json:"minProtocol"`
	Actions     []string `json:"actions"`
	Feedbacks   []string `json:"feedbacks"`
	Variables   []string `json:"variables"`
	Enabled     bool     `json:"enabled"`
}

// QueuedMessage is buffered in PLUGIN_QUEUES until a plugin finishes registering.
type QueuedMessage struct {
	Context  InvokeContext  `json:"context"`
	Action   string         `json:"action"`
	Params   map[string]any `json:"params,omitempty"`
	QueuedAt time.Time      `json:"queuedAt"`
}

type pluginEntry struct {
	manifest     Manifest
	queue        []QueuedMessage
	inbox        chan QueuedMessage
	cancel       context.CancelFunc
	handledCount int
}

// Host manages versioned /plugin/v1 local HTTP/WS plugins with per-plugin goroutines
// and bounded PLUGIN_QUEUES startup message buffering.
type Host struct {
	mu       sync.RWMutex
	safeMode bool
	plugins  map[string]*pluginEntry
	onEvent  func(pluginID string, payload map[string]any)
	handler  func(ctx context.Context, pluginID string, msg QueuedMessage) (any, error)
}

// NewHost builds a plugin host. When safeMode is true, all plugin loading and invocation are bypassed.
func NewHost(safeMode bool) *Host {
	return &Host{
		safeMode: safeMode,
		plugins:  make(map[string]*pluginEntry),
	}
}

// SafeMode reports whether --safe bypassed plugins.
func (h *Host) SafeMode() bool { return h.safeMode }

// SetEventHook receives plugin-emitted variable/feedback events.
func (h *Host) SetEventHook(fn func(pluginID string, payload map[string]any)) {
	h.mu.Lock()
	h.onEvent = fn
	h.mu.Unlock()
}

// SetDispatchHandler lets tests or external transports process dispatched plugin messages.
func (h *Host) SetDispatchHandler(fn func(ctx context.Context, pluginID string, msg QueuedMessage) (any, error)) {
	h.mu.Lock()
	h.handler = fn
	h.mu.Unlock()
}

// Register registers a plugin manifest, starts its worker goroutine, and flushes PLUGIN_QUEUES in FIFO order.
func (h *Host) Register(ctx context.Context, m Manifest) error {
	if h.safeMode {
		return errors.New("safe mode enabled: plugin loading is bypassed")
	}
	if m.ID == "" {
		return errors.New("plugin id is required")
	}
	if m.MinProtocol != "" && m.MinProtocol != ProtocolVersion {
		return fmt.Errorf("unsupported plugin protocol %q (need %q)", m.MinProtocol, ProtocolVersion)
	}
	m.Enabled = true

	h.mu.Lock()
	entry, exists := h.plugins[m.ID]
	if !exists {
		entry = &pluginEntry{}
		h.plugins[m.ID] = entry
	}
	if entry.cancel != nil {
		entry.cancel()
	}
	entry.manifest = m
	entry.inbox = make(chan QueuedMessage, MaxQueueSize)
	workerCtx, cancel := context.WithCancel(ctx)
	entry.cancel = cancel

	// Drain any startup-buffered PLUGIN_QUEUES messages in order.
	queued := append([]QueuedMessage(nil), entry.queue...)
	entry.queue = nil
	h.mu.Unlock()

	go h.runWorker(workerCtx, m.ID, entry)
	for _, msg := range queued {
		select {
		case entry.inbox <- msg:
		default:
		}
	}
	return nil
}

func (h *Host) runWorker(ctx context.Context, pluginID string, entry *pluginEntry) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-entry.inbox:
			h.mu.Lock()
			entry.handledCount++
			fn := h.handler
			h.mu.Unlock()
			if fn != nil {
				_, _ = fn(ctx, pluginID, msg)
			}
		}
	}
}

// Invoke validates Context authorization and sends (or buffers in PLUGIN_QUEUES) a plugin invocation.
func (h *Host) Invoke(ctx context.Context, pluginID, action string, invCtx InvokeContext, params map[string]any) (any, error) {
	if h.safeMode {
		return nil, errors.New("safe mode enabled: plugins disabled")
	}
	if invCtx.Device == "" || invCtx.Page == "" || invCtx.WidgetID == "" {
		return nil, errors.New("plugin invocation requires Context { device, page, widgetId }")
	}
	msg := QueuedMessage{
		Context:  invCtx,
		Action:   action,
		Params:   params,
		QueuedAt: time.Now().UTC(),
	}

	h.mu.Lock()
	entry, ok := h.plugins[pluginID]
	if !ok {
		entry = &pluginEntry{}
		h.plugins[pluginID] = entry
	}
	// If plugin is not yet registered, buffer inside bounded PLUGIN_QUEUES.
	if entry.manifest.ID == "" {
		if len(entry.queue) >= MaxQueueSize {
			h.mu.Unlock()
			return nil, fmt.Errorf("PLUGIN_QUEUES full for %q", pluginID)
		}
		entry.queue = append(entry.queue, msg)
		qLen := len(entry.queue)
		h.mu.Unlock()
		return map[string]any{"status": "queued", "queueDepth": qLen}, nil
	}
	if !entry.manifest.Enabled {
		h.mu.Unlock()
		return nil, fmt.Errorf("plugin %q is disabled", pluginID)
	}
	if len(entry.manifest.Actions) > 0 && !containsString(entry.manifest.Actions, action) {
		h.mu.Unlock()
		return nil, fmt.Errorf("action %q not declared by plugin %q", action, pluginID)
	}
	inbox := entry.inbox
	h.mu.Unlock()

	select {
	case inbox <- msg:
		return map[string]any{"status": "dispatched", "pluginId": pluginID, "action": action, "context": invCtx}, nil
	default:
		return nil, fmt.Errorf("plugin %q inbox full", pluginID)
	}
}

// List returns manifests of registered plugins (empty slice in safe mode).
func (h *Host) List() []Manifest {
	if h.safeMode {
		return []Manifest{}
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]Manifest, 0, len(h.plugins))
	for _, e := range h.plugins {
		if e.manifest.ID != "" {
			out = append(out, e.manifest)
		}
	}
	return out
}

// SetEnabled enables or disables a registered plugin.
func (h *Host) SetEnabled(id string, enabled bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	e, ok := h.plugins[id]
	if !ok || e.manifest.ID == "" {
		return fmt.Errorf("plugin %q not found", id)
	}
	e.manifest.Enabled = enabled
	return nil
}

// QueuedCount returns buffered startup messages awaiting registration for id.
func (h *Host) QueuedCount(id string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if e, ok := h.plugins[id]; ok {
		return len(e.queue)
	}
	return 0
}

// HandledCount returns messages processed by id's worker goroutine.
func (h *Host) HandledCount(id string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if e, ok := h.plugins[id]; ok {
		return e.handledCount
	}
	return 0
}

// Close cancels all per-plugin worker goroutines cleanly.
func (h *Host) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.plugins {
		if e.cancel != nil {
			e.cancel()
		}
	}
}

// Handler returns the HTTP mux mounted on the Loopback Admin Listener under /plugin/v1/.
func (h *Host) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /plugin/v1/register", func(w http.ResponseWriter, r *http.Request) {
		var m Manifest
		if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&m); err != nil {
			writePluginJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid manifest"})
			return
		}
		if err := h.Register(context.Background(), m); err != nil {
			writePluginJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
			return
		}
		writePluginJSON(w, http.StatusOK, map[string]any{"status": "registered", "protocol": ProtocolVersion, "pluginId": m.ID})
	})
	mux.HandleFunc("POST /plugin/v1/events", func(w http.ResponseWriter, r *http.Request) {
		if h.safeMode {
			writePluginJSON(w, http.StatusForbidden, map[string]any{"error": "safe mode enabled"})
			return
		}
		var body struct {
			PluginID string         `json:"pluginId"`
			Payload  map[string]any `json:"payload"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&body); err != nil {
			writePluginJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid event"})
			return
		}
		h.mu.RLock()
		fn := h.onEvent
		h.mu.RUnlock()
		if fn != nil {
			fn(body.PluginID, body.Payload)
		}
		writePluginJSON(w, http.StatusOK, map[string]any{"accepted": true})
	})
	return mux
}

func writePluginJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}
