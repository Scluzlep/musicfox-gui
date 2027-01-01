package coresvc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/netease"
	"github.com/Scluzlep/musicfox-gui/internal/player"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func newTestCoreService(t *testing.T) *coreService {
	t.Helper()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	exeDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(exeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUSICFOX_DATA_DIR", dataDir)
	t.Setenv("MUSICFOX_EXE_DIR", exeDir)
	t.Setenv("MUSICFOX_SKIP_SHELL_IDENTITY", "1")

	cfg := config.DefaultConfig()
	config.NormalizeCacheConfig(&cfg)
	svc := &coreService{
		cfg:         cfg,
		ncm:         netease.NewClient(nil),
		token:       "test-token",
		quitCh:      make(chan struct{}),
		subscribers: make(map[chan protocol.PlayerSnapshot]struct{}),
		qm:          playbackQueue{activeIdx: -1},
		queueVer:    1,
		sysVolPct:   -1,
		onOpenUI:    func(string) {},
		onCloseUI:   func() {},
		drv:         newPlatformDriver(nil),
	}
	svc.player = player.NewEngine(cfg.Volume, nil)
	svc.player.SetLoudnessNormalization(cfg.LoudnessNorm)
	svc.player.SetOnStreamError(svc.onStreamError)
	t.Cleanup(func() {
		svc.shutdown()
		if svc.saveQueueDone != nil {
			<-svc.saveQueueDone
		}
		svc.player.Close()
	})
	svc.initCacheDir(&cfg)
	return svc
}

func TestBuildSnapshotLiteOmitsLyricsButKeepsOverlayAndVersion(t *testing.T) {
	svc := newTestCoreService(t)
	svc.mu.Lock()
	svc.current = &protocol.Track{ID: 42, Name: "Song A", Artist: "Artist A"}
	svc.lyrics = []protocol.LyricLine{
		{StartMs: 0, EndMs: 5000, Text: "Line One", Translation: "Line Trans"},
	}
	svc.lyricsVer = 7
	svc.cfg.UIFontFamily = "Segoe UI"
	svc.cfg.ShowClock = false
	svc.cfg.Lyric.OutlineEnabled = false
	svc.cfg.Lyric.OutlineWidth = 4
	svc.mu.Unlock()

	liteSnap, ov := svc.buildSnapshotAndOverlay(true)
	if len(liteSnap.Lyrics) != 0 {
		t.Fatalf("lite snapshot must omit Lyrics, got %d lines", len(liteSnap.Lyrics))
	}
	if liteSnap.LyricsVer != 7 {
		t.Fatalf("lite LyricsVer = %d, want 7", liteSnap.LyricsVer)
	}
	if ov.Line1 != "Line One" || ov.Line2 != "Line Trans" {
		t.Fatalf("overlay lost lyric lines on lite snapshot: %+v", ov)
	}
	if liteSnap.UIFontFamily != "Segoe UI" || liteSnap.ShowClock {
		t.Fatalf("unexpected UI font/clock fields: %q / %v", liteSnap.UIFontFamily, liteSnap.ShowClock)
	}
	if liteSnap.LyricOutlineEnabled || liteSnap.LyricOutlineWidth != 4 {
		t.Fatalf("unexpected outline fields: enabled=%v width=%d", liteSnap.LyricOutlineEnabled, liteSnap.LyricOutlineWidth)
	}

	fullSnap := svc.buildSnapshot(false)
	if len(fullSnap.Lyrics) != 1 || fullSnap.Lyrics[0].Text != "Line One" {
		t.Fatalf("full snapshot must include Lyrics, got %+v", fullSnap.Lyrics)
	}
}

func TestAudioStatusAndWave2Controls(t *testing.T) {
	svc := newTestCoreService(t)
	ts := httptest.NewServer(svc.routes())
	defer ts.Close()

	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()

	st, err := client.AudioStatus(ctx)
	if err != nil {
		t.Fatalf("AudioStatus failed: %v", err)
	}
	if len(st.Devices) == 0 {
		t.Fatalf("expected at least 1 audio device entry")
	}

	fontName := "Cascadia Mono"
	showClock := false
	enh := true
	outlineEnabled := false
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:       "set_ui_font",
		UIFontFamily: &fontName,
	}); err != nil {
		t.Fatalf("set_ui_font: %v", err)
	}
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:    "set_show_clock",
		ShowClock: &showClock,
	}); err != nil {
		t.Fatalf("set_show_clock: %v", err)
	}
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:              "set_lyric_style",
		LyricOutlineEnabled: &outlineEnabled,
		LyricOutlineWidth:   5,
	}); err != nil {
		t.Fatalf("set_lyric_style: %v", err)
	}
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:        "set_audio_device",
		AudioDeviceID: "default",
	}); err != nil {
		t.Fatalf("set_audio_device: %v", err)
	}
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:            "set_audio_enhancements",
		AudioEnhancements: &enh,
	}); err != nil {
		t.Fatalf("set_audio_enhancements: %v", err)
	}

	// Empty cache dir in set_cache_config resolves to DefaultCacheDir and creates it.
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:   "set_cache_config",
		CacheDir: "",
	}); err != nil {
		t.Fatalf("set_cache_config reset: %v", err)
	}

	snap, err := client.State(ctx)
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if snap.UIFontFamily != "Cascadia Mono" || snap.ShowClock {
		t.Fatalf("unexpected UI settings in snapshot: font=%q clock=%v", snap.UIFontFamily, snap.ShowClock)
	}
	if snap.LyricOutlineEnabled || snap.LyricOutlineWidth != 5 {
		t.Fatalf("unexpected lyric outline in snapshot: enabled=%v width=%d", snap.LyricOutlineEnabled, snap.LyricOutlineWidth)
	}
	if !snap.AudioEnhancements || snap.AudioDeviceID != "default" {
		t.Fatalf("unexpected audio snapshot: dev=%q enh=%v", snap.AudioDeviceID, snap.AudioEnhancements)
	}
	if snap.CacheDir != config.DefaultCacheDir() || !filepath.IsAbs(snap.CacheDir) {
		t.Fatalf("expected canonical DefaultCacheDir %q, got %q", config.DefaultCacheDir(), snap.CacheDir)
	}
	if _, err := os.Stat(snap.CacheDir); err != nil {
		t.Fatalf("expected cache dir %q to exist: %v", snap.CacheDir, err)
	}

	// Unauthorized request returns 401.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/audio/status", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// Empty cache max-only update preserves custom CacheDir.
	customCache := filepath.Join(t.TempDir(), "custom-cache")
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:   "set_cache_config",
		CacheDir: customCache,
	}); err != nil {
		t.Fatalf("set custom cache: %v", err)
	}
	mb := int64(512)
	body, _ := json.Marshal(protocol.ControlRequest{
		Action:     "set_cache_config",
		CacheMaxMB: &mb,
	})
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/control", bytes.NewReader(body))
	req2.Header.Set(protocol.TokenHeader, svc.token)
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on max-only update, got %d", resp2.StatusCode)
	}
	snap2, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap2.CacheDir != customCache || snap2.CacheMaxMB != 512 {
		t.Fatalf("expected preserved customCache=%q/512, got %q/%d", customCache, snap2.CacheDir, snap2.CacheMaxMB)
	}
}

func TestSetThemeSystemLightDark(t *testing.T) {
	svc := newTestCoreService(t)
	ts := httptest.NewServer(svc.routes())
	defer ts.Close()

	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()

	initSnap, err := client.State(ctx)
	if err != nil {
		t.Fatalf("initial State: %v", err)
	}
	if initSnap.Theme != "system" {
		t.Fatalf("initial Theme = %q, want system", initSnap.Theme)
	}

	cases := []struct {
		input string
		want  string
	}{
		{"light", "light"},
		{"DARK", "dark"},
		{"  System ", "system"},
		{"invalid_mode", "system"},
		{"dark", "dark"},
		{"system", "system"},
	}
	for _, tc := range cases {
		if err := client.Control(ctx, protocol.ControlRequest{
			Action: "set_theme",
			Theme:  tc.input,
		}); err != nil {
			t.Fatalf("set_theme(%q): %v", tc.input, err)
		}
		snap, err := client.State(ctx)
		if err != nil {
			t.Fatalf("State after set_theme(%q): %v", tc.input, err)
		}
		if snap.Theme != tc.want {
			t.Fatalf("after set_theme(%q): snap.Theme = %q, want %q", tc.input, snap.Theme, tc.want)
		}
		if disk := config.LoadConfig().Theme; disk != tc.want {
			t.Fatalf("after set_theme(%q): disk Theme = %q, want %q", tc.input, disk, tc.want)
		}
	}
}

