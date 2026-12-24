package store

import (
	"errors"
	"strings"
)

// SetSecret encrypts and atomically persists a single named secret in SecretEscrow.
func (e *SecretEscrow) SetSecret(key, value string) error {
	if e == nil {
		return errors.New("secret escrow is nil")
	}
	if strings.TrimSpace(key) == "" {
		return errors.New("secret key is required")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	secrets, err := e.loadLocked()
	if err != nil {
		return err
	}
	secrets[key] = value
	return e.saveLocked(secrets)
}

// GetSecret decrypts and retrieves a single named secret from SecretEscrow.
func (e *SecretEscrow) GetSecret(key string) (string, bool) {
	if e == nil || key == "" {
		return "", false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	secrets, err := e.loadLocked()
	if err != nil {
		return "", false
	}
	val, ok := secrets[key]
	return val, ok
}

// DeleteSecret removes a single named secret from SecretEscrow and persists atomically.
func (e *SecretEscrow) DeleteSecret(key string) error {
	if e == nil {
		return errors.New("secret escrow is nil")
	}
	if key == "" {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	secrets, err := e.loadLocked()
	if err != nil {
		return err
	}
	if _, ok := secrets[key]; !ok {
		return nil
	}
	delete(secrets, key)
	return e.saveLocked(secrets)
}
