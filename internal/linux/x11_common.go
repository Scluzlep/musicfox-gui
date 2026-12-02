//go:build linux && !android

package linux

/*
#cgo linux pkg-config: x11
#include <X11/Xlib.h>

static int mf_x11_nonfatal_handler(Display *dpy, XErrorEvent *ev) {
	(void)dpy;
	(void)ev;
	return 0;
}

static void mf_x11_init_handlers(void) {
	XInitThreads();
	XSetErrorHandler(mf_x11_nonfatal_handler);
}
*/
import "C"

import "sync"

var x11InitOnce sync.Once

func ensureX11Init() {
	x11InitOnce.Do(func() {
		C.mf_x11_init_handlers()
	})
}
