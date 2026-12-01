//go:build windows

package win32

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

const (
	timerTraySubmenuClose = 101
)

type trayHitKind int

const (
	trayHitNone trayHitKind = iota
	trayHitTrackTitle
	trayHitPrev
	trayHitPlayPause
	trayHitNext
	trayHitLike
	trayHitVolumeIcon
	trayHitVolumeSlider
	trayHitPlayMode
	trayHitMiniMode
	trayHitLyricEnabled
	trayHitLyricLock
	trayHitSettings
	trayHitQuit
)

type trayCardLayout struct {
	width       int
	height      int
	dpi         float32
	volExpanded bool

	padX int
	padY int

	row1Rect     image.Rectangle
	div1Y        int
	row2Rect     image.Rectangle
	iconRects    [5]image.Rectangle
	volRowRect   image.Rectangle
	volHitRect   image.Rectangle
	volTrackRect image.Rectangle
	volPctRect   image.Rectangle
	div2Y        int
	row3Rect     image.Rectangle
	row4Rect     image.Rectangle
	div3Y        int
	row5Rect     image.Rectangle
	row6Rect     image.Rectangle
	div4Y        int
	row7Rect     image.Rectangle
	row8Rect     image.Rectangle
}

type traySubmenuLayout struct {
	width     int
	height    int
	dpi       float32
	padX      int
	padY      int
	itemRects [4]image.Rectangle
}

var trayPlayModeOptions = [4]struct {
	mode  string
	label string
	icon  vectorIconKind
}{
	{mode: "loop", label: "列表循环", icon: iconLoop},
	{mode: "single", label: "单曲循环", icon: iconSingle},
	{mode: "shuffle", label: "随机播放", icon: iconShuffle},
	{mode: "list", label: "顺序播放", icon: iconOrderList},
}

func playModeLabelAndIcon(mode string) (string, vectorIconKind) {
	norm := config.NormalizePlayMode(mode)
	for _, opt := range trayPlayModeOptions {
		if opt.mode == norm {
			return opt.label, opt.icon
		}
	}
	return "列表循环", iconLoop
}

func formatTrayTitle(st ShellState) string {
	title := strings.TrimSpace(st.TrackName)
	artist := strings.TrimSpace(st.Artist)
	if title == "" {
		return "MusicFox"
	}
	if artist != "" {
		return title + " - " + artist
	}
	return title
}

func computeTrayCardLayout(dpi float32, volExpanded bool) trayCardLayout {
	if dpi <= 0 {
		dpi = 1.0
	}
	padX := dpPx(8, dpi)
	padY := dpPx(7, dpi)
	w := dpPx(228, dpi)
	innerW := w - 2*padX
	divH := dpPx(9, dpi)
	rowH := dpPx(32, dpi)

	y := padY
	row1 := image.Rect(padX, y, w-padX, y+dpPx(34, dpi))
	y = row1.Max.Y

	div1Y := y + divH/2
	y += divH

	row2 := image.Rect(padX, y, w-padX, y+dpPx(36, dpi))
	var iconRects [5]image.Rectangle
	for i := 0; i < 5; i++ {
		x0 := padX + (innerW*i)/5
		x1 := padX + (innerW*(i+1))/5
		iconRects[i] = image.Rect(x0, row2.Min.Y, x1, row2.Max.Y)
	}
	y = row2.Max.Y

	var volRow, volHit, volTrack, volPct image.Rectangle
	if volExpanded {
		volRow = image.Rect(padX, y, w-padX, y+dpPx(30, dpi))
		pctW := dpPx(38, dpi)
		trackPadL := dpPx(10, dpi)
		trackPadR := dpPx(6, dpi)
		trackH := dpPx(4, dpi)
		midY := (volRow.Min.Y + volRow.Max.Y) / 2
		tLeft := volRow.Min.X + trackPadL
		tRight := volRow.Max.X - pctW - trackPadR
		volTrack = image.Rect(tLeft, midY-trackH/2, tRight, midY+(trackH+1)/2)
		volHit = image.Rect(tLeft-dpPx(6, dpi), volRow.Min.Y, tRight+dpPx(6, dpi), volRow.Max.Y)
		volPct = image.Rect(volRow.Max.X-pctW, volRow.Min.Y, volRow.Max.X-dpPx(6, dpi), volRow.Max.Y)
		y = volRow.Max.Y
	}

	div2Y := y + divH/2
	y += divH

	row3 := image.Rect(padX, y, w-padX, y+rowH)
	y = row3.Max.Y
	row4 := image.Rect(padX, y, w-padX, y+rowH)
	y = row4.Max.Y

	div3Y := y + divH/2
	y += divH

	row5 := image.Rect(padX, y, w-padX, y+rowH)
	y = row5.Max.Y
	row6 := image.Rect(padX, y, w-padX, y+rowH)
	y = row6.Max.Y

	div4Y := y + divH/2
	y += divH

	row7 := image.Rect(padX, y, w-padX, y+rowH)
	y = row7.Max.Y
	row8 := image.Rect(padX, y, w-padX, y+rowH)
	y = row8.Max.Y + padY

	return trayCardLayout{
		width:        w,
		height:       y,
		dpi:          dpi,
		volExpanded:  volExpanded,
		padX:         padX,
		padY:         padY,
		row1Rect:     row1,
		div1Y:        div1Y,
		row2Rect:     row2,
		iconRects:    iconRects,
		volRowRect:   volRow,
		volHitRect:   volHit,
		volTrackRect: volTrack,
		volPctRect:   volPct,
		div2Y:        div2Y,
		row3Rect:     row3,
		row4Rect:     row4,
		div3Y:        div3Y,
		row5Rect:     row5,
		row6Rect:     row6,
		div4Y:        div4Y,
		row7Rect:     row7,
		row8Rect:     row8,
	}
}

