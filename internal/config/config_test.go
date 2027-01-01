package config

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestNormalizeAudioEngine(t *testing.T) {
	cases := map[string]string{
		"":         "auto",
		"auto":     "auto",
		" AUTO ":   "auto",
		"bass":     "bass",
		"BASS":     "bass",
		"legacy":   "legacy",
		" Legacy ": "legacy",
		"unknown":  "auto",
	}
	for in, want := range cases {
		if got := NormalizeAudioEngine(in); got != want {
			t.Fatalf("NormalizeAudioEngine(%q) = %q, want %q", in, got, want)
		}
	}
	if def := DefaultConfig().AudioEngine; def != "auto" {
		t.Fatalf("DefaultConfig().AudioEngine = %q, want auto", def)
	}
}

func TestNormalizeLyricConfig(t *testing.T) {
	l := LyricConfig{
		Width:          100,
		FontSize:       5,
		FontFamily:     "  ",
		FontWeight:     610,
		HighlightColor: "#3af",
		NormalColor:    "nothex",
		SubColor:       "  abcdef ",
		OutlineColor:   "",
	}
	NormalizeLyricConfig(&l)

	if l.Width != 400 {
		t.Fatalf("Width = %d, want 400", l.Width)
	}
	if l.FontSize != 12 {
		t.Fatalf("FontSize = %v, want 12", l.FontSize)
	}
	if l.FontFamily != "Microsoft YaHei UI" {
		t.Fatalf("FontFamily = %q, want Microsoft YaHei UI", l.FontFamily)
	}
	if l.FontWeight != 600 {
		t.Fatalf("FontWeight = %d, want 600", l.FontWeight)
	}
	if l.HighlightColor != "#33AAFF" {
		t.Fatalf("HighlightColor = %q, want #33AAFF", l.HighlightColor)
	}
	if l.NormalColor != "#F8FAFC" {
		t.Fatalf("NormalColor = %q, want #F8FAFC", l.NormalColor)
	}
	if l.SubColor != "#ABCDEF" {
		t.Fatalf("SubColor = %q, want #ABCDEF", l.SubColor)
	}
	if l.OutlineColor != "#080C14" {
		t.Fatalf("OutlineColor = %q, want #080C14", l.OutlineColor)
	}

	upper := LyricConfig{
		Width:      9999,
		FontSize:   200,
		FontWeight: 950,
	}
	NormalizeLyricConfig(&upper)
	if upper.Width != 2400 || upper.FontSize != 72 || upper.FontWeight != 900 {
		t.Fatalf("unexpected upper clamp: %+v", upper)
	}

	r, g, b := ParseHexColor("#123456", 1, 2, 3)
	if r != 0x12 || g != 0x34 || b != 0x56 {
		t.Fatalf("ParseHexColor = (%d,%d,%d), want (18,52,86)", r, g, b)
	}
	r, g, b = ParseHexColor("nope", 9, 8, 7)
	if r != 9 || g != 8 || b != 7 {
		t.Fatalf("ParseHexColor fallback = (%d,%d,%d), want (9,8,7)", r, g, b)
	}
}

