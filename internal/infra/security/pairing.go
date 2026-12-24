package security

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

// ErrPairingRateLimited is returned when too many failed pairing attempts occur in a window.
var ErrPairingRateLimited = errors.New("too many failed pairing attempts; try again later")

const (
	maxFailuresPerIP     = 5
	maxTrackedIPFails    = 1024
	maxPendingPairs      = 64
	pairingBackoffBase   = 5 * time.Second
	pairingBackoffMax    = 5 * time.Minute
	pairingLockoutPeriod = 30 * time.Second
	resolvedRetention    = 5 * time.Minute
)

// PairingWindow represents an active short-lived PIN + QR token pairing session.
type PairingWindow struct {
	PIN       string    `json:"pin"`
	Token     string    `json:"token"`
	TokenUsed bool      `json:"-"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type pairOutcome struct {
	approved bool
	result   *PairResult
}

// PendingPairRequest awaits explicit Loopback Admin approval.
type PendingPairRequest struct {
	ID              string         `json:"id"`
	DeviceName      string         `json:"deviceName"`
	DeviceType      string         `json:"deviceType"`
	RequestedScopes []domain.Scope `json:"requestedScopes"`
	ClientPubKey    string         `json:"clientPubKey,omitempty"`
	Fingerprint     string         `json:"fingerprint,omitempty"`
	CreatedAt       time.Time      `json:"createdAt"`
	ExpiresAt       time.Time      `json:"expiresAt"`
	Status          string         `json:"status"` // pending | claiming | approved | denied
	Result          *PairResult    `json:"-"`
	resolvedAt      time.Time
	outcome         *atomic.Pointer[pairOutcome]
	done            chan struct{}
}

// PairResult holds credentials issued once a pairing request is approved.
type PairResult struct {
	DeviceID           string         `json:"deviceId"`
	Credential         string         `json:"credential"`
	LegacySessionToken string         `json:"legacySessionToken"`
	Scopes             []domain.Scope `json:"scopes"`
	Owner              bool           `json:"owner"`
	HostID             string         `json:"hostId"`
	HostCertFP         string         `json:"hostCertFp"`
}

type ipFailState struct {
	count       int
	strikes     int
	lockedUntil time.Time
	lastFail    time.Time
}

// PairManager coordinates short-lived pairing windows, per-IP exponential backoff, and pending approval requests.
type PairManager struct {
	mu      sync.Mutex
	window  *PairingWindow
	pending map[string]*PendingPairRequest
	ipFails map[string]*ipFailState
}

// NewPairManager creates a new pairing coordinator.
func NewPairManager() *PairManager {
	return &PairManager{
		pending: make(map[string]*PendingPairRequest),
		ipFails: make(map[string]*ipFailState),
	}
}

// Open starts a short-lived pairing window with a 6-digit PIN and one-time QR nonce token,
// resetting rate-limit failure counters for the new window.
func (pm *PairManager) Open(ttl time.Duration) (PairingWindow, error) {
	if ttl <= 0 {
		ttl = 2 * time.Minute
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return PairingWindow{}, fmt.Errorf("generate pin: %w", err)
	}
	tok, err := RandomHex(24)
	if err != nil {
		return PairingWindow{}, fmt.Errorf("generate pair token: %w", err)
	}
	w := PairingWindow{
		PIN:       fmt.Sprintf("%06d", n.Int64()),
		Token:     tok,
		ExpiresAt: time.Now().Add(ttl),
	}
	pm.mu.Lock()
	pm.window = &w
	pm.ipFails = make(map[string]*ipFailState)
	pm.mu.Unlock()
	return w, nil
}

// ActiveWindow returns the current non-expired pairing window, if any.
func (pm *PairManager) ActiveWindow() (PairingWindow, bool) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if pm.window == nil || !time.Now().Before(pm.window.ExpiresAt) {
		pm.window = nil
		return PairingWindow{}, false
	}
	return *pm.window, true
}

// ValidatePINOrToken validates either the 6-digit PIN or one-time QR pair token in constant time,
// enforcing per-IP exponential backoff (without locking out innocent peers) and consuming the QR token on first valid use.
func (pm *PairManager) ValidatePINOrToken(remoteIP, pin, token string) (usedQRToken bool, ok bool, err error) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	now := time.Now()
	if remoteIP != "" {
		if st, exists := pm.ipFails[remoteIP]; exists && now.Before(st.lockedUntil) {
			return false, false, ErrPairingRateLimited
		}
	}
	if pm.window == nil || !now.Before(pm.window.ExpiresAt) {
		pm.window = nil
		pm.recordFailureLocked(remoteIP, now)
		return false, false, nil
	}
	if token != "" && !pm.window.TokenUsed && subtle.ConstantTimeCompare([]byte(token), []byte(pm.window.Token)) == 1 {
		pm.window.TokenUsed = true
		delete(pm.ipFails, remoteIP)
		return true, true, nil
	}
	if pin != "" && subtle.ConstantTimeCompare([]byte(pin), []byte(pm.window.PIN)) == 1 {
		delete(pm.ipFails, remoteIP)
		return false, true, nil
	}
	pm.recordFailureLocked(remoteIP, now)
	return false, false, nil
}

func (pm *PairManager) recordFailureLocked(remoteIP string, now time.Time) {
	if remoteIP == "" {
		return
	}
	st, exists := pm.ipFails[remoteIP]
	if !exists {
		if len(pm.ipFails) >= maxTrackedIPFails {
			for ip, entry := range pm.ipFails {
				if !now.Before(entry.lockedUntil) && (entry.lastFail.IsZero() || now.Sub(entry.lastFail) > pairingLockoutPeriod) {
					delete(pm.ipFails, ip)
				}
			}
			if len(pm.ipFails) >= maxTrackedIPFails {
				return
			}
		}
		st = &ipFailState{}
		pm.ipFails[remoteIP] = st
	}
	st.lastFail = now
	st.count++
	if st.count >= maxFailuresPerIP {
		backoff := pairingBackoffBase
		for i := 0; i < st.strikes && backoff < pairingBackoffMax; i++ {
			backoff *= 2
		}
		if backoff > pairingBackoffMax {
			backoff = pairingBackoffMax
		}
		st.lockedUntil = now.Add(backoff)
		st.strikes++
		st.count = 0
	}
}

// Close closes the active pairing window.
func (pm *PairManager) Close() {
	pm.mu.Lock()
	pm.window = nil
	pm.mu.Unlock()
}

// AddPending queues a pairing request for explicit Loopback Admin approval.
func (pm *PairManager) AddPending(name, devType string, reqScopes []domain.Scope, pubKey, fp string) (*PendingPairRequest, error) {
	id, err := RandomHex(12)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	req := &PendingPairRequest{
		ID:              id,
		DeviceName:      name,
		DeviceType:      devType,
		RequestedScopes: append([]domain.Scope(nil), reqScopes...),
		ClientPubKey:    pubKey,
		Fingerprint:     fp,
		CreatedAt:       now,
		ExpiresAt:       now.Add(2 * time.Minute),
		Status:          "pending",
		outcome:         &atomic.Pointer[pairOutcome]{},
		done:            make(chan struct{}),
	}
	pm.mu.Lock()
	pm.gcLocked(now)
	active := 0
	for _, r := range pm.pending {
		if r.Status == "pending" || r.Status == "claiming" {
			active++
		}
	}
	if active >= maxPendingPairs {
		pm.mu.Unlock()
		return nil, errors.New("too many pending pairing requests")
	}
	if len(pm.pending) >= maxPendingPairs*2 {
		pm.evictOldestResolvedLocked()
	}
	pm.pending[id] = req
	pm.mu.Unlock()
	return req, nil
}

// ListPending returns all active pending requests.
func (pm *PairManager) ListPending() []*PendingPairRequest {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.gcLocked(time.Now())
	out := make([]*PendingPairRequest, 0, len(pm.pending))
	for _, r := range pm.pending {
		if r.Status == "pending" {
			out = append(out, clonePendingRequest(r))
		}
	}
	return out
}

// ClaimPending atomically transitions an active pending request to "claiming" and returns a copy.
func (pm *PairManager) ClaimPending(id string) (*PendingPairRequest, error) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	now := time.Now()
	pm.gcLocked(now)
	req, ok := pm.pending[id]
	if !ok {
		return nil, errors.New("pairing request not found")
	}
	if req.Status != "pending" {
		return nil, errors.New("pairing request already resolved or being processed")
	}
	if !now.Before(req.ExpiresAt) {
		req.Status = "denied"
		req.resolvedAt = now
		req.outcome.Store(&pairOutcome{approved: false})
		close(req.done)
		delete(pm.pending, id)
		return nil, errors.New("pairing request expired")
	}
	req.Status = "claiming"
	return clonePendingRequest(req), nil
}

// UnclaimPending restores a "claiming" request back to "pending" if unexpired, otherwise denies and removes it.
func (pm *PairManager) UnclaimPending(id string) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	now := time.Now()
	req, ok := pm.pending[id]
	if !ok || req.Status != "claiming" {
		return
	}
	if now.Before(req.ExpiresAt) {
		req.Status = "pending"
		return
	}
	req.Status = "denied"
	req.resolvedAt = now
	if req.outcome != nil {
		req.outcome.Store(&pairOutcome{approved: false})
	}
	close(req.done)
	delete(pm.pending, id)
}

// Resolve approves or denies a pending or claiming pairing request.
func (pm *PairManager) Resolve(id string, approve bool, result *PairResult) (*PendingPairRequest, error) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	now := time.Now()
	pm.gcLocked(now)
	req, ok := pm.pending[id]
	if !ok {
		return nil, errors.New("pairing request not found")
	}
	if req.Status != "pending" && req.Status != "claiming" {
		return nil, errors.New("pairing request already resolved")
	}
	if !now.Before(req.ExpiresAt) {
		req.Status = "denied"
		req.resolvedAt = now
		if req.outcome != nil {
			req.outcome.Store(&pairOutcome{approved: false})
		}
		close(req.done)
		delete(pm.pending, id)
		return nil, errors.New("pairing request expired")
	}
	if approve {
		req.Status = "approved"
		req.Result = result
	} else {
		req.Status = "denied"
	}
	req.resolvedAt = now
	if req.outcome != nil {
		req.outcome.Store(&pairOutcome{approved: approve, result: result})
	}
	close(req.done)
	return clonePendingRequest(req), nil
}

// GetPending looks up an active unexpired pending or claiming request by ID.
func (pm *PairManager) GetPending(id string) (*PendingPairRequest, bool) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	now := time.Now()
	pm.gcLocked(now)
	req, ok := pm.pending[id]
	if !ok || (req.Status != "pending" && req.Status != "claiming") || !now.Before(req.ExpiresAt) {
		return nil, false
	}
	return clonePendingRequest(req), true
}

// Wait blocks until the pending request resolves or expires.
func (r *PendingPairRequest) Wait(timeout time.Duration) (approved bool, result *PairResult) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-r.done:
		if r.outcome != nil {
			if out := r.outcome.Load(); out != nil {
				return out.approved, out.result
			}
		}
		return r.Status == "approved", r.Result
	case <-timer.C:
		return false, nil
	}
}

func (pm *PairManager) gcLocked(now time.Time) {
	for k, v := range pm.pending {
		switch v.Status {
		case "pending", "claiming":
			if !now.Before(v.ExpiresAt) {
				v.Status = "denied"
				v.resolvedAt = now
				if v.outcome != nil {
					v.outcome.Store(&pairOutcome{approved: false})
				}
				close(v.done)
				delete(pm.pending, k)
			}
		case "approved", "denied":
			if !v.resolvedAt.IsZero() && now.Sub(v.resolvedAt) >= resolvedRetention {
				v.Result = nil
				delete(pm.pending, k)
			}
		}
	}
}

func (pm *PairManager) evictOldestResolvedLocked() {
	oldestID := ""
	var oldestAt time.Time
	for k, v := range pm.pending {
		if v.Status != "approved" && v.Status != "denied" {
			continue
		}
		if oldestID == "" || v.resolvedAt.Before(oldestAt) {
			oldestID = k
			oldestAt = v.resolvedAt
		}
	}
	if oldestID != "" {
		if v := pm.pending[oldestID]; v != nil {
			v.Result = nil
		}
		delete(pm.pending, oldestID)
	}
}

func clonePendingRequest(r *PendingPairRequest) *PendingPairRequest {
	cp := *r
	cp.RequestedScopes = append([]domain.Scope(nil), r.RequestedScopes...)
	return &cp
}