func TestSuspendHotkeysAndSetHotkeyConflictClearing(t *testing.T) {
	svc := newTestCoreService(t)
	ts := httptest.NewServer(svc.routes())
	defer ts.Close()

	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()

	tr := true
	fl := false
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:  "suspend_hotkeys",
		Enabled: &tr,
	}); err != nil {
		t.Fatalf("suspend_hotkeys(true): %v", err)
	}
	svc.mu.RLock()
	gen1 := svc.hotkeySuspendGen
	svc.mu.RUnlock()
	if gen1 != 1 {
		t.Fatalf("hotkeySuspendGen after suspend(true) = %d, want 1", gen1)
	}

	if err := client.Control(ctx, protocol.ControlRequest{
		Action:  "suspend_hotkeys",
		Enabled: &fl,
	}); err != nil {
		t.Fatalf("suspend_hotkeys(false): %v", err)
	}
	svc.mu.RLock()
	gen2 := svc.hotkeySuspendGen
	svc.mu.RUnlock()
	if gen2 != 2 {
		t.Fatalf("hotkeySuspendGen after suspend(false) = %d, want 2", gen2)
	}

	// Bind "like_track" to Ctrl+Alt+P (which defaults to "toggle_play") -> must clear "toggle_play".
	conflictBind := config.HotkeyBinding{
		Modifiers: config.ModControl | config.ModAlt,
		VK:        'P',
		Label:     "Ctrl+Alt+P",
	}
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:       "set_hotkey",
		HotkeyAction: "like_track",
		Hotkey:       &conflictBind,
	}); err != nil {
		t.Fatalf("set_hotkey(like_track): %v", err)
	}

	snap, err := client.State(ctx)
	if err != nil {
		t.Fatalf("State after set_hotkey: %v", err)
	}
	if snap.Hotkeys.LikeTrack != conflictBind {
		t.Fatalf("LikeTrack = %+v, want %+v", snap.Hotkeys.LikeTrack, conflictBind)
	}
	if snap.Hotkeys.TogglePlay != (config.HotkeyBinding{}) {
		t.Fatalf("conflicting TogglePlay not cleared: %+v", snap.Hotkeys.TogglePlay)
	}
	if snap.Hotkeys.NextTrack.VK != 0x27 || snap.Hotkeys.PrevTrack.VK != 0x25 || snap.Hotkeys.ToggleLyricLock.VK != 'L' {
		t.Fatalf("non-conflicting slots unexpectedly modified: %+v", snap.Hotkeys)
	}
	diskHK := config.LoadConfig().Hotkeys
	if diskHK.LikeTrack != conflictBind || diskHK.TogglePlay != (config.HotkeyBinding{}) {
		t.Fatalf("persisted hotkeys mismatch: %+v", diskHK)
	}

	// Reassign same combo to "toggle_lyric_lock" -> must clear "like_track".
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:       "set_hotkey",
		HotkeyAction: "toggle_lyric_lock",
		Hotkey:       &conflictBind,
	}); err != nil {
		t.Fatalf("set_hotkey(toggle_lyric_lock): %v", err)
	}
	snap2, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap2.Hotkeys.ToggleLyricLock != conflictBind || snap2.Hotkeys.LikeTrack != (config.HotkeyBinding{}) {
		t.Fatalf("conflict clearing across like_track -> toggle_lyric_lock failed: %+v", snap2.Hotkeys)
	}

	// Clearing a slot with VK == 0 must not wipe other slots (even other empty slots).
	emptyBind := config.HotkeyBinding{}
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:       "set_hotkey",
		HotkeyAction: "next_track",
		Hotkey:       &emptyBind,
	}); err != nil {
		t.Fatalf("set_hotkey(clear next_track): %v", err)
	}
	snap3, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap3.Hotkeys.NextTrack != emptyBind {
		t.Fatalf("NextTrack not cleared: %+v", snap3.Hotkeys.NextTrack)
	}
	if snap3.Hotkeys.PrevTrack.VK != 0x25 || snap3.Hotkeys.ToggleLyricLock != conflictBind {
		t.Fatalf("VK==0 clear affected unrelated slots: %+v", snap3.Hotkeys)
	}

	// Direct check across all 5 slots when multiple slots share the same combo.
	shared := config.HotkeyBinding{Modifiers: config.ModControl | config.ModShift, VK: 'K', Label: "Ctrl+Shift+K"}
	hk := config.HotkeysConfig{
		TogglePlay:      shared,
		NextTrack:       shared,
		PrevTrack:       shared,
		LikeTrack:       shared,
		ToggleLyricLock: shared,
	}
	clearConflictingHotkey(&hk, "prev_track", shared)
	if hk.PrevTrack != shared {
		t.Fatalf("keepAction prev_track was cleared: %+v", hk.PrevTrack)
	}
	if hk.TogglePlay != emptyBind || hk.NextTrack != emptyBind || hk.LikeTrack != emptyBind || hk.ToggleLyricLock != emptyBind {
		t.Fatalf("expected all other 4 slots cleared, got %+v", hk)
	}
}

func TestV201PlaySourceLyricUnlockAndAppearanceControls(t *testing.T) {
	svc := newTestCoreService(t)
	ts := httptest.NewServer(svc.routes())
	defer ts.Close()

	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()

	// 1. PlayQueueWithSource persists Source and clear_queue clears Source.
	tracks := []protocol.Track{
		{ID: 10001, Name: "Track One", Artist: "Artist A", Album: "Album A", AlbumID: 55},
		{ID: 10002, Name: "Track Two", Artist: "Artist B", Album: "Album B", AlbumID: 56},
	}
	src := &protocol.PlaySource{Kind: "playlist", ID: 98765, Name: "Fullest"}
	if err := client.PlayQueueWithSource(ctx, tracks, 0, false, src); err != nil {
		t.Fatalf("PlayQueueWithSource failed: %v", err)
	}
	snap, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Source == nil || snap.Source.Kind != "playlist" || snap.Source.ID != 98765 || snap.Source.Name != "Fullest" {
		t.Fatalf("expected PlaySource playlist/98765/Fullest, got %+v", snap.Source)
	}
	if err := client.Control(ctx, protocol.ControlRequest{Action: "clear_queue"}); err != nil {
		t.Fatalf("clear_queue failed: %v", err)
	}
	snapCleared, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snapCleared.Source != nil {
		t.Fatalf("expected Source to be cleared after clear_queue, got %+v", snapCleared.Source)
	}

	// 2. Enabling lyrics (from disabled + locked state) automatically unlocks.
	tr := true
	fa := false
	if err := client.Control(ctx, protocol.ControlRequest{Action: "lyric_enabled", Enabled: &fa}); err != nil {
		t.Fatal(err)
	}
	if err := client.Control(ctx, protocol.ControlRequest{Action: "lyric_lock", Locked: &tr}); err != nil {
		t.Fatal(err)
	}
	if err := client.Control(ctx, protocol.ControlRequest{Action: "lyric_enabled", Enabled: &tr}); err != nil {
		t.Fatal(err)
	}
	snapUnlocked, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !snapUnlocked.LyricEnabled || snapUnlocked.LyricLocked {
		t.Fatalf("expected LyricEnabled=true, LyricLocked=false when enabling lyrics, got enabled=%v locked=%v", snapUnlocked.LyricEnabled, snapUnlocked.LyricLocked)
	}
	// Repeat via toggle: lock -> off -> toggle on -> must unlock.
	if err := client.Control(ctx, protocol.ControlRequest{Action: "lyric_lock", Locked: &tr}); err != nil {
		t.Fatal(err)
	}
	if err := client.Control(ctx, protocol.ControlRequest{Action: "lyric_enabled"}); err != nil {
		t.Fatal(err)
	}
	if err := client.Control(ctx, protocol.ControlRequest{Action: "lyric_enabled"}); err != nil {
		t.Fatal(err)
	}
	snapToggled, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !snapToggled.LyricEnabled || snapToggled.LyricLocked {
		t.Fatalf("expected toggle on to unlock lyrics, got enabled=%v locked=%v", snapToggled.LyricEnabled, snapToggled.LyricLocked)
	}

	// 3. Appearance & typography controls round-trip and normalize.
	for _, accent := range []string{"album", "akari", "#FF5577"} {
		ac := accent
		if err := client.Control(ctx, protocol.ControlRequest{Action: "set_accent_color", AccentColor: &ac}); err != nil {
			t.Fatalf("set_accent_color(%q): %v", accent, err)
		}
		st, err := client.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.AccentColor != accent {
			t.Fatalf("AccentColor = %q, want %q", st.AccentColor, accent)
		}
	}

	uiFam := "Segoe UI"
	uiW := 600
	uiSz := 16
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:       "set_ui_typography",
		UIFontFamily: &uiFam,
		UIFontWeight: &uiW,
		UIFontSize:   &uiSz,
	}); err != nil {
		t.Fatalf("set_ui_typography: %v", err)
	}

	npFam := "Microsoft YaHei"
	npW := 700
	var npSz float32 = 22
	npBg := "dynamic"
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:            "set_np_lyric_style",
		NPLyricFontFamily: &npFam,
		NPLyricFontWeight: &npW,
		NPLyricFontSize:   &npSz,
		LyricsBackground:  &npBg,
	}); err != nil {
		t.Fatalf("set_np_lyric_style: %v", err)
	}

	st, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.UIFontFamily != "Segoe UI" || st.UIFontWeight != 600 || st.UIFontSize != 16 {
		t.Fatalf("unexpected UI typography: %q w=%d sz=%d", st.UIFontFamily, st.UIFontWeight, st.UIFontSize)
	}
	if st.NPLyricFontFamily != "Microsoft YaHei" || st.NPLyricFontWeight != 700 || st.NPLyricFontSize != 22 || st.LyricsBackground != "dynamic" {
		t.Fatalf("unexpected NP lyric style: %q w=%d sz=%v bg=%q", st.NPLyricFontFamily, st.NPLyricFontWeight, st.NPLyricFontSize, st.LyricsBackground)
	}
}

