package ui

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"golang.org/x/image/math/fixed"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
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

	// Upcoming-only list wraps already-played tracks to the tail in shuffle/loop modes (39 upcoming rows out of 40).
	if len(a.queueRowClicks) != 39 {
		t.Fatalf("expected 39 wrapped upcoming shuffle rows after index 24, got %d", len(a.queueRowClicks))
	}
	if a.queueList.List.Position.First != 0 {
		t.Fatalf("expected upcoming queue to reset to top First=0, got %d", a.queueList.List.Position.First)
	}

	// Single borderless toggle switches to original order view -> next frame renders 39 wrapped upcoming original rows.
	a.btnQueueOrderMode.Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if !a.queueShowOrig {
		t.Fatalf("expected btnQueueOrderMode click to enable queueShowOrig")
	}
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if len(a.queueRowClicks) != 39 {
		t.Fatalf("expected 39 wrapped upcoming original rows after index 15, got %d", len(a.queueRowClicks))
	}

	// Sequential "list" mode must NOT wrap played tracks, showing strictly the 15 remaining rows after QueueIndex=24.
	a.snap.PlayMode = "list"
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if len(a.queueRowClicks) != 15 {
		t.Fatalf("expected 15 unwrapped upcoming rows in list mode after index 24, got %d", len(a.queueRowClicks))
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

	// Right-click on the first/second track row region (below 54px topbar + 148px detail header + search toolbar ~ y=285).
	r.Queue(pointer.Event{
		Kind:      pointer.Press,
		Source:    pointer.Mouse,
		Buttons:   pointer.ButtonSecondary,
		Position:  f32.Pt(260, 285),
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
	tracks := []protocol.Track{
		{ID: 10, Name: "Track 0", Artist: "A", DurationMs: 180000},
		{ID: 11, Name: "Track 1", Artist: "B", DurationMs: 190000},
		{ID: 12, Name: "Track 2", Artist: "C", DurationMs: 200000},
		{ID: 13, Name: "Track 3", Artist: "D", DurationMs: 210000},
	}
	reqCh := make(chan protocol.ControlRequest, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if req.Method == http.MethodGet && req.URL.Path == "/api/state" {
			_ = json.NewEncoder(w).Encode(protocol.PlayerSnapshot{
				PlayMode:       "shuffle",
				Queue:          tracks,
				OrigQueue:      tracks,
				QueueIndex:     1,
				OrigQueueIndex: 1,
				Current:        &tracks[1],
			})
			return
		}
		var cr protocol.ControlRequest
		if req.Method == http.MethodPost && json.NewDecoder(req.Body).Decode(&cr) == nil {
			reqCh <- cr
		}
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

	// 1. Upcoming row wrapping in shuffle vs non-wrapping in list, and clicking maps to true index.
	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")
	a.mu.Lock()
	a.snap.PlayMode = "list"
	a.snap.Queue = tracks
	a.snap.OrigQueue = tracks
	a.snap.QueueIndex = 1
	a.snap.OrigQueueIndex = 1
	a.snap.Current = &tracks[1]
	a.mu.Unlock()
	a.queueOpen = true
	a.queueAnim = 1

	var r input.Router
	now := time.Now()
	renderTestFrame(a, &r, now)
	if len(a.queueRowClicks) != 2 {
		t.Fatalf("expected 2 non-wrapped rows in list mode at QueueIndex=1, got %d", len(a.queueRowClicks))
	}
	a.mu.Lock()
	a.snap.QueueIndex = 3
	a.snap.Current = &tracks[3]
	a.mu.Unlock()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if len(a.queueRowClicks) != 0 {
		t.Fatalf("expected 0 upcoming rows at QueueIndex=3 in list mode, got %d", len(a.queueRowClicks))
	}

	// Switch to shuffle at QueueIndex=1 -> wraps played track 0 after [2, 3], yielding 3 rows [12, 13, 10].
	a.mu.Lock()
	a.snap.PlayMode = "shuffle"
	a.snap.QueueIndex = 1
	a.snap.Current = &tracks[1]
	a.mu.Unlock()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if len(a.queueRowClicks) != 3 {
		t.Fatalf("expected 3 wrapped upcoming rows after QueueIndex=1, got %d", len(a.queueRowClicks))
	}
	a.queueRowClicks[0].playBtn.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	crIdx := waitCtrl("play_index")
	if crIdx.Index != 2 {
		t.Fatalf("expected clicking first upcoming row to play true index 2, got %d", crIdx.Index)
	}

	// Clicking the wrapped tail row (relIdx=2 -> Track 0 at true index 0) must send Index=0.
	a.queueRowClicks[2].playBtn.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	crWrapped := waitCtrl("play_index")
	if crWrapped.Index != 0 {
		t.Fatalf("expected clicking wrapped tail row to play true index 0, got %d", crWrapped.Index)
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

func probeButtonBox(a *App, r *input.Router, now *time.Time, w, h int, clk *widget.Clickable) image.Rectangle {
	// Scan horizontal span at y=27 and vertical span at center X using pointer.Move hit-testing.
	var minX, maxX int
	foundX := false
	for x := w - 180; x < w; x++ {
		*now = now.Add(time.Millisecond)
		r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(x)+0.5, 27.5), PointerID: 1})
		renderTestFrameSize(a, r, *now, w, h)
		if clk.Hovered() {
			if !foundX {
				minX = x
				foundX = true
			}
			maxX = x + 1
		}
	}
	if !foundX {
		return image.Rectangle{}
	}
	cx := float32((minX + maxX) / 2)
	var minY, maxY int
	foundY := false
	for y := 0; y < 56; y++ {
		*now = now.Add(time.Millisecond)
		r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(cx, float32(y)+0.5), PointerID: 1})
		renderTestFrameSize(a, r, *now, w, h)
		if clk.Hovered() {
			if !foundY {
				minY = y
				foundY = true
			}
			maxY = y + 1
		}
	}
	return image.Rect(minX, minY, maxX, maxY)
}

func TestWindowControlsLockedAcrossRoutesAndNowPlaying(t *testing.T) {
	if !platformShowDesktopWindowControls() {
		t.Skip("custom desktop window controls are disabled on this platform")
	}
	a := newHeadlessTestApp()
	a.snap.User = &protocol.UserProfile{UserID: 7, Nickname: "Tester"}
	pl := protocol.Playlist{ID: 12, Name: "PL", Creator: "Tester"}
	a.selectedPlaylist = &pl
	a.playlistTracks = []protocol.Track{{ID: 1, Name: "Song", Artist: "Artist", DurationMs: 120000}}

	for _, sz := range [][2]int{{1120, 740}, {1600, 900}} {
		w, h := sz[0], sz[1]
		var r input.Router
		now := time.Now()

		collect := func(setup func()) [4]image.Rectangle {
			setup()
			now = now.Add(20 * time.Millisecond)
			renderTestFrameSize(a, &r, now, w, h)
			var clks [4]*widget.Clickable
			if a.showNowPlaying {
				clks = [4]*widget.Clickable{&a.btnNpFullscreen, &a.btnNpWinMin, &a.btnNpWinMax, &a.btnNpWinClose}
			} else {
				clks = [4]*widget.Clickable{&a.btnTopFullscreen, &a.btnWinMin, &a.btnWinMax, &a.btnWinClose}
			}
			var boxes [4]image.Rectangle
			for i, clk := range clks {
				boxes[i] = probeButtonBox(a, &r, &now, w, h, clk)
				if boxes[i].Empty() {
					t.Fatalf("width=%d: control button %d had empty bounding box", w, i)
				}
			}
			return boxes
		}

		homeBoxes := collect(func() {
			a.showNowPlaying = false
			a.npAnim = 0
			a.navHistory = []navEntry{{kind: routeHome}}
			a.navIdx = 0
		})
		settingsBoxes := collect(func() {
			a.navHistory = []navEntry{{kind: routeSettings}}
			a.navIdx = 0
		})
		playlistBoxes := collect(func() {
			a.navHistory = []navEntry{{kind: routePlaylist, playlist: &pl}}
			a.navIdx = 0
		})
		npBoxes := collect(func() {
			a.showNowPlaying = true
			a.npAnim = 1
		})

		if settingsBoxes != homeBoxes {
			t.Fatalf("width=%d: routeSettings window controls %v != routeHome %v", w, settingsBoxes, homeBoxes)
		}
		if playlistBoxes != homeBoxes {
			t.Fatalf("width=%d: routePlaylist window controls %v != routeHome %v", w, playlistBoxes, homeBoxes)
		}
		if npBoxes != homeBoxes {
			t.Fatalf("width=%d: NowPlaying window controls %v != routeHome %v", w, npBoxes, homeBoxes)
		}
	}
}

func TestVolumePopoverPercentCentered(t *testing.T) {
	if _, ok := ensureBarlowFaces(); !ok {
		t.Fatal("expected embedded Barlow faces to load cleanly")
	}
	a := newHeadlessTestApp()
	a.showNowPlaying = true
	a.npAnim = 1
	a.npVolHovered = true
	a.npVolPopoverAnim = 1

	var r input.Router
	now := time.Now()
	assertCenteredMetrics := func(label string, pxPerDp float32) {
		t.Helper()
		if a.lastVolPopWidth <= 0 || a.lastVolPopHeight <= 0 {
			t.Fatalf("%s: expected non-zero volume capsule size, got %dx%d", label, a.lastVolPopWidth, a.lastVolPopHeight)
		}
		if a.lastVolPopLabelBoxW <= 0 || a.lastVolPopLabelW > a.lastVolPopLabelBoxW {
			t.Fatalf("%s: label width %d exceeds allocated right label box %d (would clip/truncate)", label, a.lastVolPopLabelW, a.lastVolPopLabelBoxW)
		}
		if a.lastVolPopLabelH <= 0 || a.lastVolPopLabelH > a.lastVolPopHeight*2/3 {
			t.Fatalf("%s: expected natural label height <= 2/3 capsule (%d), got %d (Min.Y stretched?)", label, a.lastVolPopHeight*2/3, a.lastVolPopLabelH)
		}
		popMidY := float32(a.lastVolPopHeight) * 0.5
		if math.Abs(float64(a.lastVolPopLabelCenterY-popMidY)) > float64(1.0*pxPerDp) {
			t.Fatalf("%s: expected vertical label center ~%.2f within %.1fpx of capsule midline, got %.2f (popH=%d, lblH=%d)",
				label, popMidY, pxPerDp, a.lastVolPopLabelCenterY, a.lastVolPopHeight, a.lastVolPopLabelH)
		}
		if a.lastVolPopLabelCenterX <= float32(a.lastVolPopWidth)*0.65 || a.lastVolPopLabelCenterX >= float32(a.lastVolPopWidth) {
			t.Fatalf("%s: expected right-aligned label center X within capsule right side, got %.2f (popW=%d)", label, a.lastVolPopLabelCenterX, a.lastVolPopWidth)
		}
	}

	for _, vol := range []float64{0.38, 0.40, 0.0, 1.0} {
		a.snap.Volume = vol
		a.volFloat.Value = float32(vol)
		now = now.Add(16 * time.Millisecond)
		renderTestFrame(a, &r, now)

		if a.lastVolPopWidth != 172 || a.lastVolPopHeight != 38 {
			t.Fatalf("expected horizontal volume capsule 172x38, got %dx%d", a.lastVolPopWidth, a.lastVolPopHeight)
		}
		if !a.lastVolPopDown || a.lastVolPopY <= 0 {
			t.Fatalf("expected normal 1120x740 window (bottomSpace=%d) to open downward (down=%v popY=%d)", a.npBottomSpacePx, a.lastVolPopDown, a.lastVolPopY)
		}
		assertCenteredMetrics(fmt.Sprintf("desktop 1x vol=%.2f", vol), 1)
	}

	// Pad viewport (1024x768) at 1x and 2x HiDPI must also center percentage text vertically.
	a.snap.Volume = 0.38
	a.volFloat.Value = 0.38
	now = now.Add(16 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 1024, 768)
	assertCenteredMetrics("pad 1024x768 1x", 1)

	var ops2x op.Ops
	now = now.Add(16 * time.Millisecond)
	gtx2x := layout.Context{
		Ops:         &ops2x,
		Source:      r.Source(),
		Now:         now,
		Metric:      unit.Metric{PxPerDp: 2, PxPerSp: 2},
		Constraints: layout.Exact(image.Pt(2048, 1536)),
	}
	a.handleGlobalKeys(gtx2x)
	a.renderFrame(gtx2x)
	r.Frame(&ops2x)
	assertCenteredMetrics("pad 1024x768dp 2x", 2)

	// Short window (860x580 -> bottom space < 46dp): capsule must flip upward.
	now = now.Add(16 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 860, 580)
	if a.npBottomSpacePx >= 46 {
		t.Fatalf("expected 860x580 NowPlaying bottom space < 46px, got %d", a.npBottomSpacePx)
	}
	if a.lastVolPopDown || a.lastVolPopY >= 0 {
		t.Fatalf("expected short window (<46dp below) to flip volume capsule upward, got down=%v popY=%d", a.lastVolPopDown, a.lastVolPopY)
	}
}

