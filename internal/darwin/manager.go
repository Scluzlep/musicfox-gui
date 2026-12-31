//go:build darwin && !ios

package darwin

import (
	"sync"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

type Manager struct {
	mu      sync.Mutex
	closed  bool
	tray    *TrayController
	overlay *OverlayController
	media   *MediaController
	hk      *HotkeyManager
}

func StartManager(cfg config.Config, cb ActionCallbacks) (*Manager, error) {
	setBridgeCallbacks(cb)
	m := &Manager{
		tray:    NewTray(cfg),
		overlay: NewOverlay(cfg),
		media:   NewMediaController(),
		hk:      StartHotkeys(cfg),
	}
	return m, nil
}

func (m *Manager) UpdateLyric(ov OverlayState) {
	if m == nil {
		return
	}
	m.mu.Lock()
	tr := m.tray
	ovl := m.overlay
	m.mu.Unlock()
	if tr != nil {
		tr.UpdateLyric(ov)
	}
	if ovl != nil {
		ovl.UpdateLyric(ov)
	}
}

func (m *Manager) UpdateShell(st ShellState) {
	if m == nil {
		return
	}
	m.mu.Lock()
	tr := m.tray
	m.mu.Unlock()
	if tr != nil {
		tr.UpdateShell(st)
	}
}

func (m *Manager) UpdateTrackMedia(id int64, title, artist, album, picURL string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	med := m.media
	m.mu.Unlock()
	if med != nil {
		med.UpdateTrack(id, title, artist, album, picURL)
	}
}

func (m *Manager) UpdatePlaybackMedia(playing bool, posMs, durMs int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	med := m.media
	m.mu.Unlock()
	if med != nil {
		med.UpdatePlayback(playing, posMs, durMs)
	}
}

func (m *Manager) ApplyConfig(cfg config.Config) {
	if m == nil {
		return
	}
	m.mu.Lock()
	tr := m.tray
	ovl := m.overlay
	hk := m.hk
	m.mu.Unlock()
	if tr != nil {
		tr.ApplyConfig(cfg)
	}
	if ovl != nil {
		ovl.ApplyConfig(cfg)
	}
	if hk != nil {
		hk.ApplyConfig(cfg)
	}
}

func (m *Manager) SetHotkeysSuspended(suspended bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	hk := m.hk
	m.mu.Unlock()
	if hk != nil {
		hk.SetSuspended(suspended)
	}
}

func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	hk := m.hk
	ovl := m.overlay
	tr := m.tray
	med := m.media
	m.hk = nil
	m.overlay = nil
	m.tray = nil
	m.media = nil
	m.mu.Unlock()

	if hk != nil {
		hk.Close()
	}
	if ovl != nil {
		ovl.Close()
	}
	if tr != nil {
		tr.Close()
	}
	if med != nil {
		med.Close()
	}
	clearBridgeCallbacks()
}