func computeTraySubmenuLayout(dpi float32) traySubmenuLayout {
	if dpi <= 0 {
		dpi = 1.0
	}
	w := dpPx(136, dpi)
	padX := dpPx(6, dpi)
	padY := dpPx(6, dpi)
	rowH := dpPx(32, dpi)
	var rects [4]image.Rectangle
	y := padY
	for i := 0; i < 4; i++ {
		rects[i] = image.Rect(padX, y, w-padX, y+rowH)
		y += rowH
	}
	return traySubmenuLayout{
		width:     w,
		height:    y + padY,
		dpi:       dpi,
		padX:      padX,
		padY:      padY,
		itemRects: rects,
	}
}

func computeTrayPopupOrigin(cursorX, cursorY, cardW, cardH int, dpi float32, work image.Rectangle) (int, int) {
	gap := dpPx(8, dpi)
	x := cursorX - cardW/2
	y := cursorY - cardH - gap
	if y < work.Min.Y && cursorY+gap+cardH <= work.Max.Y {
		y = cursorY + gap
	}
	return clampRectToBounds(x, y, cardW, cardH, work.Min.X, work.Min.Y, work.Max.X, work.Max.Y)
}

func computeTraySubmenuOrigin(cardRect image.Rectangle, row3MinY int, subW, subH int, dpi float32, work image.Rectangle) (int, int) {
	gap := dpPx(4, dpi)
	x := cardRect.Max.X + gap
	if x+subW > work.Max.X {
		x = cardRect.Min.X - subW - gap
	}
	y := cardRect.Min.Y + row3MinY - dpPx(6, dpi)
	return clampRectToBounds(x, y, subW, subH, work.Min.X, work.Min.Y, work.Max.X, work.Max.Y)
}

func hitTestTrayCard(l trayCardLayout, px, py int) trayHitKind {
	pt := image.Pt(px, py)
	if pt.In(l.row1Rect) {
		return trayHitTrackTitle
	}
	for i, r := range l.iconRects {
		if pt.In(r) {
			switch i {
			case 0:
				return trayHitPrev
			case 1:
				return trayHitPlayPause
			case 2:
				return trayHitNext
			case 3:
				return trayHitLike
			case 4:
				return trayHitVolumeIcon
			}
		}
	}
	if l.volExpanded && pt.In(l.volHitRect) {
		return trayHitVolumeSlider
	}
	if pt.In(l.row3Rect) {
		return trayHitPlayMode
	}
	if pt.In(l.row4Rect) {
		return trayHitMiniMode
	}
	if pt.In(l.row5Rect) {
		return trayHitLyricEnabled
	}
	if pt.In(l.row6Rect) {
		return trayHitLyricLock
	}
	if pt.In(l.row7Rect) {
		return trayHitSettings
	}
	if pt.In(l.row8Rect) {
		return trayHitQuit
	}
	return trayHitNone
}

func hitTestTraySubmenu(l traySubmenuLayout, px, py int) int {
	pt := image.Pt(px, py)
	for i, r := range l.itemRects {
		if pt.In(r) {
			return i
		}
	}
	return -1
}

func isTrayLowerMenuHit(hit trayHitKind) bool {
	switch hit {
	case trayHitPlayMode, trayHitMiniMode, trayHitLyricEnabled, trayHitLyricLock, trayHitSettings, trayHitQuit:
		return true
	default:
		return false
	}
}

func volumeFromSliderX(track image.Rectangle, px int) float64 {
	if track.Dx() <= 0 {
		return 0
	}
	ratio := float64(px-track.Min.X) / float64(track.Dx())
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	return ratio
}