func TestQueueVerMutationsAndPlaylistDetailRoute(t *testing.T) {
	svc := newTestCoreService(t)
	ts := httptest.NewServer(svc.routes())
	defer ts.Close()

	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()

	// Protocol TrackEqual compares Alias and PlaySource includes CoverURL.
	t1 := protocol.Track{ID: 1, Name: "A", Alias: "One"}
	t2 := protocol.Track{ID: 1, Name: "A", Alias: "Two"}
	if protocol.TrackEqual(t1, t2) {
		t.Fatal("TrackEqual must distinguish differing Alias")
	}

	s0, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s0.QueueVer != 1 {
		t.Fatalf("initial QueueVer = %d, want 1", s0.QueueVer)
	}

	src := &protocol.PlaySource{Kind: "playlist", ID: 123, Name: "Mix", CoverURL: "https://example.com/c.jpg"}
	tracks := []protocol.Track{
		{ID: 101, Name: "One", Alias: "First"},
		{ID: 102, Name: "Two", Alias: "Second"},
	}
	if err := client.PlayQueueWithSource(ctx, tracks, 0, false, src); err != nil {
		t.Fatalf("PlayQueueWithSource: %v", err)
	}
	s1, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s1.QueueVer <= s0.QueueVer {
		t.Fatalf("expected QueueVer to increment after play_queue: %d -> %d", s0.QueueVer, s1.QueueVer)
	}
	if s1.Source == nil || s1.Source.CoverURL != src.CoverURL {
		t.Fatalf("expected Source.CoverURL %q, got %+v", src.CoverURL, s1.Source)
	}

	if err := client.Control(ctx, protocol.ControlRequest{
		Action: "play_next",
		Track:  &protocol.Track{ID: 103, Name: "Three"},
	}); err != nil {
		t.Fatalf("play_next: %v", err)
	}
	s2, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s2.QueueVer <= s1.QueueVer {
		t.Fatalf("expected QueueVer to increment after play_next: %d -> %d", s1.QueueVer, s2.QueueVer)
	}

	// list -> single must not bump QueueVer, while single -> shuffle must.
	if err := client.Control(ctx, protocol.ControlRequest{Action: "mode", Mode: "single"}); err != nil {
		t.Fatalf("mode single: %v", err)
	}
	s3, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s3.QueueVer != s2.QueueVer {
		t.Fatalf("mode list->single should keep QueueVer=%d, got %d", s2.QueueVer, s3.QueueVer)
	}
	if err := client.Control(ctx, protocol.ControlRequest{Action: "mode", Mode: "shuffle"}); err != nil {
		t.Fatalf("mode shuffle: %v", err)
	}
	s4, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s4.QueueVer <= s3.QueueVer {
		t.Fatalf("expected QueueVer increment on shuffle switch: %d -> %d", s3.QueueVer, s4.QueueVer)
	}

	if err := client.Control(ctx, protocol.ControlRequest{Action: "remove_queue_index", Index: 1}); err != nil {
		t.Fatalf("remove_queue_index: %v", err)
	}
	s5, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s5.QueueVer <= s4.QueueVer {
		t.Fatalf("expected QueueVer increment on remove_queue_index: %d -> %d", s4.QueueVer, s5.QueueVer)
	}

	svc.refreshQueueLikeFlags()
	s6, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s6.QueueVer <= s5.QueueVer {
		t.Fatalf("expected QueueVer increment on refreshQueueLikeFlags: %d -> %d", s5.QueueVer, s6.QueueVer)
	}

	if err := client.Control(ctx, protocol.ControlRequest{Action: "clear_queue"}); err != nil {
		t.Fatalf("clear_queue: %v", err)
	}
	s7, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s7.QueueVer <= s6.QueueVer {
		t.Fatalf("expected QueueVer increment on clear_queue: %d -> %d", s6.QueueVer, s7.QueueVer)
	}

	// /api/playlist/detail rejects invalid ID with 400.
	if _, err := client.PlaylistDetail(ctx, 0); err == nil {
		t.Fatal("expected error for invalid playlist id 0")
	}
}

func TestCoreFlagsHTTPPostGuardsLogoutLikesAndStreamError(t *testing.T) {
	flags := parseCoreFlags([]string{"--elevated-relaunch", "--wait-pid=4321", "--data-dir=C:\\tmp\\mf", "--reopen-ui"})
	if !flags.elevatedRelaunch || flags.waitPID != 4321 || flags.dataDir != `C:\tmp\mf` || !flags.reopenUI {
		t.Fatalf("parseCoreFlags mismatch: %+v", flags)
	}

	svc := newTestCoreService(t)
	ts := httptest.NewServer(svc.routes())
	defer ts.Close()

	// POST-only endpoints must reject GET with 405.
	for _, ep := range []string{"/api/logout", "/api/login/qr/start", "/api/playlist/manipulate", "/api/login/qr/check"} {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+ep, nil)
		req.Header.Set(protocol.TokenHeader, svc.token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s failed: %v", ep, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s status = %d, want 405", ep, resp.StatusCode)
		}
	}

	// Logout refreshes queue like flags (clears stale Liked=true).
	svc.mu.Lock()
	svc.qm.Set([]protocol.Track{{ID: 101, Name: "Liked Track", Liked: true}}, 0, false, "list")
	cur := protocol.Track{ID: 101, Name: "Liked Track", Liked: true}
	svc.current = &cur
	vBefore := svc.queueVer
	svc.mu.Unlock()

	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	if err := client.Logout(context.Background()); err != nil {
		t.Fatalf("Logout failed: %v", err)
	}
	snap, err := client.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.QueueVer <= vBefore {
		t.Fatalf("expected QueueVer bump on logout, got %d -> %d", vBefore, snap.QueueVer)
	}
	if snap.Current == nil || snap.Current.Liked {
		t.Fatalf("expected current.Liked cleared on logout, got %+v", snap.Current)
	}
	if len(snap.Queue) != 1 || snap.Queue[0].Liked {
		t.Fatalf("expected queue[0].Liked cleared on logout, got %+v", snap.Queue)
	}

	// onStreamError sets StatusNote without advancing queue.
	svc.onStreamError(errors.New("broken pipe"))
	snapErr := svc.buildSnapshot(true)
	if snapErr.StatusNote != "播放失败: broken pipe" {
		t.Fatalf("StatusNote = %q, want broken pipe error", snapErr.StatusNote)
	}

	// Mode "loop" is accepted via /api/control; "list" auto-end stops at tail and play restarts at index 0.
	if err := client.Control(context.Background(), protocol.ControlRequest{Action: "mode", Mode: "loop"}); err != nil {
		t.Fatalf("set mode loop: %v", err)
	}
	stLoop, err := client.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stLoop.PlayMode != "loop" {
		t.Fatalf("PlayMode = %q, want loop", stLoop.PlayMode)
	}

	if err := client.Control(context.Background(), protocol.ControlRequest{Action: "mode", Mode: "list"}); err != nil {
		t.Fatalf("set mode list: %v", err)
	}
	two := []protocol.Track{{ID: 201, Name: "First"}, {ID: 202, Name: "Second"}}
	svc.mu.Lock()
	svc.qm.Set(two, 1, false, "list")
	cur2 := two[1]
	svc.current = &cur2
	svc.endedAtQueueTail = false
	svc.mu.Unlock()

	svc.onTrackEnded()
	svc.mu.RLock()
	endedTail := svc.endedAtQueueTail
	svc.mu.RUnlock()
	if !endedTail {
		t.Fatalf("expected endedAtQueueTail=true after auto-end at last track in list mode")
	}
	svc.playOrResume()
	svc.mu.RLock()
	restartedIdx := svc.qm.ActiveIndex(svc.cfg.PlayMode)
	endedAfterRestart := svc.endedAtQueueTail
	svc.mu.RUnlock()
	if restartedIdx != 0 || endedAfterRestart {
		t.Fatalf("expected playOrResume after tail stop to restart at index 0, got idx=%d endedTail=%v", restartedIdx, endedAfterRestart)
	}
}

func TestParseCoreFlagsTaskAndAutoStartOptions(t *testing.T) {
	f := parseCoreFlags([]string{
		"--setup-task",
		"--remove-task",
		"--from-task",
		"--autostart",
		"--auto-start=true",
		"--user-sid=S-1-5-21-1-2-3-1001",
		"--elevated-relaunch",
		"--wait-pid=42",
		`--data-dir=C:\Temp\mf`,
		"--reopen-ui",
	})
	if !f.setupTask || !f.removeTask || !f.fromTask || !f.autoStartLaunch || !f.taskAutoStart || !f.elevatedRelaunch || !f.reopenUI {
		t.Fatalf("unexpected boolean flags parsed: %+v", f)
	}
	if f.waitPID != 42 || f.dataDir != `C:\Temp\mf` || f.userSID != "S-1-5-21-1-2-3-1001" {
		t.Fatalf("unexpected value flags parsed: %+v", f)
	}
}

func TestAutoStartOpenUIPersistenceAndSnapshot(t *testing.T) {
	svc := newTestCoreService(t)
	ts := httptest.NewServer(svc.routes())
	defer ts.Close()

	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()

	initSnap, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if initSnap.AutoStartOpenUI {
		t.Fatalf("expected AutoStartOpenUI default false (silent tray), got true")
	}

	tr := true
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:          "set_auto_start_open_ui",
		AutoStartOpenUI: &tr,
	}); err != nil {
		t.Fatalf("set_auto_start_open_ui(true): %v", err)
	}
	snap, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !snap.AutoStartOpenUI {
		t.Fatalf("expected AutoStartOpenUI=true in snapshot")
	}
	if !config.LoadConfig().AutoStartOpenUI {
		t.Fatalf("expected AutoStartOpenUI=true persisted to config.json")
	}
}

func TestLyricEnabledPreservesLockedAndPositionAcrossFullscreenRestore(t *testing.T) {
	svc := newTestCoreService(t)
	svc.mu.Lock()
	svc.cfg.Lyric.Enabled = true
	svc.cfg.Lyric.Locked = true
	svc.cfg.Lyric.X = 320
	svc.cfg.Lyric.Y = 860
	svc.cfg.Lyric.Width = 1280
	svc.mu.Unlock()

	ts := httptest.NewServer(svc.routes())
	defer ts.Close()
	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()

	// Entering fullscreen disables desktop lyric without touching X/Y/Width or locked intent.
	falseVal := false
	if err := client.Control(ctx, protocol.ControlRequest{Action: "lyric_enabled", Enabled: &falseVal}); err != nil {
		t.Fatalf("disable lyric: %v", err)
	}
	snapDisabled, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snapDisabled.LyricEnabled {
		t.Fatal("expected LyricEnabled=false after fullscreen hide")
	}

	// Exiting fullscreen restores Enabled=true and explicitly Locked=true while preserving custom coordinates.
	trueVal := true
	lockedVal := true
	if err := client.Control(ctx, protocol.ControlRequest{Action: "lyric_enabled", Enabled: &trueVal, Locked: &lockedVal}); err != nil {
		t.Fatalf("restore lyric locked: %v", err)
	}
	snapRestored, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !snapRestored.LyricEnabled || !snapRestored.LyricLocked {
		t.Fatalf("expected LyricEnabled=true LyricLocked=true after restore, got %v/%v", snapRestored.LyricEnabled, snapRestored.LyricLocked)
	}
	svc.mu.RLock()
	gotX, gotY, gotW := svc.cfg.Lyric.X, svc.cfg.Lyric.Y, svc.cfg.Lyric.Width
	svc.mu.RUnlock()
	if gotX != 320 || gotY != 860 || gotW != 1280 {
		t.Fatalf("lyric position/width altered on restore: (%d,%d,%d), want (320,860,1280)", gotX, gotY, gotW)
	}

	// Manual toggle-on without explicit Locked still defaults Locked=false.
	if err := client.Control(ctx, protocol.ControlRequest{Action: "lyric_enabled", Enabled: &falseVal}); err != nil {
		t.Fatal(err)
	}
	if err := client.Control(ctx, protocol.ControlRequest{Action: "lyric_enabled", Enabled: &trueVal}); err != nil {
		t.Fatal(err)
	}
	snapManual, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !snapManual.LyricEnabled || snapManual.LyricLocked {
		t.Fatalf("manual enable without Locked override should unlock, got %v/%v", snapManual.LyricEnabled, snapManual.LyricLocked)
	}
}

