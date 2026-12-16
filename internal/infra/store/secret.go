package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"fmt"
)

// RecoveryKeySize is the required length of a recovery key in bytes.
const RecoveryKeySize = 32

// nonceSize is the standard AES-GCM nonce length in bytes.
const nonceSize = 12

// NewRecoveryKey generates a 32-byte recovery key from the system CSPRNG.
func NewRecoveryKey() ([]byte, error) {
	key := make([]byte, RecoveryKeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("store: generate recovery key: %w", err)
	}
	return key, nil
}

// WrapSecret encrypts plaintext with AES-256-GCM using key. The returned
// blob is the 12-byte random nonce followed by the ciphertext and tag.
func WrapSecret(key, plaintext []byte) ([]byte, error) {
	if len(key) != RecoveryKeySize {
		return nil, fmt.Errorf("store: recovery key must be %d bytes, got %d", RecoveryKeySize, len(key))
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("store: initialize cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("store: initialize gcm: %w", err)
	}

	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("store: generate nonce: %w", err)
	}

	return aead.Seal(nonce, nonce, plaintext, nil), nil
}

// UnwrapSecret decrypts a blob produced by WrapSecret. It returns an error
// when the key is wrong, the blob is truncated, or the ciphertext was
// tampered with.
func UnwrapSecret(key, blob []byte) ([]byte, error) {
	if len(key) != RecoveryKeySize {
		return nil, fmt.Errorf("store: recovery key must be %d bytes, got %d", RecoveryKeySize, len(key))
	}
	if len(blob) < nonceSize {
		return nil, fmt.Errorf("store: encrypted blob is truncated: %d bytes", len(blob))
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("store: initialize cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("store: initialize gcm: %w", err)
	}

	nonce := blob[:nonceSize]
	ciphertext := blob[nonceSize:]
	plaintext, err := aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("store: decrypt secret: %w", err)
	}
	return plaintext, nil
}