func TestNormalizeCacheConfig(t *testing.T) {
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmpWD := t.TempDir()
	if err := os.Chdir(tmpWD); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	cfg := DefaultConfig()
	if cfg.CacheDir == "" || cfg.CacheMaxMB != 2048 || !filepath.IsAbs(cfg.CacheDir) {
		t.Fatalf("DefaultConfig cache mismatch: dir=%q max=%d", cfg.CacheDir, cfg.CacheMaxMB)
	}

	// Simulate legacy config JSON omitting cache fields and lyric style fields.
	legacy := `{"quality":"lossless"}`
	legacyCfg := DefaultConfig()
	if err := json.Unmarshal([]byte(legacy), &legacyCfg); err != nil {
		t.Fatal(err)
	}
	NormalizeCacheConfig(&legacyCfg)
	NormalizeLyricConfig(&legacyCfg.Lyric)
	if legacyCfg.CacheMaxMB != 2048 || legacyCfg.CacheDir == "" || !filepath.IsAbs(legacyCfg.CacheDir) {
		t.Fatalf("legacy config lost default cache settings: %+v", legacyCfg)
	}

	// Zero (disabled) and -1 (unlimited) must be preserved, while <-1 resets.
	sampleCustom := filepath.Join(t.TempDir(), "MusicCache")
	cZero := Config{CacheDir: "  " + sampleCustom + string(filepath.Separator) + "sub" + string(filepath.Separator) + ".. ", CacheMaxMB: 0}
	NormalizeCacheConfig(&cZero)
	if cZero.CacheMaxMB != 0 || cZero.CacheDir != filepath.Clean(sampleCustom) || !filepath.IsAbs(cZero.CacheDir) {
		t.Fatalf("zero/clean mismatch: %+v", cZero)
	}

	cUnlim := Config{CacheDir: "", CacheMaxMB: -1}
	NormalizeCacheConfig(&cUnlim)
	if cUnlim.CacheMaxMB != -1 || cUnlim.CacheDir != DefaultCacheDir() || !filepath.IsAbs(cUnlim.CacheDir) {
		t.Fatalf("unlimited/default dir mismatch: %+v", cUnlim)
	}

	for _, rel := range []string{".", "./", "./cache", `.\cache`} {
		cRel := Config{CacheDir: rel}
		NormalizeCacheConfig(&cRel)
		if !filepath.IsAbs(cRel.CacheDir) {
			t.Fatalf("NormalizeCacheConfig(%q) returned non-absolute path %q", rel, cRel.CacheDir)
		}
		if rel == "./cache" && !samePath(cRel.CacheDir, filepath.Join(tmpWD, "cache")) {
			t.Fatalf("NormalizeCacheConfig(%q) = %q, want %q", rel, cRel.CacheDir, filepath.Join(tmpWD, "cache"))
		}
	}

	cBad := Config{CacheMaxMB: -99}
	NormalizeCacheConfig(&cBad)
	if cBad.CacheMaxMB != 2048 {
		t.Fatalf("negative clamp mismatch: %d", cBad.CacheMaxMB)
	}
}

