//go:build !windows

package player

import "os/exec"

func configureFFmpegCmd(cmd *exec.Cmd) {}
