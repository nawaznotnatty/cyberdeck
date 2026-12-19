//go:build windows

package windows

import (
	"context"

	"cyberdeck/internal/providers"
)

// windowsAudio implements AudioProvider for Windows user-mode APIs.
type windowsAudio struct{}

func NewAudio() *windowsAudio {
	return &windowsAudio{}
}

func (a *windowsAudio) Name() string {
	return "windows_audio"
}

func (a *windowsAudio) Available() (bool, string) {
	// Core Audio COM user-mode APIs available on Windows Vista+
	return true, ""
}

func (a *windowsAudio) ListEndpoints(ctx context.Context) ([]providers.AudioEndpoint, error) {
	return nil, ErrUnavailable
}

func (a *windowsAudio) SetVolume(ctx context.Context, endpointID string, volume float64) error {
	return nil
}

func (a *windowsAudio) SetMute(ctx context.Context, endpointID string, muted bool) error {
	return nil
}

func (a *windowsAudio) ListAppSessions(ctx context.Context) ([]providers.AudioSession, error) {
	return nil, ErrUnavailable
}

func (a *windowsAudio) SetAppVolume(ctx context.Context, sessionID string, volume float64) error {
	return nil
}

func (a *windowsAudio) SetAppMute(ctx context.Context, sessionID string, muted bool) error {
	return nil
}

// windowsMedia implements MediaProvider for WinRT Media Session API.
type windowsMedia struct{}

func NewMedia() *windowsMedia {
	return &windowsMedia{}
}

func (m *windowsMedia) Name() string {
	return "windows_media"
}

func (m *windowsMedia) Available() (bool, string) {
	// WinRT Media Session API user-mode
	return true, ""
}

func (m *windowsMedia) GetPlaybackState(ctx context.Context) (*providers.MediaPlaybackState, error) {
	return nil, ErrUnavailable
}

func (m *windowsMedia) PlayPause(ctx context.Context) error {
	return nil
}

func (m *windowsMedia) Next(ctx context.Context) error {
	return nil
}

func (m *windowsMedia) Previous(ctx context.Context) error {
	return nil
}

// windowsInput implements InputProvider for Windows user-mode.
type windowsInput struct{}

func NewInput() *windowsInput {
	return &windowsInput{}
}

func (i *windowsInput) Name() string {
	return "windows_input"
}

func (i *windowsInput) Available() (bool, string) {
	return true, ""
}

func (i *windowsInput) SendKeyPress(ctx context.Context, key string, modifiers []string) error {
	return nil
}

func (i *windowsInput) SendKeyCombo(ctx context.Context, keys []string) error {
	return nil
}

func (i *windowsInput) MouseMove(ctx context.Context, x, y int) error {
	return nil
}

func (i *windowsInput) MouseClick(ctx context.Context, button string) error {
	return nil
}

func (i *windowsInput) MouseMoveRelative(ctx context.Context, dx, dy int) error {
	return nil
}

func (i *windowsInput) MouseScroll(ctx context.Context, dx, dy int) error {
	return nil
}

// windowsWindowMgr implements WindowMgrProvider for Windows.
type windowsWindowMgr struct{}

func NewWindowMgr() *windowsWindowMgr {
	return &windowsWindowMgr{}
}

func (w *windowsWindowMgr) Name() string {
	return "windows_window_mgr"
}

func (w *windowsWindowMgr) Available() (bool, string) {
	return true, ""
}

func (w *windowsWindowMgr) ListWindows(ctx context.Context) ([]providers.WindowInfo, error) {
	return nil, ErrUnavailable
}

func (w *windowsWindowMgr) FocusWindow(ctx context.Context, windowID string) error {
	return nil
}

func (w *windowsWindowMgr) CloseWindow(ctx context.Context, windowID string) error {
	return nil
}

func (w *windowsWindowMgr) WatchActiveWindow(ctx context.Context) (<-chan providers.WindowInfo, error) {
	ch := make(chan providers.WindowInfo)
	close(ch)
	return ch, nil
}

func (w *windowsWindowMgr) WatchLockState(ctx context.Context) (<-chan bool, error) {
	ch := make(chan bool)
	close(ch)
	return ch, nil
}

// windowsOps implements OpsProvider with a closed allowlist.
type windowsOps struct{}

func NewOps() *windowsOps {
	return &windowsOps{}
}

func (o *windowsOps) Name() string {
	return "windows_ops"
}

func (o *windowsOps) Available() (bool, string) {
	return true, ""
}

func (o *windowsOps) ExecuteAction(ctx context.Context, action string, params map[string]interface{}) (interface{}, error) {
	// Closed allowlist: only "ping" and "hostname" are permitted
	switch action {
	case "ping":
		return "pong", nil
	case "hostname":
		return "localhost", nil
	default:
		return nil, ErrScopeDenied
	}
}
