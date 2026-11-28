package ui

import (
	"fmt"
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func newHeadlessTestApp() *App {
	a := &App{
		th:              NewTheme(),
		icons:           NewIcons(),
		client:          protocol.NewClient("127.0.0.1:0", "test"),
		covers:          NewCoverManager(func() {}),
		navHistory:      []navEntry{{kind: routeHome}},
		routeAnim:       1,
		uiAnimTime:      time.Now(),
		lastAnimTime:    time.Now(),
		restoreW:        unit.Dp(1120),
		restoreH:        unit.Dp(740),
		lastPxPerDp:     1,
		likedLoaded:      true,
		playlistsLoaded:  true,
		homeLoaded:       true,
		exploreCategory:  "全部",
		exploreLoadedCat: "全部",
		explorePlaylists: []protocol.Playlist{{ID: 99, Name: "Test"}},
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
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Source:      r.Source(),
		Now:         now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1120, 740)),
	}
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
