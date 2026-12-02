//go:build linux && !android

package ui

/*
#cgo LDFLAGS: -lX11
#include <X11/Xlib.h>
#include <X11/Xatom.h>

static void mf_set_net_wm_icon(void *dpy, unsigned long win, const unsigned long *data, int count) {
	if (!dpy || !win || !data || count <= 0) {
		return;
	}
	Display *d = (Display *)dpy;
	Atom atom = XInternAtom(d, "_NET_WM_ICON", False);
	if (atom == None) {
		return;
	}
	XChangeProperty(d, (Window)win, atom, XA_CARDINAL, 32, PropModeReplace, (const unsigned char *)data, count);
	XFlush(d);
}

static void mf_set_motif_borderless(void *dpy, unsigned long win) {
	if (!dpy || !win) {
		return;
	}
	Display *d = (Display *)dpy;
	Atom hints = XInternAtom(d, "_MOTIF_WM_HINTS", False);
	if (hints == None) {
		return;
	}
	struct {
		unsigned long flags;
		unsigned long functions;
		unsigned long decorations;
		long input_mode;
		unsigned long status;
	} mwm = {2, 0, 0, 0, 0};
	XChangeProperty(d, (Window)win, hints, hints, 32, PropModeReplace, (const unsigned char *)&mwm, 5);
	XFlush(d);
}

static int mf_query_x11_placement(void *dpy, unsigned long win, int *ox, int *oy, int *ow, int *oh, int *omax, int *omin, int *ofull) {
	if (!dpy || !win) {
		return 0;
	}
	Display *d = (Display *)dpy;
	Window root = 0;
	int rx = 0, ry = 0;
	unsigned int w = 0, h = 0, bw = 0, depth = 0;
	if (!XGetGeometry(d, (Window)win, &root, &rx, &ry, &w, &h, &bw, &depth)) {
		return 0;
	}
	int tx = rx, ty = ry;
	Window child = 0;
	if (root != 0) {
		XTranslateCoordinates(d, (Window)win, root, 0, 0, &tx, &ty, &child);
	}
	int isMax = 0, isMin = 0, isFull = 0;
	Atom wmState = XInternAtom(d, "_NET_WM_STATE", False);
	Atom maxH = XInternAtom(d, "_NET_WM_STATE_MAXIMIZED_HORZ", False);
	Atom maxV = XInternAtom(d, "_NET_WM_STATE_MAXIMIZED_VERT", False);
	Atom hidden = XInternAtom(d, "_NET_WM_STATE_HIDDEN", False);
	Atom full = XInternAtom(d, "_NET_WM_STATE_FULLSCREEN", False);
	if (wmState != None) {
		Atom actualType = None;
		int actualFormat = 0;
		unsigned long nItems = 0, bytesAfter = 0;
		unsigned char *propData = NULL;
		if (XGetWindowProperty(d, (Window)win, wmState, 0, 64, False, XA_ATOM,
			&actualType, &actualFormat, &nItems, &bytesAfter, &propData) == Success && propData) {
			Atom *atoms = (Atom *)propData;
			int hasH = 0, hasV = 0;
			for (unsigned long i = 0; i < nItems; i++) {
				if (atoms[i] == maxH) hasH = 1;
				if (atoms[i] == maxV) hasV = 1;
				if (atoms[i] == hidden) isMin = 1;
				if (atoms[i] == full) isFull = 1;
			}
			if (hasH && hasV) isMax = 1;
			XFree(propData);
		}
	}
	*ox = tx;
	*oy = ty;
	*ow = (int)w;
	*oh = (int)h;
	*omax = isMax;
	*omin = isMin;
	*ofull = isFull;
	return 1;
}
*/
import "C"

