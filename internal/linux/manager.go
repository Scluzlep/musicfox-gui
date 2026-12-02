//go:build linux && !android

package linux

import (
	"sync"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

type Manager struct {
	mu       sync.Mutex
	closed   bool
	mpris    *MPRISController
	tray     *TrayController
	overlay  overlayBackend
	x11HK    *X11HotkeyManager
	portalHK *PortalHotkeyManager
}

func StartManager(cfg config.Config, cb ActionCallbacks) (*Manager, error) {
	m := &Manager{}
	if mp, err := NewMPRIS(cb); err == nil && mp != nil {
		m.mpris = mp
	}
	if tr, err := NewTray(cfg, cb); err == nil && tr != nil {
		m.tray = tr
	}

	if IsWaylandAvailable() {
		if wl, err := startWaylandOverlay(cfg, cb); err == nil && wl != nil {
			m.overlay = wl
		} else if IsX11Available() {
			// Fallback to XWayland ARGB overlay on compositors without zwlr_layer_shell_v1 (e.g. GNOME Mutter).
			if xov, xerr := startX11Overlay(cfg, cb); xerr == nil && xov != nil {
				m.overlay = xov
			}
		}
	} else if IsX11Available() {
		if xov, err := startX11Overlay(cfg, cb); err == nil && xov != nil {
			m.overlay = xov
		}
	}

	if IsWaylandAvailable() {
		if pk, err := StartPortalHotkeys(cfg, cb); err == nil && pk != nil {
			m.portalHK = pk
		} else if IsX11Available() {
			if hk, xerr := StartX11Hotkeys(cfg, cb); xerr == nil && hk != nil {
				m.x11HK = hk
			}
		}
	} else if IsX11Available() {
		if hk, err := StartX11Hotkeys(cfg, cb); err == nil && hk != nil {
			m.x11HK = hk
		}
		if m.x11HK == nil {
			if pk, err := StartPortalHotkeys(cfg, cb); err == nil && pk != nil {
				m.portalHK = pk
			}
		}
	} else if pk, err := StartPortalHotkeys(cfg, cb); err == nil && pk != nil {
		m.portalHK = pk
	}
	return m, nil
}

func (m *Manager) UpdateLyric(ov OverlayState) {
	if m == nil {
		return
	}
	m.mu.Lock()
	ovl := m.overlay
	m.mu.Unlock()
	if ovl != nil {
		ovl.UpdateLyric(ov)
	}
}

func (m *Manager) UpdateShell(st ShellState) {
	if m == nil {
		return
	}
	m.mu.Lock()
	mp := m.mpris
	tr := m.tray
	ovl := m.overlay
	m.mu.Unlock()
	if mp != nil {
		mp.UpdateShell(st)
	}
	if tr != nil {
		tr.UpdateShell(st)
	}
	if ovl != nil {
		ovl.UpdateShell(st)
	}
}

func (m *Manager) UpdateTrackMedia(id int64, title, artist, album, picURL string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	mp := m.mpris
	m.mu.Unlock()
	if mp != nil {
		mp.UpdateTrack(id, title, artist, album, picURL)
	}
}

func (m *Manager) UpdatePlaybackMedia(playing bool, posMs, durMs int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	mp := m.mpris
	m.mu.Unlock()
	if mp != nil {
		mp.UpdatePlayback(playing, posMs, durMs)
	}
}

func (m *Manager) ApplyConfig(cfg config.Config) {
	if m == nil {
		return
	}
	m.mu.Lock()
	tr := m.tray
	ovl := m.overlay
	xhk := m.x11HK
	phk := m.portalHK
	m.mu.Unlock()
	if tr != nil {
		tr.ApplyConfig(cfg)
	}
	if ovl != nil {
		ovl.ApplyConfig(cfg)
	}
	if xhk != nil {
		xhk.ApplyConfig(cfg)
	}
	if phk != nil {
		phk.ApplyConfig(cfg)
	}
}

func (m *Manager) SetHotkeysSuspended(suspended bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	xhk := m.x11HK
	phk := m.portalHK
	m.mu.Unlock()
	if xhk != nil {
		xhk.SetSuspended(suspended)
	}
	if phk != nil {
		phk.SetSuspended(suspended)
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
	xhk := m.x11HK
	phk := m.portalHK
	ovl := m.overlay
	tr := m.tray
	mp := m.mpris
	m.x11HK = nil
	m.portalHK = nil
	m.overlay = nil
	m.tray = nil
	m.mpris = nil
	m.mu.Unlock()

	if xhk != nil {
		xhk.Close()
	}
	if phk != nil {
		phk.Close()
	}
	if ovl != nil {
		ovl.Close()
	}
	if tr != nil {
		tr.Close()
	}
	if mp != nil {
		mp.Close()
	}
}
