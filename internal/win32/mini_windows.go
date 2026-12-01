//go:build windows

package win32

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	xdraw "golang.org/x/image/draw"
)

const (
	wmAppMiniCoverReady = 0x8006

	timerMiniLeaveCheck = 201
	timerMiniVolAuto    = 202

	miniTopBarWDP   = 336
	miniTopBarHDP   = 54
	miniStripGapDP  = 2
	miniStripHDP    = 26
	miniStripInset  = 6
	miniVolCapWDP   = 168
	miniVolCapHDP   = 34
	miniQueueRowHDP = 34
	miniQueueMaxVis = 9
)

type miniHitKind int

const (
	miniHitNone miniHitKind = iota
	miniHitDrag
	miniHitPrev
	miniHitPlayPause
	miniHitNext
	miniHitLike
	miniHitVolume
	miniHitQueue
	miniHitCloseToTray
	miniHitRestoreFull
	miniHitStrip
)

type miniLayout struct {
	dpi        float32
	winW       int
	winH       int
	topRect    image.Rectangle
	stripRect  image.Rectangle
	coverRect  image.Rectangle
	titleRect  image.Rectangle
	artistRect image.Rectangle
	prevBtn    image.Rectangle
	playBtn    image.Rectangle
	nextBtn    image.Rectangle
	likeBtn    image.Rectangle
	volBtn     image.Rectangle
	queueBtn   image.Rectangle
	closeBtn   image.Rectangle
	restoreBtn image.Rectangle
	colDivX    int
	rowDivY    int
}

type miniQueueLayout struct {
	dpi        float32
	width      int
	height     int
	padX       int
	padY       int
	rowH       int
	visCount   int
	scrollArea image.Rectangle
}

func computeMiniLayout(dpi float32) miniLayout {
	if dpi <= 0 {
		dpi = 1.0
	}
	topW := dpPx(miniTopBarWDP, dpi)
	topH := dpPx(miniTopBarHDP, dpi)
	gap := dpPx(miniStripGapDP, dpi)
	stripH := dpPx(miniStripHDP, dpi)
	inset := dpPx(miniStripInset, dpi)

	colW := dpPx(20, dpi)
	colX := topW - colW
	rowDivY := topH / 2

	closeBtn := image.Rect(colX, 0, topW, rowDivY)
	restoreBtn := image.Rect(colX, rowDivY, topW, topH)

	btnSz := dpPx(26, dpi)
	btnGap := dpPx(2, dpi)
	btnTop := (topH - btnSz) / 2
	queueRight := colX - dpPx(4, dpi)
	queueBtn := image.Rect(queueRight-btnSz, btnTop, queueRight, btnTop+btnSz)
	volBtn := image.Rect(queueBtn.Min.X-btnGap-btnSz, btnTop, queueBtn.Min.X-btnGap, btnTop+btnSz)
	likeBtn := image.Rect(volBtn.Min.X-btnGap-btnSz, btnTop, volBtn.Min.X-btnGap, btnTop+btnSz)

	coverRect := image.Rect(0, 0, topH, topH)
	textLeft := coverRect.Max.X + dpPx(10, dpi)
	textRight := likeBtn.Min.X - dpPx(6, dpi)
	titleRect := image.Rect(textLeft, dpPx(7, dpi), textRight, dpPx(28, dpi))
	artistRect := image.Rect(textLeft, dpPx(28, dpi), textRight, dpPx(46, dpi))

	centerX := (coverRect.Max.X + likeBtn.Min.X) / 2
	centerY := topH / 2
	playSz := dpPx(34, dpi)
	sideSz := dpPx(26, dpi)
	tGap := dpPx(12, dpi)

	playBtn := image.Rect(centerX-playSz/2, centerY-playSz/2, centerX-playSz/2+playSz, centerY-playSz/2+playSz)
	prevBtn := image.Rect(playBtn.Min.X-tGap-sideSz, centerY-sideSz/2, playBtn.Min.X-tGap, centerY-sideSz/2+sideSz)
	nextBtn := image.Rect(playBtn.Max.X+tGap, centerY-sideSz/2, playBtn.Max.X+tGap+sideSz, centerY-sideSz/2+sideSz)

	return miniLayout{
		dpi:        dpi,
		winW:       topW,
		winH:       topH + gap + stripH,
		topRect:    image.Rect(0, 0, topW, topH),
		stripRect:  image.Rect(inset, topH+gap, topW-inset, topH+gap+stripH),
		coverRect:  coverRect,
		titleRect:  titleRect,
		artistRect: artistRect,
		prevBtn:    prevBtn,
		playBtn:    playBtn,
		nextBtn:    nextBtn,
		likeBtn:    likeBtn,
		volBtn:     volBtn,
		queueBtn:   queueBtn,
		closeBtn:   closeBtn,
		restoreBtn: restoreBtn,
		colDivX:    colX,
		rowDivY:    rowDivY,
	}
}

func computeMiniQueueLayout(totalItems int, dpi float32) miniQueueLayout {
	if dpi <= 0 {
		dpi = 1.0
	}
	w := dpPx(miniTopBarWDP-4, dpi) // 2dp inset on each side
	padX := dpPx(6, dpi)
	padY := dpPx(4, dpi)
	rowH := dpPx(miniQueueRowHDP, dpi)
	vis := totalItems
	if vis > miniQueueMaxVis {
		vis = miniQueueMaxVis
	}
	var h int
	if vis <= 0 {
		h = dpPx(44, dpi)
	} else {
		h = vis*rowH + 2*padY
	}
	return miniQueueLayout{
		dpi:        dpi,
		width:      w,
		height:     h,
		padX:       padX,
		padY:       padY,
		rowH:       rowH,
		visCount:   vis,
		scrollArea: image.Rect(padX, padY, w-padX, h-padY),
	}
}

func computeMiniTopBarOrigin(cfgX, cfgY, topW, topH int, dpi float32, primaryWork, targetWork image.Rectangle) (int, int) {
	if cfgX < 0 || cfgY < 0 {
		margin := dpPx(20, dpi)
		x := primaryWork.Max.X - topW - margin
		y := primaryWork.Min.Y + margin
		return clampRectToBounds(x, y, topW, topH, primaryWork.Min.X, primaryWork.Min.Y, primaryWork.Max.X, primaryWork.Max.Y)
	}
	return clampRectToBounds(cfgX, cfgY, topW, topH, targetWork.Min.X, targetWork.Min.Y, targetWork.Max.X, targetWork.Max.Y)
}

func computeMiniVolumePlacement(topBarRect image.Rectangle, capW, capH, volBtnCenterX int, dpi float32, work image.Rectangle, preferAbove bool) (x, y int, flippedUp bool) {
	gap := dpPx(6, dpi)
	x = volBtnCenterX - capW/2
	if preferAbove && topBarRect.Min.Y-gap-capH >= work.Min.Y {
		y = topBarRect.Min.Y - gap - capH
		flippedUp = true
	} else {
		y = topBarRect.Max.Y + gap
		if y+capH > work.Max.Y && topBarRect.Min.Y-gap-capH >= work.Min.Y {
			y = topBarRect.Min.Y - gap - capH
			flippedUp = true
		}
	}
	cx, cy := clampRectToBounds(x, y, capW, capH, work.Min.X, work.Min.Y, work.Max.X, work.Max.Y)
	return cx, cy, flippedUp
}

func computeMiniQueuePlacement(topBarRect image.Rectangle, drawerW, drawerH int, dpi float32, work image.Rectangle) (x, y int, flippedUp bool) {
	inset := dpPx(2, dpi)
	gap := dpPx(4, dpi)
	x = topBarRect.Min.X + inset
	y = topBarRect.Max.Y + gap
	if y+drawerH > work.Max.Y && topBarRect.Min.Y-gap-drawerH >= work.Min.Y {
		y = topBarRect.Min.Y - gap - drawerH
		flippedUp = true
	}
	cx, cy := clampRectToBounds(x, y, drawerW, drawerH, work.Min.X, work.Min.Y, work.Max.X, work.Max.Y)
	return cx, cy, flippedUp
}

