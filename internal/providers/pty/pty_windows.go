//go:build windows

package pty

import (
	"context"
	"syscall"

	"github.com/charmbracelet/x/conpty"
	"github.com/cyberdeck-app/cyberdeck/internal/providers"
)

// Provider spawns Windows ConPTY pseudo-terminals via pure-Go github.com/charmbracelet/x/conpty.
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "windows-conpty"}
}

type winSession struct {
	cpty   *conpty.ConPty
	handle uintptr
}

func (p *Provider) Start(ctx context.Context, shell string, cols, rows uint16) (providers.PTYSession, error) {
	_ = ctx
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
	return &winSession{cpty: c, handle: handle}, nil
}

func (s *winSession) Read(p []byte) (int, error)     { return s.cpty.Read(p) }
func (s *winSession) Write(p []byte) (int, error)    { return s.cpty.Write(p) }
func (s *winSession) Resize(cols, rows uint16) error { return s.cpty.Resize(int(cols), int(rows)) }

func (s *winSession) Close() error {
	if s.handle != 0 {
		_ = syscall.TerminateProcess(syscall.Handle(s.handle), 0)
		_ = syscall.CloseHandle(syscall.Handle(s.handle))
	}
	return s.cpty.Close()
}
