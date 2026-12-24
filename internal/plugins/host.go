package plugins

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// ProtocolVersion is the versioned plugin contract identifier.
	ProtocolVersion = "plugin/v1"
	// MaxQueueSize bounds PLUGIN_QUEUES startup message buffering per plugin.
	MaxQueueSize = 64
	// MaxUnregisteredEntries bounds placeholder queues created before plugins register.
	MaxUnregisteredEntries = 64
)

// InvokeContext carries strict authorization context on every plugin invocation.
type InvokeContext struct {
	Device   string `json:"device"`
	Page     string `json:"page"`
	WidgetID string `json:"widgetId"`
}

// Manifest describes a registered out-of-process /plugin/v1 plugin.
type Manifest struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Version            string   `json:"version"`
	MinProtocol        string   `json:"minProtocol"`
	Actions            []string `json:"actions"`
	Feedbacks          []string `json:"feedbacks"`
	Variables          []string `json:"variables"`
	Enabled            bool     `json:"enabled"`
	PublicKey          string   `json:"publicKey,omitempty"`
	KeyID              string   `json:"keyId,omitempty"`
	Signature          string   `json:"signature,omitempty"`
	VerificationStatus string   `json:"verificationStatus,omitempty"` // "verified" | "unverified"
	Verified           bool     `json:"verified"`
	TrustedMacrosExec  bool     `json:"trustedMacrosExec"`
	SignerKeyID        string   `json:"signerKeyId,omitempty"`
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
	done         chan struct{}
	handledCount int
}

// Host manages versioned /plugin/v1 local HTTP/WS plugins with per-plugin goroutines
// and bounded PLUGIN_QUEUES startup message buffering.
type Host struct {
	mu                      sync.RWMutex
	wg                      sync.WaitGroup
	closed                  bool
	safeMode                bool
	plugins                 map[string]*pluginEntry
	trustedKeys             *TrustedKeyStore
	requireSignedMacrosExec bool
	onEvent                 func(pluginID string, payload map[string]any)
	handler                 func(ctx context.Context, pluginID string, msg QueuedMessage) (any, error)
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

// SetTrustedKeys configures the TrustedKeyStore used to verify signed plugin manifests.
func (h *Host) SetTrustedKeys(store *TrustedKeyStore) {
	h.mu.Lock()
	h.trustedKeys = store
	h.mu.Unlock()
}

// TrustedKeys returns the configured TrustedKeyStore, if any.
func (h *Host) TrustedKeys() *TrustedKeyStore {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.trustedKeys
}

// SetRequireSignedMacrosExec controls whether Invoke blocks unverified plugins from executing macros:exec.
func (h *Host) SetRequireSignedMacrosExec(require bool) {
	h.mu.Lock()
	h.requireSignedMacrosExec = require
	h.mu.Unlock()
}

// RequireSignedMacrosExec reports whether Invoke enforces verified Ed25519 manifests.
func (h *Host) RequireSignedMacrosExec() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.requireSignedMacrosExec
}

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

// Register verifies (when signed) and registers a plugin manifest, starts its worker goroutine,
// and flushes PLUGIN_QUEUES in FIFO order.
func (h *Host) Register(ctx context.Context, m Manifest) error {
	_, err := h.registerManifest(ctx, m)
	return err
}

