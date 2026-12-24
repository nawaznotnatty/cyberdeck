package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type encryptedEnvelope struct {
	Version    int    `json:"v"`
	Salt       string `json:"salt"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ct"`
}

// SecretEscrow encrypts user secrets under a user-exportable 256-bit recovery key.
type SecretEscrow struct {
	mu      sync.Mutex
	keyPath string
	encPath string
	key     []byte
}

// OpenSecretEscrow loads or initializes the recovery-key escrow files inside stateDir.
// If generated is true, caller should surface recoveryKey once for user export.
func OpenSecretEscrow(stateDir string) (escrow *SecretEscrow, recoveryKeyHex string, generated bool, err error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, "", false, err
	}
	keyPath := filepath.Join(stateDir, "recovery.key")
	encPath := filepath.Join(stateDir, "secrets.enc.json")

	raw, err := os.ReadFile(keyPath)
	if err == nil {
		decoded, decErr := hex.DecodeString(string(trimSpaceBytes(raw)))
		if decErr != nil || len(decoded) != 32 {
			return nil, "", false, fmt.Errorf("invalid recovery key in %s", keyPath)
		}
		return &SecretEscrow{keyPath: keyPath, encPath: encPath, key: decoded}, "", false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, "", false, fmt.Errorf("read recovery key: %w", err)
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, "", false, fmt.Errorf("generate recovery key: %w", err)
	}
	keyHex := hex.EncodeToString(key)
	if err := WriteFileAtomic(keyPath, []byte(keyHex+"\n"), 0o600); err != nil {
		return nil, "", false, fmt.Errorf("write recovery key: %w", err)
	}
	return &SecretEscrow{keyPath: keyPath, encPath: encPath, key: key}, keyHex, true, nil
}

// Save encrypts and atomically persists secrets map.
func (e *SecretEscrow) Save(secrets map[string]string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.saveLocked(secrets)
}

func (e *SecretEscrow) saveLocked(secrets map[string]string) error {
	raw, err := sealSecrets(e.key, secrets)
	if err != nil {
		return err
	}
	return WriteFileAtomic(e.encPath, raw, 0o600)
}

func sealSecrets(key []byte, secrets map[string]string) ([]byte, error) {
	plain, err := json.Marshal(secrets)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	derived := deriveKey(key, salt)
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plain, nil)
	env := encryptedEnvelope{
		Version:    1,
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
	}
	return json.MarshalIndent(env, "", "  ")
}

// Load decrypts and returns the stored secrets map (empty map if file doesn't exist).
func (e *SecretEscrow) Load() (map[string]string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.loadLocked()
}

func (e *SecretEscrow) loadLocked() (map[string]string, error) {
	raw, err := os.ReadFile(e.encPath)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var env encryptedEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	if env.Version != 1 {
		return nil, fmt.Errorf("unsupported secrets envelope version %d", env.Version)
	}
	salt, err := base64.StdEncoding.DecodeString(env.Salt)
	if err != nil {
		return nil, err
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, err
	}
	ct, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, err
	}
	derived := deriveKey(e.key, salt)
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, fmt.Errorf("invalid secrets envelope nonce length %d (want %d)", len(nonce), gcm.NonceSize())
	}
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt secrets: %w", err)
	}
	out := map[string]string{}
	if err := json.Unmarshal(plain, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Rotate generates a fresh recovery key, re-encrypts existing secrets, and returns the new hex key.
func (e *SecretEscrow) Rotate() (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	existing, err := e.loadLocked()
	if err != nil {
		return "", err
	}
	newKey := make([]byte, 32)
	if _, err := rand.Read(newKey); err != nil {
		return "", err
	}
	newHex := hex.EncodeToString(newKey)

	prevEnc, prevErr := os.ReadFile(e.encPath)
	hadEnc := prevErr == nil
	if prevErr != nil && !errors.Is(prevErr, os.ErrNotExist) {
		return "", fmt.Errorf("read existing secrets file: %w", prevErr)
	}

	needWriteEnc := len(existing) > 0 || hadEnc
	var newEnc []byte
	if needWriteEnc {
		newEnc, err = sealSecrets(newKey, existing)
		if err != nil {
			return "", fmt.Errorf("encrypt secrets with rotated key: %w", err)
		}
		if err := WriteFileAtomic(e.encPath, newEnc, 0o600); err != nil {
			return "", fmt.Errorf("write re-encrypted secrets: %w", err)
		}
	}

	if err := WriteFileAtomic(e.keyPath, []byte(newHex+"\n"), 0o600); err != nil {
		if needWriteEnc {
			if hadEnc {
				_ = WriteFileAtomic(e.encPath, prevEnc, 0o600)
			} else {
				_ = os.Remove(e.encPath)
			}
		}
		return "", fmt.Errorf("write rotated recovery key: %w", err)
	}

	e.key = newKey
	return newHex, nil
}

// HMACKey returns a domain-separated key derived from the escrow root for legacy HMAC tokens.
func (e *SecretEscrow) HMACKey() []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	mac := hmac.New(sha256.New, e.key)
	mac.Write([]byte("cyberdeck-legacy-hmac-v1"))
	return mac.Sum(nil)
}

func deriveKey(master, salt []byte) []byte {
	mac := hmac.New(sha256.New, salt)
	mac.Write(master)
	mac.Write([]byte("cyberdeck-escrow-aes256-v1"))
	return mac.Sum(nil)
}

func trimSpaceBytes(b []byte) []byte {
	start := 0
	end := len(b)
	for start < end && (b[start] == ' ' || b[start] == '\n' || b[start] == '\r' || b[start] == '\t') {
		start++
	}
	for end > start && (b[end-1] == ' ' || b[end-1] == '\n' || b[end-1] == '\r' || b[end-1] == '\t') {
		end--
	}
	return b[start:end]
}

// BackupInfo describes an archived deck/device snapshot.
type BackupInfo struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
}
