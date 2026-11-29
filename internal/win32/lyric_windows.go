//go:build windows

package win32

import (
	"math"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

var (
	procUpdateLayeredWindow   = user32.NewProc("UpdateLayeredWindow")
	procGetDC                 = user32.NewProc("GetDC")
	procReleaseDC             = user32.NewProc("ReleaseDC")
	procCreateCompatibleDC    = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC              = gdi32.NewProc("DeleteDC")
	procCreateDIBSection      = gdi32.NewProc("CreateDIBSection")
	procSelectObject          = gdi32.NewProc("SelectObject")
	procDeleteObject          = gdi32.NewProc("DeleteObject")
	procCreateFontW           = gdi32.NewProc("CreateFontW")
	procSetBkMode             = gdi32.NewProc("SetBkMode")
	procSetTextColor          = gdi32.NewProc("SetTextColor")
	procGetTextExtentPoint32W = gdi32.NewProc("GetTextExtentPoint32W")
	procExtTextOutW           = gdi32.NewProc("ExtTextOutW")
	procGdiFlush              = gdi32.NewProc("GdiFlush")
)

const (
	ulwAlpha           = 0x00000002
	acSrcOver          = 0x00
	acSrcAlpha         = 0x01
	dibRGBColors       = 0
	transparentBkMode  = 1
	etoClipped         = 0x0004
	fwThin             = 300
	fwRegular          = 400
	fwSemiBold         = 600
	fwBold             = 700
	defaultCharset     = 1
	antialiasedQuality = 4
)

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

type blendFunction struct {
	BlendOp             byte
	BlendFlags          byte
	SourceConstantAlpha byte
	AlphaFormat         byte
}

type winSize struct {
	CX int32
	CY int32
}

type rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type kOffset struct {
	dx, dy int
	weight uint16
}

type lyricOverlay struct {
	hwnd           uintptr
	winX           int
	winY           int
	winW           int
	winH           int
	logicalW       int
	fontSize       float32
	fontFamily     string
	fontWeight     int
	fgHighlight    [3]uint8
	fgNormal       [3]uint8
	fgSub          [3]uint8
	fgOutline      [3]uint8
	outlineEnabled bool
	outlineWidth   int
	outlineKernel  []kOffset
	outlinePad     int
	dpiScale       float32
	doubleLine     bool
	enabled        bool
	visible        atomic.Bool

	maskDC   uintptr
	maskBmp  uintptr
	maskOld  uintptr
	maskBits []byte

	outDC   uintptr
	outBmp  uintptr
	outOld  uintptr
	outBits []byte

	glyphBuf []uint8

	fontMain uintptr
	fontSub  uintptr
	line1H   int
	subH     int
	lineGap  int
	allocW   int
	allocH   int

	styleSeq              uint64
	cachedLine1           string
	cachedTextX1          int
	cachedTextW1          int
	cachedTextBot         int
	cachedMeasureStyleSeq uint64

	lastLine1    string
	lastLine2    string
	lastSweepPx  int
	lastLocked   bool
	lastDouble   bool
	lastStyleSeq uint64
}

func (o *lyricOverlay) isVisible() bool {
	return o != nil && o.visible.Load()
}

func (o *lyricOverlay) setVisible(v bool) {
	if o != nil {
		o.visible.Store(v)
	}
}

func newLyricOverlay(hwnd uintptr, cfg config.Config) *lyricOverlay {
	return &lyricOverlay{
		hwnd:     hwnd,
		dpiScale: WindowDPI(hwnd),
		enabled:  cfg.Lyric.Enabled,
	}
}

func (o *lyricOverlay) applyConfig(cfg config.Config) {
	config.NormalizeLyricConfig(&cfg.Lyric)

	o.enabled = cfg.Lyric.Enabled
	o.doubleLine = cfg.Lyric.DoubleLine
	o.fontSize = cfg.Lyric.FontSize
	o.fontFamily = cfg.Lyric.FontFamily
	o.fontWeight = cfg.Lyric.FontWeight
	hr, hg, hb := config.ParseHexColor(cfg.Lyric.HighlightColor, 56, 189, 248)
	nr, ng, nb := config.ParseHexColor(cfg.Lyric.NormalColor, 248, 250, 252)
	sr, sg, sb := config.ParseHexColor(cfg.Lyric.SubColor, 203, 213, 225)
	or, og, ob := config.ParseHexColor(cfg.Lyric.OutlineColor, 8, 12, 20)
	o.fgHighlight = [3]uint8{hr, hg, hb}
	o.fgNormal = [3]uint8{nr, ng, nb}
	o.fgSub = [3]uint8{sr, sg, sb}
	o.fgOutline = [3]uint8{or, og, ob}
	o.logicalW = cfg.Lyric.Width
	var monLeft, monRight int
	if cfg.Lyric.X != -1 {
		monLeft, _, monRight, _ = MonitorRectAtPoint(int32(cfg.Lyric.X), int32(cfg.Lyric.Y))
		if o.hwnd != 0 {
			_, _, _ = procSetWindowPos.Call(
				o.hwnd,
				hwndTopmost,
				uintptr(cfg.Lyric.X),
				uintptr(cfg.Lyric.Y),
				0, 0,
				swpNoSize|swpNoActivate,
			)
		}
	} else {
		monLeft, _, monRight, _ = MonitorRectForWindow(o.hwnd)
	}
	o.dpiScale = WindowDPI(o.hwnd)
	o.outlineEnabled = cfg.Lyric.OutlineEnabled
	o.outlineWidth = cfg.Lyric.OutlineWidth
	if o.outlineEnabled && o.outlineWidth > 0 {
		o.outlineKernel, o.outlinePad = buildOutlineKernel(o.outlineWidth, o.dpiScale)
	} else {
		o.outlineKernel = nil
		o.outlinePad = 0
	}

	monW := monRight - monLeft
	if monW <= 0 {
		monW, _ = ScreenSize()
	}
	w := int(float32(cfg.Lyric.Width) * o.dpiScale)
	if w <= 0 {
		w = monW - 40
	}
	if w > monW {
		w = monW
	}
	if w < int(360*o.dpiScale) {
		w = int(360 * o.dpiScale)
	}
	if w < 360 {
		w = 360
	}

	pxMain := int(o.fontSize * o.dpiScale * 1.42)
	pxSub := int(o.fontSize * o.dpiScale * 0.80 * 1.42)
	o.rebuildFonts(pxMain, pxSub, o.fontFamily, o.fontWeight)

	line1H := o.measureFontHeight(o.fontMain, int(float32(pxMain)*1.38)+4)
	subH := o.measureFontHeight(o.fontSub, int(float32(pxSub)*1.38)+4)
	padBottom := int(5 * o.dpiScale)
	if padBottom < 5 {
		padBottom = 5
	}
	if o.outlinePad+2 > padBottom {
		padBottom = o.outlinePad + 2
	}
	gap := int(2 * o.dpiScale)
	if gap < 2 {
		gap = 2
	}
	o.line1H = line1H
	o.subH = subH
	o.lineGap = gap

	// 1px top margin + line1 height + bottom outline/shadow/border padding
	h := 1 + line1H + padBottom + 2
	if o.doubleLine {
		h = 1 + line1H + gap + subH + padBottom + 2
	}

	scrW, _ := ScreenSize()
	x := cfg.Lyric.X
	if x == -1 {
		x = (scrW - w) / 2
	}
	y := cfg.Lyric.Y

	o.winX = x
	o.winY = y
	o.winW = w
	o.winH = h

	o.ensureBuffers(w, h)
	o.styleSeq++
	if o.hwnd != 0 && !o.enabled && o.isVisible() {
		_, _, _ = procShowWindow.Call(o.hwnd, swHide)
		o.setVisible(false)
	}
}

func (o *lyricOverlay) measureFontHeight(font uintptr, minFallback int) int {
	h := minFallback
	if font == 0 {
		return h
	}
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return h
	}
	defer procReleaseDC.Call(0, screenDC)

	dc, _, _ := procCreateCompatibleDC.Call(screenDC)
	if dc == 0 {
		return h
	}
	defer procDeleteDC.Call(dc)

	oldFont, _, _ := procSelectObject.Call(dc, font)
	defer procSelectObject.Call(dc, oldFont)

	u16, _ := syscall.UTF16FromString("Ag中文qy")
	if len(u16) > 1 {
		var sz winSize
		r, _, _ := procGetTextExtentPoint32W.Call(dc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&sz)))
		if r != 0 && int(sz.CY) > h {
			h = int(sz.CY)
		}
	}
	return h
}

