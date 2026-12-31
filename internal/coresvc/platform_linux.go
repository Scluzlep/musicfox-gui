//go:build linux && !android

package coresvc

import (
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/linux"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

type linuxDriver struct {
	mu             sync.Mutex
	hooks          *ExternalHooks
	mgr            *linux.Manager
	cachedQueueVer uint64
	cachedQueue    []linux.MiniTrackItem
}

func newPlatformDriver(hooks *ExternalHooks) PlatformDriver {
	return &linuxDriver{hooks: hooks}
}

func (d *linuxDriver) EnableDPIAwareness()       {}
func (d *linuxDriver) SetAppIdentity(_ string)   {}
func (d *linuxDriver) AllowForeground()          {}
func (d *linuxDriver) FocusMainWindow(_ string) bool { return false }
func (d *linuxDriver) CloseMainWindow(_ string) bool { return false }

func (d *linuxDriver) StartGUIProcess(exePath string, args ...string) (*os.Process, error) {
	return win32.StartDetached(exePath, args...)
}

func (d *linuxDriver) KillPID(pid int) {
	if pid > 0 {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Signal(syscall.SIGTERM)
		}
	}
}

func (d *linuxDriver) WaitPIDExit(pid int, timeout time.Duration) {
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

func (d *linuxDriver) IsElevated() bool      { return false }
func (d *linuxDriver) RestartAsAdmin() error { return nil }

func (d *linuxDriver) OpenFolder(dir string) error {
	if d.hooks != nil && d.hooks.OpenFolder != nil {
		return d.hooks.OpenFolder(dir)
	}
	return win32.OpenFolder(dir)
}

func (d *linuxDriver) OpenSoundSettings(mode string) error {
	if d.hooks != nil && d.hooks.OpenSoundSettings != nil {
		return d.hooks.OpenSoundSettings(mode)
	}
	return linux.OpenSoundSettings(mode)
}

func (d *linuxDriver) ListSystemFonts() []string {
	if d.hooks != nil && d.hooks.ListSystemFonts != nil {
		return d.hooks.ListSystemFonts()
	}
	return linux.ListSystemFonts()
}

func (d *linuxDriver) QueryAudioEnv(selectedDeviceID string) ([]protocol.AudioDevice, int, bool, bool) {
	if d.hooks != nil && d.hooks.QueryAudioEnv != nil {
		return d.hooks.QueryAudioEnv(selectedDeviceID)
	}
	raw, volPct, muted, spatial := linux.QueryAudioEnv(selectedDeviceID)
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

func (d *linuxDriver) StartShellManager(cfg config.Config, cb ActionCallbacks) error {
	if d.hooks != nil && d.hooks.StartShell != nil {
		return d.hooks.StartShell(cfg, cb)
	}
	lcb := linux.ActionCallbacks{
		OnPlay:            cb.OnPlay,
		OnPause:           cb.OnPause,
		OnSeek:            cb.OnSeek,
		OnToggle:          cb.OnToggle,
		OnNext:            cb.OnNext,
		OnPrev:            cb.OnPrev,
		OnLike:            cb.OnLike,
		OnToggleEnabled:   cb.OnToggleEnabled,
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
	mgr, err := linux.StartManager(cfg, lcb)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.mgr = mgr
	d.mu.Unlock()
	return nil
}

func (d *linuxDriver) UpdateOverlay(ov OverlayState) {
	if d.hooks != nil && d.hooks.UpdateOverlay != nil {
		d.hooks.UpdateOverlay(ov)
		return
	}
	d.mu.Lock()
	mgr := d.mgr
	d.mu.Unlock()
	if mgr != nil {
		mgr.UpdateLyric(linux.OverlayState{
			Line1:      ov.Line1,
			Line2:      ov.Line2,
			SweepRatio: ov.SweepRatio,
			Locked:     ov.Locked,
			DoubleLine: ov.DoubleLine,
			Playing:    ov.Playing,
		})
	}
}

func (d *linuxDriver) UpdateShell(st ShellState) {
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
			q := make([]linux.MiniTrackItem, len(st.Queue))
			for i, it := range st.Queue {
				q[i] = linux.MiniTrackItem{ID: it.ID, Name: it.Name, Artist: it.Artist}
			}
			d.cachedQueue = q
		}
		d.cachedQueueVer = st.QueueVer
	}
	q := d.cachedQueue
	d.mu.Unlock()
	mgr.UpdateShell(linux.ShellState{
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

func (d *linuxDriver) UpdateTrackMedia(id int64, title, artist, album, picURL string) {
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

func (d *linuxDriver) UpdatePlaybackMedia(playing bool, posMs, durMs int64) {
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

func (d *linuxDriver) ApplyConfig(cfg config.Config) {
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

func (d *linuxDriver) SetHotkeysSuspended(suspended bool) {
	d.mu.Lock()
	mgr := d.mgr
	d.mu.Unlock()
	if mgr != nil {
		mgr.SetHotkeysSuspended(suspended)
	}
}

func (d *linuxDriver) CloseShell() {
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

func (d *linuxDriver) QueryStartupState(coreExe string, cfgAutoStart bool) (bool, bool, *bool) {
	actual := linux.IsAutoStartEnabledFor(coreExe)
	var updated *bool
	if actual != cfgAutoStart {
		v := actual
		updated = &v
	}
	return actual, false, updated
}

func (d *linuxDriver) SetAutoStart(coreExe string, want bool) error {
	return linux.SetAutoStart(want, coreExe)
}

func (d *linuxDriver) SetSilentAdmin(_ string, _ bool, _ bool) error { return nil }

func handleWindowsCLIControlFlags(_ coreFlags) (handled bool, exitCode int) {
	return false, 0
}
