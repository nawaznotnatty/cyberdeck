package feeds

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileDropSandboxAndTraversalPrevention(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p, err := New(Config{DropDir: dir})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Reject path traversal, separators, and dotfiles.
	for _, bad := range []string{"../evil.txt", "a/b.txt", `a\b.txt`, "..", ".", ".htaccess", "foo..bar", "x\x00y"} {
		if _, err := p.SaveFile(bad, []byte("x")); err == nil {
			t.Errorf("expected SaveFile(%q) to fail", bad)
		}
		if _, err := p.OpenFilePath(bad); err == nil {
			t.Errorf("expected OpenFilePath(%q) to fail", bad)
		}
	}

	// Accept safe filename and round-trip.
	entry, err := p.SaveFile("report.txt", []byte("hello cyberdeck"))
	if err != nil {
		t.Fatalf("SaveFile valid: %v", err)
	}
	if entry.Name != "report.txt" || entry.Size != 15 {
		t.Fatalf("unexpected entry: %+v", entry)
	}
	resolved, err := p.OpenFilePath("report.txt")
	if err != nil {
		t.Fatalf("OpenFilePath valid: %v", err)
	}
	got, err := os.ReadFile(resolved)
	if err != nil || string(got) != "hello cyberdeck" {
		t.Fatalf("read back failed: %q err=%v", string(got), err)
	}

	// Symlink escape inside drop dir must be rejected.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("secret"), 0o600)
	_ = os.Symlink(outside, filepath.Join(dir, "link.txt"))
	if _, err := p.OpenFilePath("link.txt"); err == nil {
		t.Fatal("expected symlink escape to be rejected")
	}
}
