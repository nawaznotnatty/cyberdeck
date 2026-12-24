package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteFileAtomicAndPerm(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "sub", "state.json")
	if err := WriteFileAtomic(path, []byte("v1"), 0o600); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if err := WriteFileAtomic(path, []byte("v2"), 0o600); err != nil {
		t.Fatalf("second write: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "v2" {
		t.Fatalf("unexpected content=%q err=%v", got, err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected perm 0600, got %o", fi.Mode().Perm())
	}
}

func TestSandboxDirSymlinkedRootAndTraversalGuards(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	realRoot := filepath.Join(base, "real")
	if err := os.MkdirAll(realRoot, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	linkRoot := filepath.Join(base, "link")
	if err := os.Symlink(realRoot, linkRoot); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	sb := NewSandboxDir(linkRoot)
	name, info, err := sb.WriteAtomic("note.txt", []byte("hello"), 0o600)
	if err != nil || name != "note.txt" || info.Size() != 5 {
		t.Fatalf("WriteAtomic failed: name=%q info=%v err=%v", name, info, err)
	}
	resolved, err := sb.ResolveRead("note.txt")
	if err != nil {
		t.Fatalf("ResolveRead on symlinked root failed: %v", err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(realRoot, "note.txt"))
	if resolved != want {
		t.Fatalf("resolved=%q want=%q", resolved, want)
	}

	// Reject traversal, dotfiles, and symlink targets inside root.
	for _, bad := range []string{"", ".", "..", "../secret", "a/b", ".hidden", "foo\x00bar"} {
		if _, err := sb.ResolveRead(bad); err == nil {
			t.Fatalf("expected ResolveRead(%q) to fail", bad)
		}
		if _, _, err := sb.WriteAtomic(bad, []byte("x"), 0o600); err == nil {
			t.Fatalf("expected WriteAtomic(%q) to fail", bad)
		}
	}
	outside := filepath.Join(base, "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(realRoot, "escape.txt")); err != nil {
		t.Fatalf("symlink escape: %v", err)
	}
	if _, err := sb.ResolveRead("escape.txt"); err == nil {
		t.Fatal("expected symlink read to fail")
	}
	if _, _, err := sb.WriteAtomic("escape.txt", []byte("overwrite"), 0o600); err == nil {
		t.Fatal("expected symlink overwrite to fail")
	}
}
