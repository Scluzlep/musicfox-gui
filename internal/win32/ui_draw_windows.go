//go:build windows

package win32

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/image/vector"
)

var (
	procDrawTextW       = user32.NewProc("DrawTextW")
	procTrackMouseEvent = user32.NewProc("TrackMouseEvent")
)

const (
	cleartypeQuality        = 5
	fwMedium                = 500
	dtLeft                  = 0x00000000
	dtCenter                = 0x00000001
	dtRight                 = 0x00000002
	dtVCenter               = 0x00000004
	dtSingleLine            = 0x00000020
	dtCalcRect              = 0x00000400
	dtNoPrefix              = 0x00000800
	dtEndEllipsis           = 0x00008000
	monitorDefaultToPrimary = 1
	tmeLeave                = 0x00000002

	swShow        = 5
	swpShowWindow = 0x0040
	wmActivate    = 0x0006
	wmKeyDown     = 0x0100
	wmMouseLeave  = 0x02A3
	waInactive    = 0
	vkEscape      = 0x1B
	idcHand       = 32649
)

type hwndMsgHandler func(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr

var (
	hwndHandlersMu sync.RWMutex
	hwndHandlers   = make(map[uintptr]hwndMsgHandler)
	popupWndProcCB = syscall.NewCallback(func(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
		hwndHandlersMu.RLock()
		h := hwndHandlers[hwnd]
		hwndHandlersMu.RUnlock()
		if h != nil {
			return h(hwnd, uMsg, wParam, lParam)
		}
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
		return r
	})
	registeredClassesMu sync.Mutex
	registeredClasses   = make(map[string]bool)
)

func registerPopupClass(className string) error {
	registeredClassesMu.Lock()
	defer registeredClassesMu.Unlock()
	if registeredClasses[className] {
		return nil
	}
	hInst, _, _ := procGetModuleHandleW.Call(0)
	hCursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	cn := utf16Ptr(className)
	wc := wndClassExW{
		Size:      uint32(unsafe.Sizeof(wndClassExW{})),
		Style:     0x0003,
		WndProc:   popupWndProcCB,
		Instance:  hInst,
		Cursor:    hCursor,
		ClassName: cn,
	}
	atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		if errno, ok := err.(syscall.Errno); !ok || errno != 1410 {
			return err
		}
	}
	registeredClasses[className] = true
	return nil
}

func createLayeredPopupWindow(className, title string, exStyle uintptr, ownerHwnd uintptr, handler hwndMsgHandler) (uintptr, error) {
	if err := registerPopupClass(className); err != nil {
		return 0, err
	}
	hInst, _, _ := procGetModuleHandleW.Call(0)
	cn := utf16Ptr(className)
	tn := utf16Ptr(title)
	hwnd, _, err := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(cn)),
		uintptr(unsafe.Pointer(tn)),
		wsPopup,
		0, 0, 1, 1,
		ownerHwnd, 0, hInst, 0,
	)
	if hwnd == 0 {
		return 0, err
	}
	hwndHandlersMu.Lock()
	hwndHandlers[hwnd] = handler
	hwndHandlersMu.Unlock()
	return hwnd, nil
}

func destroyLayeredPopupWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	hwndHandlersMu.Lock()
	delete(hwndHandlers, hwnd)
	hwndHandlersMu.Unlock()
	_, _, _ = procDestroyWindow.Call(hwnd)
}

func requestMouseLeave(hwnd uintptr) {
	if hwnd == 0 || procTrackMouseEvent.Find() != nil {
		return
	}
	tme := trackMouseEvent{
		CbSize:    uint32(unsafe.Sizeof(trackMouseEvent{})),
		DwFlags:   tmeLeave,
		HwndTrack: hwnd,
	}
	_, _, _ = procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
}

type asyncVolumeSender struct {
	mu      sync.Mutex
	pending float64
	hasPend bool
	running bool
	fn      func(float64)
}

func (s *asyncVolumeSender) send(v float64) {
	if s.fn == nil {
		return
	}
	s.mu.Lock()
	s.pending = v
	s.hasPend = true
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	fn := s.fn
	s.mu.Unlock()

	go func() {
		for {
			s.mu.Lock()
			if !s.hasPend {
				s.running = false
				s.mu.Unlock()
				return
			}
			val := s.pending
			s.hasPend = false
			s.mu.Unlock()
			fn(val)
		}
	}()
}

func cursorPosInWindow(hwnd uintptr) (x, y int, inside bool) {
	if hwnd == 0 {
		return 0, 0, false
	}
	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	var wr rect
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); r == 0 {
		return 0, 0, false
	}
	inside = pt.X >= wr.Left && pt.X < wr.Right && pt.Y >= wr.Top && pt.Y < wr.Bottom
	return int(pt.X - wr.Left), int(pt.Y - wr.Top), inside
}

func lParamClientXY(lParam uintptr) (int, int) {
	x := int(int16(uint16(lParam & 0xffff)))
	y := int(int16(uint16((lParam >> 16) & 0xffff)))
	return x, y
}

type trackMouseEvent struct {
	CbSize      uint32
	DwFlags     uint32
	HwndTrack   uintptr
	DwHoverTime uint32
}

type textAlign int

const (
	alignLeft textAlign = iota
	alignCenter
	alignRight
)

type vectorIconKind int

const (
	iconNone vectorIconKind = iota
	iconNote
	iconPrev
	iconPlay
	iconPause
	iconNext
	iconHeartFilled
	iconHeartOutline
	iconVolumeUp
	iconVolumeDown
	iconVolumeOff
	iconLoop
	iconSingle
	iconShuffle
	iconOrderList
	iconChevronRight
	iconCheck
	iconWindowMode
	iconLyricBadge
	iconLock
	iconUnlock
	iconSettingsGear
	iconPowerQuit
	iconPlaylistQueue
	iconCloseCross
	iconRestoreBox
)

