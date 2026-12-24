//go:build linux

package feeds

import (
	"context"
	"errors"
	"os/exec"
	"strings"
)

func (p *Provider) ReadClipboard(ctx context.Context) (string, error) {
	for _, tool := range [][]string{{"wl-paste", "--no-newline"}, {"xclip", "-o", "-selection", "clipboard"}} {
		if path, err := exec.LookPath(tool[0]); err == nil {
			out, err := exec.CommandContext(ctx, path, tool[1:]...).Output()
			if err == nil {
				return string(out), nil
			}
		}
	}
	return "", errors.New("clipboard utility unavailable")
}

func (p *Provider) WriteClipboard(ctx context.Context, text string) error {
	var cmd *exec.Cmd
	if path, err := exec.LookPath("wl-copy"); err == nil {
		cmd = exec.CommandContext(ctx, path)
	} else if path, err := exec.LookPath("xclip"); err == nil {
		cmd = exec.CommandContext(ctx, path, "-selection", "clipboard")
	} else {
		return errors.New("wl-copy/xclip not found")
	}
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}
