package main

import (
	"context"
	"fmt"

	"cyberdeck/internal/providers"
	"cyberdeck/internal/providers/fallback"
)

// fillMissingProviders guarantees every slot in ProviderRegistry is populated
// with a non-nil implementation, degrading gracefully via fallback providers
// per ADR 0006.
func fillMissingProviders(reg *providers.ProviderRegistry, reason string) *providers.ProviderRegistry {
	fb := fallback.NewRegistry(reason)
	if reg == nil {
		return fb
	}
	if reg.Telemetry == nil {
		reg.Telemetry = fb.Telemetry
	}
	if reg.Audio == nil {
		reg.Audio = fb.Audio
	}
	if reg.Media == nil {
		reg.Media = fb.Media
	}
	if reg.Input == nil {
		reg.Input = fb.Input
	}
	if reg.Mirror == nil {
		reg.Mirror = fb.Mirror
	}
	if reg.PTY == nil {
		reg.PTY = fb.PTY
	}
	if reg.WindowMgr == nil {
		reg.WindowMgr = fb.WindowMgr
	}
	if reg.Feeds == nil {
		reg.Feeds = fb.Feeds
	}
	if reg.Ops == nil {
		reg.Ops = fb.Ops
	}
	if reg.Tray == nil {
		reg.Tray = fb.Tray
	}
	return reg
}

// providerActionDispatcher bridges engine.ActionDispatcher to the host's
// allowlisted OpsProvider.
type providerActionDispatcher struct {
	ops providers.OpsProvider
}

func (d *providerActionDispatcher) Dispatch(ctx context.Context, action string, params map[string]interface{}) error {
	if d == nil || d.ops == nil {
		return fmt.Errorf("ops provider unavailable")
	}
	_, err := d.ops.ExecuteAction(ctx, action, params)
	return err
}