func TestLargeFontFourDigitTrackIndexAndAlbumColumnHidden(t *testing.T) {
	a := newHeadlessTestApp()
	a.snap.UIFontSize = 18
	tracks := make([]protocol.Track, 1500)
	for i := range tracks {
		tracks[i] = protocol.Track{
			ID:         int64(i + 1),
			Name:       fmt.Sprintf("Track %d", i+1),
			Artist:     "Artist",
			Album:      "Album Name",
			DurationMs: 215000,
		}
	}
	al := protocol.Album{ID: 55, Name: "Album Name", Artist: "Artist"}
	a.selectedAlbum = &al
	a.albumTracks = tracks
	a.navHistory = []navEntry{{kind: routeAlbum, album: &al}}
	a.navIdx = 0

	var r input.Router
	now := time.Now()

	// Measure single-digit index row height at First=0.
	a.detailList.List.Position = layout.Position{First: 0, Offset: 0}
	renderTestFrame(a, &r, now)
	if a.detailRowState[0].albumBtn.Hovered() {
		t.Fatalf("unexpected albumBtn hover")
	}
	// Verify album column is NOT rendered in routeAlbum (even when hovering the album column X~860).
	now = now.Add(16 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(860, 290), PointerID: 1})
	renderTestFrame(a, &r, now)
	for i := 0; i < 4 && i < len(a.detailRowState); i++ {
		if a.detailRowState[i].albumBtn.Hovered() {
			t.Fatalf("expected Album column to be hidden in routeAlbum")
		}
	}

	// Render around 4-digit index 1000..1500 and verify MaxLines=1 keeps index height compact (equal to single-line row height).
	var rowOps1, rowOps1000 op.Ops
	renderRowHeight := func(ops *op.Ops, idx int) int {
		gtx := layout.Context{
			Ops:         ops,
			Source:      r.Source(),
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1120, 400)),
		}
		var l widget.List
		l.List.Axis = layout.Vertical
		var rows []trackRowWidgets
		subset := tracks[idx : idx+1]
		orig := []int{idx}
		v := a.snapshotView()
		a.layoutTrackTableWithContext(gtx, v, subset, tracks, orig, &l, &rows, false, 0)
		// Row height is reflected by the list's OffsetLast on a 1-item viewport height.
		return l.List.Position.OffsetLast
	}
	off1 := renderRowHeight(&rowOps1, 0)
	off1000 := renderRowHeight(&rowOps1000, 1000)
	if off1 != off1000 {
		t.Fatalf("expected 4-digit index 1001 with UIFontSize=18 to stay single-line (OffsetLast %d == %d)", off1000, off1)
	}
}

func TestPlaylistPinyinSearchIncrementalAndFullQueuePlay(t *testing.T) {
	reqCh := make(chan protocol.ControlRequest, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var cr protocol.ControlRequest
		if req.Method == http.MethodPost && json.NewDecoder(req.Body).Decode(&cr) == nil {
			reqCh <- cr
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	tracks := []protocol.Track{
		{ID: 101, Name: "安静", Artist: "蔡健雅", Album: "记念", DurationMs: 269000},
		{ID: 102, Name: "基诺山", Alias: "黑色香水", Artist: "曹方", Album: "浅彩虹", DurationMs: 245000},
		{ID: 103, Name: "Concession", Artist: "Tizzy Bac", Album: "Tizzy Album", DurationMs: 366000},
		{ID: 104, Name: "Multiply", Artist: "Tizzy Bac", Album: "Tizzy Album", DurationMs: 352000},
		{ID: 105, Name: "倒带", Artist: "蔡依林", Album: "笔记", DurationMs: 223000},
	}
	indices := buildPlaylistTrackIndices(tracks)

	for _, q := range []string{"h", "hs", "hsxs", "cf", "jns", "hsxs cf jns"} {
		got, orig := filterPlaylistTracks(tracks, indices, q)
		if len(got) != 1 || got[0].ID != 102 || len(orig) != 1 || orig[0] != 1 {
			t.Fatalf("query %q: got (%+v, %v), want track 102 at origIdx 1", q, got, orig)
		}
	}

	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")
	pl := protocol.Playlist{ID: 77, Name: "Test PL", Creator: "Tester"}
	a.selectedPlaylist = &pl
	a.playlistTracks = tracks
	a.playlistTrackIdx = indices
	a.navHistory = []navEntry{{kind: routePlaylist, playlist: &pl}}
	a.navIdx = 0

	var r input.Router
	now := time.Now()
	a.playlistSearchEditor.SetText("tizzybac")
	renderTestFrame(a, &r, now)
	if len(a.detailRowState) != 2 {
		t.Fatalf("expected 2 filtered rows for tizzybac, got %d", len(a.detailRowState))
	}

	// 1. Clicking song title on filtered row 1 -> plays ONLY the 2 filtered search tracks at Index=1!
	a.detailRowState[1].playBtn.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	select {
	case cr := <-reqCh:
		if cr.Action != "play_queue" || len(cr.Queue) != 2 || cr.Index != 1 || cr.Queue[0].ID != 103 || cr.Queue[1].ID != 104 {
			t.Fatalf("expected filtered 2-track queue [103,104] Index=1, got len=%d idx=%d queue=%+v", len(cr.Queue), cr.Index, cr.Queue)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for filtered playBtn play_queue request")
	}

	// 2. Single-clicking row background does NOT play, whereas double-clicking rowBtn plays the filtered list at Index=0.
	a.detailRowState[0].rowBtn.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	select {
	case unexpected := <-reqCh:
		t.Fatalf("single click on rowBtn should not trigger playback, got %+v", unexpected)
	default:
	}

	a.detailRowState[0].rowBtn.Click()
	a.detailRowState[0].rowBtn.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	select {
	case cr := <-reqCh:
		if cr.Action != "play_queue" || len(cr.Queue) != 2 || cr.Index != 0 || cr.Queue[0].ID != 103 {
			t.Fatalf("expected double-click filtered 2-track queue Index=0, got len=%d idx=%d", len(cr.Queue), cr.Index)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for row double-click play_queue request")
	}

	// 3. Clicking header "播放" button while filtered STILL plays all 5 playlist tracks (random start Index=-1).
	a.btnDetailPlayAll.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	select {
	case cr := <-reqCh:
		if cr.Action != "play_queue" || len(cr.Queue) != 5 || cr.Index != -1 {
			t.Fatalf("expected header Play to enqueue all 5 tracks with Index=-1, got len=%d idx=%d", len(cr.Queue), cr.Index)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for header PlayAll request")
	}
}

func TestPlayModeCycleAndDistinctIcons(t *testing.T) {
	steps := []struct{ in, want string }{
		{"loop", "single"},
		{"single", "shuffle"},
		{"shuffle", "list"},
		{"list", "loop"},
		{"unknown", "loop"},
	}
	for _, tc := range steps {
		if got := nextMode(tc.in); got != tc.want {
			t.Fatalf("nextMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	a := newHeadlessTestApp()
	seen := make(map[*widget.Icon]string)
	for _, m := range []string{"loop", "list", "single", "shuffle"} {
		ic := a.modeIcon(m)
		if ic == nil {
			t.Fatalf("modeIcon(%q) returned nil", m)
		}
		if prev, dup := seen[ic]; dup {
			t.Fatalf("modeIcon(%q) reuses same icon as %q", m, prev)
		}
		seen[ic] = m
	}
}

func TestPendingSourceLocateAndManualLocateButton(t *testing.T) {
	a := newHeadlessTestApp()
	tracks := make([]protocol.Track, 80)
	for i := range tracks {
		tracks[i] = protocol.Track{ID: int64(1000 + i), Name: fmt.Sprintf("Song %d", i), Artist: "A", DurationMs: 180000}
	}
	pl := protocol.Playlist{ID: 500, Name: "Big PL", CoverURL: "https://example.com/pl.jpg", Creator: "Tester"}
	a.playlists = []protocol.Playlist{pl}
	a.selectedPlaylist = &pl
	a.playlistTracks = tracks
	a.playlistTrackIdx = buildPlaylistTrackIndices(tracks)
	a.navHistory = []navEntry{{kind: routePlaylist, playlist: &pl}}
	a.navIdx = 0

	// 1. Matching track at index 50 -> jumps to First = 46 and sets locateFlashID.
	a.snap.Current = &tracks[50]
	a.pendingSourceLocate = true
	a.pendingSourceTrackID = tracks[50].ID
	var r input.Router
	now := time.Now()
	renderTestFrame(a, &r, now)
	if a.detailList.List.Position.First != 46 {
		t.Fatalf("expected auto-locate to jump to First=46 (50-4), got %d", a.detailList.List.Position.First)
	}
	if a.locateFlashID != tracks[50].ID || a.locateFlashAnim <= 0 {
		t.Fatalf("expected locate flash on track %d, got id=%d anim=%v", tracks[50].ID, a.locateFlashID, a.locateFlashAnim)
	}

	// 2. Absent track ID -> strictly resets to First=0, Offset=0.
	a.detailList.List.Position = layout.Position{First: 30, Offset: 12}
	a.pendingSourceLocate = true
	a.pendingSourceTrackID = 999999
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.detailList.List.Position.First != 0 || a.detailList.List.Position.Offset != 0 {
		t.Fatalf("expected absent track auto-locate to reset to First=0 Offset=0, got %+v", a.detailList.List.Position)
	}

	// 3. Manual "定位当前" click clears active search filter and jumps to current track.
	a.playlistSearchEditor.SetText("Song 1")
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	a.btnDetailLocate.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.playlistSearchQuery != "" || a.playlistSearchEditor.Text() != "" {
		t.Fatalf("expected manual locate to clear active search query, got %q", a.playlistSearchQuery)
	}
	if a.detailList.List.Position.First != 46 {
		t.Fatalf("expected manual locate to jump to First=46, got %d", a.detailList.List.Position.First)
	}
}

func TestFullscreenIdleCursorAutoHideAndRestore(t *testing.T) {
	a := newHeadlessTestApp()
	a.showNowPlaying = true
	a.npAnim = 1
	a.winMode = app.Fullscreen
	a.snap.Current = &protocol.Track{ID: 1, Name: "Song", Artist: "Artist", DurationMs: 200000}

	var r input.Router
	t0 := time.Now()
	a.lastPtrActivity = t0
	// Frame 0 registers areas; frame 1 delivers initial Move to (560, 560) and settles lastFsPtrPos.
	renderTestFrame(a, &r, t0)
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(560, 560), PointerID: 1})
	t1 := t0.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, t1)
	if r.Cursor() == pointer.CursorNone {
		t.Fatalf("expected cursor to be visible immediately after pointer movement")
	}

	// Stationary Move (<1px jitter) after 1.5s and after 2.3s must NOT reset idle timer; cursor must hide!
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(560.4, 560.2), PointerID: 1})
	renderTestFrame(a, &r, t1.Add(1500*time.Millisecond))
	if r.Cursor() == pointer.CursorNone {
		t.Fatalf("expected cursor to stay visible before 2.2s idle threshold")
	}

	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(560.4, 560.2), PointerID: 1})
	renderTestFrame(a, &r, t1.Add(2300*time.Millisecond))
	if r.Cursor() != pointer.CursorNone {
		t.Fatalf("expected stationary jitter not to reset idle timer and cursor to hide after 2.2s, got %v", r.Cursor())
	}

	// Real mouse move (>=1px) immediately restores cursor!
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(565, 562), PointerID: 1})
	renderTestFrame(a, &r, t1.Add(2400*time.Millisecond))
	if r.Cursor() == pointer.CursorNone {
		t.Fatalf("expected real mouse move (>=1px) to restore cursor immediately")
	}
}

func TestAutoHideScrollbarInvisibleWhenIdle(t *testing.T) {
	a := newHeadlessTestApp()
	tracks := make([]protocol.Track, 60)
	for i := range tracks {
		tracks[i] = protocol.Track{ID: int64(i + 1), Name: fmt.Sprintf("T%d", i), Artist: "A", DurationMs: 180000}
	}
	pl := protocol.Playlist{ID: 10, Name: "PL", Creator: "Tester"}
	a.selectedPlaylist = &pl
	a.playlistTracks = tracks
	a.navHistory = []navEntry{{kind: routePlaylist, playlist: &pl}}
	a.navIdx = 0

	var r input.Router
	t0 := time.Now()
	renderTestFrame(a, &r, t0)
	st := a.listScrollAnims[&a.detailList]
	if st == nil || st.alpha != 0 {
		t.Fatalf("expected idle scrollbar alpha == 0 on initial render, got %+v", st)
	}
}