func hitTestMiniTopBar(l miniLayout, hovered, stripVisible bool, px, py int) miniHitKind {
	pt := image.Pt(px, py)
	if pt.In(l.topRect) {
		if pt.In(l.closeBtn) {
			return miniHitCloseToTray
		}
		if pt.In(l.restoreBtn) {
			return miniHitRestoreFull
		}
		if pt.In(l.likeBtn) {
			return miniHitLike
		}
		if pt.In(l.volBtn) {
			return miniHitVolume
		}
		if pt.In(l.queueBtn) {
			return miniHitQueue
		}
		if hovered {
			if pt.In(l.prevBtn) {
				return miniHitPrev
			}
			if pt.In(l.playBtn) {
				return miniHitPlayPause
			}
			if pt.In(l.nextBtn) {
				return miniHitNext
			}
		}
		return miniHitDrag
	}
	if stripVisible && pt.In(l.stripRect) {
		return miniHitStrip
	}
	return miniHitNone
}

func hitTestMiniQueueRow(ql miniQueueLayout, scrollOffset, totalItems, px, py int) int {
	if totalItems <= 0 || ql.visCount <= 0 || ql.rowH <= 0 {
		return -1
	}
	if px < ql.padX || px >= ql.width-ql.padX || py < ql.padY || py >= ql.padY+ql.visCount*ql.rowH {
		return -1
	}
	visIdx := (py - ql.padY) / ql.rowH
	idx := scrollOffset + visIdx
	if idx < 0 || idx >= totalItems {
		return -1
	}
	return idx
}

func clampQueueScroll(scrollOffset, totalItems int) int {
	maxOff := totalItems - miniQueueMaxVis
	if maxOff < 0 {
		maxOff = 0
	}
	if scrollOffset < 0 {
		return 0
	}
	if scrollOffset > maxOff {
		return maxOff
	}
	return scrollOffset
}

func ensureQueueIndexVisible(scrollOffset, activeIdx, totalItems int) int {
	scrollOffset = clampQueueScroll(scrollOffset, totalItems)
	if activeIdx < 0 || activeIdx >= totalItems || totalItems <= miniQueueMaxVis {
		return scrollOffset
	}
	if activeIdx < scrollOffset {
		return activeIdx
	}
	if activeIdx >= scrollOffset+miniQueueMaxVis {
		return clampQueueScroll(activeIdx-miniQueueMaxVis+1, totalItems)
	}
	return scrollOffset
}

func normalizeMiniCoverURL(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return ""
	}
	if strings.HasPrefix(u, "http://") && strings.Contains(strings.ToLower(u), "music.126.net") {
		u = "https://" + strings.TrimPrefix(u, "http://")
	}
	if !strings.Contains(u, "param=") {
		sep := "?"
		if strings.Contains(u, "?") {
			sep = "&"
		}
		u += sep + "param=120y120"
	}
	return u
}

func coverCacheKey(trackID int64, picURL string) string {
	norm := normalizeMiniCoverURL(picURL)
	if norm == "" {
		return ""
	}
	return strconv.FormatInt(trackID, 10) + "|" + norm
}

func buildMiniCoverClient(proxyMode string) *http.Client {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.TLSHandshakeTimeout = 4 * time.Second
	if strings.EqualFold(strings.TrimSpace(proxyMode), "system") {
		tr.Proxy = config.SystemProxyForRequest
	} else {
		tr.Proxy = nil
	}
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: tr,
	}
}

func decodeAndScaleSquareCover(data []byte, targetSize int) (*image.RGBA, bool) {
	if len(data) == 0 || targetSize <= 0 {
		return nil, false
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, false
	}
	crop := b
	if b.Dx() > b.Dy() {
		d := (b.Dx() - b.Dy()) / 2
		crop = image.Rect(b.Min.X+d, b.Min.Y, b.Min.X+d+b.Dy(), b.Max.Y)
	} else if b.Dy() > b.Dx() {
		d := (b.Dy() - b.Dx()) / 2
		crop = image.Rect(b.Min.X, b.Min.Y+d, b.Max.X, b.Min.Y+d+b.Dx())
	}
	dst := image.NewRGBA(image.Rect(0, 0, targetSize, targetSize))
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, crop, xdraw.Over, nil)
	return dst, true
}

type miniWindow struct {
	ownerHwnd uintptr
	cb        ActionCallbacks
	cfg       config.Config
	shell     ShellState
	overlay   OverlayState

	hwnd      uintptr
	volHwnd   uintptr
	queueHwnd uintptr
	visible   bool

	dpi    float32
	winX   int
	winY   int
	layout miniLayout

	hovered      bool
	hoverHit     miniHitKind
	trackingMain bool
	trackingVol  bool
	trackingQ    bool

	dragging    bool
	dragMoved   bool
	dragCurX    int32
	dragCurY    int32
	dragWinX    int
	dragWinY    int
	cursorArrow uintptr
	cursorHand  uintptr
	cursorMove  uintptr

	volOpen      bool
	volFlippedUp bool
	volFromWheel bool
	volX         int
	volY         int
	volW         int
	volH         int
	volTrackRect image.Rectangle
	volPctRect   image.Rectangle
	draggingVol  bool
	preMuteVol   float64

	queueOpen      bool
	queueFlippedUp bool
	queueX         int
	queueY         int
	queueLayout    miniQueueLayout
	queueScroll    int
	queueHoverRow  int

	surf      dibSurface
	volSurf   dibSurface
	queueSurf dibSurface
	fonts     uiFontSet

	volSender asyncVolumeSender

	coverMu        sync.Mutex
	proxyMode      string
	httpClient     *http.Client
	coverCache     map[string]*image.RGBA
	coverOrder     []string
	coverInFlight  map[string]bool
	scaledCoverKey string
	scaledCoverPx  int
	scaledCover    *image.RGBA
}

func newMiniWindow(ownerHwnd uintptr, cfg config.Config, cb ActionCallbacks) *miniWindow {
	preMute := cfg.Volume
	if preMute <= 0 {
		preMute = 0.8
	}
	arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
	hand, _, _ := procLoadCursorW.Call(0, idcHand)
	moveCur, _, _ := procLoadCursorW.Call(0, idcSizeAll)
	return &miniWindow{
		ownerHwnd:     ownerHwnd,
		cb:            cb,
		cfg:           cfg,
		preMuteVol:    clampVolume(preMute),
		queueHoverRow: -1,
		cursorArrow:   arrow,
		cursorHand:    hand,
		cursorMove:    moveCur,
		shell: ShellState{
			Volume:   clampVolume(cfg.Volume),
			PlayMode: config.NormalizePlayMode(cfg.PlayMode),
		},
		volSender:     asyncVolumeSender{fn: cb.OnSetVolume},
		proxyMode:     cfg.ProxyMode,
		httpClient:    buildMiniCoverClient(cfg.ProxyMode),
		coverCache:    make(map[string]*image.RGBA),
		coverInFlight: make(map[string]bool),
	}
}

func (m *miniWindow) ensureWindows() bool {
	if m.hwnd == 0 {
		ex := uintptr(wsExLayered | wsExTopmost | wsExToolWindow)
		hwnd, err := createLayeredPopupWindow("MusicfoxMiniBarClass", "MusicFoxMini", ex, 0, m.handleMainMessage)
		if err != nil || hwnd == 0 {
			return false
		}
		m.hwnd = hwnd
	}
	if m.volHwnd == 0 {
		exSub := uintptr(wsExLayered | wsExTopmost | wsExToolWindow | wsExNoActivate)
		vh, err := createLayeredPopupWindow("MusicfoxMiniVolumeClass", "MusicFoxMiniVol", exSub, m.hwnd, m.handleVolMessage)
		if err == nil && vh != 0 {
			m.volHwnd = vh
		}
	}
	if m.queueHwnd == 0 {
		exSub := uintptr(wsExLayered | wsExTopmost | wsExToolWindow | wsExNoActivate)
		qh, err := createLayeredPopupWindow("MusicfoxMiniQueueClass", "MusicFoxMiniQueue", exSub, m.hwnd, m.handleQueueMessage)
		if err == nil && qh != 0 {
			m.queueHwnd = qh
		}
	}
	return true
}

