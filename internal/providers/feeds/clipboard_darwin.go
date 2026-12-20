//go:build darwin

package feeds

import (
	"context"
	"os/exec"
	"strings"
)

func (p *Provider) ReadClipboard(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "pbpaste").Output()
	return string(out), err
}

func (p *Provider) WriteClipboard(ctx context.Context, text string) error {
	cmd := exec.CommandContext(ctx, "pbcopy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}
