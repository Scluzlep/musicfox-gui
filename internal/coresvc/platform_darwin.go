//go:build darwin && !ios

package coresvc

import (
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/darwin"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

type darwinDriver struct {
	mu             sync.Mutex
	hooks          *ExternalHooks
	mgr            *darwin.Manager
	uiPID          int
	cachedQueueVer uint64
	cachedQueue    []darwin.MiniTrackItem
}

func newPlatformDriver(hooks *ExternalHooks) PlatformDriver {
	return &darwinDriver{hooks: hooks}
}

func RunCoreMain(args []string) int {
	return darwin.RunMainLoop(func() int {
		return RunCLI(args)
	})
}

func (d *darwinDriver) EnableDPIAwareness()     {}
func (d *darwinDriver) SetAppIdentity(_ string) {}
func (d *darwinDriver) AllowForeground()        {}

func (d *darwinDriver) FocusMainWindow(title string) bool {
	d.mu.Lock()
	pid := d.uiPID
	d.mu.Unlock()
	if pid > 0 && darwin.ActivatePID(pid) {
		return true
	}
	if darwin.ActivateByName("musicfox-ui") {
		return true
	}
	if title != "" {
		return darwin.ActivateByName(title)
	}
	return false
}

func (d *darwinDriver) CloseMainWindow(_ string) bool {
	d.mu.Lock()
	pid := d.uiPID
	d.mu.Unlock()
	if pid > 0 {
		return darwin.TerminatePID(pid)
	}
	return false
}

func (d *darwinDriver) StartGUIProcess(exePath string, args ...string) (*os.Process, error) {
	proc, err := win32.StartDetached(exePath, args...)
	if err == nil && proc != nil {
		d.mu.Lock()
		d.uiPID = proc.Pid
		d.mu.Unlock()
	}
	return proc, err
}

func (d *darwinDriver) KillPID(pid int) {
	if pid > 0 {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Signal(syscall.SIGTERM)
		}
	}
}

