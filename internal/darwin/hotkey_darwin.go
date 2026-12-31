//go:build darwin && !ios

package darwin

/*
#include "darwin_bridge.h"
*/
import "C"

import (
	"sync"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

const (
	hkTogglePlay      uint32 = 1
	hkNextTrack       uint32 = 2
	hkPrevTrack       uint32 = 3
	hkLikeTrack       uint32 = 4
	hkToggleLyricLock uint32 = 5
	hkToggleLyric     uint32 = 6
)

// Carbon modifier masks (from <Carbon/Carbon.h> HIToolbox/Events.h)
const (
	carbonCmdKey     uint32 = 1 << 8
	carbonShiftKey   uint32 = 1 << 9
	carbonOptionKey  uint32 = 1 << 11
	carbonControlKey uint32 = 1 << 12
)

type HotkeyManager struct {
	mu        sync.Mutex
	hotkeys   config.HotkeysConfig
	suspended bool
	closed    bool
}

func StartHotkeys(cfg config.Config) *HotkeyManager {
	C.mf_hotkeys_init()
	h := &HotkeyManager{hotkeys: cfg.Hotkeys}
	h.rebindLocked()
	return h
}

func (h *HotkeyManager) ApplyConfig(cfg config.Config) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.hotkeys = cfg.Hotkeys
	h.rebindLocked()
}

func (h *HotkeyManager) SetSuspended(suspended bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.suspended == suspended {
		return
	}
	h.suspended = suspended
	h.rebindLocked()
}

func (h *HotkeyManager) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	h.mu.Unlock()
	C.mf_hotkeys_destroy()
}

func (h *HotkeyManager) rebindLocked() {
	if h.suspended {
		C.mf_hotkeys_clear()
		return
	}
	slots := []struct {
		id   uint32
		bind config.HotkeyBinding
	}{
		{hkTogglePlay, h.hotkeys.TogglePlay},
		{hkNextTrack, h.hotkeys.NextTrack},
		{hkPrevTrack, h.hotkeys.PrevTrack},
		{hkLikeTrack, h.hotkeys.LikeTrack},
		{hkToggleLyricLock, h.hotkeys.ToggleLyricLock},
		{hkToggleLyric, h.hotkeys.ToggleLyric},
	}
	specs := make([]C.mf_hotkey_spec_t, 0, len(slots))
	for _, s := range slots {
		kc, ok := vkToMacKeyCode(s.bind.VK)
		if !ok {
			continue
		}
		specs = append(specs, C.mf_hotkey_spec_t{
			id:      C.uint32_t(s.id),
			keycode: C.uint32_t(kc),
			mods:    C.uint32_t(configModsToCarbon(s.bind.Modifiers)),
		})
	}
	if len(specs) == 0 {
		C.mf_hotkeys_clear()
		return
	}
	C.mf_hotkeys_set(&specs[0], C.int(len(specs)))
}

func configModsToCarbon(m uint32) uint32 {
	var out uint32
	if m&config.ModControl != 0 {
		out |= carbonControlKey
	}
	if m&config.ModAlt != 0 {
		out |= carbonOptionKey
	}
	if m&config.ModShift != 0 {
		out |= carbonShiftKey
	}
	if m&config.ModWin != 0 {
		out |= carbonCmdKey
	}
	return out
}

// vkToMacKeyCode maps Windows/config virtual key codes to macOS HIToolbox kVK_* key codes.
func vkToMacKeyCode(vk uint32) (uint32, bool) {
	switch vk {
	case 'A':
		return 0x00, true
	case 'S':
		return 0x01, true
	case 'D':
		return 0x02, true
	case 'F':
		return 0x03, true
	case 'H':
		return 0x04, true
	case 'G':
		return 0x05, true
	case 'Z':
		return 0x06, true
	case 'X':
		return 0x07, true
	case 'C':
		return 0x08, true
	case 'V':
		return 0x09, true
	case 'B':
		return 0x0B, true
	case 'Q':
		return 0x0C, true
	case 'W':
		return 0x0D, true
	case 'E':
		return 0x0E, true
	case 'R':
		return 0x0F, true
	case 'Y':
		return 0x10, true
	case 'T':
		return 0x11, true
	case '1':
		return 0x12, true
	case '2':
		return 0x13, true
	case '3':
		return 0x14, true
	case '4':
		return 0x15, true
	case '6':
		return 0x16, true
	case '5':
		return 0x17, true
	case 0xBB: // =
		return 0x18, true
	case '9':
		return 0x19, true
	case '7':
		return 0x1A, true
	case 0xBD: // -
		return 0x1B, true
	case '8':
		return 0x1C, true
	case '0':
		return 0x1D, true
	case 0xDD: // ]
		return 0x1E, true
	case 'O':
		return 0x1F, true
	case 'U':
		return 0x20, true
	case 0xDB: // [
		return 0x21, true
	case 'I':
		return 0x22, true
	case 'P':
		return 0x23, true
	case 0x0D: // Return
		return 0x24, true
	case 'L':
		return 0x25, true
	case 'J':
		return 0x26, true
	case 0xDE: // '
		return 0x27, true
	case 'K':
		return 0x28, true
	case 0xBA: // ;
		return 0x29, true
	case 0xDC: // \
		return 0x2A, true
	case 0xBC: // ,
		return 0x2B, true
	case 0xBF: // /
		return 0x2C, true
	case 'N':
		return 0x2D, true
	case 'M':
		return 0x2E, true
	case 0xBE: // .
		return 0x2F, true
	case 0x20: // Space
		return 0x31, true
	case 0xC0: // `
		return 0x32, true
	case 0x2E: // Forward delete
		return 0x75, true
	case 0x24: // Home
		return 0x73, true
	case 0x21: // PageUp
		return 0x74, true
	case 0x23: // End
		return 0x77, true
	case 0x22: // PageDown
		return 0x79, true
	case 0x25: // Left
		return 0x7B, true
	case 0x27: // Right
		return 0x7C, true
	case 0x28: // Down
		return 0x7D, true
	case 0x26: // Up
		return 0x7E, true
	case 0x70: // F1
		return 0x7A, true
	case 0x71: // F2
		return 0x78, true
	case 0x72: // F3
		return 0x63, true
	case 0x73: // F4
		return 0x76, true
	case 0x74: // F5
		return 0x60, true
	case 0x75: // F6
		return 0x61, true
	case 0x76: // F7
		return 0x62, true
	case 0x77: // F8
		return 0x64, true
	case 0x78: // F9
		return 0x65, true
	case 0x79: // F10
		return 0x6D, true
	case 0x7A: // F11
		return 0x67, true
	case 0x7B: // F12
		return 0x6F, true
	default:
		return 0, false
	}
}
