package transport

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
)

const (
	// MaxFirmwareBytes caps locally staged TRMNL OTA firmware binaries at 16 MiB.
	MaxFirmwareBytes int64 = 16 << 20
	firmwareManifest       = "manifest.json"
)

var (
	ErrFirmwareInvalidVersion   = errors.New("firmware version is required")
	ErrFirmwareInvalidFilename  = errors.New("invalid firmware filename: must end in .bin or .ota")
	ErrFirmwareTooLarge         = errors.New("firmware binary exceeds 16 MiB limit")
	ErrFirmwareEmpty            = errors.New("firmware binary is empty")
	ErrFirmwareChecksumMismatch = errors.New("firmware sha256 checksum mismatch")
	ErrFirmwareNotFound         = errors.New("firmware release not found")
)

// FirmwareRelease describes a locally staged TRMNL OTA firmware binary and flags.
type FirmwareRelease struct {
	Version        string    `json:"version"`
	Filename       string    `json:"filename"`
	Size           int64     `json:"size"`
	SHA256         string    `json:"sha256"`
	UpdateFirmware bool      `json:"updateFirmware"`
	ResetFirmware  bool      `json:"resetFirmware"`
	UploadedAt     time.Time `json:"uploadedAt"`
}

// FirmwareDisplayMetadata carries TRMNL /api/v1/display OTA response fields.
type FirmwareDisplayMetadata struct {
	UpdateFirmware  bool   `json:"update_firmware"`
	ResetFirmware   bool   `json:"reset_firmware"`
	FirmwareURL     string `json:"firmware_url,omitempty"`
	FirmwareVersion string `json:"firmware_version,omitempty"`
	FirmwareSHA256  string `json:"firmware_sha256,omitempty"`
	FirmwareSize    int64  `json:"firmware_size,omitempty"`
}

// FirmwareStore manages locally uploaded TRMNL OTA firmware binaries inside a sandboxed directory.
type FirmwareStore struct {
	mu      sync.RWMutex
	dir     string
	sandbox fsutil.SandboxDir
	logger  *slog.Logger
	release *FirmwareRelease
}

// NewFirmwareStore initializes a sandboxed firmware store under <stateDir>/firmware and loads persisted state.
func NewFirmwareStore(stateDir string, logger *slog.Logger) (*FirmwareStore, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, errors.New("state directory is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	fwDir := filepath.Join(stateDir, "firmware")
	if err := os.MkdirAll(fwDir, 0o700); err != nil {
		return nil, fmt.Errorf("create firmware dir: %w", err)
	}
	s := &FirmwareStore{
		dir:     fwDir,
		sandbox: fsutil.NewSandboxDir(fwDir),
		logger:  logger,
	}
	if err := s.Load(); err != nil {
		return nil, err
	}
	return s, nil
}

// Dir returns the firmware storage directory.
func (s *FirmwareStore) Dir() string {
	return s.dir
}

// Load reads manifest.json and verifies the referenced firmware binary's existence, size, and SHA-256.
// Missing or mismatched binaries clear update_firmware / discard the broken release state.
func (s *FirmwareStore) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	manifestPath, err := s.sandbox.ResolveRead(firmwareManifest)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.release = nil
			return nil
		}
		s.logger.Warn("discarding unreadable firmware manifest", "error", err)
		s.discardBrokenLocked()
		return nil
	}

	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.release = nil
			return nil
		}
		s.logger.Warn("failed reading firmware manifest", "error", err)
		s.discardBrokenLocked()
		return nil
	}

	var rel FirmwareRelease
	if err := json.Unmarshal(raw, &rel); err != nil {
		s.logger.Warn("discarding corrupt firmware manifest", "error", err)
		s.discardBrokenLocked()
		return nil
	}

	if rel.Filename != "" || rel.UpdateFirmware {
		if err := s.verifyReleaseBinary(rel); err != nil {
			s.logger.Warn("discarding invalid firmware release on load", "filename", rel.Filename, "error", err)
			s.discardBrokenLocked()
			return nil
		}
	}

	s.release = &rel
	return nil
}

func (s *FirmwareStore) discardBrokenLocked() {
	s.release = nil
	if mp, err := s.sandbox.ResolveRead(firmwareManifest); err == nil {
		_ = os.Remove(mp)
	}
}

func (s *FirmwareStore) verifyReleaseBinary(rel FirmwareRelease) error {
	if strings.TrimSpace(rel.Version) == "" {
		return ErrFirmwareInvalidVersion
	}
	if _, err := validateFirmwareFilename(rel.Filename); err != nil {
		return err
	}
	if rel.Size <= 0 || rel.Size > MaxFirmwareBytes {
		return ErrFirmwareTooLarge
	}
	if len(strings.TrimSpace(rel.SHA256)) != 64 {
		return ErrFirmwareChecksumMismatch
	}
	binPath, err := s.sandbox.ResolveRead(rel.Filename)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFirmwareNotFound, err)
	}
	fi, err := os.Stat(binPath)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFirmwareNotFound, err)
	}
	if fi.Size() != rel.Size {
		return fmt.Errorf("%w: size mismatch", ErrFirmwareChecksumMismatch)
	}
	actualSHA, err := hashFileSHA256(binPath, MaxFirmwareBytes)
	if err != nil {
		return err
	}
	wantSHA := strings.ToLower(strings.TrimSpace(rel.SHA256))
	if subtle.ConstantTimeCompare([]byte(actualSHA), []byte(wantSHA)) != 1 {
		return ErrFirmwareChecksumMismatch
	}
	return nil
}

