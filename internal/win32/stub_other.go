//go:build !windows

package win32

import (
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

type ActionCallbacks struct {
	OnToggle          func()
	OnNext            func()
	OnPrev            func()
	OnLike            func()
	OnToggleEnabled   func()
	OnToggleLock      func()
	OnToggleDouble    func()
	OnToggleTriple    func()
	OnResetTopEdge    func()
	OnOpenUI          func()
	OnOpenSettings    func()
	OnQuit            func()
	OnPositionSaved   func(x, y, width int, fontSize float32)
	OnSetVolume       func(float64)
	OnSetPlayMode     func(string)
	OnSetMiniMode     func(bool)
	OnCloseMiniToTray func()
	OnPlayQueueIndex  func(int)
	OnMiniPosSaved    func(x, y int)
}

type OverlayState struct {
	Line1      string
	Line2      string
	SweepRatio float64
	Locked     bool
	DoubleLine bool
	Playing    bool
}

type MiniTrackItem struct {
	ID     int64
	Name   string
	Artist string
}

type ShellState struct {
	TrackID    int64
	TrackName  string
	Artist     string
	PicURL     string
	Liked      bool
	Playing    bool
	Volume     float64
	PlayMode   string
	MiniMode   bool
	Queue      []MiniTrackItem
	QueueIndex int
	QueueVer   uint64
}

type Manager struct{}

func EnableDPIAwareness() {}

type WindowPlacementInfo struct {
	NormalX    int
	NormalY    int
	NormalW    int
	NormalH    int
	Maximized  bool
	Minimized  bool
	Fullscreen bool
}

func QueryWindowPlacement(hwnd uintptr) (WindowPlacementInfo, bool) {
	return WindowPlacementInfo{}, false
}

func WindowDPI(hwnd uintptr) float32 { return 1.0 }

func DPIAtRect(x, y, w, h int) float32 { return 1.0 }

func ClampWindowRectToMonitors(x, y, w, h, minW, minH int) (int, int, int, int) {
	if w < minW {
		w = minW
	}
	if h < minH {
		h = minH
	}
	return x, y, w, h
}

func IsElevated() bool { return false }

func RestartAsAdmin() error { return nil }

func StartManager(cfg config.Config, cb ActionCallbacks) (*Manager, error) {
	return &Manager{}, nil
}

func (m *Manager) UpdateLyric(st OverlayState) {}

func (m *Manager) UpdateShellState(st ShellState) {}

func (m *Manager) ApplyConfig(cfg config.Config) {}

func (m *Manager) SetHotkeysSuspended(suspended bool) {}

func (m *Manager) Close() {}

func StartDetached(exePath string, args ...string) (*os.Process, error) {
	cmd := exec.Command(exePath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}

func StartGUIProcess(exePath string, args ...string) (*os.Process, error) {
	return StartDetached(exePath, args...)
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

var (
	platformHookMu sync.RWMutex
	openURLHook    func(string) error
	openFolderHook func(string) error
)

// RegisterOpenURL registers a platform URL opener (e.g. Android Intent) on non-Windows hosts.
func RegisterOpenURL(fn func(string) error) {
	platformHookMu.Lock()
	openURLHook = fn
	platformHookMu.Unlock()
}

// RegisterOpenFolder registers a platform folder opener on non-Windows hosts.
func RegisterOpenFolder(fn func(string) error) {
	platformHookMu.Lock()
	openFolderHook = fn
	platformHookMu.Unlock()
}

func OpenURL(rawURL string) error {
	platformHookMu.RLock()
	fn := openURLHook
	platformHookMu.RUnlock()
	if fn != nil {
		return fn(rawURL)
	}
	if runtime.GOOS == "linux" {
		return exec.Command("xdg-open", rawURL).Start()
	}
	if runtime.GOOS == "darwin" {
		return exec.Command("open", rawURL).Start()
	}
	return nil
}

func OpenFolder(dir string) error {
	platformHookMu.RLock()
	fn := openFolderHook
	platformHookMu.RUnlock()
	if fn != nil {
		return fn(dir)
	}
	if runtime.GOOS == "linux" {
		return exec.Command("xdg-open", dir).Start()
	}
	if runtime.GOOS == "darwin" {
		return exec.Command("open", dir).Start()
	}
	return nil
}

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

type TaskStatus struct {
	Exists          bool
	Enabled         bool
	Command         string
	Arguments       string
	RunHighest      bool
	HasLogonTrigger bool
	HasEventTrigger bool
}

func SameExePath(a, b string) bool { return false }

func CurrentUserSID() (string, error) { return "", nil }

func QuerySilentElevationTask() (TaskStatus, error) { return TaskStatus{}, nil }

func IsSilentElevationTaskInstalledFor(coreExe string) bool { return false }

func IsSilentElevationTaskReady(coreExe string, wantAutoStart bool) bool { return false }

func RegisterSilentElevationTask(coreExe, userSID string, autoStart bool) error { return nil }

func UnregisterSilentElevationTask() error { return nil }

func TriggerSilentElevationTask() error { return nil }

func SetRegistryAutoStart(enable bool, coreExe string) error { return nil }

func IsRegistryAutoStartEnabledFor(coreExe string) bool { return false }

func IsUserCancelledError(err error) bool { return false }

func RunSetupTaskElevated(coreExe string, autoStart bool) error { return nil }

func RunRemoveTaskElevated(coreExe string) error { return nil }

func EnableSilentAdminAndRelaunch(autoStart bool) error { return nil }