func (m *miniWindow) applyConfig(cfg config.Config) {
	m.cfg = cfg
	m.coverMu.Lock()
	if m.proxyMode != cfg.ProxyMode {
		m.proxyMode = cfg.ProxyMode
		m.httpClient = buildMiniCoverClient(cfg.ProxyMode)
	}
	m.coverMu.Unlock()
	if m.visible {
		m.recomputePlacement(false)
		m.renderAll()
	}
}

func (m *miniWindow) updateOverlay(ov OverlayState) {
	lineChanged := m.overlay.Line1 != ov.Line1
	m.overlay = ov
	if m.visible && !m.hovered && lineChanged {
		m.renderMain()
	}
}

func (m *miniWindow) updateShellState(st ShellState, ov OverlayState, cfg config.Config) {
	m.cfg = cfg
	m.overlay = ov
	if st.Volume > 0.01 {
		m.preMuteVol = clampVolume(st.Volume)
	}
	st.Volume = clampVolume(st.Volume)
	if st.PlayMode == "" {
		st.PlayMode = config.NormalizePlayMode(cfg.PlayMode)
	} else {
		st.PlayMode = config.NormalizePlayMode(st.PlayMode)
	}

	prevTrack := m.shell.TrackID
	prevPic := m.shell.PicURL
	prevIdx := m.shell.QueueIndex
	prevQLen := len(m.shell.Queue)
	m.shell = st

	if !st.MiniMode {
		m.hide()
		return
	}

	if st.QueueIndex != prevIdx || st.TrackID != prevTrack || len(st.Queue) != prevQLen {
		m.queueScroll = ensureQueueIndexVisible(m.queueScroll, st.QueueIndex, len(st.Queue))
	}

	wasVisible := m.visible
	if !wasVisible {
		m.show()
	} else {
		if st.TrackID != prevTrack || st.PicURL != prevPic {
			m.requestCoverFetch(st.TrackID, st.PicURL)
		}
		m.renderMain()
		if m.volOpen {
			m.renderVolCapsule()
		}
		if m.queueOpen {
			m.repositionQueueDrawer()
			m.renderQueueDrawer()
		}
	}
}

func (m *miniWindow) show() {
	if !m.ensureWindows() {
		return
	}
	m.recomputePlacement(true)
	m.visible = true
	m.requestCoverFetch(m.shell.TrackID, m.shell.PicURL)
	m.renderMain()
	_, _, _ = procShowWindow.Call(m.hwnd, swShowNA)
	_, _, _ = procSetWindowPos.Call(m.hwnd, hwndTopmost, uintptr(m.winX), uintptr(m.winY), 0, 0, swpNoSize|swpNoActivate)
}

func (m *miniWindow) hide() {
	if !m.visible && m.hwnd == 0 {
		return
	}
	m.visible = false
	m.hovered = false
	m.hoverHit = miniHitNone
	m.dragging = false
	m.dragMoved = false
	m.draggingVol = false
	m.trackingMain = false
	m.trackingVol = false
	m.trackingQ = false
	m.volOpen = false
	m.volFromWheel = false
	m.queueOpen = false
	m.queueHoverRow = -1

	_, _, _ = procReleaseCapture.Call()
	if m.hwnd != 0 {
		_, _, _ = procKillTimer.Call(m.hwnd, timerMiniLeaveCheck)
		_, _, _ = procKillTimer.Call(m.hwnd, timerMiniVolAuto)
	}
	if m.volHwnd != 0 {
		_, _, _ = procShowWindow.Call(m.volHwnd, swHide)
	}
	if m.queueHwnd != 0 {
		_, _, _ = procShowWindow.Call(m.queueHwnd, swHide)
	}
	if m.hwnd != 0 {
		_, _, _ = procShowWindow.Call(m.hwnd, swHide)
	}

	// Release cached DIB bitmaps when hidden.
	m.surf.release()
	m.volSurf.release()
	m.queueSurf.release()
	m.fonts.release()
	m.coverMu.Lock()
	m.scaledCover = nil
	m.scaledCoverKey = ""
	m.scaledCoverPx = 0
	m.coverMu.Unlock()
}

func (m *miniWindow) cleanup() {
	m.hide()
	if m.queueHwnd != 0 {
		destroyLayeredPopupWindow(m.queueHwnd)
		m.queueHwnd = 0
	}
	if m.volHwnd != 0 {
		destroyLayeredPopupWindow(m.volHwnd)
		m.volHwnd = 0
	}
	if m.hwnd != 0 {
		destroyLayeredPopupWindow(m.hwnd)
		m.hwnd = 0
	}
	m.coverMu.Lock()
	clear(m.coverCache)
	m.coverOrder = nil
	clear(m.coverInFlight)
	m.coverMu.Unlock()
}

