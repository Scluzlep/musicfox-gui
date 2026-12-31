//go:build !windows && (!linux || android) && (!darwin || ios)

package coresvc

import (
	"os"
	"syscall"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

type otherDriver struct {
	hooks *ExternalHooks
}

func newPlatformDriver(hooks *ExternalHooks) PlatformDriver {
	return &otherDriver{hooks: hooks}
}

func (d *otherDriver) EnableDPIAwareness()       {}
func (d *otherDriver) SetAppIdentity(_ string)   {}
func (d *otherDriver) AllowForeground()          {}
func (d *otherDriver) FocusMainWindow(_ string) bool { return false }
func (d *otherDriver) CloseMainWindow(_ string) bool { return false }

func (d *otherDriver) StartGUIProcess(exePath string, args ...string) (*os.Process, error) {
	return win32.StartDetached(exePath, args...)
}

func (d *otherDriver) KillPID(pid int) {
	if pid > 0 {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Signal(syscall.SIGTERM)
		}
	}
}

func (d *otherDriver) WaitPIDExit(pid int, timeout time.Duration) {
	if pid <= 0 {
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		p, err := os.FindProcess(pid)
		if err != nil {
			return
		}
		if err := p.Signal(syscall.Signal(0)); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (d *otherDriver) IsElevated() bool      { return false }
func (d *otherDriver) RestartAsAdmin() error { return nil }

func (d *otherDriver) OpenFolder(dir string) error {
	if d.hooks != nil && d.hooks.OpenFolder != nil {
		return d.hooks.OpenFolder(dir)
	}
	return win32.OpenFolder(dir)
}

func (d *otherDriver) OpenSoundSettings(mode string) error {
	if d.hooks != nil && d.hooks.OpenSoundSettings != nil {
		return d.hooks.OpenSoundSettings(mode)
	}
	return nil
}

func (d *otherDriver) ListSystemFonts() []string {
	if d.hooks != nil && d.hooks.ListSystemFonts != nil {
		return d.hooks.ListSystemFonts()
	}
	return nil
}

func (d *otherDriver) QueryAudioEnv(selectedDeviceID string) ([]protocol.AudioDevice, int, bool, bool) {
	if d.hooks != nil && d.hooks.QueryAudioEnv != nil {
		return d.hooks.QueryAudioEnv(selectedDeviceID)
	}
	return []protocol.AudioDevice{{ID: "default", Name: "系统默认输出设备", IsDefault: true}}, 100, false, false
}

func (d *otherDriver) StartShellManager(cfg config.Config, cb ActionCallbacks) error {
	if d.hooks != nil && d.hooks.StartShell != nil {
		return d.hooks.StartShell(cfg, cb)
	}
	return nil
}

func (d *otherDriver) UpdateOverlay(ov OverlayState) {
	if d.hooks != nil && d.hooks.UpdateOverlay != nil {
		d.hooks.UpdateOverlay(ov)
	}
}

func (d *otherDriver) UpdateShell(st ShellState) {
	if d.hooks != nil && d.hooks.UpdateShell != nil {
		d.hooks.UpdateShell(st)
	}
}

func (d *otherDriver) UpdateTrackMedia(id int64, title, artist, album, picURL string) {
	if d.hooks != nil && d.hooks.UpdateTrackMedia != nil {
		d.hooks.UpdateTrackMedia(id, title, artist, album, picURL)
	}
}

func (d *otherDriver) UpdatePlaybackMedia(playing bool, posMs, durMs int64) {
	if d.hooks != nil && d.hooks.UpdatePlayback != nil {
		d.hooks.UpdatePlayback(playing, posMs, durMs)
	}
}

func (d *otherDriver) ApplyConfig(cfg config.Config) {
	if d.hooks != nil && d.hooks.ApplyConfig != nil {
		d.hooks.ApplyConfig(cfg)
	}
}

func (d *otherDriver) SetHotkeysSuspended(_ bool) {}

func (d *otherDriver) CloseShell() {
	if d.hooks != nil && d.hooks.CloseShell != nil {
		d.hooks.CloseShell()
	}
}

func (d *otherDriver) QueryStartupState(_ string, _ bool) (bool, bool, *bool) {
	return false, false, nil
}

func (d *otherDriver) SetAutoStart(_ string, _ bool) error { return nil }

func (d *otherDriver) SetSilentAdmin(_ string, _ bool, _ bool) error { return nil }

func handleWindowsCLIControlFlags(_ coreFlags) (handled bool, exitCode int) {
	return false, 0
}