func dpPx(dp float32, dpi float32) int {
	if dpi <= 0 {
		dpi = 1.0
	}
	v := int(math.Round(float64(dp * dpi)))
	if v < 1 && dp > 0 {
		return 1
	}
	return v
}

func dpF(dp float32, dpi float32) float32 {
	if dpi <= 0 {
		dpi = 1.0
	}
	return dp * dpi
}

// MonitorWorkAreaAtPoint returns the monitor work area rect (excluding taskbar) nearest to (px, py).
func MonitorWorkAreaAtPoint(px, py int32) (left, top, right, bottom int) {
	if procMonitorFromPoint.Find() == nil && procGetMonitorInfoW.Find() == nil {
		packedPt := uintptr(uint64(uint32(px)) | (uint64(uint32(py)) << 32))
		hMon, _, _ := procMonitorFromPoint.Call(packedPt, monitorDefaultToNearest)
		if hMon != 0 {
			var mi monitorInfo
			mi.Size = uint32(unsafe.Sizeof(mi))
			r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
			if r != 0 {
				return int(mi.Work.Left), int(mi.Work.Top), int(mi.Work.Right), int(mi.Work.Bottom)
			}
		}
	}
	scrW, scrH := ScreenSize()
	return 0, 0, scrW, scrH
}

// PrimaryWorkArea returns the primary monitor work area rect (excluding taskbar).
func PrimaryWorkArea() (left, top, right, bottom int) {
	if procMonitorFromPoint.Find() == nil && procGetMonitorInfoW.Find() == nil {
		hMon, _, _ := procMonitorFromPoint.Call(0, monitorDefaultToPrimary)
		if hMon != 0 {
			var mi monitorInfo
			mi.Size = uint32(unsafe.Sizeof(mi))
			r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
			if r != 0 {
				return int(mi.Work.Left), int(mi.Work.Top), int(mi.Work.Right), int(mi.Work.Bottom)
			}
		}
	}
	scrW, scrH := ScreenSize()
	return 0, 0, scrW, scrH
}

// clampRectToBounds keeps a w x h box inside [left, right) x [top, bottom).
func clampRectToBounds(x, y, w, h, left, top, right, bottom int) (int, int) {
	if right > left && w < right-left {
		if x < left {
			x = left
		}
		if x+w > right {
			x = right - w
		}
	} else if right > left {
		x = left
	}
	if bottom > top && h < bottom-top {
		if y < top {
			y = top
		}
		if y+h > bottom {
			y = bottom - h
		}
	} else if bottom > top {
		y = top
	}
	return x, y
}

type uiFontSet struct {
	dpi     float32
	title   uintptr
	body    uintptr
	small   uintptr
	badge   uintptr
	titlePx int
	bodyPx  int
	smallPx int
}

func (f *uiFontSet) ensure(dpi float32) {
	if dpi <= 0 {
		dpi = 1.0
	}
	if f.title != 0 && math.Abs(float64(f.dpi-dpi)) < 0.01 {
		return
	}
	f.release()
	f.dpi = dpi

	face := utf16Ptr("Microsoft YaHei UI")
	makeFont := func(px, weight int) uintptr {
		h, _, _ := procCreateFontW.Call(
			uintptr(uint32(-int32(px))), 0, 0, 0,
			uintptr(weight), 0, 0, 0,
			defaultCharset, 0, 0, cleartypeQuality, 0,
			uintptr(unsafe.Pointer(face)),
		)
		return h
	}
	f.titlePx = dpPx(13.0, dpi)
	f.bodyPx = dpPx(12.5, dpi)
	f.smallPx = dpPx(11.0, dpi)
	badgePx := dpPx(10.0, dpi)

	f.title = makeFont(f.titlePx, fwSemiBold)
	f.body = makeFont(f.bodyPx, fwRegular)
	f.small = makeFont(f.smallPx, fwRegular)
	f.badge = makeFont(badgePx, fwBold)
}

func (f *uiFontSet) release() {
	for _, p := range []*uintptr{&f.title, &f.body, &f.small, &f.badge} {
		if *p != 0 {
			_, _, _ = procDeleteObject.Call(*p)
			*p = 0
		}
	}
	f.dpi = 0
}

type dibSurface struct {
	w, h int

	rgba     *image.RGBA
	ras      vector.Rasterizer
	iconMask *image.Alpha

	outDC   uintptr
	outBmp  uintptr
	outOld  uintptr
	outBits []byte

	maskDC   uintptr
	maskBmp  uintptr
	maskOld  uintptr
	maskBits []byte
}

func (s *dibSurface) ensureSize(w, h int) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	if s.w == w && s.h == h && s.rgba != nil && s.outDC != 0 && s.maskDC != 0 {
		return true
	}
	s.release()

	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return false
	}
	defer procReleaseDC.Call(0, screenDC)

	s.outDC, s.outBmp, s.outOld, s.outBits = createTopDownDIB(screenDC, w, h)
	s.maskDC, s.maskBmp, s.maskOld, s.maskBits = createTopDownDIB(screenDC, w, h)
	if s.outDC == 0 || s.outBits == nil || s.maskDC == 0 || s.maskBits == nil {
		s.release()
		return false
	}
	s.rgba = image.NewRGBA(image.Rect(0, 0, w, h))
	s.w = w
	s.h = h
	return true
}

func (s *dibSurface) release() {
	if s.maskDC != 0 {
		if s.maskOld != 0 {
			_, _, _ = procSelectObject.Call(s.maskDC, s.maskOld)
		}
		if s.maskBmp != 0 {
			_, _, _ = procDeleteObject.Call(s.maskBmp)
		}
		_, _, _ = procDeleteDC.Call(s.maskDC)
		s.maskDC, s.maskBmp, s.maskOld, s.maskBits = 0, 0, 0, nil
	}
	if s.outDC != 0 {
		if s.outOld != 0 {
			_, _, _ = procSelectObject.Call(s.outDC, s.outOld)
		}
		if s.outBmp != 0 {
			_, _, _ = procDeleteObject.Call(s.outBmp)
		}
		_, _, _ = procDeleteDC.Call(s.outDC)
		s.outDC, s.outBmp, s.outOld, s.outBits = 0, 0, 0, nil
	}
	s.rgba = nil
	s.iconMask = nil
	s.w = 0
	s.h = 0
}