func (o *lyricOverlay) ensureBuffers(w, h int) {
	if o.allocW == w && o.allocH == h && o.outDC != 0 && o.maskDC != 0 && o.outBits != nil && o.maskBits != nil {
		return
	}
	o.releaseBuffers()
	o.allocW = 0
	o.allocH = 0
	if w <= 0 || h <= 0 {
		return
	}

	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return
	}
	defer procReleaseDC.Call(0, screenDC)

	o.maskDC, o.maskBmp, o.maskOld, o.maskBits = createTopDownDIB(screenDC, w, h)
	o.outDC, o.outBmp, o.outOld, o.outBits = createTopDownDIB(screenDC, w, h)
	if o.maskDC == 0 || o.maskBits == nil || o.outDC == 0 || o.outBits == nil {
		o.releaseBuffers()
		return
	}
	o.allocW = w
	o.allocH = h
}

func createTopDownDIB(refDC uintptr, w, h int) (dc, bmp, oldBmp uintptr, bits []byte) {
	if w <= 0 || h <= 0 {
		return 0, 0, 0, nil
	}
	dc, _, _ = procCreateCompatibleDC.Call(refDC)
	if dc == 0 {
		return 0, 0, 0, nil
	}
	bmi := bitmapInfo{
		Header: bitmapInfoHeader{
			Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			Width:       int32(w),
			Height:      -int32(h), // negative => top-down DIB
			Planes:      1,
			BitCount:    32,
			Compression: 0, // BI_RGB
		},
	}
	var ptr unsafe.Pointer
	bmp, _, _ = procCreateDIBSection.Call(refDC, uintptr(unsafe.Pointer(&bmi)), dibRGBColors, uintptr(unsafe.Pointer(&ptr)), 0, 0)
	if bmp == 0 || ptr == nil {
		if bmp != 0 {
			_, _, _ = procDeleteObject.Call(bmp)
		}
		_, _, _ = procDeleteDC.Call(dc)
		return 0, 0, 0, nil
	}
	oldBmp, _, _ = procSelectObject.Call(dc, bmp)
	if oldBmp == 0 {
		_, _, _ = procDeleteObject.Call(bmp)
		_, _, _ = procDeleteDC.Call(dc)
		return 0, 0, 0, nil
	}
	size := w * h * 4
	bits = unsafe.Slice((*byte)(ptr), size)
	return dc, bmp, oldBmp, bits
}

