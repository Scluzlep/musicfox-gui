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
	mu                                   sync.Mutex
	closed                               bool
	cfg                                  config.Config
	shell                                ShellState
	lastLyr                              string
	lastShow                             bool
	lastStart, lastDuration, lastElapsed int64
	lastPlaying                          bool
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
	t := &TrayController{}
	t.ApplyConfig(cfg)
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
	prev := t.cfg.Lyric
	t.cfg = cfg
	t.syncMenuLocked()
	show := cfg.Lyric.MenuBarEnabled
	if t.lastShow != show || (show && (prev.MenuBarFixed != cfg.Lyric.MenuBarFixed || prev.MenuBarWidth != cfg.Lyric.MenuBarWidth)) {
		t.lastShow = show
		t.pushLyricLocked()
	}
	t.mu.Unlock()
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
	changed := t.shouldPushLyricLocked(strings.TrimSpace(ov.Line1), show)
	delta := ov.LineElapsedMs - t.lastElapsed
	timingChanged := delta < -100 || delta > 450 || t.lastStart != ov.LineStartMs || t.lastDuration != ov.LineDurationMs || t.lastPlaying != ov.Playing
	t.lastElapsed = ov.LineElapsedMs
	t.lastStart, t.lastDuration, t.lastPlaying = ov.LineStartMs, ov.LineDurationMs, ov.Playing
	if changed || (show && timingChanged) {
		t.pushLyricLocked()
	}
	t.mu.Unlock()
}

// Enqueue on the main queue under the lock so a stale line cannot override a
// newer width or re-enable the lyric after the user has switched it off.
func (t *TrayController) pushLyricLocked() {
	cs := C.CString(t.lastLyr)
	defer C.free(unsafe.Pointer(cs))
	var show, fixed, playing C.int
	if t.lastShow {
		show = 1
	}
	if t.cfg.Lyric.MenuBarFixed {
		fixed = 1
	}
	if t.lastPlaying {
		playing = 1
	}
	width := config.DefaultMenuBarWidth
	if t.cfg.Lyric.MenuBarFixed && t.cfg.Lyric.MenuBarWidth > 0 {
		width = t.cfg.Lyric.MenuBarWidth
	}
	C.mf_tray_update_lyric(cs, show, fixed, C.int(width), C.double(t.lastDuration)/1000, C.double(t.lastElapsed)/1000, playing)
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