func TestSettingsStickyQuickJumpBottomAnchors(t *testing.T) {
	a := newHeadlessTestApp()
	a.navHistory = []navEntry{{kind: routeSettings}}
	a.navIdx = 0

	var r input.Router
	now := time.Now()
	renderTestFrame(a, &r, now)

	// 1. Click bottom-most anchor "版本与更新" (index 6) and hold across 5 idle frames.
	a.settingsAnchorClicks[6].Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.settingsActiveAnchor != 6 {
		t.Fatalf("expected settingsActiveAnchor=6 right after clicking 版本与更新, got %d", a.settingsActiveAnchor)
	}
	for f := 1; f <= 5; f++ {
		now = now.Add(16 * time.Millisecond)
		renderTestFrame(a, &r, now)
		if a.settingsActiveAnchor != 6 {
			t.Fatalf("idle frame %d: expected settingsActiveAnchor to stay 6 (版本与更新), got %d (pos=%+v)", f, a.settingsActiveAnchor, a.settingsList.List.Position)
		}
	}

	// 2. Click "快捷键" (index 5) and hold across 5 idle frames.
	a.settingsAnchorClicks[5].Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.settingsActiveAnchor != 5 {
		t.Fatalf("expected settingsActiveAnchor=5 right after clicking 快捷键, got %d", a.settingsActiveAnchor)
	}
	for f := 1; f <= 5; f++ {
		now = now.Add(16 * time.Millisecond)
		renderTestFrame(a, &r, now)
		if a.settingsActiveAnchor != 5 {
			t.Fatalf("idle frame %d: expected settingsActiveAnchor to stay 5 (快捷键), got %d (pos=%+v)", f, a.settingsActiveAnchor, a.settingsList.List.Position)
		}
	}

	// 3. Scroll back up (wheel up over the list area) -> active anchor updates cleanly.
	r.Queue(pointer.Event{
		Kind:      pointer.Scroll,
		Source:    pointer.Mouse,
		Position:  f32.Pt(560, 400),
		Scroll:    f32.Pt(0, -1200),
		PointerID: 1,
	})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.settingsActiveAnchor >= 5 {
		t.Fatalf("expected scrolling back up to update settingsActiveAnchor < 5, got %d (pos=%+v)", a.settingsActiveAnchor, a.settingsList.List.Position)
	}
}

func TestTopBar860dpLargeFontLoggedInNoOverflow(t *testing.T) {
	a := newHeadlessTestApp()
	a.snap.UIFontSize = 18
	a.snap.User = &protocol.UserProfile{
		UserID:   42,
		Nickname: "VeryLongLoggedInNicknameUser",
	}

	var ops op.Ops
	var r input.Router
	now := time.Now()
	v := a.snapshotView()
	topGtx := layout.Context{
		Ops:         &ops,
		Source:      r.Source(),
		Now:         now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1.06},
		Constraints: layout.Exact(image.Pt(860, 580)),
	}
	dims := a.layoutTopBar(topGtx, v)
	if dims.Size.X > 860 {
		t.Fatalf("layoutTopBar width %d exceeds 860", dims.Size.X)
	}

	var fr input.Router
	renderTestFrameSize(a, &fr, now, 860, 580)
	if platformShowDesktopWindowControls() {
		closeBox := probeButtonBox(a, &fr, &now, 860, 580, &a.btnWinClose)
		if closeBox.Empty() {
			t.Fatalf("expected btnWinClose to have non-empty hit box at 860x580")
		}
		if closeBox.Max.X > 860 {
			t.Fatalf("expected btnWinClose to fit inside 860px width, got Max.X=%d (box=%v)", closeBox.Max.X, closeBox)
		}
	} else {
		settingsBox := probeButtonBox(a, &fr, &now, 860, 580, &a.btnTopSettings)
		if settingsBox.Empty() {
			t.Fatalf("expected btnTopSettings to have non-empty hit box at 860x580")
		}
		if settingsBox.Max.X > 860 {
			t.Fatalf("expected btnTopSettings to fit inside 860px width, got Max.X=%d (box=%v)", settingsBox.Max.X, settingsBox)
		}
	}
}

func TestBuildCoverHTTPClientProxyAndTimeout(t *testing.T) {
	direct := buildCoverHTTPClient("direct")
	dtr, ok := direct.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport for direct, got %T", direct.Transport)
	}
	if dtr.TLSHandshakeTimeout != 8*time.Second {
		t.Fatalf("expected direct TLSHandshakeTimeout=8s, got %v", dtr.TLSHandshakeTimeout)
	}
	if dtr.Proxy != nil {
		t.Fatalf("expected direct Proxy == nil")
	}

	sys := buildCoverHTTPClient("system")
	str, ok := sys.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport for system, got %T", sys.Transport)
	}
	if str.TLSHandshakeTimeout != 8*time.Second {
		t.Fatalf("expected system TLSHandshakeTimeout=8s, got %v", str.TLSHandshakeTimeout)
	}
	if str.Proxy == nil || reflect.ValueOf(str.Proxy).Pointer() != reflect.ValueOf(config.SystemProxyForRequest).Pointer() {
		t.Fatalf("expected system Proxy == config.SystemProxyForRequest")
	}
}

func TestNowPlayingSeekBarDragAndFontPickerTarget(t *testing.T) {
	reqCh := make(chan protocol.ControlRequest, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/control" {
			var req protocol.ControlRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
				reqCh <- req
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")
	a.showNowPlaying = true
	a.npAnim = 1
	a.snap.Playing = true
	a.snap.DurationMs = 200000
	a.snap.PositionMs = 20000
	a.snap.Current = &protocol.Track{ID: 1, Name: "Song", Artist: "Artist", DurationMs: 200000}

	var r input.Router
	now := time.Now()
	drawSeek := func(t time.Time) {
		var ops op.Ops
		v := a.snapshotView()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Now:         t,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(400, 40)),
		}
		a.layoutNpSeekBar(gtx, v, color.NRGBA{R: 255, G: 255, B: 255, A: 200})
		r.Frame(&ops)
	}

	drawSeek(now)

	now = now.Add(16 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(200, 9), PointerID: 1})
	drawSeek(now)
	if !a.npSeeking || a.seeking {
		t.Fatalf("expected npSeeking=true and seeking=false on NowPlaying seek press, got np=%v mini=%v", a.npSeeking, a.seeking)
	}
	if math.Abs(float64(a.seekFloat.Value-0.5)) > 0.01 {
		t.Fatalf("expected seekFloat.Value ~= 0.5 after press, got %v", a.seekFloat.Value)
	}

	// Simulate incoming snapshot tick and Drag; updateSeekFloat must NOT cancel npSeeking or overwrite seekFloat.Value.
	a.mu.Lock()
	a.snap.PositionMs = 40000
	a.mu.Unlock()
	now = now.Add(16 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(300, 9), PointerID: 1})
	drawSeek(now)
	if !a.npSeeking {
		t.Fatalf("expected npSeeking to stay true across frame update during drag")
	}
	if math.Abs(float64(a.seekFloat.Value-0.75)) > 0.01 {
		t.Fatalf("expected seekFloat.Value ~= 0.75 during drag, got %v", a.seekFloat.Value)
	}

	// Idle frame during drag must preserve preview without reverting to snap.PositionMs (0.20).
	now = now.Add(16 * time.Millisecond)
	drawSeek(now)
	if !a.npSeeking || math.Abs(float64(a.seekFloat.Value-0.75)) > 0.01 {
		t.Fatalf("expected idle frame while dragging to keep npSeeking=true and Value=0.75, got np=%v val=%v", a.npSeeking, a.seekFloat.Value)
	}

	now = now.Add(16 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(300, 9), PointerID: 1})
	drawSeek(now)
	if a.npSeeking {
		t.Fatalf("expected npSeeking=false after release")
	}
	select {
	case req := <-reqCh:
		if req.Action != "seek" || req.Position < 149000 || req.Position > 151000 {
			t.Fatalf("expected seek to ~150000ms, got %+v", req)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for NowPlaying seek control")
	}

	a.npSeeking = true
	a.setShowNowPlaying(false)
	if a.npSeeking {
		t.Fatalf("expected closing NowPlaying to clear npSeeking")
	}

	a.openFontPicker("Consolas", "np_lyric")
	if a.fontPickerTarget != "np_lyric" {
		t.Fatalf("expected fontPickerTarget=np_lyric, got %q", a.fontPickerTarget)
	}
	a.openFontPicker("Segoe UI", "ui")
	if a.fontPickerTarget != "ui" {
		t.Fatalf("expected fontPickerTarget=ui, got %q", a.fontPickerTarget)
	}
	a.openFontPicker("SimHei", "unknown")
	if a.fontPickerTarget != "lyric" {
		t.Fatalf("expected unknown target to default to lyric, got %q", a.fontPickerTarget)
	}
}

func TestModalAndQueueDrawerBlockClickAndScrollThrough(t *testing.T) {
	a := newHeadlessTestApp()
	tracks := make([]protocol.Track, 60)
	for i := range tracks {
		tracks[i] = protocol.Track{ID: int64(i + 1), Name: fmt.Sprintf("Track %d", i), Artist: "Artist", DurationMs: 180000}
	}
	pl := protocol.Playlist{ID: 88, Name: "Scrollable PL", Creator: "Tester"}
	a.selectedPlaylist = &pl
	a.playlistTracks = tracks
	a.navHistory = []navEntry{{kind: routePlaylist, playlist: &pl}}
	a.navIdx = 0
	a.snap.Queue = tracks
	a.snap.Current = &tracks[0]
	a.detailList.List.Position = layout.Position{First: 10, Offset: 0}

	// Open font picker modal over scrollable playlist.
	a.openFontPicker("Segoe UI", "ui")
	a.modalAnim = 1
	a.systemFonts = []string{"Microsoft YaHei UI", "Segoe UI"}
	a.filteredFonts = a.systemFonts

	var r input.Router
	now := time.Now()
	renderTestFrameSize(a, &r, now, 1120, 740)

	// Scroll & click over scrim (80, 350) and over empty modal header area (560, 145) must not scroll underlying detailList.
	r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(80, 350), Scroll: f32.Pt(0, 360), PointerID: 1})
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(80, 350), PointerID: 1})
	r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(80, 350), PointerID: 1})
	r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(560, 145), Scroll: f32.Pt(0, 360), PointerID: 1})
	now = now.Add(16 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 1120, 740)
	if a.detailList.List.Position.First != 10 {
		t.Fatalf("expected modal scrim/card to block scroll-through, got First=%d", a.detailList.List.Position.First)
	}
	for i := range a.detailRowState {
		if a.detailRowState[i].playBtn.Clicked(layout.Context{}) {
			t.Fatalf("underlying track row %d should not be clickable through modal", i)
		}
	}

	// Close modal, open 360dp Queue Drawer, and verify scrolling on the drawer header does not scroll detailList behind it.
	a.fontPickerVisible = false
	a.queueOpen = true
	a.queueAnim = 1
	now = now.Add(16 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 1120, 740)

	r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(950, 100), Scroll: f32.Pt(0, 360), PointerID: 1})
	r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(200, 350), Scroll: f32.Pt(0, 360), PointerID: 1})
	now = now.Add(16 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 1120, 740)
	if a.detailList.List.Position.First != 10 {
		t.Fatalf("expected queue drawer to block scroll-through, got First=%d", a.detailList.List.Position.First)
	}
}

