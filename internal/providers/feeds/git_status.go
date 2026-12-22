package feeds

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const gitCmdTimeout = 1500 * time.Millisecond

// GitStatus holds a read-only summary of a local Git repository's branch, churn, and HEAD commit.
type GitStatus struct {
	Available   bool      `json:"available"`
	Repo        string    `json:"repo"`
	Branch      string    `json:"branch"`
	Upstream    string    `json:"upstream,omitempty"`
	Ahead       int       `json:"ahead"`
	Behind      int       `json:"behind"`
	DirtyFiles  int       `json:"dirtyFiles"`
	StagedFiles int       `json:"stagedFiles"`
	Untracked   int       `json:"untracked"`
	Insertions  int       `json:"insertions"`
	Deletions   int       `json:"deletions"`
	LastCommit  string    `json:"lastCommit,omitempty"`
	LastSubject string    `json:"lastSubject,omitempty"`
	UpdatedAt   time.Time `json:"updatedAt"`
	Error       string    `json:"error,omitempty"`
}

// ReadGitStatus inspects repoDir strictly read-only with GIT_OPTIONAL_LOCKS=0 and a 1.5s timeout.
func ReadGitStatus(ctx context.Context, repoDir string) GitStatus {
	if ctx == nil {
		ctx = context.Background()
	}
	dir := strings.TrimSpace(repoDir)
	if dir == "" {
		dir = "."
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		absDir = dir
	}
	now := time.Now().UTC()
	out := GitStatus{
		Repo:      filepath.Base(absDir),
		UpdatedAt: now,
	}

	gCtx, cancel := context.WithTimeout(ctx, gitCmdTimeout)
	defer cancel()

	statusOut, err := runGitReadOnly(gCtx, absDir, "status", "--porcelain=v1", "-b")
	if err != nil {
		out.Error = err.Error()
		return out
	}

	out.Available = true
	parseGitPorcelain(statusOut, &out)

	if diffOut, err := runGitReadOnly(gCtx, absDir, "diff", "--numstat"); err == nil {
		ins, del := parseGitNumstat(diffOut)
		out.Insertions += ins
		out.Deletions += del
	}
	if cachedOut, err := runGitReadOnly(gCtx, absDir, "diff", "--cached", "--numstat"); err == nil {
		ins, del := parseGitNumstat(cachedOut)
		out.Insertions += ins
		out.Deletions += del
	}
	if logOut, err := runGitReadOnly(gCtx, absDir, "log", "-1", "--format=%h%x1f%s"); err == nil {
		trimmed := strings.TrimSpace(logOut)
		if trimmed != "" {
			if idx := strings.IndexByte(trimmed, '\x1f'); idx >= 0 {
				out.LastCommit = strings.TrimSpace(trimmed[:idx])
				out.LastSubject = strings.TrimSpace(trimmed[idx+1:])
			} else {
				out.LastCommit = trimmed
			}
		}
	}
	return out
}

func runGitReadOnly(ctx context.Context, dir string, args ...string) (string, error) {
	fullArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", &gitReadError{msg: msg, err: err}
		}
		return "", err
	}
	return stdout.String(), nil
}

type gitReadError struct {
	msg string
	err error
}

func (e *gitReadError) Error() string { return e.msg }
func (e *gitReadError) Unwrap() error { return e.err }

func parseGitPorcelain(raw string, out *GitStatus) {
	lines := strings.Split(strings.TrimRight(raw, "\r\n"), "\n")
	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			parseGitBranchHeader(strings.TrimPrefix(line, "## "), out)
			continue
		}
		if len(line) < 2 {
			continue
		}
		x := line[0]
		y := line[1]
		if x == '?' && y == '?' {
			out.Untracked++
			out.DirtyFiles++
			continue
		}
		out.DirtyFiles++
		if x != ' ' {
			out.StagedFiles++
		}
		_ = y
	}
}

func parseGitBranchHeader(header string, out *GitStatus) {
	if strings.HasPrefix(header, "No commits yet on ") {
		out.Branch = strings.TrimSpace(strings.TrimPrefix(header, "No commits yet on "))
		return
	}
	if strings.HasPrefix(header, "Initial commit on ") {
		out.Branch = strings.TrimSpace(strings.TrimPrefix(header, "Initial commit on "))
		return
	}
	if strings.HasPrefix(header, "HEAD (no branch)") {
		out.Branch = "HEAD"
		return
	}

	branchPart := header
	if idx := strings.LastIndex(header, " ["); idx >= 0 && strings.HasSuffix(header, "]") {
		stats := header[idx+2 : len(header)-1]
		branchPart = header[:idx]
		for _, tok := range strings.Split(stats, ",") {
			tok = strings.TrimSpace(tok)
			if strings.HasPrefix(tok, "ahead ") {
				if n, err := strconv.Atoi(strings.TrimPrefix(tok, "ahead ")); err == nil {
					out.Ahead = n
				}
			} else if strings.HasPrefix(tok, "behind ") {
				if n, err := strconv.Atoi(strings.TrimPrefix(tok, "behind ")); err == nil {
					out.Behind = n
				}
			}
		}
	}

	if dots := strings.Index(branchPart, "..."); dots >= 0 {
		out.Branch = strings.TrimSpace(branchPart[:dots])
		out.Upstream = strings.TrimSpace(branchPart[dots+3:])
	} else {
		out.Branch = strings.TrimSpace(branchPart)
	}
}

func parseGitNumstat(raw string) (ins, del int) {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) < 2 {
			continue
		}
		if n, err := strconv.Atoi(fields[0]); err == nil {
			ins += n
		}
		if n, err := strconv.Atoi(fields[1]); err == nil {
			del += n
		}
	}
	return ins, del
}
