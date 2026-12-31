//go:build windows

package win32

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

func TestManagerLyricClickToLockAndDragThreshold(t *testing.T) {
	m := &Manager{}

	// 1. Click without movement -> triggers lock, does NOT save position.
	m.beginLyricDrag(point{X: 200, Y: 100}, 0, 150, 80, 900)
	if m.shouldMoveLyricDrag(point{X: 200, Y: 100}, 1.0) {
		t.Fatal("expected zero movement not to exceed drag threshold")
	}
	lock, save := m.endLyricDrag()
	if !lock || save {
		t.Fatalf("expected click-to-lock (lock=true, save=false), got lock=%v save=%v", lock, save)
	}

	// 2. Micro-jitter within 4*dpi threshold (4px at 1.0x, 6px at 1.5x) -> still click-to-lock.
	m.beginLyricDrag(point{X: 200, Y: 100}, 0, 150, 80, 900)
	if m.shouldMoveLyricDrag(point{X: 204, Y: 96}, 1.0) {
		t.Fatal("expected 4px jitter at 1.0 DPI not to trigger drag")
	}
	lock, save = m.endLyricDrag()
	if !lock || save {
		t.Fatalf("expected jitter within threshold to lock, got lock=%v save=%v", lock, save)
	}

	m.beginLyricDrag(point{X: 200, Y: 100}, 0, 150, 80, 900)
	if m.shouldMoveLyricDrag(point{X: 206, Y: 105}, 1.5) {
		t.Fatal("expected 6px jitter at 1.5 DPI not to trigger drag")
	}
	lock, save = m.endLyricDrag()
	if !lock || save {
		t.Fatalf("expected 6px jitter at 1.5 DPI to lock, got lock=%v save=%v", lock, save)
	}

	// 3. Movement beyond 4*dpi -> dragMoved stays true even if cursor returns near origin.
	m.beginLyricDrag(point{X: 200, Y: 100}, 0, 150, 80, 900)
	if !m.shouldMoveLyricDrag(point{X: 207, Y: 100}, 1.5) {
		t.Fatal("expected 7px movement at 1.5 DPI to start drag")
	}
	if !m.shouldMoveLyricDrag(point{X: 200, Y: 100}, 1.5) {
		t.Fatal("expected dragMoved to remain sticky once started")
	}
	lock, save = m.endLyricDrag()
	if lock || !save {
		t.Fatalf("expected moved drag to save without locking (lock=false, save=true), got lock=%v save=%v", lock, save)
	}

	// 4. Edge resize always counts as dragMoved and never triggers lock.
	m.beginLyricDrag(point{X: 152, Y: 100}, -1, 150, 80, 900)
	if !m.shouldMoveLyricDrag(point{X: 152, Y: 100}, 1.0) {
		t.Fatal("expected edge resize to mark dragMoved immediately")
	}
	lock, save = m.endLyricDrag()
	if lock || !save {
		t.Fatalf("expected edge resize end (lock=false, save=true), got lock=%v save=%v", lock, save)
	}
}

func TestManagerUpdateShellStateCloneAndDedup(t *testing.T) {
	m := &Manager{}
	q := []MiniTrackItem{{ID: 1, Name: "Song A", Artist: "Artist A"}}
	st := ShellState{
		TrackID:    1,
		TrackName:  "Song A",
		Artist:     "Artist A",
		Volume:     0.65,
		PlayMode:   "loop",
		MiniMode:   true,
		Queue:      q,
		QueueIndex: 0,
	}
	m.UpdateShellState(st)
	q[0].Name = "Mutated"

	got := m.snapshotShellState()
	if len(got.Queue) != 1 || got.Queue[0].Name != "Song A" {
		t.Fatalf("expected cloned queue slice, got %+v", got.Queue)
	}
	if !shellStateEqual(got, ShellState{
		TrackID:    1,
		TrackName:  "Song A",
		Artist:     "Artist A",
		Volume:     0.65001,
		PlayMode:   "loop",
		MiniMode:   true,
		Queue:      []MiniTrackItem{{ID: 1, Name: "Song A", Artist: "Artist A"}},
		QueueIndex: 0,
	}) {
		t.Fatal("expected shellStateEqual to match equivalent states")
	}
	if shellStateEqual(got, ShellState{TrackID: 2}) {
		t.Fatal("expected shellStateEqual to detect TrackID difference")
	}
}