func TestDroppedSSESnapshotTriggersRefreshAndRetainsVersion(t *testing.T) {
	gate := make(chan struct{})
	fullTracks := []protocol.Track{
		{ID: 1, Name: "A", Artist: "X"},
		{ID: 2, Name: "B", Artist: "Y"},
		{ID: 3, Name: "C", Artist: "Z"},
	}
	fullLyrics := []protocol.LyricLine{{StartMs: 1000, Text: "Updated line"}}
	ctrlCh := make(chan string, 8)
	var stateHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/state":
			<-gate
			stateHits.Add(1)
			snap := protocol.PlayerSnapshot{
				Playing:   true,
				Current:   &fullTracks[0],
				Queue:     fullTracks,
				OrigQueue: fullTracks,
				QueueVer:  2,
				Lyrics:    fullLyrics,
				LyricsVer: 4,
			}
			_ = json.NewEncoder(w).Encode(snap)
		case "/api/control":
			var req protocol.ControlRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
				ctrlCh <- req.Action
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")
	a.snap = protocol.PlayerSnapshot{
		Playing:   true,
		Current:   &fullTracks[0],
		Queue:     fullTracks[:1],
		OrigQueue: fullTracks[:1],
		QueueVer:  1,
		Lyrics:    []protocol.LyricLine{{StartMs: 500, Text: "Old"}},
		LyricsVer: 3,
	}

	// Simulate lite SSE snapshot whose QueueVer and LyricsVer bumped (dropped full SSE event).
	a.applySnapshot(protocol.PlayerSnapshot{
		Playing:   true,
		Current:   &fullTracks[0],
		QueueVer:  2,
		LyricsVer: 4,
	})

	a.mu.Lock()
	if a.snap.Queue != nil || a.snap.OrigQueue != nil {
		a.mu.Unlock()
		t.Fatalf("expected stale Queue/OrigQueue not to be carried forward on QueueVer mismatch")
	}
	if a.snap.QueueVer != 1 || a.snap.LyricsVer != 3 {
		qv, lv := a.snap.QueueVer, a.snap.LyricsVer
		a.mu.Unlock()
		t.Fatalf("expected QueueVer=1 and LyricsVer=3 retained until refreshState completes, got qv=%d lv=%d", qv, lv)
	}
	a.mu.Unlock()

	close(gate)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		ok := a.snap.QueueVer == 2 && len(a.snap.Queue) == 3 && a.snap.LyricsVer == 4 && len(a.snap.Lyrics) == 1
		a.mu.Unlock()
		if ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.mu.Lock()
	if a.snap.QueueVer != 2 || len(a.snap.Queue) != 3 || a.snap.LyricsVer != 4 || len(a.snap.Lyrics) != 1 {
		t.Fatalf("expected refreshState to sync full snapshot, got qv=%d qlen=%d lv=%d llen=%d",
			a.snap.QueueVer, len(a.snap.Queue), a.snap.LyricsVer, len(a.snap.Lyrics))
	}
	a.mu.Unlock()

	// Verify sendControl triggers refreshState for play_next, play_orig_index, and mode.
	for _, act := range []string{"play_next", "play_orig_index", "mode"} {
		before := stateHits.Load()
		a.sendControl(protocol.ControlRequest{Action: act})
		select {
		case got := <-ctrlCh:
			if got != act {
				t.Fatalf("expected control %q, got %q", act, got)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for control %q", act)
		}
		dl := time.Now().Add(time.Second)
		for time.Now().Before(dl) && stateHits.Load() == before {
			time.Sleep(10 * time.Millisecond)
		}
		if stateHits.Load() == before {
			t.Fatalf("expected action %q to trigger refreshState", act)
		}
	}
}

func TestPendingSourceRouteSearchSeqDynamicBgAndLifecycle(t *testing.T) {
	firstSearchGate := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/search" {
			typ := r.URL.Query().Get("type")
			if typ == "1" {
				<-firstSearchGate
				_ = json.NewEncoder(w).Encode(protocol.SearchResponse{
					Songs: []protocol.Track{{ID: 1, Name: "StaleSong"}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(protocol.SearchResponse{
				Playlists: []protocol.Playlist{{ID: 9, Name: "NewPlaylist"}},
			})
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")

	// 1. pendingSourceRoute prevents underlying routeCloud from consuming pendingSourceLocate for routeAlbum.
	tracks := make([]protocol.Track, 20)
	for i := range tracks {
		tracks[i] = protocol.Track{ID: int64(100 + i), Name: fmt.Sprintf("S%d", i), Artist: "A"}
	}
	a.navHistory = []navEntry{{kind: routeCloud}}
	a.navIdx = 0
	a.cloudLoaded = true
	a.cloudTracks = tracks
	a.pendingSourceLocate = true
	a.pendingSourceRoute = routeAlbum
	a.pendingSourceTrackID = tracks[12].ID

	var r input.Router
	now := time.Now()
	renderTestFrame(a, &r, now)
	if !a.pendingSourceLocate || a.pendingSourceRoute != routeAlbum {
		t.Fatalf("expected routeCloud not to consume pendingSourceLocate targeting routeAlbum")
	}

	alb := protocol.Album{ID: 77, Name: "Alb"}
	a.selectedAlbum = &alb
	a.albumTracks = tracks
	a.navHistory = []navEntry{{kind: routeAlbum, album: &alb}}
	a.navIdx = 0
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.pendingSourceLocate || a.locateFlashID != tracks[12].ID || a.locateFlashAnim <= 0 {
		t.Fatalf("expected routeAlbum to consume pendingSourceLocate and flash %d, got pending=%v flashID=%d anim=%v",
			tracks[12].ID, a.pendingSourceLocate, a.locateFlashID, a.locateFlashAnim)
	}

	// 2. runSearchWithQuery searchSeq never drops newer tab search and drops stale response.
	a.runSearchWithQuery("q", 1)
	a.runSearchWithQuery("q", 1000)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		done := !a.searchLoading && len(a.searchPlaylists) == 1
		a.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(firstSearchGate)
	time.Sleep(30 * time.Millisecond)
	a.mu.Lock()
	if a.searchType != 1000 || len(a.searchPlaylists) != 1 || len(a.searchSongs) != 0 {
		t.Fatalf("expected searchSeq to keep type=1000 playlists and discard stale type=1 songs, got typ=%d pls=%d songs=%d",
			a.searchType, len(a.searchPlaylists), len(a.searchSongs))
	}
	a.mu.Unlock()

	// 3. NewThemeWithFonts, resetDetailSearchAndScroll deferred reset, and doLogout clearing subAlbums/subArtists.
	th, uiTF, npTF := NewThemeWithFonts("", 400, "", 600)
	if th == nil || th.Shaper == nil || uiTF == "" || npTF == "" {
		t.Fatalf("expected NewThemeWithFonts to return valid theme and typefaces")
	}
	a.detailList.List.Position = layout.Position{First: 5, Offset: 10}
	a.resetDetailSearchAndScroll()
	if !a.pendingDetailScrollReset || a.detailList.List.Position.First != 5 {
		t.Fatalf("expected resetDetailSearchAndScroll to defer Position reset to renderFrame")
	}
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.pendingDetailScrollReset || a.detailList.List.Position != (layout.Position{}) {
		t.Fatalf("expected renderFrame to apply pendingDetailScrollReset, got pending=%v pos=%+v",
			a.pendingDetailScrollReset, a.detailList.List.Position)
	}

	a.subAlbums = []protocol.Album{{ID: 1, Name: "A"}}
	a.subAlbumsLoaded = true
	a.subArtists = []protocol.Artist{{ID: 2, Name: "B"}}
	a.subArtistsLoaded = true
	a.recentSongs = []protocol.Track{{ID: 3, Name: "C"}}
	a.recentSongsLoaded = true
	a.doLogout()
	dl := time.Now().Add(time.Second)
	for time.Now().Before(dl) {
		a.mu.Lock()
		cleared := !a.subAlbumsLoaded && len(a.subAlbums) == 0 && !a.subArtistsLoaded && len(a.subArtists) == 0 && !a.recentSongsLoaded && len(a.recentSongs) == 0
		a.mu.Unlock()
		if cleared {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.mu.Lock()
	if a.subAlbumsLoaded || len(a.subAlbums) != 0 || a.subArtistsLoaded || len(a.subArtists) != 0 || a.recentSongsLoaded || len(a.recentSongs) != 0 {
		t.Fatalf("expected doLogout to reset subAlbums, subArtists, and recentSongs")
	}
	a.mu.Unlock()
}

func TestTextTabButtonIntrinsicWidthWhenActive(t *testing.T) {
	a := newHeadlessTestApp()
	pal := darkPalette()
	var clkInactive, clkActive widget.Clickable

	measureTab := func(clk *widget.Clickable, active bool) layout.Dimensions {
		var ops op.Ops
		var r input.Router
		gtx := layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Now:         time.Now(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Min: image.Pt(0, 0), Max: image.Pt(1000, 60)},
		}
		return a.textTabButton(gtx, pal, clk, "全部歌单", active, nil)
	}

	inactiveDims := measureTab(&clkInactive, false)
	activeDims := measureTab(&clkActive, true)
	if activeDims.Size.X >= 200 || activeDims.Size.X <= 0 {
		t.Fatalf("active textTabButton expanded abnormally: got width=%d (inactive=%d)", activeDims.Size.X, inactiveDims.Size.X)
	}
	diff := activeDims.Size.X - inactiveDims.Size.X
	if diff < 0 {
		diff = -diff
	}
	if diff > 8 {
		t.Fatalf("active vs inactive textTabButton width mismatch: active=%d inactive=%d", activeDims.Size.X, inactiveDims.Size.X)
	}

	// Render Library view selecting each tab 0..5 and confirm layoutWrappedRow fits all 6 tabs on a single row height.
	a.snap.User = &protocol.UserProfile{UserID: 7, Nickname: "Tester"}
	a.playlists = []protocol.Playlist{{ID: 1, Name: "我喜欢的音乐", Creator: "Tester"}}
	a.subAlbumsLoaded = true
	a.subArtistsLoaded = true
	a.recentSongsLoaded = true
	a.recentSongs = []protocol.Track{{ID: 99, Name: "Recent", Artist: "Singer", DurationMs: 180000}}
	a.navHistory = []navEntry{{kind: routeLibrary}}
	a.navIdx = 0

	var r input.Router
	now := time.Now()
	rowHeights := make([]int, 6)
	for tabIdx := 0; tabIdx < 6; tabIdx++ {
		a.libFilter = tabIdx
		now = now.Add(16 * time.Millisecond)
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Min: image.Pt(0, 0), Max: image.Pt(1000, 60)},
		}
		titles := [6]string{"全部歌单", "创建的歌单", "收藏的歌单", "收藏的专辑", "关注的歌手", "最近播放"}
		rowDims := a.layoutWrappedRow(gtx, unit.Dp(4), unit.Dp(4), len(titles), func(gtx layout.Context, i int) layout.Dimensions {
			return a.textTabButton(gtx, pal, &a.libFilterClicks[i], titles[i], a.libFilter == i, nil)
		})
		rowHeights[tabIdx] = rowDims.Size.Y
		if rowDims.Size.Y > 45 {
			t.Fatalf("expected all 6 filter tabs to stay on one single row when tab %d selected, got row height=%d", tabIdx, rowDims.Size.Y)
		}
		renderTestFrameSize(a, &r, now, 1080, 740)
	}
	if got := formatPlaySourceLabel(&protocol.PlaySource{Kind: "recent"}); got != "最近播放" {
		t.Fatalf("formatPlaySourceLabel(recent) = %q", got)
	}
	if got := formatPlaySourceLabel(&protocol.PlaySource{Kind: "intelligence"}); got != "心动模式" {
		t.Fatalf("formatPlaySourceLabel(intelligence) = %q", got)
	}
	// Render playlist detail for another user's playlist (subscribe button path) and liked playlist (heart mode path).
	otherPl := protocol.Playlist{ID: 888, Name: "Other PL", Creator: "Bob", UserID: 99, Subscribed: false}
	a.selectedPlaylist = &otherPl
	a.playlistTracks = []protocol.Track{{ID: 101, Name: "T1", Artist: "Bob", DurationMs: 120000}}
	a.navHistory = []navEntry{{kind: routePlaylist, playlist: &otherPl}}
	a.navIdx = 0
	renderTestFrameSize(a, &r, now.Add(16*time.Millisecond), 1080, 740)
	likedPl := protocol.Playlist{ID: 1, Name: "我喜欢的音乐", Creator: "Tester", UserID: 7, SpecialType: 5}
	a.selectedPlaylist = &likedPl
	a.navHistory = []navEntry{{kind: routePlaylist, playlist: &likedPl}}
	renderTestFrameSize(a, &r, now.Add(32*time.Millisecond), 1080, 740)
	for i := 1; i < len(rowHeights); i++ {
		if rowHeights[i] != rowHeights[0] {
			t.Fatalf("expected constant single-row height across active tabs, got heights=%v", rowHeights)
		}
	}
}

func TestDynamicBackgroundBlurSoftOpAndVSyncInvalidate(t *testing.T) {
	a := newHeadlessTestApp()

	// Build synthetic cover RGBA and verify dual pre-multiplied blur ops are produced.
	src := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			src.SetRGBA(x, y, color.RGBA{R: uint8(40 + x), G: uint8(60 + y/2), B: 180, A: 255})
		}
	}
	blurOp, blurSoftOp, blurBytes := buildBlurredCoverOp(src)
	if blurOp.Size() != image.Pt(64, 64) || blurSoftOp.Size() != image.Pt(64, 64) {
		t.Fatalf("unexpected blur sizes: blur=%v soft=%v", blurOp.Size(), blurSoftOp.Size())
	}
	if blurBytes != 64*64*4*2 {
		t.Fatalf("blurBytes = %d, want %d", blurBytes, 64*64*4*2)
	}

	rawURL := "https://example.com/dynamic-cover.jpg"
	bucket := coverBucketSize(0)
	normURL := normalizeCoverURL(rawURL, bucket)
	key := fmt.Sprintf("%d|%s", bucket, normURL)

	a.covers.mu.Lock()
	entry := &coverEntry{
		key:        key,
		bucket:     bucket,
		op:         blurOp,
		blurOp:     blurOp,
		blurSoftOp: blurSoftOp,
		hasBlur:    true,
		palette:    defaultFluidPalette,
		ready:      true,
	}
	entry.elem = a.covers.order.PushBack(entry)
	a.covers.cache[key] = entry
	a.covers.pinnedKey = key
	a.covers.mu.Unlock()

	hero := a.covers.GetHero(rawURL)
	if !hero.HasBlur || hero.BgBlurOp.Size() != image.Pt(64, 64) || hero.BgBlurSoftOp.Size() != image.Pt(64, 64) {
		t.Fatalf("GetHero missing dual blur ops: %+v", hero)
	}

	// TrimToPinned must retain pinned entry cleanly without error.
	a.covers.TrimToPinned()
	if hero2 := a.covers.GetHero(rawURL); !hero2.HasBlur {
		t.Fatal("expected TrimToPinned to retain pinned hero entry")
	}

	// Render NowPlaying with dynamic background active & playing at multiple DPIs -> must keep immediate VSync (>= 60 FPS).
	a.showNowPlaying = true
	a.snap.LyricsBackground = "dynamic"
	a.snap.Playing = true
	a.snap.Current = &protocol.Track{ID: 42, Name: "Concession", Artist: "Tizzy Bac", PicURL: rawURL}

	var r input.Router
	now := time.Now()
	for _, scale := range []float32{1.0, 1.25, 1.5} {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Now:         now,
			Metric:      unit.Metric{PxPerDp: scale, PxPerSp: scale},
			Constraints: layout.Exact(image.Pt(1120, 740)),
		}
		a.renderFrame(gtx)
		r.Frame(&ops)
		wakeup, ok := r.WakeupTime()
		if !ok || wakeup.After(now) {
			t.Fatalf("expected immediate VSync invalidation (>=60fps) in dynamic Playing mode at DPI %.2f, got wakeup=(%v, %v)", scale, wakeup, ok)
		}
		now = now.Add(16 * time.Millisecond)
	}
}

func TestShaperAutomaticMultilingualFallback(t *testing.T) {
	samples := []struct {
		name string
		text string
	}{
		{"KoreanHangul", "연애의 조건 (LOVE OPTIONS)"},
		{"JapaneseKanaKanji", "宇多田ヒカル First Love"},
		{"ChineseUI", "私人 FM"},
		{"Cyrillic", "Привет мир"},
		{"Thai", "สวัสดี"},
		{"Arabic", "مرحبا"},
		{"Devanagari", "नमस्ते"},
		{"MusicSymbols", "♪ ♫"},
	}

	// Test both default font stack and a custom Latin-only UI font stack ("Segoe UI").
	for _, uiFam := range []string{"", "Segoe UI"} {
		th, uiTF, npTF := NewThemeWithFonts(uiFam, 400, "", 600)
		if th == nil || th.Shaper == nil {
			t.Fatalf("expected valid theme shaper for uiFam=%q", uiFam)
		}
		for _, tf := range []font.Typeface{uiTF, npTF} {
			for _, tc := range samples {
				th.Shaper.LayoutString(text.Parameters{
					Font:     font.Font{Typeface: tf, Weight: font.Normal},
					PxPerEm:  fixed.I(18),
					MaxWidth: 2000,
				}, tc.text)

				glyphCount := 0
				var totalAdv fixed.Int26_6
				var missing []int
				idx := 0
				for {
					g, ok := th.Shaper.NextGlyph()
					if !ok {
						break
					}
					if g.Flags&(text.FlagParagraphStart|text.FlagParagraphBreak) != 0 {
						continue
					}
					glyphCount++
					totalAdv += g.Advance
					// Low 32 bits of text.GlyphID hold the font's raw OpenType glyph index (0 == .notdef).
					if uint32(g.ID) == 0 {
						missing = append(missing, idx)
					}
					idx++
				}
				if glyphCount == 0 || totalAdv <= 0 {
					t.Fatalf("uiFam=%q tf=%q sample=%s produced empty layout (count=%d adv=%v)", uiFam, tf, tc.name, glyphCount, totalAdv)
				}
				if len(missing) > 0 {
					t.Fatalf("uiFam=%q tf=%q sample=%s (%q) fell back to .notdef glyph indices %v (rendered tofu box)", uiFam, tf, tc.name, tc.text, missing)
				}
			}
		}
	}
}

func TestQuittingSuppressedWhileApplyingUpdate(t *testing.T) {
	a := newHeadlessTestApp()
	a.applyingUpdate.Store(true)
	// Must return cleanly without calling os.Exit(0) when applyingUpdate is true.
	a.applySnapshotInternal(protocol.PlayerSnapshot{Quitting: true}, false)
	if !a.applyingUpdate.Load() {
		t.Fatal("expected applyingUpdate flag to remain true")
	}
}

func TestSteadyStateAllocationRegression(t *testing.T) {
	t.Run("NowPlaying_Dynamic_YRC", func(t *testing.T) {
		a := newHeadlessTestApp()

		src := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				src.SetRGBA(x, y, color.RGBA{R: uint8(40 + x*2), G: uint8(60 + y*2), B: 180, A: 255})
			}
		}
		blurOp, blurSoftOp, _ := buildBlurredCoverOp(src)
		rawURL := "https://example.com/steady-np-cover.jpg"
		bucket := coverBucketSize(0)
		key := fmt.Sprintf("%d|%s", bucket, normalizeCoverURL(rawURL, bucket))
		a.covers.mu.Lock()
		entry := &coverEntry{
			key:        key,
			bucket:     bucket,
			op:         blurOp,
			blurOp:     blurOp,
			blurSoftOp: blurSoftOp,
			hasBlur:    true,
			palette:    defaultFluidPalette,
			ready:      true,
		}
		entry.elem = a.covers.order.PushBack(entry)
		a.covers.cache[key] = entry
		a.covers.pinnedKey = key
		a.covers.mu.Unlock()

		words := make([]protocol.LyricWord, 10)
		for i := range words {
			start := int64(10000 + i*500)
			words[i] = protocol.LyricWord{
				StartMs: start,
				EndMs:   start + 450,
				Text:    fmt.Sprintf("Word%d ", i),
			}
		}

		a.showNowPlaying = true
		a.npAnim = 1
		a.snap.LyricsBackground = "dynamic"
		a.snap.Playing = true
		a.snap.PositionMs = 12500
		a.snap.DurationMs = 215000
		a.snap.ActiveLine = 1
		a.snap.Current = &protocol.Track{
			ID:         42,
			Name:       "Concession",
			Artist:     "Tizzy Bac",
			DurationMs: 215000,
			PicURL:     rawURL,
		}
		a.snap.Lyrics = []protocol.LyricLine{
			{StartMs: 5000, Text: "Previous lyric line"},
			{StartMs: 10000, Text: "Word0 Word1 Word2 Word3 Word4 Word5 Word6 Word7 Word8 Word9", Translation: "测试逐字歌词翻译行", Words: words},
			{StartMs: 16000, Text: "Next lyric line 1"},
			{StartMs: 20000, Text: "Next lyric line 2"},
			{StartMs: 24000, Text: "Next lyric line 3"},
		}

		var ops op.Ops
		var r input.Router
		now := time.Now()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1.5, PxPerSp: 1.5},
			Constraints: layout.Exact(image.Pt(1680, 1110)),
		}
		for i := 0; i < 3; i++ {
			ops.Reset()
			now = now.Add(16 * time.Millisecond)
			gtx.Now = now
			a.renderFrame(gtx)
		}

		allocs := testing.AllocsPerRun(20, func() {
			ops.Reset()
			now = now.Add(16 * time.Millisecond)
			gtx.Now = now
			a.renderFrame(gtx)
		})
		t.Logf("NowPlaying_Dynamic_YRC steady allocs/op = %.1f", allocs)
		if allocs > 40 {
			t.Fatalf("NowPlaying_Dynamic_YRC steady allocs/op = %.1f, want <= 40", allocs)
		}
	})

	t.Run("Playlist_Steady", func(t *testing.T) {
		a := newHeadlessTestApp()
		tracks := make([]protocol.Track, 30)
		for i := range tracks {
			tracks[i] = protocol.Track{
				ID:         int64(1000 + i),
				Name:       fmt.Sprintf("Track Title %02d", i+1),
				Artist:     fmt.Sprintf("Artist Name %02d", (i%5)+1),
				Album:      fmt.Sprintf("Album Name %02d", (i%4)+1),
				DurationMs: 215000,
				Liked:      i%2 == 0,
			}
		}
		pl := &protocol.Playlist{ID: 100, Name: "Test Playlist", TrackCount: len(tracks)}
		a.playlists = []protocol.Playlist{*pl}
		a.selectedPlaylist = pl
		a.playlistTracks = tracks
		a.navHistory = []navEntry{{kind: routePlaylist, playlist: pl}}
		a.navIdx = 0
		a.routeAnim = 1
		a.showNowPlaying = false
		a.snap.Playing = true
		a.snap.PositionMs = 45000
		a.snap.DurationMs = 215000
		a.snap.Current = &tracks[0]

		var ops op.Ops
		var r input.Router
		now := time.Now()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1.5, PxPerSp: 1.5},
			Constraints: layout.Exact(image.Pt(1680, 1110)),
		}
		for i := 0; i < 3; i++ {
			ops.Reset()
			now = now.Add(16 * time.Millisecond)
			gtx.Now = now
			a.renderFrame(gtx)
		}

		allocs := testing.AllocsPerRun(20, func() {
			ops.Reset()
			now = now.Add(16 * time.Millisecond)
			gtx.Now = now
			a.renderFrame(gtx)
		})
		t.Logf("Playlist_Steady allocs/op = %.1f", allocs)
		if allocs > 65 {
			t.Fatalf("Playlist_Steady allocs/op = %.1f, want <= 65", allocs)
		}
	})
}

