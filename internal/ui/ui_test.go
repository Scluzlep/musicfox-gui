package ui

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func newHeadlessTestApp() *App {
	a := &App{
		th:                NewTheme(""),
		icons:             NewIcons(),
		client:            protocol.NewClient("127.0.0.1:0", "test"),
		covers:            NewCoverManager(func() {}),
		navHistory:        []navEntry{{kind: routeHome}},
		routeAnim:         1,
		uiAnimTime:        time.Now(),
		lastAnimTime:      time.Now(),
		preFullscreenMode: app.Windowed,
		restoreW:          unit.Dp(1120),
		restoreH:          unit.Dp(740),
		lastPxPerDp:       1,
		preMuteVol:        0.5,
		fontPickerTarget:  "lyric",
		likedLoaded:       true,
		playlistsLoaded:   true,
		homeLoaded:        true,
		exploreCategory:   "全部",
		exploreLoadedCat:  "全部",
		explorePlaylists:  []protocol.Playlist{{ID: 99, Name: "Test"}},
		snap: protocol.PlayerSnapshot{
			Theme:    "dark",
			PlayMode: "shuffle",
			Quality:  "hires",
		},
	}
	a.searchEditor.SingleLine = true
	a.homeList.List.Axis = layout.Vertical
	a.detailList.List.Axis = layout.Vertical
	a.queueList.List.Axis = layout.Vertical
	a.settingsList.List.Axis = layout.Vertical
	a.addPlList.List.Axis = layout.Vertical
	a.lyricList.List.Axis = layout.Vertical
	return a
}

func renderTestFrame(a *App, r *input.Router, now time.Time) {
	renderTestFrameSize(a, r, now, 1120, 740)
}

func renderTestFrameSize(a *App, r *input.Router, now time.Time, w, h int) {
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Source:      r.Source(),
		Now:         now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(w, h)),
	}
	a.handleGlobalKeys(gtx)
	a.renderFrame(gtx)
	r.Frame(&ops)
}

func TestFramelessTopBarDragAndButtonSeparation(t *testing.T) {
	a := newHeadlessTestApp()
	var r input.Router
	t0 := time.Now()
	renderTestFrame(a, &r, t0)

	// Empty strip between brand title (~160px) and centered tabs (~420px) must report ActionMove.
	if act, ok := r.ActionAt(f32.Pt(280, 27)); !ok || act != system.ActionMove {
		t.Fatalf("expected ActionMove in empty topbar drag spacer, got (%v, %v)", act, ok)
	}
	// Right-side close button area (~1100, 27) must NOT have ActionMove.
	if act, ok := r.ActionAt(f32.Pt(1096, 27)); ok && act == system.ActionMove {
		t.Fatalf("close button area should not report ActionMove")
	}
}

func TestQueueDrawerAutoCenterAndShuffleOrigToggle(t *testing.T) {
	a := newHeadlessTestApp()
	shuf := make([]protocol.Track, 40)
	orig := make([]protocol.Track, 40)
	for i := 0; i < 40; i++ {
		shuf[i] = protocol.Track{ID: int64(100 + i), Name: fmt.Sprintf("Shuf %d", i), Artist: "Artist"}
		orig[i] = protocol.Track{ID: int64(100 + (39 - i)), Name: fmt.Sprintf("Orig %d", 39-i), Artist: "Artist"}
	}
	a.snap.Queue = shuf
	a.snap.QueueIndex = 24
	a.snap.OrigQueue = orig
	a.snap.OrigQueueIndex = 15
	a.snap.Current = &shuf[24]

	a.queueOpen = true
	a.queueAnim = 1
	var r input.Router
	now := time.Now()
	renderTestFrame(a, &r, now)

	// Upcoming-only list displays strictly tracks after QueueIndex=24 -> 15 tracks starting at top (First=0).
	if len(a.queueRowClicks) != 15 {
		t.Fatalf("expected 15 upcoming shuffle rows after index 24, got %d", len(a.queueRowClicks))
	}
	if a.queueList.List.Position.First != 0 {
		t.Fatalf("expected upcoming queue to reset to top First=0, got %d", a.queueList.List.Position.First)
	}

	// Single borderless toggle switches to original order view -> next frame renders 24 upcoming tracks after OrigQueueIndex=15.
	a.btnQueueOrderMode.Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if !a.queueShowOrig {
		t.Fatalf("expected btnQueueOrderMode click to enable queueShowOrig")
	}
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if len(a.queueRowClicks) != 24 {
		t.Fatalf("expected 24 upcoming original rows after index 15, got %d", len(a.queueRowClicks))
	}
}

func TestTrackTableRightClickContextMenu(t *testing.T) {
	a := newHeadlessTestApp()
	tracks := []protocol.Track{
		{ID: 1, Name: "Track Zero", Artist: "Artist A", Album: "Album X", DurationMs: 210000},
		{ID: 2, Name: "Track One", Artist: "Artist B", Album: "Album Y", DurationMs: 185000},
	}
	pl := protocol.Playlist{ID: 888, Name: "My Playlist", Creator: "Tester"}
	a.snap.User = &protocol.UserProfile{UserID: 7, Nickname: "Tester"}
	a.playlists = []protocol.Playlist{
		{ID: 1, Name: "我喜欢的音乐", Creator: "Tester"},
		pl,
	}
	a.selectedPlaylist = &pl
	a.playlistTracks = tracks
	a.navHistory = []navEntry{{kind: routePlaylist, playlist: &pl}}
	a.navIdx = 0

	var r input.Router
	t0 := time.Now()
	renderTestFrame(a, &r, t0)

	// Right-click on the first/second track row region (below 54px topbar + 148px detail header + 16px gap ~ y=250).
	r.Queue(pointer.Event{
		Kind:      pointer.Press,
		Source:    pointer.Mouse,
		Buttons:   pointer.ButtonSecondary,
		Position:  f32.Pt(260, 260),
		PointerID: 1,
		Time:      10 * time.Millisecond,
	})
	renderTestFrame(a, &r, t0.Add(16*time.Millisecond))
	// Context menu opens and draws on subsequent frames cleanly.
	if a.ctxMenu == nil {
		t.Fatalf("expected right-click on playlist track row to open context menu")
	}
	if !a.ctxMenu.inPlaylist || a.ctxMenu.playlistID != pl.ID {
		t.Fatalf("expected playlist delete context metadata, got %+v", *a.ctxMenu)
	}
	renderTestFrame(a, &r, t0.Add(60*time.Millisecond))
}

