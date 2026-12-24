//go:build windows

package feeds

import (
	"context"
	"os/exec"
	"strings"
)

func (p *Provider) ReadClipboard(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command", "Get-Clipboard").Output()
	return strings.TrimRight(string(out), "\r\n"), err
}

func (p *Provider) WriteClipboard(ctx context.Context, text string) error {
	cmd := exec.CommandContext(ctx, "clip")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}
