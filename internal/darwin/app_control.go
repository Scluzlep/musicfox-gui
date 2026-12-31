//go:build darwin && !ios

package darwin

/*
#include <stdlib.h>
#include "darwin_bridge.h"
*/
import "C"

import "unsafe"

// ActivatePID brings the given running application PID to the foreground.
func ActivatePID(pid int) bool {
	if pid <= 0 {
		return false
	}
	return C.mf_activate_pid(C.int(pid)) != 0
}

// ActivateByName brings a matching running application (by localizedName or executable name) to the foreground.
func ActivateByName(name string) bool {
	if name == "" {
		return false
	}
	cs := C.CString(name)
	defer C.free(unsafe.Pointer(cs))
	return C.mf_activate_by_name(cs) != 0
}

// TerminatePID requests graceful termination of the given running application PID.
func TerminatePID(pid int) bool {
	if pid <= 0 {
		return false
	}
	return C.mf_terminate_pid(C.int(pid)) != 0
}

// IsDarkMode reports whether macOS is currently in Dark Mode.
func IsDarkMode() bool {
	return C.mf_is_dark_mode() != 0
}

// SystemAccentColor returns the macOS system accent color RGB if customized.
func SystemAccentColor() (uint8, uint8, uint8, bool) {
	var r, g, b C.uint8_t
	if C.mf_system_accent_rgb(&r, &g, &b) != 0 {
		return uint8(r), uint8(g), uint8(b), true
	}
	return 0, 0, 0, false
}

// BrowseFolder opens a native macOS folder selection dialog.
func BrowseFolder(title, initialDir string) (string, bool) {
	ct := C.CString(title)
	defer C.free(unsafe.Pointer(ct))
	ci := C.CString(initialDir)
	defer C.free(unsafe.Pointer(ci))
	var out [4096]C.char
	if C.mf_browse_folder(ct, ci, &out[0], C.int(len(out))) != 0 {
		return C.GoString(&out[0]), true
	}
	return "", false
}

// QueryViewFrame returns top-left screen coordinates and state for a Gio NSView pointer.
func QueryViewFrame(viewPtr uintptr) (x, y, w, h int, zoomed, mini, fullscreen, ok bool) {
	if viewPtr == 0 {
		return 0, 0, 0, 0, false, false, false, false
	}
	var cx, cy, cw, ch, cz, cm, cf, cok C.int
	C.mf_view_query_frame(C.uintptr_t(viewPtr), &cx, &cy, &cw, &ch, &cz, &cm, &cf, &cok)
	return int(cx), int(cy), int(cw), int(ch), cz != 0, cm != 0, cf != 0, cok != 0
}

// SetViewFrameOrigin moves and sizes the NSWindow hosting viewPtr using top-left coordinates.
func SetViewFrameOrigin(viewPtr uintptr, x, y, w, h int) {
	if viewPtr == 0 {
		return
	}
	C.mf_view_set_frame_origin(C.uintptr_t(viewPtr), C.int(x), C.int(y), C.int(w), C.int(h))
}

// ConfigureViewWindow applies MusicFox frameless window settings to the Gio NSWindow.
func ConfigureViewWindow(viewPtr uintptr) {
	if viewPtr == 0 {
		return
	}
	C.mf_view_configure_window(C.uintptr_t(viewPtr))
}
