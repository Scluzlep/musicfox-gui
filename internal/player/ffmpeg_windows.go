//go:build windows

package player

import (
	"os/exec"
	"syscall"
)

func findFFmpegPath() (string, error) {
	return exec.LookPath("ffmpeg")
}

func configureFFmpegCmd(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