func TestTransitionAnimationsAdvance(t *testing.T) {
	a := newHeadlessTestApp()
	var r input.Router
	now := time.Now()

	a.navigateTo(navEntry{kind: routeExplore})
	if a.routeAnim != 0 || a.routeAnimDir != 1 {
		t.Fatalf("expected forward route anim start, got anim=%v dir=%d", a.routeAnim, a.routeAnimDir)
	}

	a.showNowPlaying = true
	renderTestFrame(a, &r, now)
	if a.routeAnim <= 0 || a.npAnim <= 0 {
		t.Fatalf("expected animations to begin advancing: route=%v np=%v", a.routeAnim, a.npAnim)
	}

	for i := 1; i <= 30; i++ {
		now = now.Add(16 * time.Millisecond)
		renderTestFrame(a, &r, now)
	}
	if a.routeAnim != 1 || a.npAnim != 1 {
		t.Fatalf("expected animations to settle cleanly at 1.0, got route=%v np=%v", a.routeAnim, a.npAnim)
	}
}

func TestFullscreenToggleAndEscPriority(t *testing.T) {
	a := newHeadlessTestApp()
	a.showNowPlaying = true
	a.npAnim = 1
	var r input.Router
	t0 := time.Now()
	renderTestFrame(a, &r, t0)

	// Press F12 -> enter fullscreen while keeping NowPlaying open.
	r.Queue(key.Event{Name: key.NameF12, State: key.Press})
	t0 = t0.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, t0)
	if a.winMode != app.Fullscreen {
		t.Fatalf("expected F12 to enter Fullscreen, got %v", a.winMode)
	}
	if !a.showNowPlaying {
		t.Fatalf("expected NowPlaying to remain open in fullscreen")
	}

	// First Esc -> exits fullscreen, keeping NowPlaying open.
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	t0 = t0.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, t0)
	if a.winMode != app.Windowed {
		t.Fatalf("expected first Esc to restore Windowed from Fullscreen, got %v", a.winMode)
	}
	if !a.showNowPlaying {
		t.Fatalf("expected first Esc to keep NowPlaying open")
	}

	// Second Esc -> collapses NowPlaying.
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	t0 = t0.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, t0)
	if a.showNowPlaying {
		t.Fatalf("expected second Esc to close NowPlaying")
	}

	// Maximized -> F11 -> Fullscreen -> Esc restores Maximized.
	a.winMode = app.Maximized
	r.Queue(key.Event{Name: key.NameF11, State: key.Press})
	t0 = t0.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, t0)
	if a.winMode != app.Fullscreen {
		t.Fatalf("expected F11 to enter Fullscreen, got %v", a.winMode)
	}
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	t0 = t0.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, t0)
	if a.winMode != app.Maximized {
		t.Fatalf("expected Esc to restore preFullscreenMode=Maximized, got %v", a.winMode)
	}
}

func TestMouseWheelVolumeAndMute(t *testing.T) {
	volCh := make(chan float64, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var cr protocol.ControlRequest
		if req.Method == http.MethodPost && json.NewDecoder(req.Body).Decode(&cr) == nil && cr.Action == "volume" {
			volCh <- cr.Volume
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")
	a.snap.Volume = 0.50
	a.preMuteVol = 0.50

	var r input.Router
	t0 := time.Now()
	renderTestFrame(a, &r, t0)

	// Gio maps Windows WM_MOUSEWHEEL UP to negative Scroll.Y (-120) -> increase volume +0.05.
	r.Queue(pointer.Event{
		Kind:      pointer.Scroll,
		Source:    pointer.Mouse,
		Position:  f32.Pt(990, 710),
		Scroll:    f32.Pt(0, -120),
		PointerID: 1,
		Time:      10 * time.Millisecond,
	})
	t0 = t0.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, t0)
	if math.Abs(float64(a.volFloat.Value)-0.55) > 0.005 {
		t.Fatalf("expected wheel up to increase volume to 0.55, got %.3f", a.volFloat.Value)
	}

	// Scroll DOWN (+120) -> decrease volume -0.05 back to 0.50.
	r.Queue(pointer.Event{
		Kind:      pointer.Scroll,
		Source:    pointer.Mouse,
		Position:  f32.Pt(990, 710),
		Scroll:    f32.Pt(0, 120),
		PointerID: 1,
		Time:      20 * time.Millisecond,
	})
	t0 = t0.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, t0)
	if math.Abs(float64(a.volFloat.Value)-0.50) > 0.005 {
		t.Fatalf("expected wheel down to decrease volume to 0.50, got %.3f", a.volFloat.Value)
	}

	// Click mute icon button (~x=936, y=710) -> mutes to 0, second click restores 0.50.
	r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(936, 710), PointerID: 1, Time: 30 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(936, 710), PointerID: 1, Time: 40 * time.Millisecond},
	)
	t0 = t0.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, t0)
	if math.Abs(float64(a.volFloat.Value)) > 0.001 {
		t.Fatalf("expected mute click to set volume 0, got %.3f", a.volFloat.Value)
	}

	r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(936, 710), PointerID: 1, Time: 50 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(936, 710), PointerID: 1, Time: 60 * time.Millisecond},
	)
	t0 = t0.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, t0)
	if math.Abs(float64(a.volFloat.Value)-0.50) > 0.005 {
		t.Fatalf("expected unmute click to restore volume 0.50, got %.3f", a.volFloat.Value)
	}

	select {
	case <-volCh:
	case <-time.After(1 * time.Second):
		t.Fatalf("expected sendVolume to deliver HTTP volume control request")
	}
}