import (
	"context"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/unit"
	"github.com/Scluzlep/musicfox-gui/assets"
	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

var (
	x11IconOnce sync.Once
	x11IconData []C.ulong
)

func getX11NetWMIconData() []C.ulong {
	x11IconOnce.Do(func() {
		var buf []C.ulong
		for _, sz := range []int{64, 32} {
			rgba, err := assets.DecodeIconRGBA(sz)
			if err != nil || rgba == nil {
				continue
			}
			buf = append(buf, C.ulong(sz), C.ulong(sz))
			for y := 0; y < sz; y++ {
				for x := 0; x < sz; x++ {
					c := rgba.RGBAAt(x, y)
					r, g, b := uint32(c.R), uint32(c.G), uint32(c.B)
					if c.A > 0 && c.A < 255 {
						r = min(255, r*255/uint32(c.A))
						g = min(255, g*255/uint32(c.A))
						b = min(255, b*255/uint32(c.A))
					}
					argb := (uint32(c.A) << 24) | (r << 16) | (g << 8) | b
					buf = append(buf, C.ulong(argb))
				}
			}
		}
		x11IconData = buf
	})
	return x11IconData
}

var (
	linuxDarkMu      sync.Mutex
	linuxDarkAt      time.Time
	linuxDarkLast    bool
	gsettingsOnce    sync.Once
	gsettingsPath    string
	linuxPlaceMu     sync.Mutex
	x11DisplayPtr    unsafe.Pointer
	x11WindowHandle  uintptr
	linuxPlaceCached struct {
		x, y, w, h                   int
		maximized, minimized, full, ok bool
	}
)

func platformIsSystemDark() bool {
	if gtk := strings.ToLower(strings.TrimSpace(os.Getenv("GTK_THEME"))); gtk != "" {
		if strings.Contains(gtk, "dark") {
			return true
		}
		if strings.Contains(gtk, "light") {
			return false
		}
	}
	linuxDarkMu.Lock()
	if !linuxDarkAt.IsZero() && time.Since(linuxDarkAt) < 8*time.Second {
		val := linuxDarkLast
		linuxDarkMu.Unlock()
		return val
	}
	linuxDarkMu.Unlock()

	gsettingsOnce.Do(func() {
		if p, err := exec.LookPath("gsettings"); err == nil {
			gsettingsPath = p
		}
	})

	dark := false
	if gsettingsPath != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		out, err := exec.CommandContext(ctx, gsettingsPath, "get", "org.gnome.desktop.interface", "color-scheme").Output()
		cancel()
		if err == nil {
			s := strings.ToLower(strings.TrimSpace(string(out)))
			if strings.Contains(s, "prefer-dark") {
				dark = true
			}
		}
	}

	linuxDarkMu.Lock()
	linuxDarkAt = time.Now()
	linuxDarkLast = dark
	linuxDarkMu.Unlock()
	return dark
}

func platformSystemAccent() (uint8, uint8, uint8, bool) {
	return 0, 0, 0, false
}

func platformInitWindowOptions(savedWin config.UIWindowState) (winOpts []app.Option, initState config.UIWindowState, initMode app.WindowMode, restoreW, restoreH unit.Dp, dpiScale float32) {
	dpiScale = 1.0
	restoreW, restoreH = unit.Dp(1120), unit.Dp(740)
	winOpts = []app.Option{
		app.Title("MusicFox"),
		app.Decorated(false),
		app.MinSize(unit.Dp(860), unit.Dp(580)),
	}
	isWayland := strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != ""
	if savedWin.HasPosition && savedWin.Width > 0 && savedWin.Height > 0 {
		cw, ch := savedWin.Width, savedWin.Height
		if cw < 860 {
			cw = 860
		}
		if ch < 580 {
			ch = 580
		}
		restoreW = unit.Dp(float32(cw))
		restoreH = unit.Dp(float32(ch))
		initState = config.UIWindowState{
			HasPosition: true,
			X:           savedWin.X,
			Y:           savedWin.Y,
			Width:       cw,
			Height:      ch,
			Maximized:   savedWin.Maximized,
		}
		if isWayland {
			// Wayland xdg-shell forbids client-specified global screen coordinates; keep size & maximized state.
			winOpts = append(winOpts, app.Size(restoreW, restoreH))
			if savedWin.Maximized {
				winOpts = append(winOpts, app.Maximized.Option())
			}
		} else {
			winOpts = append(winOpts, app.InitialPlacement(savedWin.X, savedWin.Y, cw, ch, savedWin.Maximized))
		}
	} else {
		winOpts = append(winOpts, app.Size(unit.Dp(1120), unit.Dp(740)))
	}
	initMode = app.Windowed
	if initState.HasPosition && initState.Maximized {
		initMode = app.Maximized
	}
	return winOpts, initState, initMode, restoreW, restoreH, dpiScale
}

func platformMinSizeOptions() []app.Option {
	return []app.Option{app.MinSize(unit.Dp(860), unit.Dp(580))}
}

