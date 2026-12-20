package security

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

// ErrPairingRateLimited is returned when too many failed pairing attempts occur in a window.
var ErrPairingRateLimited = errors.New("too many failed pairing attempts; try again later")

const (
	maxFailuresPerIP     = 5
	maxFailuresGlobal    = 15
	maxTrackedIPFails    = 1024
	pairingLockoutPeriod = 30 * time.Second
)

// PairingWindow represents an active short-lived PIN + QR token pairing session.
type PairingWindow struct {
	PIN       string    `json:"pin"`
	Token     string    `json:"token"`
	TokenUsed bool      `json:"-"`
	ExpiresAt time.Time `json:"expiresAt"`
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
	Status          string         `json:"status"` // pending | approved | denied
	Result          *PairResult    `json:"-"`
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
	lockedUntil time.Time
}

// PairManager coordinates short-lived pairing windows, rate limits, and pending approval requests.
type PairManager struct {
	mu           sync.Mutex
	window       *PairingWindow
	pending      map[string]*PendingPairRequest
	ipFails      map[string]*ipFailState
	globalFails  int
	globalLocked time.Time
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
	pm.globalFails = 0
	pm.globalLocked = time.Time{}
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
// enforcing per-IP and global failure lockouts and consuming the QR token on first valid use.
func (pm *PairManager) ValidatePINOrToken(remoteIP, pin, token string) (usedQRToken bool, ok bool, err error) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	now := time.Now()
	if now.Before(pm.globalLocked) {
		return false, false, ErrPairingRateLimited
	}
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
		return true, true, nil
	}
	if pin != "" && subtle.ConstantTimeCompare([]byte(pin), []byte(pm.window.PIN)) == 1 {
		return false, true, nil
	}
	pm.recordFailureLocked(remoteIP, now)
	return false, false, nil
}

func (pm *PairManager) recordFailureLocked(remoteIP string, now time.Time) {
	pm.globalFails++
	if pm.globalFails >= maxFailuresGlobal {
		pm.globalLocked = now.Add(pairingLockoutPeriod)
		pm.globalFails = 0
	}
	if remoteIP != "" {
		st, exists := pm.ipFails[remoteIP]
		if !exists {
			if len(pm.ipFails) >= maxTrackedIPFails {
				for ip, entry := range pm.ipFails {
					if !now.Before(entry.lockedUntil) && entry.count == 0 {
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
		st.count++
		if st.count >= maxFailuresPerIP {
			st.lockedUntil = now.Add(pairingLockoutPeriod)
			st.count = 0
		}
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
		done:            make(chan struct{}),
	}
	pm.mu.Lock()
	pm.gcLocked(now)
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
			cp := *r
			out = append(out, &cp)
		}
	}
	return out
}

// Resolve approves or denies a pending pairing request.
func (pm *PairManager) Resolve(id string, approve bool, result *PairResult) (*PendingPairRequest, error) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	req, ok := pm.pending[id]
	if !ok {
		return nil, errors.New("pairing request not found")
	}
	if req.Status != "pending" {
		return nil, errors.New("pairing request already resolved")
	}
	if approve {
		req.Status = "approved"
		req.Result = result
	} else {
		req.Status = "denied"
	}
	close(req.done)
	return req, nil
}

// GetPending looks up a pending request by ID.
func (pm *PairManager) GetPending(id string) (*PendingPairRequest, bool) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	req, ok := pm.pending[id]
	return req, ok
}

// Wait blocks until the pending request resolves or expires.
func (r *PendingPairRequest) Wait(timeout time.Duration) (approved bool, result *PairResult) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-r.done:
		return r.Status == "approved", r.Result
	case <-timer.C:
		return false, nil
	}
}

func (pm *PairManager) gcLocked(now time.Time) {
	for k, v := range pm.pending {
		if !now.Before(v.ExpiresAt) && v.Status == "pending" {
			v.Status = "denied"
			close(v.done)
			delete(pm.pending, k)
		}
	}
}
