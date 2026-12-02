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
*/
import "C"

import (
	"context"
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
					argb := (uint32(c.A) << 24) | (uint32(c.R) << 16) | (uint32(c.G) << 8) | uint32(c.B)
					buf = append(buf, C.ulong(argb))
				}
			}
		}
		x11IconData = buf
	})
	return x11IconData
}

var (
	linuxDarkMu   sync.Mutex
	linuxDarkAt   time.Time
	linuxDarkLast bool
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
	if !linuxDarkAt.IsZero() && time.Since(linuxDarkAt) < 1200*time.Millisecond {
		val := linuxDarkLast
		linuxDarkMu.Unlock()
		return val
	}
	linuxDarkMu.Unlock()

	dark := false
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	out, err := exec.CommandContext(ctx, "gsettings", "get", "org.gnome.desktop.interface", "color-scheme").Output()
	cancel()
	if err == nil {
		s := strings.ToLower(strings.TrimSpace(string(out)))
		if strings.Contains(s, "prefer-dark") {
			dark = true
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

func platformHandleViewEvent(_ *App, ev event.Event) bool {
	if e, ok := ev.(app.X11ViewEvent); ok {
		if e.Valid() && e.Display != nil && e.Window != 0 {
			if data := getX11NetWMIconData(); len(data) > 0 {
				C.mf_set_net_wm_icon(e.Display, C.ulong(e.Window), &data[0], C.int(len(data)))
				runtime.KeepAlive(data)
			}
		}
		return true
	}
	return false
}

func platformQueryPlacement(_ uintptr) (x, y, w, h int, maximized, minimized, fullscreen, ok bool) {
	return 0, 0, 0, 0, false, false, false, false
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
func (a *App) platformSyncSystemBars(_ ThemePalette) {}
