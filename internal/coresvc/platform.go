package coresvc

import (
	"os"
	"runtime"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

type OverlayState struct {
	LineStartMs    int64
	LineElapsedMs  int64
	LineDurationMs int64
	Line1          string
	Line2          string
	SweepRatio     float64
	Locked         bool
	DoubleLine     bool
	Playing        bool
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
	Album      string
	PicURL     string
	Liked      bool
	Playing    bool
	Volume     float64
	PlayMode   string
	MiniMode   bool
	Queue      []MiniTrackItem
	QueueIndex int
	QueueVer   uint64
	PositionMs int64
	DurationMs int64
}

type ActionCallbacks struct {
	OnPlay            func()
	OnPause           func()
	OnSeek            func(posMs int64)
	OnToggle          func()
	OnNext            func()
	OnPrev            func()
	OnLike            func()
	OnToggleEnabled   func()
	OnToggleMenuBar   func()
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

// ExternalHooks allows embedded hosts (like Android JNI) or tests to supply platform behavior.
type ExternalHooks struct {
	ListSystemFonts  func() []string
	QueryAudioEnv    func(selectedDeviceID string) (devices []protocol.AudioDevice, sysVolPct int, sysMuted bool, spatialActive bool)
	OpenFolder       func(dir string) error
	OpenSoundSettings func(mode string) error
	StartShell       func(cfg config.Config, cb ActionCallbacks) error
	UpdateOverlay    func(ov OverlayState)
	UpdateShell      func(st ShellState)
	UpdateTrackMedia func(id int64, title, artist, album, picURL string)
	UpdatePlayback   func(playing bool, posMs, durMs int64)
	ApplyConfig      func(cfg config.Config)
	CloseShell       func()
}

type PlatformDriver interface {
	EnableDPIAwareness()
	SetAppIdentity(targetExe string)
	AllowForeground()
	FocusMainWindow(title string) bool
	CloseMainWindow(title string) bool
	StartGUIProcess(exePath string, args ...string) (*os.Process, error)
	KillPID(pid int)
	WaitPIDExit(pid int, timeout time.Duration)
	IsElevated() bool
	RestartAsAdmin() error
	OpenFolder(dir string) error
	OpenSoundSettings(mode string) error
	ListSystemFonts() []string
	QueryAudioEnv(selectedDeviceID string) (devices []protocol.AudioDevice, sysVolPct int, sysMuted bool, spatialActive bool)

	StartShellManager(cfg config.Config, cb ActionCallbacks) error
	UpdateOverlay(ov OverlayState)
	UpdateShell(st ShellState)
	UpdateTrackMedia(id int64, title, artist, album, picURL string)
	UpdatePlaybackMedia(playing bool, posMs, durMs int64)
	ApplyConfig(cfg config.Config)
	SetHotkeysSuspended(suspended bool)
	CloseShell()

	QueryStartupState(coreExe string, cfgAutoStart bool) (autoStartActual bool, silentAdmin bool, updatedCfgAutoStart *bool)
	SetAutoStart(coreExe string, want bool) error
	SetSilentAdmin(coreExe string, want bool, wantAutoStart bool) error
}

func exeFileName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}
