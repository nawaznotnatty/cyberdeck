package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"cyberdeck/internal/domain"
	"cyberdeck/internal/infra/fsutil"
)

// backupTimeLayout is the UTC timestamp layout used for backup directory
// names. It sorts lexicographically in chronological order and avoids
// characters that are invalid in file names on Windows.
const backupTimeLayout = "20060102T150405.000000000Z"

// SetRetainedBackups sets the number of backup snapshots retained by the
// store and prunes older snapshots immediately. A retention of zero disables
// retention by removing every existing snapshot.
func (s *Store) SetRetainedBackups(n int) error {
	if n < 0 {
		return fmt.Errorf("store: retained backup count must not be negative: %d", n)
	}

	s.mutMu.Lock()
	defer s.mutMu.Unlock()

	s.mu.Lock()
	s.maxBackups = n
	s.mu.Unlock()

	return s.pruneBackups()
}

// ExportBackup copies the current state files into a new timestamped backup
// directory and prunes snapshots beyond the retention limit. It returns the
// path of the created backup directory.
func (s *Store) ExportBackup() (string, error) {
	// The mutation lock is held for the whole export so that the snapshot
	// cannot mix files from different generations of state.
	s.mutMu.Lock()
	defer s.mutMu.Unlock()

	s.mu.RLock()
	dir := s.dir
	s.mu.RUnlock()

	backupsRoot := filepath.Join(dir, backupsDirName)
	if err := os.MkdirAll(backupsRoot, 0o700); err != nil {
		return "", fmt.Errorf("store: create backups directory: %w", err)
	}
	if err := os.Chmod(backupsRoot, 0o700); err != nil {
		return "", fmt.Errorf("store: secure backups directory: %w", err)
	}

	target, err := createBackupDir(backupsRoot, time.Now().UTC())
	if err != nil {
		return "", err
	}

	for _, name := range []string{configFileName, deckFileName, pairingFileName} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", fmt.Errorf("store: read state file %s: %w", name, err)
		}
		if err := fsutil.WriteFileAtomic(filepath.Join(target, name), data, 0o600); err != nil {
			return "", fmt.Errorf("store: write backup %s: %w", name, err)
		}
	}

	if err := s.pruneBackups(); err != nil {
		return target, err
	}
	return target, nil
}

// ListBackups returns the paths of the stored backup directories sorted in
// chronological order.
func (s *Store) ListBackups() ([]string, error) {
	s.mu.RLock()
	dir := s.dir
	s.mu.RUnlock()

	backupsRoot := filepath.Join(dir, backupsDirName)
	entries, err := os.ReadDir(backupsRoot)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("store: read backups directory: %w", err)
	}

	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		paths = append(paths, filepath.Join(backupsRoot, entry.Name()))
	}
	sort.Strings(paths)
	return paths, nil
}

// RestoreBackup validates the backup at path and atomically restores the
// state files it contains into the live state directory.
func (s *Store) RestoreBackup(path string) error {
	if path == "" {
		return errors.New("store: backup path is empty")
	}

	s.mutMu.Lock()
	defer s.mutMu.Unlock()

	s.mu.RLock()
	dir := s.dir
	s.mu.RUnlock()

	target, err := resolveBackupPath(dir, path)
	if err != nil {
		return err
	}

	restored, err := validateBackup(target)
	if err != nil {
		return err
	}
	if len(restored) == 0 {
		return fmt.Errorf("store: backup %s contains no known state files", target)
	}

	for _, file := range restored {
		if err := fsutil.WriteFileAtomic(filepath.Join(dir, file.name), file.data, 0o600); err != nil {
			return fmt.Errorf("store: restore %s: %w", file.name, err)
		}
	}

	if err := s.reload(); err != nil {
		return err
	}

	s.broadcast(Delta{Kind: DeltaConfig})
	s.broadcast(Delta{Kind: DeltaDeck})
	s.broadcast(Delta{Kind: DeltaDevices})
	return nil
}

// backupFile is a validated state file inside a backup directory.
type backupFile struct {
	name string
	data []byte
}

// validateBackup parses every known state file in the backup directory and
// returns the validated payloads. Malformed content is rejected before any
// live state file is modified.
func validateBackup(dir string) ([]backupFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("store: read backup directory: %w", err)
	}

	known := map[string]bool{
		configFileName:  true,
		deckFileName:    true,
		pairingFileName: true,
	}

	files := make([]backupFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !known[entry.Name()] {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("store: read backup file %s: %w", entry.Name(), err)
		}
		if err := validateStateFile(entry.Name(), data); err != nil {
			return nil, err
		}
		files = append(files, backupFile{name: entry.Name(), data: data})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	return files, nil
}

func validateStateFile(name string, data []byte) error {
	switch name {
	case configFileName:
		var config Config
		if err := json.Unmarshal(data, &config); err != nil {
			return fmt.Errorf("store: decode backup %s: %w", name, err)
		}
		return validateConfig(config)
	case deckFileName:
		var deck domain.Deck
		if err := json.Unmarshal(data, &deck); err != nil {
			return fmt.Errorf("store: decode backup %s: %w", name, err)
		}
		return nil
	case pairingFileName:
		var devices map[string]domain.Device
		if err := json.Unmarshal(data, &devices); err != nil {
			return fmt.Errorf("store: decode backup %s: %w", name, err)
		}
		return nil
	default:
		return fmt.Errorf("store: unknown state file %q", name)
	}
}

// resolveBackupPath accepts either an absolute/relative path to a backup
// directory or the name of a backup stored under the store's backups root.
func resolveBackupPath(dir, path string) (string, error) {
	info, err := os.Stat(path)
	if err == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("store: backup path %s is not a directory", path)
		}
		return path, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("store: stat backup path: %w", err)
	}

	candidate := filepath.Join(dir, backupsDirName, path)
	info, err = os.Stat(candidate)
	if err != nil {
		return "", fmt.Errorf("store: backup %s not found: %w", path, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("store: backup path %s is not a directory", candidate)
	}
	return candidate, nil
}

// pruneBackups removes the oldest snapshots beyond the retention limit.
func (s *Store) pruneBackups() error {
	s.mu.RLock()
	dir := s.dir
	limit := s.maxBackups
	s.mu.RUnlock()

	backupsRoot := filepath.Join(dir, backupsDirName)
	entries, err := os.ReadDir(backupsRoot)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("store: read backups directory: %w", err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)

	if len(names) <= limit {
		return nil
	}
	for _, name := range names[:len(names)-limit] {
		if err := os.RemoveAll(filepath.Join(backupsRoot, name)); err != nil {
			return fmt.Errorf("store: prune backup %s: %w", name, err)
		}
	}
	return nil
}

// createBackupDir allocates a unique timestamped directory under root. The
// timestamp is advanced by one nanosecond on collision so that backup names
// always sort chronologically.
func createBackupDir(root string, now time.Time) (string, error) {
	stamp := now.UTC()
	for attempt := 0; attempt < 1000; attempt++ {
		target := filepath.Join(root, stamp.Format(backupTimeLayout))
		err := os.Mkdir(target, 0o700)
		if err == nil {
			return target, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("store: create backup directory: %w", err)
		}
		stamp = stamp.Add(time.Nanosecond)
	}
	return "", errors.New("store: unable to allocate unique backup directory")
}
