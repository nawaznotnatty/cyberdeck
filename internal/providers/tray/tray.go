//go:build linux || windows

package tray

import (
	"context"
	"log/slog"

	"github.com/gogpu/systray"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// Provider wraps pure-Go github.com/gogpu/systray on Linux (SNI D-Bus) and Windows (Shell_NotifyIconW),
// automatically falling back to headless logging when no GUI session bus is available.
type Provider struct {
	headless bool
	logger   *slog.Logger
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
	p.st = st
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
	defer st.Remove()

	go func() {
		<-ctx.Done()
		st.Hide()
		st.Remove()
	}()
	return st.Run()
}

func (p *Provider) SetStatus(status string) {
	if p.st != nil {
		p.st.SetTooltip("Cyberdeck — " + status)
	}
}
