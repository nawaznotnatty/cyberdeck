//go:build windows

package pty

import (
	"context"
	"sync"
	"syscall"

	"github.com/charmbracelet/x/conpty"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

const ptyWinWaitTimeoutMs = 200

// Provider spawns Windows ConPTY pseudo-terminals via pure-Go github.com/charmbracelet/x/conpty.
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "windows-conpty"}
}

type winSession struct {
	mu       sync.Mutex
	cpty     *conpty.ConPty
	handle   uintptr
	done     chan struct{}
	once     sync.Once
	closeErr error
}

func (p *Provider) Start(ctx context.Context, shell string, cols, rows uint16) (providers.PTYSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if shell == "" {
		shell = "powershell.exe"
	}
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}
	c, err := conpty.New(int(cols), int(rows), 0)
	if err != nil {
		return nil, err
	}
	_, handle, err := c.Spawn(shell, nil, &syscall.ProcAttr{})
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	s := &winSession{
		cpty:   c,
		handle: handle,
		done:   make(chan struct{}),
	}
	if ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				_ = s.Close()
			case <-s.done:
			}
		}()
	}
	return s, nil
}

func (s *winSession) Read(p []byte) (int, error)     { return s.cpty.Read(p) }
func (s *winSession) Write(p []byte) (int, error)    { return s.cpty.Write(p) }
func (s *winSession) Resize(cols, rows uint16) error { return s.cpty.Resize(int(cols), int(rows)) }

func (s *winSession) Close() error {
	s.once.Do(func() {
		close(s.done)
		s.mu.Lock()
		h := s.handle
		s.handle = 0
		s.mu.Unlock()

		var firstErr error
		if h != 0 {
			if err := syscall.TerminateProcess(syscall.Handle(h), 0); err != nil && firstErr == nil {
				firstErr = err
			}
			_, _ = syscall.WaitForSingleObject(syscall.Handle(h), ptyWinWaitTimeoutMs)
			if err := syscall.CloseHandle(syscall.Handle(h)); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if s.cpty != nil {
			if err := s.cpty.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		s.closeErr = firstErr
	})
	return s.closeErr
}
