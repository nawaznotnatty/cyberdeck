package feeds

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func runGitTestCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func TestReadGitStatusTempRepo(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}

	dir := t.TempDir()
	runGitTestCmd(t, dir, "init", "-b", "main")
	runGitTestCmd(t, dir, "config", "user.email", "test@cyberdeck.local")
	runGitTestCmd(t, dir, "config", "user.name", "Cyberdeck Test")

	mainFile := filepath.Join(dir, "app.txt")
	if err := os.WriteFile(mainFile, []byte("line1\nline2\n"), 0o600); err != nil {
		t.Fatalf("write app.txt: %v", err)
	}
	runGitTestCmd(t, dir, "add", "app.txt")
	runGitTestCmd(t, dir, "commit", "-m", "initial commit")

	clean := ReadGitStatus(context.Background(), dir)
	if !clean.Available {
		t.Fatalf("expected clean git status available, got err=%q", clean.Error)
	}
	if clean.Branch != "main" {
		t.Fatalf("branch = %q, want main", clean.Branch)
	}
	if clean.LastCommit == "" || clean.LastSubject != "initial commit" {
		t.Fatalf("unexpected commit info: %+v", clean)
	}
	if clean.DirtyFiles != 0 || clean.Insertions != 0 || clean.Deletions != 0 {
		t.Fatalf("expected clean repo, got %+v", clean)
	}

	// Modify tracked file (+2 insertions, -1 deletion), stage a second file (+3 insertions), and add untracked file.
	if err := os.WriteFile(mainFile, []byte("line1\nline2_mod\nline3\n"), 0o600); err != nil {
		t.Fatalf("modify app.txt: %v", err)
	}
	stagedFile := filepath.Join(dir, "staged.txt")
	if err := os.WriteFile(stagedFile, []byte("a\nb\nc\n"), 0o600); err != nil {
		t.Fatalf("write staged.txt: %v", err)
	}
	runGitTestCmd(t, dir, "add", "staged.txt")
	untrackedFile := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(untrackedFile, []byte("untracked\n"), 0o600); err != nil {
		t.Fatalf("write notes.txt: %v", err)
	}

	dirty := ReadGitStatus(context.Background(), dir)
	if !dirty.Available {
		t.Fatalf("expected dirty git status available, got err=%q", dirty.Error)
	}
	if dirty.Branch != "main" {
		t.Fatalf("dirty branch = %q, want main", dirty.Branch)
	}
	if dirty.DirtyFiles != 3 || dirty.StagedFiles != 1 || dirty.Untracked != 1 {
		t.Fatalf("counts = (dirty=%d, staged=%d, untracked=%d), want (3, 1, 1)", dirty.DirtyFiles, dirty.StagedFiles, dirty.Untracked)
	}
	if dirty.Insertions != 5 || dirty.Deletions != 1 {
		t.Fatalf("churn = (+%d/-%d), want (+5/-1)", dirty.Insertions, dirty.Deletions)
	}
}

func TestReadGitStatusNonRepo(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}

	dir := t.TempDir()
	st := ReadGitStatus(context.Background(), dir)
	if st.Available {
		t.Fatalf("expected non-repo Available=false, got %+v", st)
	}
	if st.Error == "" {
		t.Fatal("expected non-repo error message")
	}
}

func TestParseGitPorcelainHeaderAheadBehind(t *testing.T) {
	t.Parallel()
	var st GitStatus
	parseGitPorcelain("## feat/tui...origin/feat/tui [ahead 3, behind 2]\nM  a.go\n M b.go\n?? c.go\n", &st)
	if st.Branch != "feat/tui" || st.Upstream != "origin/feat/tui" {
		t.Fatalf("branch/upstream = %q / %q", st.Branch, st.Upstream)
	}
	if st.Ahead != 3 || st.Behind != 2 {
		t.Fatalf("ahead/behind = %d/%d, want 3/2", st.Ahead, st.Behind)
	}
	if st.DirtyFiles != 3 || st.StagedFiles != 1 || st.Untracked != 1 {
		t.Fatalf("file counts = %+v", st)
	}
}

func TestSanitizedGitEnvAndErrorSanitization(t *testing.T) {
	t.Parallel()
	env := sanitizedGitEnv([]string{
		"PATH=/usr/bin",
		"GIT_DIR=/evil/.git",
		"GIT_EXTERNAL_DIFF=/evil/diff.sh",
		"GIT_CONFIG_PARAMETERS='core.fsmonitor=true'",
		"LC_ALL=en_US.UTF-8",
	})
	seen := make(map[string]string)
	for _, kv := range env {
		for i := 0; i < len(kv); i++ {
			if kv[i] == '=' {
				seen[kv[:i]] = kv[i+1:]
				break
			}
		}
	}
	for _, stripped := range []string{"GIT_DIR", "GIT_EXTERNAL_DIFF", "GIT_CONFIG_PARAMETERS"} {
		if _, ok := seen[stripped]; ok {
			t.Errorf("expected %s to be stripped", stripped)
		}
	}
	want := map[string]string{
		"GIT_OPTIONAL_LOCKS":     "0",
		"GIT_CONFIG_NOSYSTEM":    "1",
		"GIT_TERMINAL_PROMPT":    "0",
		"GIT_NO_REPLACE_OBJECTS": "1",
		"LC_ALL":                 "C",
	}
	for k, v := range want {
		if seen[k] != v {
			t.Errorf("env[%s] = %q, want %q", k, seen[k], v)
		}
	}

	sanitized := sanitizeGitError("fatal: not a git repository: /secret/home/repo\nmore", "/secret/home/repo")
	if sanitized != "fatal: not a git repository: <repo> more" {
		t.Fatalf("unexpected sanitized error: %q", sanitized)
	}
}