func (s *dibSurface) clear() {
	if s.rgba != nil {
		clear(s.rgba.Pix)
	}
}

func (s *dibSurface) commit(hwnd uintptr, dstX, dstY int) {
	if s.w <= 0 || s.h <= 0 || s.rgba == nil || s.outDC == 0 || len(s.outBits) < s.w*s.h*4 {
		return
	}
	pix := s.rgba.Pix
	out := s.outBits
	n := s.w * s.h * 4
	for i := 0; i < n; i += 4 {
		a := pix[i+3]
		r := pix[i+0]
		g := pix[i+1]
		b := pix[i+2]
		if r > a {
			r = a
		}
		if g > a {
			g = a
		}
		if b > a {
			b = a
		}
		out[i+0] = b
		out[i+1] = g
		out[i+2] = r
		out[i+3] = a
	}
	if hwnd == 0 {
		return
	}
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return
	}
	defer procReleaseDC.Call(0, screenDC)

	ptDst := point{X: int32(dstX), Y: int32(dstY)}
	ptSrc := point{X: 0, Y: 0}
	sz := winSize{CX: int32(s.w), CY: int32(s.h)}
	blend := blendFunction{
		BlendOp:             acSrcOver,
		SourceConstantAlpha: 255,
		AlphaFormat:         acSrcAlpha,
	}
	_, _, _ = procUpdateLayeredWindow.Call(
		hwnd,
		screenDC,
		uintptr(unsafe.Pointer(&ptDst)),
		uintptr(unsafe.Pointer(&sz)),
		s.outDC,
		uintptr(unsafe.Pointer(&ptSrc)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		ulwAlpha,
	)
}

func addRoundedRectPath(ras *vector.Rasterizer, x0, y0, x1, y1, r float32, ccw bool) {
	w := x1 - x0
	h := y1 - y0
	if w <= 0 || h <= 0 {
		return
	}
	if r < 0 {
		r = 0
	}
	if r > w*0.5 {
		r = w * 0.5
	}
	if r > h*0.5 {
		r = h * 0.5
	}
	if r <= 0.01 {
		if !ccw {
			ras.MoveTo(x0, y0)
			ras.LineTo(x1, y0)
			ras.LineTo(x1, y1)
			ras.LineTo(x0, y1)
			ras.ClosePath()
		} else {
			ras.MoveTo(x0, y0)
			ras.LineTo(x0, y1)
			ras.LineTo(x1, y1)
			ras.LineTo(x1, y0)
			ras.ClosePath()
		}
		return
	}
	const k = float32(0.55228475)
	kr := r * k
	if !ccw {
		ras.MoveTo(x0+r, y0)
		ras.LineTo(x1-r, y0)
		ras.CubeTo(x1-r+kr, y0, x1, y0+r-kr, x1, y0+r)
		ras.LineTo(x1, y1-r)
		ras.CubeTo(x1, y1-r+kr, x1-r+kr, y1, x1-r, y1)
		ras.LineTo(x0+r, y1)
		ras.CubeTo(x0+r-kr, y1, x0, y1-r+kr, x0, y1-r)
		ras.LineTo(x0, y0+r)
		ras.CubeTo(x0, y0+r-kr, x0+r-kr, y0, x0+r, y0)
		ras.ClosePath()
	} else {
		ras.MoveTo(x0+r, y0)
		ras.CubeTo(x0+r-kr, y0, x0, y0+r-kr, x0, y0+r)
		ras.LineTo(x0, y1-r)
		ras.CubeTo(x0, y1-r+kr, x0+r-kr, y1, x0+r, y1)
		ras.LineTo(x1-r, y1)
		ras.CubeTo(x1-r+kr, y1, x1, y1-r+kr, x1, y1-r)
		ras.LineTo(x1, y0+r)
		ras.CubeTo(x1, y0+r-kr, x1-r+kr, y0, x1-r, y0)
		ras.ClosePath()
	}
}

func addCirclePath(ras *vector.Rasterizer, cx, cy, r float32, ccw bool) {
	if r <= 0 {
		return
	}
	const k = float32(0.55228475)
	kr := r * k
	if !ccw {
		ras.MoveTo(cx+r, cy)
		ras.CubeTo(cx+r, cy+kr, cx+kr, cy+r, cx, cy+r)
		ras.CubeTo(cx-kr, cy+r, cx-r, cy+kr, cx-r, cy)
		ras.CubeTo(cx-r, cy-kr, cx-kr, cy-r, cx, cy-r)
		ras.CubeTo(cx+kr, cy-r, cx+r, cy-kr, cx+r, cy)
		ras.ClosePath()
	} else {
		ras.MoveTo(cx+r, cy)
		ras.CubeTo(cx+r, cy-kr, cx+kr, cy-r, cx, cy-r)
		ras.CubeTo(cx-kr, cy-r, cx-r, cy-kr, cx-r, cy)
		ras.CubeTo(cx-r, cy+kr, cx-kr, cy+r, cx, cy+r)
		ras.CubeTo(cx+kr, cy+r, cx+r, cy+kr, cx+r, cy)
		ras.ClosePath()
	}
}

