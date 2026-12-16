//go:build windows

package fsutil

// syncDir is a no-op on Windows: FlushFileBuffers cannot be called on a
// directory handle, so directory-entry durability relies on the NTFS journal.
func syncDir(_ string) error {
	return nil
}