func TestMinimizedDelayedFreeOSMemoryAndRestoreCancel(t *testing.T) {
	var calls atomic.Int32
	prev := freeOSMemoryFunc
	freeOSMemoryFunc = func() {
		calls.Add(1)
	}
	t.Cleanup(func() {
		freeOSMemoryFunc = prev
	})

	a := newHeadlessTestApp()

	// Minimize then quickly restore: stale generation must be canceled cleanly.
	a.mu.Lock()
	a.winMode = app.Minimized
	a.mu.Unlock()
	a.onWindowModeChange(app.Minimized)
	staleGen := a.minimizedGen.Load()

	a.mu.Lock()
	a.winMode = app.Windowed
	a.mu.Unlock()
	a.onWindowModeChange(app.Windowed)

	if a.tryMinimizedFreeMemory(staleGen) {
		t.Fatal("expected restored window generation to cancel FreeOSMemory")
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 FreeOSMemory calls after restore, got %d", calls.Load())
	}

	// Minimize cleanly and keep minimized: matching generation triggers FreeOSMemory once.
	a.mu.Lock()
	a.winMode = app.Minimized
	a.mu.Unlock()
	a.onWindowModeChange(app.Minimized)
	activeGen := a.minimizedGen.Load()

	if !a.tryMinimizedFreeMemory(activeGen) {
		t.Fatal("expected active minimized generation to run FreeOSMemory")
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 FreeOSMemory call, got %d", calls.Load())
	}

	// Simulate restoring after measurement so background timer cannot fire into cleanup.
	a.mu.Lock()
	a.winMode = app.Windowed
	a.mu.Unlock()
	a.onWindowModeChange(app.Windowed)
	if a.tryMinimizedFreeMemory(activeGen) {
		t.Fatal("expected post-restore stale check to return false")
	}
}

