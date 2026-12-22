//go:build windows

package media

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// Provider queries Windows SMTC (GlobalSystemMediaTransportControls) via zero-CGO PowerShell WinRT bridge.
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	_, err := exec.LookPath("powershell")
	return providers.CapabilityInfo{Available: err == nil, Backend: "winrt-smtc-bridge"}
}

func (p *Provider) State(ctx context.Context) (providers.MediaState, error) {
	script := `Add-Type -AssemblyName System.Runtime.WindowsRuntime; $m = [Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager,Windows.Media.Control,ContentType=WindowsRuntime]::RequestAsync().GetAwaiter().GetResult(); $s = $m.GetCurrentSession(); if ($null -eq $s) { '{}' } else { $i = $s.TryGetMediaPropertiesAsync().GetAwaiter().GetResult(); $p = $s.GetPlaybackInfo(); @{title=$i.Title;artist=$i.Artist;album=$i.AlbumTitle;status=$p.PlaybackStatus.ToString()} | ConvertTo-Json -Compress }`
	out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command", script).Output()
	if err != nil {
		return providers.MediaState{Status: "Stopped"}, nil
	}
	var st providers.MediaState
	if err := json.Unmarshal(out, &st); err != nil {
		return providers.MediaState{Status: "Stopped"}, nil
	}
	if st.Status == "" {
		st.Status = "Stopped"
	}
	return st, nil
}

func (p *Provider) Command(ctx context.Context, cmd string, value float64) error {
	_ = value
	var method string
	switch cmd {
	case "Play":
		method = "TryPlayAsync"
	case "Pause":
		method = "TryPauseAsync"
	case "PlayPause":
		method = "TryTogglePlayPauseAsync"
	case "Next":
		method = "TrySkipNextAsync"
	case "Previous":
		method = "TrySkipPreviousAsync"
	case "Stop":
		method = "TryStopAsync"
	default:
		return fmt.Errorf("unsupported media command: %q", cmd)
	}
	script := fmt.Sprintf(`Add-Type -AssemblyName System.Runtime.WindowsRuntime; $m = [Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager,Windows.Media.Control,ContentType=WindowsRuntime]::RequestAsync().GetAwaiter().GetResult(); $s = $m.GetCurrentSession(); if ($null -ne $s) { $s.%s().GetAwaiter().GetResult() | Out-Null }`, method)
	return exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command", strings.TrimSpace(script)).Run()
}