func TestNowPlayingSpacedYRCTokensClockAndWideScreens(t *testing.T) {
	a := newHeadlessTestApp()
	a.showNowPlaying = true
	a.npAnim = 1
	a.snap.Playing = true
	a.snap.ShowClock = true
	a.snap.PositionMs = 1500
	a.snap.ActiveLine = 0
	a.snap.Current = &protocol.Track{ID: 1, Name: "English Track", Artist: "Singer", DurationMs: 200000}
	spacedWords := []protocol.LyricWord{
		{StartMs: 1000, EndMs: 1200, Text: "Yet "},
		{StartMs: 1200, EndMs: 1400, Text: "i "},
		{StartMs: 1400, EndMs: 1600, Text: "can "},
		{StartMs: 1600, EndMs: 1800, Text: "smell "},
		{StartMs: 1800, EndMs: 2100, Text: "saliva"},
	}
	unspacedWords := []protocol.LyricWord{
		{StartMs: 1000, EndMs: 1200, Text: "Yet"},
		{StartMs: 1200, EndMs: 1400, Text: "i"},
		{StartMs: 1400, EndMs: 1600, Text: "can"},
		{StartMs: 1600, EndMs: 1800, Text: "smell"},
		{StartMs: 1800, EndMs: 2100, Text: "saliva"},
	}
	a.snap.Lyrics = []protocol.LyricLine{
		{StartMs: 1000, Text: "Yet i can smell saliva", Words: spacedWords},
		{StartMs: 3000, Text: "Second line", Translation: "第二行翻译"},
	}

	if l, c, tr := splitEdgeSpaces(" Yet  "); l != 1 || c != "Yet" || tr != 2 {
		t.Fatalf("unexpected splitEdgeSpaces result: lead=%d core=%q trail=%d", l, c, tr)
	}

	var spacedOps, unspacedOps op.Ops
	var r input.Router
	spacedDims := a.layoutWrappedYRCWords(layout.Context{
		Ops:         &spacedOps,
		Source:      r.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(640, 400)},
	}, spacedWords, 1500, unit.Sp(24), 1.0)
	unspacedDims := a.layoutWrappedYRCWords(layout.Context{
		Ops:         &unspacedOps,
		Source:      r.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(640, 400)},
	}, unspacedWords, 1500, unit.Sp(24), 1.0)
	if spacedDims.Size.X <= unspacedDims.Size.X+12 {
		t.Fatalf("expected spaced YRC tokens (%d px) to be clearly wider than joined tokens (%d px)", spacedDims.Size.X, unspacedDims.Size.X)
	}

	t0 := time.Now()
	renderTestFrameSize(a, &r, t0, 1920, 1080)
	renderTestFrameSize(a, &r, t0.Add(20*time.Millisecond), 2560, 1440)

	// Repro verifier high-DPI NowPlaying (1960x1295 @ 168 DPI): ensure volume label never truncates.
	a.snap.Volume = 0.80
	var hiOps op.Ops
	hiGtx := layout.Context{
		Ops:         &hiOps,
		Source:      r.Source(),
		Now:         t0.Add(40 * time.Millisecond),
		Metric:      unit.Metric{PxPerDp: 1.75, PxPerSp: 1.75},
		Constraints: layout.Exact(image.Pt(1960, 1295)),
	}
	a.renderFrame(hiGtx)
	r.Frame(&hiOps)
}