func (o *lyricOverlay) rebuildFonts(pxMain, pxSub int, fontFamily string, weight int) {
	if o.fontMain != 0 {
		_, _, _ = procDeleteObject.Call(o.fontMain)
		o.fontMain = 0
	}
	if o.fontSub != 0 {
		_, _, _ = procDeleteObject.Call(o.fontSub)
		o.fontSub = 0
	}
	mainWeight := config.NormalizeFontWeight(weight)
	subWeight := mainWeight
	if subWeight > fwSemiBold {
		subWeight = fwSemiBold
	}
	if fontFamily == "" {
		fontFamily = "Microsoft YaHei UI"
	}
	face := utf16Ptr(fontFamily)
	o.fontMain, _, _ = procCreateFontW.Call(
		uintptr(uint32(-int32(pxMain))), 0, 0, 0,
		uintptr(mainWeight), 0, 0, 0,
		defaultCharset, 0, 0, antialiasedQuality, 0,
		uintptr(unsafe.Pointer(face)),
	)
	o.fontSub, _, _ = procCreateFontW.Call(
		uintptr(uint32(-int32(pxSub))), 0, 0, 0,
		uintptr(subWeight), 0, 0, 0,
		defaultCharset, 0, 0, antialiasedQuality, 0,
		uintptr(unsafe.Pointer(face)),
	)
}