func (h *Host) registerManifest(ctx context.Context, m Manifest) (Manifest, error) {
	if h.safeMode {
		return Manifest{}, errors.New("safe mode enabled: plugin loading is bypassed")
	}
	m.ID = strings.TrimSpace(m.ID)
	if m.ID == "" {
		return Manifest{}, errors.New("plugin id is required")
	}
	if m.MinProtocol != "" && m.MinProtocol != ProtocolVersion {
		return Manifest{}, fmt.Errorf("unsupported plugin protocol %q (need %q)", m.MinProtocol, ProtocolVersion)
	}

	verifiedManifest, err := h.verifyManifest(m)
	if err != nil {
		return Manifest{}, err
	}
	verifiedManifest.Enabled = true
	stored := cloneManifest(verifiedManifest)

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return Manifest{}, errors.New("plugin host is closed")
	}
	entry, exists := h.plugins[stored.ID]
	if !exists {
		entry = &pluginEntry{}
		h.plugins[stored.ID] = entry
	}
	// Stop any prior worker and wait for exit outside h.mu to prevent goroutine leaks or deadlocks.
	for entry.cancel != nil {
		oldCancel := entry.cancel
		oldDone := entry.done
		entry.cancel = nil
		entry.done = nil
		oldCancel()
		h.mu.Unlock()
		if oldDone != nil {
			<-oldDone
		}
		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			return Manifest{}, errors.New("plugin host is closed")
		}
	}
	wasRegistered := entry.manifest.ID != ""
	if wasRegistered {
		stored.Enabled = entry.manifest.Enabled
	}
	entry.manifest = stored
	inbox := make(chan QueuedMessage, MaxQueueSize)
	entry.inbox = inbox
	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	entry.cancel = cancel
	entry.done = done

	// Drain buffered PLUGIN_QUEUES messages in FIFO order unless disabled or strict signed-only blocks unverified plugins.
	if stored.Enabled && (!h.requireSignedMacrosExec || stored.TrustedMacrosExec) {
		for _, msg := range entry.queue {
			select {
			case inbox <- msg:
			default:
			}
		}
		entry.queue = nil
	}
	h.wg.Add(1)
	h.mu.Unlock()

	go h.runWorker(workerCtx, stored.ID, entry, inbox, done)
	return cloneManifest(stored), nil
}

func (h *Host) verifyManifest(m Manifest) (Manifest, error) {
	sigRaw := strings.TrimSpace(m.Signature)
	pubRaw := strings.TrimSpace(m.PublicKey)
	keyIDRaw := strings.TrimSpace(m.KeyID)

	// Never trust caller-supplied verification result fields.
	m.VerificationStatus = ""
	m.Verified = false
	m.TrustedMacrosExec = false
	m.SignerKeyID = ""

	if sigRaw == "" && pubRaw == "" && keyIDRaw == "" {
		m.PublicKey = ""
		m.KeyID = ""
		m.Signature = ""
		m.SignerKeyID = ""
		m.VerificationStatus = VerificationStatusUnverified
		m.Verified = false
		m.TrustedMacrosExec = false
		return m, nil
	}

	if sigRaw == "" {
		return Manifest{}, errors.New("manifest signature is required when publicKey or keyId is provided")
	}
	if pubRaw == "" && keyIDRaw == "" {
		return Manifest{}, errors.New("manifest publicKey or keyId is required when signature is provided")
	}

	sig, err := ParseEd25519Signature(sigRaw)
	if err != nil {
		return Manifest{}, fmt.Errorf("malformed manifest signature: %w", err)
	}

	store := h.TrustedKeys()

	var pub ed25519.PublicKey
	var keyID string
	if pubRaw != "" {
		pub, err = ParseEd25519PublicKey(pubRaw)
		if err != nil {
			return Manifest{}, fmt.Errorf("malformed manifest publicKey: %w", err)
		}
		keyID = ComputeKeyID(pub)
		if keyIDRaw != "" && !strings.EqualFold(keyID, keyIDRaw) {
			return Manifest{}, errors.New("plugin keyId does not match publicKey")
		}
	} else {
		if store == nil {
			return Manifest{}, errors.New("unknown or untrusted plugin keyId")
		}
		tk, ok := store.LookupByID(keyIDRaw)
		if !ok {
			return Manifest{}, errors.New("unknown or untrusted plugin keyId")
		}
		pub, err = ParseEd25519PublicKey(tk.PublicKey)
		if err != nil {
			return Manifest{}, fmt.Errorf("invalid stored plugin key: %w", err)
		}
		keyID = tk.KeyID
	}

	canonical, err := CanonicalManifestBytes(m)
	if err != nil {
		return Manifest{}, err
	}
	if !ed25519.Verify(pub, canonical, sig) {
		return Manifest{}, errors.New("invalid manifest signature")
	}
	if store == nil {
		return Manifest{}, errors.New("untrusted plugin signing key")
	}
	if _, trusted := store.LookupByPublicKey(pub); !trusted {
		return Manifest{}, errors.New("untrusted plugin signing key")
	}

	m.PublicKey = base64.StdEncoding.EncodeToString(pub)
	m.KeyID = keyID
	m.Signature = base64.StdEncoding.EncodeToString(sig)
	m.VerificationStatus = VerificationStatusVerified
	m.Verified = true
	m.TrustedMacrosExec = true
	m.SignerKeyID = keyID
	return m, nil
}

