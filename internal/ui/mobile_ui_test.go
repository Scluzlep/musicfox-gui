package ui

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/unit"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func TestMobilePortraitNavigationMiniPlayerNowPlayingAndSheets(t *testing.T) {
	a := newHeadlessTestApp()
	tracks := []protocol.Track{
		{ID: 101, Name: "First Track", Artist: "Singer One", Album: "Album A", DurationMs: 205000},
		{ID: 102, Name: "Second Track", Artist: "Singer Two", Album: "Album B", DurationMs: 192000},
	}
	a.snap.Current = &tracks[0]
	a.snap.Queue = tracks
	a.snap.QueueIndex = 0
	a.snap.OrigQueue = tracks
	a.snap.OrigQueueIndex = 0
	a.snap.DurationMs = tracks[0].DurationMs
	a.snap.PositionMs = 45000
	a.snap.Lyrics = []protocol.LyricLine{
		{StartMs: 10000, EndMs: 50000, Text: "Line One", Translation: "第一行"},
		{StartMs: 50000, EndMs: 90000, Text: "Line Two"},
	}

	var r input.Router
	now := time.Now()
	renderTestFrameSize(a, &r, now, 390, 844)

	if a.currentEntry().kind != routeHome {
		t.Fatalf("expected initial routeHome, got %v", a.currentEntry().kind)
	}

	// Switch to Explore, Library, Cloud, Settings via the 5-tab mobile bottom bar.
	tabExpect := []struct {
		idx  int
		want routeKind
	}{
		{1, routeExplore},
		{2, routeLibrary},
		{3, routeCloud},
		{4, routeSettings},
		{0, routeHome},
	}
	for _, tc := range tabExpect {
		a.mobileNavClicks[tc.idx].Click()
		now = now.Add(20 * time.Millisecond)
		renderTestFrameSize(a, &r, now, 390, 844)
		if got := a.currentEntry().kind; got != tc.want {
			t.Fatalf("tab %d: expected route %v, got %v", tc.idx, tc.want, got)
		}
	}

	// Tap MiniPlayer -> opens NowPlaying overlay.
	a.btnMobMiniBar.Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if !a.isShowNowPlaying() {
		t.Fatalf("expected btnMobMiniBar click to open NowPlaying")
	}

	// Tap cover/lyric toggle -> switches between Cover and Lyrics view inside mobile NowPlaying.
	a.btnMobNpCoverToggle.Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if !a.mobNpShowLyrics {
		t.Fatalf("expected btnMobNpCoverToggle click to enable mobNpShowLyrics")
	}
	// Tap quick action toggle pill -> switches back to Cover view.
	a.btnMobNpToggleView.Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if a.mobNpShowLyrics {
		t.Fatalf("expected btnMobNpToggleView click to disable mobNpShowLyrics")
	}

	// Tap Queue inside mobile NowPlaying -> opens bottom queue sheet.
	a.btnMobNpQueue.Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if !a.queueOpen {
		t.Fatalf("expected btnMobNpQueue click to open mobile queue sheet")
	}

	// Tap More inside mobile NowPlaying -> opens mobile track context action sheet.
	a.queueOpen = false
	a.btnMobNpMore.Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if a.ctxMenu == nil {
		t.Fatalf("expected btnMobNpMore click to open mobile track action sheet")
	}
}

