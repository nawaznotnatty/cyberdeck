//go:build windows

package feeds

import "os/exec"

func configureMacroCmd(cmd *exec.Cmd) {
	_ = cmd
}
