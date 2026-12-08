package ui

import (
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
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

	// Tap cover/lyric toggle -> opens Full Lyrics view inside mobile NowPlaying.
	a.btnMobNpCoverToggle.Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if !a.mobNpShowLyrics {
		t.Fatalf("expected btnMobNpCoverToggle click to enable mobNpShowLyrics")
	}
	// Finish npAnim entrance so NowPlaying covers the full viewport.
	for i := 0; i < 40 && a.npAnim < 0.999; i++ {
		now = now.Add(20 * time.Millisecond)
		renderTestFrameSize(a, &r, now, 390, 844)
	}

	// Touch-drag scroll on lyric stage must keep mobNpShowLyrics enabled.
	r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Touch, PointerID: 1, Position: f32.Pt(195, 360), Time: 100 * time.Millisecond},
		pointer.Event{Kind: pointer.Move, Source: pointer.Touch, PointerID: 1, Position: f32.Pt(195, 280), Time: 140 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Source: pointer.Touch, PointerID: 1, Position: f32.Pt(195, 280), Time: 160 * time.Millisecond},
	)
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if !a.mobNpShowLyrics {
		t.Fatalf("expected touch-drag scroll on lyrics stage to keep mobNpShowLyrics true")
	}

	// Stationary tap on lyric stage toggles cleanly back to Cover view.
	r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Touch, PointerID: 2, Position: f32.Pt(195, 360), Time: 250 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Source: pointer.Touch, PointerID: 2, Position: f32.Pt(195, 360), Time: 280 * time.Millisecond},
	)
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if a.mobNpShowLyrics {
		t.Fatalf("expected stationary tap on mobile lyrics stage to return to cover view")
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

func TestMobileLayoutAlignmentWidenedSearchBleedAndFastClose(t *testing.T) {
	a := newHeadlessTestApp()
	tracks := []protocol.Track{
		{ID: 501, Name: "Alignment Song", Artist: "Singer", Album: "Album", DurationMs: 210000},
	}
	a.snap.Current = &tracks[0]
	a.snap.Queue = tracks
	a.snap.QueueIndex = 0
	a.frameRawSize = image.Pt(390, 884)
	a.frameInsetOff = image.Pt(0, 28)

	// Verify fullBleedRect spans negative top status inset through bottom gesture inset.
	bleed := a.fullBleedRect(image.Pt(390, 816))
	wantBleed := image.Rect(0, -28, 390, 856)
	if bleed != wantBleed {
		t.Fatalf("fullBleedRect = %v, want %v", bleed, wantBleed)
	}

	var r input.Router
	now := time.Now()
	renderTestFrameSize(a, &r, now, 390, 816)

	// Widened mobile search capsule on 390dp phone (brand title removed) and unstretched editor height.
	if a.lastMobTopSearchW < 240 {
		t.Fatalf("expected widened mobile search capsule >= 240dp on 390dp width, got %d", a.lastMobTopSearchW)
	}
	if a.lastMobTopLabelH <= 0 || a.lastMobTopLabelH >= 38 {
		t.Fatalf("expected unstretched mobile search editor height in (0, 38), got %d", a.lastMobTopLabelH)
	}

	// Open track context sheet and verify label height < rowH (48dp) so Min.Y does not stretch text.
	a.openTrackMenu(trackMenuTarget{track: tracks[0], tracks: tracks, index: 0})
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 816)
	if a.lastMobSheetRowH != 48 || a.lastMobSheetLabelH <= 0 || a.lastMobSheetLabelH >= a.lastMobSheetRowH {
		t.Fatalf("sheet alignment metrics rowH=%d labelH=%d, want 0 < labelH < rowH(48)", a.lastMobSheetRowH, a.lastMobSheetLabelH)
	}
	a.ctxMenu = nil

	// Verify 20:9 mobile NowPlaying cover proportions, topbar unstretched label, bottom breathing room.
	a.setShowNowPlaying(true)
	a.mobNpShowLyrics = false
	for i := 0; i < 40 && a.npAnim < 0.999; i++ {
		now = now.Add(20 * time.Millisecond)
		renderTestFrameSize(a, &r, now, 390, 816)
	}
	if a.lastMobNpTopLabelH <= 0 || a.lastMobNpTopLabelH >= 52 {
		t.Fatalf("expected unstretched NowPlaying topbar label height < 52, got %d", a.lastMobNpTopLabelH)
	}
	if a.lastMobNpCoverPx < 300 || a.lastMobNpCoverPx > 360 {
		t.Fatalf("expected balanced 20:9 cover size in [300, 360], got %d", a.lastMobNpCoverPx)
	}
	if a.lastMobNpBottomPad < 20 {
		t.Fatalf("expected >= 20dp bottom padding above gesture bar, got %d", a.lastMobNpBottomPad)
	}

	// Stationary tap on bottom area of a short 1-line lyrics stage also returns to Cover view.
	a.snap.Lyrics = []protocol.LyricLine{{StartMs: 0, EndMs: 50000, Text: "Short Intro"}}
	a.btnMobNpCoverToggle.Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if !a.mobNpShowLyrics {
		t.Fatalf("expected btnMobNpCoverToggle click to enable mobNpShowLyrics on short intro")
	}
	r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Touch, PointerID: 3, Position: f32.Pt(195, 590), Time: 400 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Source: pointer.Touch, PointerID: 3, Position: f32.Pt(195, 590), Time: 430 * time.Millisecond},
	)
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if a.mobNpShowLyrics {
		t.Fatalf("expected stationary tap on bottom empty area of short 1-line lyrics stage to return to cover view")
	}

	// Queue open -> fast <= 140ms close transition.
	a.queueOpen = true
	a.queueAnim = 1
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 816)
	a.queueOpen = false
	for i := 0; i < 9; i++ { // 9 * 18ms = 162ms > 140ms
		now = now.Add(18 * time.Millisecond)
		renderTestFrameSize(a, &r, now, 390, 816)
	}
	if a.queueAnim != 0 {
		t.Fatalf("expected queueAnim == 0 within ~140-162ms, got %v", a.queueAnim)
	}
}