func TestManagerUpdateShellStateQueueVerReuseAndO1Equal(t *testing.T) {
	m := &Manager{}
	q1 := []MiniTrackItem{{ID: 1, Name: "A"}, {ID: 2, Name: "B"}}
	q2SameVer := []MiniTrackItem{{ID: 1, Name: "A"}, {ID: 2, Name: "B"}}
	st1 := ShellState{TrackID: 1, Playing: true, Queue: q1, QueueVer: 7, QueueIndex: 0}
	m.UpdateShellState(st1)
	m.mu.RLock()
	ptr1 := &m.shellState.Queue[0]
	m.mu.RUnlock()

	// Same QueueVer and length reuses existing owned queue slice.
	st2 := ShellState{TrackID: 1, Playing: false, Queue: q2SameVer, QueueVer: 7, QueueIndex: 0}
	m.UpdateShellState(st2)
	m.mu.RLock()
	ptr2 := &m.shellState.Queue[0]
	m.mu.RUnlock()
	if ptr2 != ptr1 {
		t.Fatal("expected Manager.UpdateShellState to reuse queue slice when QueueVer is unchanged")
	}

	// Bumped QueueVer clones a fresh queue slice.
	st3 := ShellState{TrackID: 1, Playing: false, Queue: q2SameVer, QueueVer: 8, QueueIndex: 0}
	m.UpdateShellState(st3)
	m.mu.RLock()
	ptr3 := &m.shellState.Queue[0]
	m.mu.RUnlock()
	if ptr3 == ptr1 {
		t.Fatal("expected Manager.UpdateShellState to clone new slice when QueueVer changes")
	}

	if !shellStateEqual(
		ShellState{Queue: q1, QueueVer: 7},
		ShellState{Queue: []MiniTrackItem{{ID: 99, Name: "IgnoredWhenVerMatches"}, {ID: 100}}, QueueVer: 7},
	) {
		t.Fatal("expected shellStateEqual to compare QueueVer in O(1) when both QueueVer != 0")
	}
	if shellStateEqual(
		ShellState{Queue: q1, QueueVer: 7},
		ShellState{Queue: q1, QueueVer: 8},
	) {
		t.Fatal("expected shellStateEqual to detect QueueVer mismatch")
	}
}

func TestManagerUpdateLyricPassesThroughForMiniModeWhenOverlayDisabled(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Lyric.Enabled = false

	ov := newLyricOverlay(0, cfg)
	defer ov.cleanup()
	ov.applyConfig(cfg)

	mw := newMiniWindow(0, cfg, ActionCallbacks{})
	defer mw.cleanup()
	mw.dpi = 1.0
	mw.layout = computeMiniLayout(1.0)
	mw.visible = true

	m := &Manager{
		cfg:     cfg,
		overlay: ov,
		mini:    mw,
	}

	st1 := OverlayState{Line1: "第一句歌词", Playing: true}
	// Disabled lyric overlay + MiniMode false -> rejected.
	m.mu.Lock()
	acceptOff := m.shouldAcceptLyricUpdateLocked(st1, 0)
	m.mu.Unlock()
	if acceptOff {
		t.Fatal("expected lyric update to be skipped when Lyric.Enabled=false, overlay hidden, and MiniMode=false")
	}

	// Pretend there was a prior stale post, then transition MiniMode false -> true.
	m.mu.Lock()
	m.lastPostValid = true
	m.lastPostLine1 = "第一句歌词"
	m.mu.Unlock()

	m.UpdateShellState(ShellState{MiniMode: true, Playing: true})
	m.mu.Lock()
	if m.lastPostValid {
		m.mu.Unlock()
		t.Fatal("expected MiniMode false->true transition to reset lastPostValid")
	}
	acceptMini := m.shouldAcceptLyricUpdateLocked(st1, 0)
	if acceptMini {
		m.recordLyricPostLocked(st1, 0)
	}
	m.state = st1
	m.mu.Unlock()
	if !acceptMini {
		t.Fatal("expected lyric update to be accepted when MiniMode=true even with Lyric.Enabled=false")
	}

	// Identical repeat is deduplicated; changed line is accepted.
	m.mu.Lock()
	acceptDup := m.shouldAcceptLyricUpdateLocked(st1, 0)
	st2 := OverlayState{Line1: "第二句歌词", Playing: true}
	acceptNext := m.shouldAcceptLyricUpdateLocked(st2, 0)
	m.state = st2
	m.mu.Unlock()
	if acceptDup {
		t.Fatal("expected identical OverlayState to be deduplicated")
	}
	if !acceptNext {
		t.Fatal("expected new lyric line to pass through while MiniMode=true")
	}

	// applyAppUpdateLyric updates miniWindow without rendering/showing disabled desktop overlay.
	m.applyAppUpdateLyric()
	if ov.isVisible() {
		t.Fatal("expected disabled desktop lyric overlay to remain hidden")
	}
	if mw.overlay.Line1 != "第二句歌词" {
		t.Fatalf("expected miniWindow overlay Line1 = %q, got %q", "第二句歌词", mw.overlay.Line1)
	}
}