func (h *Host) runWorker(ctx context.Context, pluginID string, entry *pluginEntry, inbox <-chan QueuedMessage, done chan struct{}) {
	defer h.wg.Done()
	defer close(done)
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-inbox:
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
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return nil, errors.New("plugin id is required")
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
	if h.closed {
		h.mu.Unlock()
		return nil, errors.New("plugin host is closed")
	}
	entry, ok := h.plugins[pluginID]
	if !ok {
		unregCount := 0
		for _, e := range h.plugins {
			if e.manifest.ID == "" {
				unregCount++
			}
		}
		if unregCount >= MaxUnregisteredEntries {
			h.mu.Unlock()
			return nil, errors.New("too many unregistered plugin queues")
		}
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
	if h.requireSignedMacrosExec && !entry.manifest.TrustedMacrosExec {
		h.mu.Unlock()
		return nil, fmt.Errorf("plugin %q requires verified Ed25519 manifest for macros:exec", pluginID)
	}
	if !containsString(entry.manifest.Actions, action) {
		h.mu.Unlock()
		return nil, fmt.Errorf("action %q not declared by plugin %q", action, pluginID)
	}
	inbox := entry.inbox
	h.mu.Unlock()
	if inbox == nil {
		return nil, fmt.Errorf("plugin %q worker unavailable", pluginID)
	}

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
			out = append(out, cloneManifest(e.manifest))
		}
	}
	return out
}

// SetEnabled enables or disables a registered plugin.
func (h *Host) SetEnabled(id string, enabled bool) error {
	id = strings.TrimSpace(id)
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

// Close cancels all per-plugin worker goroutines and waits for them to exit.
func (h *Host) Close() {
	h.mu.Lock()
	h.closed = true
	for _, e := range h.plugins {
		if e.cancel != nil {
			e.cancel()
			e.cancel = nil
			e.done = nil
		}
	}
	h.mu.Unlock()
	h.wg.Wait()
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
		registered, err := h.registerManifest(context.Background(), m)
		if err != nil {
			writePluginJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
			return
		}
		writePluginJSON(w, http.StatusOK, map[string]any{
			"status":             "registered",
			"protocol":           ProtocolVersion,
			"pluginId":           registered.ID,
			"verificationStatus": registered.VerificationStatus,
			"verified":           registered.Verified,
			"trustedMacrosExec":  registered.TrustedMacrosExec,
			"signerKeyId":        registered.SignerKeyID,
		})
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
		pluginID := strings.TrimSpace(body.PluginID)
		if pluginID == "" {
			writePluginJSON(w, http.StatusBadRequest, map[string]any{"error": "pluginId is required"})
			return
		}
		h.mu.RLock()
		entry, ok := h.plugins[pluginID]
		if !ok || entry.manifest.ID == "" {
			h.mu.RUnlock()
			writePluginJSON(w, http.StatusNotFound, map[string]any{"error": "plugin not registered"})
			return
		}
		if !entry.manifest.Enabled {
			h.mu.RUnlock()
			writePluginJSON(w, http.StatusForbidden, map[string]any{"error": "plugin is disabled"})
			return
		}
		fn := h.onEvent
		h.mu.RUnlock()
		if fn != nil {
			fn(pluginID, body.Payload)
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

func cloneManifest(m Manifest) Manifest {
	if m.Actions != nil {
		actions := make([]string, len(m.Actions))
		copy(actions, m.Actions)
		m.Actions = actions
	}
	if m.Feedbacks != nil {
		feedbacks := make([]string, len(m.Feedbacks))
		copy(feedbacks, m.Feedbacks)
		m.Feedbacks = feedbacks
	}
	if m.Variables != nil {
		variables := make([]string, len(m.Variables))
		copy(variables, m.Variables)
		m.Variables = variables
	}
	return m
}
