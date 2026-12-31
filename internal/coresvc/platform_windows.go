//go:build windows

package coresvc

import (
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/smtc"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

type windowsDriver struct {
	mgr            *win32.Manager
	smtcCtrl       *smtc.Controller
	cb             ActionCallbacks
	queueMu        sync.Mutex
	cachedQueueVer uint64
	cachedQueue    []win32.MiniTrackItem
}

func newPlatformDriver(_ *ExternalHooks) PlatformDriver {
	return &windowsDriver{}
}

func (d *windowsDriver) EnableDPIAwareness() {
	win32.EnableDPIAwareness()
	win32.SetAppUserModelID(win32.AppUserModelID)
}

func (d *windowsDriver) SetAppIdentity(targetExe string) {
	win32.EnsureAppIdentity(win32.AppUserModelID, "MusicFox", targetExe, targetExe)
}

func (d *windowsDriver) AllowForeground() { win32.AllowForeground() }

func (d *windowsDriver) FocusMainWindow(title string) bool {
	return win32.FocusWindowByTitle(title)
}

func (d *windowsDriver) CloseMainWindow(title string) bool {
	return win32.CloseWindowByTitle(title)
}

func (d *windowsDriver) StartGUIProcess(exePath string, args ...string) (*os.Process, error) {
	return win32.StartGUIProcess(exePath, args...)
}

func (d *windowsDriver) KillPID(pid int) { win32.KillPID(pid) }

func (d *windowsDriver) WaitPIDExit(pid int, timeout time.Duration) {
	win32.WaitPIDExit(pid, timeout)
}

func (d *windowsDriver) IsElevated() bool { return win32.IsElevated() }

func (d *windowsDriver) RestartAsAdmin() error {
	if win32.IsElevated() {
		return nil
	}
	if err := win32.RestartAsAdmin(); err != nil {
		if win32.IsUserCancelledError(err) {
			return fmt.Errorf("已取消 UAC 授权")
		}
		return err
	}
	return nil
}

func (d *windowsDriver) OpenFolder(dir string) error { return win32.OpenFolder(dir) }

func (d *windowsDriver) OpenSoundSettings(mode string) error {
	return win32.OpenSoundSettings(mode)
}

func (d *windowsDriver) ListSystemFonts() []string { return win32.ListSystemFonts() }

func (d *windowsDriver) QueryAudioEnv(selectedDeviceID string) ([]protocol.AudioDevice, int, bool, bool) {
	rawDevs, volPct, muted, spatial := win32.QueryAudioEnv(selectedDeviceID)
	devs := make([]protocol.AudioDevice, 0, len(rawDevs))
	for _, item := range rawDevs {
		devs = append(devs, protocol.AudioDevice{
			ID:        item.ID,
			Name:      item.Name,
			IsDefault: item.IsDefault,
		})
	}
	return devs, volPct, muted, spatial
}

func (d *windowsDriver) StartShellManager(cfg config.Config, cb ActionCallbacks) error {
	d.cb = cb
	onPlay := cb.OnPlay
	if onPlay == nil {
		onPlay = cb.OnToggle
	}
	onPause := cb.OnPause
	if onPause == nil {
		onPause = cb.OnToggle
	}
	d.smtcCtrl = smtc.New(smtc.Callbacks{
		OnPlay:  onPlay,
		OnPause: onPause,
		OnNext:  cb.OnNext,
		OnPrev:  cb.OnPrev,
	})
	mgr, err := win32.StartManager(cfg, win32.ActionCallbacks{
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
	})
	if err != nil {
		if d.smtcCtrl != nil {
			d.smtcCtrl.Close()
			d.smtcCtrl = nil
		}
		return err
	}
	d.mgr = mgr
	return nil
}

func (d *windowsDriver) UpdateOverlay(ov OverlayState) {
	if d.mgr == nil {
		return
	}
	d.mgr.UpdateLyric(win32.OverlayState{
		Line1:      ov.Line1,
		Line2:      ov.Line2,
		SweepRatio: ov.SweepRatio,
		Locked:     ov.Locked,
		DoubleLine: ov.DoubleLine,
		Playing:    ov.Playing,
	})
}

func (d *windowsDriver) UpdateShell(st ShellState) {
	if d.mgr == nil {
		return
	}
	d.queueMu.Lock()
	if st.QueueVer == 0 || d.cachedQueueVer != st.QueueVer || len(d.cachedQueue) != len(st.Queue) {
		if len(st.Queue) == 0 {
			d.cachedQueue = nil
		} else {
			q := make([]win32.MiniTrackItem, len(st.Queue))
			for i, it := range st.Queue {
				q[i] = win32.MiniTrackItem{ID: it.ID, Name: it.Name, Artist: it.Artist}
			}
			d.cachedQueue = q
		}
		d.cachedQueueVer = st.QueueVer
	}
	q := d.cachedQueue
	d.queueMu.Unlock()
	d.mgr.UpdateShellState(win32.ShellState{
		TrackID:    st.TrackID,
		TrackName:  st.TrackName,
		Artist:     st.Artist,
		PicURL:     st.PicURL,
		Liked:      st.Liked,
		Playing:    st.Playing,
		Volume:     st.Volume,
		PlayMode:   st.PlayMode,
		MiniMode:   st.MiniMode,
		Queue:      q,
		QueueIndex: st.QueueIndex,
		QueueVer:   st.QueueVer,
	})
}

func (d *windowsDriver) UpdateTrackMedia(id int64, title, artist, album, picURL string) {
	if d.smtcCtrl != nil {
		d.smtcCtrl.UpdateTrack(id, title, artist, album, picURL)
	}
}

func (d *windowsDriver) UpdatePlaybackMedia(playing bool, posMs, durMs int64) {
	if d.smtcCtrl != nil {
		d.smtcCtrl.UpdatePlayback(playing, posMs, durMs)
	}
}

func (d *windowsDriver) ApplyConfig(cfg config.Config) {
	if d.mgr != nil {
		d.mgr.ApplyConfig(cfg)
	}
}

func (d *windowsDriver) SetHotkeysSuspended(suspended bool) {
	if d.mgr != nil {
		d.mgr.SetHotkeysSuspended(suspended)
	}
}

func (d *windowsDriver) CloseShell() {
	if d.mgr != nil {
		d.mgr.Close()
		d.mgr = nil
	}
	if d.smtcCtrl != nil {
		d.smtcCtrl.Close()
		d.smtcCtrl = nil
	}
}

func (d *windowsDriver) QueryStartupState(coreExe string, cfgAutoStart bool) (bool, bool, *bool) {
	st, qErr := win32.QuerySilentElevationTask()
	silentInstalled := qErr == nil && st.Exists && st.Enabled && st.RunHighest && st.HasEventTrigger && win32.SameExePath(st.Command, coreExe)
	regEnabled := win32.IsRegistryAutoStartEnabledFor(coreExe)

	actualAuto := regEnabled
	if silentInstalled {
		actualAuto = st.HasLogonTrigger
		if cfgAutoStart != st.HasLogonTrigger && win32.IsElevated() {
			if regErr := win32.RegisterSilentElevationTask(coreExe, "", cfgAutoStart); regErr == nil {
				actualAuto = cfgAutoStart
			}
		}
		if regEnabled {
			_ = win32.SetRegistryAutoStart(false, "")
		}
	}
	var updatedCfg *bool
	if cfgAutoStart != actualAuto {
		v := actualAuto
		updatedCfg = &v
	}
	return actualAuto, silentInstalled, updatedCfg
}

func (d *windowsDriver) SetAutoStart(coreExe string, want bool) error {
	silentInstalled := win32.IsSilentElevationTaskInstalledFor(coreExe)
	if silentInstalled {
		if win32.IsElevated() {
			if err := win32.RegisterSilentElevationTask(coreExe, "", want); err != nil {
				return err
			}
		} else {
			if err := win32.RunSetupTaskElevated(coreExe, want); err != nil {
				if win32.IsUserCancelledError(err) {
					return fmt.Errorf("已取消 UAC 授权")
				}
				return err
			}
		}
		_ = win32.SetRegistryAutoStart(false, "")
		return nil
	}
	return win32.SetRegistryAutoStart(want, coreExe)
}

func (d *windowsDriver) SetSilentAdmin(coreExe string, want bool, wantAutoStart bool) error {
	if want {
		if win32.IsElevated() {
			if err := win32.RegisterSilentElevationTask(coreExe, "", wantAutoStart); err != nil {
				return err
			}
			_ = win32.SetRegistryAutoStart(false, "")
			return nil
		}
		if err := win32.EnableSilentAdminAndRelaunch(wantAutoStart); err != nil {
			if win32.IsUserCancelledError(err) {
				return fmt.Errorf("已取消 UAC 授权")
			}
			return err
		}
		return nil
	}
	if win32.IsElevated() {
		if err := win32.UnregisterSilentElevationTask(); err != nil {
			return err
		}
	} else if win32.IsSilentElevationTaskInstalledFor(coreExe) {
		if err := win32.RunRemoveTaskElevated(coreExe); err != nil {
			if win32.IsUserCancelledError(err) {
				return fmt.Errorf("已取消 UAC 授权")
			}
			return err
		}
	}
	if wantAutoStart {
		_ = win32.SetRegistryAutoStart(true, coreExe)
	}
	return nil
}

func handleWindowsCLIControlFlags(flags coreFlags) (handled bool, exitCode int) {
	if flags.removeTask {
		if err := win32.UnregisterSilentElevationTask(); err != nil {
			return true, 1
		}
		return true, 0
	}
	if flags.setupTask {
		coreExe, exeErr := os.Executable()
		if exeErr != nil {
			if !flags.elevatedRelaunch {
				return true, 1
			}
		} else if regErr := win32.RegisterSilentElevationTask(coreExe, flags.userSID, flags.taskAutoStart); regErr != nil {
			if !flags.elevatedRelaunch {
				return true, 1
			}
		} else if flags.taskAutoStart {
			_ = win32.SetRegistryAutoStart(false, "")
		}
		if !flags.elevatedRelaunch {
			return true, 0
		}
	}
	return false, 0
}
