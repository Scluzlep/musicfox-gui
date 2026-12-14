//go:build windows

package player

import (
	"os/exec"
	"syscall"
)

func configureFFmpegCmd(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