func TestExeDirPortableAndMigration(t *testing.T) {
	exeDir := t.TempDir()
	dataDir := t.TempDir()
	t.Setenv("MUSICFOX_EXE_DIR", exeDir)
	t.Setenv("MUSICFOX_DATA_DIR", dataDir)

	if got := ExeDir(); got != filepath.Clean(exeDir) || !filepath.IsAbs(got) {
		t.Fatalf("ExeDir() = %q, want %q", got, exeDir)
	}
	if IsPortableMode() {
		t.Fatalf("expected IsPortableMode() false before marker creation")
	}
	wantCache := filepath.Join(exeDir, "cache")
	if runtime.GOOS != "windows" {
		if xdg := legacyDefaultCacheDir(); xdg != "" {
			wantCache = xdg
		}
	}
	if got := DefaultCacheDir(); got != wantCache || !filepath.IsAbs(got) {
		t.Fatalf("DefaultCacheDir() = %q, want %q", got, wantCache)
	}

	// Legacy JSON omitting v1.1.1 fields should keep defaults and migrate legacy AppData cache path on Windows.
	legacyDir := legacyDefaultCacheDir()
	if legacyDir == "" {
		t.Skip("UserCacheDir empty on this host")
	}
	raw := map[string]any{
		"quality":   "lossless",
		"cache_dir": legacyDir,
	}
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dataDir, "config.json")
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		t.Fatal(err)
	}

	loaded := LoadConfig()
	if !samePath(loaded.CacheDir, wantCache) {
		t.Fatalf("legacy cache migration failed: got %q want %q", loaded.CacheDir, wantCache)
	}
	if !loaded.Lyric.OutlineEnabled || loaded.Lyric.OutlineWidth != 2 {
		t.Fatalf("legacy outline defaults failed: %+v", loaded.Lyric)
	}
	if !loaded.ShowClock || loaded.AudioDeviceID != "default" || loaded.AudioEnhancements {
		t.Fatalf("legacy v1.1.1 defaults failed: showClock=%v dev=%q enh=%v", loaded.ShowClock, loaded.AudioDeviceID, loaded.AudioEnhancements)
	}

	// Confirm migration persisted back to disk on Windows.
	if runtime.GOOS == "windows" {
		rawAfter, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		var diskCfg Config
		if err := json.Unmarshal(rawAfter, &diskCfg); err != nil {
			t.Fatal(err)
		}
		if !samePath(diskCfg.CacheDir, wantCache) {
			t.Fatalf("migrated CacheDir not saved to disk: %q", diskCfg.CacheDir)
		}
	}

	// Custom user cache path must remain untouched.
	customDir := filepath.Join(t.TempDir(), "MusicCache")
	rawCustom, _ := json.Marshal(map[string]any{"cache_dir": customDir})
	if err := os.WriteFile(cfgPath, rawCustom, 0o600); err != nil {
		t.Fatal(err)
	}
	customLoaded := LoadConfig()
	if customLoaded.CacheDir != filepath.Clean(customDir) {
		t.Fatalf("custom CacheDir overwritten: got %q want %q", customLoaded.CacheDir, customDir)
	}

	// Portable mode switches DataDir to <ExeDir>\data (and DefaultCacheDir to <ExeDir>\cache) when MUSICFOX_DATA_DIR is unset.
	t.Setenv("MUSICFOX_DATA_DIR", "")
	if err := os.WriteFile(filepath.Join(exeDir, "portable.mode"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsPortableMode() {
		t.Fatalf("expected IsPortableMode() true")
	}
	if gotPortableCache := DefaultCacheDir(); !samePath(gotPortableCache, filepath.Join(exeDir, "cache")) {
		t.Fatalf("portable DefaultCacheDir() = %q, want %q", gotPortableCache, filepath.Join(exeDir, "cache"))
	}
	gotPortableData, err := DataDir()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(gotPortableData) {
		t.Fatalf("portable DataDir() is not absolute: %q", gotPortableData)
	}
	wantPortableData := filepath.Join(exeDir, "data")
	if !samePath(gotPortableData, wantPortableData) {
		t.Fatalf("portable DataDir() = %q, want %q", gotPortableData, wantPortableData)
	}

	// Relative env overrides must still yield canonical absolute paths.
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relRoot := t.TempDir()
	if err := os.Chdir(relRoot); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	if err := os.MkdirAll(filepath.Join(relRoot, "rel-exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(relRoot, "rel-exe", "portable.mode"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUSICFOX_EXE_DIR", "./rel-exe")
	t.Setenv("MUSICFOX_DATA_DIR", "./rel-data")
	gotRelExe := ExeDir()
	gotRelCache := DefaultCacheDir()
	gotRelData, err := DataDir()
	if err != nil {
		t.Fatal(err)
	}
	for label, p := range map[string]string{
		"ExeDir":          gotRelExe,
		"DefaultCacheDir": gotRelCache,
		"DataDir":         gotRelData,
	} {
		if !filepath.IsAbs(p) {
			t.Fatalf("%s(%q) is not absolute", label, p)
		}
	}
	if !samePath(gotRelExe, filepath.Join(relRoot, "rel-exe")) {
		t.Fatalf("relative ExeDir() = %q, want %q", gotRelExe, filepath.Join(relRoot, "rel-exe"))
	}
	if !samePath(gotRelCache, filepath.Join(relRoot, "rel-exe", "cache")) {
		t.Fatalf("relative DefaultCacheDir() = %q, want %q", gotRelCache, filepath.Join(relRoot, "rel-exe", "cache"))
	}
	if !samePath(gotRelData, filepath.Join(relRoot, "rel-data")) {
		t.Fatalf("relative DataDir() = %q, want %q", gotRelData, filepath.Join(relRoot, "rel-data"))
	}
}

func TestNormalizeThemeAndDefaultSystem(t *testing.T) {
	if got := DefaultConfig().Theme; got != "system" {
		t.Fatalf("DefaultConfig().Theme = %q, want %q", got, "system")
	}

	normCases := []struct {
		in   string
		want string
	}{
		{"", "system"},
		{"auto", "system"},
		{"  SYSTEM ", "system"},
		{"LIGHT", "light"},
		{"  light  ", "light"},
		{"dark", "dark"},
		{"  Dark ", "dark"},
	}
	for _, tc := range normCases {
		if got := NormalizeTheme(tc.in); got != tc.want {
			t.Fatalf("NormalizeTheme(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	exeDir := t.TempDir()
	dataDir := t.TempDir()
	t.Setenv("MUSICFOX_EXE_DIR", exeDir)
	t.Setenv("MUSICFOX_DATA_DIR", dataDir)

	// Fresh LoadConfig without config.json defaults to "system".
	if got := LoadConfig().Theme; got != "system" {
		t.Fatalf("fresh LoadConfig().Theme = %q, want %q", got, "system")
	}

	cfgPath := filepath.Join(dataDir, "config.json")
	for _, tc := range []struct {
		rawTheme string
		want     string
	}{
		{"system", "system"},
		{"light", "light"},
		{"dark", "dark"},
		{"LIGHT", "light"},
		{"auto", "system"},
		{"", "system"},
	} {
		raw, err := json.Marshal(map[string]any{"theme": tc.rawTheme})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := LoadConfig().Theme; got != tc.want {
			t.Fatalf("LoadConfig() with theme=%q: got %q, want %q", tc.rawTheme, got, tc.want)
		}
	}
}

func TestNormalizeV201AppearanceAndTypographyConfig(t *testing.T) {
	def := DefaultConfig()
	if def.AccentColor != "default" || def.UIFontWeight != 400 || def.UIFontSize != 14 {
		t.Fatalf("unexpected UI defaults: %+v", def)
	}
	if def.NPLyricFontFamily != "" || def.NPLyricFontWeight != 600 || def.NPLyricFontSize != 20 || def.LyricsBackground != "blur" {
		t.Fatalf("unexpected NP lyric defaults: %+v", def)
	}

	accentCases := map[string]string{
		"":         "default",
		"SYSTEM":   "system",
		"ALBUM":    "album",
		"Akari":    "akari",
		"graphite": "graphite",
		"Aurora":   "aurora",
		"sakura":   "sakura",
		"mint":     "mint",
		"butter":   "butter",
		"cyber":    "cyber",
		"#3af":     "#33AAFF",
		"ff4d6a":   "#FF4D6A",
		"invalid":  "default",
	}
	for in, want := range accentCases {
		if got := NormalizeAccentColor(in); got != want {
			t.Fatalf("NormalizeAccentColor(%q) = %q, want %q", in, got, want)
		}
	}

	if got := NormalizeUIFontWeight(0); got != 400 {
		t.Fatalf("NormalizeUIFontWeight(0) = %d, want 400", got)
	}
	if got := NormalizeUIFontWeight(620); got != 600 {
		t.Fatalf("NormalizeUIFontWeight(620) = %d, want 600", got)
	}
	if got := NormalizeUIFontSize(9); got != 12 {
		t.Fatalf("NormalizeUIFontSize(9) = %d, want 12", got)
	}
	if got := NormalizeUIFontSize(30); got != 18 {
		t.Fatalf("NormalizeUIFontSize(30) = %d, want 18", got)
	}
	if got := NormalizeNPLyricFontWeight(0); got != 600 {
		t.Fatalf("NormalizeNPLyricFontWeight(0) = %d, want 600", got)
	}
	if got := NormalizeNPLyricFontSize(0); got != 20 {
		t.Fatalf("NormalizeNPLyricFontSize(0) = %v, want 20", got)
	}
	if got := NormalizeNPLyricFontSize(99); got != 32 {
		t.Fatalf("NormalizeNPLyricFontSize(99) = %v, want 32", got)
	}
	for in, want := range map[string]string{
		"":         "blur",
		"off":      "off",
		"GRADIENT": "gradient",
		"dynamic":  "dynamic",
		"other":    "blur",
	} {
		if got := NormalizeLyricsBackground(in); got != want {
			t.Fatalf("NormalizeLyricsBackground(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoadConfigPreservesCorruptAndNormalizesPlayMode(t *testing.T) {
	exeDir := t.TempDir()
	dataDir := t.TempDir()
	t.Setenv("MUSICFOX_EXE_DIR", exeDir)
	t.Setenv("MUSICFOX_DATA_DIR", dataDir)

	for in, want := range map[string]string{
		"":           "loop",
		"LOOP":       "loop",
		"repeat_all": "loop",
		"LIST":       "list",
		"order":      "list",
		"sequential": "list",
		"single":     "single",
		"repeat_one": "single",
		" SHUFFLE ":  "shuffle",
		"unknown":    "loop",
	} {
		if got := NormalizePlayMode(in); got != want {
			t.Fatalf("NormalizePlayMode(%q) = %q, want %q", in, got, want)
		}
	}

	cfgPath := filepath.Join(dataDir, "config.json")
	// Missing file creates default config on disk.
	_ = LoadConfig()
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("expected missing config.json to be created: %v", err)
	}

	// Corrupt file must NOT be overwritten by LoadConfig.
	corruptRaw := []byte("{not-valid-json")
	if err := os.WriteFile(cfgPath, corruptRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	got := LoadConfig()
	if got.PlayMode != "loop" {
		t.Fatalf("corrupt fallback PlayMode = %q, want loop", got.PlayMode)
	}
	diskAfter, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(diskAfter) != string(corruptRaw) {
		t.Fatalf("corrupt config.json was overwritten: got %q", string(diskAfter))
	}
}

func TestLoadDaemonInfoLoopbackValidation(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MUSICFOX_DATA_DIR", dataDir)

	validAddrs := []string{"127.0.0.1:45678", "[::1]:45678", "localhost:45678"}
	for _, addr := range validAddrs {
		if err := SaveDaemonInfo(DaemonInfo{Addr: addr, Token: "tok", PID: 123}); err != nil {
			t.Fatalf("SaveDaemonInfo(%q): %v", addr, err)
		}
		info, err := LoadDaemonInfo()
		if err != nil || info.Addr != addr {
			t.Fatalf("LoadDaemonInfo(%q) = (%+v, %v)", addr, info, err)
		}
	}

	invalidAddrs := []string{"192.168.1.10:45678", "0.0.0.0:45678", "example.com:45678", "127.0.0.1"}
	for _, addr := range invalidAddrs {
		if err := SaveDaemonInfo(DaemonInfo{Addr: addr, Token: "tok", PID: 123}); err != nil {
			t.Fatalf("SaveDaemonInfo(%q): %v", addr, err)
		}
		if _, err := LoadDaemonInfo(); err == nil {
			t.Fatalf("expected LoadDaemonInfo to reject non-loopback/invalid addr %q", addr)
		}
	}
}

func TestWriteJSONAtomicAndParseProxyServer(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")
	if err := WriteJSONAtomic(target, map[string]int{"v": 1}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(v int) {
			defer wg.Done()
			_ = WriteJSONAtomic(target, map[string]int{"v": v})
		}(i)
	}
	wg.Wait()

	var out map[string]int
	if err := ReadJSON(target, &out); err != nil {
		t.Fatalf("ReadJSON after concurrent WriteJSONAtomic: %v", err)
	}
	matches, err := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("expected no lingering temp files, got %v", matches)
	}

	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"127.0.0.1:7890", "http://127.0.0.1:7890"},
		{"http=127.0.0.1:7890;https=127.0.0.1:7891;socks=127.0.0.1:7892", "http://127.0.0.1:7891"},
		{"http=127.0.0.1:7890;socks=127.0.0.1:7892", "http://127.0.0.1:7890"},
		{"socks=127.0.0.1:1080", "socks5://127.0.0.1:1080"},
		{"socks5://127.0.0.1:1080", "socks5://127.0.0.1:1080"},
		{"socks4://127.0.0.1:1080", ""},
		{"socks4=127.0.0.1:1080", ""},
		{"http=socks4://127.0.0.1:1080;socks=127.0.0.1:1080", "socks5://127.0.0.1:1080"},
		{"ftp=127.0.0.1:21", ""},
	}
	for _, tc := range cases {
		if got := ParseProxyServer(tc.in); got != tc.want {
			t.Fatalf("ParseProxyServer(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPersistentCookieJarNormalizesPath(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MUSICFOX_DATA_DIR", dataDir)

	jar, err := NewPersistentCookieJar()
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://music.163.com/weapi/login/qrcode/client/get")
	jar.SetCookies(u, []*http.Cookie{
		{Name: "MUSIC_U", Value: "secret-token"},
	})
	rootURL, _ := url.Parse("https://music.163.com/")
	cookies := jar.Cookies(rootURL)
	if len(cookies) != 1 || cookies[0].Name != "MUSIC_U" || cookies[0].Value != "secret-token" {
		t.Fatalf("expected root path cookie immediately after SetCookies, got %+v", cookies)
	}
}

func TestUIWindowStatePersistenceAndSentinels(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MUSICFOX_DATA_DIR", dataDir)

	if got := LoadUIWindowState(); got.HasPosition {
		t.Fatalf("expected empty UIWindowState when ui_window.json missing, got %+v", got)
	}

	want := UIWindowState{
		HasPosition: true,
		X:           -1600,
		Y:           120,
		Width:       1280,
		Height:      820,
		Maximized:   true,
	}
	if err := SaveUIWindowState(want); err != nil {
		t.Fatalf("SaveUIWindowState: %v", err)
	}
	if got := LoadUIWindowState(); got != want {
		t.Fatalf("LoadUIWindowState = %+v, want %+v", got, want)
	}

	for _, bad := range []UIWindowState{
		{HasPosition: false, X: 100, Y: 100, Width: 1120, Height: 740},
		{HasPosition: true, X: -32000, Y: -32000, Width: 1120, Height: 740},
		{HasPosition: true, X: 100, Y: -32000, Width: 1120, Height: 740},
		{HasPosition: true, X: 100, Y: 100, Width: 0, Height: 740},
		{HasPosition: true, X: 100, Y: 100, Width: 1120, Height: -10},
		{HasPosition: true, X: 100000, Y: 100, Width: 1120, Height: 740},
	} {
		if err := SaveUIWindowState(bad); err != nil {
			t.Fatalf("SaveUIWindowState(%+v): %v", bad, err)
		}
		if got := LoadUIWindowState(); got != (UIWindowState{}) {
			t.Fatalf("LoadUIWindowState(%+v) = %+v, want empty state", bad, got)
		}
	}
}

func TestLoudnessMiniAndToggleLyricHotkeyConfig(t *testing.T) {
	def := DefaultConfig()
	if def.LoudnessNorm {
		t.Fatalf("DefaultConfig().LoudnessNorm = true, want false")
	}
	if def.MiniX != -1 || def.MiniY != -1 {
		t.Fatalf("DefaultConfig() MiniX/MiniY = (%d,%d), want (-1,-1)", def.MiniX, def.MiniY)
	}
	wantToggleLyric := HotkeyBinding{Modifiers: ModControl | ModAlt, VK: 'D', Label: "Ctrl+Alt+D"}
	if def.Hotkeys.ToggleLyric != wantToggleLyric {
		t.Fatalf("DefaultConfig().Hotkeys.ToggleLyric = %+v, want %+v", def.Hotkeys.ToggleLyric, wantToggleLyric)
	}

	exeDir := t.TempDir()
	dataDir := t.TempDir()
	t.Setenv("MUSICFOX_EXE_DIR", exeDir)
	t.Setenv("MUSICFOX_DATA_DIR", dataDir)
	cfgPath := filepath.Join(dataDir, "config.json")

	// Legacy config omitting toggle_lyric, loudness_norm, mini_x, mini_y keeps defaults.
	legacyJSON := `{"hotkeys":{"toggle_play":{"modifiers":3,"vk":80,"label":"Ctrl+Alt+P"}}}`
	if err := os.WriteFile(cfgPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy := LoadConfig()
	if legacy.Hotkeys.ToggleLyric != wantToggleLyric {
		t.Fatalf("omitted toggle_lyric lost default: got %+v, want %+v", legacy.Hotkeys.ToggleLyric, wantToggleLyric)
	}
	if legacy.LoudnessNorm || legacy.MiniX != -1 || legacy.MiniY != -1 {
		t.Fatalf("omitted fields mismatch: loudness=%v mini=(%d,%d)", legacy.LoudnessNorm, legacy.MiniX, legacy.MiniY)
	}

	// Round-trip persistence with cleared ToggleLyric (VK: 0), LoudnessNorm: true, and MiniX/MiniY including 0.
	saved := DefaultConfig()
	saved.LoudnessNorm = true
	saved.MiniX = 0
	saved.MiniY = 240
	saved.Hotkeys.ToggleLyric = HotkeyBinding{}
	if err := SaveConfig(saved); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}
	reloaded := LoadConfig()
	if !reloaded.LoudnessNorm || reloaded.MiniX != 0 || reloaded.MiniY != 240 {
		t.Fatalf("round-trip LoudnessNorm/Mini mismatch: loudness=%v mini=(%d,%d)", reloaded.LoudnessNorm, reloaded.MiniX, reloaded.MiniY)
	}
	if reloaded.Hotkeys.ToggleLyric != (HotkeyBinding{}) {
		t.Fatalf("cleared ToggleLyric was reset to default on LoadConfig: %+v", reloaded.Hotkeys.ToggleLyric)
	}

	// Explicit JSON key with VK: 0 (without modifiers/label) also stays cleared.
	if err := os.WriteFile(cfgPath, []byte(`{"hotkeys":{"toggle_lyric":{"vk":0}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	partialCleared := LoadConfig()
	if partialCleared.Hotkeys.ToggleLyric != (HotkeyBinding{}) {
		t.Fatalf("explicit VK:0 toggle_lyric not cleared: %+v", partialCleared.Hotkeys.ToggleLyric)
	}

	// Explicit empty object key stays cleared too, while omitted sibling hotkeys preserve defaults.
	if err := os.WriteFile(cfgPath, []byte(`{"hotkeys":{"toggle_lyric":{}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	emptyObjCleared := LoadConfig()
	if emptyObjCleared.Hotkeys.ToggleLyric != (HotkeyBinding{}) {
		t.Fatalf("empty object toggle_lyric not cleared: %+v", emptyObjCleared.Hotkeys.ToggleLyric)
	}
	if emptyObjCleared.Hotkeys.TogglePlay != def.Hotkeys.TogglePlay {
		t.Fatalf("omitted TogglePlay lost default: %+v", emptyObjCleared.Hotkeys.TogglePlay)
	}
}

func TestSetRuntimeDirsAndReset(t *testing.T) {
	data := t.TempDir()
	cache := t.TempDir()
	t.Cleanup(func() {
		SetRuntimeDirs("", "")
	})

	SetRuntimeDirs(data, cache)
	gotData, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir failed: %v", err)
	}
	if !samePath(gotData, data) {
		t.Fatalf("DataDir() = %q, want %q", gotData, data)
	}
	if gotCache := DefaultCacheDir(); !samePath(gotCache, cache) {
		t.Fatalf("DefaultCacheDir() = %q, want %q", gotCache, cache)
	}

	SetRuntimeDirs("", "")
	envData := t.TempDir()
	t.Setenv("MUSICFOX_DATA_DIR", envData)
	gotAfter, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir after reset failed: %v", err)
	}
	if !samePath(gotAfter, envData) {
		t.Fatalf("DataDir() after reset = %q, want %q", gotAfter, envData)
	}
}