func (o *lyricOverlay) moveTo(x, y int) {
	o.winX = x
	o.winY = y
	if o.hwnd != 0 {
		_, _, _ = procSetWindowPos.Call(o.hwnd, hwndTopmost, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoActivate)
	}
}

func (o *lyricOverlay) ensureTopmost() {
	if !o.isVisible() || o.hwnd == 0 {
		return
	}
	_, _, _ = procSetWindowPos.Call(o.hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

func (o *lyricOverlay) render(st OverlayState) {
	if !o.enabled {
		if o.isVisible() && o.hwnd != 0 {
			_, _, _ = procShowWindow.Call(o.hwnd, swHide)
			o.setVisible(false)
		}
		return
	}

	line1 := st.Line1
	line2 := st.Line2
	if !st.DoubleLine {
		line2 = ""
	}
	if line1 == "" && line2 == "" {
		if !st.Locked {
			line1 = "拖动移动 · 左右边缘调宽 · 滚轮字号 · 托盘/热键锁定"
		} else if o.isVisible() && o.hwnd != 0 {
			_, _, _ = procShowWindow.Call(o.hwnd, swHide)
			o.setVisible(false)
			return
		} else {
			return
		}
	}

	if o.outBits == nil || o.maskBits == nil || o.winW <= 0 || o.winH <= 0 {
		return
	}

	if line1 != o.cachedLine1 || o.styleSeq != o.cachedMeasureStyleSeq {
		tx, tw, tb := o.measureLine1(line1)
		o.cachedLine1 = line1
		o.cachedTextX1 = tx
		o.cachedTextW1 = tw
		o.cachedTextBot = tb
		o.cachedMeasureStyleSeq = o.styleSeq
	}
	textX1, textW1, line1Bottom := o.cachedTextX1, o.cachedTextW1, o.cachedTextBot
	sweepPx := textX1 + int(float64(textW1)*st.SweepRatio)
	// Quantize sweep to 2px steps so idle/slow lines skip redundant renders.
	quantSweep := (sweepPx / 2) * 2
	if o.isVisible() &&
		line1 == o.lastLine1 &&
		line2 == o.lastLine2 &&
		quantSweep == o.lastSweepPx &&
		st.Locked == o.lastLocked &&
		st.DoubleLine == o.lastDouble &&
		o.styleSeq == o.lastStyleSeq {
		return
	}

	o.lastLine1 = line1
	o.lastLine2 = line2
	o.lastSweepPx = quantSweep
	o.lastLocked = st.Locked
	o.lastDouble = st.DoubleLine
	o.lastStyleSeq = o.styleSeq

	// Clear maskBits to zero, then render line1 + optional line2 in white.
	clear(o.maskBits)
	_, _, _ = procSetBkMode.Call(o.maskDC, transparentBkMode)
	_, _, _ = procSetTextColor.Call(o.maskDC, 0x00FFFFFF)

	drawTextLine := func(txt string, font uintptr, topY int) (startX, width, nextY int) {
		if txt == "" || font == 0 {
			return 0, 0, topY
		}
		u16, _ := syscall.UTF16FromString(txt)
		n := len(u16) - 1
		if n <= 0 {
			return 0, 0, topY
		}
		oldFont, _, _ := procSelectObject.Call(o.maskDC, font)
		var sz winSize
		_, _, _ = procGetTextExtentPoint32W.Call(o.maskDC, uintptr(unsafe.Pointer(&u16[0])), uintptr(n), uintptr(unsafe.Pointer(&sz)))
		x := (o.winW - int(sz.CX)) / 2
		if x < 8 {
			x = 8
		}
		rc := rect{
			Left:   4,
			Top:    int32(topY),
			Right:  int32(o.winW - 4),
			Bottom: int32(o.winH),
		}
		_, _, _ = procExtTextOutW.Call(
			o.maskDC,
			uintptr(x),
			uintptr(topY),
			etoClipped,
			uintptr(unsafe.Pointer(&rc)),
			uintptr(unsafe.Pointer(&u16[0])),
			uintptr(n),
			0,
		)
		_, _, _ = procSelectObject.Call(o.maskDC, oldFont)
		return x, int(sz.CX), topY + int(sz.CY)
	}

	// Draw line1 starting at y=1 inside buffer (leaving 1px top outline margin; window Y=-3 kisses screen top Y=0).
	_, _, line1End := drawTextLine(line1, o.fontMain, 1)
	if line2 != "" {
		gap := o.lineGap
		if gap < 2 {
			gap = 2
		}
		subTop := line1End + gap
		if line1Bottom > line1End {
			subTop = line1Bottom + gap
		}
		drawTextLine(line2, o.fontSub, subTop)
	}
	_, _, _ = procGdiFlush.Call()

	o.compositePremultiplied(line1End+1, quantSweep, !st.Locked)

	if o.hwnd == 0 {
		o.setVisible(true)
		return
	}

	screenDC, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screenDC)

	ptDst := point{X: int32(o.winX), Y: int32(o.winY)}
	ptSrc := point{X: 0, Y: 0}
	sz := winSize{CX: int32(o.winW), CY: int32(o.winH)}
	blend := blendFunction{
		BlendOp:             acSrcOver,
		SourceConstantAlpha: 255,
		AlphaFormat:         acSrcAlpha,
	}
	_, _, _ = procUpdateLayeredWindow.Call(
		o.hwnd,
		screenDC,
		uintptr(unsafe.Pointer(&ptDst)),
		uintptr(unsafe.Pointer(&sz)),
		o.outDC,
		uintptr(unsafe.Pointer(&ptSrc)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		ulwAlpha,
	)

	if !o.isVisible() {
		_, _, _ = procShowWindow.Call(o.hwnd, swShowNA)
		o.setVisible(true)
	}
}

func (o *lyricOverlay) measureLine1(txt string) (startX, width, bottom int) {
	fallbackBottom := o.line1H + 1
	if fallbackBottom < 24 {
		fallbackBottom = 24
	}
	if txt == "" || o.fontMain == 0 {
		return 0, 0, fallbackBottom
	}
	u16, _ := syscall.UTF16FromString(txt)
	n := len(u16) - 1
	if n <= 0 {
		return 0, 0, fallbackBottom
	}
	oldFont, _, _ := procSelectObject.Call(o.maskDC, o.fontMain)
	var sz winSize
	_, _, _ = procGetTextExtentPoint32W.Call(o.maskDC, uintptr(unsafe.Pointer(&u16[0])), uintptr(n), uintptr(unsafe.Pointer(&sz)))
	_, _, _ = procSelectObject.Call(o.maskDC, oldFont)
	x := (o.winW - int(sz.CX)) / 2
	if x < 8 {
		x = 8
	}
	return x, int(sz.CX), int(sz.CY) + 1
}

func (o *lyricOverlay) compositePremultiplied(splitY int, sweepX int, unlocked bool) {
	w := o.winW
	h := o.winH
	n := w * h

	// Build glyph coverage alpha from GDI luminance using a reusable buffer.
	if len(o.glyphBuf) != n {
		o.glyphBuf = make([]uint8, n)
	} else {
		clear(o.glyphBuf)
	}
	glyph := o.glyphBuf
	var minX, minY, maxX, maxY int = w, h, -1, -1
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			idx := row + x
			off := idx * 4
			// GDI white-on-black luminance
			a := o.maskBits[off+1]
			if a > 0 {
				glyph[idx] = a
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}

	hr, hg, hb := uint32(o.fgHighlight[0]), uint32(o.fgHighlight[1]), uint32(o.fgHighlight[2])
	nr, ng, nb := uint32(o.fgNormal[0]), uint32(o.fgNormal[1]), uint32(o.fgNormal[2])
	sr, sg, sb := uint32(o.fgSub[0]), uint32(o.fgSub[1]), uint32(o.fgSub[2])
	or, og, ob := uint32(o.fgOutline[0]), uint32(o.fgOutline[1]), uint32(o.fgOutline[2])

	if unlocked {
		// Semi-transparent neutral slate panel with highlight border & edge resize cues.
		br := (hr * 220) / 255
		bg := (hg * 220) / 255
		bb := (hb * 220) / 255
		for y := 0; y < h; y++ {
			row := y * w
			isBorder := y < 2 || y >= h-2
			for x := 0; x < w; x++ {
				off := (row + x) * 4
				isResizeGrip := (x < 4 || x >= w-4) && (y >= h/4 && y <= (h*3)/4)
				if isBorder || x < 2 || x >= w-2 || isResizeGrip {
					o.outBits[off+0] = uint8(bb)
					o.outBits[off+1] = uint8(bg)
					o.outBits[off+2] = uint8(br)
					o.outBits[off+3] = 220
				} else {
					// rgba(24, 24, 28, 175) premultiplied
					o.outBits[off+0] = 19
					o.outBits[off+1] = 16
					o.outBits[off+2] = 16
					o.outBits[off+3] = 175
				}
			}
		}
	} else {
		clear(o.outBits)
	}

	if maxX < minX || maxY < minY {
		return
	}

	useOutline := o.outlineEnabled && o.outlineWidth > 0 && len(o.outlineKernel) > 0
	if !useOutline {
		for y := minY; y <= maxY; y++ {
			for x := minX; x <= maxX; x++ {
				idx := y*w + x
				ga := glyph[idx]
				if ga == 0 {
					continue
				}
				off := idx * 4
				dstB := uint32(o.outBits[off+0])
				dstG := uint32(o.outBits[off+1])
				dstR := uint32(o.outBits[off+2])
				dstA := uint32(o.outBits[off+3])

				var fgR, fgG, fgB uint32
				if y < splitY {
					if x <= sweepX-2 {
						fgR, fgG, fgB = hr, hg, hb
					} else if x >= sweepX+2 {
						fgR, fgG, fgB = nr, ng, nb
					} else {
						t := uint32(x - (sweepX - 2)) // 0..3
						fgR = (hr*(4-t) + nr*t) / 4
						fgG = (hg*(4-t) + ng*t) / 4
						fgB = (hb*(4-t) + nb*t) / 4
					}
				} else {
					fgR, fgG, fgB = sr, sg, sb
				}

				g32 := uint32(ga)
				inv := 255 - g32
				dstB = (fgB*g32)/255 + (dstB*inv)/255
				dstG = (fgG*g32)/255 + (dstG*inv)/255
				dstR = (fgR*g32)/255 + (dstR*inv)/255
				dstA = g32 + (dstA*inv)/255

				if dstA > 255 {
					dstA = 255
				}
				if dstB > dstA {
					dstB = dstA
				}
				if dstG > dstA {
					dstG = dstA
				}
				if dstR > dstA {
					dstR = dstA
				}

				o.outBits[off+0] = uint8(dstB)
				o.outBits[off+1] = uint8(dstG)
				o.outBits[off+2] = uint8(dstR)
				o.outBits[off+3] = uint8(dstA)
			}
		}
		return
	}

	pad := o.outlinePad
	if pad < 2 {
		pad = 2
	}
	if minX -= pad; minX < 0 {
		minX = 0
	}
	if minY -= pad; minY < 0 {
		minY = 0
	}
	if maxX += pad + 2; maxX >= w {
		maxX = w - 1
	}
	if maxY += pad + 2; maxY >= h {
		maxY = h - 1
	}

	outlineKernel := o.outlineKernel

	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			idx := y*w + x
			ga := glyph[idx]

			var outAlpha uint32
			for _, k := range outlineKernel {
				nx, ny := x+k.dx, y+k.dy
				if nx >= 0 && nx < w && ny >= 0 && ny < h {
					v := (uint32(glyph[ny*w+nx]) * uint32(k.weight)) / 255
					if v > outAlpha {
						outAlpha = v
					}
				}
			}
			var shadAlpha uint32
			if x >= 2 && y >= 2 {
				shadAlpha = (uint32(glyph[(y-2)*w+(x-2)]) * 170) / 255
			}
			if ga == 0 && outAlpha == 0 && shadAlpha == 0 {
				continue
			}

			off := idx * 4
			dstB := uint32(o.outBits[off+0])
			dstG := uint32(o.outBits[off+1])
			dstR := uint32(o.outBits[off+2])
			dstA := uint32(o.outBits[off+3])

			// Blend drop shadow (0, 0, 0)
			if shadAlpha > 0 {
				inv := 255 - shadAlpha
				dstB = (dstB * inv) / 255
				dstG = (dstG * inv) / 255
				dstR = (dstR * inv) / 255
				dstA = shadAlpha + (dstA*inv)/255
			}

			// Blend configurable outline color
			if outAlpha > 0 {
				oa := (outAlpha * 238) / 255
				inv := 255 - oa
				dstB = (ob*oa)/255 + (dstB*inv)/255
				dstG = (og*oa)/255 + (dstG*inv)/255
				dstR = (or*oa)/255 + (dstR*inv)/255
				dstA = oa + (dstA*inv)/255
			}

			// Blend foreground glyph
			if ga > 0 {
				var fgR, fgG, fgB uint32
				if y < splitY {
					if x <= sweepX-2 {
						fgR, fgG, fgB = hr, hg, hb
					} else if x >= sweepX+2 {
						fgR, fgG, fgB = nr, ng, nb
					} else {
						t := uint32(x - (sweepX - 2)) // 0..3
						fgR = (hr*(4-t) + nr*t) / 4
						fgG = (hg*(4-t) + ng*t) / 4
						fgB = (hb*(4-t) + nb*t) / 4
					}
				} else {
					fgR, fgG, fgB = sr, sg, sb
				}
				g32 := uint32(ga)
				inv := 255 - g32
				dstB = (fgB*g32)/255 + (dstB*inv)/255
				dstG = (fgG*g32)/255 + (dstG*inv)/255
				dstR = (fgR*g32)/255 + (dstR*inv)/255
				dstA = g32 + (dstA*inv)/255
			}

			if dstA > 255 {
				dstA = 255
			}
			if dstB > dstA {
				dstB = dstA
			}
			if dstG > dstA {
				dstG = dstA
			}
			if dstR > dstA {
				dstR = dstA
			}

			o.outBits[off+0] = uint8(dstB)
			o.outBits[off+1] = uint8(dstG)
			o.outBits[off+2] = uint8(dstR)
			o.outBits[off+3] = uint8(dstA)
		}
	}
}

