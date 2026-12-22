//go:build darwin

package media

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// Provider controls macOS Music/Spotify via osascript (zero CGO).
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	_, err := exec.LookPath("osascript")
	return providers.CapabilityInfo{Available: err == nil, Backend: "osascript-media"}
}

func (p *Provider) State(ctx context.Context) (providers.MediaState, error) {
	script := `if application "Spotify" is running then tell application "Spotify" to return (player state as string) & "|" & name of current track & "|" & artist of current track`
	out, err := exec.CommandContext(ctx, "osascript", "-e", script).Output()
	if err != nil {
		return providers.MediaState{Status: "Stopped"}, nil
	}
	parts := strings.SplitN(strings.TrimSpace(string(out)), "|", 3)
	if len(parts) < 3 {
		return providers.MediaState{Status: "Stopped"}, nil
	}
	return providers.MediaState{
		Player: "Spotify",
		Status: capitalizeWord(parts[0]),
		Title:  parts[1],
		Artist: parts[2],
	}, nil
}

func capitalizeWord(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + strings.ToLower(s[1:])
}

func (p *Provider) Command(ctx context.Context, cmd string, value float64) error {
	_ = value
	var apple string
	switch cmd {
	case "PlayPause":
		apple = "playpause"
	case "Play":
		apple = "play"
	case "Pause":
		apple = "pause"
	case "Next":
		apple = "next track"
	case "Previous":
		apple = "previous track"
	default:
		return fmt.Errorf("unsupported command: %q", cmd)
	}
	return exec.CommandContext(ctx, "osascript", "-e", fmt.Sprintf(`tell application "Spotify" to %s`, apple)).Run()
}
