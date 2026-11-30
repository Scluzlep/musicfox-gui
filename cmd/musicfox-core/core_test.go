package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	}
	svc.player = player.NewEngine(cfg.Volume, nil)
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