func refreshX11PlacementFromViewLocked(dpy unsafe.Pointer, win uintptr) {
	if dpy == nil || win == 0 {
		return
	}
	var ox, oy, ow, oh, omax, omin, ofull C.int
	if C.mf_query_x11_placement(dpy, C.ulong(win), &ox, &oy, &ow, &oh, &omax, &omin, &ofull) != 0 {
		linuxPlaceCached.x = int(ox)
		linuxPlaceCached.y = int(oy)
		linuxPlaceCached.w = int(ow)
		linuxPlaceCached.h = int(oh)
		linuxPlaceCached.maximized = omax != 0
		linuxPlaceCached.minimized = omin != 0
		linuxPlaceCached.full = ofull != 0
		linuxPlaceCached.ok = true
	}
}

func platformHandleViewEvent(a *App, ev event.Event) bool {
	if e, ok := ev.(app.X11ViewEvent); ok {
		if e.Valid() && e.Display != nil && e.Window != 0 {
			if data := getX11NetWMIconData(); len(data) > 0 {
				C.mf_set_net_wm_icon(e.Display, C.ulong(e.Window), &data[0], C.int(len(data)))
				runtime.KeepAlive(data)
			}
			C.mf_set_motif_borderless(e.Display, C.ulong(e.Window))
			linuxPlaceMu.Lock()
			x11DisplayPtr = e.Display
			x11WindowHandle = e.Window
			refreshX11PlacementFromViewLocked(e.Display, e.Window)
			linuxPlaceMu.Unlock()
			a.mu.Lock()
			a.hwnd = e.Window
			a.mu.Unlock()
			a.syncWindowState(false)
		}
		return true
	}
	if e, ok := ev.(app.ConfigEvent); ok {
		linuxPlaceMu.Lock()
		dpy, win := x11DisplayPtr, x11WindowHandle
		if dpy != nil && win != 0 {
			refreshX11PlacementFromViewLocked(dpy, win)
		} else if e.Config.Size.X > 0 && e.Config.Size.Y > 0 && e.Config.Mode != app.Fullscreen && e.Config.Mode != app.Minimized {
			a.mu.Lock()
			pxPerDp := a.lastPxPerDp
			if pxPerDp <= 0 {
				pxPerDp = 1
			}
			wDp := int(math.Round(float64(e.Config.Size.X) / float64(pxPerDp)))
			hDp := int(math.Round(float64(e.Config.Size.Y) / float64(pxPerDp)))
			a.mu.Unlock()
			linuxPlaceCached.maximized = e.Config.Mode == app.Maximized
			linuxPlaceCached.minimized = e.Config.Mode == app.Minimized
			linuxPlaceCached.full = e.Config.Mode == app.Fullscreen
			if !linuxPlaceCached.maximized {
				linuxPlaceCached.w = wDp
				linuxPlaceCached.h = hDp
			}
			linuxPlaceCached.ok = true
			a.mu.Lock()
			if a.hwnd == 0 {
				a.hwnd = 1
			}
			a.mu.Unlock()
		}
		linuxPlaceMu.Unlock()
		return true
	}
	return false
}

func platformQueryPlacement(_ uintptr) (x, y, w, h int, maximized, minimized, fullscreen, ok bool) {
	linuxPlaceMu.Lock()
	defer linuxPlaceMu.Unlock()
	if !linuxPlaceCached.ok {
		return 0, 0, 0, 0, false, false, false, false
	}
	return linuxPlaceCached.x, linuxPlaceCached.y, linuxPlaceCached.w, linuxPlaceCached.h, linuxPlaceCached.maximized, linuxPlaceCached.minimized, linuxPlaceCached.full, true
}

func platformDPIForPlacement(_ uintptr, _, _, _, _ int) float32 { return 1.0 }
func platformExitOnDestroy() bool                              { return true }
func platformShowDesktopWindowControls() bool                  { return true }
func platformAllowForeground()                                 {}
func platformStartGUIProcess(exe string) (*os.Process, error) {
	return win32.StartGUIProcess(exe)
}
func platformOpenURL(u string) error         { return win32.OpenURL(u) }
func platformOpenFolder(dir string) error    { return win32.OpenFolder(dir) }
func platformBrowseFolder(title, cur string) (string, bool) {
	for _, cmd := range [][]string{
		{"zenity", "--file-selection", "--directory", "--title=" + title},
		{"kdialog", "--getexistingdirectory", cur},
	} {
		if path, err := exec.LookPath(cmd[0]); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			out, runErr := exec.CommandContext(ctx, path, cmd[1:]...).Output()
			cancel()
			if runErr == nil {
				chosen := strings.TrimSpace(string(out))
				if chosen != "" {
					return chosen, true
				}
			}
			break
		}
	}
	return "", false
}
func (a *App) platformSyncSystemBars(_ ThemePalette, _ bool) {}