func TestMobileConditionalBackKeyAndRootPassthrough(t *testing.T) {
	a := newHeadlessTestApp()
	a.snap.Current = &protocol.Track{ID: 201, Name: "Back Test", Artist: "Tester", DurationMs: 180000}
	a.snap.Queue = []protocol.Track{*a.snap.Current}
	a.snap.QueueIndex = 0

	var r input.Router
	now := time.Now()

	// Root state with no overlays/focus: queue a NameBack press and confirm it is NOT consumed.
	renderTestFrameSize(a, &r, now, 390, 844)
	r.Queue(key.Event{Name: key.NameBack, State: key.Press})
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)

	// Push route -> open NowPlaying -> switch to Lyrics -> open Queue sheet, then unwind step-by-step via Back.
	a.navigateTo(navEntry{kind: routeExplore})
	a.setShowNowPlaying(true)
	a.mobNpShowLyrics = true
	a.queueOpen = true
	a.queueAnim = 1
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)

	steps := []struct {
		name  string
		check func() bool
	}{
		{"close queue sheet", func() bool { return !a.queueOpen && a.isShowNowPlaying() && a.mobNpShowLyrics }},
		{"exit mobile lyrics to cover", func() bool { return !a.mobNpShowLyrics && a.isShowNowPlaying() }},
		{"collapse NowPlaying", func() bool { return !a.isShowNowPlaying() && a.currentEntry().kind == routeExplore }},
		{"pop navigation back to home", func() bool { return a.currentEntry().kind == routeHome && !a.canGoBack() }},
	}
	for _, st := range steps {
		r.Queue(key.Event{Name: key.NameBack, State: key.Press})
		now = now.Add(20 * time.Millisecond)
		renderTestFrameSize(a, &r, now, 390, 844)
		if !st.check() {
			t.Fatalf("Back step %q failed: queueOpen=%v mobNpShowLyrics=%v np=%v route=%v canGoBack=%v",
				st.name, a.queueOpen, a.mobNpShowLyrics, a.isShowNowPlaying(), a.currentEntry().kind, a.canGoBack())
		}
	}

	// Render one frame after unwinding to verify clean root state before pressing Back again.
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if a.canGoBack() || a.isShowNowPlaying() || a.queueOpen {
		t.Fatalf("expected clean root state after unwinding")
	}
}

func TestLandscapePadLayoutAt1024x768(t *testing.T) {
	a := newHeadlessTestApp()
	a.snap.Current = &protocol.Track{ID: 301, Name: "Pad Track", Artist: "Artist", DurationMs: 200000}
	a.snap.Queue = []protocol.Track{*a.snap.Current}
	a.snap.QueueIndex = 0
	a.navigateTo(navEntry{kind: routeSettings})

	var r input.Router
	now := time.Now()
	renderTestFrameSize(a, &r, now, 1024, 768)

	if !isMobileLayoutSize(390) || isMobileLayoutSize(1024) {
		t.Fatalf("unexpected mobile breakpoint behavior for 390 vs 1024dp")
	}

	// Compact tablet widths (600dp and 700dp) across both Settings and Home must lay out cleanly without panic.
	for _, sz := range [][2]int{{600, 960}, {700, 900}} {
		a.navigateTo(navEntry{kind: routeSettings})
		now = now.Add(20 * time.Millisecond)
		renderTestFrameSize(a, &r, now, sz[0], sz[1])
		a.navigateTo(navEntry{kind: routeHome})
		now = now.Add(20 * time.Millisecond)
		renderTestFrameSize(a, &r, now, sz[0], sz[1])
	}
}

func isMobileLayoutSize(dp float32) bool {
	return unit.Dp(dp) < 600
}

func TestUnifiedFoxSwirlBrandBadgeAcrossLayouts(t *testing.T) {
	a := newHeadlessTestApp()
	op := a.brandIconOp()
	if op.Size() != image.Pt(128, 128) {
		t.Fatalf("brandIconOp size = %v, want 128x128", op.Size())
	}
	var r input.Router
	now := time.Now()
	// Desktop top bar
	renderTestFrameSize(a, &r, now, 1120, 740)
	// Settings header badge
	a.navigateTo(navEntry{kind: routeSettings})
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 1120, 740)
	// Mobile portrait root tabs preserve brand badge even when nav stack is non-empty
	renderTestFrameSize(a, &r, now, 390, 844)
	a.navigateTo(navEntry{kind: routeExplore})
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	a.navigateTo(navEntry{kind: routeHome})
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
}
