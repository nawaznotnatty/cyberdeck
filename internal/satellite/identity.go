package satellite

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"cyberdeck/internal/infra/fsutil"
)

const IdentityKeyFileName = "satellite.key"

type Identity struct {
	DeviceID   string
	PublicKey  ed25519.PublicKey
	PrivateKey ed25519.PrivateKey
}

func (i *Identity) PublicKeyBase64() string {
	return base64.StdEncoding.EncodeToString(i.PublicKey)
}

type identityFile struct {
	PublicKey  string `json:"public_key"`
	PrivateKey string `json:"private_key"`
	DeviceID   string `json:"device_id"`
}

func LoadOrCreateIdentity(dir string) (*Identity, error) {
	keyPath := filepath.Join(dir, IdentityKeyFileName)

	// Try to load existing identity
	if data, err := os.ReadFile(keyPath); err == nil {
		var idFile identityFile
		if err := json.Unmarshal(data, &idFile); err == nil {
			pubKey, err := base64.StdEncoding.DecodeString(idFile.PublicKey)
			if err != nil {
				return nil, fmt.Errorf("decode public key: %w", err)
			}
			privKey, err := base64.StdEncoding.DecodeString(idFile.PrivateKey)
			if err != nil {
				return nil, fmt.Errorf("decode private key: %w", err)
			}
			if len(pubKey) != ed25519.PublicKeySize || len(privKey) != ed25519.PrivateKeySize {
				return nil, fmt.Errorf("invalid key sizes")
			}
			return &Identity{
				DeviceID:   idFile.DeviceID,
				PublicKey:  ed25519.PublicKey(pubKey),
				PrivateKey: ed25519.PrivateKey(privKey),
			}, nil
		}
	}

	// Generate new identity
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate keypair: %w", err)
	}

	// DeviceID = hex SHA-256 prefix (first 16 bytes) of public key per ADR 0003
	hash := sha256Sum(pub)
	deviceID := hex.EncodeToString(hash[:16])

	id := &Identity{
		DeviceID:   deviceID,
		PublicKey:  pub,
		PrivateKey: priv,
	}

	// Persist atomically with 0600 permissions
	idFile := identityFile{
		PublicKey:  base64.StdEncoding.EncodeToString(pub),
		PrivateKey: base64.StdEncoding.EncodeToString(priv),
		DeviceID:   deviceID,
	}
	data, err := json.Marshal(idFile)
	if err != nil {
		return nil, fmt.Errorf("marshal identity: %w", err)
	}

	if err := fsutil.WriteFileAtomic(keyPath, data, 0o600); err != nil {
		return nil, fmt.Errorf("write identity file: %w", err)
	}

	return id, nil
}

// sha256Sum computes SHA-256 of data
func sha256Sum(data []byte) [32]byte {
	var sum [32]byte
	h := sha256.New()
	h.Write(data)
	copy(sum[:], h.Sum(nil))
	return sum
}
