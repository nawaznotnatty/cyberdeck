package fallback

import (
	"context"
	"fmt"
	"time"

	"cyberdeck/internal/providers"
)

// unavailableError returns a consistent error for unavailable providers.
func unavailableError(reason string) error {
	return fmt.Errorf("provider unavailable: %s", reason)
}

// baseUnavailable implements common provider methods for unavailable providers.
type baseUnavailable struct {
	name   string
	reason string
}

func (b *baseUnavailable) Available() (bool, string) {
	return false, b.reason
}

// unavailableTelemetry implements TelemetryProvider when unavailable.
type unavailableTelemetry struct{ baseUnavailable }

func (u *unavailableTelemetry) Name() string { return "unavailable_telemetry" }

func (u *unavailableTelemetry) GetSnapshot(ctx context.Context) (*providers.TelemetrySnapshot, error) {
	return nil, unavailableError(u.reason)
}

func (u *unavailableTelemetry) StreamDeltas(ctx context.Context, interval time.Duration) (<-chan providers.TelemetrySnapshot, error) {
	return nil, unavailableError(u.reason)
}

func (u *unavailableTelemetry) Subscribe(channel string) error {
	return unavailableError(u.reason)
}

func (u *unavailableTelemetry) Unsubscribe(channel string) error {
	return unavailableError(u.reason)
}

// unavailableAudio implements AudioProvider when unavailable.
type unavailableAudio struct{ baseUnavailable }

func (u *unavailableAudio) Name() string { return "unavailable_audio" }

func (u *unavailableAudio) ListEndpoints(ctx context.Context) ([]providers.AudioEndpoint, error) {
	return nil, unavailableError(u.reason)
}

func (u *unavailableAudio) SetVolume(ctx context.Context, endpointID string, volume float64) error {
	return unavailableError(u.reason)
}

func (u *unavailableAudio) SetMute(ctx context.Context, endpointID string, muted bool) error {
	return unavailableError(u.reason)
}

func (u *unavailableAudio) ListAppSessions(ctx context.Context) ([]providers.AudioSession, error) {
	return nil, unavailableError(u.reason)
}

func (u *unavailableAudio) SetAppVolume(ctx context.Context, sessionID string, volume float64) error {
	return unavailableError(u.reason)
}

func (u *unavailableAudio) SetAppMute(ctx context.Context, sessionID string, muted bool) error {
	return unavailableError(u.reason)
}

// unavailableMedia implements MediaProvider when unavailable.
type unavailableMedia struct{ baseUnavailable }

func (u *unavailableMedia) Name() string { return "unavailable_media" }

func (u *unavailableMedia) GetPlaybackState(ctx context.Context) (*providers.MediaPlaybackState, error) {
	return nil, unavailableError(u.reason)
}

func (u *unavailableMedia) PlayPause(ctx context.Context) error {
	return unavailableError(u.reason)
}

func (u *unavailableMedia) Next(ctx context.Context) error {
	return unavailableError(u.reason)
}

func (u *unavailableMedia) Previous(ctx context.Context) error {
	return unavailableError(u.reason)
}

// unavailableInput implements InputProvider when unavailable.
type unavailableInput struct{ baseUnavailable }

func (u *unavailableInput) Name() string { return "unavailable_input" }

func (u *unavailableInput) SendKeyPress(ctx context.Context, key string, modifiers []string) error {
	return unavailableError(u.reason)
}

func (u *unavailableInput) SendKeyCombo(ctx context.Context, keys []string) error {
	return unavailableError(u.reason)
}

func (u *unavailableInput) MouseMove(ctx context.Context, x, y int) error {
	return unavailableError(u.reason)
}

func (u *unavailableInput) MouseClick(ctx context.Context, button string) error {
	return unavailableError(u.reason)
}

func (u *unavailableInput) MouseMoveRelative(ctx context.Context, dx, dy int) error {
	return unavailableError(u.reason)
}

func (u *unavailableInput) MouseScroll(ctx context.Context, dx, dy int) error {
	return unavailableError(u.reason)
}

// unavailableMirror implements MirrorProvider when unavailable.
type unavailableMirror struct{ baseUnavailable }

func (u *unavailableMirror) Name() string { return "unavailable_mirror" }

func (u *unavailableMirror) CaptureFrame(ctx context.Context, displayID string) ([]byte, error) {
	return nil, unavailableError(u.reason)
}

