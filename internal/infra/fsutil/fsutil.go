// Package fsutil provides filesystem primitives for Cyberdeck's atomic
// persistence invariant.
package fsutil

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// WriteFileAtomic writes data to path atomically by writing a temporary file in
// the same directory, syncing it, renaming it over path, and then syncing the
// directory. On any error before the rename, the temporary file is removed.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) (err error) {
	dir := filepath.Dir(path)
	base := filepath.Base(path)

	file, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}
	tempPath := file.Name()

	cleanup := true
	defer func() {
		if !cleanup {
			return
		}
		if removeErr := os.Remove(tempPath); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove temporary file: %w", removeErr))
		}
	}()

	if _, err = file.Write(data); err != nil {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close temporary file: %w", closeErr))
		}
		return fmt.Errorf("write temporary file: %w", err)
	}
	if err = file.Sync(); err != nil {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close temporary file: %w", closeErr))
		}
		return fmt.Errorf("sync temporary file: %w", err)
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("close temporary file: %w", err)
	}
	if err = os.Chmod(tempPath, perm); err != nil {
		return fmt.Errorf("chmod temporary file: %w", err)
	}
	if err = os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("rename temporary file: %w", err)
	}
	cleanup = false

	dirFile, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open directory for sync: %w", err)
	}
	if err = dirFile.Sync(); err != nil {
		if closeErr := dirFile.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close directory: %w", closeErr))
		}
		return fmt.Errorf("sync directory: %w", err)
	}
	if err = dirFile.Close(); err != nil {
		return fmt.Errorf("close directory: %w", err)
	}

	return nil
}

// EnsurePrivateFile makes path a 0600 file, creating it empty if it does not
// exist and tightening permissions if it already exists.
func EnsurePrivateFile(path string) error {
	info, err := os.Stat(path)
	if err == nil {
		if info.IsDir() {
			return fmt.Errorf("ensure private file: %s is a directory", path)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return fmt.Errorf("chmod existing file: %w", err)
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stat file: %w", err)
	}
	if err := WriteFileAtomic(path, nil, 0o600); err != nil {
		return fmt.Errorf("create private file: %w", err)
	}
	return nil
}
