//go:build linux

package media

import (
	"context"
	"fmt"
	"strings"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/godbus/dbus/v5"
)

// Provider talks directly to Linux MPRIS media players over D-Bus (godbus/dbus/v5, zero CGO).
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	conn, err := dbus.SessionBus()
	if err != nil {
		return providers.CapabilityInfo{Available: false, Backend: "dbus-mpris", Detail: err.Error()}
	}
	_ = conn
	return providers.CapabilityInfo{Available: true, Backend: "dbus-mpris"}
}

func firstPlayer(conn *dbus.Conn) (string, error) {
	var names []string
	err := conn.BusObject().Call("org.freedesktop.DBus.ListNames", 0).Store(&names)
	if err != nil {
		return "", err
	}
	for _, n := range names {
		if strings.HasPrefix(n, "org.mpris.MediaPlayer2.") {
			return n, nil
		}
	}
	return "", fmt.Errorf("no active MPRIS media player")
}

func (p *Provider) State(ctx context.Context) (providers.MediaState, error) {
	_ = ctx
	conn, err := dbus.SessionBus()
	if err != nil {
		return providers.MediaState{Status: "Stopped"}, err
	}
	player, err := firstPlayer(conn)
	if err != nil {
		return providers.MediaState{Status: "Stopped"}, nil
	}
	obj := conn.Object(player, "/org/mpris/MediaPlayer2")
	st := providers.MediaState{
		Player: strings.TrimPrefix(player, "org.mpris.MediaPlayer2."),
		Status: "Stopped",
	}
	if v, err := obj.GetProperty("org.mpris.MediaPlayer2.Player.PlaybackStatus"); err == nil {
		if s, ok := v.Value().(string); ok {
			st.Status = s
		}
	}
	if v, err := obj.GetProperty("org.mpris.MediaPlayer2.Player.Metadata"); err == nil {
		if meta, ok := v.Value().(map[string]dbus.Variant); ok {
			if t, ok := meta["xesam:title"]; ok {
				st.Title, _ = t.Value().(string)
			}
			if a, ok := meta["xesam:artist"]; ok {
				if arr, ok := a.Value().([]string); ok && len(arr) > 0 {
					st.Artist = strings.Join(arr, ", ")
				}
			}
			if al, ok := meta["xesam:album"]; ok {
				st.Album, _ = al.Value().(string)
			}
			if art, ok := meta["mpris:artUrl"]; ok {
				st.ArtURL, _ = art.Value().(string)
			}
			if l, ok := meta["mpris:length"]; ok {
				if us, ok := l.Value().(int64); ok {
					st.DurationSec = float64(us) / 1e6
				}
			}
		}
	}
	if v, err := obj.GetProperty("org.mpris.MediaPlayer2.Player.Position"); err == nil {
		if us, ok := v.Value().(int64); ok {
			st.PositionSec = float64(us) / 1e6
		}
	}
	return st, nil
}

func (p *Provider) Command(ctx context.Context, cmd string, value float64) error {
	_ = ctx
	conn, err := dbus.SessionBus()
	if err != nil {
		return err
	}
	player, err := firstPlayer(conn)
	if err != nil {
		return err
	}
	obj := conn.Object(player, "/org/mpris/MediaPlayer2")
	switch cmd {
	case "Play", "Pause", "PlayPause", "Next", "Previous", "Stop":
		return obj.Call("org.mpris.MediaPlayer2.Player."+cmd, 0).Err
	case "Seek":
		offsetUs := int64(value * 1e6)
		return obj.Call("org.mpris.MediaPlayer2.Player.Seek", 0, offsetUs).Err
	default:
		return fmt.Errorf("unsupported media command: %q", cmd)
	}
}
