//go:build android

package ui

import (
	"image/color"
	"os"
	"sync"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/unit"
	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

var (
	androidDarkMu   sync.RWMutex
	androidDarkHook func() bool
)

// RegisterAndroidDarkModeProvider registers a callback querying Android Configuration.uiMode.
func RegisterAndroidDarkModeProvider(fn func() bool) {
	androidDarkMu.Lock()
	androidDarkHook = fn
	androidDarkMu.Unlock()
}

func platformIsSystemDark() bool {
	androidDarkMu.RLock()
	fn := androidDarkHook
	androidDarkMu.RUnlock()
	if fn != nil {
		return fn()
	}
	return false
}

func platformSystemAccent() (uint8, uint8, uint8, bool) {
	return 0, 0, 0, false
}

func platformInitWindowOptions(_ config.UIWindowState) (winOpts []app.Option, initState config.UIWindowState, initMode app.WindowMode, restoreW, restoreH unit.Dp, dpiScale float32) {
	return []app.Option{
		app.Title("MusicFox"),
	}, config.UIWindowState{}, app.Windowed, 0, 0, 1.0
}

func platformMinSizeOptions() []app.Option { return nil }

func platformHandleViewEvent(_ *App, _ event.Event) bool { return false }

func platformQueryPlacement(_ uintptr) (x, y, w, h int, maximized, minimized, fullscreen, ok bool) {
	return 0, 0, 0, 0, false, false, false, false
}

func platformDPIForPlacement(_ uintptr, _, _, _, _ int) float32 { return 1.0 }

// Android keeps the Go core & PlaybackService alive even when Activity/GioView is destroyed.
func platformExitOnDestroy() bool             { return false }
func platformShowDesktopWindowControls() bool { return false }
func platformAllowForeground()                {}
func platformStartGUIProcess(_ string) (*os.Process, error) {
	return nil, os.ErrInvalid
}
func platformOpenURL(u string) error         { return win32.OpenURL(u) }
func platformOpenFolder(dir string) error    { return win32.OpenFolder(dir) }
func platformBrowseFolder(_, _ string) (string, bool) {
	return "", false
}

func (a *App) platformSyncSystemBars(pal ThemePalette) {
	if a.win == nil {
		return
	}
	col := color.NRGBA{R: pal.Bg.R, G: pal.Bg.G, B: pal.Bg.B, A: 255}
	a.mu.Lock()
	changed := !a.lastBarColSet || a.lastBarColor != col
	if changed {
		a.lastBarColor = col
		a.lastBarColSet = true
	}
	a.mu.Unlock()
	if changed {
		a.win.Option(app.StatusColor(col), app.NavigationColor(col))
		callAndroidSystemBarsSync(pal.Dark)
	}
}