func (s *dibSurface) fillRoundedRect(rectBounds image.Rectangle, radius float32, col color.NRGBA) {
	if s.rgba == nil || col.A == 0 {
		return
	}
	clipped := rectBounds.Intersect(s.rgba.Bounds())
	if clipped.Empty() {
		return
	}
	dx := float32(rectBounds.Min.X - clipped.Min.X)
	dy := float32(rectBounds.Min.Y - clipped.Min.Y)
	s.ras.Reset(clipped.Dx(), clipped.Dy())
	s.ras.DrawOp = draw.Over
	addRoundedRectPath(&s.ras, dx, dy, dx+float32(rectBounds.Dx()), dy+float32(rectBounds.Dy()), radius, false)
	s.ras.Draw(s.rgba, clipped, image.NewUniform(col), image.Point{})
}

func (s *dibSurface) strokeRoundedRect(rectBounds image.Rectangle, radius, strokeW float32, col color.NRGBA) {
	if s.rgba == nil || col.A == 0 || strokeW <= 0 {
		return
	}
	clipped := rectBounds.Intersect(s.rgba.Bounds())
	if clipped.Empty() {
		return
	}
	ox := float32(rectBounds.Min.X - clipped.Min.X)
	oy := float32(rectBounds.Min.Y - clipped.Min.Y)
	w := float32(rectBounds.Dx())
	h := float32(rectBounds.Dy())
	innerR := radius - strokeW
	if innerR < 0 {
		innerR = 0
	}
	s.ras.Reset(clipped.Dx(), clipped.Dy())
	s.ras.DrawOp = draw.Over
	addRoundedRectPath(&s.ras, ox, oy, ox+w, oy+h, radius, false)
	if w > strokeW*2 && h > strokeW*2 {
		addRoundedRectPath(&s.ras, ox+strokeW, oy+strokeW, ox+w-strokeW, oy+h-strokeW, innerR, true)
	}
	s.ras.Draw(s.rgba, clipped, image.NewUniform(col), image.Point{})
}

func (s *dibSurface) fillCircle(cx, cy, rad float32, col color.NRGBA) {
	if s.rgba == nil || col.A == 0 || rad <= 0 {
		return
	}
	pad := int(math.Ceil(float64(rad))) + 2
	box := image.Rect(int(math.Floor(float64(cx)))-pad, int(math.Floor(float64(cy)))-pad, int(math.Ceil(float64(cx)))+pad, int(math.Ceil(float64(cy)))+pad)
	clipped := box.Intersect(s.rgba.Bounds())
	if clipped.Empty() {
		return
	}
	s.ras.Reset(clipped.Dx(), clipped.Dy())
	s.ras.DrawOp = draw.Over
	addCirclePath(&s.ras, cx-float32(clipped.Min.X), cy-float32(clipped.Min.Y), rad, false)
	s.ras.Draw(s.rgba, clipped, image.NewUniform(col), image.Point{})
}

func (s *dibSurface) strokeCircle(cx, cy, rad, strokeW float32, col color.NRGBA) {
	if s.rgba == nil || col.A == 0 || rad <= 0 || strokeW <= 0 {
		return
	}
	outerR := rad + strokeW*0.5
	innerR := rad - strokeW*0.5
	pad := int(math.Ceil(float64(outerR))) + 2
	box := image.Rect(int(math.Floor(float64(cx)))-pad, int(math.Floor(float64(cy)))-pad, int(math.Ceil(float64(cx)))+pad, int(math.Ceil(float64(cy)))+pad)
	clipped := box.Intersect(s.rgba.Bounds())
	if clipped.Empty() {
		return
	}
	s.ras.Reset(clipped.Dx(), clipped.Dy())
	s.ras.DrawOp = draw.Over
	lx := cx - float32(clipped.Min.X)
	ly := cy - float32(clipped.Min.Y)
	addCirclePath(&s.ras, lx, ly, outerR, false)
	if innerR > 0.2 {
		addCirclePath(&s.ras, lx, ly, innerR, true)
	}
	s.ras.Draw(s.rgba, clipped, image.NewUniform(col), image.Point{})
}

func (s *dibSurface) drawHLine(x0, x1, y int, col color.NRGBA) {
	if s.rgba == nil || col.A == 0 || y < 0 || y >= s.h {
		return
	}
	if x0 < 0 {
		x0 = 0
	}
	if x1 > s.w {
		x1 = s.w
	}
	if x1 <= x0 {
		return
	}
	srcA := uint32(col.A)
	srcR := (uint32(col.R) * srcA) / 255
	srcG := (uint32(col.G) * srcA) / 255
	srcB := (uint32(col.B) * srcA) / 255
	inv := 255 - srcA
	row := y * s.rgba.Stride
	for x := x0; x < x1; x++ {
		off := row + x*4
		s.rgba.Pix[off+0] = clampByteU32(srcR + (uint32(s.rgba.Pix[off+0])*inv)/255)
		s.rgba.Pix[off+1] = clampByteU32(srcG + (uint32(s.rgba.Pix[off+1])*inv)/255)
		s.rgba.Pix[off+2] = clampByteU32(srcB + (uint32(s.rgba.Pix[off+2])*inv)/255)
		s.rgba.Pix[off+3] = clampByteU32(srcA + (uint32(s.rgba.Pix[off+3])*inv)/255)
	}
}

// drawImageLeftRounded composites src into dstRect clipping left corners to radius and leaving right corners square.
func (s *dibSurface) drawImageLeftRounded(dstRect image.Rectangle, radius float32, src *image.RGBA) {
	if s.rgba == nil || src == nil || dstRect.Empty() {
		return
	}
	clipped := dstRect.Intersect(s.rgba.Bounds())
	if clipped.Empty() {
		return
	}
	w := float32(dstRect.Dx())
	h := float32(dstRect.Dy())
	if radius > w*0.5 {
		radius = w * 0.5
	}
	if radius > h*0.5 {
		radius = h * 0.5
	}
	if radius < 0 {
		radius = 0
	}

	s.ras.Reset(clipped.Dx(), clipped.Dy())
	s.ras.DrawOp = draw.Over
	ox := float32(dstRect.Min.X - clipped.Min.X)
	oy := float32(dstRect.Min.Y - clipped.Min.Y)
	const k = float32(0.55228475)
	kr := radius * k
	s.ras.MoveTo(ox+radius, oy)
	s.ras.LineTo(ox+w, oy)
	s.ras.LineTo(ox+w, oy+h)
	s.ras.LineTo(ox+radius, oy+h)
	if radius > 0.01 {
		s.ras.CubeTo(ox+radius-kr, oy+h, ox, oy+h-radius+kr, ox, oy+h-radius)
		s.ras.LineTo(ox, oy+radius)
		s.ras.CubeTo(ox, oy+radius-kr, ox+radius-kr, oy, ox+radius, oy)
	} else {
		s.ras.LineTo(ox, oy)
	}
	s.ras.ClosePath()
	s.ras.Draw(s.rgba, clipped, src, image.Point{
		X: clipped.Min.X - dstRect.Min.X + src.Bounds().Min.X,
		Y: clipped.Min.Y - dstRect.Min.Y + src.Bounds().Min.Y,
	})
}

