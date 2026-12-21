// Package satellite implements the pure-Go Cyberdeck edge satellite client.
package satellite

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
)

// IdentityKeyFileName is the owner-only private key filename stored in the
// satellite state directory.
const IdentityKeyFileName = "satellite.key"

// Identity holds a satellite's Ed25519 keypair and derived TOFU device ID.
type Identity struct {
	DeviceID   string
	PublicKey  ed25519.PublicKey
	PrivateKey ed25519.PrivateKey
}

// PublicKeyBase64 returns the standard base64-encoded Ed25519 public key.
func (id *Identity) PublicKeyBase64() string {
	if id == nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(id.PublicKey)
}

// LoadOrCreateIdentity loads an existing Ed25519 identity from dir/satellite.key
// or generates and atomically persists a new one with 0600 permissions.
func LoadOrCreateIdentity(dir string) (*Identity, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("satellite: state directory must not be empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("satellite: create state dir: %w", err)
	}

	keyPath := filepath.Join(dir, IdentityKeyFileName)
	raw, err := os.ReadFile(keyPath)
	if err == nil {
		decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if decErr != nil {
			return nil, fmt.Errorf("satellite: decode %s: %w", IdentityKeyFileName, decErr)
		}
		if len(decoded) != ed25519.PrivateKeySize {
			return nil, fmt.Errorf("satellite: invalid key length %d in %s", len(decoded), IdentityKeyFileName)
		}
		priv := ed25519.PrivateKey(decoded)
		pub := priv.Public().(ed25519.PublicKey)
		return &Identity{
			DeviceID:   deriveDeviceID(pub),
			PublicKey:  pub,
			PrivateKey: priv,
		}, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("satellite: read %s: %w", IdentityKeyFileName, err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("satellite: generate Ed25519 keypair: %w", err)
	}

	encoded := []byte(base64.StdEncoding.EncodeToString(priv) + "\n")
	if err := fsutil.WriteFileAtomic(keyPath, encoded, 0o600); err != nil {
		return nil, fmt.Errorf("satellite: persist %s: %w", IdentityKeyFileName, err)
	}

	return &Identity{
		DeviceID:   deriveDeviceID(pub),
		PublicKey:  pub,
		PrivateKey: priv,
	}, nil
}

func deriveDeviceID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:16])
}
