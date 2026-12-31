//go:build darwin && !ios

package ui

import (
	"os"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/unit"
	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/darwin"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

var (
	darwinDarkMu   sync.Mutex
	darwinDarkAt   time.Time
	darwinDarkLast bool

	darwinPlaceMu      sync.Mutex
	darwinViewPtr      uintptr
	darwinPendingPos   config.UIWindowState
	darwinAppliedPos   bool
	darwinPlaceCached  struct {
		x, y, w, h                   int
		maximized, minimized, full, ok bool
	}
)

func platformIsSystemDark() bool {
	darwinDarkMu.Lock()
	if !darwinDarkAt.IsZero() && time.Since(darwinDarkAt) < 3*time.Second {
		v := darwinDarkLast
		darwinDarkMu.Unlock()
		return v
	}
	darwinDarkMu.Unlock()

	dark := darwin.IsDarkMode()

	darwinDarkMu.Lock()
	darwinDarkAt = time.Now()
	darwinDarkLast = dark
	darwinDarkMu.Unlock()
	return dark
}

func platformSystemAccent() (uint8, uint8, uint8, bool) {
	return darwin.SystemAccentColor()
}

func platformInitWindowOptions(savedWin config.UIWindowState) (winOpts []app.Option, initState config.UIWindowState, initMode app.WindowMode, restoreW, restoreH unit.Dp, dpiScale float32) {
	dpiScale = 1.0
	restoreW, restoreH = unit.Dp(1120), unit.Dp(740)
	winOpts = []app.Option{
		app.Title("MusicFox"),
		app.Decorated(false),
		app.MinSize(unit.Dp(860), unit.Dp(580)),
	}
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
		winOpts = append(winOpts, app.Size(restoreW, restoreH))
		if savedWin.Maximized {
			winOpts = append(winOpts, app.Maximized.Option())
		}
		darwinPlaceMu.Lock()
		darwinPendingPos = initState
		darwinAppliedPos = false
		darwinPlaceMu.Unlock()
	} else {
		winOpts = append(winOpts, app.Size(restoreW, restoreH))
		darwinPlaceMu.Lock()
		darwinPendingPos = config.UIWindowState{}
		darwinAppliedPos = true
		darwinPlaceMu.Unlock()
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

func refreshDarwinPlacementLocked(viewPtr uintptr) {
	if viewPtr == 0 {
		return
	}
	x, y, w, h, zoomed, mini, full, ok := darwin.QueryViewFrame(viewPtr)
	if ok {
		darwinPlaceCached.x = x
		darwinPlaceCached.y = y
		darwinPlaceCached.w = w
		darwinPlaceCached.h = h
		darwinPlaceCached.maximized = zoomed
		darwinPlaceCached.minimized = mini
		darwinPlaceCached.full = full
		darwinPlaceCached.ok = true
	}
}

func platformHandleViewEvent(a *App, ev event.Event) bool {
	if e, ok := ev.(app.AppKitViewEvent); ok {
		if e.Valid() && e.View != 0 {
			darwinPlaceMu.Lock()
			darwinViewPtr = e.View
			pending := darwinPendingPos
			needApply := !darwinAppliedPos && pending.HasPosition
			if needApply {
				darwinAppliedPos = true
			}
			darwinPlaceMu.Unlock()

			darwin.ConfigureViewWindow(e.View)
			if needApply && !pending.Maximized {
				darwin.SetViewFrameOrigin(e.View, pending.X, pending.Y, pending.Width, pending.Height)
			}

			darwinPlaceMu.Lock()
			refreshDarwinPlacementLocked(e.View)
			darwinPlaceMu.Unlock()

			a.mu.Lock()
			a.hwnd = e.View
			a.mu.Unlock()
			a.syncWindowState(false)
		}
		return true
	}
	if _, ok := ev.(app.ConfigEvent); ok {
		darwinPlaceMu.Lock()
		vp := darwinViewPtr
		if vp != 0 {
			refreshDarwinPlacementLocked(vp)
		}
		darwinPlaceMu.Unlock()
		return true
	}
	return false
}

func platformQueryPlacement(hwnd uintptr) (x, y, w, h int, maximized, minimized, fullscreen, ok bool) {
	darwinPlaceMu.Lock()
	vp := darwinViewPtr
	if vp == 0 {
		vp = hwnd
	}
	if vp != 0 {
		refreshDarwinPlacementLocked(vp)
	}
	c := darwinPlaceCached
	darwinPlaceMu.Unlock()
	if !c.ok {
		return 0, 0, 0, 0, false, false, false, false
	}
	return c.x, c.y, c.w, c.h, c.maximized, c.minimized, c.full, true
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
	return darwin.BrowseFolder(title, cur)
}
func (a *App) platformSyncSystemBars(_ ThemePalette, _ bool) {}