// SaveUpload validates, checksum-verifies, and atomically persists a locally supplied firmware binary.
func (s *FirmwareStore) SaveUpload(
	filename string,
	version string,
	expectedSHA256 string,
	updateFirmware bool,
	resetFirmware bool,
	data []byte,
) (FirmwareRelease, error) {
	ver := strings.TrimSpace(version)
	if ver == "" {
		return FirmwareRelease{}, ErrFirmwareInvalidVersion
	}
	cleanName, err := validateFirmwareFilename(filename)
	if err != nil {
		return FirmwareRelease{}, err
	}
	if len(data) == 0 {
		return FirmwareRelease{}, ErrFirmwareEmpty
	}
	if int64(len(data)) > MaxFirmwareBytes {
		return FirmwareRelease{}, ErrFirmwareTooLarge
	}

	sum := sha256.Sum256(data)
	actualSHA := hex.EncodeToString(sum[:])

	if exp := strings.ToLower(strings.TrimSpace(expectedSHA256)); exp != "" {
		if len(exp) != len(actualSHA) || subtle.ConstantTimeCompare([]byte(actualSHA), []byte(exp)) != 1 {
			return FirmwareRelease{}, ErrFirmwareChecksumMismatch
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	prevFilename := ""
	if s.release != nil {
		prevFilename = s.release.Filename
	}

	// Stage under a unique filename when colliding with prevFilename so an active download
	// of prevFilename is never overwritten in place before manifest.json commits atomically.
	targetName := cleanName
	if prevFilename != "" && targetName == prevFilename {
		ext := filepath.Ext(cleanName)
		stem := strings.TrimSuffix(cleanName, ext)
		var rnd [4]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return FirmwareRelease{}, fmt.Errorf("generate firmware filename suffix: %w", err)
		}
		targetName = fmt.Sprintf("%s-%s%s", stem, hex.EncodeToString(rnd[:]), ext)
	}

	savedName, info, err := s.sandbox.WriteAtomic(targetName, data, 0o600)
	if err != nil {
		return FirmwareRelease{}, fmt.Errorf("write firmware binary: %w", err)
	}

	rel := FirmwareRelease{
		Version:        ver,
		Filename:       savedName,
		Size:           info.Size(),
		SHA256:         actualSHA,
		UpdateFirmware: updateFirmware,
		ResetFirmware:  resetFirmware,
		UploadedAt:     time.Now().UTC(),
	}
	manifestBytes, err := json.MarshalIndent(rel, "", "  ")
	if err != nil {
		if savedName != prevFilename {
			if p, rErr := s.sandbox.ResolveRead(savedName); rErr == nil {
				_ = os.Remove(p)
			}
		}
		return FirmwareRelease{}, fmt.Errorf("encode firmware manifest: %w", err)
	}
	if _, _, err := s.sandbox.WriteAtomic(firmwareManifest, manifestBytes, 0o600); err != nil {
		if savedName != prevFilename {
			if p, rErr := s.sandbox.ResolveRead(savedName); rErr == nil {
				_ = os.Remove(p)
			}
		}
		return FirmwareRelease{}, fmt.Errorf("write firmware manifest: %w", err)
	}

	s.release = &rel

	// Remove prior binary only after atomic persistence of both new binary and manifest succeeds.
	if prevFilename != "" && prevFilename != savedName {
		if oldPath, rErr := s.sandbox.ResolveRead(prevFilename); rErr == nil {
			_ = os.Remove(oldPath)
		}
	}

	return rel, nil
}

// SetState updates OTA firmware flags and optionally updates the advertised version string.
func (s *FirmwareStore) SetState(updateFirmware, resetFirmware bool, version string) (FirmwareRelease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var next FirmwareRelease
	if s.release != nil {
		next = *s.release
	} else if updateFirmware {
		return FirmwareRelease{}, ErrFirmwareNotFound
	}

	if v := strings.TrimSpace(version); v != "" {
		next.Version = v
	}

	if updateFirmware {
		if err := s.verifyReleaseBinary(next); err != nil {
			return FirmwareRelease{}, err
		}
	}

	next.UpdateFirmware = updateFirmware
	next.ResetFirmware = resetFirmware

	manifestBytes, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return FirmwareRelease{}, fmt.Errorf("encode firmware manifest: %w", err)
	}
	if _, _, err := s.sandbox.WriteAtomic(firmwareManifest, manifestBytes, 0o600); err != nil {
		return FirmwareRelease{}, fmt.Errorf("write firmware manifest: %w", err)
	}

	s.release = &next
	return next, nil
}