func clampVolume(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

type trayPopup struct {
	ownerHwnd uintptr
	cb        ActionCallbacks

	hwnd    uintptr
	subHwnd uintptr
	visible bool

	cfg   config.Config
	shell ShellState

	dpi       float32
	workArea  image.Rectangle
	anchorX   int
	anchorY   int
	cardX     int
	cardY     int
	subX      int
	subY      int
	layout    trayCardLayout
	subLayout traySubmenuLayout

	volExpanded  bool
	preMuteVol   float64
	draggingVol  bool
	submenuOpen  bool
	hoverHit     trayHitKind
	subHoverIdx  int
	trackingMain bool
	trackingSub  bool

	surf    dibSurface
	subSurf dibSurface
	fonts   uiFontSet

	cursorArrow uintptr
	cursorHand  uintptr

	volSender asyncVolumeSender
}

func newTrayPopup(ownerHwnd uintptr, cfg config.Config, cb ActionCallbacks) *trayPopup {
	preMute := cfg.Volume
	if preMute <= 0 {
		preMute = 0.8
	}
	arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
	hand, _, _ := procLoadCursorW.Call(0, idcHand)
	tp := &trayPopup{
		ownerHwnd:   ownerHwnd,
		cb:          cb,
		cfg:         cfg,
		preMuteVol:  clampVolume(preMute),
		subHoverIdx: -1,
		cursorArrow: arrow,
		cursorHand:  hand,
		shell: ShellState{
			Volume:   clampVolume(cfg.Volume),
			PlayMode: config.NormalizePlayMode(cfg.PlayMode),
		},
		volSender: asyncVolumeSender{fn: cb.OnSetVolume},
	}
	return tp
}

func (p *trayPopup) ensureWindows() bool {
	if p.hwnd == 0 {
		ex := uintptr(wsExLayered | wsExTopmost | wsExToolWindow)
		hwnd, err := createLayeredPopupWindow("MusicfoxTrayPopupClass", "MusicFoxTrayMenu", ex, 0, p.handleMainMessage)
		if err != nil || hwnd == 0 {
			return false
		}
		p.hwnd = hwnd
	}
	if p.subHwnd == 0 {
		exSub := uintptr(wsExLayered | wsExTopmost | wsExToolWindow | wsExNoActivate)
		sub, err := createLayeredPopupWindow("MusicfoxTraySubmenuClass", "MusicFoxTraySubmenu", exSub, p.hwnd, p.handleSubMessage)
		if err == nil && sub != 0 {
			p.subHwnd = sub
		}
	}
	return true
}

func (p *trayPopup) updateConfig(cfg config.Config) {
	p.cfg = cfg
	if p.visible {
		p.renderMain()
		if p.submenuOpen {
			p.renderSubmenu()
		}
	}
}

func (p *trayPopup) updateShellState(st ShellState) {
	if st.Volume > 0.01 {
		p.preMuteVol = clampVolume(st.Volume)
	}
	if st.PlayMode == "" {
		st.PlayMode = config.NormalizePlayMode(p.cfg.PlayMode)
	} else {
		st.PlayMode = config.NormalizePlayMode(st.PlayMode)
	}
	st.Volume = clampVolume(st.Volume)
	p.shell = st
	if p.visible {
		p.renderMain()
		if p.submenuOpen {
			p.renderSubmenu()
		}
	}
}

func (p *trayPopup) show(cursorX, cursorY int32, cfg config.Config, st ShellState) {
	p.cfg = cfg
	if st.PlayMode == "" {
		st.PlayMode = config.NormalizePlayMode(cfg.PlayMode)
	}
	st.Volume = clampVolume(st.Volume)
	if st.Volume > 0.01 {
		p.preMuteVol = st.Volume
	}
	p.shell = st

	if !p.ensureWindows() {
		return
	}

	p.volExpanded = false
	p.draggingVol = false
	p.submenuOpen = false
	p.hoverHit = trayHitNone
	p.subHoverIdx = -1
	p.trackingMain = false
	p.trackingSub = false
	if p.hwnd != 0 {
		_, _, _ = procKillTimer.Call(p.hwnd, timerTraySubmenuClose)
	}
	if p.subHwnd != 0 {
		_, _, _ = procShowWindow.Call(p.subHwnd, swHide)
	}

	dpi := DPIAtRect(int(cursorX), int(cursorY), 1, 1)
	if dpi <= 0 {
		dpi = WindowDPI(p.ownerHwnd)
	}
	if dpi <= 0 {
		dpi = 1.0
	}
	p.dpi = dpi

	wl, wt, wr, wb := MonitorWorkAreaAtPoint(cursorX, cursorY)
	p.workArea = image.Rect(wl, wt, wr, wb)

	p.layout = computeTrayCardLayout(p.dpi, false)
	p.anchorX, p.anchorY = computeTrayPopupOrigin(int(cursorX), int(cursorY), p.layout.width, p.layout.height, p.dpi, p.workArea)
	p.cardX, p.cardY = p.anchorX, p.anchorY

	p.renderMain()
	p.visible = true
	_, _, _ = procShowWindow.Call(p.hwnd, swShow)
	_, _, _ = procSetForegroundWindow.Call(p.hwnd)
}

func (p *trayPopup) dismiss() {
	if !p.visible && p.hwnd == 0 {
		return
	}
	p.visible = false
	p.volExpanded = false
	p.draggingVol = false
	p.submenuOpen = false
	p.hoverHit = trayHitNone
	p.subHoverIdx = -1
	p.trackingMain = false
	p.trackingSub = false
	_, _, _ = procReleaseCapture.Call()
	if p.hwnd != 0 {
		_, _, _ = procKillTimer.Call(p.hwnd, timerTraySubmenuClose)
	}
	if p.subHwnd != 0 {
		_, _, _ = procShowWindow.Call(p.subHwnd, swHide)
	}
	if p.hwnd != 0 {
		_, _, _ = procShowWindow.Call(p.hwnd, swHide)
	}
	p.surf.release()
	p.subSurf.release()
	p.fonts.release()
}

func (p *trayPopup) cleanup() {
	p.dismiss()
	if p.subHwnd != 0 {
		destroyLayeredPopupWindow(p.subHwnd)
		p.subHwnd = 0
	}
	if p.hwnd != 0 {
		destroyLayeredPopupWindow(p.hwnd)
		p.hwnd = 0
	}
}

func (p *trayPopup) setVolExpanded(expanded bool) {
	if p.volExpanded == expanded {
		return
	}
	p.volExpanded = expanded
	p.layout = computeTrayCardLayout(p.dpi, p.volExpanded)
	p.cardX, p.cardY = clampRectToBounds(p.anchorX, p.anchorY, p.layout.width, p.layout.height,
		p.workArea.Min.X, p.workArea.Min.Y, p.workArea.Max.X, p.workArea.Max.Y)
	p.renderMain()
	if p.submenuOpen {
		p.positionAndShowSubmenu()
	}
}

func (p *trayPopup) positionAndShowSubmenu() {
	if p.subHwnd == 0 {
		return
	}
	p.subLayout = computeTraySubmenuLayout(p.dpi)
	cardRect := image.Rect(p.cardX, p.cardY, p.cardX+p.layout.width, p.cardY+p.layout.height)
	p.subX, p.subY = computeTraySubmenuOrigin(cardRect, p.layout.row3Rect.Min.Y, p.subLayout.width, p.subLayout.height, p.dpi, p.workArea)
	p.submenuOpen = true
	p.renderSubmenu()
	_, _, _ = procShowWindow.Call(p.subHwnd, swShowNA)
	_, _, _ = procSetWindowPos.Call(p.subHwnd, hwndTopmost, uintptr(p.subX), uintptr(p.subY), 0, 0, swpNoSize|swpNoActivate)
}

func (p *trayPopup) closeSubmenu() {
	if !p.submenuOpen {
		return
	}
	p.submenuOpen = false
	p.subHoverIdx = -1
	if p.subHwnd != 0 {
		_, _, _ = procShowWindow.Call(p.subHwnd, swHide)
	}
	p.renderMain()
}

func (p *trayPopup) toggleMute() {
	if p.shell.Volume > 0.01 {
		p.preMuteVol = p.shell.Volume
		p.shell.Volume = 0
	} else {
		rest := p.preMuteVol
		if rest <= 0.01 {
			rest = 0.5
		}
		p.shell.Volume = rest
	}
	p.volSender.send(p.shell.Volume)
	p.renderMain()
}

func (p *trayPopup) adjustVolumeWheel(delta int16) {
	if !p.volExpanded {
		p.setVolExpanded(true)
	}
	steps := float64(delta) / 120.0
	if steps == 0 {
		return
	}
	next := clampVolume(p.shell.Volume + steps*0.05)
	if next > 0.01 {
		p.preMuteVol = next
	}
	p.shell.Volume = next
	p.volSender.send(next)
	p.renderMain()
}

func (p *trayPopup) renderMain() {
	l := p.layout
	if l.width <= 0 || l.height <= 0 {
		return
	}
	if !p.surf.ensureSize(l.width, l.height) {
		return
	}
	p.fonts.ensure(p.dpi)
	p.surf.clear()

	bgCol := color.NRGBA{R: 0x29, G: 0x29, B: 0x2E, A: 248}
	borderCol := color.NRGBA{R: 0x3C, G: 0x3C, B: 0x45, A: 255}
	hoverCol := color.NRGBA{R: 0x37, G: 0x37, B: 0x40, A: 255}
	divCol := color.NRGBA{R: 255, G: 255, B: 255, A: 18}
	textCol := color.NRGBA{R: 0xF3, G: 0xF4, B: 0xF6, A: 255}
	mutedCol := color.NRGBA{R: 0xA8, G: 0xAA, B: 0xB4, A: 255}
	accentRed := color.NRGBA{R: 0xEC, G: 0x41, B: 0x41, A: 255}

	panel := image.Rect(0, 0, l.width, l.height)
	radius := dpF(10, p.dpi)
	rowRadius := dpF(6, p.dpi)
	p.surf.fillRoundedRect(panel, radius, bgCol)
	p.surf.strokeRoundedRect(panel, radius, 1, borderCol)

	iconSz := dpPx(16, p.dpi)
	centeredIconBox := func(cx, cy int) image.Rectangle {
		half := iconSz / 2
		return image.Rect(cx-half, cy-half, cx-half+iconSz, cy-half+iconSz)
	}
	drawMenuRow := func(r image.Rectangle, hit trayHitKind, leftIcon vectorIconKind, iconCol color.NRGBA, label string, labelCol color.NRGBA, rightIcon vectorIconKind, rightCol color.NRGBA) {
		if p.hoverHit == hit || (hit == trayHitPlayMode && p.submenuOpen) {
			p.surf.fillRoundedRect(r, rowRadius, hoverCol)
		}
		padL := dpPx(10, p.dpi)
		iconRect := image.Rect(r.Min.X+padL, (r.Min.Y+r.Max.Y-iconSz)/2, r.Min.X+padL+iconSz, (r.Min.Y+r.Max.Y+iconSz)/2)
		p.surf.drawIcon(&p.fonts, leftIcon, iconRect, iconCol)
		textLeft := iconRect.Max.X + dpPx(9, p.dpi)
		textRight := r.Max.X - dpPx(8, p.dpi)
		if rightIcon != iconNone {
			rIconSz := dpPx(14, p.dpi)
			rBox := image.Rect(r.Max.X-dpPx(8, p.dpi)-rIconSz, (r.Min.Y+r.Max.Y-rIconSz)/2, r.Max.X-dpPx(8, p.dpi), (r.Min.Y+r.Max.Y+rIconSz)/2)
			p.surf.drawIcon(&p.fonts, rightIcon, rBox, rightCol)
			textRight = rBox.Min.X - dpPx(4, p.dpi)
		}
		p.surf.drawText(p.fonts.body, label, image.Rect(textLeft, r.Min.Y, textRight, r.Max.Y), labelCol, alignLeft)
	}

	// Row 1: Track title (click opens full UI)
	titleIconCol := mutedCol
	if p.shell.Playing {
		titleIconCol = accentRed
	}
	drawMenuRow(l.row1Rect, trayHitTrackTitle, iconNote, titleIconCol, formatTrayTitle(p.shell), textCol, iconNone, color.NRGBA{})

	divX0 := l.padX + dpPx(6, p.dpi)
	divX1 := l.width - l.padX - dpPx(6, p.dpi)
	p.surf.drawHLine(divX0, divX1, l.div1Y, divCol)

	// Row 2: 5 equal-spaced icons
	row2Hits := [5]trayHitKind{trayHitPrev, trayHitPlayPause, trayHitNext, trayHitLike, trayHitVolumeIcon}
	for i, r := range l.iconRects {
		cx := (r.Min.X + r.Max.X) / 2
		cy := (r.Min.Y + r.Max.Y) / 2
		if p.hoverHit == row2Hits[i] || (i == 4 && p.volExpanded) {
			p.surf.fillCircle(float32(cx), float32(cy), dpF(14, p.dpi), hoverCol)
		}
		switch i {
		case 0:
			p.surf.drawIcon(&p.fonts, iconPrev, centeredIconBox(cx, cy), textCol)
		case 1:
			ic := iconPlay
			if p.shell.Playing {
				ic = iconPause
			}
			p.surf.drawIcon(&p.fonts, ic, centeredIconBox(cx, cy), textCol)
		case 2:
			p.surf.drawIcon(&p.fonts, iconNext, centeredIconBox(cx, cy), textCol)
		case 3:
			ic := iconHeartOutline
			col := textCol
			if p.shell.Liked {
				ic = iconHeartFilled
				col = accentRed
			}
			p.surf.drawIcon(&p.fonts, ic, centeredIconBox(cx, cy), col)
		case 4:
			ic := iconVolumeUp
			col := textCol
			if p.shell.Volume <= 0.005 {
				ic = iconVolumeOff
			} else if p.shell.Volume < 0.5 {
				ic = iconVolumeDown
			}
			if p.volExpanded {
				col = accentRed
			}
			p.surf.drawIcon(&p.fonts, ic, centeredIconBox(cx, cy), col)
		}
	}

	// Optional Volume Slider Row
	if l.volExpanded {
		tr := l.volTrackRect
		trackRad := float32(tr.Dy()) * 0.5
		p.surf.fillRoundedRect(tr, trackRad, color.NRGBA{R: 0x4A, G: 0x4A, B: 0x55, A: 255})
		fillW := int(math.Round(float64(tr.Dx()) * clampVolume(p.shell.Volume)))
		if fillW > 0 {
			fillR := image.Rect(tr.Min.X, tr.Min.Y, tr.Min.X+fillW, tr.Max.Y)
			p.surf.fillRoundedRect(fillR, trackRad, accentRed)
		}
		knobX := float32(tr.Min.X) + float32(tr.Dx())*float32(clampVolume(p.shell.Volume))
		knobY := float32(tr.Min.Y+tr.Max.Y) * 0.5
		p.surf.fillCircle(knobX, knobY, dpF(5.5, p.dpi), color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		p.surf.fillCircle(knobX, knobY, dpF(2.2, p.dpi), accentRed)

		pct := int(math.Round(clampVolume(p.shell.Volume) * 100))
		p.surf.drawText(p.fonts.small, fmt.Sprintf("%d%%", pct), l.volPctRect, mutedCol, alignRight)
	}

	p.surf.drawHLine(divX0, divX1, l.div2Y, divCol)

	// Row 3: Play mode + submenu arrow
	modeLabel, modeIcon := playModeLabelAndIcon(p.shell.PlayMode)
	drawMenuRow(l.row3Rect, trayHitPlayMode, modeIcon, mutedCol, modeLabel, textCol, iconChevronRight, mutedCol)

	// Row 4: Mini / Full mode
	modeSwitchLabel := "迷你模式"
	if p.shell.MiniMode {
		modeSwitchLabel = "完整模式"
	}
	drawMenuRow(l.row4Rect, trayHitMiniMode, iconWindowMode, mutedCol, modeSwitchLabel, textCol, iconNone, color.NRGBA{})

	p.surf.drawHLine(divX0, divX1, l.div3Y, divCol)

	// Row 5: Desktop lyric enabled
	lyricLabel := "打开桌面歌词"
	lyricIconCol := mutedCol
	lyricRight := iconNone
	if p.cfg.Lyric.Enabled {
		lyricLabel = "关闭桌面歌词"
		lyricIconCol = accentRed
		lyricRight = iconCheck
	}
	drawMenuRow(l.row5Rect, trayHitLyricEnabled, iconLyricBadge, lyricIconCol, lyricLabel, textCol, lyricRight, accentRed)

	// Row 6: Lock / Unlock desktop lyric
	lockIcon := iconUnlock
	lockLabel := "锁定桌面歌词"
	if p.cfg.Lyric.Locked {
		lockIcon = iconLock
		lockLabel = "解锁桌面歌词"
	}
	drawMenuRow(l.row6Rect, trayHitLyricLock, lockIcon, mutedCol, lockLabel, textCol, iconNone, color.NRGBA{})

	p.surf.drawHLine(divX0, divX1, l.div4Y, divCol)

	// Row 7 & Row 8: Settings & Quit
	drawMenuRow(l.row7Rect, trayHitSettings, iconSettingsGear, mutedCol, "设置", textCol, iconNone, color.NRGBA{})
	drawMenuRow(l.row8Rect, trayHitQuit, iconPowerQuit, mutedCol, "退出", textCol, iconNone, color.NRGBA{})

	p.surf.commit(p.hwnd, p.cardX, p.cardY)
}

func (p *trayPopup) renderSubmenu() {
	l := p.subLayout
	if l.width <= 0 || l.height <= 0 {
		return
	}
	if !p.subSurf.ensureSize(l.width, l.height) {
		return
	}
	p.fonts.ensure(p.dpi)
	p.subSurf.clear()

	bgCol := color.NRGBA{R: 0x29, G: 0x29, B: 0x2E, A: 250}
	borderCol := color.NRGBA{R: 0x3C, G: 0x3C, B: 0x45, A: 255}
	hoverCol := color.NRGBA{R: 0x37, G: 0x37, B: 0x40, A: 255}
	textCol := color.NRGBA{R: 0xF3, G: 0xF4, B: 0xF6, A: 255}
	mutedCol := color.NRGBA{R: 0xA8, G: 0xAA, B: 0xB4, A: 255}
	accentRed := color.NRGBA{R: 0xEC, G: 0x41, B: 0x41, A: 255}

	panel := image.Rect(0, 0, l.width, l.height)
	radius := dpF(9, p.dpi)
	rowRadius := dpF(6, p.dpi)
	p.subSurf.fillRoundedRect(panel, radius, bgCol)
	p.subSurf.strokeRoundedRect(panel, radius, 1, borderCol)

	curMode := config.NormalizePlayMode(p.shell.PlayMode)
	iconSz := dpPx(15, p.dpi)
	checkSz := dpPx(13, p.dpi)

	for i, opt := range trayPlayModeOptions {
		r := l.itemRects[i]
		if p.subHoverIdx == i {
			p.subSurf.fillRoundedRect(r, rowRadius, hoverCol)
		}
		active := opt.mode == curMode
		icCol := mutedCol
		lblCol := textCol
		if active {
			icCol = accentRed
			lblCol = accentRed
		}
		padL := dpPx(9, p.dpi)
		iBox := image.Rect(r.Min.X+padL, (r.Min.Y+r.Max.Y-iconSz)/2, r.Min.X+padL+iconSz, (r.Min.Y+r.Max.Y+iconSz)/2)
		p.subSurf.drawIcon(&p.fonts, opt.icon, iBox, icCol)

		textRight := r.Max.X - dpPx(8, p.dpi)
		if active {
			cBox := image.Rect(r.Max.X-dpPx(8, p.dpi)-checkSz, (r.Min.Y+r.Max.Y-checkSz)/2, r.Max.X-dpPx(8, p.dpi), (r.Min.Y+r.Max.Y+checkSz)/2)
			p.subSurf.drawIcon(&p.fonts, iconCheck, cBox, accentRed)
			textRight = cBox.Min.X - dpPx(4, p.dpi)
		}
		p.subSurf.drawText(p.fonts.body, opt.label, image.Rect(iBox.Max.X+dpPx(8, p.dpi), r.Min.Y, textRight, r.Max.Y), lblCol, alignLeft)
	}

	p.subSurf.commit(p.subHwnd, p.subX, p.subY)
}

func (p *trayPopup) handleMainMessage(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	switch uMsg {
	case wmActivate:
		state := uint16(wParam & 0xffff)
		if state == waInactive && p.visible && lParam != p.subHwnd {
			p.dismiss()
		}
		return 0

	case wmKeyDown:
		if wParam == vkEscape {
			p.dismiss()
			return 0
		}

	case wmSetCursor:
		if uint16(lParam&0xffff) == htClient {
			hCur := p.cursorArrow
			if p.hoverHit != trayHitNone && p.cursorHand != 0 {
				hCur = p.cursorHand
			}
			if hCur != 0 {
				_, _, _ = procSetCursor.Call(hCur)
			}
			return 1
		}

	case wmMouseMove:
		if !p.trackingMain {
			p.trackingMain = true
			requestMouseLeave(hwnd)
		}
		px, py := lParamClientXY(lParam)
		if p.draggingVol {
			v := volumeFromSliderX(p.layout.volTrackRect, px)
			if v > 0.01 {
				p.preMuteVol = v
			}
			p.shell.Volume = v
			p.volSender.send(v)
			p.renderMain()
			return 0
		}

		hit := hitTestTrayCard(p.layout, px, py)
		needRender := hit != p.hoverHit
		p.hoverHit = hit

		if hit == trayHitVolumeIcon {
			if !p.volExpanded {
				p.setVolExpanded(true)
				needRender = false
			}
		} else if isTrayLowerMenuHit(hit) && p.volExpanded {
			p.setVolExpanded(false)
			cx, cy := px, py
			inside := true
			if hwnd != 0 {
				cx, cy, inside = cursorPosInWindow(hwnd)
			}
			if inside {
				hit = hitTestTrayCard(p.layout, cx, cy)
			} else {
				hit = trayHitNone
			}
			p.hoverHit = hit
			needRender = hit != trayHitNone
		}

		if hit == trayHitPlayMode {
			_, _, _ = procKillTimer.Call(hwnd, timerTraySubmenuClose)
			if !p.submenuOpen {
				p.positionAndShowSubmenu()
				needRender = true
			}
		} else if hit != trayHitNone && p.submenuOpen {
			_, _, _ = procKillTimer.Call(hwnd, timerTraySubmenuClose)
			p.closeSubmenu()
			needRender = false
		}

		if needRender {
			p.renderMain()
		}
		return 0

	case wmMouseLeave:
		p.trackingMain = false
		if !p.draggingVol {
			p.hoverHit = trayHitNone
			if p.submenuOpen {
				_, _, insideSub := cursorPosInWindow(p.subHwnd)
				if !insideSub {
					_, _, _ = procSetTimer.Call(hwnd, timerTraySubmenuClose, 140, 0)
				}
			}
			p.renderMain()
		}
		return 0

	case wmTimer:
		if wParam == timerTraySubmenuClose {
			_, _, _ = procKillTimer.Call(hwnd, timerTraySubmenuClose)
			_, _, insideSub := cursorPosInWindow(p.subHwnd)
			_, _, insideMain := cursorPosInWindow(hwnd)
			if !insideSub && !(insideMain && p.hoverHit == trayHitPlayMode) {
				p.closeSubmenu()
			}
		}
		return 0

	case wmLButtonDown:
		px, py := lParamClientXY(lParam)
		hit := hitTestTrayCard(p.layout, px, py)
		if hit == trayHitVolumeSlider && p.volExpanded {
			p.draggingVol = true
			_, _, _ = procSetCapture.Call(hwnd)
			v := volumeFromSliderX(p.layout.volTrackRect, px)
			if v > 0.01 {
				p.preMuteVol = v
			}
			p.shell.Volume = v
			p.volSender.send(v)
			p.renderMain()
		}
		return 0

	case wmLButtonUp:
		px, py := lParamClientXY(lParam)
		if p.draggingVol {
			p.draggingVol = false
			_, _, _ = procReleaseCapture.Call()
			v := volumeFromSliderX(p.layout.volTrackRect, px)
			if v > 0.01 {
				p.preMuteVol = v
			}
			p.shell.Volume = v
			p.volSender.send(v)
			p.renderMain()
			return 0
		}
		hit := hitTestTrayCard(p.layout, px, py)
		p.executeMainClick(hit)
		return 0

	case wmCancelMode, wmCaptureChanged:
		if p.draggingVol && (uMsg == wmCancelMode || lParam != hwnd) {
			p.draggingVol = false
		}
		return 0

	case wmMouseWheel:
		delta := int16(wParam >> 16)
		p.adjustVolumeWheel(delta)
		return 0

	case wmDestroy:
		p.surf.release()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return r
}

func (p *trayPopup) executeMainClick(hit trayHitKind) {
	switch hit {
	case trayHitTrackTitle:
		p.dismiss()
		if p.cb.OnOpenUI != nil {
			go p.cb.OnOpenUI()
		}
	case trayHitPrev:
		if p.cb.OnPrev != nil {
			go p.cb.OnPrev()
		}
	case trayHitPlayPause:
		p.shell.Playing = !p.shell.Playing
		p.renderMain()
		if p.cb.OnToggle != nil {
			go p.cb.OnToggle()
		}
	case trayHitNext:
		if p.cb.OnNext != nil {
			go p.cb.OnNext()
		}
	case trayHitLike:
		p.shell.Liked = !p.shell.Liked
		p.renderMain()
		if p.cb.OnLike != nil {
			go p.cb.OnLike()
		}
	case trayHitVolumeIcon:
		if !p.volExpanded {
			p.setVolExpanded(true)
		} else {
			p.toggleMute()
		}
	case trayHitPlayMode:
		if p.submenuOpen {
			p.closeSubmenu()
		} else {
			p.positionAndShowSubmenu()
			p.renderMain()
		}
	case trayHitMiniMode:
		next := !p.shell.MiniMode
		p.dismiss()
		if p.cb.OnSetMiniMode != nil {
			go p.cb.OnSetMiniMode(next)
		}
	case trayHitLyricEnabled:
		p.dismiss()
		if p.cb.OnToggleEnabled != nil {
			go p.cb.OnToggleEnabled()
		}
	case trayHitLyricLock:
		p.dismiss()
		if p.cb.OnToggleLock != nil {
			go p.cb.OnToggleLock()
		}
	case trayHitSettings:
		p.dismiss()
		if p.cb.OnOpenSettings != nil {
			go p.cb.OnOpenSettings()
		}
	case trayHitQuit:
		p.dismiss()
		if p.cb.OnQuit != nil {
			go p.cb.OnQuit()
		}
	}
}

func (p *trayPopup) handleSubMessage(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	switch uMsg {
	case wmMouseActivate:
		return maNoActivate

	case wmSetCursor:
		if uint16(lParam&0xffff) == htClient {
			hCur := p.cursorArrow
			if p.subHoverIdx >= 0 && p.cursorHand != 0 {
				hCur = p.cursorHand
			}
			if hCur != 0 {
				_, _, _ = procSetCursor.Call(hCur)
			}
			return 1
		}

	case wmMouseMove:
		if !p.trackingSub {
			p.trackingSub = true
			requestMouseLeave(hwnd)
		}
		if p.hwnd != 0 {
			_, _, _ = procKillTimer.Call(p.hwnd, timerTraySubmenuClose)
		}
		px, py := lParamClientXY(lParam)
		idx := hitTestTraySubmenu(p.subLayout, px, py)
		if idx != p.subHoverIdx {
			p.subHoverIdx = idx
			p.renderSubmenu()
		}
		return 0

	case wmMouseLeave:
		p.trackingSub = false
		p.subHoverIdx = -1
		p.renderSubmenu()
		if p.hwnd != 0 {
			_, _, insideMain := cursorPosInWindow(p.hwnd)
			if !insideMain {
				_, _, _ = procSetTimer.Call(p.hwnd, timerTraySubmenuClose, 140, 0)
			}
		}
		return 0

	case wmLButtonUp:
		px, py := lParamClientXY(lParam)
		idx := hitTestTraySubmenu(p.subLayout, px, py)
		if idx >= 0 && idx < len(trayPlayModeOptions) {
			mode := trayPlayModeOptions[idx].mode
			p.dismiss()
			if p.cb.OnSetPlayMode != nil {
				go p.cb.OnSetPlayMode(mode)
			}
		}
		return 0

	case wmMouseWheel:
		delta := int16(wParam >> 16)
		p.adjustVolumeWheel(delta)
		return 0

	case wmDestroy:
		p.subSurf.release()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return r
}