func TestPlaybackProgressPersistenceAndResume(t *testing.T) {
	svc1 := newTestCoreService(t)
	tr := protocol.Track{ID: 8801, Name: "Saved Song", Artist: "Artist", DurationMs: 240000}
	svc1.mu.Lock()
	svc1.qm.Set([]protocol.Track{tr}, 0, false, "loop")
	cur := tr
	svc1.current = &cur
	svc1.mu.Unlock()

	// Simulate an active paused/pending playback at 95s before shutdown.
	svc1.player.PreparePlayAt(240000, 95000)
	svc1.capturePositionBeforeClose()
	svc1.shutdown()
	svc1.flushQueueSave()

	dataDir, err := config.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	var disk1 persistedQueue
	if err := config.ReadJSON(filepath.Join(dataDir, "queue.json"), &disk1); err != nil {
		t.Fatalf("ReadJSON queue.json: %v", err)
	}
	if disk1.PositionMs != 95000 || disk1.TrackID != 8801 {
		t.Fatalf("persisted queue position = (%d, id=%d), want (95000, id=8801)", disk1.PositionMs, disk1.TrackID)
	}

	// Session 2 loads queue.json and must immediately report 95000ms while idle.
	newSvcInSameDir := func() *coreService {
		cfg := config.DefaultConfig()
		config.NormalizeCacheConfig(&cfg)
		s := &coreService{
			cfg:         cfg,
			ncm:         netease.NewClient(nil),
			token:       "test-token",
			quitCh:      make(chan struct{}),
			subscribers: make(map[chan protocol.PlayerSnapshot]struct{}),
			qm:          playbackQueue{activeIdx: -1},
			queueVer:    1,
			sysVolPct:   -1,
		}
		s.player = player.NewEngine(cfg.Volume, nil)
		s.initCacheDir(&cfg)
		s.loadSavedQueue()
		return s
	}

	svc2 := newSvcInSameDir()
	ts := httptest.NewServer(svc2.routes())
	client := protocol.NewClient(ts.Listener.Addr().String(), svc2.token)
	snapIdle, err := client.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapIdle.PositionMs != 95000 || snapIdle.DurationMs != 240000 || snapIdle.Playing {
		t.Fatalf("idle restored state mismatch: pos=%d dur=%d playing=%v", snapIdle.PositionMs, snapIdle.DurationMs, snapIdle.Playing)
	}

	// Seeking while idle updates resume position and persists asynchronously.
	if err := client.Control(context.Background(), protocol.ControlRequest{Action: "seek", Position: 120000}); err != nil {
		t.Fatalf("idle seek: %v", err)
	}
	snapSought, err := client.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapSought.PositionMs != 120000 {
		t.Fatalf("idle seek PositionMs = %d, want 120000", snapSought.PositionMs)
	}

	// Closing session 2 without pressing play must NOT overwrite 120000 with 0.
	svc2.capturePositionBeforeClose()
	svc2.shutdown()
	svc2.flushQueueSave()
	svc2.player.Close()
	ts.Close()

	var disk2 persistedQueue
	if err := config.ReadJSON(filepath.Join(dataDir, "queue.json"), &disk2); err != nil {
		t.Fatal(err)
	}
	if disk2.PositionMs != 120000 {
		t.Fatalf("session 2 idle close overwrote position: got %d, want 120000", disk2.PositionMs)
	}

	// Session 3 reloads 120000 and pressing play/resume primes engine directly at 120000ms.
	svc3 := newSvcInSameDir()
	defer func() {
		svc3.shutdown()
		if svc3.saveQueueDone != nil {
			<-svc3.saveQueueDone
		}
		svc3.player.Close()
	}()
	svc3.playOrResume()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		pos, _, _ := svc3.effectivePositionMs()
		if pos == 120000 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pos, _, _ := svc3.effectivePositionMs(); pos != 120000 {
		t.Fatalf("resumed effectivePositionMs = %d, want 120000", pos)
	}
}

func TestSetAudioEngineControlAndPersistence(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MUSICFOX_DATA_DIR", dir)
	inst, err := StartEmbedded(Options{DataDir: dir, CacheDir: t.TempDir(), DisableShell: true})
	if err != nil {
		t.Fatalf("StartEmbedded: %v", err)
	}
	defer inst.Shutdown()

	if got := inst.Snapshot().AudioEngine; got != "auto" {
		t.Fatalf("initial AudioEngine = %q, want auto", got)
	}
	if err := inst.Control(protocol.ControlRequest{Action: "set_audio_engine", AudioEngine: "legacy"}); err != nil {
		t.Fatalf("set_audio_engine(legacy): %v", err)
	}
	snap := inst.Snapshot()
	if snap.AudioEngine != "legacy" || snap.ActiveAudioBackend != "legacy" {
		t.Fatalf("after legacy: engine=%q backend=%q", snap.AudioEngine, snap.ActiveAudioBackend)
	}
	if loaded := config.LoadConfig().AudioEngine; loaded != "legacy" {
		t.Fatalf("persisted AudioEngine = %q, want legacy", loaded)
	}
	if err := inst.Control(protocol.ControlRequest{Action: "set_audio_engine", AudioEngine: "invalid"}); err != nil {
		t.Fatalf("set_audio_engine(invalid): %v", err)
	}
	if got := inst.Snapshot().AudioEngine; got != "auto" {
		t.Fatalf("normalized invalid AudioEngine = %q, want auto", got)
	}
}

func TestSetLoudnessNormControlAndPersistence(t *testing.T) {
	svc := newTestCoreService(t)
	ts := httptest.NewServer(svc.routes())
	defer ts.Close()

	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()

	initSnap, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if initSnap.LoudnessNorm || svc.player.LoudnessNormalization() {
		t.Fatalf("expected LoudnessNorm default false, got snap=%v engine=%v", initSnap.LoudnessNorm, svc.player.LoudnessNormalization())
	}

	// Missing loudness_norm pointer must fail validation.
	if err := client.Control(ctx, protocol.ControlRequest{Action: "set_loudness_norm"}); err == nil {
		t.Fatal("expected error when loudness_norm is omitted")
	}

	tr := true
	if err := client.Control(ctx, protocol.ControlRequest{Action: "set_loudness_norm", LoudnessNorm: &tr}); err != nil {
		t.Fatalf("set_loudness_norm(true): %v", err)
	}
	snapOn, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !snapOn.LoudnessNorm || !svc.player.LoudnessNormalization() || !config.LoadConfig().LoudnessNorm {
		t.Fatalf("loudness norm not enabled across snap/engine/disk: snap=%v eng=%v disk=%v",
			snapOn.LoudnessNorm, svc.player.LoudnessNormalization(), config.LoadConfig().LoudnessNorm)
	}

	fa := false
	if err := client.Control(ctx, protocol.ControlRequest{Action: "set_loudness_norm", LoudnessNorm: &fa}); err != nil {
		t.Fatalf("set_loudness_norm(false): %v", err)
	}
	snapOff, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snapOff.LoudnessNorm || svc.player.LoudnessNormalization() || config.LoadConfig().LoudnessNorm {
		t.Fatalf("loudness norm not disabled across snap/engine/disk: snap=%v eng=%v disk=%v",
			snapOff.LoudnessNorm, svc.player.LoudnessNormalization(), config.LoadConfig().LoudnessNorm)
	}
}

func TestToggleLyricHotkeyAndConflictClearing(t *testing.T) {
	svc := newTestCoreService(t)
	ts := httptest.NewServer(svc.routes())
	defer ts.Close()

	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()

	// Assigning toggle_lyric to Ctrl+Alt+P must clear default toggle_play.
	bindP := config.HotkeyBinding{
		Modifiers: config.ModControl | config.ModAlt,
		VK:        'P',
		Label:     "Ctrl+Alt+P",
	}
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:       "set_hotkey",
		HotkeyAction: "toggle_lyric",
		Hotkey:       &bindP,
	}); err != nil {
		t.Fatalf("set_hotkey(toggle_lyric): %v", err)
	}
	snap, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Hotkeys.ToggleLyric != bindP || snap.Hotkeys.TogglePlay != (config.HotkeyBinding{}) {
		t.Fatalf("toggle_lyric conflict clearing failed: %+v", snap.Hotkeys)
	}
	if disk := config.LoadConfig().Hotkeys; disk.ToggleLyric != bindP || disk.TogglePlay != (config.HotkeyBinding{}) {
		t.Fatalf("persisted toggle_lyric mismatch: %+v", disk)
	}

	// Reassigning toggle_play to Ctrl+Alt+P must clear toggle_lyric.
	if err := client.Control(ctx, protocol.ControlRequest{
		Action:       "set_hotkey",
		HotkeyAction: "toggle_play",
		Hotkey:       &bindP,
	}); err != nil {
		t.Fatalf("set_hotkey(toggle_play): %v", err)
	}
	snap2, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap2.Hotkeys.TogglePlay != bindP || snap2.Hotkeys.ToggleLyric != (config.HotkeyBinding{}) {
		t.Fatalf("toggle_play -> toggle_lyric clearing failed: %+v", snap2.Hotkeys)
	}

	// Direct check across all 6 hotkey slots when keeping toggle_lyric.
	shared := config.HotkeyBinding{Modifiers: config.ModControl | config.ModShift, VK: 'D', Label: "Ctrl+Shift+D"}
	hk := config.HotkeysConfig{
		TogglePlay:      shared,
		NextTrack:       shared,
		PrevTrack:       shared,
		LikeTrack:       shared,
		ToggleLyricLock: shared,
		ToggleLyric:     shared,
	}
	clearConflictingHotkey(&hk, "toggle_lyric", shared)
	empty := config.HotkeyBinding{}
	if hk.ToggleLyric != shared {
		t.Fatalf("keepAction toggle_lyric cleared: %+v", hk.ToggleLyric)
	}
	if hk.TogglePlay != empty || hk.NextTrack != empty || hk.PrevTrack != empty || hk.LikeTrack != empty || hk.ToggleLyricLock != empty {
		t.Fatalf("expected all other 5 slots cleared, got %+v", hk)
	}
}