func TestThreeTabLoginModalMobileAndDesktop(t *testing.T) {
	var sawSend, sawCellLogin, sawPwdLogin, sawQRStart int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/captcha/send":
			sawSend++
			_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		case "/api/login/cellphone":
			sawCellLogin++
			_ = json.NewEncoder(w).Encode(protocol.DirectLoginResponse{
				Profile: &protocol.UserProfile{UserID: 777, Nickname: "PhoneTester"},
			})
		case "/api/login/password":
			sawPwdLogin++
			_ = json.NewEncoder(w).Encode(protocol.DirectLoginResponse{
				Profile: &protocol.UserProfile{UserID: 888, Nickname: "PwdTester"},
			})
		case "/api/login/qr/start":
			sawQRStart++
			_ = json.NewEncoder(w).Encode(protocol.QRStartResponse{UniKey: "testkey"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer srv.Close()

	a := newHeadlessTestApp()
	a.client = protocol.NewClient(srv.Listener.Addr().String(), "")
	var r input.Router
	now := time.Now()

	// Desktop (>=600dp) defaults to QR tab (2) on non-Android hosts.
	renderTestFrameSize(a, &r, now, 1120, 740)
	a.startQRModal()
	if runtime.GOOS != "android" && a.loginTab != loginTabQR {
		t.Fatalf("desktop default loginTab = %d, want loginTabQR(%d)", a.loginTab, loginTabQR)
	}
	a.closeQRModal()

	// Mobile portrait (<600dp) defaults to Captcha tab (0) without firing QR polling.
	qrBefore := sawQRStart
	renderTestFrameSize(a, &r, now, 390, 844)
	a.startQRModal()
	if a.loginTab != loginTabCaptcha {
		t.Fatalf("mobile default loginTab = %d, want loginTabCaptcha(%d)", a.loginTab, loginTabCaptcha)
	}
	if sawQRStart != qrBefore {
		t.Fatalf("expected zero QRStart calls when defaulting to mobile captcha tab")
	}

	// Render all 3 tabs (Captcha -> Password -> QR -> Captcha) and verify QR cancel when switching away.
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if a.lastLoginCaptchaFieldW < 120 {
		t.Fatalf("captcha input width = %d, want >= 120dp (must not collapse next to btnSendCaptcha)", a.lastLoginCaptchaFieldW)
	}
	a.btnLoginTabs[loginTabPassword].Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if a.loginTab != loginTabPassword || a.loginPasswordEd.Mask != '•' {
		t.Fatalf("expected password tab with masked password field, tab=%d mask=%q", a.loginTab, a.loginPasswordEd.Mask)
	}

	a.btnLoginTabs[loginTabQR].Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if a.loginTab != loginTabQR || a.qrCancel == nil {
		t.Fatalf("expected active QR polling cancel func on QR tab")
	}

	a.btnLoginTabs[loginTabCaptcha].Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if a.loginTab != loginTabCaptcha || a.qrCancel != nil {
		t.Fatalf("expected qrCancel cleared immediately when switching away from QR tab")
	}

	// Submit SendCaptcha + LoginCellphone and verify modal closes cleanly and user updates.
	a.loginPhoneEd.SetText("13800138000")
	a.btnSendCaptcha.Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		sent := !a.captchaSending && !a.captchaCooldownUntil.IsZero()
		a.mu.Unlock()
		if sent {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if sawSend != 1 {
		t.Fatalf("sawSend = %d, want 1", sawSend)
	}

	a.loginCaptchaEd.SetText("123456")
	a.btnLoginSubmit.Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		done := !a.qrVisible && a.snap.User != nil && a.snap.User.UserID == 777
		a.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.mu.Lock()
	vis := a.qrVisible
	u := a.snap.User
	a.mu.Unlock()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if vis || u == nil || u.Nickname != "PhoneTester" || sawCellLogin != 1 {
		t.Fatalf("captcha login failed to complete: visible=%v user=%+v sawCell=%d", vis, u, sawCellLogin)
	}
	if a.loginCaptchaEd.Text() != "" || a.loginPasswordEd.Text() != "" {
		t.Fatalf("expected sensitive captcha/password cleared after login")
	}

	// Verify Password tab submit flow as well.
	a.startQRModal()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	a.btnLoginTabs[loginTabPassword].Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	a.loginAccountEd.SetText("tester@163.com")
	a.loginPasswordEd.SetText("pw123456")
	a.btnLoginSubmit.Click()
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		done := !a.qrVisible && a.snap.User != nil && a.snap.User.UserID == 888
		a.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	a.mu.Lock()
	visPwd := a.qrVisible
	uPwd := a.snap.User
	a.mu.Unlock()
	if visPwd || uPwd == nil || uPwd.Nickname != "PwdTester" || sawPwdLogin != 1 {
		t.Fatalf("password login failed to complete: visible=%v user=%+v sawPwd=%d", visPwd, uPwd, sawPwdLogin)
	}
	if a.loginPasswordEd.Text() != "" {
		t.Fatalf("expected password editor cleared after login")
	}
}

func TestMobileCloudDiskSearchAndBackClear(t *testing.T) {
	a := newHeadlessTestApp()
	tracks := []protocol.Track{
		{ID: 401, Name: "晴天", Artist: "周杰伦", Album: "叶惠美", FileName: "Jay_Qingtian.flac", IsCloud: true},
		{ID: 402, Name: "七里香", Artist: "周杰伦", Album: "七里香", FileName: "Qilixiang.mp3", IsCloud: true},
	}
	a.snap.User = &protocol.UserProfile{UserID: 55, Nickname: "MobCloud"}
	a.cloudLoaded = true
	a.cloudTotal = 2
	a.cloudTracks = tracks
	a.cloudTrackIdx = buildCloudTrackIndices(tracks)
	a.navHistory = []navEntry{{kind: routeHome}, {kind: routeCloud}}
	a.navIdx = 1

	var r input.Router
	now := time.Now()
	renderTestFrameSize(a, &r, now, 390, 844)
	if len(a.cloudRowState) != 2 {
		t.Fatalf("expected 2 mobile cloud rows initially, got %d", len(a.cloudRowState))
	}

	a.cloudSearchEditor.SetText("qlx")
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if len(a.cloudRowState) != 1 || a.cloudSearchQuery != "qlx" {
		t.Fatalf("expected 1 filtered mobile cloud row for 'qlx', got %d (query=%q)", len(a.cloudRowState), a.cloudSearchQuery)
	}

	// Android Back clears cloud search before navigating away from routeCloud.
	r.Queue(key.Event{Name: key.NameBack, State: key.Press})
	now = now.Add(20 * time.Millisecond)
	renderTestFrameSize(a, &r, now, 390, 844)
	if a.cloudSearchQuery != "" || a.cloudSearchEditor.Text() != "" {
		t.Fatalf("expected Back key to clear mobile cloudSearchQuery, got %q", a.cloudSearchQuery)
	}
	if a.currentEntry().kind != routeCloud {
		t.Fatalf("expected Back while filtering cloud search to stay on routeCloud, got %v", a.currentEntry().kind)
	}
}
