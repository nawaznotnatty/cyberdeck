package plugins

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
)

const (
	// CanonicalManifestPrefix domain-separates Ed25519 signatures for /plugin/v1 manifests.
	CanonicalManifestPrefix = "cyberdeck-plugin-manifest-v1\n"

	// TrustedKeysFilename is the atomic JSON store filename inside stateDir.
	TrustedKeysFilename = "trusted_plugin_keys.json"

	// VerificationStatusVerified indicates a manifest passed Ed25519 verification against a trusted key.
	VerificationStatusVerified = "verified"

	// VerificationStatusUnverified indicates an unsigned manifest loaded without cryptographic verification.
	VerificationStatusUnverified = "unverified"
)

// CanonicalManifestPayload defines the exact fields covered by a /plugin/v1 Ed25519 signature.
type CanonicalManifestPayload struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	MinProtocol string   `json:"minProtocol"`
	Actions     []string `json:"actions"`
	Feedbacks   []string `json:"feedbacks"`
	Variables   []string `json:"variables"`
}

// CanonicalManifestBytes returns the domain-separated canonical byte representation for signing and verifying m.
func CanonicalManifestBytes(m Manifest) ([]byte, error) {
	actions := m.Actions
	if actions == nil {
		actions = []string{}
	}
	feedbacks := m.Feedbacks
	if feedbacks == nil {
		feedbacks = []string{}
	}
	variables := m.Variables
	if variables == nil {
		variables = []string{}
	}
	payload := CanonicalManifestPayload{
		ID:          m.ID,
		Name:        m.Name,
		Version:     m.Version,
		MinProtocol: m.MinProtocol,
		Actions:     actions,
		Feedbacks:   feedbacks,
		Variables:   variables,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal canonical manifest: %w", err)
	}
	out := make([]byte, 0, len(CanonicalManifestPrefix)+len(encoded))
	out = append(out, CanonicalManifestPrefix...)
	out = append(out, encoded...)
	return out, nil
}

// ParseEd25519PublicKey parses a 32-byte Ed25519 public key from standard/raw base64, 64-char hex, or PEM PKIX DER.
func ParseEd25519PublicKey(raw string) (ed25519.PublicKey, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("public key is empty")
	}

	if strings.HasPrefix(trimmed, "-----BEGIN") {
		block, rest := pem.Decode([]byte(trimmed))
		if block == nil || len(strings.TrimSpace(string(rest))) != 0 {
			return nil, errors.New("invalid PEM public key")
		}
		if block.Type != "PUBLIC KEY" {
			return nil, fmt.Errorf("unsupported PEM block type %q (expected PUBLIC KEY)", block.Type)
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse PKIX public key: %w", err)
		}
		pub, ok := parsed.(ed25519.PublicKey)
		if !ok || len(pub) != ed25519.PublicKeySize {
			return nil, errors.New("PKIX public key is not Ed25519")
		}
		out := make(ed25519.PublicKey, ed25519.PublicKeySize)
		copy(out, pub)
		return out, nil
	}

	if len(trimmed) == ed25519.PublicKeySize*2 {
		if b, err := hex.DecodeString(trimmed); err == nil && len(b) == ed25519.PublicKeySize {
			return ed25519.PublicKey(b), nil
		}
	}

	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		if b, err := enc.DecodeString(trimmed); err == nil && len(b) == ed25519.PublicKeySize {
			return ed25519.PublicKey(b), nil
		}
	}

	return nil, errors.New("invalid Ed25519 public key encoding (expected base64, 64-char hex, or PEM PUBLIC KEY)")
}

// ParseEd25519Signature parses a 64-byte Ed25519 signature from standard/raw base64 or 128-char hex.
func ParseEd25519Signature(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("signature is empty")
	}

	if len(trimmed) == ed25519.SignatureSize*2 {
		if b, err := hex.DecodeString(trimmed); err == nil && len(b) == ed25519.SignatureSize {
			return b, nil
		}
	}

	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		if b, err := enc.DecodeString(trimmed); err == nil && len(b) == ed25519.SignatureSize {
			return b, nil
		}
	}

	return nil, errors.New("invalid Ed25519 signature encoding (expected base64 or 128-char hex)")
}

// ComputeKeyID returns the first 16 lowercase hex characters of SHA-256(pub).
func ComputeKeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])[:16]
}

// SignManifest signs m in place with priv and populates PublicKey, KeyID, and Signature.
func SignManifest(priv ed25519.PrivateKey, m *Manifest) error {
	if m == nil {
		return errors.New("manifest is nil")
	}
	if len(priv) != ed25519.PrivateKeySize {
		return errors.New("invalid Ed25519 private key size")
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return errors.New("failed to derive Ed25519 public key")
	}
	canonical, err := CanonicalManifestBytes(*m)
	if err != nil {
		return err
	}
	sig := ed25519.Sign(priv, canonical)
	m.PublicKey = base64.StdEncoding.EncodeToString(pub)
	m.KeyID = ComputeKeyID(pub)
	m.Signature = base64.StdEncoding.EncodeToString(sig)
	return nil
}

// TrustedKey represents an operator-trusted Ed25519 public key for plugin manifest verification.
type TrustedKey struct {
	KeyID     string    `json:"keyId"`
	Label     string    `json:"label"`
	PublicKey string    `json:"publicKey"`
	AddedAt   time.Time `json:"addedAt"`
}

type trustedKeyStoreFile struct {
	Version int          `json:"version"`
	Keys    []TrustedKey `json:"keys"`
}