func TestMiniModeControlsAndWin32Callbacks(t *testing.T) {
	svc := newTestCoreService(t)
	var openRoutes []string
	closeCount := 0
	var pushedShells []ShellState
	svc.onOpenUI = func(route string) { openRoutes = append(openRoutes, route) }
	svc.onCloseUI = func() { closeCount++ }
	svc.onShellPush = func(st ShellState) { pushedShells = append(pushedShells, st) }

	ts := httptest.NewServer(svc.routes())
	defer ts.Close()
	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()

	// Seed queue with 2 tracks.
	tracks := []protocol.Track{
		{ID: 501, Name: "Alpha", Artist: "Singer A", PicURL: "https://example.com/a.jpg"},
		{ID: 502, Name: "Beta", Artist: "Singer B", PicURL: "https://example.com/b.jpg"},
	}
	svc.mu.Lock()
	svc.qm.Set(tracks, 0, false, svc.cfg.PlayMode)
	cur0 := tracks[0]
	svc.current = &cur0
	svc.queueVer++
	svc.mu.Unlock()

	// HTTP enter_mini_mode -> MiniMode=true, ShellState pushed.
	if err := client.Control(ctx, protocol.ControlRequest{Action: "enter_mini_mode"}); err != nil {
		t.Fatalf("enter_mini_mode: %v", err)
	}
	snap, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !snap.MiniMode {
		t.Fatal("expected MiniMode=true after enter_mini_mode")
	}
	if len(pushedShells) == 0 || !pushedShells[len(pushedShells)-1].MiniMode {
		t.Fatalf("expected ShellState with MiniMode=true pushed, got %+v", pushedShells)
	}

	// HTTP exit_mini_mode -> MiniMode=false and opens UI cleanly (route "").
	if err := client.Control(ctx, protocol.ControlRequest{Action: "exit_mini_mode"}); err != nil {
		t.Fatalf("exit_mini_mode: %v", err)
	}
	snap, err = client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.MiniMode || len(openRoutes) != 1 || openRoutes[0] != "" {
		t.Fatalf("unexpected exit_mini_mode state: mini=%v routes=%v", snap.MiniMode, openRoutes)
	}

	cb := svc.actionCallbacks()

	// OnSetMiniMode(true) -> MiniMode=true, closes UI window.
	cb.OnSetMiniMode(true)
	snap, err = client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !snap.MiniMode || closeCount != 1 {
		t.Fatalf("OnSetMiniMode(true) failed: mini=%v closeCount=%d", snap.MiniMode, closeCount)
	}

	// OnMiniPosSaved -> saves MiniX / MiniY in config + disk.
	cb.OnMiniPosSaved(420, 160)
	svc.mu.RLock()
	mx, my := svc.cfg.MiniX, svc.cfg.MiniY
	svc.mu.RUnlock()
	diskCfg := config.LoadConfig()
	if mx != 420 || my != 160 || diskCfg.MiniX != 420 || diskCfg.MiniY != 160 {
		t.Fatalf("OnMiniPosSaved mismatch: mem=(%d,%d) disk=(%d,%d)", mx, my, diskCfg.MiniX, diskCfg.MiniY)
	}

	// OnCloseMiniToTray -> hides MiniMode WITHOUT opening UI.
	openCountBefore := len(openRoutes)
	cb.OnCloseMiniToTray()
	snap, err = client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.MiniMode || len(openRoutes) != openCountBefore {
		t.Fatalf("OnCloseMiniToTray failed: mini=%v openRoutes=%v", snap.MiniMode, openRoutes)
	}
	if pushedShells[len(pushedShells)-1].MiniMode {
		t.Fatalf("expected last pushed ShellState MiniMode=false after OnCloseMiniToTray")
	}

	// OnSetMiniMode(false) -> exits mini mode and opens UI.
	cb.OnSetMiniMode(true)
	cb.OnSetMiniMode(false)
	snap, err = client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.MiniMode || len(openRoutes) != openCountBefore+1 || openRoutes[len(openRoutes)-1] != "" {
		t.Fatalf("OnSetMiniMode(false) failed: mini=%v openRoutes=%v", snap.MiniMode, openRoutes)
	}

	// OnSetVolume clamps [0,1], updates player + config + ShellState.
	cb.OnSetVolume(-0.4)
	if v := svc.player.Volume(); v != 0 || config.LoadConfig().Volume != 0 || pushedShells[len(pushedShells)-1].Volume != 0 {
		t.Fatalf("OnSetVolume(-0.4) failed: player=%v disk=%v shell=%v", v, config.LoadConfig().Volume, pushedShells[len(pushedShells)-1].Volume)
	}
	cb.OnSetVolume(1.8)
	if v := svc.player.Volume(); v != 1 || config.LoadConfig().Volume != 1 || pushedShells[len(pushedShells)-1].Volume != 1 {
		t.Fatalf("OnSetVolume(1.8) failed: player=%v disk=%v shell=%v", v, config.LoadConfig().Volume, pushedShells[len(pushedShells)-1].Volume)
	}
	cb.OnSetVolume(0.45)
	if v := svc.player.Volume(); v != 0.45 || config.LoadConfig().Volume != 0.45 || pushedShells[len(pushedShells)-1].Volume != 0.45 {
		t.Fatalf("OnSetVolume(0.45) failed: player=%v disk=%v shell=%v", v, config.LoadConfig().Volume, pushedShells[len(pushedShells)-1].Volume)
	}

	// OnSetPlayMode normalizes mode, updates qm + QueueVer + ShellState + disk.
	cb.OnSetPlayMode("ORDER")
	snap, err = client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.PlayMode != "list" || config.LoadConfig().PlayMode != "list" || pushedShells[len(pushedShells)-1].PlayMode != "list" {
		t.Fatalf("OnSetPlayMode(ORDER) failed: snap=%q disk=%q shell=%q", snap.PlayMode, config.LoadConfig().PlayMode, pushedShells[len(pushedShells)-1].PlayMode)
	}
	verBeforeShuffle := snap.QueueVer
	cb.OnSetPlayMode("shuffle")
	snap, err = client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.PlayMode != "shuffle" || snap.QueueVer <= verBeforeShuffle || pushedShells[len(pushedShells)-1].PlayMode != "shuffle" {
		t.Fatalf("OnSetPlayMode(shuffle) failed: mode=%q ver=%d->%d", snap.PlayMode, verBeforeShuffle, snap.QueueVer)
	}
	cb.OnSetPlayMode("list")

	// OnPlayQueueIndex switches current track and updates ShellState.
	cb.OnPlayQueueIndex(1)
	snap, err = client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Current == nil || snap.Current.ID != 502 || snap.QueueIndex != 1 {
		t.Fatalf("OnPlayQueueIndex(1) failed: cur=%+v idx=%d", snap.Current, snap.QueueIndex)
	}
	lastShell := pushedShells[len(pushedShells)-1]
	if lastShell.TrackID != 502 || lastShell.QueueIndex != 1 || len(lastShell.Queue) != 2 {
		t.Fatalf("ShellState after OnPlayQueueIndex(1) mismatch: %+v", lastShell)
	}
}

func TestOpenRouteTransitionsAndLaunchArgs(t *testing.T) {
	if args := uiLaunchArgs(""); len(args) != 0 {
		t.Fatalf("uiLaunchArgs(\"\") = %v, want nil", args)
	}
	if args := uiLaunchArgs("settings"); len(args) != 1 || args[0] != "--route=settings" {
		t.Fatalf("uiLaunchArgs(\"settings\") = %v, want [--route=settings]", args)
	}

	svc := newTestCoreService(t)
	var opened []string
	svc.onOpenUI = func(route string) { opened = append(opened, route) }

	ts := httptest.NewServer(svc.routes())
	defer ts.Close()
	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()

	cb := svc.actionCallbacks()

	// Enter mini mode first, then open settings via tray -> exits mini mode, sets route="settings", seq=1.
	cb.OnSetMiniMode(true)
	cb.OnOpenSettings()
	snap1, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap1.MiniMode || snap1.OpenRoute != "settings" || snap1.OpenRouteSeq != 1 {
		t.Fatalf("after 1st OnOpenSettings: mini=%v route=%q seq=%d", snap1.MiniMode, snap1.OpenRoute, snap1.OpenRouteSeq)
	}

	// Second OnOpenSettings increments OpenRouteSeq again.
	cb.OnOpenSettings()
	snap2, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap2.OpenRoute != "settings" || snap2.OpenRouteSeq != 2 {
		t.Fatalf("after 2nd OnOpenSettings: route=%q seq=%d", snap2.OpenRoute, snap2.OpenRouteSeq)
	}

	// Subsequent normal OnOpenUI clears OpenRoute="" so fresh UI launches stay on Home.
	cb.OnOpenUI()
	snap3, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap3.OpenRoute != "" || snap3.OpenRouteSeq != 2 {
		t.Fatalf("after OnOpenUI: expected OpenRoute cleared to \"\" with seq=2, got route=%q seq=%d", snap3.OpenRoute, snap3.OpenRouteSeq)
	}

	// Control "open_ui" also exits mini mode and clears OpenRoute.
	cb.OnOpenSettings()
	cb.OnSetMiniMode(true)
	if err := client.Control(ctx, protocol.ControlRequest{Action: "open_ui"}); err != nil {
		t.Fatalf("control open_ui: %v", err)
	}
	snap4, err := client.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap4.MiniMode || snap4.OpenRoute != "" {
		t.Fatalf("after control open_ui: mini=%v route=%q", snap4.MiniMode, snap4.OpenRoute)
	}

	wantOpened := []string{"settings", "settings", "", "settings", ""}
	if len(opened) != len(wantOpened) {
		t.Fatalf("opened routes = %v, want %v", opened, wantOpened)
	}
	for i := range wantOpened {
		if opened[i] != wantOpened[i] {
			t.Fatalf("opened[%d] = %q, want %q (all=%v)", i, opened[i], wantOpened[i], opened)
		}
	}
}