func (s *dibSurface) measureText(font uintptr, txt string) (int, int) {
	if txt == "" || font == 0 || s.maskDC == 0 {
		return 0, 0
	}
	u16, _ := syscall.UTF16FromString(txt)
	n := len(u16) - 1
	if n <= 0 {
		return 0, 0
	}
	oldFont, _, _ := procSelectObject.Call(s.maskDC, font)
	var sz winSize
	_, _, _ = procGetTextExtentPoint32W.Call(s.maskDC, uintptr(unsafe.Pointer(&u16[0])), uintptr(n), uintptr(unsafe.Pointer(&sz)))
	_, _, _ = procSelectObject.Call(s.maskDC, oldFont)
	return int(sz.CX), int(sz.CY)
}

func (s *dibSurface) drawText(font uintptr, txt string, box image.Rectangle, col color.NRGBA, align textAlign) {
	if txt == "" || font == 0 || col.A == 0 || s.rgba == nil || s.maskDC == 0 || len(s.maskBits) < s.w*s.h*4 {
		return
	}
	rc := box.Intersect(s.rgba.Bounds())
	if rc.Empty() {
		return
	}
	u16, _ := syscall.UTF16FromString(txt)
	n := len(u16) - 1
	if n <= 0 {
		return
	}

	// Clear only the target rect inside maskBits so GDI draws white-on-black text cleanly.
	rowBytes := rc.Dx() * 4
	for y := rc.Min.Y; y < rc.Max.Y; y++ {
		off := y*s.w*4 + rc.Min.X*4
		clear(s.maskBits[off : off+rowBytes])
	}

	oldFont, _, _ := procSelectObject.Call(s.maskDC, font)
	_, _, _ = procSetBkMode.Call(s.maskDC, transparentBkMode)
	_, _, _ = procSetTextColor.Call(s.maskDC, 0x00FFFFFF)

	flags := uintptr(dtSingleLine | dtVCenter | dtNoPrefix | dtEndEllipsis)
	switch align {
	case alignCenter:
		flags |= dtCenter
	case alignRight:
		flags |= dtRight
	default:
		flags |= dtLeft
	}
	wrc := rect{
		Left:   int32(rc.Min.X),
		Top:    int32(rc.Min.Y),
		Right:  int32(rc.Max.X),
		Bottom: int32(rc.Max.Y),
	}
	_, _, _ = procDrawTextW.Call(
		s.maskDC,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(n),
		uintptr(unsafe.Pointer(&wrc)),
		flags,
	)
	_, _, _ = procSelectObject.Call(s.maskDC, oldFont)
	_, _, _ = procGdiFlush.Call()

	fgA := uint32(col.A)
	fgR := uint32(col.R)
	fgG := uint32(col.G)
	fgB := uint32(col.B)
	for y := rc.Min.Y; y < rc.Max.Y; y++ {
		maskRow := y * s.w * 4
		dstRow := y * s.rgba.Stride
		for x := rc.Min.X; x < rc.Max.X; x++ {
			mo := maskRow + x*4
			b := uint32(s.maskBits[mo+0])
			g := uint32(s.maskBits[mo+1])
			r := uint32(s.maskBits[mo+2])
			if r == 0 && g == 0 && b == 0 {
				continue
			}
			lum := (77*r + 150*g + 29*b + 128) >> 8
			if lum == 0 {
				continue
			}
			sa := (lum * fgA) / 255
			if sa == 0 {
				continue
			}
			sr := (fgR * sa) / 255
			sg := (fgG * sa) / 255
			sb := (fgB * sa) / 255
			inv := 255 - sa
			do := dstRow + x*4
			s.rgba.Pix[do+0] = clampByteU32(sr + (uint32(s.rgba.Pix[do+0])*inv)/255)
			s.rgba.Pix[do+1] = clampByteU32(sg + (uint32(s.rgba.Pix[do+1])*inv)/255)
			s.rgba.Pix[do+2] = clampByteU32(sb + (uint32(s.rgba.Pix[do+2])*inv)/255)
			s.rgba.Pix[do+3] = clampByteU32(sa + (uint32(s.rgba.Pix[do+3])*inv)/255)
		}
	}
}

func clampByteU32(v uint32) uint8 {
	if v >= 255 {
		return 255
	}
	return uint8(v)
}

func (s *dibSurface) ensureIconMask(w, h int) *image.Alpha {
	if s.iconMask == nil || s.iconMask.Bounds().Dx() < w || s.iconMask.Bounds().Dy() < h {
		mw, mh := w, h
		if mw < 64 {
			mw = 64
		}
		if mh < 64 {
			mh = 64
		}
		s.iconMask = image.NewAlpha(image.Rect(0, 0, mw, mh))
	}
	sub := s.iconMask.SubImage(image.Rect(0, 0, w, h)).(*image.Alpha)
	for y := 0; y < h; y++ {
		off := y * sub.Stride
		clear(sub.Pix[off : off+w])
	}
	return sub
}

