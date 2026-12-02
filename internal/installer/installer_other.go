//go:build !windows

package installer

import (
	"errors"
	"os"
	"path/filepath"
)

const (
	AppUserModelID = "MusicFox"
	AppDisplayName = "MusicFox"
)

type InstallOptions struct {
	InstallDir      string
	SetupExePath    string
	StartMenuDir    string
	DesktopDir      string
	PayloadZip      []byte
	CreateStartMenu     bool
	CreateDesktop       bool
	RegisterWindows     bool
	RegisterSilentAdmin bool
	SkipStopDaemon      bool
	OnProgress          func(pct int, msg string)
}

type UninstallOptions struct {
	InstallDir      string
	StartMenuDir    string
	DesktopDir      string
	RegisterWindows bool
	SkipStopDaemon  bool
	PurgeData       bool
	DeferSelfDelete bool
	SelfExePath     string
	OnProgress      func(pct int, msg string)
}

var errUnsupported = errors.New("installer is only supported on Windows")

func DefaultInstallDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, AppDisplayName)
	}
	return AppDisplayName
}

func DetectPreviousInstallDir() string { return "" }

func PreferredInstallDir() string { return DefaultInstallDir() }

func DefaultStartMenuDir() string { return "" }

func DefaultDesktopDir() string { return "" }

func Install(InstallOptions) error { return errUnsupported }

func ResolveUninstallTarget(installDir, selfExePath string) (string, string, bool, error) {
	return "", "", false, errUnsupported
}

func Uninstall(UninstallOptions) error { return errUnsupported }

func ScheduleSelfDelete(uninstallExe, absInstallDir string) error { return errUnsupported }

func BrowseInstallDir(string, string) (string, bool) { return "", false }

func EnableDPIAwareness() {}

func SetAppUserModelID(string) {}

func LaunchApp(string) error { return errUnsupported }

func ConfirmMessageBox(string, string) bool { return false }

func InfoMessageBox(string, string, bool) {}