func TestShellStateQueueReuseAndTickPlayingInMiniMode(t *testing.T) {
	svc := newTestCoreService(t)
	initPush := make(chan struct{}, 4)
	svc.onOverlayPush = func(OverlayState) {
		select {
		case initPush <- struct{}{}:
		default:
		}
	}
	select {
	case <-initPush:
	case <-time.After(30 * time.Millisecond):
	}
	svc.onOverlayPush = nil
	svc.mu.Lock()
	svc.qm.Set([]protocol.Track{
		{ID: 11, Name: "Track 11", Artist: "Art 11"},
		{ID: 12, Name: "Track 12", Artist: "Art 12"},
	}, 0, false, "list")
	cur := protocol.Track{ID: 11, Name: "Track 11", Artist: "Art 11"}
	svc.current = &cur
	svc.lyrics = []protocol.LyricLine{
		{StartMs: 0, EndMs: 4000, Text: "Line One"},
		{StartMs: 4000, EndMs: 9000, Text: "Line Two"},
	}
	svc.resumePosMs = 6000
	svc.cfg.Lyric.Enabled = false
	svc.cfg.Lyric.MenuBarEnabled = false
	svc.miniMode = false
	svc.mu.Unlock()

	// buildShellState caches converted queue slice across calls with unchanged queueVer.
	st1 := svc.buildShellState()
	st2 := svc.buildShellState()
	if len(st1.Queue) != 2 || len(st2.Queue) != 2 || &st1.Queue[0] != &st2.Queue[0] {
		t.Fatalf("expected cachedMiniQueue slice reuse when queueVer is unchanged")
	}
	svc.mu.Lock()
	svc.queueVer++
	svc.mu.Unlock()
	st3 := svc.buildShellState()
	if len(st3.Queue) != 2 || &st3.Queue[0] == &st1.Queue[0] {
		t.Fatalf("expected cachedMiniQueue slice rebuild after queueVer increment")
	}

	// tickPlaying with !hasSubs and !lyricOn skips overlay when miniMode=false.
	var pushed []OverlayState
	svc.onOverlayPush = func(ov OverlayState) { pushed = append(pushed, ov) }
	if line := svc.tickPlaying(0, -2); line != -1 || len(pushed) != 0 {
		t.Fatalf("expected no overlay push when lyricOn=false && miniMode=false, got line=%d pushed=%d", line, len(pushed))
	}

	// Enabling miniMode with lyricOn=false must advance tickPlaying and push OverlayState.Line1.
	svc.mu.Lock()
	svc.miniMode = true
	svc.mu.Unlock()
	if line := svc.tickPlaying(0, -2); line != 1 || len(pushed) != 1 || pushed[0].Line1 != "Line Two" {
		t.Fatalf("expected active line 1 ('Line Two') pushed in miniMode, got line=%d pushed=%+v", line, pushed)
	}

	// Also verify hasSubs=true non-broadcast tick pushes OverlayState when lyricOn=false && miniMode=true.
	sub := make(chan protocol.PlayerSnapshot, 4)
	svc.subMu.Lock()
	svc.subscribers[sub] = struct{}{}
	svc.subMu.Unlock()
	pushed = nil
	if line := svc.tickPlaying(1, 1); line != 1 || len(pushed) != 1 || pushed[0].Line1 != "Line Two" {
		t.Fatalf("expected overlay push on hasSubs non-broadcast tick in miniMode, got line=%d pushed=%+v", line, pushed)
	}
}

type shellCountDriver struct {
	PlatformDriver
	mu     sync.Mutex
	shells []ShellState
}

func (d *shellCountDriver) UpdateShell(st ShellState) {
	d.mu.Lock()
	d.shells = append(d.shells, st)
	d.mu.Unlock()
}

func (d *shellCountDriver) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.shells)
}

func TestPushShellStateDeduplicatesDriverUpdatesByMetadataAndQueueVer(t *testing.T) {
	svc := newTestCoreService(t)
	drv := &shellCountDriver{PlatformDriver: svc.drv}
	svc.mu.Lock()
	svc.drv = drv
	svc.shellStarted = true
	svc.qm.Set([]protocol.Track{
		{ID: 101, Name: "Alpha", Artist: "Art A"},
		{ID: 102, Name: "Beta", Artist: "Art B"},
	}, 0, false, "list")
	cur := protocol.Track{ID: 101, Name: "Alpha", Artist: "Art A"}
	svc.current = &cur
	svc.queueVer = 5
	svc.resumePosMs = 1000
	svc.mu.Unlock()

	svc.pushShellState()
	if got := drv.count(); got != 1 {
		t.Fatalf("first pushShellState count=%d, want 1", got)
	}
	if drv.shells[0].QueueVer != 5 {
		t.Fatalf("expected QueueVer=5 on ShellState, got %d", drv.shells[0].QueueVer)
	}

	// Advancing playback position alone must NOT push full shell state again.
	svc.mu.Lock()
	svc.resumePosMs = 5000
	svc.mu.Unlock()
	svc.pushShellState()
	if got := drv.count(); got != 1 {
		t.Fatalf("position-only change pushed shell state again: count=%d, want 1", got)
	}

	// Changing QueueVer triggers a new driver UpdateShell.
	svc.mu.Lock()
	svc.queueVer = 6
	svc.mu.Unlock()
	svc.pushShellState()
	if got := drv.count(); got != 2 {
		t.Fatalf("queueVer change count=%d, want 2", got)
	}

	// Changing PlayMode triggers a new driver UpdateShell.
	svc.mu.Lock()
	svc.cfg.PlayMode = "shuffle"
	svc.mu.Unlock()
	svc.pushShellState()
	if got := drv.count(); got != 3 {
		t.Fatalf("playMode change count=%d, want 3", got)
	}

	// Changing TrackID triggers a new driver UpdateShell.
	svc.mu.Lock()
	cur2 := protocol.Track{ID: 102, Name: "Beta", Artist: "Art B"}
	svc.current = &cur2
	svc.mu.Unlock()
	svc.pushShellState()
	if got := drv.count(); got != 4 {
		t.Fatalf("track change count=%d, want 4", got)
	}
}

type coresvcRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn coresvcRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return fn(r)
}

func TestCoreServiceMultiMethodLoginIPCAndSnapshot(t *testing.T) {
	svc := newTestCoreService(t)
	svc.ncm.SetHTTPClient(&http.Client{
		Transport: coresvcRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/weapi/sms/captcha/sent":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"code":200}`)),
					Request:    r,
				}, nil
			case "/weapi/login/cellphone":
				h := make(http.Header)
				h.Add("Set-Cookie", "MUSIC_U=ipc_cell; Path=/")
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     h,
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"profile":{"userId":54321,"nickname":"CaptchaVIP"}}`)),
					Request:    r,
				}, nil
			case "/weapi/login":
				h := make(http.Header)
				h.Add("Set-Cookie", "MUSIC_U=ipc_mail; Path=/")
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     h,
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"profile":{"userId":98765,"nickname":"MailVIP"}}`)),
					Request:    r,
				}, nil
			case "/weapi/song/like/get":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"ids":[101,202]}`)),
					Request:    r,
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"code":404}`)),
					Request:    r,
				}, nil
			}
		}),
	})

	ts := httptest.NewServer(svc.routes())
	defer ts.Close()
	client := protocol.NewClient(ts.Listener.Addr().String(), svc.token)
	ctx := context.Background()

	if err := client.SendCaptcha(ctx, protocol.CaptchaSendRequest{Phone: "13900139000", CountryCode: "86"}); err != nil {
		t.Fatalf("IPC SendCaptcha failed: %v", err)
	}
	cellRes, err := client.LoginCellphone(ctx, protocol.CellphoneLoginRequest{Phone: "13900139000", CountryCode: "86", Captcha: "654321"})
	if err != nil || cellRes.Profile == nil || cellRes.Profile.UserID != 54321 {
		t.Fatalf("IPC LoginCellphone = (%+v, %v)", cellRes, err)
	}
	snap, err := client.State(ctx)
	if err != nil || snap.User == nil || snap.User.Nickname != "CaptchaVIP" {
		t.Fatalf("expected snapshot user CaptchaVIP, got (%+v, %v)", snap.User, err)
	}

	pwdRes, err := client.LoginPassword(ctx, protocol.PasswordLoginRequest{Account: "user@163.com", Password: "pw", CountryCode: "86"})
	if err != nil || pwdRes.Profile == nil || pwdRes.Profile.UserID != 98765 {
		t.Fatalf("IPC LoginPassword = (%+v, %v)", pwdRes, err)
	}
	snap2, err := client.State(ctx)
	if err != nil || snap2.User == nil || snap2.User.Nickname != "MailVIP" {
		t.Fatalf("expected snapshot user MailVIP, got (%+v, %v)", snap2.User, err)
	}
}

