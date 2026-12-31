//go:build darwin && !ios

package darwin

/*
#include <stdlib.h>
#include "darwin_bridge.h"
*/
import "C"

import (
	"strings"
	"sync"
	"unsafe"

	"github.com/Scluzlep/musicfox-gui/assets"
	"github.com/Scluzlep/musicfox-gui/internal/config"
)

type TrayController struct {
	mu      sync.Mutex
	closed  bool
	cfg     config.Config
	shell   ShellState
	lastLyr string
	lastShow bool
}

func NewTray(cfg config.Config) *TrayController {
	rgba, err := assets.DecodeMenuBarIconRGBA(36)
	if err != nil || rgba == nil || len(rgba.Pix) == 0 {
		rgba, err = assets.DecodeIconRGBA(36)
	}
	if err == nil && rgba != nil && len(rgba.Pix) > 0 {
		C.mf_tray_create((*C.uint8_t)(unsafe.Pointer(&rgba.Pix[0])), C.int(rgba.Bounds().Dx()), C.int(rgba.Bounds().Dy()))
	} else {
		C.mf_tray_create(nil, 0, 0)
	}
	t := &TrayController{cfg: cfg}
	t.syncMenuLocked()
	return t
}

func (t *TrayController) ApplyConfig(cfg config.Config) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.cfg = cfg
	show := cfg.Lyric.MenuBarEnabled
	lyr := t.lastLyr
	t.lastShow = show
	t.mu.Unlock()

	t.syncMenu()
	t.pushLyric(lyr, show)
}

func (t *TrayController) UpdateShell(st ShellState) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	changed := t.shell.TrackID != st.TrackID ||
		t.shell.TrackName != st.TrackName ||
		t.shell.Artist != st.Artist ||
		t.shell.Playing != st.Playing ||
		t.shell.Liked != st.Liked ||
		t.shell.PlayMode != st.PlayMode
	t.shell = st
	t.mu.Unlock()
	if changed {
		t.syncMenu()
	}
}

func (t *TrayController) shouldPushLyricLocked(line string, show bool) bool {
	if !show && !t.lastShow {
		t.lastLyr = line
		return false
	}
	if line == t.lastLyr && show == t.lastShow {
		return false
	}
	t.lastLyr = line
	t.lastShow = show
	return true
}

func (t *TrayController) UpdateLyric(ov OverlayState) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	show := t.cfg.Lyric.MenuBarEnabled
	if !show && !t.lastShow {
		t.lastLyr = strings.TrimSpace(ov.Line1)
		t.mu.Unlock()
		return
	}
	line := strings.TrimSpace(ov.Line1)
	if !t.shouldPushLyricLocked(line, show) {
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()
	t.pushLyric(line, show)
}

func (t *TrayController) pushLyric(line string, show bool) {
	cs := C.CString(line)
	defer C.free(unsafe.Pointer(cs))
	s := C.int(0)
	if show {
		s = 1
	}
	C.mf_tray_update_lyric(cs, s)
}

func (t *TrayController) syncMenu() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.syncMenuLocked()
	t.mu.Unlock()
}

func (t *TrayController) syncMenuLocked() {
	trackLabel := "MusicFox · 未播放"
	if t.shell.TrackName != "" {
		trackLabel = t.shell.TrackName
		if t.shell.Artist != "" {
			trackLabel += " - " + t.shell.Artist
		}
	}
	cTrack := C.CString(trackLabel)
	cMode := C.CString(config.NormalizePlayMode(t.shell.PlayMode))
	defer C.free(unsafe.Pointer(cTrack))
	defer C.free(unsafe.Pointer(cMode))

	b2i := func(v bool) C.int {
		if v {
			return 1
		}
		return 0
	}
	C.mf_tray_update_menu(
		cTrack,
		b2i(t.shell.Playing),
		b2i(t.shell.Liked),
		b2i(t.shell.TrackID != 0),
		cMode,
		b2i(t.cfg.Lyric.Enabled),
		b2i(t.cfg.Lyric.MenuBarEnabled),
		b2i(t.cfg.Lyric.Locked),
		b2i(t.cfg.Lyric.DoubleLine),
	)
}

func (t *TrayController) Close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.mu.Unlock()
	C.mf_tray_destroy()
}
