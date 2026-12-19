//go:build windows

package windows

import (
	"context"
	"sync"

	"cyberdeck/internal/providers"
)

type winTrayProvider struct {
	mu     sync.Mutex
	status providers.TrayStatus
}

// NewTray returns a user-mode Windows tray status provider.
func NewTray() providers.TrayProvider {
	return &winTrayProvider{}
}

func (t *winTrayProvider) Name() string { return "windows-tray" }

func (t *winTrayProvider) Available() (bool, string) { return true, "" }

func (t *winTrayProvider) SetStatus(ctx context.Context, status providers.TrayStatus) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t.mu.Lock()
	t.status = status
	t.mu.Unlock()
	return nil
}