func TestFullscreenPreservesDesktopLyricEnabledAndLocked(t *testing.T) {
	var mu sync.Mutex
	var reqs []protocol.ControlRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/control" && r.Method == http.MethodPost {
			var req protocol.ControlRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			reqs = append(reqs, req)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	waitReqCount := func(want int) []protocol.ControlRequest {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			n := len(reqs)
			if n >= want {
				cp := append([]protocol.ControlRequest(nil), reqs...)
				mu.Unlock()
				return cp
			}
			mu.Unlock()
			time.Sleep(10 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("timed out waiting for %d control requests, got %d (%+v)", want, len(reqs), reqs)
		return nil
	}

	// Case 1: Enabled=true, Locked=true -> enter fullscreen disables, exit restores Enabled=true & Locked=true.
	a := newHeadlessTestApp()
	a.client = protocol.NewClient(addr, "test")
	a.snap.LyricEnabled = true
	a.snap.LyricLocked = true

	a.toggleFullscreen()
	got := waitReqCount(1)
	if got[0].Action != "lyric_enabled" || got[0].Enabled == nil || *got[0].Enabled {
		t.Fatalf("enter fullscreen request mismatch: %+v", got[0])
	}
	if got[0].Locked != nil {
		t.Fatalf("enter fullscreen should not overwrite locked flag, got %+v", *got[0].Locked)
	}

	a.toggleFullscreen()
	got = waitReqCount(2)
	if got[1].Action != "lyric_enabled" || got[1].Enabled == nil || !*got[1].Enabled || got[1].Locked == nil || !*got[1].Locked {
		t.Fatalf("exit fullscreen must restore Enabled=true & Locked=true, got %+v", got[1])
	}
	if !a.snap.LyricEnabled || !a.snap.LyricLocked {
		t.Fatalf("expected app snap LyricEnabled=true LyricLocked=true after exit fullscreen, got %v/%v", a.snap.LyricEnabled, a.snap.LyricLocked)
	}

	// Case 2: Enabled=true, Locked=false -> enter/exit preserves Locked=false.
	mu.Lock()
	reqs = nil
	mu.Unlock()
	a2 := newHeadlessTestApp()
	a2.client = protocol.NewClient(addr, "test")
	a2.snap.LyricEnabled = true
	a2.snap.LyricLocked = false

	a2.toggleFullscreen()
	got = waitReqCount(1)
	if got[0].Action != "lyric_enabled" || got[0].Enabled == nil || *got[0].Enabled {
		t.Fatalf("case 2 enter fullscreen mismatch: %+v", got[0])
	}

	a2.toggleFullscreen()
	got = waitReqCount(2)
	if got[1].Action != "lyric_enabled" || got[1].Enabled == nil || !*got[1].Enabled || got[1].Locked == nil || *got[1].Locked {
		t.Fatalf("case 2 exit fullscreen must restore Enabled=true & Locked=false, got %+v", got[1])
	}

	// Case 3: Enabled=false, Locked=true -> enter/exit fullscreen sends nothing and keeps Enabled=false.
	mu.Lock()
	reqs = nil
	mu.Unlock()
	a3 := newHeadlessTestApp()
	a3.client = protocol.NewClient(addr, "test")
	a3.snap.LyricEnabled = false
	a3.snap.LyricLocked = true

	a3.toggleFullscreen()
	a3.toggleFullscreen()
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	n3 := len(reqs)
	mu.Unlock()
	if n3 != 0 || a3.snap.LyricEnabled || !a3.snap.LyricLocked {
		t.Fatalf("case 3 should send 0 requests and keep Enabled=false/Locked=true, got reqs=%d en=%v lock=%v", n3, a3.snap.LyricEnabled, a3.snap.LyricLocked)
	}
}

func TestHiDPIConfigEventAndFullscreenExitOption(t *testing.T) {
	if dpi := win32.DPIAtRect(0, 0, 1120, 740); dpi <= 0 {
		t.Fatalf("expected positive DPIAtRect for default rect, got %v", dpi)
	}

	// 1. Initial ConfigEvent arriving before FrameEvent at 1.5x DPI must use initialized lastPxPerDp (1.5), not 1.0.
	a := newHeadlessTestApp()
	a.lastPxPerDp = 1.5
	a.restoreW = unit.Dp(1120)
	a.restoreH = unit.Dp(740)
	a.winMode = app.Windowed
	a.handleConfigEvent(app.ConfigEvent{Config: app.Config{Mode: app.Windowed, Size: image.Pt(1680, 1110)}})
	if math.Abs(float64(a.restoreW-1120)) > 0.5 || math.Abs(float64(a.restoreH-740)) > 0.5 {
		t.Fatalf("expected 1680x1110 at 1.5x DPI to preserve 1120x740dp, got %vx%v", a.restoreW, a.restoreH)
	}

	// 2. When lastPxPerDp <= 0 and hwnd == 0, ConfigEvent must NOT default to 1.0 and overwrite restoreW/restoreH.
	a.lastPxPerDp = 0
	a.hwnd = 0
	a.handleConfigEvent(app.ConfigEvent{Config: app.Config{Mode: app.Windowed, Size: image.Pt(1920, 1200)}})
	if math.Abs(float64(a.restoreW-1120)) > 0.5 || math.Abs(float64(a.restoreH-740)) > 0.5 {
		t.Fatalf("expected ConfigEvent with pxPerDp<=0 & hwnd==0 not to overwrite restoreW/H, got %vx%v", a.restoreW, a.restoreH)
	}

	// 3. ConfigEvent while in Fullscreen (including spurious Windowed ConfigEvent while prevMode==Fullscreen) must NOT overwrite restoreW/H.
	a.lastPxPerDp = 1.5
	a.winMode = app.Fullscreen
	a.handleConfigEvent(app.ConfigEvent{Config: app.Config{Mode: app.Windowed, Size: image.Pt(3840, 2160)}})
	if math.Abs(float64(a.restoreW-1120)) > 0.5 || math.Abs(float64(a.restoreH-740)) > 0.5 {
		t.Fatalf("expected transition out of Fullscreen not to overwrite restoreW/H, got %vx%v", a.restoreW, a.restoreH)
	}

	// 4. toggleFullscreen exiting to Windowed calls Windowed.Option() WITHOUT app.Size(...) so os_windows.go restores savedRect directly.
	var calls []app.Config
	a2 := newHeadlessTestApp()
	a2.restoreW = unit.Dp(1200)
	a2.restoreH = unit.Dp(800)
	a2.winMode = app.Windowed
	a2.winOptionHook = func(opts ...app.Option) {
		var cnf app.Config
		for _, o := range opts {
			o(unit.Metric{PxPerDp: 1.5, PxPerSp: 1.5}, &cnf)
		}
		calls = append(calls, cnf)
	}

	a2.toggleFullscreen() // Windowed -> Fullscreen
	a2.toggleFullscreen() // Fullscreen -> Windowed
	if len(calls) != 2 {
		t.Fatalf("expected 2 winOptionHook calls, got %d", len(calls))
	}
	if calls[0].Mode != app.Fullscreen {
		t.Fatalf("expected enter fullscreen Mode=Fullscreen, got %v", calls[0].Mode)
	}
	if calls[1].Mode != app.Windowed || calls[1].Size != (image.Point{}) {
		t.Fatalf("expected exit fullscreen to pass Windowed.Option() without Size, got mode=%v size=%v", calls[1].Mode, calls[1].Size)
	}

	// Maximized -> Fullscreen -> Maximized
	calls = nil
	a2.winMode = app.Maximized
	a2.toggleFullscreen()
	a2.toggleFullscreen()
	if len(calls) != 2 || calls[1].Mode != app.Maximized {
		t.Fatalf("expected Maximized->Fullscreen->Maximized option, got %+v", calls)
	}
}

func TestNowPlayingLyricScrollResetOnTrackSwitch(t *testing.T) {
	a := newHeadlessTestApp()
	a.showNowPlaying = true
	a.npAnim = 1

	longLyrics := make([]protocol.LyricLine, 50)
	for i := range longLyrics {
		longLyrics[i] = protocol.LyricLine{StartMs: int64(i * 3000), Text: fmt.Sprintf("Long song line %d", i)}
	}
	a.snap.Current = &protocol.Track{ID: 101, Name: "Long Song", Artist: "A", DurationMs: 240000}
	a.snap.Lyrics = longLyrics
	a.snap.LyricsVer = 1
	a.snap.ActiveLine = 42

	var r input.Router
	now := time.Now()
	renderTestFrame(a, &r, now)
	if a.lyricList.List.Position.First < 30 {
		t.Fatalf("expected long track at ActiveLine=42 to be scrolled down, got First=%d", a.lyricList.List.Position.First)
	}

	// Simulate manual scroll and active spring right before track switches.
	a.manualScrollAt = now
	a.lyricScrollOffsetPx = 28
	a.lyricSpringActive = true

	// Switch to a short track in instrumental intro (ActiveLine == -1).
	shortLyrics := make([]protocol.LyricLine, 8)
	for i := range shortLyrics {
		shortLyrics[i] = protocol.LyricLine{StartMs: int64((i + 1) * 4000), Text: fmt.Sprintf("Short song line %d", i)}
	}
	a.snap.Current = &protocol.Track{ID: 102, Name: "Short Intro Song", Artist: "B", DurationMs: 160000}
	a.snap.Lyrics = shortLyrics
	a.snap.LyricsVer = 2
	a.snap.ActiveLine = -1

	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.lyricList.List.Position.First != 0 || a.lyricList.List.Position.Offset != 0 {
		t.Fatalf("expected intro track switch to reset lyric scroll to First=0 Offset=0, got %+v", a.lyricList.List.Position)
	}
	if !a.manualScrollAt.IsZero() || a.lyricScrollOffsetPx != 0 || a.lyricSpringActive {
		t.Fatalf("expected track switch to clear manualScrollAt, lyricScrollOffsetPx, and lyricSpringActive, got manual=%v off=%v spring=%v", a.manualScrollAt, a.lyricScrollOffsetPx, a.lyricSpringActive)
	}
	if a.lastLyricTrackID != 102 || a.lastLyricVer != 2 || a.lastLyricLine != -1 {
		t.Fatalf("unexpected lyric tracking state: id=%d ver=%d line=%d", a.lastLyricTrackID, a.lastLyricVer, a.lastLyricLine)
	}

	// Next idle frame must stay at First=0 without mistaking reset for manual scroll.
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.lyricList.List.Position.First != 0 || !a.manualScrollAt.IsZero() {
		t.Fatalf("expected second frame on intro track to stay at First=0 with zero manualScrollAt, got pos=%+v manual=%v", a.lyricList.List.Position, a.manualScrollAt)
	}

	// Switch to a track mid-playback (ActiveLine == 12) -> jumps directly to First=11.
	midLyrics := make([]protocol.LyricLine, 30)
	for i := range midLyrics {
		midLyrics[i] = protocol.LyricLine{StartMs: int64(i * 3000), Text: fmt.Sprintf("Mid song line %d", i)}
	}
	a.snap.Current = &protocol.Track{ID: 103, Name: "Mid Song", Artist: "C", DurationMs: 200000}
	a.snap.Lyrics = midLyrics
	a.snap.LyricsVer = 3
	a.snap.ActiveLine = 12
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.lyricList.List.Position.First != 11 || a.lyricList.List.Position.Offset != 0 {
		t.Fatalf("expected mid-song switch (ActiveLine=12) to jump to First=11 Offset=0, got %+v", a.lyricList.List.Position)
	}
}

func TestHorizontalVolumePopoverInteractionAndBounds(t *testing.T) {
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
	a.showNowPlaying = true
	a.npAnim = 1
	a.snap.Volume = 0.50
	a.volFloat.Value = 0.50

	var r input.Router
	now := time.Now()
	drawTransport := func(t time.Time, bottomSpacePx int) {
		a.npBottomSpacePx = bottomSpacePx
		var ops op.Ops
		v := a.snapshotView()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Now:         t,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(360, 200)),
		}
		tOff := op.Offset(image.Pt(0, 60)).Push(gtx.Ops)
		cGtx := gtx
		cGtx.Constraints = layout.Exact(image.Pt(360, 46))
		a.layoutNpTransport(cGtx, v, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, color.NRGBA{R: 200, G: 200, B: 200, A: 200}, color.NRGBA{R: 255, G: 255, B: 255, A: 30}, 360)
		tOff.Pop()
		r.Frame(&ops)
	}

	// Open downward when npBottomSpacePx >= 46dp.
	a.npVolHovered = true
	a.npVolPopoverAnim = 1
	drawTransport(now, 64)
	if !a.lastVolPopDown || a.lastVolPopY <= 0 {
		t.Fatalf("expected downward capsule when npBottomSpacePx=64 >= 46, got down=%v y=%d", a.lastVolPopDown, a.lastVolPopY)
	}

	// Locate btnNpMute X bounds via pointer scan on y=75.
	minX, maxX := -1, -1
	for x := 0; x < 360; x++ {
		now = now.Add(time.Millisecond)
		r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(x)+0.5, 75), PointerID: 1})
		drawTransport(now, 64)
		if a.btnNpMute.Hovered() {
			if minX < 0 {
				minX = x
			}
			maxX = x + 1
		}
	}
	if minX < 0 {
		t.Fatalf("failed to locate btnNpMute hit box")
	}

	// Capsule is right-aligned to btnNpMute: X in [minX+lastVolPopX .. minX+lastVolPopX+172], Y in [60+lastVolPopY .. 60+lastVolPopY+38].
	popLeft := float32(minX + a.lastVolPopX)
	popMidY := float32(60 + a.lastVolPopY + a.lastVolPopHeight/2)
	if popLeft < 0 {
		t.Fatalf("expected capsule left edge >= 0 inside left bounds, got %.1f", popLeft)
	}
	if int(popLeft)+a.lastVolPopWidth != maxX {
		t.Fatalf("expected capsule right edge %d == btnNpMute maxX %d", int(popLeft)+a.lastVolPopWidth, maxX)
	}

	// Move pointer over the slider on the left side of the capsule -> keeps npVolPopupHovered=true and drag updates volume.
	sliderStartX := popLeft + 17 // padLeft(12) + pad(5)
	sliderEndX := sliderStartX + 98 // 172 - 12 - 10 - 8 - 34 - 10 = 98
	midSliderX := (sliderStartX + sliderEndX) * 0.5
	now = now.Add(16 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(midSliderX, popMidY), PointerID: 1})
	drawTransport(now, 64)
	if !a.npVolPopupHovered {
		t.Fatalf("expected hovering over horizontal volume slider to keep npVolPopupHovered=true")
	}

	// Press at ~75% along slider, then wheel up -> updates volFloat.Value and dispatches volume control.
	pressX := sliderStartX + (sliderEndX-sliderStartX)*0.75
	now = now.Add(16 * time.Millisecond)
	r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(pressX, popMidY), PointerID: 1},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(pressX, popMidY), PointerID: 1},
	)
	drawTransport(now, 64)
	if math.Abs(float64(a.volFloat.Value)-0.75) > 0.06 {
		t.Fatalf("expected horizontal slider click at 75%% to set volume ~0.75, got %.3f", a.volFloat.Value)
	}
	select {
	case vGot := <-volCh:
		if math.Abs(vGot-0.75) > 0.06 {
			t.Fatalf("expected sent volume ~0.75, got %.3f", vGot)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for horizontal slider volume IPC")
	}

	beforeWheel := float64(a.volFloat.Value)
	now = now.Add(16 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(midSliderX, popMidY), Scroll: f32.Pt(0, -120), PointerID: 1})
	drawTransport(now, 64)
	if float64(a.volFloat.Value) <= beforeWheel+0.02 {
		t.Fatalf("expected wheel up on horizontal volume capsule to increase volume from %.3f, got %.3f", beforeWheel, a.volFloat.Value)
	}

	// Verify flip upward when npBottomSpacePx == 45 (< 46dp).
	now = now.Add(16 * time.Millisecond)
	drawTransport(now, 45)
	if a.lastVolPopDown || a.lastVolPopY >= 0 {
		t.Fatalf("expected npBottomSpacePx=45 (<46) to flip upward, got down=%v y=%d", a.lastVolPopDown, a.lastVolPopY)
	}
}

