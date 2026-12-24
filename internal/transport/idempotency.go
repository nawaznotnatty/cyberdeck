package transport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

const (
	// IdempotencyKeyHeader is optionally supplied by clients on supported state-changing POST endpoints.
	IdempotencyKeyHeader = "Idempotency-Key"
	maxIdempotencyKeyLen = 128
	maxIdempotencyItems  = 512
	idempotencyTTL       = 24 * time.Hour
)

type idemState int

const (
	idemNew idemState = iota
	idemInFlight
	idemCompleted
	idemConflictPayload
)

type idemEntry struct {
	reqHash   string
	inFlight  bool
	status    int
	body      []byte
	createdAt time.Time
}

type idempotencyStore struct {
	mu      sync.Mutex
	entries map[string]*idemEntry
	order   []string
	ttl     time.Duration
	maxSize int
	now     func() time.Time
}

func newIdempotencyStore() *idempotencyStore {
	return &idempotencyStore{
		entries: make(map[string]*idemEntry),
		ttl:     idempotencyTTL,
		maxSize: maxIdempotencyItems,
		now:     time.Now,
	}
}

// claim atomically reserves key for reqHash.
// Zero TOCTOU: check and reservation execute inside a single mutex critical section.
func (s *idempotencyStore) claim(key, reqHash string) (idemState, int, []byte) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)

	if existing, ok := s.entries[key]; ok {
		if existing.reqHash != reqHash {
			return idemConflictPayload, 0, nil
		}
		if existing.inFlight {
			return idemInFlight, 0, nil
		}
		cp := make([]byte, len(existing.body))
		copy(cp, existing.body)
		return idemCompleted, existing.status, cp
	}

	for len(s.entries) >= s.maxSize && len(s.order) > 0 {
		evictIdx := -1
		for i, k := range s.order {
			e, ok := s.entries[k]
			if !ok {
				evictIdx = i
				break
			}
			if !e.inFlight {
				evictIdx = i
				break
			}
		}
		if evictIdx < 0 {
			return idemInFlight, 0, nil
		}
		evictKey := s.order[evictIdx]
		s.order = append(s.order[:evictIdx], s.order[evictIdx+1:]...)
		delete(s.entries, evictKey)
	}
	s.entries[key] = &idemEntry{
		reqHash:   reqHash,
		inFlight:  true,
		createdAt: now,
	}
	s.order = append(s.order, key)
	return idemNew, 0, nil
}

func (s *idempotencyStore) complete(key string, status int, body []byte) {
	cp := make([]byte, len(body))
	copy(cp, body)
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.entries[key]; ok {
		e.inFlight = false
		e.status = status
		e.body = cp
	}
}

func (s *idempotencyStore) release(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, key)
	for i, k := range s.order {
		if k == key {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
}

// run executes fn with optional Idempotency-Key claiming, replay, conflict, and release handling.
// When fn returns ok=false it must have already written the error response; any claimed key is released.
func (s *idempotencyStore) run(w http.ResponseWriter, r *http.Request, keyPrefix string, rawBody []byte, fn func() (any, bool)) {
	idemKey, ok := normalizeIdempotencyKey(r.Header.Get(IdempotencyKeyHeader))
	if !ok {
		WriteError(w, http.StatusBadRequest, "invalid Idempotency-Key header")
		return
	}
	scopedKey := ""
	if idemKey != "" {
		scopedKey = keyPrefix + idemKey
		state, cachedStatus, cachedBody := s.claim(scopedKey, hashRequestBody(rawBody))
		switch state {
		case idemConflictPayload:
			WriteErrorCode(w, http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED", "idempotency key reused with a different payload")
			return
		case idemInFlight:
			WriteErrorCode(w, http.StatusConflict, "IDEMPOTENCY_IN_FLIGHT", "request with this idempotency key is already in progress")
			return
		case idemCompleted:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Idempotency-Replayed", "true")
			w.WriteHeader(cachedStatus)
			_, _ = w.Write(cachedBody)
			return
		}
	}
	completed := false
	if scopedKey != "" {
		defer func() {
			if !completed {
				s.release(scopedKey)
			}
		}()
	}
	resp, ok := fn()
	if !ok {
		return
	}
	if scopedKey != "" {
		raw, err := json.Marshal(resp)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "failed to encode response")
			return
		}
		s.complete(scopedKey, http.StatusOK, raw)
		completed = true
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (s *idempotencyStore) pruneLocked(now time.Time) {
	kept := s.order[:0]
	for _, k := range s.order {
		e, ok := s.entries[k]
		if !ok {
			continue
		}
		if !e.inFlight && now.Sub(e.createdAt) > s.ttl {
			delete(s.entries, k)
			continue
		}
		kept = append(kept, k)
	}
	s.order = kept
}

func hashRequestBody(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func normalizeIdempotencyKey(raw string) (string, bool) {
	k := strings.TrimSpace(raw)
	if len(k) > maxIdempotencyKeyLen {
		return "", false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < 0x20 || k[i] == 0x7f {
			return "", false
		}
	}
	return k, true
}

// DeckETag returns a deterministic strong ETag for a canonical Deck.
func DeckETag(d domain.Deck) string {
	raw, err := json.Marshal(d)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return fmt.Sprintf(`"deck-%s"`, hex.EncodeToString(sum[:])[:16])
}

func statusToErrorCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "BAD_REQUEST"
	case http.StatusUnauthorized:
		return "UNAUTHORIZED"
	case http.StatusForbidden:
		return "FORBIDDEN"
	case http.StatusNotFound:
		return "NOT_FOUND"
	case http.StatusConflict:
		return "CONFLICT"
	case http.StatusPreconditionFailed:
		return "PRECONDITION_FAILED"
	case http.StatusRequestEntityTooLarge:
		return "PAYLOAD_TOO_LARGE"
	case http.StatusUnprocessableEntity:
		return "UNPROCESSABLE_ENTITY"
	case http.StatusNotImplemented:
		return "NOT_IMPLEMENTED"
	case http.StatusBadGateway:
		return "BAD_GATEWAY"
	case http.StatusServiceUnavailable:
		return "SERVICE_UNAVAILABLE"
	default:
		if status >= 500 {
			return "INTERNAL_ERROR"
		}
		return "ERROR"
	}
}

// WriteJSON sends a JSON response with an explicit application/json Content-Type header.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteError sends a consistent JSON error payload containing both "error" (legacy contract) and "code".
func WriteError(w http.ResponseWriter, status int, msg string) {
	WriteErrorCode(w, status, statusToErrorCode(status), msg)
}

// WriteErrorCode sends a consistent JSON error payload with an explicit machine-readable code.
func WriteErrorCode(w http.ResponseWriter, status int, code, msg string) {
	WriteJSON(w, status, map[string]string{
		"error": msg,
		"code":  code,
	})
}
