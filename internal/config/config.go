package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	FontFamily         string  `json:"font_family"`
	FontWeight         int     `json:"font_weight"`
	HighlightColor     string  `json:"highlight_color"`
	NormalColor        string  `json:"normal_color"`
	SubColor           string  `json:"sub_color"`
	OutlineColor       string  `json:"outline_color"`
	OutlineEnabled     bool    `json:"outline_enabled"`
	OutlineWidth       int     `json:"outline_width"`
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
	Quality           string        `json:"quality"`
	Volume            float64       `json:"volume"`
	PlayMode          string        `json:"play_mode"`        // list | single | shuffle
	Theme             string        `json:"theme"`            // "system" (default) | "light" | "dark"
	DisableHWAccel    bool          `json:"disable_hw_accel"` // false (default) | true
	ProxyMode         string        `json:"proxy_mode"`       // "direct" (default) | "system"
	UIFontFamily      string        `json:"ui_font_family"`
	ShowClock         bool          `json:"show_clock"`
	AudioDeviceID     string        `json:"audio_device_id"`
	AudioEnhancements bool          `json:"audio_enhancements"`
	CacheDir          string        `json:"cache_dir"`    // persistent audio cache folder
	CacheMaxMB        int64         `json:"cache_max_mb"` // >0 max MB, 0 disabled, -1 unlimited
	Lyric             LyricConfig   `json:"lyric"`
	Hotkeys           HotkeysConfig `json:"hotkeys"`
}

func absCleanPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if abs, err := filepath.Abs(trimmed); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(trimmed)
}

// ExeDir returns the canonical absolute executable directory, or MUSICFOX_EXE_DIR when overridden.
func ExeDir() string {
	if env := strings.TrimSpace(os.Getenv("MUSICFOX_EXE_DIR")); env != "" {
		return absCleanPath(env)
	}
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		return absCleanPath(filepath.Dir(exe))
	}
	return ""
}

// IsPortableMode reports whether portable.mode exists beside the executable.
func IsPortableMode() bool {
	exeDir := ExeDir()
	if exeDir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(exeDir, "portable.mode"))
	return err == nil
}

func legacyDefaultCacheDir() string {
	if base, err := os.UserCacheDir(); err == nil && strings.TrimSpace(base) != "" {
		return absCleanPath(filepath.Join(base, "musicfox-gui", "cache"))
	}
	return ""
}

