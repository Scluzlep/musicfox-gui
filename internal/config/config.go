package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	ModAlt     uint32 = 0x0001
	ModControl uint32 = 0x0002
	ModShift   uint32 = 0x0004
	ModWin     uint32 = 0x0008
)

type LyricConfig struct {
	Enabled            bool    `json:"enabled"`
	MenuBarEnabled     bool    `json:"menu_bar_enabled"`
	MenuBarFixed       bool    `json:"menu_bar_fixed"`
	MenuBarWidth       int     `json:"menu_bar_width"`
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
	ToggleLyric     HotkeyBinding `json:"toggle_lyric"`
}

// UnmarshalJSON preserves pre-populated defaults for omitted hotkey slots while resetting explicitly provided keys (e.g. VK: 0).
func (h *HotkeysConfig) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	slots := []struct {
		key string
		dst *HotkeyBinding
	}{
		{"toggle_play", &h.TogglePlay},
		{"next_track", &h.NextTrack},
		{"prev_track", &h.PrevTrack},
		{"like_track", &h.LikeTrack},
		{"toggle_lyric_lock", &h.ToggleLyricLock},
		{"toggle_lyric", &h.ToggleLyric},
	}
	for _, slot := range slots {
		v, ok := raw[slot.key]
		if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			continue
		}
		var b HotkeyBinding
		if err := json.Unmarshal(v, &b); err != nil {
			return err
		}
		*slot.dst = b
	}
	return nil
}

type Config struct {
	Quality           string        `json:"quality"`
	Volume            float64       `json:"volume"`
	PlayMode          string        `json:"play_mode"`            // list | single | shuffle
	Theme             string        `json:"theme"`                // "system" (default) | "light" | "dark"
	AccentColor       string        `json:"accent_color"`         // "default" | "system" | "akari" | ... | "#RRGGBB"
	DisableHWAccel    bool          `json:"disable_hw_accel"`     // false (default) | true
	ProxyMode         string        `json:"proxy_mode"`           // "direct" (default) | "system"
	AutoStart         bool          `json:"auto_start"`           // false (default) | true
	AutoStartOpenUI   bool          `json:"auto_start_open_ui"`   // false (default: silent tray) | true (open main UI on autostart)
	UIFontFamily      string        `json:"ui_font_family"`       // "" (default: Barlow + Microsoft YaHei UI)
	UIFontWeight      int           `json:"ui_font_weight"`       // 300 | 400 | 500 | 600 | 700
	UIFontSize        int           `json:"ui_font_size"`         // 12..18 (default 14)
	NPLyricFontFamily string        `json:"np_lyric_font_family"` // "" (default: Barlow + Microsoft YaHei UI)
	NPLyricFontWeight int           `json:"np_lyric_font_weight"` // 300 | 400 | 500 | 600 | 700
	NPLyricFontSize   float32       `json:"np_lyric_font_size"`   // 14..32 (default 20)
	LyricsBackground  string        `json:"lyrics_background"`    // "off" | "gradient" | "blur" | "dynamic"
	ShowClock         bool          `json:"show_clock"`
	AudioEngine       string        `json:"audio_engine"` // "auto" (default) | "bass" | "legacy"
	AudioDeviceID     string        `json:"audio_device_id"`
	AudioEnhancements bool          `json:"audio_enhancements"`
	LoudnessNorm      bool          `json:"loudness_norm"`
	MiniX             int           `json:"mini_x"`
	MiniY             int           `json:"mini_y"`
	CacheDir          string        `json:"cache_dir"`    // persistent audio cache folder
	CacheMaxMB        int64         `json:"cache_max_mb"` // >0 max MB, 0 disabled, -1 unlimited
	Lyric             LyricConfig   `json:"lyric"`
	Hotkeys           HotkeysConfig `json:"hotkeys"`
}

// UIWindowState persists the main UI window's normal placement and maximized state separately from config.json.
type UIWindowState struct {
	HasPosition bool `json:"has_position"`
	X           int  `json:"x"`
	Y           int  `json:"y"`
	Width       int  `json:"width"`
	Height      int  `json:"height"`
	Maximized   bool `json:"maximized"`
}

// LoadUIWindowState reads ui_window.json and discards corrupt or minimized sentinel (-32000) coordinates.
func LoadUIWindowState() UIWindowState {
	dir, err := DataDir()
	if err != nil {
		return UIWindowState{}
	}
	var st UIWindowState
	if err := ReadJSON(filepath.Join(dir, "ui_window.json"), &st); err != nil {
		return UIWindowState{}
	}
	if !st.HasPosition || st.Width <= 0 || st.Height <= 0 || st.Width > 32768 || st.Height > 32768 ||
		st.X <= -30000 || st.Y <= -30000 || st.X >= 100000 || st.Y >= 100000 {
		return UIWindowState{}
	}
	return st
}

