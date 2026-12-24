//go:build linux || windows

package tray

import (
	"context"
	"log/slog"
	"sync"

	"github.com/gogpu/systray"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// Provider wraps pure-Go github.com/gogpu/systray on Linux (SNI D-Bus) and Windows (Shell_NotifyIconW),
// automatically falling back to headless logging when no GUI session bus is available.
type Provider struct {
	headless bool
	logger   *slog.Logger
	mu       sync.Mutex
	st       *systray.SystemTray
}

func New(headless bool, logger *slog.Logger) *Provider {
	if logger == nil {
		logger = slog.Default()
	}
	return &Provider{headless: headless, logger: logger}
}

func (p *Provider) Capability() providers.CapabilityInfo {
	if p.headless {
		return providers.CapabilityInfo{Available: false, Backend: "headless"}
	}
	return providers.CapabilityInfo{Available: true, Backend: "gogpu-systray-zero-cgo"}
}

func (p *Provider) Run(ctx context.Context, cb providers.TrayCallbacks) error {
	if p.headless {
		<-ctx.Done()
		return nil
	}
	st, err := systray.New(&systray.Options{ID: "cyberdeck"})
	if err != nil {
		p.logger.Info("system tray unavailable, falling back to headless mode", "reason", err.Error())
		<-ctx.Done()
		return nil
	}
	p.mu.Lock()
	p.st = st
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		if p.st == st {
			p.st = nil
		}
		p.mu.Unlock()
	}()

	menu := systray.NewMenu()
	menu.Add("Open Admin / Pair QR", func() {
		if cb.OnOpenAdmin != nil {
			go cb.OnOpenAdmin()
		}
	})
	menu.Add("Copy Pairing Code", func() {
		if cb.OnCopyPIN != nil {
			go cb.OnCopyPIN()
		}
	})
	menu.Add("Toggle Pause", func() {
		if cb.OnTogglePause != nil {
			go cb.OnTogglePause()
		}
	})
	menu.AddSeparator()
	menu.Add("Quit Cyberdeck", func() {
		if cb.OnQuit != nil {
			go cb.OnQuit()
		}
	})

	st.SetIcon(monochromeIconPNG()).SetTooltip("Cyberdeck").SetMenu(menu).Show()

	var removeOnce sync.Once
	remove := func() {
		removeOnce.Do(func() {
			st.Remove()
		})
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			st.Hide()
			remove()
		case <-done:
		}
	}()
	err = st.Run()
	close(done)
	remove()
	return err
}

func (p *Provider) SetStatus(status string) {
	p.mu.Lock()
	st := p.st
	p.mu.Unlock()
	if st != nil {
		st.SetTooltip("Cyberdeck — " + status)
	}
}
