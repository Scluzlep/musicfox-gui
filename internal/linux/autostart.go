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
	inEntry := false
	hasExec := false
	execMatch := false
	for _, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inEntry = strings.EqualFold(line, "[Desktop Entry]")
			continue
		}
		if !inEntry {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		switch key {
		case "Hidden":
			if strings.EqualFold(val, "true") {
				return false
			}
		case "X-GNOME-Autostart-enabled":
			if strings.EqualFold(val, "false") {
				return false
			}
		case "Exec":
			hasExec = true
			if coreExe != "" && (strings.Contains(val, coreExe) || strings.Contains(val, "musicfox-core")) {
				execMatch = true
			}
		}
	}
	if coreExe != "" {
		return execMatch
	}
	return hasExec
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