// SaveUIWindowState atomically writes the main UI window placement to ui_window.json.
func SaveUIWindowState(st UIWindowState) error {
	dir, err := DataDir()
	if err != nil {
		return err
	}
	return WriteJSONAtomic(filepath.Join(dir, "ui_window.json"), st)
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
		if real, err := filepath.EvalSymlinks(exe); err == nil && strings.TrimSpace(real) != "" {
			exe = real
		}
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

func evalExistingPrefix(p string) string {
	clean := filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(r)
	}
	var tail []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, filepath.Clean(r))
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Clean(filepath.Join(parts...))
		}
	}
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
	if ca == cb {
		return true
	}
	return evalExistingPrefix(ca) == evalExistingPrefix(cb)
}

var (
	runtimeDirMu     sync.RWMutex
	runtimeDataPath  string
	runtimeCachePath string
)

// SetRuntimeDirs overrides DataDir and DefaultCacheDir for embedded mobile hosts (e.g. Android).
func SetRuntimeDirs(dataDir, cacheDir string) {
	runtimeDirMu.Lock()
	runtimeDataPath = absCleanPath(dataDir)
	runtimeCachePath = absCleanPath(cacheDir)
	runtimeDirMu.Unlock()
}

func getRuntimeDirs() (dataDir, cacheDir string) {
	runtimeDirMu.RLock()
	dataDir, cacheDir = runtimeDataPath, runtimeCachePath
	runtimeDirMu.RUnlock()
	return dataDir, cacheDir
}

// DefaultCacheDir returns the canonical absolute default audio cache directory.
func DefaultCacheDir() string {
	if _, cacheDir := getRuntimeDirs(); cacheDir != "" {
		return cacheDir
	}
	if env := strings.TrimSpace(os.Getenv("MUSICFOX_CACHE_DIR")); env != "" {
		return absCleanPath(env)
	}
	if runtime.GOOS == "windows" || IsPortableMode() {
		if exeDir := ExeDir(); exeDir != "" {
			return absCleanPath(filepath.Join(exeDir, "cache"))
		}
	}
	if runtime.GOOS != "windows" {
		if base, err := os.UserCacheDir(); err == nil && strings.TrimSpace(base) != "" {
			return absCleanPath(filepath.Join(base, "musicfox-gui", "cache"))
		}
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

func ensureDataDir(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	restrictDirACL(dir)
	return dir, nil
}

func DataDir() (string, error) {
	if dataDir, _ := getRuntimeDirs(); dataDir != "" {
		return ensureDataDir(dataDir)
	}
	if override := strings.TrimSpace(os.Getenv("MUSICFOX_DATA_DIR")); override != "" {
		return ensureDataDir(absCleanPath(override))
	}
	if IsPortableMode() {
		return ensureDataDir(absCleanPath(filepath.Join(ExeDir(), "data")))
	}
	var base string
	if runtime.GOOS == "windows" {
		base = strings.TrimSpace(os.Getenv("APPDATA"))
	}
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return "", err
		}
	}
	return ensureDataDir(absCleanPath(filepath.Join(base, "musicfox-gui")))
}

