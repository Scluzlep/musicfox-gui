//go:build android

package ui

import "sync"

var (
	androidBarSyncMu   sync.RWMutex
	androidBarSyncHook func(lightIcons bool)

	androidOverlayMu   sync.RWMutex
	androidHasOverlay  func() bool
	androidReqOverlay  func()
)

// RegisterAndroidSystemBarsSync registers a callback updating Android status/nav bar icon polarity.
func RegisterAndroidSystemBarsSync(fn func(lightIcons bool)) {
	androidBarSyncMu.Lock()
	androidBarSyncHook = fn
	androidBarSyncMu.Unlock()
}

// RegisterAndroidOverlayHooks registers Android SYSTEM_ALERT_WINDOW permission check/request hooks.
func RegisterAndroidOverlayHooks(hasPerm func() bool, reqPerm func()) {
	androidOverlayMu.Lock()
	androidHasOverlay = hasPerm
	androidReqOverlay = reqPerm
	androidOverlayMu.Unlock()
}

func callAndroidSystemBarsSync(lightIcons bool) {
	androidBarSyncMu.RLock()
	fn := androidBarSyncHook
	androidBarSyncMu.RUnlock()
	if fn != nil {
		fn(lightIcons)
	}
}

func platformHasOverlayPermission() bool {
	androidOverlayMu.RLock()
	fn := androidHasOverlay
	androidOverlayMu.RUnlock()
	if fn != nil {
		return fn()
	}
	return true
}

func platformRequestOverlayPermission() {
	androidOverlayMu.RLock()
	fn := androidReqOverlay
	androidOverlayMu.RUnlock()
	if fn != nil {
		fn()
	}
}
