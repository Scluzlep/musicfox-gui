//go:build !windows && !linux && !android && (!darwin || ios)

package ui

import (
	"os"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/unit"
	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

func platformIsSystemDark() bool                { return false }
func platformSystemAccent() (uint8, uint8, uint8, bool) { return 0, 0, 0, false }

func platformInitWindowOptions(_ config.UIWindowState) ([]app.Option, config.UIWindowState, app.WindowMode, unit.Dp, unit.Dp, float32) {
	return []app.Option{
		app.Title("MusicFox"),
		app.Size(unit.Dp(1120), unit.Dp(740)),
	}, config.UIWindowState{}, app.Windowed, unit.Dp(1120), unit.Dp(740), 1.0
}

func platformMinSizeOptions() []app.Option { return nil }
func platformHandleViewEvent(_ *App, _ event.Event) bool { return false }
func platformQueryPlacement(_ uintptr) (int, int, int, int, bool, bool, bool, bool) {
	return 0, 0, 0, 0, false, false, false, false
}
func platformDPIForPlacement(_ uintptr, _, _, _, _ int) float32 { return 1.0 }
func platformExitOnDestroy() bool             { return true }
func platformShowDesktopWindowControls() bool { return true }
func platformTopLeftInset(_ app.WindowMode) unit.Dp {
	return 0
}
func platformAllowForeground() {}
func platformStartGUIProcess(exe string) (*os.Process, error) {
	return win32.StartGUIProcess(exe)
}
func platformOpenURL(u string) error         { return win32.OpenURL(u) }
func platformOpenFolder(dir string) error    { return win32.OpenFolder(dir) }
func platformBrowseFolder(_, _ string) (string, bool) {
	return "", false
}
func (a *App) platformSyncSystemBars(_ ThemePalette, _ bool) {}
