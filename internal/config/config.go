package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

const (
	ModAlt     uint32 = 0x0001
	ModControl uint32 = 0x0002
	ModShift   uint32 = 0x0004
	ModWin     uint32 = 0x0008
)

type LyricConfig struct {
	Enabled            bool    `json:"enabled"`
	Locked             bool    `json:"locked"`
	X                  int     `json:"x"`
	Y                  int     `json:"y"`
	Width              int     `json:"width"`
	FontSize           float32 `json:"font_size"`
	DoubleLine         bool    `json:"double_line"`
	ShowTranslation    bool    `json:"show_translation"`
	TripleClickControl bool    `json:"triple_click_control"`
	OffsetMs           int64   `json:"offset_ms"`
}

type HotkeyBinding struct {
	Modifiers uint32 `json:"modifiers"`
	VK        uint32 `json:"vk"`
	Label     string `json:"label"`
}

type HotkeysConfig struct {
	TogglePlay      HotkeyBinding `json:"toggle_play"`
	NextTrack       HotkeyBinding `json:"next_track"`
	PrevTrack       HotkeyBinding `json:"prev_track"`
	LikeTrack       HotkeyBinding `json:"like_track"`
	ToggleLyricLock HotkeyBinding `json:"toggle_lyric_lock"`
}

type Config struct {
	Quality        string        `json:"quality"`
	Volume         float64       `json:"volume"`
	PlayMode       string        `json:"play_mode"`        // list | single | shuffle
	Theme          string        `json:"theme"`            // "light" (default) | "dark"
	DisableHWAccel bool          `json:"disable_hw_accel"` // false (default) | true
	ProxyMode      string        `json:"proxy_mode"`       // "direct" (default) | "system"
	Lyric          LyricConfig   `json:"lyric"`
	Hotkeys        HotkeysConfig `json:"hotkeys"`
}

type DaemonInfo struct {
	Addr  string `json:"addr"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

var fileMu sync.Mutex

func DataDir() (string, error) {
	base := os.Getenv("APPDATA")
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return "", err
		}
	}
	dir := filepath.Join(base, "musicfox-gui")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func DefaultConfig() Config {
	return Config{
		Quality:        "exhigh",
		Volume:         0.8,
		PlayMode:       "list",
		Theme:          "light",
		DisableHWAccel: false,
		ProxyMode:      "direct",
		Lyric: LyricConfig{
			Enabled:            true,
			Locked:             true,
			X:                  -1,
			Y:                  -3,
			Width:              1100,
			FontSize:           24,
			DoubleLine:         true,
			ShowTranslation:    true,
			TripleClickControl: false,
			OffsetMs:           0,
		},
		Hotkeys: HotkeysConfig{
			TogglePlay:      HotkeyBinding{Modifiers: ModControl | ModAlt, VK: 'P', Label: "Ctrl+Alt+P"},
			NextTrack:       HotkeyBinding{Modifiers: ModControl | ModAlt, VK: 0x27, Label: "Ctrl+Alt+Right"},
			PrevTrack:       HotkeyBinding{Modifiers: ModControl | ModAlt, VK: 0x25, Label: "Ctrl+Alt+Left"},
			LikeTrack:       HotkeyBinding{Modifiers: ModControl | ModAlt, VK: 'L', Label: "Ctrl+Alt+L"},
			ToggleLyricLock: HotkeyBinding{Modifiers: ModControl | ModAlt | ModShift, VK: 'L', Label: "Ctrl+Alt+Shift+L"},
		},
	}
}

func LoadConfig() Config {
	cfg := DefaultConfig()
	dir, err := DataDir()
	if err != nil {
		return cfg
	}
	path := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		_ = SaveConfig(cfg)
		return cfg
	}
	_ = json.Unmarshal(data, &cfg)
	if cfg.Quality == "" {
		cfg.Quality = "exhigh"
	}
	if cfg.PlayMode == "" {
		cfg.PlayMode = "list"
	}
	if cfg.Theme != "light" && cfg.Theme != "dark" {
		cfg.Theme = "light"
	}
	if cfg.ProxyMode != "direct" && cfg.ProxyMode != "system" {
		cfg.ProxyMode = "direct"
	}
	if cfg.Lyric.Width < 300 {
		cfg.Lyric.Width = 1100
	}
	if cfg.Lyric.FontSize < 12 || cfg.Lyric.FontSize > 72 {
		cfg.Lyric.FontSize = 24
	}
	if cfg.Volume < 0 {
		cfg.Volume = 0
	}
	if cfg.Volume > 1 {
		cfg.Volume = 1
	}
	return cfg
}

func SaveConfig(cfg Config) error {
	dir, err := DataDir()
	if err != nil {
		return err
	}
	return WriteJSONAtomic(filepath.Join(dir, "config.json"), cfg)
}

func LoadDaemonInfo() (DaemonInfo, error) {
	var info DaemonInfo
	dir, err := DataDir()
	if err != nil {
		return info, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "daemon.json"))
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(data, &info); err != nil {
		return info, err
	}
	if info.Addr == "" || info.Token == "" {
		return info, fmt.Errorf("invalid daemon.json")
	}
	return info, nil
}

func SaveDaemonInfo(info DaemonInfo) error {
	dir, err := DataDir()
	if err != nil {
		return err
	}
	return WriteJSONAtomic(filepath.Join(dir, "daemon.json"), info)
}

func RemoveDaemonInfo() {
	dir, err := DataDir()
	if err != nil {
		return
	}
	fileMu.Lock()
	defer fileMu.Unlock()
	_ = os.Remove(filepath.Join(dir, "daemon.json"))
}

func RemoveDaemonInfoIfPID(pid int) {
	if pid <= 0 {
		return
	}
	dir, err := DataDir()
	if err != nil {
		return
	}
	path := filepath.Join(dir, "daemon.json")
	fileMu.Lock()
	defer fileMu.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var info DaemonInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return
	}
	if info.PID == pid {
		_ = os.Remove(path)
	}
}

func NewToken() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func WriteJSONAtomic(path string, v any) error {
	fileMu.Lock()
	defer fileMu.Unlock()

	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(path)
		return os.Rename(tmp, path)
	}
	return nil
}

func ReadJSON(path string, dst any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}
