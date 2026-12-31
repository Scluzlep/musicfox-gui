//go:build darwin && !ios

package darwin

/*
#cgo CFLAGS: -fobjc-arc -mmacosx-version-min=13.0
#cgo LDFLAGS: -framework AppKit -framework CoreFoundation -framework CoreGraphics -framework CoreText -framework MediaPlayer -framework Carbon -framework CoreAudio -framework AudioToolbox
#include "darwin_bridge.h"
*/
import "C"

import (
	"runtime"
	"sync/atomic"
)

var mainLoopStopped atomic.Bool

// RunMainLoop locks the calling goroutine (must be main.main on thread 0),
// runs work in a background goroutine, and drives the macOS NSApplication
// accessory run loop on the main thread until work returns.
func RunMainLoop(work func() int) int {
	runtime.LockOSThread()
	mainLoopStopped.Store(false)

	C.mf_app_prepare_accessory()

	exitCh := make(chan int, 1)
	go func() {
		code := work()
		mainLoopStopped.Store(true)
		C.mf_app_stop_loop()
		exitCh <- code
	}()

	if !mainLoopStopped.Load() {
		C.mf_app_run_loop()
	}
	return <-exitCh
}
