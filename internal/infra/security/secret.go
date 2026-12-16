// Package security provides secret management and log redaction primitives for
// Cyberdeck's redacted-logging invariant.
package security

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cyberdeck/internal/infra/fsutil"
)

// LaunchSecretBytes is the number of random bytes in a launch secret.
const LaunchSecretBytes = 32

// LaunchSecretFileName is the file name of the persisted launch secret.
const LaunchSecretFileName = "launch.secret"

// NewLaunchSecret generates a new launch secret: 32 random bytes encoded as
// base64 raw URL encoding (43 characters).
func NewLaunchSecret() (string, error) {
	buf := make([]byte, LaunchSecretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// SaveLaunchSecret generates a new launch secret and persists it atomically to
// filepath.Join(dir, LaunchSecretFileName) with 0600 permissions.
func SaveLaunchSecret(dir string) (secret string, path string, err error) {
	secret, err = NewLaunchSecret()
	if err != nil {
		return "", "", err
	}
	path = filepath.Join(dir, LaunchSecretFileName)
	if err := fsutil.WriteFileAtomic(path, []byte(secret), 0o600); err != nil {
		return "", "", fmt.Errorf("save launch secret: %w", err)
	}
	return secret, path, nil
}

// LoadLaunchSecret reads the launch secret from path and trims surrounding
// whitespace. An empty secret is an error.
func LoadLaunchSecret(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read launch secret: %w", err)
	}
	secret := strings.TrimSpace(string(data))
	if secret == "" {
		return "", errors.New("launch secret file is empty")
	}
	return secret, nil
}

// CheckLaunchSecret compares got against want in constant time.
func CheckLaunchSecret(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