func (s *dibSurface) compositeAlphaMask(dstRect image.Rectangle, mask *image.Alpha, col color.NRGBA) {
	if s.rgba == nil || mask == nil || col.A == 0 {
		return
	}
	clipped := dstRect.Intersect(s.rgba.Bounds())
	if clipped.Empty() {
		return
	}
	fgA := uint32(col.A)
	fgR := uint32(col.R)
	fgG := uint32(col.G)
	fgB := uint32(col.B)
	for y := clipped.Min.Y; y < clipped.Max.Y; y++ {
		my := y - dstRect.Min.Y
		dstRow := y * s.rgba.Stride
		mRow := my * mask.Stride
		for x := clipped.Min.X; x < clipped.Max.X; x++ {
			mx := x - dstRect.Min.X
			cov := uint32(mask.Pix[mRow+mx])
			if cov == 0 {
				continue
			}
			sa := (cov * fgA) / 255
			if sa == 0 {
				continue
			}
			sr := (fgR * sa) / 255
			sg := (fgG * sa) / 255
			sb := (fgB * sa) / 255
			inv := 255 - sa
			do := dstRow + x*4
			s.rgba.Pix[do+0] = clampByteU32(sr + (uint32(s.rgba.Pix[do+0])*inv)/255)
			s.rgba.Pix[do+1] = clampByteU32(sg + (uint32(s.rgba.Pix[do+1])*inv)/255)
			s.rgba.Pix[do+2] = clampByteU32(sb + (uint32(s.rgba.Pix[do+2])*inv)/255)
			s.rgba.Pix[do+3] = clampByteU32(sa + (uint32(s.rgba.Pix[do+3])*inv)/255)
		}
	}
}

func addStrokeCapsule(ras *vector.Rasterizer, x0, y0, x1, y1, width float32) {
	if width <= 0 {
		return
	}
	r := width * 0.5
	dx := x1 - x0
	dy := y1 - y0
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length < 0.001 {
		addCirclePath(ras, x0, y0, r, false)
		return
	}
	nx := -dy / length * r
	ny := dx / length * r
	// Clockwise quad in screen coords (+X right, +Y down)
	ras.MoveTo(x0+nx, y0+ny)
	ras.LineTo(x1+nx, y1+ny)
	ras.LineTo(x1-nx, y1-ny)
	ras.LineTo(x0-nx, y0-ny)
	ras.ClosePath()
	addCirclePath(ras, x0, y0, r, false)
	addCirclePath(ras, x1, y1, r, false)
}

func addStrokePolyline(ras *vector.Rasterizer, pts [][2]float32, width float32, closed bool) {
	if len(pts) < 2 {
		return
	}
	for i := 0; i < len(pts)-1; i++ {
		addStrokeCapsule(ras, pts[i][0], pts[i][1], pts[i+1][0], pts[i+1][1], width)
	}
	if closed && len(pts) > 2 {
		last := pts[len(pts)-1]
		addStrokeCapsule(ras, last[0], last[1], pts[0][0], pts[0][1], width)
	}
}

func addStrokeArc(ras *vector.Rasterizer, cx, cy, rad, startRad, endRad, width float32, steps int) {
	if steps < 4 {
		steps = 4
	}
	pts := make([][2]float32, 0, steps+1)
	for i := 0; i <= steps; i++ {
		t := float32(i) / float32(steps)
		ang := float64(startRad + (endRad-startRad)*t)
		pts = append(pts, [2]float32{
			cx + rad*float32(math.Cos(ang)),
			cy + rad*float32(math.Sin(ang)),
		})
	}
	addStrokePolyline(ras, pts, width, false)
}

func addGearOuterPath(ras *vector.Rasterizer, cx, cy, innerR, outerR float32, teeth int) {
	total := teeth * 4
	for i := 0; i < total; i++ {
		phase := i % 4
		ang := (float64(i) / float64(total)) * 2 * math.Pi
		// Slight bevel on tooth flanks
		var r float32
		switch phase {
		case 0:
			r = innerR
			ang -= 0.04
		case 1:
			r = outerR
			ang += 0.04
		case 2:
			r = outerR
			ang -= 0.04
		case 3:
			r = innerR
			ang += 0.04
		}
		x := cx + r*float32(math.Cos(ang))
		y := cy + r*float32(math.Sin(ang))
		if i == 0 {
			ras.MoveTo(x, y)
		} else {
			ras.LineTo(x, y)
		}
	}
	ras.ClosePath()
}

