//go:build !windows

package win32

import (
	"os"
	"os/exec"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

type ActionCallbacks struct {
	OnToggle        func()
	OnNext          func()
	OnPrev          func()
	OnLike          func()
	OnToggleEnabled func()
	OnToggleLock    func()
	OnToggleDouble  func()
	OnToggleTriple  func()
	OnResetTopEdge  func()
	OnOpenUI        func()
	OnQuit          func()
	OnPositionSaved func(x, y, width int, fontSize float32)
}

type OverlayState struct {
	Line1      string
	Line2      string
	SweepRatio float64
	Locked     bool
	DoubleLine bool
	Playing    bool
}

type Manager struct{}

func EnableDPIAwareness() {}

func IsElevated() bool { return false }

func RestartAsAdmin() error { return nil }

func StartManager(cfg config.Config, cb ActionCallbacks) (*Manager, error) {
	return &Manager{}, nil
}

func (m *Manager) UpdateLyric(st OverlayState) {}

func (m *Manager) ApplyConfig(cfg config.Config) {}

func (m *Manager) SetHotkeysSuspended(suspended bool) {}

func (m *Manager) Close() {}

func StartDetached(exePath string, args ...string) (*os.Process, error) {
	cmd := exec.Command(exePath, args...)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}

func AllowForeground() {}

func HasMusicFoxUIWindow(title string) bool { return false }

func FocusWindowByTitle(title string) bool { return false }

func SetAppUserModelID(appID string) {}

func CloseWindowByTitle(title string) bool { return false }

func KillPID(pid int) {}

func WaitPIDExit(pid int, timeout time.Duration) {}

func ListSystemFonts() []string {
	return []string{"Microsoft YaHei UI", "Microsoft YaHei", "SimHei", "KaiTi", "SimSun"}
}

func OpenFolder(dir string) error { return nil }

func BrowseFolder(title, initialDir string) (string, bool) { return "", false }

const AppUserModelID = "MusicFox"

type AudioDeviceInfo struct {
	ID        string
	Name      string
	IsDefault bool
}

func ResolveFontFiles(family string) (regularPath string, regularFaceIdx int, boldPath string, boldFaceIdx int, ok bool) {
	return "", 0, "", 0, false
}

func ResolveFontFilesForWeight(family string, baseWeight int) (basePath string, baseFaceIdx int, boldPath string, boldFaceIdx int, ok bool) {
	return "", 0, "", 0, false
}

func SystemAccentColor() (r, g, b uint8, ok bool) {
	return 0, 0, 0, false
}

func QueryAudioEnv(selectedDeviceID string) (devices []AudioDeviceInfo, sysVolPct int, sysMuted bool, spatialActive bool) {
	return []AudioDeviceInfo{{ID: "default", Name: "WASAPI: 系统默认输出设备", IsDefault: true}}, 100, false, false
}

func OpenSoundSettings(target string) error { return nil }

func CreateShortcutWithAUMID(shortcutPath, targetExe, args, workDir, desc, iconPath string, iconIdx int, aumid string) error {
	return nil
}

func EnsureAppIdentity(aumid, displayName, targetExe, iconPath string) {}

func IsSystemDarkMode() bool { return false }