func DefaultConfig() Config {
	return Config{
		Quality:           "exhigh",
		Volume:            0.8,
		PlayMode:          "loop",
		Theme:             "system",
		AccentColor:       "default",
		DisableHWAccel:    false,
		ProxyMode:         "direct",
		UIFontFamily:      "",
		UIFontWeight:      400,
		UIFontSize:        14,
		NPLyricFontFamily: "",
		NPLyricFontWeight: 600,
		NPLyricFontSize:   20,
		LyricsBackground:  "blur",
		ShowClock:         true,
		AudioEngine:       "auto",
		AudioDeviceID:     "default",
		AudioEnhancements: false,
		LoudnessNorm:      false,
		MiniX:             -1,
		MiniY:             -1,
		CacheDir:          DefaultCacheDir(),
		CacheMaxMB:        2048,
		Lyric: LyricConfig{
			Enabled:            true,
			MenuBarEnabled:     runtime.GOOS == "darwin",
			MenuBarWidth:       DefaultMenuBarWidth,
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
			ToggleLyric:     HotkeyBinding{Modifiers: ModControl | ModAlt, VK: 'D', Label: "Ctrl+Alt+D"},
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
	var data []byte
	for attempt := 0; attempt < 4; attempt++ {
		data, err = os.ReadFile(path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			break
		}
		if attempt < 3 {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			_ = SaveConfig(cfg)
		}
		return cfg
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultConfig()
	}
	if cfg.Quality == "" {
		cfg.Quality = "exhigh"
	}
	cfg.PlayMode = NormalizePlayMode(cfg.PlayMode)
	cfg.Theme = NormalizeTheme(cfg.Theme)
	cfg.AccentColor = NormalizeAccentColor(cfg.AccentColor)
	if cfg.ProxyMode != "direct" && cfg.ProxyMode != "system" {
		cfg.ProxyMode = "direct"
	}
	cfg.UIFontFamily = strings.TrimSpace(cfg.UIFontFamily)
	cfg.UIFontWeight = NormalizeUIFontWeight(cfg.UIFontWeight)
	cfg.UIFontSize = NormalizeUIFontSize(cfg.UIFontSize)
	cfg.NPLyricFontFamily = strings.TrimSpace(cfg.NPLyricFontFamily)
	cfg.NPLyricFontWeight = NormalizeNPLyricFontWeight(cfg.NPLyricFontWeight)
	cfg.NPLyricFontSize = NormalizeNPLyricFontSize(cfg.NPLyricFontSize)
	cfg.LyricsBackground = NormalizeLyricsBackground(cfg.LyricsBackground)
	cfg.AudioEngine = NormalizeAudioEngine(cfg.AudioEngine)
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

// NormalizePlayMode returns "loop" (列表循环), "list" (顺序播放), "single" (单曲循环), or "shuffle" (随机播放), defaulting to "loop".
func NormalizePlayMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "loop", "repeat_all":
		return "loop"
	case "list", "order", "sequential":
		return "list"
	case "single", "repeat_one":
		return "single"
	case "shuffle":
		return "shuffle"
	default:
		return "loop"
	}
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

// NormalizeAccentColor normalizes accent color IDs ("system", "album", "default", League Akari presets) or "#RRGGBB".
func NormalizeAccentColor(s string) string {
	v := strings.ToLower(strings.TrimSpace(s))
	switch v {
	case "", "default":
		return "default"
	case "system", "album", "akari", "graphite", "aurora", "sakura", "mint", "butter", "cyber":
		return v
	default:
		if r, g, b, ok := parseHexRGBStrict(v); ok {
			return fmt.Sprintf("#%02X%02X%02X", r, g, b)
		}
		return "default"
	}
}

// NormalizeUIFontWeight snaps UI font weight to 300|400|500|600|700 (default 400).
func NormalizeUIFontWeight(w int) int {
	if w <= 0 {
		return 400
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
	default:
		return 700
	}
}

// NormalizeUIFontSize clamps global UI base font size to 12..18 (default 14).
func NormalizeUIFontSize(sz int) int {
	if sz <= 0 {
		return 14
	}
	if sz < 12 {
		return 12
	}
	if sz > 18 {
		return 18
	}
	return sz
}

// NormalizeNPLyricFontWeight snaps NowPlaying lyric font weight to 300|400|500|600|700 (default 600).
func NormalizeNPLyricFontWeight(w int) int {
	if w <= 0 {
		return 600
	}
	return NormalizeUIFontWeight(w)
}

// NormalizeNPLyricFontSize clamps NowPlaying lyric font size to 14..32 (default 20).
func NormalizeNPLyricFontSize(sz float32) float32 {
	if sz <= 0 {
		return 20
	}
	if sz < 14 {
		return 14
	}
	if sz > 32 {
		return 32
	}
	return sz
}

// NormalizeAudioEngine returns "bass", "legacy", or "auto" (default).
func NormalizeAudioEngine(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "bass":
		return "bass"
	case "legacy":
		return "legacy"
	default:
		return "auto"
	}
}

// NormalizeLyricsBackground normalizes NowPlaying background mode: off | gradient | blur | dynamic.
func NormalizeLyricsBackground(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "off":
		return "off"
	case "gradient":
		return "gradient"
	case "dynamic":
		return "dynamic"
	case "", "blur":
		return "blur"
	default:
		return "blur"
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

// Menu bar widths describe the text area in AppKit points, excluding the icon.
const (
	MinMenuBarWidth     = 40
	DefaultMenuBarWidth = 210
	MaxMenuBarWidth     = 600
)

// NormalizeLyricConfig clamps and normalizes desktop lyric dimensions, typography, and colors.
func NormalizeLyricConfig(l *LyricConfig) {
	if l.MenuBarWidth == 0 {
		l.MenuBarWidth = DefaultMenuBarWidth
	}
	l.MenuBarWidth = min(MaxMenuBarWidth, max(MinMenuBarWidth, l.MenuBarWidth))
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

// IsLoopbackAddr reports whether addr is a valid host:port pointing strictly to localhost or a loopback IP.
func IsLoopbackAddr(addr string) bool {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil || strings.TrimSpace(port) == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if zone := strings.IndexByte(host, '%'); zone >= 0 {
		host = host[:zone]
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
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
	if info.Addr == "" || info.Token == "" || !IsLoopbackAddr(info.Addr) {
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

// WriteBytesAtomic writes data via a unique temp file + fsync + retried atomic rename without pre-removing target.
func WriteBytesAtomic(path string, data []byte) error {
	fileMu.Lock()
	defer fileMu.Unlock()

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanupTmp := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	n, err := f.Write(data)
	if err != nil {
		cleanupTmp()
		return err
	}
	if n != len(data) {
		cleanupTmp()
		return io.ErrShortWrite
	}
	if err := f.Sync(); err != nil {
		cleanupTmp()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}

	var renameErr error
	for attempt := 0; attempt < 8; attempt++ {
		if renameErr = os.Rename(tmp, path); renameErr == nil {
			return nil
		}
		if attempt < 7 {
			time.Sleep(25 * time.Millisecond)
		}
	}
	_ = os.Remove(tmp)
	return renameErr
}

func WriteJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteBytesAtomic(path, data)
}

func ReadJSON(path string, dst any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}