func (m *miniWindow) ensureTopmost() {
	if !m.visible || m.hwnd == 0 || m.dragging {
		return
	}
	_, _, _ = procSetWindowPos.Call(m.hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	if m.queueOpen && m.queueHwnd != 0 {
		_, _, _ = procSetWindowPos.Call(m.queueHwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
	if m.volOpen && m.volHwnd != 0 {
		_, _, _ = procSetWindowPos.Call(m.volHwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
}

func (m *miniWindow) recomputePlacement(fromConfig bool) {
	pl, pt, pr, pb := PrimaryWorkArea()
	primaryWork := image.Rect(pl, pt, pr, pb)

	var dpi float32
	if fromConfig && m.cfg.MiniX >= 0 && m.cfg.MiniY >= 0 {
		dpi = DPIAtRect(m.cfg.MiniX, m.cfg.MiniY, 336, 54)
	} else if !fromConfig && m.hwnd != 0 {
		dpi = WindowDPI(m.hwnd)
	} else {
		dpi = DPIAtRect(pl, pt, 336, 54)
	}
	if dpi <= 0 {
		dpi = 1.0
	}
	m.dpi = dpi
	m.layout = computeMiniLayout(dpi)

	if fromConfig {
		var targetWork image.Rectangle
		if m.cfg.MiniX >= 0 && m.cfg.MiniY >= 0 {
			wl, wt, wr, wb := MonitorWorkAreaAtPoint(int32(m.cfg.MiniX), int32(m.cfg.MiniY))
			targetWork = image.Rect(wl, wt, wr, wb)
		} else {
			targetWork = primaryWork
		}
		m.winX, m.winY = computeMiniTopBarOrigin(m.cfg.MiniX, m.cfg.MiniY, m.layout.topRect.Dx(), m.layout.topRect.Dy(), dpi, primaryWork, targetWork)
	} else {
		wl, wt, wr, wb := MonitorWorkAreaAtPoint(int32(m.winX), int32(m.winY))
		m.winX, m.winY = clampRectToBounds(m.winX, m.winY, m.layout.topRect.Dx(), m.layout.topRect.Dy(), wl, wt, wr, wb)
	}
}

func (m *miniWindow) currentTopBarScreenRect() image.Rectangle {
	return image.Rect(m.winX, m.winY, m.winX+m.layout.topRect.Dx(), m.winY+m.layout.topRect.Dy())
}

func (m *miniWindow) requestCoverFetch(trackID int64, rawURL string) {
	key := coverCacheKey(trackID, rawURL)
	if key == "" {
		return
	}
	fetchURL := normalizeMiniCoverURL(rawURL)

	m.coverMu.Lock()
	if _, ok := m.coverCache[key]; ok {
		m.coverMu.Unlock()
		return
	}
	if m.coverInFlight[key] {
		m.coverMu.Unlock()
		return
	}
	m.coverInFlight[key] = true
	client := m.httpClient
	hwnd := m.hwnd
	m.coverMu.Unlock()

	go func() {
		defer func() {
			m.coverMu.Lock()
			delete(m.coverInFlight, key)
			m.coverMu.Unlock()
		}()
		resp, err := client.Get(fetchURL)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return
		}
		img, ok := decodeAndScaleSquareCover(data, 120)
		if !ok {
			return
		}

		m.coverMu.Lock()
		if _, dup := m.coverCache[key]; !dup {
			m.coverCache[key] = img
			m.coverOrder = append(m.coverOrder, key)
			for len(m.coverOrder) > 12 {
				evict := m.coverOrder[0]
				m.coverOrder = m.coverOrder[1:]
				delete(m.coverCache, evict)
			}
		}
		m.coverMu.Unlock()

		if hwnd != 0 {
			_, _, _ = procPostMessageW.Call(hwnd, wmAppMiniCoverReady, 0, 0)
		}
	}()
}

func (m *miniWindow) getScaledCover(targetPx int) *image.RGBA {
	key := coverCacheKey(m.shell.TrackID, m.shell.PicURL)
	if key == "" || targetPx <= 0 {
		return nil
	}
	m.coverMu.Lock()
	defer m.coverMu.Unlock()
	if m.scaledCover != nil && m.scaledCoverKey == key && m.scaledCoverPx == targetPx {
		return m.scaledCover
	}
	src, ok := m.coverCache[key]
	if !ok || src == nil {
		return nil
	}
	if src.Bounds().Dx() == targetPx && src.Bounds().Dy() == targetPx {
		m.scaledCover = src
		m.scaledCoverKey = key
		m.scaledCoverPx = targetPx
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, targetPx, targetPx))
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Over, nil)
	m.scaledCover = dst
	m.scaledCoverKey = key
	m.scaledCoverPx = targetPx
	return dst
}

func (m *miniWindow) stripDisplayText() (string, bool) {
	overlaps := (m.queueOpen && !m.queueFlippedUp) || (m.volOpen && !m.volFlippedUp)
	if overlaps {
		return "", false
	}
	if m.hovered {
		return formatTrayTitle(m.shell), true
	}
	line := strings.TrimSpace(m.overlay.Line1)
	if line != "" {
		return line, true
	}
	return "", false
}

func (m *miniWindow) renderAll() {
	m.renderMain()
	if m.volOpen {
		m.renderVolCapsule()
	}
	if m.queueOpen {
		m.renderQueueDrawer()
	}
}

func (m *miniWindow) renderMain() {
	l := m.layout
	if l.winW <= 0 || l.winH <= 0 {
		return
	}
	if !m.surf.ensureSize(l.winW, l.winH) {
		return
	}
	m.fonts.ensure(m.dpi)
	m.surf.clear()

	bgCol := color.NRGBA{R: 0x25, G: 0x27, B: 0x2C, A: 248}
	borderCol := color.NRGBA{R: 0x38, G: 0x3B, B: 0x42, A: 255}
	hoverBtnBg := color.NRGBA{R: 0x35, G: 0x38, B: 0x41, A: 255}
	textCol := color.NRGBA{R: 0xF3, G: 0xF4, B: 0xF6, A: 255}
	mutedCol := color.NRGBA{R: 0x9C, G: 0xA3, B: 0xAF, A: 255}
	accentRed := color.NRGBA{R: 0xEC, G: 0x41, B: 0x41, A: 255}
	accentRedHover := color.NRGBA{R: 0xF5, G: 0x55, B: 0x55, A: 255}

	radius := dpF(8, m.dpi)
	m.surf.fillRoundedRect(l.topRect, radius, bgCol)

	// Album cover on left (clipped inside 1px border on left/top/bottom)
	covInner := image.Rect(l.coverRect.Min.X+1, l.coverRect.Min.Y+1, l.coverRect.Max.X, l.coverRect.Max.Y-1)
	covImg := m.getScaledCover(covInner.Dx())
	if covImg != nil {
		m.surf.drawImageLeftRounded(covInner, radius-1, covImg)
	} else {
		// Placeholder card + music note
		ph := image.NewRGBA(image.Rect(0, 0, covInner.Dx(), covInner.Dy()))
		for i := 0; i < len(ph.Pix); i += 4 {
			ph.Pix[i+0] = 0x2E
			ph.Pix[i+1] = 0x31
			ph.Pix[i+2] = 0x38
			ph.Pix[i+3] = 255
		}
		m.surf.drawImageLeftRounded(covInner, radius-1, ph)
		noteSz := dpPx(22, m.dpi)
		nBox := image.Rect(
			covInner.Min.X+(covInner.Dx()-noteSz)/2,
			covInner.Min.Y+(covInner.Dy()-noteSz)/2,
			covInner.Min.X+(covInner.Dx()+noteSz)/2,
			covInner.Min.Y+(covInner.Dy()+noteSz)/2,
		)
		m.surf.drawIcon(&m.fonts, iconNote, nBox, color.NRGBA{R: 0x7A, G: 0x7F, B: 0x8C, A: 255})
	}
	// 1px vertical separator on right side of cover
	for y := 1; y < l.topRect.Max.Y-1; y++ {
		off := y*m.surf.rgba.Stride + l.coverRect.Max.X*4
		m.surf.rgba.Pix[off+0] = borderCol.R
		m.surf.rgba.Pix[off+1] = borderCol.G
		m.surf.rgba.Pix[off+2] = borderCol.B
		m.surf.rgba.Pix[off+3] = borderCol.A
	}

	// Center: track info when unhovered, transport controls when hovered
	if !m.hovered {
		title := strings.TrimSpace(m.shell.TrackName)
		artist := strings.TrimSpace(m.shell.Artist)
		if title == "" {
			title = "MusicFox"
			artist = "暂无播放"
		}
		m.surf.drawText(m.fonts.title, title, l.titleRect, textCol, alignLeft)
		if artist != "" {
			m.surf.drawText(m.fonts.small, artist, l.artistRect, mutedCol, alignLeft)
		}
	} else {
		iconSz := dpPx(15, m.dpi)
		drawRoundBtn := func(r image.Rectangle, hit miniHitKind, kind vectorIconKind, icCol color.NRGBA) {
			cx := (r.Min.X + r.Max.X) / 2
			cy := (r.Min.Y + r.Max.Y) / 2
			if m.hoverHit == hit {
				m.surf.fillCircle(float32(cx), float32(cy), float32(r.Dx())*0.48, hoverBtnBg)
			}
			m.surf.drawIcon(&m.fonts, kind, image.Rect(cx-iconSz/2, cy-iconSz/2, cx-iconSz/2+iconSz, cy-iconSz/2+iconSz), icCol)
		}
		drawRoundBtn(l.prevBtn, miniHitPrev, iconPrev, textCol)

		// Circled Play / Pause
		pcx := float32(l.playBtn.Min.X+l.playBtn.Max.X) * 0.5
		pcy := float32(l.playBtn.Min.Y+l.playBtn.Max.Y) * 0.5
		circleCol := accentRed
		if m.hoverHit == miniHitPlayPause {
			circleCol = accentRedHover
		}
		m.surf.fillCircle(pcx, pcy, float32(l.playBtn.Dx())*0.47, circleCol)
		pIconSz := dpPx(16, m.dpi)
		pKind := iconPlay
		if m.shell.Playing {
			pKind = iconPause
		}
		pBox := image.Rect(int(pcx)-pIconSz/2, int(pcy)-pIconSz/2, int(pcx)-pIconSz/2+pIconSz, int(pcy)-pIconSz/2+pIconSz)
		m.surf.drawIcon(&m.fonts, pKind, pBox, color.NRGBA{R: 255, G: 255, B: 255, A: 255})

		drawRoundBtn(l.nextBtn, miniHitNext, iconNext, textCol)
	}

	// Right icons: Heart, Volume, Queue
	rIconSz := dpPx(15, m.dpi)
	drawRightIcon := func(r image.Rectangle, hit miniHitKind, active bool, kind vectorIconKind, col color.NRGBA) {
		cx := (r.Min.X + r.Max.X) / 2
		cy := (r.Min.Y + r.Max.Y) / 2
		if m.hoverHit == hit || active {
			m.surf.fillCircle(float32(cx), float32(cy), float32(r.Dx())*0.46, hoverBtnBg)
		}
		m.surf.drawIcon(&m.fonts, kind, image.Rect(cx-rIconSz/2, cy-rIconSz/2, cx-rIconSz/2+rIconSz, cy-rIconSz/2+rIconSz), col)
	}
	likeKind := iconHeartOutline
	likeCol := color.NRGBA{R: 0xC4, G: 0xC8, B: 0xD2, A: 255}
	if m.shell.Liked {
		likeKind = iconHeartFilled
		likeCol = accentRed
	}
	drawRightIcon(l.likeBtn, miniHitLike, false, likeKind, likeCol)

	volKind := iconVolumeUp
	if m.shell.Volume <= 0.005 {
		volKind = iconVolumeOff
	} else if m.shell.Volume < 0.5 {
		volKind = iconVolumeDown
	}
	volCol := color.NRGBA{R: 0xC4, G: 0xC8, B: 0xD2, A: 255}
	if m.volOpen {
		volCol = textCol
	}
	drawRightIcon(l.volBtn, miniHitVolume, m.volOpen, volKind, volCol)

	qCol := color.NRGBA{R: 0xC4, G: 0xC8, B: 0xD2, A: 255}
	if m.queueOpen {
		qCol = accentRed
	}
	drawRightIcon(l.queueBtn, miniHitQueue, m.queueOpen, iconPlaylistQueue, qCol)

	// Far-right 20dp stacked column: vertical divider, horizontal divider, × top, ▢ bottom
	for y := 1; y < l.topRect.Max.Y-1; y++ {
		off := y*m.surf.rgba.Stride + l.colDivX*4
		m.surf.rgba.Pix[off+0] = borderCol.R
		m.surf.rgba.Pix[off+1] = borderCol.G
		m.surf.rgba.Pix[off+2] = borderCol.B
		m.surf.rgba.Pix[off+3] = borderCol.A
	}
	m.surf.drawHLine(l.colDivX, l.topRect.Max.X-1, l.rowDivY, borderCol)

	if m.hoverHit == miniHitCloseToTray {
		hl := image.Rect(l.closeBtn.Min.X+1, l.closeBtn.Min.Y+1, l.closeBtn.Max.X-1, l.closeBtn.Max.Y)
		m.surf.fillRoundedRect(hl, dpF(3, m.dpi), color.NRGBA{R: 0xC8, G: 0x35, B: 0x3A, A: 220})
	}
	if m.hoverHit == miniHitRestoreFull {
		hl := image.Rect(l.restoreBtn.Min.X+1, l.restoreBtn.Min.Y+1, l.restoreBtn.Max.X-1, l.restoreBtn.Max.Y-1)
		m.surf.fillRoundedRect(hl, dpF(3, m.dpi), hoverBtnBg)
	}
	colIconSz := dpPx(11, m.dpi)
	drawColIcon := func(r image.Rectangle, kind vectorIconKind, col color.NRGBA) {
		cx := (r.Min.X + r.Max.X) / 2
		cy := (r.Min.Y + r.Max.Y) / 2
		m.surf.drawIcon(&m.fonts, kind, image.Rect(cx-colIconSz/2, cy-colIconSz/2, cx-colIconSz/2+colIconSz, cy-colIconSz/2+colIconSz), col)
	}
	closeCol := color.NRGBA{R: 0xB8, G: 0xBC, B: 0xC6, A: 255}
	if m.hoverHit == miniHitCloseToTray {
		closeCol = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}
	drawColIcon(l.closeBtn, iconCloseCross, closeCol)
	restoreCol := color.NRGBA{R: 0xB8, G: 0xBC, B: 0xC6, A: 255}
	if m.hoverHit == miniHitRestoreFull {
		restoreCol = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}
	drawColIcon(l.restoreBtn, iconRestoreBox, restoreCol)

	// Top bar outer 1px border (#383B42)
	m.surf.strokeRoundedRect(l.topRect, radius, 1, borderCol)

	// Bottom narrow translucent strip (6dp left/right inset with alpha=0 margins)
	if stripText, showStrip := m.stripDisplayText(); showStrip {
		stripRad := dpF(6, m.dpi)
		m.surf.fillRoundedRect(l.stripRect, stripRad, color.NRGBA{R: 0x1E, G: 0x20, B: 0x25, A: 194})
		m.surf.strokeRoundedRect(l.stripRect, stripRad, 1, color.NRGBA{R: 0x38, G: 0x3B, B: 0x42, A: 140})
		txtBox := image.Rect(l.stripRect.Min.X+dpPx(10, m.dpi), l.stripRect.Min.Y, l.stripRect.Max.X-dpPx(10, m.dpi), l.stripRect.Max.Y)
		m.surf.drawText(m.fonts.small, stripText, txtBox, color.NRGBA{R: 0xE5, G: 0xE7, B: 0xEB, A: 255}, alignCenter)
	}

	m.surf.commit(m.hwnd, m.winX, m.winY)
}

func (m *miniWindow) openVolCapsule(fromWheel bool) {
	if m.volHwnd == 0 {
		return
	}
	m.volFromWheel = fromWheel
	if !m.volOpen {
		m.volOpen = true
		m.repositionVolCapsule()
		m.renderMain() // hide bottom strip if capsule overlaps it
	}
	m.renderVolCapsule()
	_, _, _ = procShowWindow.Call(m.volHwnd, swShowNA)
	_, _, _ = procSetWindowPos.Call(m.volHwnd, hwndTopmost, uintptr(m.volX), uintptr(m.volY), 0, 0, swpNoSize|swpNoActivate)
	if fromWheel && m.hwnd != 0 {
		_, _, _ = procSetTimer.Call(m.hwnd, timerMiniVolAuto, 1600, 0)
	}
}

func (m *miniWindow) closeVolCapsule() {
	if !m.volOpen {
		return
	}
	m.volOpen = false
	m.volFromWheel = false
	m.draggingVol = false
	if m.hwnd != 0 {
		_, _, _ = procKillTimer.Call(m.hwnd, timerMiniVolAuto)
	}
	if m.volHwnd != 0 {
		_, _, _ = procShowWindow.Call(m.volHwnd, swHide)
	}
	m.volSurf.release()
	if m.visible {
		m.renderMain()
	}
}

func (m *miniWindow) repositionVolCapsule() {
	m.volW = dpPx(miniVolCapWDP, m.dpi)
	m.volH = dpPx(miniVolCapHDP, m.dpi)
	trackL := dpPx(14, m.dpi)
	pctW := dpPx(36, m.dpi)
	trackR := m.volW - pctW - dpPx(10, m.dpi)
	trackH := dpPx(4, m.dpi)
	midY := m.volH / 2
	m.volTrackRect = image.Rect(trackL, midY-trackH/2, trackR, midY+(trackH+1)/2)
	m.volPctRect = image.Rect(m.volW-pctW-dpPx(8, m.dpi), 0, m.volW-dpPx(8, m.dpi), m.volH)

	wl, wt, wr, wb := MonitorWorkAreaAtPoint(int32(m.winX+m.layout.topRect.Dx()/2), int32(m.winY+m.layout.topRect.Dy()/2))
	work := image.Rect(wl, wt, wr, wb)
	volBtnCenterX := m.winX + (m.layout.volBtn.Min.X+m.layout.volBtn.Max.X)/2
	preferAbove := m.queueOpen && !m.queueFlippedUp
	m.volX, m.volY, m.volFlippedUp = computeMiniVolumePlacement(m.currentTopBarScreenRect(), m.volW, m.volH, volBtnCenterX, m.dpi, work, preferAbove)
}

func (m *miniWindow) renderVolCapsule() {
	if m.volW <= 0 || m.volH <= 0 || !m.volOpen {
		return
	}
	if !m.volSurf.ensureSize(m.volW, m.volH) {
		return
	}
	m.fonts.ensure(m.dpi)
	m.volSurf.clear()

	bg := color.NRGBA{R: 0x1E, G: 0x20, B: 0x25, A: 235}
	border := color.NRGBA{R: 0x38, G: 0x3B, B: 0x42, A: 255}
	accentRed := color.NRGBA{R: 0xEC, G: 0x41, B: 0x41, A: 255}
	textCol := color.NRGBA{R: 0xE5, G: 0xE7, B: 0xEB, A: 255}

	panel := image.Rect(0, 0, m.volW, m.volH)
	rad := float32(m.volH) * 0.5
	m.volSurf.fillRoundedRect(panel, rad, bg)
	m.volSurf.strokeRoundedRect(panel, rad, 1, border)

	tr := m.volTrackRect
	tRad := float32(tr.Dy()) * 0.5
	m.volSurf.fillRoundedRect(tr, tRad, color.NRGBA{R: 0x4B, G: 0x55, B: 0x63, A: 255})
	v := clampVolume(m.shell.Volume)
	fillW := int(math.Round(float64(tr.Dx()) * v))
	if fillW > 0 {
		m.volSurf.fillRoundedRect(image.Rect(tr.Min.X, tr.Min.Y, tr.Min.X+fillW, tr.Max.Y), tRad, accentRed)
	}
	kx := float32(tr.Min.X) + float32(tr.Dx())*float32(v)
	ky := float32(tr.Min.Y+tr.Max.Y) * 0.5
	m.volSurf.fillCircle(kx, ky, dpF(5.5, m.dpi), color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	m.volSurf.fillCircle(kx, ky, dpF(2.2, m.dpi), accentRed)

	pct := int(math.Round(v * 100))
	m.volSurf.drawText(m.fonts.small, fmt.Sprintf("%d%%", pct), m.volPctRect, textCol, alignRight)
	m.volSurf.commit(m.volHwnd, m.volX, m.volY)
}

func (m *miniWindow) toggleQueueDrawer() {
	if m.queueOpen {
		m.closeQueueDrawer()
	} else {
		m.openQueueDrawer()
	}
}

func (m *miniWindow) openQueueDrawer() {
	if m.queueHwnd == 0 {
		return
	}
	m.queueOpen = true
	m.queueHoverRow = -1
	m.queueScroll = ensureQueueIndexVisible(m.queueScroll, m.shell.QueueIndex, len(m.shell.Queue))
	m.repositionQueueDrawer()
	if m.volOpen {
		m.repositionVolCapsule()
		m.renderVolCapsule()
		_, _, _ = procSetWindowPos.Call(m.volHwnd, hwndTopmost, uintptr(m.volX), uintptr(m.volY), 0, 0, swpNoSize|swpNoActivate)
	}
	m.renderMain()
	m.renderQueueDrawer()
	_, _, _ = procShowWindow.Call(m.queueHwnd, swShowNA)
	_, _, _ = procSetWindowPos.Call(m.queueHwnd, hwndTopmost, uintptr(m.queueX), uintptr(m.queueY), 0, 0, swpNoSize|swpNoActivate)
}

func (m *miniWindow) closeQueueDrawer() {
	if !m.queueOpen {
		return
	}
	m.queueOpen = false
	m.queueHoverRow = -1
	m.trackingQ = false
	if m.queueHwnd != 0 {
		_, _, _ = procShowWindow.Call(m.queueHwnd, swHide)
	}
	m.queueSurf.release()
	if m.visible {
		m.renderMain()
	}
}

func (m *miniWindow) repositionQueueDrawer() {
	m.queueLayout = computeMiniQueueLayout(len(m.shell.Queue), m.dpi)
	wl, wt, wr, wb := MonitorWorkAreaAtPoint(int32(m.winX+m.layout.topRect.Dx()/2), int32(m.winY+m.layout.topRect.Dy()/2))
	work := image.Rect(wl, wt, wr, wb)
	m.queueX, m.queueY, m.queueFlippedUp = computeMiniQueuePlacement(m.currentTopBarScreenRect(), m.queueLayout.width, m.queueLayout.height, m.dpi, work)
}

func (m *miniWindow) renderQueueDrawer() {
	ql := m.queueLayout
	if !m.queueOpen || ql.width <= 0 || ql.height <= 0 {
		return
	}
	if !m.queueSurf.ensureSize(ql.width, ql.height) {
		return
	}
	m.fonts.ensure(m.dpi)
	m.queueSurf.clear()

	bg := color.NRGBA{R: 0x20, G: 0x22, B: 0x26, A: 224} // 88% alpha
	border := color.NRGBA{R: 0x38, G: 0x3B, B: 0x42, A: 255}
	activeRowBg := color.NRGBA{R: 0x2B, G: 0x2E, B: 0x36, A: 245}
	hoverRowBg := color.NRGBA{R: 0x27, G: 0x29, B: 0x31, A: 230}
	divCol := color.NRGBA{R: 255, G: 255, B: 255, A: 14}
	textCol := color.NRGBA{R: 0xF3, G: 0xF4, B: 0xF6, A: 255}
	mutedCol := color.NRGBA{R: 0x9C, G: 0xA3, B: 0xAF, A: 255}
	idxCol := color.NRGBA{R: 0x6B, G: 0x72, B: 0x80, A: 255}
	accentRed := color.NRGBA{R: 0xEC, G: 0x41, B: 0x41, A: 255}

	panel := image.Rect(0, 0, ql.width, ql.height)
	rad := dpF(8, m.dpi)
	m.queueSurf.fillRoundedRect(panel, rad, bg)
	m.queueSurf.strokeRoundedRect(panel, rad, 1, border)

	total := len(m.shell.Queue)
	if total == 0 {
		m.queueSurf.drawText(m.fonts.body, "播放队列为空", panel, mutedCol, alignCenter)
		m.queueSurf.commit(m.queueHwnd, m.queueX, m.queueY)
		return
	}

	m.queueScroll = clampQueueScroll(m.queueScroll, total)
	hasScroll := total > miniQueueMaxVis
	scrollW := 0
	if hasScroll {
		scrollW = dpPx(7, m.dpi)
	}
	rowRad := dpF(5, m.dpi)
	indSz := dpPx(12, m.dpi)
	numW := dpPx(26, m.dpi)

	for vis := 0; vis < ql.visCount; vis++ {
		idx := m.queueScroll + vis
		if idx >= total {
			break
		}
		item := m.shell.Queue[idx]
		y0 := ql.padY + vis*ql.rowH
		y1 := y0 + ql.rowH
		rowRect := image.Rect(ql.padX, y0, ql.width-ql.padX-scrollW, y1)

		isActive := idx == m.shell.QueueIndex
		if isActive {
			m.queueSurf.fillRoundedRect(rowRect, rowRad, activeRowBg)
		} else if idx == m.queueHoverRow {
			m.queueSurf.fillRoundedRect(rowRect, rowRad, hoverRowBg)
		}

		leftRect := image.Rect(rowRect.Min.X+dpPx(6, m.dpi), y0, rowRect.Min.X+dpPx(6, m.dpi)+numW, y1)
		titleColor := textCol
		if isActive {
			titleColor = accentRed
			ic := iconPlay
			if m.shell.Playing {
				ic = iconPause
			}
			cx := (leftRect.Min.X + leftRect.Max.X) / 2
			cy := (leftRect.Min.Y + leftRect.Max.Y) / 2
			m.queueSurf.drawIcon(&m.fonts, ic, image.Rect(cx-indSz/2, cy-indSz/2, cx-indSz/2+indSz, cy-indSz/2+indSz), accentRed)
		} else {
			m.queueSurf.drawText(m.fonts.small, strconv.Itoa(idx+1), leftRect, idxCol, alignCenter)
		}

		contentLeft := leftRect.Max.X + dpPx(4, m.dpi)
		contentRight := rowRect.Max.X - dpPx(8, m.dpi)
		availW := contentRight - contentLeft
		artistW := availW * 34 / 100
		if artistW < dpPx(64, m.dpi) {
			artistW = dpPx(64, m.dpi)
		}
		artistRect := image.Rect(contentRight-artistW, y0, contentRight, y1)
		nameRect := image.Rect(contentLeft, y0, artistRect.Min.X-dpPx(8, m.dpi), y1)

		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = "未知曲目"
		}
		m.queueSurf.drawText(m.fonts.body, name, nameRect, titleColor, alignLeft)
		if artist := strings.TrimSpace(item.Artist); artist != "" {
			m.queueSurf.drawText(m.fonts.small, artist, artistRect, mutedCol, alignRight)
		}

		if vis < ql.visCount-1 {
			m.queueSurf.drawHLine(rowRect.Min.X+dpPx(8, m.dpi), rowRect.Max.X-dpPx(8, m.dpi), y1-1, divCol)
		}
	}

	if hasScroll {
		trackX0 := ql.width - dpPx(6, m.dpi)
		trackX1 := ql.width - dpPx(3, m.dpi)
		trackY0 := ql.padY + dpPx(4, m.dpi)
		trackY1 := ql.height - ql.padY - dpPx(4, m.dpi)
		trackH := trackY1 - trackY0
		if trackH > 8 {
			thumbH := (trackH * miniQueueMaxVis) / total
			if thumbH < dpPx(18, m.dpi) {
				thumbH = dpPx(18, m.dpi)
			}
			maxOff := total - miniQueueMaxVis
			thumbY := trackY0
			if maxOff > 0 {
				thumbY += ((trackH - thumbH) * m.queueScroll) / maxOff
			}
			m.queueSurf.fillRoundedRect(image.Rect(trackX0, thumbY, trackX1, thumbY+thumbH), dpF(1.5, m.dpi), color.NRGBA{R: 0x8E, G: 0x94, B: 0xA0, A: 160})
		}
	}

	m.queueSurf.commit(m.queueHwnd, m.queueX, m.queueY)
}

func (m *miniWindow) toggleMute() {
	if m.shell.Volume > 0.01 {
		m.preMuteVol = m.shell.Volume
		m.shell.Volume = 0
	} else {
		rest := m.preMuteVol
		if rest <= 0.01 {
			rest = 0.5
		}
		m.shell.Volume = rest
	}
	m.volSender.send(m.shell.Volume)
	m.renderMain()
	if m.volOpen {
		m.renderVolCapsule()
	}
}

func (m *miniWindow) adjustVolumeWheel(delta int16) {
	steps := float64(delta) / 120.0
	if steps == 0 {
		return
	}
	next := clampVolume(m.shell.Volume + steps*0.05)
	if next > 0.01 {
		m.preMuteVol = next
	}
	m.shell.Volume = next
	m.volSender.send(next)
	m.openVolCapsule(true)
	m.renderMain()
}

func (m *miniWindow) refreshHoverOrScheduleLeave() {
	if m.dragging || m.draggingVol {
		return
	}
	_, _, inMain := cursorPosInWindow(m.hwnd)
	_, _, inVol := cursorPosInWindow(m.volHwnd)
	if !m.volOpen {
		inVol = false
	}
	if inMain || inVol {
		return
	}
	if m.hwnd != 0 {
		_, _, _ = procSetTimer.Call(m.hwnd, timerMiniLeaveCheck, 90, 0)
	}
}

func (m *miniWindow) handleMainMessage(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	switch uMsg {
	case wmMouseActivate:
		return maNoActivate

	case wmAppMiniCoverReady:
		if m.visible {
			m.renderMain()
		}
		return 0

	case wmSetCursor:
		if uint16(lParam&0xffff) == htClient {
			cur := m.cursorArrow
			switch {
			case m.dragging:
				cur = m.cursorMove
			case m.hoverHit != miniHitNone && m.hoverHit != miniHitDrag && m.hoverHit != miniHitStrip:
				cur = m.cursorHand
			}
			if cur != 0 {
				_, _, _ = procSetCursor.Call(cur)
			}
			return 1
		}

	case wmMouseMove:
		if !m.trackingMain {
			m.trackingMain = true
			requestMouseLeave(hwnd)
		}
		_, _, _ = procKillTimer.Call(hwnd, timerMiniLeaveCheck)

		if m.dragging {
			var pt point
			_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			dx := pt.X - m.dragCurX
			dy := pt.Y - m.dragCurY
			if !m.dragMoved && exceedDragThreshold(dx, dy, m.dpi) {
				m.dragMoved = true
			}
			if m.dragMoved {
				wl, wt, wr, wb := MonitorWorkAreaAtPoint(pt.X, pt.Y)
				nx := m.dragWinX + int(dx)
				ny := m.dragWinY + int(dy)
				nx, ny = clampRectToBounds(nx, ny, m.layout.topRect.Dx(), m.layout.topRect.Dy(), wl, wt, wr, wb)
				if nx != m.winX || ny != m.winY {
					m.winX = nx
					m.winY = ny
					_, _, _ = procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(m.winX), uintptr(m.winY), 0, 0, swpNoSize|swpNoActivate)
					if m.queueOpen && m.queueHwnd != 0 {
						m.repositionQueueDrawer()
						_, _, _ = procSetWindowPos.Call(m.queueHwnd, hwndTopmost, uintptr(m.queueX), uintptr(m.queueY), 0, 0, swpNoSize|swpNoActivate)
					}
				}
			}
			return 0
		}

		px, py := lParamClientXY(lParam)
		_, stripVis := m.stripDisplayText()
		wasHovered := m.hovered
		m.hovered = true
		hit := hitTestMiniTopBar(m.layout, true, stripVis, px, py)
		needRender := !wasHovered || hit != m.hoverHit
		m.hoverHit = hit

		if hit == miniHitVolume {
			_, _, _ = procKillTimer.Call(hwnd, timerMiniVolAuto)
			m.openVolCapsule(false)
			needRender = false
		} else if m.volOpen && !m.volFromWheel {
			if hit != miniHitDrag && hit != miniHitStrip {
				_, _, _ = procKillTimer.Call(hwnd, timerMiniVolAuto)
				m.closeVolCapsule()
				needRender = false
			} else {
				_, _, inVol := cursorPosInWindow(m.volHwnd)
				if !inVol {
					_, _, _ = procSetTimer.Call(hwnd, timerMiniVolAuto, 180, 0)
				}
			}
		}

		if needRender {
			m.renderMain()
		}
		return 0

	case wmMouseLeave:
		m.trackingMain = false
		m.hoverHit = miniHitNone
		m.refreshHoverOrScheduleLeave()
		if m.visible {
			m.renderMain()
		}
		return 0

	case wmTimer:
		switch wParam {
		case timerMiniLeaveCheck:
			_, _, _ = procKillTimer.Call(hwnd, timerMiniLeaveCheck)
			if m.dragging || m.draggingVol {
				return 0
			}
			_, _, inMain := cursorPosInWindow(hwnd)
			_, _, inVol := cursorPosInWindow(m.volHwnd)
			if !m.volOpen {
				inVol = false
			}
			if !inMain && !inVol {
				changed := m.hovered || (m.volOpen && !m.volFromWheel)
				m.hovered = false
				m.hoverHit = miniHitNone
				if m.volOpen && !m.volFromWheel {
					m.closeVolCapsule()
				} else if changed && m.visible {
					m.renderMain()
				}
			}
		case timerMiniVolAuto:
			_, _, _ = procKillTimer.Call(hwnd, timerMiniVolAuto)
			if m.volOpen && !m.draggingVol {
				_, _, inVol := cursorPosInWindow(m.volHwnd)
				if !inVol && m.hoverHit != miniHitVolume {
					m.closeVolCapsule()
				}
			}
		}
		return 0

	case wmLButtonDown:
		px, py := lParamClientXY(lParam)
		_, stripVis := m.stripDisplayText()
		hit := hitTestMiniTopBar(m.layout, m.hovered, stripVis, px, py)
		if hit == miniHitDrag {
			var pt point
			_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			m.dragging = true
			m.dragMoved = false
			m.dragCurX = pt.X
			m.dragCurY = pt.Y
			m.dragWinX = m.winX
			m.dragWinY = m.winY
			if m.volOpen {
				m.closeVolCapsule()
			}
			if m.cursorMove != 0 {
				_, _, _ = procSetCursor.Call(m.cursorMove)
			}
			_, _, _ = procSetCapture.Call(hwnd)
		}
		return 0

	case wmLButtonUp:
		if m.dragging {
			moved := m.dragMoved || m.winX != m.dragWinX || m.winY != m.dragWinY
			m.dragging = false
			m.dragMoved = false
			_, _, _ = procReleaseCapture.Call()
			if m.cursorArrow != 0 {
				_, _, _ = procSetCursor.Call(m.cursorArrow)
			}
			if moved {
				m.cfg.MiniX = m.winX
				m.cfg.MiniY = m.winY
				if m.cb.OnMiniPosSaved != nil {
					x, y := m.winX, m.winY
					go m.cb.OnMiniPosSaved(x, y)
				}
			}
			return 0
		}
		px, py := lParamClientXY(lParam)
		_, stripVis := m.stripDisplayText()
		hit := hitTestMiniTopBar(m.layout, m.hovered, stripVis, px, py)
		m.executeTopBarClick(hit)
		return 0

	case wmCancelMode, wmCaptureChanged:
		if m.dragging && (uMsg == wmCancelMode || lParam != hwnd) {
			moved := m.dragMoved || m.winX != m.dragWinX || m.winY != m.dragWinY
			m.dragging = false
			m.dragMoved = false
			if moved {
				m.cfg.MiniX = m.winX
				m.cfg.MiniY = m.winY
				if m.cb.OnMiniPosSaved != nil {
					x, y := m.winX, m.winY
					go m.cb.OnMiniPosSaved(x, y)
				}
			}
		}
		return 0

	case wmMouseWheel:
		delta := int16(wParam >> 16)
		m.adjustVolumeWheel(delta)
		return 0

	case wmDestroy:
		m.surf.release()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return r
}

func (m *miniWindow) executeTopBarClick(hit miniHitKind) {
	switch hit {
	case miniHitPrev:
		if m.cb.OnPrev != nil {
			go m.cb.OnPrev()
		}
	case miniHitPlayPause:
		m.shell.Playing = !m.shell.Playing
		m.renderMain()
		if m.cb.OnToggle != nil {
			go m.cb.OnToggle()
		}
	case miniHitNext:
		if m.cb.OnNext != nil {
			go m.cb.OnNext()
		}
	case miniHitLike:
		m.shell.Liked = !m.shell.Liked
		m.renderMain()
		if m.cb.OnLike != nil {
			go m.cb.OnLike()
		}
	case miniHitVolume:
		m.toggleMute()
	case miniHitQueue:
		m.toggleQueueDrawer()
	case miniHitCloseToTray:
		m.hide()
		if m.cb.OnCloseMiniToTray != nil {
			go m.cb.OnCloseMiniToTray()
		}
	case miniHitRestoreFull:
		m.hide()
		if m.cb.OnSetMiniMode != nil {
			go m.cb.OnSetMiniMode(false)
		}
	}
}

func (m *miniWindow) handleVolMessage(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	switch uMsg {
	case wmMouseActivate:
		return maNoActivate

	case wmSetCursor:
		if uint16(lParam&0xffff) == htClient && m.cursorHand != 0 {
			_, _, _ = procSetCursor.Call(m.cursorHand)
			return 1
		}

	case wmMouseMove:
		if !m.trackingVol {
			m.trackingVol = true
			requestMouseLeave(hwnd)
		}
		if m.hwnd != 0 {
			_, _, _ = procKillTimer.Call(m.hwnd, timerMiniLeaveCheck)
			_, _, _ = procKillTimer.Call(m.hwnd, timerMiniVolAuto)
		}
		m.hovered = true
		if m.draggingVol {
			px, _ := lParamClientXY(lParam)
			v := volumeFromSliderX(m.volTrackRect, px)
			if v > 0.01 {
				m.preMuteVol = v
			}
			m.shell.Volume = v
			m.volSender.send(v)
			m.renderVolCapsule()
			m.renderMain()
		}
		return 0

	case wmMouseLeave:
		m.trackingVol = false
		if !m.draggingVol {
			m.refreshHoverOrScheduleLeave()
			if m.volFromWheel && m.hwnd != 0 {
				_, _, _ = procSetTimer.Call(m.hwnd, timerMiniVolAuto, 900, 0)
			}
		}
		return 0

	case wmLButtonDown:
		px, _ := lParamClientXY(lParam)
		m.draggingVol = true
		_, _, _ = procSetCapture.Call(hwnd)
		v := volumeFromSliderX(m.volTrackRect, px)
		if v > 0.01 {
			m.preMuteVol = v
		}
		m.shell.Volume = v
		m.volSender.send(v)
		m.renderVolCapsule()
		m.renderMain()
		return 0

	case wmLButtonUp:
		if m.draggingVol {
			px, _ := lParamClientXY(lParam)
			m.draggingVol = false
			_, _, _ = procReleaseCapture.Call()
			v := volumeFromSliderX(m.volTrackRect, px)
			if v > 0.01 {
				m.preMuteVol = v
			}
			m.shell.Volume = v
			m.volSender.send(v)
			m.renderVolCapsule()
			m.renderMain()
			m.refreshHoverOrScheduleLeave()
		}
		return 0

	case wmCancelMode, wmCaptureChanged:
		if m.draggingVol && (uMsg == wmCancelMode || lParam != hwnd) {
			m.draggingVol = false
			m.refreshHoverOrScheduleLeave()
		}
		return 0

	case wmMouseWheel:
		delta := int16(wParam >> 16)
		m.adjustVolumeWheel(delta)
		return 0

	case wmDestroy:
		m.volSurf.release()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return r
}

func (m *miniWindow) handleQueueMessage(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	switch uMsg {
	case wmMouseActivate:
		return maNoActivate

	case wmSetCursor:
		if uint16(lParam&0xffff) == htClient {
			cur := m.cursorArrow
			if m.queueHoverRow >= 0 && m.cursorHand != 0 {
				cur = m.cursorHand
			}
			if cur != 0 {
				_, _, _ = procSetCursor.Call(cur)
			}
			return 1
		}

	case wmMouseMove:
		if !m.trackingQ {
			m.trackingQ = true
			requestMouseLeave(hwnd)
		}
		px, py := lParamClientXY(lParam)
		idx := hitTestMiniQueueRow(m.queueLayout, m.queueScroll, len(m.shell.Queue), px, py)
		if idx != m.queueHoverRow {
			m.queueHoverRow = idx
			m.renderQueueDrawer()
		}
		return 0

	case wmMouseLeave:
		m.trackingQ = false
		if m.queueHoverRow != -1 {
			m.queueHoverRow = -1
			m.renderQueueDrawer()
		}
		return 0

	case wmLButtonUp:
		px, py := lParamClientXY(lParam)
		idx := hitTestMiniQueueRow(m.queueLayout, m.queueScroll, len(m.shell.Queue), px, py)
		if idx >= 0 && idx < len(m.shell.Queue) {
			if m.cb.OnPlayQueueIndex != nil {
				go m.cb.OnPlayQueueIndex(idx)
			}
		}
		return 0

	case wmMouseWheel:
		if len(m.shell.Queue) > miniQueueMaxVis {
			delta := int16(wParam >> 16)
			step := -1
			if delta > 0 {
				step = 1
			}
			// Positive delta = wheel up = scroll up (decrease offset).
			next := clampQueueScroll(m.queueScroll-step*2, len(m.shell.Queue))
			if next != m.queueScroll {
				m.queueScroll = next
				m.renderQueueDrawer()
			}
		}
		return 0

	case wmDestroy:
		m.queueSurf.release()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return r
}
