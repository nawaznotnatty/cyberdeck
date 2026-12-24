//go:build darwin

package window

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

// Provider queries macOS frontmost app via osascript / NSWorkspace semantics (zero CGO).
type Provider struct{}

func New() *Provider { return &Provider{} }

func (p *Provider) Capability() providers.CapabilityInfo {
	_, err := exec.LookPath("osascript")
	return providers.CapabilityInfo{Available: err == nil, Backend: "osascript-nsworkspace"}
}

func (p *Provider) ActiveWindow(ctx context.Context) (providers.WindowInfo, error) {
	out, err := exec.CommandContext(ctx, "osascript", "-e", `tell application "System Events" to get name of first application process whose frontmost is true`).Output()
	if err != nil {
		return providers.WindowInfo{}, err
	}
	name := strings.TrimSpace(string(out))
	return providers.WindowInfo{AppID: name, Title: name}, nil
}

func (p *Provider) Watch(ctx context.Context, out chan<- providers.WindowEvent) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var last providers.WindowInfo
	for {
		if cur, err := p.ActiveWindow(ctx); err == nil && cur != last && (cur.AppID != "" || cur.Title != "") {
			last = cur
			select {
			case out <- providers.WindowEvent{Kind: "active_window", Window: cur}:
			case <-ctx.Done():
				return nil
			default:
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

var safeAppIDRE = regexp.MustCompile(`^[A-Za-z0-9._ -]{1,128}$`)

func (p *Provider) FocusWindow(ctx context.Context, appID string) error {
	if !safeAppIDRE.MatchString(appID) {
		return errors.New("invalid appID characters")
	}
	return exec.CommandContext(ctx, "osascript",
		"-e", "on run argv",
		"-e", "tell application (item 1 of argv) to activate",
		"-e", "end run",
		"--", appID,
	).Run()
}

func (p *Provider) CloseActive(ctx context.Context) error {
	return exec.CommandContext(ctx, "osascript", "-e", `tell application "System Events" to keystroke "w" using command down`).Run()
}

func (p *Provider) SwitchWorkspace(ctx context.Context, target string) error {
	_ = ctx
	_ = target
	return nil
}