func samePath(a, b string) bool {
	ca := absCleanPath(a)
	cb := absCleanPath(b)
	if ca == "" || cb == "" {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// DefaultCacheDir returns the canonical absolute default audio cache directory beside the executable.
func DefaultCacheDir() string {
	if exeDir := ExeDir(); exeDir != "" {
		return absCleanPath(filepath.Join(exeDir, "cache"))
	}
	if dir, err := DataDir(); err == nil {
		return absCleanPath(filepath.Join(dir, "cache"))
	}
	return absCleanPath(filepath.Join(os.TempDir(), "musicfox-gui-cache"))
}

type DaemonInfo struct {
	Addr  string `json:"addr"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

var fileMu sync.Mutex

func DataDir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("MUSICFOX_DATA_DIR")); override != "" {
		dir := absCleanPath(override)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		return dir, nil
	}
	if IsPortableMode() {
		dir := absCleanPath(filepath.Join(ExeDir(), "data"))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		return dir, nil
	}
	base := strings.TrimSpace(os.Getenv("APPDATA"))
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return "", err
		}
	}
	dir := absCleanPath(filepath.Join(base, "musicfox-gui"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func DefaultConfig() Config {
	return Config{
		Quality:           "exhigh",
		Volume:            0.8,
		PlayMode:          "list",
		Theme:             "system",
		DisableHWAccel:    false,
		ProxyMode:         "direct",
		UIFontFamily:      "",
		ShowClock:         true,
		AudioDeviceID:     "default",
		AudioEnhancements: false,
		CacheDir:          DefaultCacheDir(),
		CacheMaxMB:        2048,
		Lyric: LyricConfig{
			Enabled:            true,
			Locked:             true,
			X:                  -1,
			Y:                  -3,
			Width:              1100,
			FontSize:           24,
			FontFamily:         "Microsoft YaHei UI",
			FontWeight:         700,
			HighlightColor:     "#38BDF8",
			NormalColor:        "#F8FAFC",
			SubColor:           "#CBD5E1",
			OutlineColor:       "#080C14",
			OutlineEnabled:     true,
			OutlineWidth:       2,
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
	cfg.Theme = NormalizeTheme(cfg.Theme)
	if cfg.ProxyMode != "direct" && cfg.ProxyMode != "system" {
		cfg.ProxyMode = "direct"
	}
	cfg.UIFontFamily = strings.TrimSpace(cfg.UIFontFamily)
	cfg.AudioDeviceID = strings.TrimSpace(cfg.AudioDeviceID)
	if cfg.AudioDeviceID == "" {
		cfg.AudioDeviceID = "default"
	}
	migratedCache := false
	if legacyDir := legacyDefaultCacheDir(); legacyDir != "" && strings.TrimSpace(cfg.CacheDir) != "" && samePath(cfg.CacheDir, legacyDir) {
		newDef := DefaultCacheDir()
		if !samePath(cfg.CacheDir, newDef) {
			cfg.CacheDir = newDef
			migratedCache = true
		}
	}
	NormalizeCacheConfig(&cfg)
	NormalizeLyricConfig(&cfg.Lyric)
	if cfg.Volume < 0 {
		cfg.Volume = 0
	}
	if cfg.Volume > 1 {
		cfg.Volume = 1
	}
	if migratedCache {
		_ = SaveConfig(cfg)
	}
	return cfg
}

// NormalizeTheme returns "light", "dark", or "system" (default fallback).
func NormalizeTheme(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "light":
		return "light"
	case "dark":
		return "dark"
	default:
		return "system"
	}
}

// NormalizeCacheConfig normalizes audio cache directory and size limit to canonical absolute paths.
func NormalizeCacheConfig(c *Config) {
	trimmed := strings.TrimSpace(c.CacheDir)
	if trimmed == "" || filepath.Clean(trimmed) == "." {
		c.CacheDir = DefaultCacheDir()
	} else {
		c.CacheDir = absCleanPath(trimmed)
	}
	if c.CacheMaxMB < -1 {
		c.CacheMaxMB = 2048
	}
}

// NormalizeLyricConfig clamps and normalizes desktop lyric dimensions, typography, and colors.
func NormalizeLyricConfig(l *LyricConfig) {
	if l.Width == 0 {
		l.Width = 1100
	} else if l.Width < 400 {
		l.Width = 400
	} else if l.Width > 2400 {
		l.Width = 2400
	}
	if l.FontSize == 0 {
		l.FontSize = 24
	} else if l.FontSize < 12 {
		l.FontSize = 12
	} else if l.FontSize > 72 {
		l.FontSize = 72
	}
	l.FontFamily = strings.TrimSpace(l.FontFamily)
	if l.FontFamily == "" {
		l.FontFamily = "Microsoft YaHei UI"
	}
	l.FontWeight = NormalizeFontWeight(l.FontWeight)
	l.HighlightColor = NormalizeHexColor(l.HighlightColor, "#38BDF8")
	l.NormalColor = NormalizeHexColor(l.NormalColor, "#F8FAFC")
	l.SubColor = NormalizeHexColor(l.SubColor, "#CBD5E1")
	l.OutlineColor = NormalizeHexColor(l.OutlineColor, "#080C14")
	if l.OutlineWidth <= 0 {
		l.OutlineWidth = 2
	} else if l.OutlineWidth > 5 {
		l.OutlineWidth = 5
	}
}

// NormalizeFontWeight snaps a font weight to the nearest supported GDI weight step.
func NormalizeFontWeight(w int) int {
	if w <= 0 {
		return 700
	}
	switch {
	case w <= 350:
		return 300
	case w <= 450:
		return 400
	case w <= 550:
		return 500
	case w <= 650:
		return 600
	case w <= 800:
		return 700
	default:
		return 900
	}
}

// NormalizeHexColor validates a 6-digit hex color string and returns "#RRGGBB" or fallback.
func NormalizeHexColor(s, fallback string) string {
	r, g, b, ok := parseHexRGBStrict(s)
	if !ok {
		return fallback
	}
	return fmt.Sprintf("#%02X%02X%02X", r, g, b)
}

// ParseHexColor parses "#RRGGBB" / "RRGGBB" into RGB bytes with fallback.
func ParseHexColor(s string, fbR, fbG, fbB uint8) (uint8, uint8, uint8) {
	r, g, b, ok := parseHexRGBStrict(s)
	if !ok {
		return fbR, fbG, fbB
	}
	return r, g, b
}

func parseHexRGBStrict(s string) (uint8, uint8, uint8, bool) {
	v := strings.TrimSpace(s)
	v = strings.TrimPrefix(v, "#")
	if len(v) == 3 {
		v = string([]byte{v[0], v[0], v[1], v[1], v[2], v[2]})
	}
	if len(v) != 6 {
		return 0, 0, 0, false
	}
	raw, err := hex.DecodeString(v)
	if err != nil || len(raw) != 3 {
		return 0, 0, 0, false
	}
	return raw[0], raw[1], raw[2], true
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