func buildOutlineKernel(width int, dpiScale float32) ([]kOffset, int) {
	if width <= 0 {
		return nil, 0
	}
	if width > 5 {
		width = 5
	}
	if dpiScale <= 0 {
		dpiScale = 1.0
	}
	r := float64(width) * float64(dpiScale)
	rInt := int(math.Ceil(r))
	if rInt < 1 {
		rInt = 1
	}

	var cands []kOffset
	for dy := -rInt; dy <= rInt; dy++ {
		for dx := -rInt; dx <= rInt; dx++ {
			if dx == 0 && dy == 0 {
				continue
			}
			dist := math.Hypot(float64(dx), float64(dy))
			if dist > r+0.45 {
				continue
			}
			var weight uint16
			if r <= 1.15 {
				if dist <= 1.05 {
					weight = 255
				} else {
					weight = 145
				}
			} else if dist <= r-0.35 {
				weight = 255
			} else {
				t := (r + 0.45 - dist) / 0.80
				if t > 1 {
					t = 1
				}
				if t < 0.35 {
					t = 0.35
				}
				weight = uint16(math.Round(255 * t))
			}
			cands = append(cands, kOffset{dx: dx, dy: dy, weight: weight})
		}
	}
	if len(cands) <= 28 {
		return cands, rInt + 1
	}

	type ptKey struct{ dx, dy int }
	byCoord := make(map[ptKey]uint16, 28)
	addRing := func(rad float64, steps int, w uint16) {
		for i := 0; i < steps; i++ {
			ang := 2 * math.Pi * float64(i) / float64(steps)
			dx := int(math.Round(rad * math.Cos(ang)))
			dy := int(math.Round(rad * math.Sin(ang)))
			if dx == 0 && dy == 0 {
				continue
			}
			k := ptKey{dx: dx, dy: dy}
			if prev, ok := byCoord[k]; !ok || w > prev {
				byCoord[k] = w
			}
		}
	}

	addRing(r, 16, 200)
	addRing(r*0.58, 8, 255)
	inner := r * 0.25
	if inner < 1.0 {
		inner = 1.0
	}
	addRing(inner, 4, 255)

	kernel := make([]kOffset, 0, len(byCoord))
	maxCoord := 1
	for k, w := range byCoord {
		kernel = append(kernel, kOffset{dx: k.dx, dy: k.dy, weight: w})
		if ax := absInt(k.dx); ax > maxCoord {
			maxCoord = ax
		}
		if ay := absInt(k.dy); ay > maxCoord {
			maxCoord = ay
		}
		if len(kernel) >= 28 {
			break
		}
	}
	return kernel, maxCoord + 1
}

