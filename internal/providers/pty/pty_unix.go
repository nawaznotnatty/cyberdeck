//go:build !windows

package pty

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	creackpty "github.com/creack/pty"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

const (
	ptyTermWaitTimeout = 200 * time.Millisecond
	ptyCancelWaitDelay = 300 * time.Millisecond
)

// Provider spawns POSIX pseudo-terminals via /dev/ptmx (github.com/creack/pty, zero CGO).
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	_, err := os.Stat("/dev/ptmx")
	return providers.CapabilityInfo{Available: err == nil, Backend: "posix-ptmx"}
}

type unixSession struct {
	ptmx     *os.File
	cmd      *exec.Cmd
	once     sync.Once
	closeErr error
}

func (p *Provider) Start(ctx context.Context, shell string, cols, rows uint16) (providers.PTYSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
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
	cmd.WaitDelay = ptyCancelWaitDelay
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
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
	s.once.Do(func() {
		var pid int
		if s.cmd != nil && s.cmd.Process != nil {
			pid = s.cmd.Process.Pid
			_ = syscall.Kill(-pid, syscall.SIGTERM)
		}
		if s.ptmx != nil {
			s.closeErr = s.ptmx.Close()
		}
		if s.cmd != nil && s.cmd.Process != nil {
			waitCh := make(chan struct{})
			go func() {
				_ = s.cmd.Wait()
				close(waitCh)
			}()
			timer := time.NewTimer(ptyTermWaitTimeout)
			select {
			case <-waitCh:
				timer.Stop()
			case <-timer.C:
				_ = syscall.Kill(-pid, syscall.SIGKILL)
				<-waitCh
			}
		}
	})
	return s.closeErr
}