func TestPadTouchVolumePopoverOpenSlideAndMute(t *testing.T) {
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
	a.showNowPlaying = true
	a.npAnim = 1
	a.snap.Volume = 0.50
	a.volFloat.Value = 0.50

	var r input.Router
	now := time.Now()
	drawTransport := func(t time.Time, bottomSpacePx int) {
		a.npBottomSpacePx = bottomSpacePx
		var ops op.Ops
		v := a.snapshotView()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Now:         t,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(360, 200)),
		}
		tOff := op.Offset(image.Pt(0, 60)).Push(gtx.Ops)
		cGtx := gtx
		cGtx.Constraints = layout.Exact(image.Pt(360, 46))
		a.layoutNpTransport(cGtx, v, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, color.NRGBA{R: 200, G: 200, B: 200, A: 200}, color.NRGBA{R: 255, G: 255, B: 255, A: 30}, 360)
		tOff.Pop()
		r.Frame(&ops)
	}

	// Discover btnNpMute bounds using Mouse move, then reset hover state completely.
	drawTransport(now, 64)
	minX, maxX := -1, -1
	for x := 0; x < 360; x++ {
		now = now.Add(time.Millisecond)
		r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(x)+0.5, 75), PointerID: 1})
		drawTransport(now, 64)
		if a.btnNpMute.Hovered() {
			if minX < 0 {
				minX = x
			}
			maxX = x + 1
		}
	}
	if minX < 0 {
		t.Fatalf("failed to locate btnNpMute hit box")
	}
	muteX := float32(minX+maxX) * 0.5

	// Clear pointer hover & wait past hover linger so capsule starts closed.
	r.Queue(pointer.Event{Kind: pointer.Leave, Source: pointer.Mouse, Position: f32.Pt(0, 0), PointerID: 1})
	now = now.Add(2 * time.Second)
	for i := 0; i < 40; i++ {
		now = now.Add(16 * time.Millisecond)
		drawTransport(now, 64)
	}
	if a.npVolOpen || a.npVolPopoverAnim >= 0.02 {
		t.Fatalf("expected closed volume capsule before touch, got open=%v anim=%.3f", a.npVolOpen, a.npVolPopoverAnim)
	}

	// 1st touch tap (separate Press and Release frames, matching Android touch): must open capsule without muting.
	now = now.Add(16 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Touch, Buttons: pointer.ButtonPrimary, Position: f32.Pt(muteX, 75), PointerID: 7})
	drawTransport(now, 64)
	now = now.Add(30 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Touch, Position: f32.Pt(muteX, 75), PointerID: 7})
	drawTransport(now, 64)
	if !a.npVolOpen {
		t.Fatalf("expected 1st touch tap on btnNpMute to open volume capsule")
	}
	if math.Abs(float64(a.volFloat.Value)-0.50) > 0.01 {
		t.Fatalf("expected 1st touch tap NOT to mute (vol=0.50), got %.3f", a.volFloat.Value)
	}
	select {
	case vGot := <-volCh:
		t.Fatalf("expected 1st touch tap not to dispatch mute IPC, got %.3f", vGot)
	default:
	}

	// Advance past desktop hover timeout (1000ms > 260ms) while letting animation settle to 1.0: capsule must stay open!
	for i := 0; i < 20; i++ {
		now = now.Add(50 * time.Millisecond)
		drawTransport(now, 64)
	}
	if !a.npVolOpen || a.npVolPopoverAnim < 0.9 {
		t.Fatalf("expected touch-opened capsule to stay open at 1000ms, got open=%v anim=%.3f", a.npVolOpen, a.npVolPopoverAnim)
	}

	// Touch press + drag + release on slider at ~80% -> updates volume and keeps capsule open.
	popLeft := float32(minX + a.lastVolPopX)
	popMidY := float32(60 + a.lastVolPopY + a.lastVolPopHeight/2)
	sliderStartX := popLeft + 17
	sliderEndX := sliderStartX + 98
	targetX := sliderStartX + (sliderEndX-sliderStartX)*0.80

	now = now.Add(16 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Touch, Buttons: pointer.ButtonPrimary, Position: f32.Pt(sliderStartX+20, popMidY), PointerID: 8})
	drawTransport(now, 64)
	now = now.Add(70 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Touch, Buttons: pointer.ButtonPrimary, Position: f32.Pt(targetX, popMidY), PointerID: 8})
	drawTransport(now, 64)
	now = now.Add(30 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Touch, Position: f32.Pt(targetX, popMidY), PointerID: 8})
	drawTransport(now, 64)

	if math.Abs(float64(a.volFloat.Value)-0.80) > 0.06 {
		t.Fatalf("expected touch slider drag to 80%% -> ~0.80, got %.3f", a.volFloat.Value)
	}
	waitVol := func(want, tol float64, desc string) {
		t.Helper()
		deadline := time.NewTimer(time.Second)
		defer deadline.Stop()
		last := math.NaN()
		for {
			select {
			case vGot := <-volCh:
				last = vGot
				if math.Abs(vGot-want) <= tol {
					return
				}
			case <-deadline.C:
				t.Fatalf("%s: timed out waiting for volume %.2f±%.2f (last=%.3f)", desc, want, tol, last)
			}
		}
	}
	waitVol(0.80, 0.06, "touch slider drag")

	now = now.Add(1000 * time.Millisecond)
	drawTransport(now, 64)
	if !a.npVolOpen {
		t.Fatalf("expected capsule to remain open 1s after touch release")
	}

	// 2nd touch tap on btnNpMute while capsule is already open -> toggles mute to 0.0.
	now = now.Add(16 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Touch, Buttons: pointer.ButtonPrimary, Position: f32.Pt(muteX, 75), PointerID: 9})
	drawTransport(now, 64)
	now = now.Add(30 * time.Millisecond)
	r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Touch, Position: f32.Pt(muteX, 75), PointerID: 9})
	drawTransport(now, 64)

	if a.volFloat.Value > 0.01 {
		t.Fatalf("expected 2nd touch tap on btnNpMute while open to mute volume, got %.3f", a.volFloat.Value)
	}
	waitVol(0.0, 0.01, "2nd touch tap mute")
}

func TestLoudnessNormAndToggleLyricHotkeySettings(t *testing.T) {
	// 1. shouldInvalidateSnapshot must detect LoudnessNorm toggles.
	base := protocol.PlayerSnapshot{Playing: true, LoudnessNorm: false}
	next := base
	next.LoudnessNorm = true
	if !shouldInvalidateSnapshot(base, next, app.Windowed, false, 0, 0) {
		t.Fatalf("expected LoudnessNorm change to trigger snapshot invalidation")
	}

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

	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")
	a.navHistory = []navEntry{{kind: routeSettings}}
	a.navIdx = 0
	a.snap.Hotkeys.ToggleLyric = config.HotkeyBinding{Modifiers: config.ModControl | config.ModAlt, VK: 'D', Label: "Ctrl+Alt+D"}

	var r input.Router
	now := time.Now()
	// Scroll to Audio card (index 4) and click 响度均衡 开启 / 关闭.
	a.settingsList.List.Position = layout.Position{First: 4, Offset: 0}
	renderTestFrame(a, &r, now)
	if a.widgetAnims[&a.btnLoudnessNormOn] == nil || a.widgetAnims[&a.btnLoudnessNormOff] == nil {
		t.Fatalf("expected 响度均衡 segmented buttons to be laid out in audio settings card")
	}
	a.btnLoudnessNormOn.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	crOn := waitCtrl("set_loudness_norm")
	if crOn.LoudnessNorm == nil || !*crOn.LoudnessNorm {
		t.Fatalf("expected set_loudness_norm LoudnessNorm=true, got %+v", crOn)
	}

	a.snap.LoudnessNorm = true
	a.btnLoudnessNormOff.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	crOff := waitCtrl("set_loudness_norm")
	if crOff.LoudnessNorm == nil || *crOff.LoudnessNorm {
		t.Fatalf("expected set_loudness_norm LoudnessNorm=false, got %+v", crOff)
	}

	// Scroll to Hotkeys card (index 7) and verify 6th hotkey slot (toggle_lyric) records & sends set_hotkey.
	a.settingsList.List.Position = layout.Position{First: 7, Offset: 0}
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.widgetAnims[&a.hotkeyClicks[5]] == nil {
		t.Fatalf("expected 6th hotkey slot (toggle_lyric) to be rendered in Hotkeys settings card")
	}
	a.hotkeyClicks[5].Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.recordingAction != "toggle_lyric" {
		t.Fatalf("expected clicking 6th hotkey button to start recordingAction=toggle_lyric, got %q", a.recordingAction)
	}
	_ = waitCtrl("suspend_hotkeys")
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)

	r.Queue(key.Event{Name: "D", Modifiers: key.ModCtrl | key.ModAlt, State: key.Press})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	hkReq := waitCtrl("set_hotkey")
	if hkReq.HotkeyAction != "toggle_lyric" || hkReq.Hotkey == nil || hkReq.Hotkey.VK != 'D' || hkReq.Hotkey.Modifiers != (config.ModControl|config.ModAlt) {
		t.Fatalf("unexpected toggle_lyric set_hotkey payload: %+v", hkReq)
	}
}

