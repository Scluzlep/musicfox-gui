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

// AttachViewWindow asynchronously configures the NSWindow hosting viewPtr, optionally applies
// saved top-left coordinates, attaches frame notifications, and raises the window on the main queue.
func AttachViewWindow(viewPtr uintptr, applyPos bool, x, y, w, h int) {
	if viewPtr == 0 {
		return
	}
	ap := C.int(0)
	if applyPos {
		ap = 1
	}
	C.mf_view_attach_window(C.uintptr_t(viewPtr), ap, C.int(x), C.int(y), C.int(w), C.int(h))
}

// DetachViewWindow asynchronously unregisters window frame notifications.
func DetachViewWindow() {
	C.mf_view_detach_window()
}

// RefreshViewFrameAsync asynchronously requests an updated window frame callback from the main queue.
func RefreshViewFrameAsync(viewPtr uintptr) {
	if viewPtr == 0 {
		return
	}
	C.mf_view_refresh_frame_async(C.uintptr_t(viewPtr))
}

// SetViewAppearance asynchronously updates the hosting NSWindow appearance to Dark Aqua or Aqua.
func SetViewAppearance(viewPtr uintptr, dark bool) {
	if viewPtr == 0 {
		return
	}
	d := C.int(0)
	if dark {
		d = 1
	}
	C.mf_view_set_appearance(C.uintptr_t(viewPtr), d)
}
