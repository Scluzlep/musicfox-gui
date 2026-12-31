//go:build darwin && !ios

package darwin

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const launchAgentLabel = "com.scluzlep.musicfox"

func launchAgentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("无法解析用户主目录")
	}
	return filepath.Join(home, "Library", "LaunchAgents", launchAgentLabel+".plist"), nil
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func IsAutoStartEnabledFor(coreExe string) bool {
	p, err := launchAgentPath()
	if err != nil {
		return false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	text := string(raw)
	if strings.TrimSpace(coreExe) == "" {
		return true
	}
	if abs, err := filepath.Abs(coreExe); err == nil {
		coreExe = abs
	}
	return strings.Contains(text, xmlEscape(coreExe))
}

func SetAutoStart(enable bool, coreExe string) error {
	p, err := launchAgentPath()
	if err != nil {
		return err
	}
	if !enable {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	coreExe = strings.TrimSpace(coreExe)
	if coreExe == "" {
		return errors.New("core executable path is empty")
	}
	if abs, err := filepath.Abs(coreExe); err == nil {
		coreExe = abs
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>--autostart</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>LimitLoadToSessionType</key>
	<string>Aqua</string>
</dict>
</plist>
`, xmlEscape(launchAgentLabel), xmlEscape(coreExe))
	return os.WriteFile(p, []byte(plist), 0o644)
}
