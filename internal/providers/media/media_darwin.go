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
	script := `if application "Spotify" is running then
  tell application "Spotify" to return "Spotify|" & (player state as string) & "|" & name of current track & "|" & artist of current track & "|" & (player position as string)
else if application "Music" is running then
  tell application "Music" to return "Music|" & (player state as string) & "|" & name of current track & "|" & artist of current track & "|" & (player position as string)
end if`
	out, err := exec.CommandContext(ctx, "osascript", "-e", script).Output()
	if err != nil {
		return providers.MediaState{Status: "Stopped"}, nil
	}
	parts := strings.SplitN(strings.TrimSpace(string(out)), "|", 5)
	if len(parts) < 4 {
		return providers.MediaState{Status: "Stopped"}, nil
	}
	return providers.MediaState{
		Player: parts[0],
		Status: capitalizeWord(parts[1]),
		Title:  parts[2],
		Artist: parts[3],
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
	var action string
	switch cmd {
	case "PlayPause":
		action = "playpause"
	case "Play":
		action = "play"
	case "Pause":
		action = "pause"
	case "Next":
		action = "next track"
	case "Previous":
		action = "previous track"
	case "Stop":
		action = "stop"
	case "Seek":
		action = fmt.Sprintf("set player position to ((player position) + (%g))", value)
	default:
		return fmt.Errorf("unsupported command: %q", cmd)
	}
	script := fmt.Sprintf(`if application "Spotify" is running then
  tell application "Spotify" to %s
else if application "Music" is running then
  tell application "Music" to %s
end if`, action, action)
	return exec.CommandContext(ctx, "osascript", "-e", script).Run()
}