func TestEnterMiniModeAndOpenRouteSettings(t *testing.T) {
	// 1. CLI --route=settings parsing without touching test flags.
	if got := parseInitialRoute([]string{"-test.v=true", "-test.run=TestFoo"}); got != routeHome {
		t.Fatalf("expected default test args to resolve routeHome, got %v", got)
	}
	if got := parseInitialRoute([]string{"--route=settings"}); got != routeSettings {
		t.Fatalf("expected --route=settings to resolve routeSettings, got %v", got)
	}
	if got := parseInitialRoute([]string{"--route", "settings"}); got != routeSettings {
		t.Fatalf("expected --route settings to resolve routeSettings, got %v", got)
	}

	// 2. enterMiniMode(): restores fullscreen lyric if needed, sends enter_mini_mode synchronously, and closes UI.
	var mu sync.Mutex
	var reqs []protocol.ControlRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/control" && r.Method == http.MethodPost {
			var req protocol.ControlRequest
			if json.NewDecoder(r.Body).Decode(&req) == nil {
				mu.Lock()
				reqs = append(reqs, req)
				mu.Unlock()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")
	a.preFullscreenLyricSaved = true
	a.preFullscreenLyricEnabled = true
	a.preFullscreenLyricLocked = true

	var closed atomic.Bool
	a.winPerformHook = func(act system.Action) {
		if act == system.ActionClose {
			closed.Store(true)
		}
	}

	var r input.Router
	now := time.Now()
	renderTestFrame(a, &r, now)
	if platformShowDesktopWindowControls() {
		if a.widgetAnims[&a.btnTopMiniMode] == nil {
			t.Fatalf("expected btnTopMiniMode to render in top bar")
		}

		a.btnTopMiniMode.Click()
		now = now.Add(16 * time.Millisecond)
		renderTestFrame(a, &r, now)

		if !closed.Load() {
			t.Fatalf("expected clicking btnTopMiniMode to trigger system.ActionClose")
		}
		mu.Lock()
		gotReqs := append([]protocol.ControlRequest(nil), reqs...)
		mu.Unlock()
		if len(gotReqs) < 2 || gotReqs[0].Action != "lyric_enabled" || gotReqs[len(gotReqs)-1].Action != "enter_mini_mode" {
			t.Fatalf("expected lyric_enabled restore followed by enter_mini_mode, got %+v", gotReqs)
		}
	}

	// 3. OpenRouteSeq in applySnapshot navigates to settings and closes NowPlaying + QueueDrawer.
	a.showNowPlaying = true
	a.npAnim = 1
	a.queueOpen = true
	a.queueAnim = 1
	a.applySnapshot(protocol.PlayerSnapshot{OpenRoute: "settings", OpenRouteSeq: 1})
	if a.showNowPlaying {
		t.Fatalf("expected OpenRoute=settings snapshot to clear showNowPlaying")
	}
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.currentEntry().kind != routeSettings || a.showNowPlaying || a.queueOpen || a.lastOpenRouteSeq != 1 {
		t.Fatalf("expected OpenRouteSeq=1 to navigate to routeSettings and close overlays, got route=%v np=%v queue=%v seq=%d",
			a.currentEntry().kind, a.showNowPlaying, a.queueOpen, a.lastOpenRouteSeq)
	}

	// Re-delivering the same OpenRouteSeq=1 after navigating away must NOT re-jump to Settings.
	a.navigateTo(navEntry{kind: routeHome})
	a.applySnapshot(protocol.PlayerSnapshot{OpenRoute: "settings", OpenRouteSeq: 1})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.currentEntry().kind != routeHome {
		t.Fatalf("expected unchanged OpenRouteSeq=1 not to re-navigate to settings, got %v", a.currentEntry().kind)
	}

	// Bumping OpenRouteSeq=2 even while Minimized queues navigation to Settings.
	a.winMode = app.Minimized
	a.showNowPlaying = true
	a.applySnapshot(protocol.PlayerSnapshot{OpenRoute: "settings", OpenRouteSeq: 2})
	a.winMode = app.Windowed
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.currentEntry().kind != routeSettings || a.lastOpenRouteSeq != 2 {
		t.Fatalf("expected OpenRouteSeq=2 to navigate to settings, got route=%v seq=%d", a.currentEntry().kind, a.lastOpenRouteSeq)
	}
}

func TestAutoLyricScrollNeverShowsScrollbarOrWakesFullscreenTopBar(t *testing.T) {
	a := newHeadlessTestApp()
	a.winMode = app.Fullscreen
	a.showNowPlaying = true
	a.npAnim = 1

	lyrics := make([]protocol.LyricLine, 24)
	for i := range lyrics {
		lyrics[i] = protocol.LyricLine{
			StartMs:     int64((i + 1) * 3000),
			Text:        fmt.Sprintf("Lyric line %d with enough text to test font size transition cleanly", i),
			Translation: fmt.Sprintf("Translation line %d", i),
		}
	}
	a.snap.Current = &protocol.Track{ID: 77, Name: "Auto Scroll Song", Artist: "Tester", DurationMs: 240000}
	a.snap.Lyrics = lyrics
	a.snap.LyricsVer = 1
	a.snap.ActiveLine = 0

	var r input.Router
	now := time.Now()
	a.lastPtrActivity = now
	renderTestFrame(a, &r, now)

	// Idle > 2.5s until fullscreen topbar chrome and lyric scrollbar are completely hidden.
	for i := 0; i < 65; i++ {
		now = now.Add(50 * time.Millisecond)
		renderTestFrame(a, &r, now)
	}
	if a.npChromeAlpha != 0 || a.lyricScrollAlpha != 0 {
		t.Fatalf("expected fullscreen chrome and lyric scrollbar hidden after >2.5s idle, got npChromeAlpha=%v lyricScrollAlpha=%v",
			a.npChromeAlpha, a.lyricScrollAlpha)
	}
	idlePtrAt := a.lastPtrActivity

	// Step ActiveLine across 0 -> 1 -> 2 -> 3 -> end and decay springs over 60+ frames.
	steps := []int{1, 2, 3, len(lyrics) - 2, len(lyrics) - 1}
	totalFrames := 0
	for _, line := range steps {
		a.snap.ActiveLine = line
		for f := 0; f < 45; f++ {
			now = now.Add(16 * time.Millisecond)
			renderTestFrame(a, &r, now)
			totalFrames++
			if a.lyricScrollAlpha != 0 || !a.lyricScrollShowAt.IsZero() {
				t.Fatalf("step ActiveLine=%d frame=%d: auto lyric scroll falsely showed scrollbar (alpha=%v showAt=%v)",
					line, f, a.lyricScrollAlpha, a.lyricScrollShowAt)
			}
			if !a.lastPtrActivity.Equal(idlePtrAt) || a.npChromeAlpha > 0.02 {
				t.Fatalf("step ActiveLine=%d frame=%d: auto lyric scroll falsely woke fullscreen chrome (ptrAt=%v want=%v npChromeAlpha=%v)",
					line, f, a.lastPtrActivity, idlePtrAt, a.npChromeAlpha)
			}
			if !a.manualScrollAt.IsZero() {
				t.Fatalf("step ActiveLine=%d frame=%d: auto lyric scroll falsely set manualScrollAt=%v",
					line, f, a.manualScrollAt)
			}
		}
	}
	if totalFrames < 60 {
		t.Fatalf("expected >= 60 decay frames, ran %d", totalFrames)
	}
	if a.lyricSpringActive {
		t.Fatalf("expected lyricSpringActive to settle to false after decay frames")
	}

	// Send a real pointer.Scroll event over the right-column lyric list -> scrollbar MUST show,
	// auto-scroll MUST pause, and lastPtrActivity MUST update.
	posBeforeScroll := a.lyricList.List.Position
	r.Queue(pointer.Event{
		Kind:      pointer.Scroll,
		Source:    pointer.Mouse,
		Position:  f32.Pt(760, 380),
		Scroll:    f32.Pt(0, -120),
		PointerID: 1,
	})
	scrollTime := now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, scrollTime)
	if a.lyricScrollShowAt.IsZero() || a.lyricScrollAlpha <= 0 {
		t.Fatalf("expected real pointer.Scroll over lyric list to show scrollbar, got showAt=%v alpha=%v",
			a.lyricScrollShowAt, a.lyricScrollAlpha)
	}
	if !a.lastPtrActivity.Equal(scrollTime) {
		t.Fatalf("expected real pointer.Scroll to update lastPtrActivity to %v, got %v", scrollTime, a.lastPtrActivity)
	}
	if a.manualScrollAt.IsZero() {
		t.Fatalf("expected real pointer.Scroll to set manualScrollAt")
	}
	posAfterScroll := a.lyricList.List.Position
	if posAfterScroll == posBeforeScroll {
		t.Fatalf("expected real pointer.Scroll to move lyricList position from %+v", posBeforeScroll)
	}

	// Next frame wakes fullscreen chrome and pauses lyric auto-scroll despite ActiveLine changing.
	a.snap.ActiveLine = 2
	now = scrollTime.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.npChromeAlpha <= 0.02 {
		t.Fatalf("expected real pointer.Scroll to wake fullscreen chrome on next frame, got npChromeAlpha=%v", a.npChromeAlpha)
	}
	if a.lyricList.List.Position.First != posAfterScroll.First || a.lyricList.List.Position.Offset != posAfterScroll.Offset {
		t.Fatalf("expected auto-scroll to stay paused during manual scroll window, pos changed from %+v to %+v",
			posAfterScroll, a.lyricList.List.Position)
	}
}

func TestCloudDiskSearchFilterShortcutsAndAutoLoad(t *testing.T) {
	var (
		reqCh      = make(chan protocol.ControlRequest, 8)
		cloudMu    sync.Mutex
		cloudCalls int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/control":
			var cr protocol.ControlRequest
			_ = json.NewDecoder(r.Body).Decode(&cr)
			reqCh <- cr
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case "/api/cloud":
			offset := r.URL.Query().Get("offset")
			cloudMu.Lock()
			cloudCalls++
			cloudMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if offset == "" || offset == "0" {
				_ = json.NewEncoder(w).Encode(protocol.CloudResponse{
					Total:   3,
					HasMore: true,
					Tracks: []protocol.Track{
						{ID: 301, Name: "晴天", Artist: "周杰伦", Album: "叶惠美", FileName: "JayChou - SunnyDay.flac", IsCloud: true},
						{ID: 302, Name: "蓝色唱片机", Artist: "Tizzy Bac", Album: "如果看见地狱", FileName: "TizzyBac.mp3", IsCloud: true},
					},
				})
			} else {
				_ = json.NewEncoder(w).Encode(protocol.CloudResponse{
					Total:   3,
					HasMore: false,
					Tracks: []protocol.Track{
						{ID: 303, Name: "富士山下", Artist: "陈奕迅", Album: "What's Going On", FileName: "Eason_Fuji.flac", IsCloud: true},
					},
				})
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	a := newHeadlessTestApp()
	a.client = protocol.NewClient(strings.TrimPrefix(srv.URL, "http://"), "test")
	a.snap.User = &protocol.UserProfile{UserID: 99, Nickname: "CloudTester"}
	a.navHistory = []navEntry{{kind: routeCloud}}
	a.navIdx = 0

	// Auto-pagination loads page 1 + page 2 (all 3 tracks).
	a.loadCloud(true)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		done := a.cloudLoaded && !a.cloudLoading && len(a.cloudTracks) == 3 && !a.cloudHasMore
		a.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cloudMu.Lock()
	calls := cloudCalls
	cloudMu.Unlock()
	if calls != 2 || len(a.cloudTracks) != 3 || a.cloudHasMore {
		t.Fatalf("expected auto-pagination to load 2 pages (3 tracks), got calls=%d len=%d hasMore=%v", calls, len(a.cloudTracks), a.cloudHasMore)
	}

	var r input.Router
	now := time.Now()
	renderTestFrame(a, &r, now)
	if len(a.cloudRowState) != 3 {
		t.Fatalf("expected 3 rendered cloud rows initially, got %d", len(a.cloudRowState))
	}

	// Ctrl+F focuses cloudSearchEditor on routeCloud.
	r.Queue(key.Event{Name: "F", Modifiers: key.ModCtrl, State: key.Press})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)

	// Search by pinyin initials ("qt"), full pinyin ("qingtian"), and FileName ("Eason_Fuji").
	a.cloudSearchEditor.SetText("qt")
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if len(a.cloudRowState) != 1 || a.cloudSearchQuery != "qt" {
		t.Fatalf("expected 1 row for cloud pinyin initials 'qt', got %d (query=%q)", len(a.cloudRowState), a.cloudSearchQuery)
	}

	a.cloudSearchEditor.SetText("Eason_Fuji")
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if len(a.cloudRowState) != 1 {
		t.Fatalf("expected 1 row matching uploaded FileName 'Eason_Fuji', got %d", len(a.cloudRowState))
	}

	// Clicking filtered row plays the filtered subset ([303]) at Index=0 (matching playlist search behavior).
	a.cloudRowState[0].playBtn.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	select {
	case cr := <-reqCh:
		if cr.Action != "play_queue" || len(cr.Queue) != 1 || cr.Index != 0 || cr.Queue[0].ID != 303 {
			t.Fatalf("expected filtered cloud click to play [303] at idx=0, got len=%d idx=%d queue=%+v", len(cr.Queue), cr.Index, cr.Queue)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for filtered cloud playBtn play_queue")
	}

	// Header "播放全部" while filtered plays the filtered subset ([303]).
	a.btnCloudPlayAll.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	select {
	case cr := <-reqCh:
		if cr.Action != "play_queue" || len(cr.Queue) != 1 || cr.Queue[0].ID != 303 || cr.Index != -1 {
			t.Fatalf("expected PlayAll while filtered to play [303] Index=-1, got len=%d idx=%d queue=%+v", len(cr.Queue), cr.Index, cr.Queue)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for cloud PlayAll request")
	}

	// Clear button clears cloudSearchEditor & restores all 3 rows.
	a.btnCloudSearchClear.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.cloudSearchQuery != "" || a.cloudSearchEditor.Text() != "" || len(a.cloudRowState) != 3 {
		t.Fatalf("expected Clear button to restore all 3 cloud rows, got query=%q rows=%d", a.cloudSearchQuery, len(a.cloudRowState))
	}

	// Focus + Esc clears cloudSearchEditor.
	r.Queue(key.Event{Name: "F", Modifiers: key.ModCtrl, State: key.Press})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	a.cloudSearchEditor.SetText("tizzy")
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.cloudSearchQuery != "" || a.cloudSearchEditor.Text() != "" {
		t.Fatalf("expected Esc to clear cloudSearchQuery, got %q", a.cloudSearchQuery)
	}

	// Locate current clears active filter.
	a.snap.Current = &a.cloudTracks[1]
	a.cloudSearchEditor.SetText("Eason")
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	a.btnCloudLocate.Click()
	now = now.Add(16 * time.Millisecond)
	renderTestFrame(a, &r, now)
	if a.cloudSearchQuery != "" || a.cloudSearchEditor.Text() != "" {
		t.Fatalf("expected Locate button to clear cloudSearchQuery, got %q", a.cloudSearchQuery)
	}
}
