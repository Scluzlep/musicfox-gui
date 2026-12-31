//go:build darwin && !ios

package ui

import (
	"math"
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

	darwinFrameOnce   sync.Once
	darwinPlaceMu     sync.Mutex
	darwinViewPtr     uintptr
	darwinPendingPos  config.UIWindowState
	darwinAppliedPos  bool
	darwinPlaceCached struct {
		x, y, w, h                     int
		maximized, minimized, full, ok bool
	}
)

func ensureDarwinFrameCallback() {
	darwinFrameOnce.Do(func() {
		darwin.SetWindowFrameCallback(updateDarwinPlacementCache)
	})
}

func updateDarwinPlacementCache(x, y, w, h int, zoomed, mini, full bool) {
	darwinPlaceMu.Lock()
	darwinPlaceCached.x = x
	darwinPlaceCached.y = y
	darwinPlaceCached.w = w
	darwinPlaceCached.h = h
	darwinPlaceCached.maximized = zoomed
	darwinPlaceCached.minimized = mini
	darwinPlaceCached.full = full
	darwinPlaceCached.ok = true
	darwinPlaceMu.Unlock()
}

func updateDarwinPlacementFromConfig(a *App, e app.ConfigEvent) {
	if e.Config.Size.X <= 0 || e.Config.Size.Y <= 0 {
		return
	}
	a.mu.Lock()
	pxPerDp := a.lastPxPerDp
	if pxPerDp <= 0 {
		pxPerDp = 1
	}
	a.mu.Unlock()
	wDp := int(math.Round(float64(e.Config.Size.X) / float64(pxPerDp)))
	hDp := int(math.Round(float64(e.Config.Size.Y) / float64(pxPerDp)))

	darwinPlaceMu.Lock()
	darwinPlaceCached.maximized = e.Config.Mode == app.Maximized
	darwinPlaceCached.minimized = e.Config.Mode == app.Minimized
	darwinPlaceCached.full = e.Config.Mode == app.Fullscreen
	if !darwinPlaceCached.ok || (!darwinPlaceCached.maximized && !darwinPlaceCached.minimized && !darwinPlaceCached.full) {
		darwinPlaceCached.w = wDp
		darwinPlaceCached.h = hDp
		darwinPlaceCached.ok = true
	}
	darwinPlaceMu.Unlock()
}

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
	ensureDarwinFrameCallback()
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

func platformHandleViewEvent(a *App, ev event.Event) bool {
	ensureDarwinFrameCallback()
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

			// Must be 100% async: gio_createWindow triggers AppKitViewEvent synchronously
			// on Thread 0 while blocking until the Go UI loop returns to consume the event.
			darwin.AttachViewWindow(e.View, needApply && !pending.Maximized, pending.X, pending.Y, pending.Width, pending.Height)

			a.mu.Lock()
			a.hwnd = e.View
			a.mu.Unlock()
			a.syncWindowState(false)
		} else {
			darwinPlaceMu.Lock()
			darwinViewPtr = 0
			darwinPlaceMu.Unlock()
			darwin.DetachViewWindow()
		}
		return true
	}
	if e, ok := ev.(app.ConfigEvent); ok {
		updateDarwinPlacementFromConfig(a, e)
		darwinPlaceMu.Lock()
		vp := darwinViewPtr
		darwinPlaceMu.Unlock()
		if vp != 0 {
			darwin.RefreshViewFrameAsync(vp)
		}
		return true
	}
	return false
}

// platformQueryPlacement reads only the cached frame updated by async NSWindow notifications
// and ConfigEvent so callers never block on the Cocoa main thread.
func platformQueryPlacement(_ uintptr) (x, y, w, h int, maximized, minimized, fullscreen, ok bool) {
	darwinPlaceMu.Lock()
	c := darwinPlaceCached
	darwinPlaceMu.Unlock()
	if !c.ok {
		return 0, 0, 0, 0, false, false, false, false
	}
	return c.x, c.y, c.w, c.h, c.maximized, c.minimized, c.full, true
}

func platformDPIForPlacement(_ uintptr, _, _, _, _ int) float32 { return 1.0 }
func platformExitOnDestroy() bool             { return true }
func platformShowDesktopWindowControls() bool { return false }
func platformTopLeftInset(mode app.WindowMode) unit.Dp {
	if mode == app.Fullscreen {
		return 0
	}
	return unit.Dp(68)
}
func platformAllowForeground() {}
func platformStartGUIProcess(exe string) (*os.Process, error) {
	return win32.StartGUIProcess(exe)
}
func platformOpenURL(u string) error      { return win32.OpenURL(u) }
func platformOpenFolder(dir string) error { return win32.OpenFolder(dir) }
func platformBrowseFolder(title, cur string) (string, bool) {
	return darwin.BrowseFolder(title, cur)
}
func (a *App) platformSyncSystemBars(pal ThemePalette, npOpen bool) {
	darwinPlaceMu.Lock()
	vp := darwinViewPtr
	darwinPlaceMu.Unlock()
	if vp == 0 {
		return
	}
	wantDark := pal.Dark || npOpen
	a.mu.Lock()
	changed := !a.lastBarColSet || a.lastBarLightIcons != wantDark
	if changed {
		a.lastBarLightIcons = wantDark
		a.lastBarColSet = true
	}
	a.mu.Unlock()
	if changed {
		darwin.SetViewAppearance(vp, wantDark)
	}
}
