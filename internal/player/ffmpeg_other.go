//go:build !windows

package player

import (
	"os"
	"os/exec"
)

func findFFmpegPath() (string, error) {
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p, nil
	}
	for _, cand := range []string{"/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg"} {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand, nil
		}
	}
	return exec.LookPath("ffmpeg")
}

func configureFFmpegCmd(cmd *exec.Cmd) {}
