package transport

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/security"
)

// Long-poll transport timing and batch knobs.
const (
	// PollDefaultTimeout is the wait applied when timeout_ms is missing,
	// unparsable, or non-positive.
	PollDefaultTimeout = 25 * time.Second
	// PollMaxTimeout caps the client-requested wait.
	PollMaxTimeout = 30 * time.Second
	// PollMaxBatch caps how many envelopes a single poll response carries.
	PollMaxBatch = 64
)

// resolvePollTimeout maps the raw timeout_ms query value onto the effective
// wait: missing, unparsable, and non-positive values fall back to
// PollDefaultTimeout, and values above PollMaxTimeout are capped.
func resolvePollTimeout(raw string) time.Duration {
	ms, err := strconv.Atoi(raw)
	if err != nil || ms <= 0 {
		return PollDefaultTimeout
	}
	timeout := time.Duration(ms) * time.Millisecond
	if timeout > PollMaxTimeout {
		return PollMaxTimeout
	}
	return timeout
}

// PollHandler serves the HTTP long-poll transport at GET /api/v1/poll. Each
// request blocks until an envelope is available or the timeout elapses, then
// returns a batch of up to PollMaxBatch envelopes.
type PollHandler struct {
	Hub      *Hub
	Sessions *security.SessionManager
	Logger   *slog.Logger
}

// pollResponse is the wire shape of a long-poll reply. Events is always
// initialized so an empty batch serializes as [] rather than null.
type pollResponse struct {
	Events []Envelope `json:"events"`
}

// ServeHTTP handles one long-poll request. Sessions are keyed per device and
// deliberately NOT unregistered when the handler returns: the per-device poll
// session stays alive between successive polls so sequence numbers remain
// continuous across responses. It is unregistered only on eviction (slow
// consumer), Hub.Close, or when the hub replaces a dead session.
func (h *PollHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	logger := h.Logger
	if logger == nil {
		logger = slog.Default()
	}

	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}

	// No Origin check here: this is a plain non-streaming JSON endpoint and
	// this package never emits CORS headers, so browsers block cross-origin
	// reads of the response anyway (no read is possible without an
	// Access-Control-Allow-Origin grant).
	token := h.Sessions.TokenFromRequest(r)
	if token == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	sess, err := h.Sessions.Validate(token)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	timeout := resolvePollTimeout(r.URL.Query().Get("timeout_ms"))

	dev, ok := h.Hub.Device(sess.DeviceID)
	if !ok {
		dev = domain.Device{DeviceID: sess.DeviceID}
	}
	// The hub reuses the live per-device session so seq is continuous across
	// successive long-polls.
	key := "poll/" + sess.DeviceID
	cs := h.Hub.Register(KindPoll, key, dev, sess.Scopes)
	// NOTE: no deferred Unregister here — the session must outlive this
	// handler; see the comment on the method.

	// Concurrent duplicate polls from one device share this session and split
	// the stream between them; a single active long-poll per device is the
	// supported client pattern.
	events := make([]Envelope, 0, PollMaxBatch)

	// Pre-drain: take whatever is already buffered without blocking.
drain:
	for len(events) < PollMaxBatch {
		select {
		case env := <-cs.Events():
			events = append(events, env)
		default:
			break drain
		}
	}

	if len(events) == 0 {
		// Nothing buffered: block for the first envelope or the timeout.
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case env := <-cs.Events():
			events = append(events, env)
		case <-timer.C:
		case <-cs.Done():
		case <-r.Context().Done():
			// Client gave up mid-poll; respond nothing, the connection is
			// already gone.
			logger.Debug("transport: poll client disconnected mid-wait",
				slog.Uint64("session_id", cs.ID()))
			return
		}
		// Post-first non-blocking drain up to the batch cap.
	drainMore:
		for len(events) < PollMaxBatch {
			select {
			case env := <-cs.Events():
				events = append(events, env)
			default:
				break drainMore
			}
		}
	}

	writeJSON(w, http.StatusOK, pollResponse{Events: events})
}