// unavailablePTYSession implements PTYSession when unavailable.
type unavailablePTYSession struct{ baseUnavailable }

func (u *unavailablePTYSession) Read(p []byte) (n int, err error) {
	return 0, unavailableError(u.reason)
}

func (u *unavailablePTYSession) Write(p []byte) (n int, err error) {
	return 0, unavailableError(u.reason)
}

func (u *unavailablePTYSession) Close() error {
	return unavailableError(u.reason)
}

func (u *unavailablePTYSession) Resize(cols, rows int) error {
	return unavailableError(u.reason)
}

// unavailablePTY implements PTYProvider when unavailable.
type unavailablePTY struct{ baseUnavailable }

func (u *unavailablePTY) Name() string { return "unavailable_pty" }

func (u *unavailablePTY) OpenSession(ctx context.Context, shell string, cols, rows int) (providers.PTYSession, error) {
	return nil, unavailableError(u.reason)
}

// unavailableWindowMgr implements WindowMgrProvider when unavailable.
type unavailableWindowMgr struct{ baseUnavailable }

func (u *unavailableWindowMgr) Name() string { return "unavailable_window_mgr" }

func (u *unavailableWindowMgr) ListWindows(ctx context.Context) ([]providers.WindowInfo, error) {
	return nil, unavailableError(u.reason)
}

func (u *unavailableWindowMgr) FocusWindow(ctx context.Context, windowID string) error {
	return unavailableError(u.reason)
}

func (u *unavailableWindowMgr) CloseWindow(ctx context.Context, windowID string) error {
	return unavailableError(u.reason)
}

func (u *unavailableWindowMgr) WatchActiveWindow(ctx context.Context) (<-chan providers.WindowInfo, error) {
	return nil, unavailableError(u.reason)
}

func (u *unavailableWindowMgr) WatchLockState(ctx context.Context) (<-chan bool, error) {
	return nil, unavailableError(u.reason)
}

// unavailableFeeds implements FeedsProvider when unavailable.
type unavailableFeeds struct{ baseUnavailable }

func (u *unavailableFeeds) Name() string { return "unavailable_feeds" }

func (u *unavailableFeeds) PollFeeds(ctx context.Context) ([]providers.FeedItem, error) {
	return nil, unavailableError(u.reason)
}

func (u *unavailableFeeds) Subscribe(ctx context.Context) (<-chan providers.FeedItem, error) {
	return nil, unavailableError(u.reason)
}

// unavailableOps implements OpsProvider when unavailable.
type unavailableOps struct{ baseUnavailable }

func (u *unavailableOps) Name() string { return "unavailable_ops" }

func (u *unavailableOps) ExecuteAction(ctx context.Context, action string, params map[string]interface{}) (interface{}, error) {
	return nil, unavailableError(u.reason)
}

// unavailableTray implements TrayProvider when unavailable.
type unavailableTray struct{ baseUnavailable }

func (u *unavailableTray) Name() string { return "unavailable_tray" }

func (u *unavailableTray) SetStatus(ctx context.Context, status providers.TrayStatus) error {
	return unavailableError(u.reason)
}

// NewRegistry creates a ProviderRegistry with unavailable implementations.
func NewRegistry(reason string) *providers.ProviderRegistry {
	base := baseUnavailable{reason: reason}
	return &providers.ProviderRegistry{
		Telemetry: &unavailableTelemetry{base},
		Audio:     &unavailableAudio{base},
		Media:     &unavailableMedia{base},
		Input:     &unavailableInput{base},
		Mirror:    &unavailableMirror{base},
		PTY:       &unavailablePTY{base},
		WindowMgr: &unavailableWindowMgr{base},
		Feeds:     &unavailableFeeds{base},
		Ops:       &unavailableOps{base},
		Tray:      &unavailableTray{base},
	}
}

// StreamDeltas implements a shared race-free ticker loop that sends snapshots
// and closes the channel promptly on ctx.Done().
func StreamDeltas(ctx context.Context, interval time.Duration, fetch func(context.Context) (*providers.TelemetrySnapshot, error)) (<-chan providers.TelemetrySnapshot, error) {
	ch := make(chan providers.TelemetrySnapshot)

	go func() {
		defer close(ch)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				snap, err := fetch(ctx)
				if err != nil {
					continue
				}
				select {
				case ch <- *snap:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	return ch, nil
}