// Delete removes any stored firmware binary and manifest and clears all OTA flags.
func (s *FirmwareStore) Delete() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.release != nil && s.release.Filename != "" {
		if p, err := s.sandbox.ResolveRead(s.release.Filename); err == nil {
			if remErr := os.Remove(p); remErr != nil && !errors.Is(remErr, os.ErrNotExist) {
				return remErr
			}
		}
	}
	if mp, err := s.sandbox.ResolveRead(firmwareManifest); err == nil {
		if remErr := os.Remove(mp); remErr != nil && !errors.Is(remErr, os.ErrNotExist) {
			return remErr
		}
	}
	s.release = nil
	return nil
}

// Clear aliases Delete for callers clearing staged firmware state.
func (s *FirmwareStore) Clear() error {
	return s.Delete()
}

// Release returns a copy of the active firmware release if configured.
func (s *FirmwareStore) Release() (FirmwareRelease, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.release == nil {
		return FirmwareRelease{}, false
	}
	return *s.release, true
}

// Status returns whether firmware state is configured along with a copy of the release pointer for JSON serialization.
func (s *FirmwareStore) Status() (bool, *FirmwareRelease) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.release == nil {
		return false, nil
	}
	cp := *s.release
	return true, &cp
}

// ResolveBinary validates name against the sandbox and active release, verifies on-disk integrity
// without holding the read lock during hashing, and optionally checks expectedSHA256 in constant time.
func (s *FirmwareStore) ResolveBinary(name, expectedSHA256 string) (string, FirmwareRelease, error) {
	s.mu.RLock()
	if s.release == nil || s.release.Filename == "" {
		s.mu.RUnlock()
		return "", FirmwareRelease{}, ErrFirmwareNotFound
	}
	rel := *s.release
	s.mu.RUnlock()

	clean, err := fsutil.SanitizeName(strings.TrimSpace(name), 180)
	if err != nil || clean != rel.Filename {
		return "", FirmwareRelease{}, ErrFirmwareNotFound
	}
	if err := s.verifyReleaseBinary(rel); err != nil {
		return "", FirmwareRelease{}, err
	}
	binPath, err := s.sandbox.ResolveRead(clean)
	if err != nil {
		return "", FirmwareRelease{}, ErrFirmwareNotFound
	}
	if exp := strings.ToLower(strings.TrimSpace(expectedSHA256)); exp != "" {
		if len(exp) != len(rel.SHA256) || subtle.ConstantTimeCompare([]byte(rel.SHA256), []byte(exp)) != 1 {
			return "", rel, ErrFirmwareChecksumMismatch
		}
	}
	return binPath, rel, nil
}

// DisplayMetadata computes TRMNL /api/v1/display OTA fields for the given client firmware version.
func (s *FirmwareStore) DisplayMetadata(clientVersion string) FirmwareDisplayMetadata {
	if s == nil {
		return FirmwareDisplayMetadata{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.release == nil {
		return FirmwareDisplayMetadata{}
	}
	meta := FirmwareDisplayMetadata{
		ResetFirmware: s.release.ResetFirmware,
	}
	clientVer := strings.TrimSpace(clientVersion)
	if s.release.UpdateFirmware && s.release.Filename != "" && (clientVer == "" || clientVer != s.release.Version) {
		meta.UpdateFirmware = true
		meta.FirmwareURL = "/api/v1/display/firmware/" + url.PathEscape(s.release.Filename)
		meta.FirmwareVersion = s.release.Version
		meta.FirmwareSHA256 = s.release.SHA256
		meta.FirmwareSize = s.release.Size
	}
	return meta
}

// ApplyDisplayMetadata populates OTA metadata onto a DisplayResponse for clientVersion.
func (s *FirmwareStore) ApplyDisplayMetadata(resp *DisplayResponse, clientVersion string) {
	if resp == nil || s == nil {
		return
	}
	meta := s.DisplayMetadata(clientVersion)
	resp.ResetFirmware = meta.ResetFirmware
	resp.UpdateFirmware = meta.UpdateFirmware
	resp.FirmwareURL = meta.FirmwareURL
	resp.FirmwareVersion = meta.FirmwareVersion
	resp.FirmwareSHA256 = meta.FirmwareSHA256
	resp.FirmwareSize = meta.FirmwareSize
}

func validateFirmwareFilename(name string) (string, error) {
	clean, err := fsutil.SanitizeName(strings.TrimSpace(name), 180)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrFirmwareInvalidFilename, err)
	}
	ext := strings.ToLower(filepath.Ext(clean))
	if ext != ".bin" && ext != ".ota" {
		return "", ErrFirmwareInvalidFilename
	}
	return clean, nil
}

func hashFileSHA256(path string, maxBytes int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxBytes+1))
	if err != nil {
		return "", err
	}
	if n > maxBytes {
		return "", ErrFirmwareTooLarge
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
