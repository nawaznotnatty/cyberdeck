// Session tokens: signed, revocable, bound to a pinned device identity and a
// capability scope set (PROTOCOL §1.1/§3.5, ADR 0003).
package security

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/store"
)

// SessionTokenPrefix prefixes every issued session token.
const SessionTokenPrefix = "cd_tok_"

// SessionCookieName is the name of the legacy HttpOnly-cookie fallback.
const SessionCookieName = "cyberdeck_session"

// DefaultSessionTTL is the default session lifetime (PROTOCOL §1.1: 15 min).
const DefaultSessionTTL = 15 * time.Minute

// Session is a server-side session entry. The token itself carries only the
// payload below; revocation state lives in the SessionManager and in the
// device store, so both token and device revocation invalidate immediately.
type Session struct {
	ID        string
	DeviceID  string
	Scopes    []domain.Scope
	ExpiresAt time.Time
}

// SessionManager issues and validates HMAC-signed session tokens.
type SessionManager struct {
	st       *store.Store
	key      []byte
	mu       sync.Mutex
	now      func() time.Time
	sessions map[string]Session
	revoked  map[string]bool

	// AllowCookieAuth is the explicit opt-in for the legacy HttpOnly-cookie
	// HTTP fallback. When false, TokenFromRequest only honors Bearer tokens.
	AllowCookieAuth bool
}

// NewSessionManager creates a SessionManager backed by st with a fresh
// 32-byte crypto/rand HMAC key.
func NewSessionManager(st *store.Store) (*SessionManager, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("read hmac key: %w", err)
	}
	return &SessionManager{
		st:       st,
		key:      key,
		now:      time.Now,
		sessions: make(map[string]Session),
		revoked:  make(map[string]bool),
	}, nil
}

// Store returns the backing device store.
func (sm *SessionManager) Store() *store.Store {
	return sm.st
}

type sessionPayload struct {
	ID       string         `json:"id"`
	DeviceID string         `json:"device_id"`
	Scopes   []domain.Scope `json:"scopes"`
	Exp      int64          `json:"exp"`
}

func (sm *SessionManager) sign(payload []byte) []byte {
	mac := hmac.New(sha256.New, sm.key)
	mac.Write(payload)
	return mac.Sum(nil)
}

// Issue creates a session for deviceID with the given scopes and returns the
// signed token plus the server-side Session. ttl <= 0 uses DefaultSessionTTL.
func (sm *SessionManager) Issue(deviceID string, scopes []domain.Scope, ttl time.Duration) (string, Session, error) {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return "", Session{}, fmt.Errorf("read session id: %w", err)
	}
	id := hex.EncodeToString(idBytes)
	expiresAt := sm.now().Add(ttl)
	sess := Session{
		ID:        id,
		DeviceID:  deviceID,
		Scopes:    append([]domain.Scope(nil), scopes...),
		ExpiresAt: expiresAt,
	}
	payload, err := json.Marshal(sessionPayload{
		ID:       sess.ID,
		DeviceID: sess.DeviceID,
		Scopes:   sess.Scopes,
		Exp:      expiresAt.Unix(),
	})
	if err != nil {
		return "", Session{}, fmt.Errorf("marshal session payload: %w", err)
	}
	sig := sm.sign(payload)
	token := SessionTokenPrefix + base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(sig)

	sm.mu.Lock()
	sm.sessions[sess.ID] = sess
	sm.mu.Unlock()
	return token, sess, nil
}

// Validate verifies a token's signature, expiry, revocation state, and the
// underlying device's pairing status.
func (sm *SessionManager) Validate(token string) (Session, error) {
	if !strings.HasPrefix(token, SessionTokenPrefix) {
		return Session{}, errors.New("invalid token prefix")
	}
	body := strings.TrimPrefix(token, SessionTokenPrefix)
	dot := strings.LastIndex(body, ".")
	if dot < 0 {
		return Session{}, errors.New("malformed token")
	}
	payloadB64, sigB64 := body[:dot], body[dot+1:]
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return Session{}, errors.New("decode payload: invalid token")
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return Session{}, errors.New("decode signature: invalid token")
	}
	// Reject non-canonical base64: DecodeString ignores trailing bits of the
	// final character, so a tampered token can decode to identical bytes.
	if base64.RawURLEncoding.EncodeToString(payload) != payloadB64 ||
		base64.RawURLEncoding.EncodeToString(sig) != sigB64 {
		return Session{}, errors.New("invalid token signature")
	}
	want := sm.sign(payload)
	if subtle.ConstantTimeCompare(sig, want) != 1 {
		return Session{}, errors.New("invalid token signature")
	}
	var sp sessionPayload
	if err := json.Unmarshal(payload, &sp); err != nil {
		return Session{}, errors.New("parse payload: invalid token")
	}
	if sp.Exp <= sm.now().Unix() {
		return Session{}, errors.New("token expired")
	}

	sm.mu.Lock()
	revoked := sm.revoked[sp.ID]
	sess, ok := sm.sessions[sp.ID]
	sm.mu.Unlock()
	if !ok {
		return Session{}, errors.New("unknown session")
	}
	if revoked {
		return Session{}, errors.New("token revoked")
	}
	dev, ok := sm.st.Device(sess.DeviceID)
	if !ok || dev.RevokedAt != nil {
		return Session{}, errors.New("device_revoked")
	}
	return sess, nil
}

// RevokeToken marks the session carried by token as revoked immediately.
func (sm *SessionManager) RevokeToken(token string) error {
	body := strings.TrimPrefix(token, SessionTokenPrefix)
	dot := strings.LastIndex(body, ".")
	if dot < 0 {
		return errors.New("malformed token")
	}
	payloadB64 := body[:dot]
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return errors.New("decode payload: invalid token")
	}
	// Reject non-canonical base64: DecodeString ignores trailing bits of the
	// final character, so a tampered token can decode to identical bytes.
	if base64.RawURLEncoding.EncodeToString(payload) != payloadB64 {
		return errors.New("decode payload: invalid token")
	}
	var sp sessionPayload
	if err := json.Unmarshal(payload, &sp); err != nil {
		return errors.New("parse payload: invalid token")
	}
	sm.mu.Lock()
	sm.revoked[sp.ID] = true
	sm.mu.Unlock()
	return nil
}

// RevokeDeviceSessions revokes every session issued to deviceID.
func (sm *SessionManager) RevokeDeviceSessions(deviceID string) {
	sm.mu.Lock()
	for _, sess := range sm.sessions {
		if sess.DeviceID == deviceID {
			sm.revoked[sess.ID] = true
		}
	}
	sm.mu.Unlock()
}

// ExtractBearerToken returns the token from "Authorization: Bearer <token>",
// or "" when absent.
func ExtractBearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(h, prefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(h, prefix))
}

// SetSessionCookie writes the session token as a strict HttpOnly cookie.
func (sm *SessionManager) SetSessionCookie(w http.ResponseWriter, token string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		// Secure under TLS; plaintext LAN clients (--allow-legacy-http) need
		// the cookie sendable over http.
		Secure:   !sm.AllowCookieAuth,
		SameSite: http.SameSiteStrictMode,
		Expires:  exp,
	})
}

// TokenFromRequest returns the Bearer token, or the session cookie when
// AllowCookieAuth is explicitly enabled. Otherwise "".
func (sm *SessionManager) TokenFromRequest(r *http.Request) string {
	if tok := ExtractBearerToken(r); tok != "" {
		return tok
	}
	if sm.AllowCookieAuth {
		if c, err := r.Cookie(SessionCookieName); err == nil {
			return c.Value
		}
	}
	return ""
}