// TrustedKeyStore atomically persists trusted Ed25519 plugin signing keys in <stateDir>/trusted_plugin_keys.json.
type TrustedKeyStore struct {
	mu   sync.RWMutex
	path string
	keys map[string]TrustedKey
}

// NewTrustedKeyStore opens or initializes a TrustedKeyStore backed by <stateDir>/trusted_plugin_keys.json.
func NewTrustedKeyStore(stateDir string) (*TrustedKeyStore, error) {
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return nil, errors.New("stateDir is required")
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create plugin key state dir: %w", err)
	}
	s := &TrustedKeyStore{
		path: filepath.Join(stateDir, TrustedKeysFilename),
		keys: make(map[string]TrustedKey),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// Path returns the backing JSON file path.
func (s *TrustedKeyStore) Path() string {
	return s.path
}

func (s *TrustedKeyStore) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read trusted plugin keys: %w", err)
	}
	var doc trustedKeyStoreFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("parse trusted plugin keys: %w", err)
	}
	loaded := make(map[string]TrustedKey, len(doc.Keys))
	for _, tk := range doc.Keys {
		pub, err := ParseEd25519PublicKey(tk.PublicKey)
		if err != nil {
			return fmt.Errorf("invalid trusted key %q: %w", tk.KeyID, err)
		}
		keyID := ComputeKeyID(pub)
		if tk.KeyID != "" && !strings.EqualFold(tk.KeyID, keyID) {
			return fmt.Errorf("trusted key %q keyId mismatch (expected %s)", tk.KeyID, keyID)
		}
		tk.KeyID = keyID
		tk.PublicKey = base64.StdEncoding.EncodeToString(pub)
		loaded[keyID] = tk
	}
	s.keys = loaded
	return nil
}

// List returns all trusted keys sorted deterministically by AddedAt then KeyID.
func (s *TrustedKeyStore) List() []TrustedKey {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sortedTrustedKeys(s.keys)
}

// Add parses rawPublicKey, registers or updates it under its derived KeyID, and persists atomically (0600).
func (s *TrustedKeyStore) Add(label, rawPublicKey string) (TrustedKey, error) {
	pub, err := ParseEd25519PublicKey(rawPublicKey)
	if err != nil {
		return TrustedKey{}, err
	}
	keyID := ComputeKeyID(pub)
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	cleanLabel := strings.TrimSpace(label)

	s.mu.Lock()
	defer s.mu.Unlock()

	next := cloneTrustedKeyMap(s.keys)
	existing, exists := next[keyID]
	entry := TrustedKey{
		KeyID:     keyID,
		Label:     cleanLabel,
		PublicKey: pubB64,
		AddedAt:   time.Now().UTC(),
	}
	if exists {
		entry.AddedAt = existing.AddedAt
		if entry.Label == "" {
			entry.Label = existing.Label
		}
	}
	next[keyID] = entry

	if err := s.persistLocked(next); err != nil {
		return TrustedKey{}, err
	}
	s.keys = next
	return entry, nil
}

// Remove deletes a trusted key by KeyID and persists atomically (0600).
func (s *TrustedKeyStore) Remove(keyID string) error {
	norm := strings.ToLower(strings.TrimSpace(keyID))
	if norm == "" {
		return errors.New("keyId is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.keys[norm]; !exists {
		return fmt.Errorf("trusted key %q not found", keyID)
	}
	next := cloneTrustedKeyMap(s.keys)
	delete(next, norm)
	if err := s.persistLocked(next); err != nil {
		return err
	}
	s.keys = next
	return nil
}

// LookupByID returns a trusted key by its 16-char hex KeyID.
func (s *TrustedKeyStore) LookupByID(keyID string) (TrustedKey, bool) {
	norm := strings.ToLower(strings.TrimSpace(keyID))
	if norm == "" {
		return TrustedKey{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	tk, ok := s.keys[norm]
	return tk, ok
}

// LookupByPublicKey verifies an exact 32-byte Ed25519 public key match against trusted keys.
func (s *TrustedKeyStore) LookupByPublicKey(pub ed25519.PublicKey) (TrustedKey, bool) {
	if len(pub) != ed25519.PublicKeySize {
		return TrustedKey{}, false
	}
	keyID := ComputeKeyID(pub)
	s.mu.RLock()
	tk, ok := s.keys[keyID]
	s.mu.RUnlock()
	if !ok {
		return TrustedKey{}, false
	}
	storedPub, err := ParseEd25519PublicKey(tk.PublicKey)
	if err != nil || len(storedPub) != ed25519.PublicKeySize {
		return TrustedKey{}, false
	}
	if subtle.ConstantTimeCompare(storedPub, pub) != 1 {
		return TrustedKey{}, false
	}
	return tk, true
}

func (s *TrustedKeyStore) persistLocked(keys map[string]TrustedKey) error {
	doc := trustedKeyStoreFile{
		Version: 1,
		Keys:    sortedTrustedKeys(keys),
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal trusted plugin keys: %w", err)
	}
	raw = append(raw, '\n')
	if err := fsutil.WriteFileAtomic(s.path, raw, 0o600); err != nil {
		return fmt.Errorf("persist trusted plugin keys: %w", err)
	}
	return nil
}

func cloneTrustedKeyMap(src map[string]TrustedKey) map[string]TrustedKey {
	out := make(map[string]TrustedKey, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func sortedTrustedKeys(src map[string]TrustedKey) []TrustedKey {
	out := make([]TrustedKey, 0, len(src))
	for _, tk := range src {
		out = append(out, tk)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].AddedAt.Equal(out[j].AddedAt) {
			return out[i].AddedAt.Before(out[j].AddedAt)
		}
		return out[i].KeyID < out[j].KeyID
	})
	return out
}