func TestHotkeyToggleLyricDispatch(t *testing.T) {
	if hotkeyIDToggleLyric != 6 {
		t.Fatalf("hotkeyIDToggleLyric = %d, want 6", hotkeyIDToggleLyric)
	}
	called := make(chan struct{}, 1)
	hm := &hotkeyManager{
		cb: ActionCallbacks{
			OnToggleEnabled: func() {
				called <- struct{}{}
			},
		},
	}
	hm.handleHotKey(hotkeyIDToggleLyric)
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("expected hotkeyIDToggleLyric to invoke OnToggleEnabled")
	}
}

func TestDibSurfaceVectorsAndTextPremultiplied(t *testing.T) {
	var surf dibSurface
	var fonts uiFontSet
	defer surf.release()
	defer fonts.release()

	if !surf.ensureSize(320, 120) {
		t.Fatal("ensureSize failed")
	}
	fonts.ensure(1.25)
	surf.clear()

	surf.fillRoundedRect(image.Rect(0, 0, 320, 120), 10, color.NRGBA{R: 0x25, G: 0x27, B: 0x2C, A: 240})
	surf.strokeRoundedRect(image.Rect(0, 0, 320, 120), 10, 1.5, color.NRGBA{R: 0x38, G: 0x3B, B: 0x42, A: 255})
	surf.fillCircle(40, 40, 14, color.NRGBA{R: 0xEC, G: 0x41, B: 0x41, A: 255})
	surf.strokeCircle(80, 40, 14, 2, color.NRGBA{R: 0xF3, G: 0xF4, B: 0xF6, A: 255})
	surf.drawText(fonts.title, "稻香 - 周杰伦 (R&B)", image.Rect(105, 20, 300, 60), color.NRGBA{R: 0xF3, G: 0xF4, B: 0xF6, A: 255}, alignLeft)

	allIcons := []vectorIconKind{
		iconNote, iconPrev, iconPlay, iconPause, iconNext,
		iconHeartFilled, iconHeartOutline, iconVolumeUp, iconVolumeDown, iconVolumeOff,
		iconLoop, iconSingle, iconShuffle, iconOrderList, iconChevronRight,
		iconCheck, iconWindowMode, iconLyricBadge, iconLock, iconUnlock,
		iconSettingsGear, iconPowerQuit, iconPlaylistQueue, iconCloseCross, iconRestoreBox,
	}
	// Render each icon cleanly into an 18x18 cell and verify pixels span BOTH upper and lower halves
	// (regression guard against ensureIconMask SubImage Stride!=w squashing icons into the top 4-5 rows).
	var cellSurf dibSurface
	defer cellSurf.release()
	if !cellSurf.ensureSize(18, 18) {
		t.Fatal("cellSurf ensureSize failed")
	}
	for _, ic := range allIcons {
		cellSurf.clear()
		cellSurf.drawIcon(&fonts, ic, image.Rect(0, 0, 18, 18), color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		hasUpper := false
		hasLower := false
		for y := 0; y < 18; y++ {
			for x := 0; x < 18; x++ {
				a := cellSurf.rgba.Pix[y*cellSurf.rgba.Stride+x*4+3]
				if a > 32 {
					if y >= 1 && y <= 7 {
						hasUpper = true
					}
					if y >= 10 && y <= 16 {
						hasLower = true
					}
				}
			}
		}
		if !hasUpper || !hasLower {
			t.Fatalf("icon %d squashed or clipped vertically: hasUpper=%v hasLower=%v", ic, hasUpper, hasLower)
		}
	}
	for i, ic := range allIcons {
		x := 8 + (i%13)*22
		y := 70 + (i/13)*22
		surf.drawIcon(&fonts, ic, image.Rect(x, y, x+18, y+18), color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	}

	surf.commit(0, 0, 0)
	nonZeroAlpha := 0
	for i := 0; i < len(surf.outBits); i += 4 {
		b, g, r, a := surf.outBits[i], surf.outBits[i+1], surf.outBits[i+2], surf.outBits[i+3]
		if a > 0 {
			nonZeroAlpha++
		}
		if r > a || g > a || b > a {
			t.Fatalf("non-premultiplied BGRA pixel at byte %d: B=%d G=%d R=%d A=%d", i, b, g, r, a)
		}
	}
	if nonZeroAlpha == 0 {
		t.Fatal("expected non-zero rendered pixels in outBits")
	}

	surf.release()
	fonts.release()
	if surf.outDC != 0 || surf.maskDC != 0 || fonts.title != 0 || fonts.badge != 0 {
		t.Fatal("release leaked GDI handles")
	}
}

func TestTrayCardGeometryClampingAndHitTesting(t *testing.T) {
	collapsed := computeTrayCardLayout(1.0, false)
	expanded := computeTrayCardLayout(1.0, true)

	if collapsed.width != 228 {
		t.Fatalf("tray width = %d, want 228", collapsed.width)
	}
	if expanded.height <= collapsed.height {
		t.Fatalf("expected expanded height (%d) > collapsed height (%d)", expanded.height, collapsed.height)
	}
	if !collapsed.volRowRect.Empty() {
		t.Fatal("expected collapsed tray card to omit volume slider row")
	}
	if expanded.volRowRect.Empty() || expanded.volTrackRect.Empty() {
		t.Fatal("expected expanded tray card to include volume slider row and track")
	}

	// Verify Row 2 has 5 equal-spaced icons.
	for i := 0; i < 4; i++ {
		if collapsed.iconRects[i].Dx() < 35 || collapsed.iconRects[i].Max.X != collapsed.iconRects[i+1].Min.X {
			t.Fatalf("unexpected row2 icon spacing at index %d: %v vs %v", i, collapsed.iconRects[i], collapsed.iconRects[i+1])
		}
	}

	// Verify hit testing across rows.
	center := func(r image.Rectangle) (int, int) {
		return (r.Min.X + r.Max.X) / 2, (r.Min.Y + r.Max.Y) / 2
	}
	cases := []struct {
		rect image.Rectangle
		want trayHitKind
	}{
		{collapsed.row1Rect, trayHitTrackTitle},
		{collapsed.iconRects[0], trayHitPrev},
		{collapsed.iconRects[1], trayHitPlayPause},
		{collapsed.iconRects[2], trayHitNext},
		{collapsed.iconRects[3], trayHitLike},
		{collapsed.iconRects[4], trayHitVolumeIcon},
		{collapsed.row3Rect, trayHitPlayMode},
		{collapsed.row4Rect, trayHitMiniMode},
		{collapsed.row5Rect, trayHitLyricEnabled},
		{collapsed.row6Rect, trayHitLyricLock},
		{collapsed.row7Rect, trayHitSettings},
		{collapsed.row8Rect, trayHitQuit},
	}
	for _, tc := range cases {
		cx, cy := center(tc.rect)
		if got := hitTestTrayCard(collapsed, cx, cy); got != tc.want {
			t.Fatalf("hitTestTrayCard at (%d,%d) = %v, want %v", cx, cy, got, tc.want)
		}
	}
	vx, vy := center(expanded.volHitRect)
	if got := hitTestTrayCard(expanded, vx, vy); got != trayHitVolumeSlider {
		t.Fatalf("hitTestTrayCard on expanded slider = %v, want trayHitVolumeSlider", got)
	}

	// Work area clamping: bottom-right taskbar & top taskbar.
	work := image.Rect(0, 0, 1920, 1040)
	ox, oy := computeTrayPopupOrigin(1890, 1060, collapsed.width, collapsed.height, 1.0, work)
	if ox+collapsed.width > work.Max.X || oy+collapsed.height > work.Max.Y || ox < work.Min.X || oy < work.Min.Y {
		t.Fatalf("tray origin (%d,%d) escaped work area %v", ox, oy, work)
	}
	if oy != work.Max.Y-collapsed.height {
		t.Fatalf("expected tray popup above bottom taskbar at y=%d, got %d", work.Max.Y-collapsed.height, oy)
	}

	topWork := image.Rect(0, 40, 1920, 1080)
	tx, ty := computeTrayPopupOrigin(1850, 20, collapsed.width, collapsed.height, 1.0, topWork)
	if ty < topWork.Min.Y || tx+collapsed.width > topWork.Max.X {
		t.Fatalf("tray origin below top taskbar escaped work area: (%d,%d)", tx, ty)
	}

	// Submenu placement flips left near right monitor edge.
	sub := computeTraySubmenuLayout(1.0)
	sxRight, _ := computeTraySubmenuOrigin(image.Rect(500, 500, 500+collapsed.width, 500+collapsed.height), collapsed.row3Rect.Min.Y, sub.width, sub.height, 1.0, work)
	if sxRight <= 500+collapsed.width {
		t.Fatalf("expected submenu to open on right when room exists, got x=%d", sxRight)
	}
	sxLeft, _ := computeTraySubmenuOrigin(image.Rect(1690, 500, 1918, 500+collapsed.height), collapsed.row3Rect.Min.Y, sub.width, sub.height, 1.0, work)
	if sxLeft+sub.width > 1690 {
		t.Fatalf("expected submenu to flip left near right edge, got x=%d", sxLeft)
	}

	for i, r := range sub.itemRects {
		cx, cy := center(r)
		if got := hitTestTraySubmenu(sub, cx, cy); got != i {
			t.Fatalf("hitTestTraySubmenu = %d, want %d", got, i)
		}
	}
}

func TestTrayPopupWheelMuteAndHeadlessRender(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Volume = 0.60
	cfg.Lyric.Enabled = true
	cfg.Lyric.Locked = false

	var lastVol float64
	var volCalls atomic.Int32
	doneCh := make(chan float64, 4)

	tp := newTrayPopup(0, cfg, ActionCallbacks{
		OnSetVolume: func(v float64) {
			volCalls.Add(1)
			doneCh <- v
		},
	})
	defer tp.cleanup()
	tp.dpi = 1.0
	tp.workArea = image.Rect(0, 0, 1920, 1040)
	tp.layout = computeTrayCardLayout(1.0, false)
	tp.subLayout = computeTraySubmenuLayout(1.0)
	tp.visible = true

	// Collapsed by default.
	if tp.volExpanded {
		t.Fatal("expected tray volume slider collapsed by default")
	}

	// Clicking volume icon when collapsed expands without muting.
	tp.executeMainClick(trayHitVolumeIcon)
	if !tp.volExpanded {
		t.Fatal("expected clicking volume icon when collapsed to expand slider")
	}
	if math.Abs(tp.shell.Volume-0.60) > 1e-6 {
		t.Fatalf("expected volume to stay 0.60 on initial expand click, got %v", tp.shell.Volume)
	}

	// Clicking volume icon when expanded toggles mute and restores preMuteVol.
	tp.executeMainClick(trayHitVolumeIcon)
	if tp.shell.Volume != 0 {
		t.Fatalf("expected second volume click to mute to 0, got %v", tp.shell.Volume)
	}
	select {
	case lastVol = <-doneCh:
		if lastVol != 0 {
			t.Fatalf("expected OnSetVolume(0), got %v", lastVol)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for mute OnSetVolume")
	}

	tp.executeMainClick(trayHitVolumeIcon)
	if math.Abs(tp.shell.Volume-0.60) > 1e-6 {
		t.Fatalf("expected third volume click to restore 0.60, got %v", tp.shell.Volume)
	}
	select {
	case lastVol = <-doneCh:
		if math.Abs(lastVol-0.60) > 1e-6 {
			t.Fatalf("expected OnSetVolume(0.60), got %v", lastVol)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for unmute OnSetVolume")
	}

	// Wheel collapses back when reset, then wheel expands and steps volume.
	tp.setVolExpanded(false)
	tp.adjustVolumeWheel(120)
	if !tp.volExpanded {
		t.Fatal("expected WM_MOUSEWHEEL to expand tray volume slider")
	}
	if math.Abs(tp.shell.Volume-0.65) > 1e-6 {
		t.Fatalf("expected wheel +120 to set volume 0.65, got %v", tp.shell.Volume)
	}
	select {
	case <-doneCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for wheel OnSetVolume")
	}

	if !isTrayLowerMenuHit(trayHitPlayMode) || !isTrayLowerMenuHit(trayHitQuit) || isTrayLowerMenuHit(trayHitVolumeSlider) {
		t.Fatal("isTrayLowerMenuHit mismatch")
	}

	// Slider x clamping.
	tr := tp.layout.volTrackRect
	if v := volumeFromSliderX(tr, tr.Min.X-20); v != 0 {
		t.Fatalf("expected left clamp 0, got %v", v)
	}
	if v := volumeFromSliderX(tr, tr.Max.X+20); v != 1 {
		t.Fatalf("expected right clamp 1, got %v", v)
	}
	if v := volumeFromSliderX(tr, (tr.Min.X+tr.Max.X)/2); math.Abs(v-0.5) > 0.03 {
		t.Fatalf("expected midpoint ~0.5, got %v", v)
	}

	// Headless render of main card & submenu produces valid premultiplied output (twice to verify DrawOp=Over) and cleans up cleanly.
	tp.shell.TrackName = "晴天"
	tp.shell.Artist = "周杰伦"
	tp.shell.Liked = true
	tp.shell.Playing = true
	tp.hoverHit = trayHitLyricEnabled
	tp.renderMain()
	tp.renderMain()
	tp.renderSubmenu()
	if len(tp.surf.outBits) == 0 || len(tp.subSurf.outBits) == 0 {
		t.Fatal("expected headless tray renders to populate outBits")
	}
	// Assert interior center pixel of tray card remains opaque (not punched out by DrawOp=Src).
	trayMidIdx := ((tp.layout.height/2)*tp.layout.width + tp.layout.width/2) * 4
	if a := tp.surf.outBits[trayMidIdx+3]; a < 240 {
		t.Fatalf("expected tray interior center alpha >= 240, got %d", a)
	}
	tp.dismiss()
	if tp.volExpanded || tp.surf.outDC != 0 || tp.subSurf.outDC != 0 {
		t.Fatal("expected dismiss to collapse volume and release DIB surfaces")
	}
	_ = volCalls.Load()
}

func TestMiniGeometryClampingFlipsAndHitTesting(t *testing.T) {
	l := computeMiniLayout(1.0)
	if l.winW != 336 || l.winH != 54 || l.topRect.Dx() != 336 || l.topRect.Dy() != 54 {
		t.Fatalf("mini card = %dx%d (%v), want pure single 336x54 bar", l.winW, l.winH, l.topRect)
	}
	if l.coverRect.Dx() != 54 || l.coverRect.Dy() != 54 {
		t.Fatalf("mini cover = %v, want 54x54", l.coverRect)
	}
	if l.closeBtn.Dx() != 20 || l.restoreBtn.Dx() != 20 {
		t.Fatalf("far-right column widths = %d/%d, want 20", l.closeBtn.Dx(), l.restoreBtn.Dx())
	}

	// Default origin when MiniX/MiniY < 0 -> top-right of primary work area.
	primary := image.Rect(0, 0, 1920, 1040)
	dx, dy := computeMiniTopBarOrigin(-1, -1, l.topRect.Dx(), l.topRect.Dy(), 1.0, primary, primary)
	if dx != 1920-336-20 || dy != 20 {
		t.Fatalf("default mini origin = (%d,%d), want (%d,20)", dx, dy, 1920-336-20)
	}

	// Explicit position clamped to monitor work area.
	cx, cy := computeMiniTopBarOrigin(1800, 1020, l.topRect.Dx(), l.topRect.Dy(), 1.0, primary, primary)
	if cx != 1920-336 || cy != 1040-54 {
		t.Fatalf("clamped mini origin = (%d,%d), want (%d,%d)", cx, cy, 1920-336, 1040-54)
	}

	// Hit-testing: unhovered center is draggable, hovered center exposes transport buttons.
	center := func(r image.Rectangle) (int, int) {
		return (r.Min.X + r.Max.X) / 2, (r.Min.Y + r.Max.Y) / 2
	}
	px, py := center(l.playBtn)
	if got := hitTestMiniTopBar(l, false, px, py); got != miniHitDrag {
		t.Fatalf("unhovered play center hit = %v, want miniHitDrag", got)
	}
	if got := hitTestMiniTopBar(l, true, px, py); got != miniHitPlayPause {
		t.Fatalf("hovered play center hit = %v, want miniHitPlayPause", got)
	}
	if got := hitTestMiniTopBar(l, false, 10, 60); got != miniHitNone {
		t.Fatalf("below bar hit = %v, want miniHitNone", got)
	}
	clx, cly := center(l.closeBtn)
	if got := hitTestMiniTopBar(l, false, clx, cly); got != miniHitCloseToTray {
		t.Fatalf("close button hit = %v, want miniHitCloseToTray", got)
	}
	rx, ry := center(l.restoreBtn)
	if got := hitTestMiniTopBar(l, false, rx, ry); got != miniHitRestoreFull {
		t.Fatalf("restore button hit = %v, want miniHitRestoreFull", got)
	}

	// Volume capsule flips upward near screen bottom.
	topBar := image.Rect(1200, 100, 1536, 154)
	_, vyBelow, flipBelow := computeMiniVolumePlacement(topBar, 168, 34, 1470, 1.0, primary, false)
	if flipBelow || vyBelow != 160 {
		t.Fatalf("expected volume capsule below at y=160, got y=%d flip=%v", vyBelow, flipBelow)
	}
	bottomBar := image.Rect(1200, 980, 1536, 1034)
	_, vyAbove, flipAbove := computeMiniVolumePlacement(bottomBar, 168, 34, 1470, 1.0, primary, false)
	if !flipAbove || vyAbove != 980-6-34 {
		t.Fatalf("expected volume capsule to flip upward near bottom, got y=%d flip=%v", vyAbove, flipAbove)
	}

	// Queue drawer matches 336dp full width & aligns flush horizontally with topBar, flipping upward near bottom.
	ql := computeMiniQueueLayout(15, 1.0)
	if ql.width != 336 || ql.visCount != 9 || ql.rowH != 34 {
		t.Fatalf("queue layout mismatch: %+v", ql)
	}
	qx, qyDown, qFlipDown := computeMiniQueuePlacement(topBar, ql.width, ql.height, 1.0, primary)
	if qFlipDown || qx != 1200 || qyDown != 158 {
		t.Fatalf("queue downward placement mismatch: x=%d y=%d flip=%v", qx, qyDown, qFlipDown)
	}
	_, qyUp, qFlipUp := computeMiniQueuePlacement(bottomBar, ql.width, ql.height, 1.0, primary)
	if !qFlipUp || qyUp != 980-4-ql.height {
		t.Fatalf("queue upward flip mismatch: y=%d flip=%v", qyUp, qFlipUp)
	}

	// Queue scrolling & row hit testing.
	if off := ensureQueueIndexVisible(0, 11, 15); off != 3 {
		t.Fatalf("ensureQueueIndexVisible(0, 11, 15) = %d, want 3", off)
	}
	if row := hitTestMiniQueueRow(ql, 3, 15, ql.padX+10, ql.padY+ql.rowH*2+5); row != 5 {
		t.Fatalf("hitTestMiniQueueRow = %d, want 5", row)
	}
}

func TestMiniCoverFetchMuteWheelAndHeadlessRender(t *testing.T) {
	// Verify unhovered 2-line text selection helper.
	if title, sub := miniUnhoveredTexts(ShellState{}, OverlayState{Line1: "歌词"}); title != "MusicFox" || sub != "暂无播放" {
		t.Fatalf("idle miniUnhoveredTexts = (%q, %q)", title, sub)
	}
	stSample := ShellState{TrackName: "七里香", Artist: "周杰伦"}
	if title, sub := miniUnhoveredTexts(stSample, OverlayState{Line1: "窗外的麻雀"}); title != "七里香" || sub != "窗外的麻雀" {
		t.Fatalf("lyric miniUnhoveredTexts = (%q, %q)", title, sub)
	}
	if title, sub := miniUnhoveredTexts(stSample, OverlayState{}); title != "七里香" || sub != "周杰伦" {
		t.Fatalf("artist fallback miniUnhoveredTexts = (%q, %q)", title, sub)
	}
	if title, sub := miniUnhoveredTexts(stSample, OverlayState{Line1: "七里香"}); title != "七里香" || sub != "周杰伦" {
		t.Fatalf("duplicate title fallback miniUnhoveredTexts = (%q, %q)", title, sub)
	}

	// Serve a tiny valid PNG cover from httptest.
	img := image.NewNRGBA(image.Rect(0, 0, 80, 60))
	for y := 0; y < 60; y++ {
		for x := 0; x < 80; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 236, G: 65, B: 65, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	var gotPath atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath.Store(r.URL.String())
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBuf.Bytes())
	}))
	defer srv.Close()

	if u := normalizeMiniCoverURL("http://p1.music.126.net/abc.jpg"); u != "https://p1.music.126.net/abc.jpg?param=120y120" {
		t.Fatalf("normalizeMiniCoverURL = %q", u)
	}

	cfg := config.DefaultConfig()
	cfg.Volume = 0.72
	volCh := make(chan float64, 4)
	mw := newMiniWindow(0, cfg, ActionCallbacks{
		OnSetVolume: func(v float64) { volCh <- v },
	})
	defer mw.cleanup()

	mw.dpi = 1.0
	mw.layout = computeMiniLayout(1.0)
	mw.queueLayout = computeMiniQueueLayout(12, 1.0)
	mw.visible = true
	mw.shell = ShellState{
		TrackID:   101,
		TrackName: "七里香",
		Artist:    "周杰伦",
		PicURL:    srv.URL + "/cover.png",
		Liked:     true,
		Playing:   true,
		Volume:    0.72,
		MiniMode:  true,
		Queue: []MiniTrackItem{
			{ID: 100, Name: "Track 1", Artist: "Artist 1"},
			{ID: 101, Name: "七里香", Artist: "周杰伦"},
		},
		QueueIndex: 1,
	}
	mw.overlay = OverlayState{Line1: "窗外的麻雀 在电线杆上多嘴"}

	// Async cover fetch & cache.
	mw.requestCoverFetch(101, mw.shell.PicURL)
	deadline := time.Now().Add(3 * time.Second)
	var cached *image.RGBA
	for time.Now().Before(deadline) {
		cached = mw.getScaledCover(52)
		if cached != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if cached == nil || cached.Bounds().Dx() != 52 || cached.Bounds().Dy() != 52 {
		t.Fatalf("expected 52x52 scaled cover from async fetch, got %v", cached)
	}
	if pathStr, _ := gotPath.Load().(string); pathStr != "/cover.png?param=120y120" {
		t.Fatalf("expected ?param=120y120 query on cover request, got %q", pathStr)
	}

	// Headless render of main bar (unhovered & hovered), volume capsule, and queue drawer (rendered twice to confirm DrawOp=Over).
	mw.hovered = false
	mw.volOpen = true
	mw.queueOpen = true
	mw.winX = 1200
	mw.winY = 960
	mw.repositionVolCapsule()
	mw.repositionQueueDrawer()
	mw.renderAll()
	mw.renderAll()
	if len(mw.surf.outBits) != 336*54*4 || len(mw.volSurf.outBits) == 0 || len(mw.queueSurf.outBits) == 0 {
		t.Fatalf("unexpected headless mini surface byte sizes: main=%d vol=%d queue=%d", len(mw.surf.outBits), len(mw.volSurf.outBits), len(mw.queueSurf.outBits))
	}
	topMid := ((mw.layout.topRect.Dy()/2)*mw.layout.winW + mw.layout.winW/2) * 4
	if a := mw.surf.outBits[topMid+3]; a < 240 {
		t.Fatalf("expected mini top bar interior alpha >= 240, got %d", a)
	}
	qMid := ((mw.queueLayout.height/2)*mw.queueLayout.width + mw.queueLayout.width/2) * 4
	if a := mw.queueSurf.outBits[qMid+3]; a < 200 {
		t.Fatalf("expected mini queue drawer interior alpha >= 200, got %d", a)
	}

	// Hovered state renders outlined play ring (no solid bright-red fill inside playBtn, bright ring pixels along perimeter).
	mw.hovered = true
	mw.renderMain()
	mw.renderMain()
	pcx := float64(mw.layout.playBtn.Min.X+mw.layout.playBtn.Max.X) * 0.5
	pcy := float64(mw.layout.playBtn.Min.Y+mw.layout.playBtn.Max.Y) * 0.5
	ringRad := float64(mw.layout.playBtn.Dx()) * 0.46
	hasRedFill := false
	hasBrightRing := false
	for y := mw.layout.playBtn.Min.Y; y < mw.layout.playBtn.Max.Y; y++ {
		for x := mw.layout.playBtn.Min.X; x < mw.layout.playBtn.Max.X; x++ {
			idx := (y*mw.layout.winW + x) * 4
			b, g, r := mw.surf.outBits[idx], mw.surf.outBits[idx+1], mw.surf.outBits[idx+2]
			if r > 180 && g < 90 && b < 90 {
				hasRedFill = true
			}
			dist := math.Hypot(float64(x)+0.5-pcx, float64(y)+0.5-pcy)
			if math.Abs(dist-ringRad) <= 1.2 && r > 130 && g > 130 && b > 130 {
				hasBrightRing = true
			}
		}
	}
	if hasRedFill {
		t.Fatal("expected outlined play button without solid red fill inside playBtn")
	}
	if !hasBrightRing {
		t.Fatal("expected visible light border ring around hovered play button")
	}

	// Mute toggle & wheel volume logic.
	mw.toggleMute()
	if mw.shell.Volume != 0 {
		t.Fatalf("expected mute to set volume 0, got %v", mw.shell.Volume)
	}
	<-volCh
	mw.toggleMute()
	if math.Abs(mw.shell.Volume-0.72) > 1e-6 {
		t.Fatalf("expected unmute to restore 0.72, got %v", mw.shell.Volume)
	}
	<-volCh
	mw.adjustVolumeWheel(-120)
	if math.Abs(mw.shell.Volume-0.67) > 1e-6 {
		t.Fatalf("expected wheel -120 to reduce volume to 0.67, got %v", mw.shell.Volume)
	}
	<-volCh

	// Hide releases cached DIB bitmaps.
	mw.hide()
	if mw.surf.outDC != 0 || mw.volSurf.outDC != 0 || mw.queueSurf.outDC != 0 || mw.scaledCover != nil {
		t.Fatal("expected hide() to release all cached DIB bitmaps and scaledCover")
	}
}