func (s *dibSurface) drawIcon(fonts *uiFontSet, kind vectorIconKind, box image.Rectangle, col color.NRGBA) {
	if s.rgba == nil || col.A == 0 || box.Empty() || kind == iconNone {
		return
	}
	if kind == iconLyricBadge {
		r := float32(box.Dx()) * 0.22
		sw := float32(box.Dx()) * 0.095
		if sw < 1.2 {
			sw = 1.2
		}
		inset := int(math.Round(float64(box.Dx()) * 0.08))
		badgeRect := image.Rect(box.Min.X+inset, box.Min.Y+inset, box.Max.X-inset, box.Max.Y-inset)
		s.strokeRoundedRect(badgeRect, r, sw, col)
		if fonts != nil && fonts.badge != 0 {
			s.drawText(fonts.badge, "词", badgeRect, col, alignCenter)
		}
		return
	}

	w, h := box.Dx(), box.Dy()
	sz := float32(w)
	if float32(h) < sz {
		sz = float32(h)
	}
	if sz < 6 {
		return
	}
	ox := (float32(w) - sz) * 0.5
	oy := (float32(h) - sz) * 0.5

	ras := &s.ras
	ras.Reset(w, h)
	ras.DrawOp = draw.Src
	sw := sz * 0.105
	if sw < 1.35 {
		sw = 1.35
	}

	pt := func(nx, ny float32) (float32, float32) {
		return ox + nx*sz, oy + ny*sz
	}
	seg := func(x0, y0, x1, y1, w float32) {
		ax, ay := pt(x0, y0)
		bx, by := pt(x1, y1)
		addStrokeCapsule(ras, ax, ay, bx, by, w)
	}

	switch kind {
	case iconNote:
		// Eighth-note / double-note stem + beamed top + filled heads
		addCirclePath(ras, ox+sz*0.30, oy+sz*0.74, sz*0.135, false)
		addCirclePath(ras, ox+sz*0.72, oy+sz*0.66, sz*0.135, false)
		seg(0.40, 0.72, 0.40, 0.24, sw)
		seg(0.82, 0.64, 0.82, 0.16, sw)
		x0, y0 := pt(0.38, 0.23)
		x1, y1 := pt(0.84, 0.15)
		x2, y2 := pt(0.84, 0.28)
		x3, y3 := pt(0.38, 0.36)
		ras.MoveTo(x0, y0)
		ras.LineTo(x1, y1)
		ras.LineTo(x2, y2)
		ras.LineTo(x3, y3)
		ras.ClosePath()

	case iconPrev:
		x0, y0 := pt(0.20, 0.22)
		x1, y1 := pt(0.31, 0.78)
		addRoundedRectPath(ras, x0, y0, x1, y1, sz*0.04, false)
		tx0, ty0 := pt(0.80, 0.21)
		tx1, ty1 := pt(0.80, 0.79)
		tx2, ty2 := pt(0.35, 0.50)
		ras.MoveTo(tx0, ty0)
		ras.LineTo(tx1, ty1)
		ras.LineTo(tx2, ty2)
		ras.ClosePath()

	case iconPlay:
		tx0, ty0 := pt(0.28, 0.17)
		tx1, ty1 := pt(0.84, 0.50)
		tx2, ty2 := pt(0.28, 0.83)
		ras.MoveTo(tx0, ty0)
		ras.LineTo(tx1, ty1)
		ras.LineTo(tx2, ty2)
		ras.ClosePath()

	case iconPause:
		r := sz * 0.05
		addRoundedRectPath(ras, ox+sz*0.24, oy+sz*0.19, ox+sz*0.42, oy+sz*0.81, r, false)
		addRoundedRectPath(ras, ox+sz*0.58, oy+sz*0.19, ox+sz*0.76, oy+sz*0.81, r, false)

	case iconNext:
		tx0, ty0 := pt(0.20, 0.21)
		tx1, ty1 := pt(0.65, 0.50)
		tx2, ty2 := pt(0.20, 0.79)
		ras.MoveTo(tx0, ty0)
		ras.LineTo(tx1, ty1)
		ras.LineTo(tx2, ty2)
		ras.ClosePath()
		x0, y0 := pt(0.69, 0.22)
		x1, y1 := pt(0.80, 0.78)
		addRoundedRectPath(ras, x0, y0, x1, y1, sz*0.04, false)

	case iconHeartFilled:
		ras.MoveTo(ox+sz*0.50, oy+sz*0.84)
		ras.CubeTo(ox+sz*0.14, oy+sz*0.62, ox+sz*0.10, oy+sz*0.35, ox+sz*0.24, oy+sz*0.23)
		ras.CubeTo(ox+sz*0.36, oy+sz*0.14, ox+sz*0.50, oy+sz*0.21, ox+sz*0.50, oy+sz*0.31)
		ras.CubeTo(ox+sz*0.50, oy+sz*0.21, ox+sz*0.64, oy+sz*0.14, ox+sz*0.76, oy+sz*0.23)
		ras.CubeTo(ox+sz*0.90, oy+sz*0.35, ox+sz*0.86, oy+sz*0.62, ox+sz*0.50, oy+sz*0.84)
		ras.ClosePath()

	case iconHeartOutline:
		pts := [][2]float32{
			{ox + sz*0.50, oy + sz*0.81},
			{ox + sz*0.25, oy + sz*0.60},
			{ox + sz*0.17, oy + sz*0.42},
			{ox + sz*0.22, oy + sz*0.26},
			{ox + sz*0.35, oy + sz*0.21},
			{ox + sz*0.50, oy + sz*0.31},
			{ox + sz*0.65, oy + sz*0.21},
			{ox + sz*0.78, oy + sz*0.26},
			{ox + sz*0.83, oy + sz*0.42},
			{ox + sz*0.75, oy + sz*0.60},
		}
		addStrokePolyline(ras, pts, sw*0.92, true)

	case iconVolumeUp, iconVolumeDown, iconVolumeOff:
		// Speaker polygon
		ras.MoveTo(ox+sz*0.15, oy+sz*0.39)
		ras.LineTo(ox+sz*0.32, oy+sz*0.39)
		ras.LineTo(ox+sz*0.53, oy+sz*0.21)
		ras.LineTo(ox+sz*0.53, oy+sz*0.79)
		ras.LineTo(ox+sz*0.32, oy+sz*0.61)
		ras.LineTo(ox+sz*0.15, oy+sz*0.61)
		ras.ClosePath()
		if kind == iconVolumeDown || kind == iconVolumeUp {
			addStrokeArc(ras, ox+sz*0.55, oy+sz*0.50, sz*0.18, -0.78, 0.78, sw*0.9, 10)
		}
		if kind == iconVolumeUp {
			addStrokeArc(ras, ox+sz*0.55, oy+sz*0.50, sz*0.32, -0.82, 0.82, sw*0.9, 12)
		}
		if kind == iconVolumeOff {
			seg(0.65, 0.36, 0.86, 0.64, sw*0.95)
			seg(0.86, 0.36, 0.65, 0.64, sw*0.95)
		}

	case iconLoop, iconSingle:
		// Top-left corner + top bar -> right arrow; bottom-right corner + bottom bar -> left arrow.
		seg(0.22, 0.52, 0.22, 0.44, sw*0.90)
		addStrokeArc(ras, ox+sz*0.34, oy+sz*0.44, sz*0.12, math.Pi, math.Pi*1.5, sw*0.90, 8)
		seg(0.34, 0.32, 0.78, 0.32, sw*0.90)
		seg(0.68, 0.22, 0.80, 0.32, sw*0.85)
		seg(0.68, 0.42, 0.80, 0.32, sw*0.85)

		seg(0.78, 0.48, 0.78, 0.56, sw*0.90)
		addStrokeArc(ras, ox+sz*0.66, oy+sz*0.56, sz*0.12, 0, math.Pi*0.5, sw*0.90, 8)
		seg(0.66, 0.68, 0.22, 0.68, sw*0.90)
		seg(0.32, 0.58, 0.20, 0.68, sw*0.85)
		seg(0.32, 0.78, 0.20, 0.68, sw*0.85)

		if kind == iconSingle {
			seg(0.51, 0.40, 0.51, 0.60, sw*0.88)
			seg(0.45, 0.45, 0.51, 0.40, sw*0.82)
		}

	case iconShuffle:
		// Crossed两条曲线箭头
		addStrokePolyline(ras, [][2]float32{
			{ox + sz*0.16, oy + sz*0.31},
			{ox + sz*0.36, oy + sz*0.31},
			{ox + sz*0.64, oy + sz*0.69},
			{ox + sz*0.83, oy + sz*0.69},
		}, sw*0.9, false)
		addStrokePolyline(ras, [][2]float32{
			{ox + sz*0.16, oy + sz*0.69},
			{ox + sz*0.36, oy + sz*0.69},
			{ox + sz*0.64, oy + sz*0.31},
			{ox + sz*0.83, oy + sz*0.31},
		}, sw*0.9, false)
		seg(0.73, 0.21, 0.85, 0.31, sw*0.85)
		seg(0.73, 0.41, 0.85, 0.31, sw*0.85)
		seg(0.73, 0.59, 0.85, 0.69, sw*0.85)
		seg(0.73, 0.79, 0.85, 0.69, sw*0.85)

	case iconOrderList:
		seg(0.20, 0.28, 0.80, 0.28, sw*0.95)
		seg(0.20, 0.50, 0.80, 0.50, sw*0.95)
		seg(0.20, 0.72, 0.62, 0.72, sw*0.95)
		// Small downward/right arrow at bottom-right
		seg(0.72, 0.63, 0.82, 0.72, sw*0.85)
		seg(0.72, 0.81, 0.82, 0.72, sw*0.85)

	case iconChevronRight:
		seg(0.36, 0.24, 0.64, 0.50, sw*0.95)
		seg(0.64, 0.50, 0.36, 0.76, sw*0.95)

	case iconCheck:
		seg(0.20, 0.52, 0.41, 0.74, sw*1.05)
		seg(0.41, 0.74, 0.82, 0.28, sw*1.05)

	case iconWindowMode:
		addRoundedRectPath(ras, ox+sz*0.14, oy+sz*0.18, ox+sz*0.86, oy+sz*0.82, sz*0.12, false)
		innerInset := sw * 0.95
		addRoundedRectPath(ras, ox+sz*0.14+innerInset, oy+sz*0.18+innerInset, ox+sz*0.86-innerInset, oy+sz*0.82-innerInset, sz*0.06, true)
		addRoundedRectPath(ras, ox+sz*0.25, oy+sz*0.50, ox+sz*0.54, oy+sz*0.72, sz*0.04, false)

	case iconLock, iconUnlock:
		addRoundedRectPath(ras, ox+sz*0.22, oy+sz*0.44, ox+sz*0.78, oy+sz*0.86, sz*0.09, false)
		// Keyhole cutout
		addCirclePath(ras, ox+sz*0.50, oy+sz*0.64, sz*0.075, true)
		if kind == iconLock {
			addStrokeArc(ras, ox+sz*0.50, oy+sz*0.36, sz*0.17, math.Pi, math.Pi*2, sw*0.95, 12)
			seg(0.33, 0.36, 0.33, 0.46, sw*0.95)
			seg(0.67, 0.36, 0.67, 0.46, sw*0.95)
		} else {
			addStrokeArc(ras, ox+sz*0.58, oy+sz*0.32, sz*0.17, math.Pi, math.Pi*1.95, sw*0.95, 12)
			seg(0.41, 0.32, 0.41, 0.46, sw*0.95)
		}

	case iconSettingsGear:
		cx, cy := ox+sz*0.50, oy+sz*0.50
		addGearOuterPath(ras, cx, cy, sz*0.30, sz*0.41, 8)
		addCirclePath(ras, cx, cy, sz*0.15, true)

	case iconPowerQuit:
		addStrokeArc(ras, ox+sz*0.50, oy+sz*0.53, sz*0.30, -math.Pi/2+0.52, math.Pi*1.5-0.52, sw, 20)
		seg(0.50, 0.16, 0.50, 0.48, sw)

	case iconPlaylistQueue:
		seg(0.18, 0.27, 0.82, 0.27, sw*0.95)
		seg(0.18, 0.50, 0.82, 0.50, sw*0.95)
		seg(0.18, 0.73, 0.82, 0.73, sw*0.95)

	case iconCloseCross:
		seg(0.24, 0.24, 0.76, 0.76, sw)
		seg(0.76, 0.24, 0.24, 0.76, sw)

	case iconRestoreBox:
		addRoundedRectPath(ras, ox+sz*0.21, oy+sz*0.21, ox+sz*0.79, oy+sz*0.79, sz*0.09, false)
		ins := sw * 0.92
		addRoundedRectPath(ras, ox+sz*0.21+ins, oy+sz*0.21+ins, ox+sz*0.79-ins, oy+sz*0.79-ins, sz*0.04, true)
	}

	mask := s.ensureIconMask(w, h)
	ras.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	ras.DrawOp = draw.Over
	s.compositeAlphaMask(box, mask, col)
}
