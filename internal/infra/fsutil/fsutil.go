// Package fsutil provides crash-safe atomic file persistence and symlink-safe directory sandboxing.
package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// WriteFileAtomic persists data safely using temp file -> chmod -> fsync -> close -> atomic rename -> best-effort dir fsync.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".cyberdeck-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	// Best-effort directory fsync for crash durability on Unix.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	keep = true
	return nil
}

// SanitizeName rejects empty/overlong names, path separators, traversal sequences, NUL bytes, and dotfiles.
func SanitizeName(name string, maxLen int) (string, error) {
	if maxLen <= 0 {
		maxLen = 180
	}
	if name == "" || len(name) > maxLen {
		return "", errors.New("invalid filename length")
	}
	if strings.ContainsAny(name, `/\:`+"\x00") || name == "." || name == ".." || strings.Contains(name, "..") || strings.HasPrefix(name, ".") {
		return "", errors.New("path traversal or dotfile rejected")
	}
	base := filepath.Base(name)
	if base != name {
		return "", errors.New("invalid filename")
	}
	return base, nil
}

// SandboxDir confines single-level file reads and atomic writes to a canonicalized root directory.
type SandboxDir struct {
	root string
}

// NewSandboxDir wraps root for traversal- and symlink-escape-safe file operations.
func NewSandboxDir(root string) SandboxDir {
	return SandboxDir{root: root}
}

func (d SandboxDir) canonicalRoot() (string, error) {
	abs, err := filepath.Abs(d.root)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	return resolved, nil
}

// ResolveRead validates name, rejects symlinks and directories, and returns the canonical path inside root.
func (d SandboxDir) ResolveRead(name string) (string, error) {
	clean, err := SanitizeName(name, 180)
	if err != nil {
		return "", err
	}
	root, err := d.canonicalRoot()
	if err != nil {
		return "", err
	}
	target := filepath.Join(root, clean)
	fi, err := os.Lstat(target)
	if err != nil {
		return "", err
	}
	if fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() {
		return "", errors.New("disallowed file type")
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(resolved, root+string(os.PathSeparator)) {
		return "", errors.New("symlink escaped sandbox root")
	}
	return resolved, nil
}

// WriteAtomic validates name, rejects existing symlink targets, and atomically writes data inside root.
func (d SandboxDir) WriteAtomic(name string, data []byte, perm os.FileMode) (string, os.FileInfo, error) {
	clean, err := SanitizeName(name, 180)
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(d.root, 0o700); err != nil {
		return "", nil, err
	}
	root, err := d.canonicalRoot()
	if err != nil {
		return "", nil, err
	}
	target := filepath.Join(root, clean)
	if !strings.HasPrefix(target, root+string(os.PathSeparator)) {
		return "", nil, errors.New("sandbox root escape rejected")
	}
	if fi, err := os.Lstat(target); err == nil && (fi.Mode()&os.ModeSymlink != 0 || fi.IsDir()) {
		return "", nil, errors.New("disallowed target file type")
	}
	if err := WriteFileAtomic(target, data, perm); err != nil {
		return "", nil, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", nil, err
	}
	return clean, info, nil
}