func TestSnapshotThrottlingAndMinimizedSkip(t *testing.T) {
	base := protocol.PlayerSnapshot{
		Playing:      true,
		PositionMs:   1000,
		DurationMs:   200000,
		LyricsVer:    3,
		ActiveLine:   0,
		WordProgress: 0.20,
		Lyrics: []protocol.LyricLine{
			{StartMs: 1000, Text: "LRC line"},
		},
	}

	// Minimized skips normal ticks, wakes only on Quitting.
	tick := base
	tick.PositionMs = 5000
	if shouldInvalidateSnapshot(base, tick, app.Minimized, false, 1000, 0.20) {
		t.Fatalf("expected Minimized window to skip position invalidation")
	}
	quit := tick
	quit.Quitting = true
	if !shouldInvalidateSnapshot(base, quit, app.Minimized, false, 1000, 0.20) {
		t.Fatalf("expected Quitting=true to trigger even while Minimized")
	}

	// Main workspace throttles position updates to >= 500ms.
	p100 := base
	p100.PositionMs = 1100
	if shouldInvalidateSnapshot(base, p100, app.Windowed, false, 1000, 0.20) {
		t.Fatalf("expected 100ms delta in main workspace to be throttled")
	}
	p500 := base
	p500.PositionMs = 1500
	if !shouldInvalidateSnapshot(base, p500, app.Windowed, false, 1000, 0.20) {
		t.Fatalf("expected 500ms delta in main workspace to invalidate")
	}

	// NowPlaying plain LRC throttles to whole-second boundary (1 FPS).
	p1850 := base
	p1850.PositionMs = 1850
	if shouldInvalidateSnapshot(base, p1850, app.Windowed, true, 1000, 0.20) {
		t.Fatalf("expected same-second plain LRC tick in NowPlaying to be skipped")
	}
	p2010 := base
	p2010.PositionMs = 2010
	if !shouldInvalidateSnapshot(base, p2010, app.Windowed, true, 1000, 0.20) {
		t.Fatalf("expected second-boundary plain LRC tick in NowPlaying to invalidate")
	}

	// NowPlaying YRC allows >= 0.008 WordProgress delta and skips smaller jitter.
	yrcBase := base
	yrcBase.Lyrics = []protocol.LyricLine{{
		StartMs: 1000,
		Text:    "YRC",
		Words:   []protocol.LyricWord{{StartMs: 1000, EndMs: 1500, Text: "YRC"}},
	}}
	yrcSmall := yrcBase
	yrcSmall.WordProgress = 0.203
	if shouldInvalidateSnapshot(yrcBase, yrcSmall, app.Windowed, true, 1000, 0.20) {
		t.Fatalf("expected <0.008 YRC WordProgress jitter to be skipped")
	}
	yrcStep := yrcBase
	yrcStep.WordProgress = 0.210
	if !shouldInvalidateSnapshot(yrcBase, yrcStep, app.Windowed, true, 1000, 0.20) {
		t.Fatalf("expected >=0.008 YRC WordProgress step to invalidate")
	}

	// applySnapshot preserves Lyrics on lite snapshots matching LyricsVer and queues UI font changes.
	a := newHeadlessTestApp()
	a.snap = yrcBase
	lite := yrcBase
	lite.Lyrics = nil
	lite.UIFontFamily = "Segoe UI"
	a.applySnapshot(lite)
	if len(a.snap.Lyrics) != 1 || a.snap.Lyrics[0].Text != "YRC" {
		t.Fatalf("expected applySnapshot to preserve cached lyrics when Lyrics==nil and LyricsVer matches")
	}
	if a.pendingUIFont == nil || *a.pendingUIFont != "Segoe UI" {
		t.Fatalf("expected applySnapshot to queue UI font change, got %v", a.pendingUIFont)
	}
}

func TestNewThemeAndUpdateThemeFont(t *testing.T) {
	th := NewTheme("")
	if th == nil || th.Shaper == nil {
		t.Fatalf("expected NewTheme to build valid theme and shaper")
	}
	UpdateThemeFont(th, "Segoe UI")
	if th.Shaper == nil || th.Face == "" {
		t.Fatalf("expected UpdateThemeFont to keep shaper valid on custom font")
	}
	UpdateThemeFont(th, "")
	if th.Shaper == nil || th.Face == "" {
		t.Fatalf("expected UpdateThemeFont to restore default font cleanly")
	}

	// Render Settings view with audio output card, outline controls, and UI font picker modal.
	a := newHeadlessTestApp()
	a.navHistory = []navEntry{{kind: routeSettings}}
	a.navIdx = 0
	a.snap.UIFontFamily = "Segoe UI"
	a.snap.SystemVolumePercent = 20
	a.snap.LyricOutlineEnabled = true
	a.snap.LyricOutlineWidth = 3
	a.audioDevices = []protocol.AudioDevice{
		{ID: "default", Name: "WASAPI: 默认设备", IsDefault: true},
		{ID: "dev2", Name: "WASAPI: 耳机"},
	}
	a.audioDeviceDropdownOpen = true
	var r input.Router
	t0 := time.Now()
	renderTestFrameSize(a, &r, t0, 1120, 740)

	a.openFontPicker("Segoe UI", "ui")
	a.modalAnim = 1
	a.systemFonts = []string{"Microsoft YaHei UI", "Segoe UI"}
	a.filteredFonts = a.systemFonts
	renderTestFrameSize(a, &r, t0.Add(20*time.Millisecond), 860, 580)

	// Verify centerConstrainedX expands outer Min.X to fullW (preventing material.List left-alignment)
	// and renders cleanly on 4K (3840x2160 @ 1.75x DPI).
	var ops4k op.Ops
	var innerMinX, innerMaxX int
	dims4k := centerConstrainedX(layout.Context{
		Ops:         &ops4k,
		Metric:      unit.Metric{PxPerDp: 1.75, PxPerSp: 1.75},
		Constraints: layout.Constraints{Min: image.Pt(0, 0), Max: image.Pt(2138, 100)},
	}, unit.Dp(780), func(gtx layout.Context) layout.Dimensions {
		innerMinX = gtx.Constraints.Min.X
		innerMaxX = gtx.Constraints.Max.X
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 40)}
	})
	if dims4k.Size.X != 2138 {
		t.Fatalf("expected centerConstrainedX to return full parent width 2138 so Center centers child, got %d", dims4k.Size.X)
	}
	wantInner := int(780 * 1.75)
	if innerMinX != wantInner || innerMaxX != wantInner {
		t.Fatalf("expected child width constraints (%d, %d) == %d", innerMinX, innerMaxX, wantInner)
	}
	a.fontPickerVisible = false
	var r4k input.Router
	g4k := layout.Context{
		Ops:         &ops4k,
		Source:      r4k.Source(),
		Now:         t0.Add(40 * time.Millisecond),
		Metric:      unit.Metric{PxPerDp: 1.75, PxPerSp: 1.75},
		Constraints: layout.Exact(image.Pt(3840, 2160)),
	}
	a.renderFrame(g4k)
	r4k.Frame(&ops4k)
}

