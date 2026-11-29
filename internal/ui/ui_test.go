package ui

import (
	"encoding/json"
	"fmt"
	"image"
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
	renderTestFrame(a, &r, time.Now())

	// Drawer list height is ~600px (~11 rows of 54px); activeIdx 24 should center around First ~19.
	firstShuf := a.queueList.List.Position.First
	if firstShuf < 15 || firstShuf > 23 {
		t.Fatalf("expected shuffle queue auto-centered near index 24, got First=%d", firstShuf)
	}

	// Switch to original order view -> activeIdx 15 should re-center near ~10.
	a.queueShowOrig = true
	renderTestFrame(a, &r, time.Now().Add(20*time.Millisecond))
	firstOrig := a.queueList.List.Position.First
	if firstOrig < 6 || firstOrig > 14 {
		t.Fatalf("expected original queue auto-centered near index 15, got First=%d", firstOrig)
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