func (d *darwinDriver) WaitPIDExit(pid int, timeout time.Duration) {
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

func (d *darwinDriver) IsElevated() bool      { return false }
func (d *darwinDriver) RestartAsAdmin() error { return nil }

func (d *darwinDriver) OpenFolder(dir string) error {
	if d.hooks != nil && d.hooks.OpenFolder != nil {
		return d.hooks.OpenFolder(dir)
	}
	return win32.OpenFolder(dir)
}

func (d *darwinDriver) OpenSoundSettings(mode string) error {
	if d.hooks != nil && d.hooks.OpenSoundSettings != nil {
		return d.hooks.OpenSoundSettings(mode)
	}
	return darwin.OpenSoundSettings(mode)
}

func (d *darwinDriver) ListSystemFonts() []string {
	if d.hooks != nil && d.hooks.ListSystemFonts != nil {
		return d.hooks.ListSystemFonts()
	}
	return darwin.ListSystemFonts()
}

func (d *darwinDriver) QueryAudioEnv(selectedDeviceID string) ([]protocol.AudioDevice, int, bool, bool) {
	if d.hooks != nil && d.hooks.QueryAudioEnv != nil {
		return d.hooks.QueryAudioEnv(selectedDeviceID)
	}
	raw, volPct, muted, spatial := darwin.QueryAudioEnv(selectedDeviceID)
	devs := make([]protocol.AudioDevice, 0, len(raw))
	for _, it := range raw {
		devs = append(devs, protocol.AudioDevice{
			ID:        it.ID,
			Name:      it.Name,
			IsDefault: it.IsDefault,
		})
	}
	return devs, volPct, muted, spatial
}

func (d *darwinDriver) StartShellManager(cfg config.Config, cb ActionCallbacks) error {
	if d.hooks != nil && d.hooks.StartShell != nil {
		return d.hooks.StartShell(cfg, cb)
	}
	dcb := darwin.ActionCallbacks{
		OnPlay:            cb.OnPlay,
		OnPause:           cb.OnPause,
		OnSeek:            cb.OnSeek,
		OnToggle:          cb.OnToggle,
		OnNext:            cb.OnNext,
		OnPrev:            cb.OnPrev,
		OnLike:            cb.OnLike,
		OnToggleEnabled:   cb.OnToggleEnabled,
		OnToggleMenuBar:   cb.OnToggleMenuBar,
		OnToggleLock:      cb.OnToggleLock,
		OnToggleDouble:    cb.OnToggleDouble,
		OnToggleTriple:    cb.OnToggleTriple,
		OnResetTopEdge:    cb.OnResetTopEdge,
		OnOpenUI:          cb.OnOpenUI,
		OnOpenSettings:    cb.OnOpenSettings,
		OnQuit:            cb.OnQuit,
		OnPositionSaved:   cb.OnPositionSaved,
		OnSetVolume:       cb.OnSetVolume,
		OnSetPlayMode:     cb.OnSetPlayMode,
		OnSetMiniMode:     cb.OnSetMiniMode,
		OnCloseMiniToTray: cb.OnCloseMiniToTray,
		OnPlayQueueIndex:  cb.OnPlayQueueIndex,
		OnMiniPosSaved:    cb.OnMiniPosSaved,
	}
	mgr, err := darwin.StartManager(cfg, dcb)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.mgr = mgr
	d.mu.Unlock()
	return nil
}

func (d *darwinDriver) UpdateOverlay(ov OverlayState) {
	if d.hooks != nil && d.hooks.UpdateOverlay != nil {
		d.hooks.UpdateOverlay(ov)
		return
	}
	d.mu.Lock()
	mgr := d.mgr
	d.mu.Unlock()
	if mgr != nil {
		mgr.UpdateLyric(darwin.OverlayState{
			LineStartMs:    ov.LineStartMs,
			LineElapsedMs:  ov.LineElapsedMs,
			LineDurationMs: ov.LineDurationMs,
			Line1:          ov.Line1,
			Line2:          ov.Line2,
			SweepRatio:     ov.SweepRatio,
			Locked:         ov.Locked,
			DoubleLine:     ov.DoubleLine,
			Playing:        ov.Playing,
		})
	}
}

func (d *darwinDriver) UpdateShell(st ShellState) {
	if d.hooks != nil && d.hooks.UpdateShell != nil {
		d.hooks.UpdateShell(st)
		return
	}
	d.mu.Lock()
	mgr := d.mgr
	if mgr == nil {
		d.mu.Unlock()
		return
	}
	if st.QueueVer == 0 || d.cachedQueueVer != st.QueueVer || len(d.cachedQueue) != len(st.Queue) {
		if len(st.Queue) == 0 {
			d.cachedQueue = nil
		} else {
			q := make([]darwin.MiniTrackItem, len(st.Queue))
			for i, it := range st.Queue {
				q[i] = darwin.MiniTrackItem{ID: it.ID, Name: it.Name, Artist: it.Artist}
			}
			d.cachedQueue = q
		}
		d.cachedQueueVer = st.QueueVer
	}
	q := d.cachedQueue
	d.mu.Unlock()
	mgr.UpdateShell(darwin.ShellState{
		TrackID:    st.TrackID,
		TrackName:  st.TrackName,
		Artist:     st.Artist,
		Album:      st.Album,
		PicURL:     st.PicURL,
		Liked:      st.Liked,
		Playing:    st.Playing,
		Volume:     st.Volume,
		PlayMode:   st.PlayMode,
		MiniMode:   st.MiniMode,
		Queue:      q,
		QueueIndex: st.QueueIndex,
		PositionMs: st.PositionMs,
		DurationMs: st.DurationMs,
	})
}

func (d *darwinDriver) UpdateTrackMedia(id int64, title, artist, album, picURL string) {
	if d.hooks != nil && d.hooks.UpdateTrackMedia != nil {
		d.hooks.UpdateTrackMedia(id, title, artist, album, picURL)
		return
	}
	d.mu.Lock()
	mgr := d.mgr
	d.mu.Unlock()
	if mgr != nil {
		mgr.UpdateTrackMedia(id, title, artist, album, picURL)
	}
}

func (d *darwinDriver) UpdatePlaybackMedia(playing bool, posMs, durMs int64) {
	if d.hooks != nil && d.hooks.UpdatePlayback != nil {
		d.hooks.UpdatePlayback(playing, posMs, durMs)
		return
	}
	d.mu.Lock()
	mgr := d.mgr
	d.mu.Unlock()
	if mgr != nil {
		mgr.UpdatePlaybackMedia(playing, posMs, durMs)
	}
}

func (d *darwinDriver) ApplyConfig(cfg config.Config) {
	if d.hooks != nil && d.hooks.ApplyConfig != nil {
		d.hooks.ApplyConfig(cfg)
		return
	}
	d.mu.Lock()
	mgr := d.mgr
	d.mu.Unlock()
	if mgr != nil {
		mgr.ApplyConfig(cfg)
	}
}

func (d *darwinDriver) SetHotkeysSuspended(suspended bool) {
	d.mu.Lock()
	mgr := d.mgr
	d.mu.Unlock()
	if mgr != nil {
		mgr.SetHotkeysSuspended(suspended)
	}
}

func (d *darwinDriver) CloseShell() {
	if d.hooks != nil && d.hooks.CloseShell != nil {
		d.hooks.CloseShell()
		return
	}
	d.mu.Lock()
	mgr := d.mgr
	d.mgr = nil
	d.mu.Unlock()
	if mgr != nil {
		mgr.Close()
	}
}

func (d *darwinDriver) QueryStartupState(coreExe string, cfgAutoStart bool) (bool, bool, *bool) {
	actual := darwin.IsAutoStartEnabledFor(coreExe)
	var updated *bool
	if actual != cfgAutoStart {
		v := actual
		updated = &v
	}
	return actual, false, updated
}

func (d *darwinDriver) SetAutoStart(coreExe string, want bool) error {
	return darwin.SetAutoStart(want, coreExe)
}

func (d *darwinDriver) SetSilentAdmin(_ string, _ bool, _ bool) error { return nil }

func handleWindowsCLIControlFlags(_ coreFlags) (handled bool, exitCode int) {
	return false, 0
}
