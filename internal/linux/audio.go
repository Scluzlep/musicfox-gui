//go:build linux && !android

package linux

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type AudioDeviceInfo struct {
	ID        string
	Name      string
	IsDefault bool
}

// QueryAudioEnv returns Linux audio device descriptors and system sink volume/mute state via pactl when available.
func QueryAudioEnv(selectedDeviceID string) (devices []AudioDeviceInfo, sysVolPct int, sysMuted bool, spatialActive bool) {
	devices = []AudioDeviceInfo{
		{ID: "default", Name: "ALSA / PipeWire: 系统默认输出设备", IsDefault: true},
	}
	sysVolPct = 100
	sysMuted = false

	if path, err := exec.LookPath("pactl"); err == nil && path != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		defer cancel()
		if out, err := exec.CommandContext(ctx, path, "get-sink-volume", "@DEFAULT_SINK@").Output(); err == nil {
			if pct, ok := parsePactlVolumePercent(string(out)); ok {
				sysVolPct = pct
			}
		}
		if out, err := exec.CommandContext(ctx, path, "get-sink-mute", "@DEFAULT_SINK@").Output(); err == nil {
			sysMuted = strings.Contains(strings.ToLower(string(out)), "yes")
		}
	}
	return devices, sysVolPct, sysMuted, false
}

func parsePactlVolumePercent(out string) (int, bool) {
	for _, field := range strings.Fields(out) {
		if strings.HasSuffix(field, "%") {
			raw := strings.TrimSuffix(field, "%")
			if v, err := strconv.Atoi(raw); err == nil && v >= 0 && v <= 200 {
				return v, true
			}
		}
	}
	return 0, false
}

func OpenSoundSettings(_ string) error {
	for _, cmd := range [][]string{
		{"pavucontrol"},
		{"gnome-control-center", "sound"},
		{"systemsettings", "kcm_pulseaudio"},
		{"systemsettings5", "kcm_pulseaudio"},
	} {
		if path, err := exec.LookPath(cmd[0]); err == nil {
			return exec.Command(path, cmd[1:]...).Start()
		}
	}
	return errors.New("未找到系统混音器 (pavucontrol / gnome-control-center / systemsettings)")
}
