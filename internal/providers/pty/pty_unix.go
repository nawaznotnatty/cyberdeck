//go:build !windows

package pty

import (
	"context"
	"os"
	"os/exec"
	"syscall"

	creackpty "github.com/creack/pty"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// Provider spawns POSIX pseudo-terminals via /dev/ptmx (github.com/creack/pty, zero CGO).
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	_, err := os.Stat("/dev/ptmx")
	return providers.CapabilityInfo{Available: err == nil, Backend: "posix-ptmx"}
}

type unixSession struct {
	ptmx *os.File
	cmd  *exec.Cmd
}

func (p *Provider) Start(ctx context.Context, shell string, cols, rows uint16) (providers.PTYSession, error) {
	if shell == "" {
		shell = os.Getenv("SHELL")
	}
	if shell == "" {
		shell = "/bin/sh"
	}
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}
	cmd := exec.CommandContext(ctx, shell)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	f, err := creackpty.StartWithSize(cmd, &creackpty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return nil, err
	}
	return &unixSession{ptmx: f, cmd: cmd}, nil
}

func (s *unixSession) Read(p []byte) (int, error)  { return s.ptmx.Read(p) }
func (s *unixSession) Write(p []byte) (int, error) { return s.ptmx.Write(p) }

func (s *unixSession) Resize(cols, rows uint16) error {
	return creackpty.Setsize(s.ptmx, &creackpty.Winsize{Cols: cols, Rows: rows})
}

func (s *unixSession) Close() error {
	// Guarantee child process-tree cleanup on client disconnect.
	if s.cmd != nil && s.cmd.Process != nil {
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGTERM)
		_ = s.cmd.Process.Kill()
	}
	err := s.ptmx.Close()
	if s.cmd != nil {
		_ = s.cmd.Wait()
	}
	return err
}
