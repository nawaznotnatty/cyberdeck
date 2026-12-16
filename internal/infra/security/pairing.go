package security

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/store"
)

const (
	// PairingTTL is how long a pairing window stays open after StartPairing.
	PairingTTL = 180 * time.Second
	// MaxPairingAttempts is the number of wrong PIN submissions allowed
	// before the pairing window locks out.
	MaxPairingAttempts = 5
)

// PairingRequest is the client payload for the TOFU pairing exchange.
type PairingRequest struct {
	DeviceID        string         `json:"device_id"`
	DeviceName      string         `json:"device_name"`
	PubKey          string         `json:"pubkey"`
	PIN             string         `json:"pin"`
	RequestedScopes []domain.Scope `json:"requested_scopes"`
}

// DeviceIDFromPubKey derives the device ID from a base64-encoded Ed25519
// public key as hex(sha256(pub)[:16]).
func DeviceIDFromPubKey(pubKeyBase64 string) (string, error) {
	pub, err := decodePubKey(pubKeyBase64)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:16]), nil
}

// decodePubKey decodes a base64 (raw URL or standard) Ed25519 public key.
func decodePubKey(pubKeyBase64 string) (ed25519.PublicKey, error) {
	raw, err := base64.RawURLEncoding.DecodeString(pubKeyBase64)
	if err != nil {
		raw, err = base64.StdEncoding.DecodeString(pubKeyBase64)
		if err != nil {
			return nil, fmt.Errorf("decode public key: %w", err)
		}
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("public key is %d bytes, want %d", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// PairingManager runs the TOFU pairing window: a single-use, rate-limited
// PIN exchange that pins verified client identities in the store.
type PairingManager struct {
	st *store.Store

	mu        sync.Mutex
	now       func() time.Time
	pin       string
	expiresAt time.Time
	attempts  int
	active    bool
}

// NewPairingManager returns a PairingManager backed by st.
func NewPairingManager(st *store.Store) *PairingManager {
	return &PairingManager{st: st, now: time.Now}
}

// StartPairing opens a new pairing window and returns the 6-digit PIN.
func (pm *PairingManager) StartPairing() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", fmt.Errorf("generate pairing pin: %w", err)
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.pin = fmt.Sprintf("%06d", n.Int64())
	pm.active = true
	pm.expiresAt = pm.now().Add(PairingTTL)
	pm.attempts = 0
	return pm.pin, nil
}

// Status reports whether a pairing window is currently open and when it
// expires.
func (pm *PairingManager) Status() (bool, time.Time) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	return pm.active, pm.expiresAt
}

// Exchange validates a pairing request against the open window and pins the
// device on success. The PIN is single-use: a successful match consumes the
// window.
func (pm *PairingManager) Exchange(req PairingRequest) (domain.Device, error) {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	if !pm.active || pm.now().After(pm.expiresAt) {
		return domain.Device{}, errors.New("pairing_window_closed")
	}

	if subtle.ConstantTimeCompare([]byte(req.PIN), []byte(pm.pin)) != 1 {
		pm.attempts++
		if pm.attempts >= MaxPairingAttempts {
			pm.active = false
			return domain.Device{}, errors.New("pairing_rate_limited")
		}
		return domain.Device{}, errors.New("invalid_pin")
	}
	pm.active = false

	computed, err := DeviceIDFromPubKey(req.PubKey)
	if err != nil {
		return domain.Device{}, err
	}
	if req.DeviceID != computed {
		return domain.Device{}, errors.New("device_id_mismatch")
	}
	pub, err := decodePubKey(req.PubKey)
	if err != nil {
		return domain.Device{}, err
	}
	pubSum := sha256.Sum256(pub)
	fingerprint := hex.EncodeToString(pubSum[:])

	if existing, ok := pm.st.Device(req.DeviceID); ok {
		if existing.PublicKey != req.PubKey {
			return domain.Device{}, errors.New("pubkey_mismatch_repin_required")
		}
		if existing.RevokedAt != nil {
			return domain.Device{}, errors.New("device_revoked")
		}
		existing.LastSeenAt = pm.now()
		if err := pm.st.UpsertDevice(existing); err != nil {
			return domain.Device{}, fmt.Errorf("update pinned device: %w", err)
		}
		return existing, nil
	}

	// Newly paired devices ALWAYS start with the default non-owner scope set.
	// Elevated scopes are granted only later via the Loopback Admin
	// POST /api/v1/devices/scope endpoint — never self-requested during pairing.
	granted := append([]domain.Scope(nil), domain.DefaultNonOwnerScopes...)

	now := pm.now()
	device := domain.Device{
		DeviceID:      req.DeviceID,
		DeviceName:    req.DeviceName,
		PublicKey:     req.PubKey,
		GrantedScopes: granted,
		PinnedAt:      now,
		LastSeenAt:    now,
		ClientTier:    "modern",
		Fingerprint:   fingerprint,
		IsOwner:       len(pm.st.Devices()) == 0,
	}
	if err := pm.st.UpsertDevice(device); err != nil {
		return domain.Device{}, fmt.Errorf("pin device: %w", err)
	}
	return device, nil
}
