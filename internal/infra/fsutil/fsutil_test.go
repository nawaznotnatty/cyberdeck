package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteFileAtomicRoundTripAndDirectorySync(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	want := []byte(`{"version":1}`)

	if err := WriteFileAtomic(path, want, 0o600); err != nil {
		t.Fatalf("WriteFileAtomic returned error: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("content mismatch: got %q, want %q", got, want)
	}
}

func TestWriteFileAtomicUsesExactPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.key")

	if err := WriteFileAtomic(path, []byte("secret"), 0o600); err != nil {
		t.Fatalf("WriteFileAtomic returned error: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat returned error: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("permission mismatch: got %o, want %o", got, 0o600)
	}
}

func TestWriteFileAtomicMissingDirectoryLeavesNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "missing", "state.json")

	if err := WriteFileAtomic(path, []byte("data"), 0o600); err == nil {
		t.Fatal("WriteFileAtomic expected error for missing directory, got nil")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir returned error: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no temp files, found %d entries", len(entries))
	}
}

func TestWriteFileAtomicFailurePreservesExistingTarget(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("read-only directory write protection is not reliable in this environment")
	}

	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")
	original := []byte("original")
	if err := os.WriteFile(target, original, 0o600); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("Chmod returned error: %v", err)
	}
	defer func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Errorf("restoring directory permissions returned error: %v", err)
		}
	}()

	if err := WriteFileAtomic(target, []byte("replacement"), 0o600); err == nil {
		t.Fatal("WriteFileAtomic expected error in read-only directory, got nil")
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	if string(got) != string(original) {
		t.Fatalf("existing target was modified: got %q, want %q", got, original)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir returned error: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected only the pre-existing target, found %d entries", len(entries))
	}
}

func TestEnsurePrivateFileExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "launch.secret")
	if err := os.WriteFile(path, []byte("secret"), 0o644); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}

	if err := EnsurePrivateFile(path); err != nil {
		t.Fatalf("EnsurePrivateFile returned error: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat returned error: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("permission mismatch: got %o, want %o", got, 0o600)
	}
}

func TestEnsurePrivateFileMissing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "launch.secret")

	if err := EnsurePrivateFile(path); err != nil {
		t.Fatalf("EnsurePrivateFile returned error: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat returned error: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("permission mismatch: got %o, want %o", got, 0o600)
	}
	if info.Size() != 0 {
		t.Fatalf("expected empty file, got size %d", info.Size())
	}
}
