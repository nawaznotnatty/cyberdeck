//go:build !windows

package fsutil

import (
	"errors"
	"fmt"
	"os"
)

// syncDir fsyncs a directory handle so the rename is durable. Not possible on
// Windows (FlushFileBuffers is unsupported on directory handles), hence the
// build-tagged stub in sync_windows.go.
func syncDir(dir string) error {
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
