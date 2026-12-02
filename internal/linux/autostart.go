//go:build linux && !android

package linux

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func xdgAutostartFile() (string, error) {
	cfgDir := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if cfgDir == "" {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", fmt.Errorf("cannot resolve user home directory")
		}
		cfgDir = filepath.Join(home, ".config")
	}
	return filepath.Join(cfgDir, "autostart", "musicfox.desktop"), nil
}

func IsAutoStartEnabledFor(coreExe string) bool {
	p, err := xdgAutostartFile()
	if err != nil {
		return false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	content := string(raw)
	if strings.Contains(content, "Hidden=true") || strings.Contains(content, "X-GNOME-Autostart-enabled=false") {
		return false
	}
	if coreExe != "" {
		return strings.Contains(content, coreExe) || strings.Contains(content, "musicfox-core")
	}
	return true
}

func SetAutoStart(enable bool, coreExe string) error {
	p, err := xdgAutostartFile()
	if err != nil {
		return err
	}
	if !enable {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if strings.TrimSpace(coreExe) == "" {
		return fmt.Errorf("missing core executable path")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	desktop := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=MusicFox
Comment=MusicFox Cloud Music Player Core
Exec="%s" --autostart
Icon=musicfox
Terminal=false
Categories=AudioVideo;Audio;Music;Player;
X-GNOME-Autostart-enabled=true
`, strings.ReplaceAll(coreExe, `"`, `\"`))
	return os.WriteFile(p, []byte(desktop), 0o644)
}
