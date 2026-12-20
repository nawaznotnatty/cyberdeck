package feeds

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/cyberdeck-app/cyberdeck/internal/providers"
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

func TestRunMacroAndServiceProbes(t *testing.T) {
	t.Parallel()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("tcp listen: %v", err)
	}
	defer ln.Close()

	p, err := New(Config{
		DropDir: t.TempDir(),
		Services: []ServiceProbe{
			{Name: "HTTP OK", Target: ts.URL},
			{Name: "TCP OK", Target: "tcp://" + ln.Addr().String()},
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, sp := range p.cfg.Services {
		st := p.probeService(context.Background(), sp)
		if !st.Up {
			t.Errorf("expected probe %s (%s) up, got %+v", sp.Name, sp.Target, st)
		}
	}
	if _, err := p.RunMacro(context.Background(), providers.MacroAction{}); err == nil {
		t.Fatal("expected empty macro command to fail")
	}
	out, err := p.RunMacro(context.Background(), providers.MacroAction{Command: "echo", Args: []string{"safe-arg"}})
	if err != nil || out != "safe-arg" {
		t.Fatalf("RunMacro got %q err=%v", out, err)
	}
}