func TestCoreServicePlaybackUsesCloudFallback(t *testing.T) {
	svc := newTestCoreService(t)
	config.SetRuntimeDirs(os.Getenv("MUSICFOX_DATA_DIR"), os.Getenv("MUSICFOX_EXE_DIR"))
	jar, err := config.NewPersistentCookieJar()
	if err != nil {
		t.Fatal(err)
	}
	svc.ncm = netease.NewClient(jar)
	var cloudCalls int
	svc.ncm.SetHTTPClient(&http.Client{
		Transport: coresvcRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/weapi/login":
				h := make(http.Header)
				h.Add("Set-Cookie", "MUSIC_U=ipc_cloud_play; Path=/")
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     h,
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"profile":{"userId":1122,"nickname":"CloudUser"}}`)),
					Request:    r,
				}, nil
			case "/weapi/v1/cloud/get":
				cloudCalls++
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body: io.NopCloser(strings.NewReader(`{
						"code": 200,
						"count": 1,
						"hasMore": false,
						"data": [{
							"songId": 55001,
							"songName": "NoCopyrightHit",
							"artist": "SingerX",
							"album": "AlbumX",
							"fileName": "SingerX - NoCopyrightHit.mp3",
							"simpleSong": {"id": 55001, "name": "NoCopyrightHit", "ar": [{"id": 1, "name": "SingerX"}]}
						}]
					}`)),
					Request: r,
				}, nil
			case "/eapi/cloud/dowonload":
				// Succeed only after /weapi/v1/cloud/get has been queried (so track ID 88888 fails and cloud track 55001 rescues it).
				if cloudCalls == 0 {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":{}}`)),
						Request:    r,
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":{"url":"https://127.0.0.1:1/cloud-55001.mp3","type":"mp3"}}`)),
					Request:    r,
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":[]}`)),
					Request:    r,
				}, nil
			}
		}),
	})

	ctx := context.Background()
	if _, err := svc.ncm.LoginPassword(ctx, "user@example.com", "pw", "86"); err != nil {
		t.Fatalf("LoginPassword failed: %v", err)
	}
	res, err := svc.ncm.ResolveTrackStream(ctx, protocol.Track{
		ID:     88888,
		Name:   "NoCopyrightHit",
		Artist: "SingerX",
	}, "exhigh")
	if err != nil {
		t.Fatalf("expected coresvc ncm ResolveTrackStream to rescue track via cloud disk, got err=%v", err)
	}
	if res.URL != "https://127.0.0.1:1/cloud-55001.mp3" || cloudCalls == 0 {
		t.Fatalf("unexpected resolved cloud fallback result: %+v cloudCalls=%d", res, cloudCalls)
	}
}

func TestPlayAtIndexFromDoesNotBlockLockDuringSlowResolveOrSwitch(t *testing.T) {
	svc := newTestCoreService(t)
	track1Blocked := make(chan struct{})
	track1Release := make(chan struct{})
	var track1Once sync.Once
	var track3Resolved atomic.Int32

	var callNum atomic.Int32
	svc.ncm.SetHTTPClient(&http.Client{
		Transport: coresvcRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			n := callNum.Add(1)
			if n == 1 {
				track1Once.Do(func() { close(track1Blocked) })
				select {
				case <-r.Context().Done():
					return nil, r.Context().Err()
				case <-track1Release:
				}
			}
			track3Resolved.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":[]}`)),
				Request:    r,
			}, nil
		}),
	})

	tracks := []protocol.Track{
		{ID: 1001, Name: "Track 1", Artist: "A", DurationMs: 120000},
		{ID: 1002, Name: "Track 2", Artist: "B", DurationMs: 120000},
		{ID: 1003, Name: "Track 3", Artist: "C", DurationMs: 120000},
	}
	svc.mu.Lock()
	svc.qm.Set(tracks, 0, false, "list")
	svc.mu.Unlock()

	svc.playAtIndex(0)
	select {
	case <-track1Blocked:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for track 1 resolve to start")
	}

	// While track 1 is blocked, switching tracks, querying snapshots, and pausing must all return promptly without blocking on s.mu.
	start := time.Now()
	svc.playAtIndex(1)
	snap := svc.buildSnapshot(true)
	if snap.Current == nil || snap.Current.ID != 1002 {
		t.Fatalf("expected immediate current track 1002, got %+v", snap.Current)
	}
	svc.stepTrack(1)
	snap2 := svc.buildSnapshot(true)
	if snap2.Current == nil || snap2.Current.ID != 1003 {
		t.Fatalf("expected immediate step to track 1003, got %+v", snap2.Current)
	}
	svc.pausePlayback()
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("playAtIndex/snapshot/pause took %v while previous track blocked", elapsed)
	}

	close(track1Release)
	// Wait briefly to ensure late track 1/2 completion does not overwrite current track 1003.
	time.Sleep(40 * time.Millisecond)
	snap3 := svc.buildSnapshot(true)
	if snap3.Current == nil || snap3.Current.ID != 1003 {
		t.Fatalf("late cleanup/error overwrote current track: got %+v", snap3.Current)
	}
}

func TestAutoSkipOnFailureWithCapAndModeGuards(t *testing.T) {
	// Helper HTTP transport returning a playable WAV for track IDs in playableSet, and empty/unplayable for others.
	var wavBuf bytes.Buffer
	wavBuf.WriteString("RIFF")
	dataBytes := 44100 * 4 // 1s 44.1kHz stereo 16-bit silent WAV
	for _, v := range []uint32{uint32(36 + dataBytes)} {
		wavBuf.Write([]byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)})
	}
	wavBuf.WriteString("WAVEfmt ")
	wavBuf.Write([]byte{16, 0, 0, 0, 1, 0, 2, 0})
	sr := uint32(44100)
	wavBuf.Write([]byte{byte(sr), byte(sr >> 8), byte(sr >> 16), byte(sr >> 24)})
	br := uint32(44100 * 4)
	wavBuf.Write([]byte{byte(br), byte(br >> 8), byte(br >> 16), byte(br >> 24)})
	wavBuf.Write([]byte{4, 0, 16, 0})
	wavBuf.WriteString("data")
	wavBuf.Write([]byte{byte(dataBytes), byte(dataBytes >> 8), byte(dataBytes >> 16), byte(dataBytes >> 24)})
	wavBuf.Write(make([]byte, dataBytes))
	wavPayload := wavBuf.Bytes()

	audioSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/good.wav" {
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wavPayload)
			return
		}
		http.Error(w, "broken audio", http.StatusInternalServerError)
	}))
	defer audioSrv.Close()

	makeTracks := func(n int) []protocol.Track {
		out := make([]protocol.Track, n)
		for i := 0; i < n; i++ {
			out[i] = protocol.Track{
				ID:         int64(3000 + i),
				Name:       fmt.Sprintf("Track %d", i),
				Artist:     "Tester",
				DurationMs: 1000,
			}
		}
		return out
	}

	// 1. Cap enforcement in loop mode with 8 all-bad tracks: skips at most min(5, 8-1) = 5 times, stops at index 5 with clear statusNote.
	t.Run("LoopCapStopsAtMin5OrQueueLenMinus1", func(t *testing.T) {
		svc := newTestCoreService(t)
		svc.autoSkipDelay = 15 * time.Millisecond
		svc.ncm.SetHTTPClient(&http.Client{
			Transport: coresvcRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":[]}`)),
					Request:    r,
				}, nil
			}),
		})

		tracks := makeTracks(8)
		svc.mu.Lock()
		svc.cfg.PlayMode = "loop"
		svc.qm.Set(tracks, 0, false, "loop")
		svc.mu.Unlock()

		svc.playAtIndex(0)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			svc.mu.RLock()
			cur := svc.current
			note := svc.statusNote
			fails := svc.autoSkipFailCount
			svc.mu.RUnlock()
			if cur != nil && cur.ID == 3005 && fails == 6 && strings.Contains(note, "已停止") {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}

		time.Sleep(60 * time.Millisecond) // verify no further skips happen after cap
		svc.mu.RLock()
		cur := svc.current
		idx := svc.qm.ActiveIndex("loop")
		note := svc.statusNote
		fails := svc.autoSkipFailCount
		svc.mu.RUnlock()
		if cur == nil || cur.ID != 3005 || idx != 5 || fails != 6 {
			t.Fatalf("expected stop at track 3005 (idx=5, fails=6), got cur=%+v idx=%d fails=%d note=%q", cur, idx, fails, note)
		}
		if !strings.Contains(note, "已停止") {
			t.Fatalf("expected stopped statusNote, got %q", note)
		}
	})

	// 2. Small 2-track all-bad queue skips at most min(5, 2-1) = 1 time (does not wrap infinitely).
	t.Run("TwoTrackQueueSkipsOnceAndStops", func(t *testing.T) {
		svc := newTestCoreService(t)
		svc.autoSkipDelay = 15 * time.Millisecond
		svc.ncm.SetHTTPClient(&http.Client{
			Transport: coresvcRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":[]}`)),
					Request:    r,
				}, nil
			}),
		})

		tracks := makeTracks(2)
		svc.mu.Lock()
		svc.cfg.PlayMode = "loop"
		svc.qm.Set(tracks, 0, false, "loop")
		svc.mu.Unlock()

		svc.playAtIndex(0)
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			svc.mu.RLock()
			fails := svc.autoSkipFailCount
			svc.mu.RUnlock()
			if fails == 2 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(60 * time.Millisecond)
		svc.mu.RLock()
		idx := svc.qm.ActiveIndex("loop")
		fails := svc.autoSkipFailCount
		svc.mu.RUnlock()
		if idx != 1 || fails != 2 {
			t.Fatalf("expected 2-track queue to stop at idx=1 with fails=2, got idx=%d fails=%d", idx, fails)
		}
	})

	// 3. Single mode and list mode tail do NOT auto-skip on failure.
	t.Run("SingleAndListTailDoNotAutoSkip", func(t *testing.T) {
		for _, mode := range []string{"single", "list"} {
			svc := newTestCoreService(t)
			svc.autoSkipDelay = 15 * time.Millisecond
			svc.ncm.SetHTTPClient(&http.Client{
				Transport: coresvcRoundTripFunc(func(r *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":[]}`)),
						Request:    r,
					}, nil
				}),
			})
			tracks := makeTracks(3)
			startIdx := 0
			if mode == "list" {
				startIdx = 2
			}
			svc.mu.Lock()
			svc.cfg.PlayMode = mode
			svc.qm.Set(tracks, startIdx, false, mode)
			svc.mu.Unlock()

			svc.playAtIndex(startIdx)
			deadline := time.Now().Add(time.Second)
			for time.Now().Before(deadline) {
				svc.mu.RLock()
				note := svc.statusNote
				svc.mu.RUnlock()
				if note != "" {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			time.Sleep(60 * time.Millisecond)
			svc.mu.RLock()
			gotIdx := svc.qm.ActiveIndex(mode)
			note := svc.statusNote
			svc.mu.RUnlock()
			if gotIdx != startIdx || !strings.HasPrefix(note, "播放失败:") {
				t.Fatalf("mode=%s unexpectedly skipped or cleared status: idx=%d (want %d) note=%q", mode, gotIdx, startIdx, note)
			}
		}
	})

	// 4. Mid-playback onStreamError triggers auto-skip, Pause cancels pending auto-skip, and onTrackEnded resets failure counter.
	t.Run("OnStreamErrorSkipsPauseCancelsAndSuccessResets", func(t *testing.T) {
		svc := newTestCoreService(t)
		svc.autoSkipDelay = 30 * time.Millisecond
		svc.ncm.SetHTTPClient(&http.Client{
			Transport: coresvcRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":[]}`)),
					Request:    r,
				}, nil
			}),
		})

		tracks := makeTracks(3)
		svc.mu.Lock()
		svc.cfg.PlayMode = "loop"
		svc.qm.Set(tracks, 0, false, "loop")
		cur0 := tracks[0]
		svc.current = &cur0
		svc.mu.Unlock()

		// Trigger onStreamError -> skips from 0 to 1, then 1 fails -> skips to 2, etc.
		// Pause right after onStreamError -> must cancel pending auto-skip.
		svc.onStreamError(errors.New("flac sync broken"))
		svc.mu.RLock()
		fails1 := svc.autoSkipFailCount
		note1 := svc.statusNote
		svc.mu.RUnlock()
		if fails1 != 1 || !strings.Contains(note1, "flac sync broken") {
			t.Fatalf("after onStreamError: fails=%d note=%q", fails1, note1)
		}
		svc.pausePlayback()
		time.Sleep(70 * time.Millisecond)
		if got := svc.qm.ActiveIndex("loop"); got != 0 {
			t.Fatalf("pausePlayback failed to cancel pending auto-skip: idx=%d, want 0", got)
		}

		// Calling onStreamError without pause advances to track 1 after delay.
		svc.onStreamError(errors.New("stream error 2"))
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if svc.qm.ActiveIndex("loop") == 1 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got := svc.qm.ActiveIndex("loop"); got != 1 {
			t.Fatalf("expected onStreamError to auto-skip to idx 1, got %d", got)
		}

		// Natural track completion (onTrackEnded) resets autoSkipFailCount back to 0.
		svc.onTrackEnded()
		svc.mu.RLock()
		failsAfterEnd := svc.autoSkipFailCount
		svc.mu.RUnlock()
		if failsAfterEnd != 0 {
			t.Fatalf("expected onTrackEnded to reset autoSkipFailCount to 0, got %d", failsAfterEnd)
		}
	})

	// 5. End-to-end auto-skip from 2 bad tracks to a healthy playable track clears statusNote.
	t.Run("AutoSkipToGoodTrackPlaysAndClearsStatusNote", func(t *testing.T) {
		svc := newTestCoreService(t)
		svc.autoSkipDelay = 15 * time.Millisecond
		var resolveCalls atomic.Int32
		svc.ncm.SetHTTPClient(&http.Client{
			Transport: coresvcRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/weapi/song/enhance/player/url/v1" {
					// First 2 tracks fail resolve (multiple quality cascade calls per track); once activeIdx == 2, return good.wav.
					svc.mu.RLock()
					cur := svc.current
					svc.mu.RUnlock()
					if cur != nil && cur.ID == 3002 {
						resolveCalls.Add(1)
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     make(http.Header),
							Body:       io.NopCloser(strings.NewReader(fmt.Sprintf(`{"code":200,"data":[{"id":3002,"url":%q,"type":"wav","level":"standard"}]}`, audioSrv.URL+"/good.wav"))),
							Request:    r,
						}, nil
					}
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":[]}`)),
					Request:    r,
				}, nil
			}),
		})

		tracks := makeTracks(3)
		svc.mu.Lock()
		svc.cfg.PlayMode = "list"
		svc.qm.Set(tracks, 0, false, "list")
		svc.mu.Unlock()

		svc.playAtIndex(0)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if svc.qm.ActiveIndex("list") == 2 && svc.player.HasLoadedTrack() && !svc.player.IsPending() {
				break
			}
			svc.mu.RLock()
			note := svc.statusNote
			idx := svc.qm.ActiveIndex("list")
			svc.mu.RUnlock()
			if idx == 2 && strings.Contains(note, "播放失败") && !strings.Contains(note, "no playable URL") {
				// On headless CI without audio sink, PlayTrackWithGen fails at ensureSpeaker before resolve(); verify we reached track 2.
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got := svc.qm.ActiveIndex("list"); got != 2 {
			t.Fatalf("expected auto-skip to reach track idx 2, got %d", got)
		}
		svc.mu.RLock()
		note := svc.statusNote
		svc.mu.RUnlock()
		if svc.player.HasLoadedTrack() {
			if resolveCalls.Load() == 0 {
				t.Fatalf("expected track 3002 to be resolved after skipping bad tracks")
			}
			if note != "" {
				t.Fatalf("expected statusNote to clear after playing track 3002, got %q", note)
			}
		} else {
			if !strings.Contains(note, "播放失败") || strings.Contains(note, "no playable URL") {
				t.Fatalf("expected headless audio-sink error at track 2, got statusNote=%q (resolveCalls=%d)", note, resolveCalls.Load())
			}
		}
	})
}