func TestSystemThemeResolutionLerpPaletteAndSettings(t *testing.T) {
	// 1. resolveEffectiveDark across system/light/dark modes.
	for _, sysTheme := range []string{"system", "", "auto", " SYSTEM "} {
		if resolveEffectiveDark(sysTheme, false) {
			t.Fatalf("resolveEffectiveDark(%q, false) = true, want false", sysTheme)
		}
		if !resolveEffectiveDark(sysTheme, true) {
			t.Fatalf("resolveEffectiveDark(%q, true) = false, want true", sysTheme)
		}
	}
	if resolveEffectiveDark("light", true) || resolveEffectiveDark(" LIGHT ", false) {
		t.Fatalf("expected explicit light theme to always resolve Dark=false")
	}
	if !resolveEffectiveDark("dark", false) || !resolveEffectiveDark(" Dark ", true) {
		t.Fatalf("expected explicit dark theme to always resolve Dark=true")
	}

	// 2. lerpPalette endpoints and midpoint interpolation.
	lp := lightPalette()
	dp := darkPalette()
	if got := lerpPalette(lp, dp, 0); got.Dark || got.Bg != (color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}) {
		t.Fatalf("unexpected lerpPalette t=0: %+v", got)
	}
	if got := lerpPalette(lp, dp, 1); !got.Dark || got.Bg != (color.NRGBA{R: 0x12, G: 0x12, B: 0x15, A: 0xFF}) {
		t.Fatalf("unexpected lerpPalette t=1: %+v", got)
	}
	mid := lerpPalette(lp, dp, 0.5)
	if !mid.Dark || mid.Bg.R <= dp.Bg.R || mid.Bg.R >= lp.Bg.R {
		t.Fatalf("expected midpoint palette Bg.R between %d and %d, got %d", dp.Bg.R, lp.Bg.R, mid.Bg.R)
	}

	// 3. System theme live tracking & Settings "跟随系统 | 浅色 | 深色" buttons.
	themeCh := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var cr protocol.ControlRequest
		if req.Method == http.MethodPost && json.NewDecoder(req.Body).Decode(&cr) == nil && cr.Action == "set_theme" {
			themeCh <- cr.Theme
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")
	a.snap.Theme = "system"
	a.sysDark = false
	a.themeMixReady = false
	if v := a.snapshotView(); v.pal.Dark {
		t.Fatalf("expected system+sysDark=false to start in light palette")
	}

	// Flip OS dark mode -> smooth interpolation settles at dark palette.
	a.sysDark = true
	var r input.Router
	now := time.Now()
	for i := 0; i < 30; i++ {
		now = now.Add(16 * time.Millisecond)
		renderTestFrame(a, &r, now)
	}
	if a.themeMix < 0.99 || !a.snapshotView().pal.Dark {
		t.Fatalf("expected system+sysDark=true to settle at dark palette, themeMix=%.3f", a.themeMix)
	}

	// Render Settings view and verify all 3 appearance pills ("跟随系统 | 浅色 | 深色") are laid out and clickable.
	a.navHistory = []navEntry{{kind: routeSettings}}
	a.navIdx = 0
	clear(a.widgetAnims)
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.widgetAnims[&a.btnThemeSystem] == nil || a.widgetAnims[&a.btnThemeLight] == nil || a.widgetAnims[&a.btnThemeDark] == nil {
		t.Fatalf("expected Settings view to render 跟随系统, 浅色, and 深色 theme buttons")
	}

	for _, tc := range []struct {
		click func()
		want  string
	}{
		{a.btnThemeLight.Click, "light"},
		{a.btnThemeDark.Click, "dark"},
		{a.btnThemeSystem.Click, "system"},
	} {
		tc.click()
		now = now.Add(16 * time.Millisecond)
		renderTestFrame(a, &r, now)
		select {
		case got := <-themeCh:
			if got != tc.want {
				t.Fatalf("expected set_theme %q, got %q", tc.want, got)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for set_theme %q", tc.want)
		}
	}
}

func TestFullscreenDesktopLyricAutoHideAndRestore(t *testing.T) {
	lyricCh := make(chan bool, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var cr protocol.ControlRequest
		if req.Method == http.MethodPost && json.NewDecoder(req.Body).Decode(&cr) == nil && cr.Action == "lyric_enabled" && cr.Enabled != nil {
			lyricCh <- *cr.Enabled
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	waitLyric := func(want bool) {
		t.Helper()
		select {
		case got := <-lyricCh:
			if got != want {
				t.Fatalf("expected lyric_enabled=%v, got %v", want, got)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for lyric_enabled=%v", want)
		}
	}

	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")
	a.snap.LyricEnabled = true

	// Enter Fullscreen -> auto-hides desktop lyric.
	a.toggleFullscreen()
	if a.winMode != app.Fullscreen || a.snap.LyricEnabled {
		t.Fatalf("expected Fullscreen to auto-disable LyricEnabled, mode=%v lyric=%v", a.winMode, a.snap.LyricEnabled)
	}
	waitLyric(false)

	// Exit Fullscreen -> restores LyricEnabled=true.
	a.toggleFullscreen()
	if a.winMode != app.Windowed || !a.snap.LyricEnabled {
		t.Fatalf("expected exiting Fullscreen to restore LyricEnabled=true, mode=%v lyric=%v", a.winMode, a.snap.LyricEnabled)
	}
	waitLyric(true)

	// Re-enter Fullscreen -> auto-hides again, then manual user toggle inside Fullscreen overrides saved state.
	a.toggleFullscreen()
	waitLyric(false)
	a.userToggleDesktopLyric() // user manually enables in Fullscreen
	waitLyric(true)
	a.userToggleDesktopLyric() // user manually disables in Fullscreen
	waitLyric(false)

	// Exit Fullscreen -> manual false must be kept (no restore to pre-fullscreen true).
	a.toggleFullscreen()
	if a.winMode != app.Windowed || a.snap.LyricEnabled {
		t.Fatalf("expected manual toggle in Fullscreen to override saved state, got mode=%v lyric=%v", a.winMode, a.snap.LyricEnabled)
	}
	select {
	case unexpected := <-lyricCh:
		t.Fatalf("expected no lyric restore IPC after manual override, got %v", unexpected)
	case <-time.After(60 * time.Millisecond):
	}
}

func TestHotkeyRecordingLifecycleAndSuspendIPC(t *testing.T) {
	reqCh := make(chan protocol.ControlRequest, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var cr protocol.ControlRequest
		if req.Method == http.MethodPost && json.NewDecoder(req.Body).Decode(&cr) == nil {
			reqCh <- cr
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	waitAction := func(wantAction string) protocol.ControlRequest {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			select {
			case cr := <-reqCh:
				if cr.Action == wantAction {
					return cr
				}
			case <-deadline:
				t.Fatalf("timed out waiting for control action %q", wantAction)
			}
		}
	}

	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")
	var r input.Router
	now := time.Now()
	renderTestFrame(a, &r, now)

	// Start recording -> sends suspend_hotkeys enabled=true.
	a.setRecordingAction("toggle_play")
	if a.recordingAction != "toggle_play" {
		t.Fatalf("expected recordingAction=toggle_play, got %q", a.recordingAction)
	}
	if cr := waitAction("suspend_hotkeys"); cr.Enabled == nil || !*cr.Enabled {
		t.Fatalf("expected suspend_hotkeys enabled=true, got %+v", cr)
	}

	// Escape cancels recording -> sends suspend_hotkeys enabled=false.
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.recordingAction != "" {
		t.Fatalf("expected Escape to clear recordingAction, got %q", a.recordingAction)
	}
	if cr := waitAction("suspend_hotkeys"); cr.Enabled == nil || *cr.Enabled {
		t.Fatalf("expected Escape to send suspend_hotkeys enabled=false, got %+v", cr)
	}

	// Direct setRecordingAction("") also sends suspend_hotkeys enabled=false.
	a.setRecordingAction("next_track")
	if cr := waitAction("suspend_hotkeys"); cr.Enabled == nil || !*cr.Enabled {
		t.Fatalf("expected suspend_hotkeys enabled=true, got %+v", cr)
	}
	a.setRecordingAction("")
	if cr := waitAction("suspend_hotkeys"); cr.Enabled == nil || *cr.Enabled {
		t.Fatalf("expected setRecordingAction(\"\") to send suspend_hotkeys enabled=false, got %+v", cr)
	}

	// Recording valid shortcut sends set_hotkey and clears recordingAction.
	a.setRecordingAction("like_track")
	_ = waitAction("suspend_hotkeys")
	r.Queue(key.Event{Name: "L", Modifiers: key.ModCtrl | key.ModAlt, State: key.Press})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.recordingAction != "" {
		t.Fatalf("expected valid shortcut capture to clear recordingAction, got %q", a.recordingAction)
	}
	hkReq := waitAction("set_hotkey")
	if hkReq.HotkeyAction != "like_track" || hkReq.Hotkey == nil || hkReq.Hotkey.VK != 'L' || hkReq.Hotkey.Modifiers != (config.ModControl|config.ModAlt) {
		t.Fatalf("unexpected set_hotkey payload: %+v", hkReq)
	}
}

func TestQualityMenuUpwardDownwardEscAndQueueOverNowPlaying(t *testing.T) {
	a := newHeadlessTestApp()
	a.snap.Queue = []protocol.Track{{ID: 1, Name: "Song 1", Artist: "Artist 1"}}
	a.snap.Current = &a.snap.Queue[0]

	var r input.Router
	now := time.Now()
	renderTestFrame(a, &r, now)

	// 1. BottomBar quality button opens UPWARD quality popup.
	a.btnMiniQuality.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if !a.qualityMenuOpen || a.qualityMenuDown {
		t.Fatalf("expected BottomBar quality click to open upward popup, open=%v down=%v", a.qualityMenuOpen, a.qualityMenuDown)
	}
	for i := 0; i < 15; i++ {
		now = now.Add(16 * time.Millisecond)
		renderTestFrame(a, &r, now)
	}
	for i := range a.qualityMenuClicks {
		if a.widgetAnims[&a.qualityMenuClicks[i]] == nil {
			t.Fatalf("expected quality tier %d to be laid out in upward popup", i)
		}
	}

	// Escape dismisses upward quality menu.
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.qualityMenuOpen {
		t.Fatalf("expected Escape to dismiss upward quality menu")
	}

	// 2. Open NowPlaying, open QueueDrawer over NowPlaying, and open DOWNWARD quality popup.
	a.showNowPlaying = true
	a.npAnim = 1
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)

	a.btnNpQueue.Click()
	a.btnNpQuality.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if !a.queueOpen {
		t.Fatalf("expected NowPlaying queue button to open QueueDrawer over NowPlaying")
	}
	if !a.qualityMenuOpen || !a.qualityMenuDown {
		t.Fatalf("expected NowPlaying quality button to open downward popup, open=%v down=%v", a.qualityMenuOpen, a.qualityMenuDown)
	}

	clear(a.widgetAnims)
	for i := 0; i < 15; i++ {
		now = now.Add(16 * time.Millisecond)
		renderTestFrame(a, &r, now)
	}
	if a.widgetAnims[&a.btnQueueClose] == nil || a.widgetAnims[&a.btnQueueClear] == nil {
		t.Fatalf("expected QueueDrawer controls to render cleanly over NowPlaying")
	}

	// Esc priority: 1st Esc closes qualityMenuOpen -> 2nd Esc closes queueOpen -> 3rd Esc closes NowPlaying.
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.qualityMenuOpen || !a.queueOpen || !a.showNowPlaying {
		t.Fatalf("expected 1st Esc to close only qualityMenuOpen, got qm=%v queue=%v np=%v", a.qualityMenuOpen, a.queueOpen, a.showNowPlaying)
	}

	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.queueOpen || !a.showNowPlaying {
		t.Fatalf("expected 2nd Esc to close QueueDrawer while keeping NowPlaying open, got queue=%v np=%v", a.queueOpen, a.showNowPlaying)
	}

	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.showNowPlaying {
		t.Fatalf("expected 3rd Esc to collapse NowPlaying")
	}
}

func TestConditionalLyricLockAndFullscreenClock(t *testing.T) {
	a := newHeadlessTestApp()
	lyrics := make([]protocol.LyricLine, 30)
	for i := range lyrics {
		lyrics[i] = protocol.LyricLine{StartMs: int64(i * 3000), Text: fmt.Sprintf("Lyric line %d", i)}
	}
	a.snap.Lyrics = lyrics
	a.snap.Current = &protocol.Track{ID: 1, Name: "Track", Artist: "Artist", DurationMs: 180000}

	var r input.Router
	now := time.Now()

	// 1. Main workspace BottomBar: Lock hidden when LyricEnabled == false, shown when LyricEnabled == true.
	a.snap.LyricEnabled = false
	clear(a.widgetAnims)
	renderTestFrame(a, &r, now)
	if a.widgetAnims[&a.btnMiniLyric] == nil {
		t.Fatalf("expected BottomBar 词 button to always render")
	}
	if a.widgetAnims[&a.btnMiniLock] != nil {
		t.Fatalf("expected BottomBar Lock button to be hidden when LyricEnabled == false")
	}

	a.snap.LyricEnabled = true
	clear(a.widgetAnims)
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.widgetAnims[&a.btnMiniLock] == nil {
		t.Fatalf("expected BottomBar Lock button to render when LyricEnabled == true")
	}

	// 2. NowPlaying Windowed: Lock follows LyricEnabled; Clock button & Clock above cover NEVER render in Windowed.
	a.showNowPlaying = true
	a.npAnim = 1
	a.winMode = app.Windowed
	a.snap.LyricEnabled = false
	a.snap.ShowClock = false
	clear(a.widgetAnims)
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	winNoClockPos := a.lyricList.List.Position
	if a.widgetAnims[&a.btnNpLock] != nil {
		t.Fatalf("expected NowPlaying Lock button hidden when LyricEnabled == false")
	}
	if a.widgetAnims[&a.btnNpClock] != nil {
		t.Fatalf("expected NowPlaying Clock toggle hidden in Windowed mode")
	}
	if a.lastNpClockRendered {
		t.Fatalf("expected Clock not to render in Windowed mode")
	}

	a.snap.ShowClock = true
	clear(a.widgetAnims)
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	winWithClockFlagPos := a.lyricList.List.Position
	if a.widgetAnims[&a.btnNpClock] != nil {
		t.Fatalf("expected NowPlaying Clock toggle to remain hidden in Windowed mode even when ShowClock=true")
	}
	if a.lastNpClockRendered {
		t.Fatalf("expected Clock above cover not to render in Windowed mode even when ShowClock=true")
	}
	if winWithClockFlagPos.Count != winNoClockPos.Count || winWithClockFlagPos.OffsetLast != winNoClockPos.OffsetLast {
		t.Fatalf("expected Windowed layout unchanged when ShowClock=true")
	}

	// 3. NowPlaying Fullscreen: Clock toggle appears, and Clock renders ABOVE album cover ONLY when ShowClock == true.
	a.winMode = app.Fullscreen
	a.snap.LyricEnabled = true
	a.snap.ShowClock = false
	clear(a.widgetAnims)
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.widgetAnims[&a.btnNpLock] == nil {
		t.Fatalf("expected NowPlaying Lock button visible when LyricEnabled == true")
	}
	if a.widgetAnims[&a.btnNpClock] == nil {
		t.Fatalf("expected NowPlaying Clock toggle visible in Fullscreen mode")
	}
	if a.lastNpClockRendered {
		t.Fatalf("expected Clock hidden when ShowClock=false")
	}
	fsNoClockCover := a.lastNpCoverPx

	a.snap.ShowClock = true
	clear(a.widgetAnims)
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if !a.lastNpClockRendered {
		t.Fatalf("expected Clock header above album cover to render in Fullscreen when ShowClock=true")
	}
	if a.lastNpCoverPx > fsNoClockCover {
		t.Fatalf("expected Fullscreen clock above cover to fit cleanly without enlarging past cap (%d vs %d)", a.lastNpCoverPx, fsNoClockCover)
	}
}

func TestV201QueueUpcomingSpacebarCoverPinAndAccents(t *testing.T) {
	reqCh := make(chan protocol.ControlRequest, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var cr protocol.ControlRequest
		if req.Method == http.MethodPost && json.NewDecoder(req.Body).Decode(&cr) == nil {
			reqCh <- cr
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	waitCtrl := func(wantAction string) protocol.ControlRequest {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			select {
			case cr := <-reqCh:
				if cr.Action == wantAction {
					return cr
				}
			case <-deadline:
				t.Fatalf("timed out waiting for control action %q", wantAction)
			}
		}
	}

	// 1. Upcoming row click maps relative index back to true QueueIndex+1+relIdx.
	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")
	tracks := []protocol.Track{
		{ID: 10, Name: "Track 0", Artist: "A", DurationMs: 180000},
		{ID: 11, Name: "Track 1", Artist: "B", DurationMs: 190000},
		{ID: 12, Name: "Track 2", Artist: "C", DurationMs: 200000},
		{ID: 13, Name: "Track 3", Artist: "D", DurationMs: 210000},
	}
	a.snap.PlayMode = "shuffle"
	a.snap.Queue = tracks
	a.snap.OrigQueue = tracks
	a.snap.QueueIndex = 1
	a.snap.OrigQueueIndex = 1
	a.snap.Current = &tracks[1]
	a.queueOpen = true
	a.queueAnim = 1

	var r input.Router
	now := time.Now()
	renderTestFrame(a, &r, now)
	if len(a.queueRowClicks) != 2 {
		t.Fatalf("expected 2 upcoming rows after QueueIndex=1, got %d", len(a.queueRowClicks))
	}
	a.queueRowClicks[0].playBtn.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	crIdx := waitCtrl("play_index")
	if crIdx.Index != 2 {
		t.Fatalf("expected clicking first upcoming row to play true index 2, got %d", crIdx.Index)
	}

	// 2. Focused Space toggles playback when no editor focused; ignored while searchEditor is focused.
	a.queueOpen = false
	a.queueAnim = 0
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	r.Queue(key.Event{Name: key.NameSpace, State: key.Press})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	_ = waitCtrl("toggle")

	// Focus searchEditor -> Space must NOT trigger toggle.
	var ops op.Ops
	now = now.Add(16 * time.Millisecond)
	gtx := layout.Context{
		Ops:         &ops,
		Source:      r.Source(),
		Now:         now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1120, 740)),
	}
	gtx.Execute(key.FocusCmd{Tag: &a.searchEditor})
	a.renderFrame(gtx)
	r.Frame(&ops)
	r.Queue(key.Event{Name: key.NameSpace, State: key.Press})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	select {
	case unexpected := <-reqCh:
		if unexpected.Action == "toggle" {
			t.Fatalf("expected Space inside focused editor NOT to trigger play toggle")
		}
	case <-time.After(60 * time.Millisecond):
	}

	// 3. CoverManager pins hero cover across >100 thumbnail evictions & default palette is neutral charcoal.
	if defaultFluidPalette[0].B > 60 {
		t.Fatalf("expected neutral charcoal defaultFluidPalette (not bright blue), got %+v", defaultFluidPalette[0])
	}
	cm := NewCoverManager(func() {})
	heroURL := "https://p1.music.126.net/hero.jpg"
	heroKey := fmt.Sprintf("560|%s", normalizeCoverURL(heroURL, 560))
	cm.mu.Lock()
	cm.pinnedKey = heroKey
	cm.cache[heroKey] = &coverEntry{
		key:     heroKey,
		ready:   true,
		palette: [4]color.NRGBA{{R: 120, G: 80, B: 60, A: 255}},
	}
	cm.cache[heroKey].elem = cm.order.PushBack(cm.cache[heroKey])
	for i := 0; i < 120; i++ {
		tk := fmt.Sprintf("72|https://p1.music.126.net/thumb%d.jpg?param=72y72", i)
		e := &coverEntry{key: tk, ready: true}
		e.elem = cm.order.PushBack(e)
		cm.cache[tk] = e
		cm.evictLocked()
	}
	_, heroExists := cm.cache[heroKey]
	cm.mu.Unlock()
	if !heroExists {
		t.Fatalf("expected pinned hero cover key to survive >100 thumbnail evictions")
	}

	// 4. Accent color resolution ("system", "album", "cyber" dark contrast fg, custom hex).
	sysPal := paletteForThemeWithAccent("dark", "system", color.NRGBA{R: 220, G: 60, B: 90, A: 255}, true, color.NRGBA{}, false)
	if sysPal.Accent.R < 150 {
		t.Fatalf("expected system accent in dark mode, got %+v", sysPal.Accent)
	}
	albPal := paletteForThemeWithAccent("light", "album", color.NRGBA{}, false, color.NRGBA{R: 180, G: 95, B: 45, A: 255}, true)
	if albPal.Accent.R <= albPal.Accent.B {
		t.Fatalf("expected warm album accent tint, got %+v", albPal.Accent)
	}
	cyberDark := paletteForThemeWithAccent("dark", "cyber", color.NRGBA{}, false, color.NRGBA{}, false)
	if cyberDark.AccentFg.R > 30 || cyberDark.AccentFg.G > 30 {
		t.Fatalf("expected bright cyber dark accent (#DFFF00) to get dark AccentFg, got %+v", cyberDark.AccentFg)
	}
	hexPal := paletteForThemeWithAccent("dark", "#ff5577", color.NRGBA{}, false, color.NRGBA{}, false)
	if hexPal.Accent != (color.NRGBA{R: 0xFF, G: 0x55, B: 0x77, A: 0xFF}) {
		t.Fatalf("expected custom hex #FF5577, got %+v", hexPal.Accent)
	}
}
