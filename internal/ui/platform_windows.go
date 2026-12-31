//go:build windows

package ui

import (
	"math"
	"os"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/unit"
	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

func platformIsSystemDark() bool {
	return win32.IsSystemDarkMode()
}

func platformSystemAccent() (uint8, uint8, uint8, bool) {
	return win32.SystemAccentColor()
}

func platformInitWindowOptions(savedWin config.UIWindowState) (winOpts []app.Option, initState config.UIWindowState, initMode app.WindowMode, restoreW, restoreH unit.Dp, dpiScale float32) {
	restoreW, restoreH = unit.Dp(1120), unit.Dp(740)
	winOpts = []app.Option{
		app.Title("MusicFox"),
		app.Decorated(false),
		app.MinSize(unit.Dp(860), unit.Dp(580)),
	}
	if savedWin.HasPosition && savedWin.Width > 0 && savedWin.Height > 0 {
		dpiScale = win32.DPIAtRect(savedWin.X, savedWin.Y, savedWin.Width, savedWin.Height)
		if dpiScale <= 0 {
			dpiScale = 1.0
		}
		minW := int(math.Round(float64(860 * dpiScale)))
		minH := int(math.Round(float64(580 * dpiScale)))
		cx, cy, cw, ch := win32.ClampWindowRectToMonitors(savedWin.X, savedWin.Y, savedWin.Width, savedWin.Height, minW, minH)
		restoreW = unit.Dp(float32(cw) / dpiScale)
		restoreH = unit.Dp(float32(ch) / dpiScale)
		initState = config.UIWindowState{
			HasPosition: true,
			X:           cx,
			Y:           cy,
			Width:       cw,
			Height:      ch,
			Maximized:   savedWin.Maximized,
		}
		winOpts = append(winOpts, app.InitialPlacement(cx, cy, cw, ch, savedWin.Maximized))
	} else {
		dpiScale = win32.DPIAtRect(0, 0, 1120, 740)
		if dpiScale <= 0 {
			dpiScale = 1.0
		}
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

func platformHandleViewEvent(a *App, ev event.Event) bool {
	if e, ok := ev.(app.Win32ViewEvent); ok {
		if e.HWND != 0 {
			a.mu.Lock()
			a.hwnd = e.HWND
			a.mu.Unlock()
			a.syncWindowState(false)
		}
		return true
	}
	return false
}

func platformQueryPlacement(hwnd uintptr) (x, y, w, h int, maximized, minimized, fullscreen, ok bool) {
	if hwnd == 0 {
		return 0, 0, 0, 0, false, false, false, false
	}
	info, ok := win32.QueryWindowPlacement(hwnd)
	if !ok {
		return 0, 0, 0, 0, false, false, false, false
	}
	return info.NormalX, info.NormalY, info.NormalW, info.NormalH, info.Maximized, info.Minimized, info.Fullscreen, true
}

func platformDPIForPlacement(hwnd uintptr, x, y, w, h int) float32 {
	dpi := win32.DPIAtRect(x, y, w, h)
	if dpi <= 0 && hwnd != 0 {
		dpi = win32.WindowDPI(hwnd)
	}
	return dpi
}

func platformExitOnDestroy() bool             { return true }
func platformShowDesktopWindowControls() bool { return true }
func platformTopLeftInset(_ app.WindowMode) unit.Dp {
	return 0
}
func platformAllowForeground() { win32.AllowForeground() }
func platformStartGUIProcess(exe string) (*os.Process, error) {
	return win32.StartGUIProcess(exe)
}
func platformOpenURL(u string) error         { return win32.OpenURL(u) }
func platformOpenFolder(dir string) error    { return win32.OpenFolder(dir) }
func platformBrowseFolder(title, cur string) (string, bool) {
	return win32.BrowseFolder(title, cur)
}
func (a *App) platformSyncSystemBars(_ ThemePalette, _ bool) {}
