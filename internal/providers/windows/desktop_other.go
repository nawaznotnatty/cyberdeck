//go:build !windows

package windows

import (
	"context"

	"cyberdeck/internal/providers"
)

var (
	errUnavailable = ErrUnavailable
	errScopeDenied = ErrScopeDenied
)

// stubAudio implements AudioProvider for non-Windows.
type stubAudio struct{}

func NewAudio() *stubAudio { return &stubAudio{} }

func (a *stubAudio) Name() string { return "windows_audio" }

func (a *stubAudio) Available() (bool, string) { return false, "unsupported_os" }

func (a *stubAudio) ListEndpoints(ctx context.Context) ([]providers.AudioEndpoint, error) {
	return nil, errUnavailable
}

func (a *stubAudio) SetVolume(ctx context.Context, endpointID string, volume float64) error {
	return errUnavailable
}

func (a *stubAudio) SetMute(ctx context.Context, endpointID string, muted bool) error {
	return errUnavailable
}

func (a *stubAudio) ListAppSessions(ctx context.Context) ([]providers.AudioSession, error) {
	return nil, errUnavailable
}

func (a *stubAudio) SetAppVolume(ctx context.Context, sessionID string, volume float64) error {
	return errUnavailable
}

func (a *stubAudio) SetAppMute(ctx context.Context, sessionID string, muted bool) error {
	return errUnavailable
}

// stubMedia implements MediaProvider for non-Windows.
type stubMedia struct{}

func NewMedia() *stubMedia { return &stubMedia{} }

func (m *stubMedia) Name() string { return "windows_media" }

func (m *stubMedia) Available() (bool, string) { return false, "unsupported_os" }

func (m *stubMedia) GetPlaybackState(ctx context.Context) (*providers.MediaPlaybackState, error) {
	return nil, errUnavailable
}

func (m *stubMedia) PlayPause(ctx context.Context) error { return errUnavailable }

func (m *stubMedia) Next(ctx context.Context) error { return errUnavailable }

func (m *stubMedia) Previous(ctx context.Context) error { return errUnavailable }

// stubInput implements InputProvider for non-Windows.
type stubInput struct{}

func NewInput() *stubInput { return &stubInput{} }

func (i *stubInput) Name() string { return "windows_input" }

func (i *stubInput) Available() (bool, string) { return false, "unsupported_os" }

func (i *stubInput) SendKeyPress(ctx context.Context, key string, modifiers []string) error {
	return errUnavailable
}

func (i *stubInput) SendKeyCombo(ctx context.Context, keys []string) error {
	return errUnavailable
}

func (i *stubInput) MouseMove(ctx context.Context, x, y int) error {
	return errUnavailable
}

func (i *stubInput) MouseClick(ctx context.Context, button string) error {
	return errUnavailable
}

func (i *stubInput) MouseMoveRelative(ctx context.Context, dx, dy int) error {
	return errUnavailable
}

func (i *stubInput) MouseScroll(ctx context.Context, dx, dy int) error {
	return errUnavailable
}

// stubWindowMgr implements WindowMgrProvider for non-Windows.
type stubWindowMgr struct{}

func NewWindowMgr() *stubWindowMgr { return &stubWindowMgr{} }

func (w *stubWindowMgr) Name() string { return "windows_window_mgr" }

func (w *stubWindowMgr) Available() (bool, string) { return false, "unsupported_os" }

func (w *stubWindowMgr) ListWindows(ctx context.Context) ([]providers.WindowInfo, error) {
	return nil, errUnavailable
}

func (w *stubWindowMgr) FocusWindow(ctx context.Context, windowID string) error {
	return errUnavailable
}

func (w *stubWindowMgr) CloseWindow(ctx context.Context, windowID string) error {
	return errUnavailable
}

func (w *stubWindowMgr) WatchActiveWindow(ctx context.Context) (<-chan providers.WindowInfo, error) {
	ch := make(chan providers.WindowInfo)
	close(ch)
	return ch, nil
}

func (w *stubWindowMgr) WatchLockState(ctx context.Context) (<-chan bool, error) {
	ch := make(chan bool)
	close(ch)
	return ch, nil
}

// stubOps implements OpsProvider for non-Windows.
type stubOps struct{}

func NewOps() *stubOps { return &stubOps{} }

func (o *stubOps) Name() string { return "windows_ops" }

func (o *stubOps) Available() (bool, string) { return false, "unsupported_os" }

func (o *stubOps) ExecuteAction(ctx context.Context, action string, params map[string]interface{}) (interface{}, error) {
	return nil, errScopeDenied
}

// stubTray implements TrayProvider for non-Windows.
type stubTray struct{}

func NewTray() *stubTray { return &stubTray{} }

func (t *stubTray) Name() string { return "windows_tray" }

func (t *stubTray) Available() (bool, string) { return false, "unsupported_os" }

func (t *stubTray) SetStatus(ctx context.Context, status providers.TrayStatus) error {
	return errUnavailable
}