func TestPlaySessionScrobbleThresholdsAndNewRoutes(t *testing.T) {
	svc := newTestCoreService(t)

	// 1. Play session accumulation, pause/resume, ui <5s skip vs >=5s report, playend fallback & cap.
	svc.mu.Lock()
	svc.startPlaySessionLocked(1, protocol.Track{ID: 1001, DurationMs: 180_000}, &protocol.PlaySource{Kind: "playlist", ID: 77})
	svc.session.accumulated = 3 * time.Second
	svc.pausePlaySessionLocked()
	svc.resumePlaySessionLocked()
	repShortUI := svc.finishPlaySessionLocked("ui")
	if repShortUI != nil {
		t.Fatalf("expected ui skip under 5s to be dropped, got %+v", repShortUI)
	}

	svc.startPlaySessionLocked(2, protocol.Track{ID: 1002, DurationMs: 120_000}, &protocol.PlaySource{Kind: "playlist", ID: 88})
	svc.session.accumulated = 42 * time.Second
	svc.session.resumedAt = time.Time{}
	repUI := svc.finishPlaySessionLocked("ui")
	if repUI == nil || repUI.SongID != 1002 || repUI.SourceType != "list" || repUI.SourceID != 88 || repUI.PlayedSec != 42 || repUI.EndType != "ui" {
		t.Fatalf("unexpected ui PlayReport: %+v", repUI)
	}

	svc.startPlaySessionLocked(3, protocol.Track{ID: 1003, DurationMs: 150_000}, &protocol.PlaySource{Kind: "fm"})
	svc.session.accumulated = 0
	svc.session.resumedAt = time.Time{}
	repEnd := svc.finishPlaySessionLocked("playend")
	if repEnd == nil || repEnd.SongID != 1003 || repEnd.SourceType != "userfm" || repEnd.SourceID != 0 || repEnd.PlayedSec != 150 || repEnd.EndType != "playend" {
		t.Fatalf("unexpected playend PlayReport: %+v", repEnd)
	}

	svc.startPlaySessionLocked(4, protocol.Track{ID: 1004, DurationMs: 60_000}, &protocol.PlaySource{Kind: "album", ID: 55})
	svc.session.accumulated = 95 * time.Second
	svc.session.resumedAt = time.Time{}
	repCap := svc.finishPlaySessionLocked("playend")
	if repCap == nil || repCap.PlayedSec != 60 || repCap.SourceType != "album" || repCap.SourceID != 55 {
		t.Fatalf("expected playend PlayedSec capped to duration 60s, got %+v", repCap)
	}
	svc.mu.Unlock()

	// 2. New HTTP routes: /api/recent/songs, /api/playlist/sub, /api/intelligence, /api/fm/trash.
	svc.mu.Lock()
	svc.user = &protocol.UserProfile{UserID: 42, Nickname: "Tester"}
	svc.mu.Unlock()
	svc.ncm.SetHTTPClient(&http.Client{
		Transport: coresvcRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			mkJSON := func(body string) *http.Response {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(body)),
				}
			}
			switch r.URL.Path {
			case "/weapi/play-record/song/list":
				return mkJSON(`{"code":200,"data":{"total":1,"list":[{"resourceId":"501","playTime":123,"data":{"id":501,"name":"Recent One","dt":190000,"ar":[{"id":1,"name":"Artist"}]}}]}}`), nil
			case "/weapi/playlist/subscribe", "/weapi/playlist/unsubscribe":
				return mkJSON(`{"code":200}`), nil
			case "/weapi/playmode/intelligence/list":
				return mkJSON(`{"code":200,"data":[{"id":601,"songInfo":{"id":601,"name":"Heart Song","dt":210000}}]}`), nil
			case "/weapi/radio/trash/add":
				return mkJSON(`{"code":200}`), nil
			default:
				t.Fatalf("unexpected netease path: %s", r.URL.Path)
				return nil, nil
			}
		}),
	})

	ts := httptest.NewServer(svc.routes())
	defer ts.Close()
	client := protocol.NewClient(strings.TrimPrefix(ts.URL, "http://"), svc.token)
	ctx := context.Background()

	recent, err := client.RecentSongs(ctx, 20)
	if err != nil || len(recent) != 1 || recent[0].ID != 501 {
		t.Fatalf("RecentSongs route failed: err=%v res=%+v", err, recent)
	}
	if err := client.SubPlaylist(ctx, 777, true); err != nil {
		t.Fatalf("SubPlaylist(true) route failed: %v", err)
	}
	if err := client.SubPlaylist(ctx, 777, false); err != nil {
		t.Fatalf("SubPlaylist(false) route failed: %v", err)
	}
	intel, err := client.IntelligenceList(ctx, 601, 777)
	if err != nil || len(intel) != 1 || intel[0].ID != 601 {
		t.Fatalf("IntelligenceList route failed: err=%v res=%+v", err, intel)
	}
	if err := client.FMTrash(ctx, 801, 25); err != nil {
		t.Fatalf("FMTrash route failed: %v", err)
	}
}