func (o *lyricOverlay) releaseBuffers() {
	if o.maskDC != 0 {
		if o.maskOld != 0 {
			_, _, _ = procSelectObject.Call(o.maskDC, o.maskOld)
		}
		if o.maskBmp != 0 {
			_, _, _ = procDeleteObject.Call(o.maskBmp)
		}
		_, _, _ = procDeleteDC.Call(o.maskDC)
		o.maskDC, o.maskBmp, o.maskOld, o.maskBits = 0, 0, 0, nil
	}
	if o.outDC != 0 {
		if o.outOld != 0 {
			_, _, _ = procSelectObject.Call(o.outDC, o.outOld)
		}
		if o.outBmp != 0 {
			_, _, _ = procDeleteObject.Call(o.outBmp)
		}
		_, _, _ = procDeleteDC.Call(o.outDC)
		o.outDC, o.outBmp, o.outOld, o.outBits = 0, 0, 0, nil
	}
}

func (o *lyricOverlay) cleanup() {
	o.releaseBuffers()
	if o.fontMain != 0 {
		_, _, _ = procDeleteObject.Call(o.fontMain)
		o.fontMain = 0
	}
	if o.fontSub != 0 {
		_, _, _ = procDeleteObject.Call(o.fontSub)
		o.fontSub = 0
	}
}
