//go:build darwin && !ios

package darwin

/*
#include <stdint.h>
*/
import "C"

import "sync"

var (
	bridgeMu      sync.RWMutex
	bridgeCB      ActionCallbacks
	windowFrameMu sync.RWMutex
	windowFrameCB func(x, y, w, h int, zoomed, mini, fullscreen bool)
)

// SetWindowFrameCallback registers an in-memory cache updater for async NSWindow frame notifications.
// The callback runs synchronously on the Cocoa main thread and must never block or call back into AppKit.
func SetWindowFrameCallback(fn func(x, y, w, h int, zoomed, mini, fullscreen bool)) {
	windowFrameMu.Lock()
	windowFrameCB = fn
	windowFrameMu.Unlock()
}

func setBridgeCallbacks(cb ActionCallbacks) {
	bridgeMu.Lock()
	bridgeCB = cb
	bridgeMu.Unlock()
}

func clearBridgeCallbacks() {
	bridgeMu.Lock()
	bridgeCB = ActionCallbacks{}
	bridgeMu.Unlock()
}

func getBridgeCallbacks() ActionCallbacks {
	bridgeMu.RLock()
	cb := bridgeCB
	bridgeMu.RUnlock()
	return cb
}

//export goDarwinOnTrayAction
func goDarwinOnTrayAction(code C.int) {
	cb := getBridgeCallbacks()
	switch int(code) {
	case 1: // open UI
		if cb.OnOpenUI != nil {
			go cb.OnOpenUI()
		}
	case 2: // toggle play
		if cb.OnToggle != nil {
			go cb.OnToggle()
		}
	case 3: // prev
		if cb.OnPrev != nil {
			go cb.OnPrev()
		}
	case 4: // next
		if cb.OnNext != nil {
			go cb.OnNext()
		}
	case 5: // like
		if cb.OnLike != nil {
			go cb.OnLike()
		}
	case 6: // toggle desktop lyric enabled
		if cb.OnToggleEnabled != nil {
			go cb.OnToggleEnabled()
		}
	case 7: // toggle menu bar lyric
		if cb.OnToggleMenuBar != nil {
			go cb.OnToggleMenuBar()
		}
	case 8: // toggle lyric lock
		if cb.OnToggleLock != nil {
			go cb.OnToggleLock()
		}
	case 9: // toggle double line
		if cb.OnToggleDouble != nil {
			go cb.OnToggleDouble()
		}
	case 10: // reset top edge
		if cb.OnResetTopEdge != nil {
			go cb.OnResetTopEdge()
		}
	case 11: // open settings
		if cb.OnOpenSettings != nil {
			go cb.OnOpenSettings()
		}
	case 12: // quit
		if cb.OnQuit != nil {
			go cb.OnQuit()
		}
	case 20: // mode loop
		if cb.OnSetPlayMode != nil {
			go cb.OnSetPlayMode("loop")
		}
	case 21: // mode list
		if cb.OnSetPlayMode != nil {
			go cb.OnSetPlayMode("list")
		}
	case 22: // mode single
		if cb.OnSetPlayMode != nil {
			go cb.OnSetPlayMode("single")
		}
	case 23: // mode shuffle
		if cb.OnSetPlayMode != nil {
			go cb.OnSetPlayMode("shuffle")
		}
	}
}

//export goDarwinOnMediaCommand
func goDarwinOnMediaCommand(code C.int, posMs C.int64_t) {
	cb := getBridgeCallbacks()
	switch int(code) {
	case 1:
		if cb.OnPlay != nil {
			go cb.OnPlay()
		} else if cb.OnToggle != nil {
			go cb.OnToggle()
		}
	case 2:
		if cb.OnPause != nil {
			go cb.OnPause()
		} else if cb.OnToggle != nil {
			go cb.OnToggle()
		}
	case 3:
		if cb.OnToggle != nil {
			go cb.OnToggle()
		}
	case 4:
		if cb.OnNext != nil {
			go cb.OnNext()
		}
	case 5:
		if cb.OnPrev != nil {
			go cb.OnPrev()
		}
	case 6:
		if cb.OnSeek != nil {
			go cb.OnSeek(int64(posMs))
		}
	}
}

//export goDarwinOnHotkey
func goDarwinOnHotkey(id C.uint32_t) {
	cb := getBridgeCallbacks()
	switch uint32(id) {
	case hkTogglePlay:
		if cb.OnToggle != nil {
			go cb.OnToggle()
		}
	case hkNextTrack:
		if cb.OnNext != nil {
			go cb.OnNext()
		}
	case hkPrevTrack:
		if cb.OnPrev != nil {
			go cb.OnPrev()
		}
	case hkLikeTrack:
		if cb.OnLike != nil {
			go cb.OnLike()
		}
	case hkToggleLyricLock:
		if cb.OnToggleLock != nil {
			go cb.OnToggleLock()
		}
	case hkToggleLyric:
		if cb.OnToggleEnabled != nil {
			go cb.OnToggleEnabled()
		}
	}
}

//export goDarwinOnOverlayPositionSaved
func goDarwinOnOverlayPositionSaved(x C.int, y C.int, width C.int, fontSize C.float) {
	cb := getBridgeCallbacks()
	if cb.OnPositionSaved != nil {
		go cb.OnPositionSaved(int(x), int(y), int(width), float32(fontSize))
	}
}

//export goDarwinOnWindowFrameChanged
func goDarwinOnWindowFrameChanged(x, y, w, h, zoomed, mini, fullscreen C.int) {
	windowFrameMu.RLock()
	fn := windowFrameCB
	windowFrameMu.RUnlock()
	if fn != nil {
		fn(int(x), int(y), int(w), int(h), zoomed != 0, mini != 0, fullscreen != 0)
	}
}
