//go:build linux && !android

package linux

/*
#cgo linux pkg-config: x11 xext xfixes
#include <errno.h>
#include <stdlib.h>
#include <string.h>
#include <poll.h>
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/Xatom.h>
#include <X11/extensions/shape.h>
#include <X11/extensions/Xfixes.h>

static int mf_x11_poll2(int fd0, int fd1, int timeout_ms) {
	struct pollfd fds[2];
	fds[0].fd = fd0;
	fds[0].events = POLLIN;
	fds[0].revents = 0;
	fds[1].fd = fd1;
	fds[1].events = POLLIN;
	fds[1].revents = 0;
	int rc = poll(fds, 2, timeout_ms);
	if (rc < 0) return (errno == EINTR) ? 0 : -1;
	if (fds[0].revents & (POLLERR | POLLHUP | POLLNVAL)) return -1;
	if (fds[1].revents & (POLLERR | POLLNVAL)) return -1;
	if (rc == 0) return 0;
	int mask = 0;
	if (fds[0].revents & POLLIN) mask |= 1;
	if (fds[1].revents & POLLIN) mask |= 2;
	return mask;
}

static Window mf_x11_create_argb_win(Display *dpy, int screen, XVisualInfo *vinfo, Colormap cmap, int x, int y, int w, int h, unsigned long eventMask) {
	XSetWindowAttributes attrs;
	memset(&attrs, 0, sizeof(attrs));
	attrs.colormap = cmap;
	attrs.border_pixel = 0;
	attrs.background_pixel = 0;
	attrs.override_redirect = True;
	attrs.event_mask = eventMask;
	unsigned long mask = CWColormap | CWBorderPixel | CWBackPixel | CWOverrideRedirect | CWEventMask;
	Window root = RootWindow(dpy, screen);
	Window win = XCreateWindow(dpy, root, x, y, (unsigned int)w, (unsigned int)h, 0,
		vinfo->depth, InputOutput, vinfo->visual, mask, &attrs);
	if (!win) return 0;

	Atom wt = XInternAtom(dpy, "_NET_WM_WINDOW_TYPE", False);
	Atom wtDock = XInternAtom(dpy, "_NET_WM_WINDOW_TYPE_DOCK", False);
	if (wt != None && wtDock != None) {
		XChangeProperty(dpy, win, wt, XA_ATOM, 32, PropModeReplace, (unsigned char *)&wtDock, 1);
	}
	Atom stateAtom = XInternAtom(dpy, "_NET_WM_STATE", False);
	Atom states[4];
	int nStates = 0;
	Atom above = XInternAtom(dpy, "_NET_WM_STATE_ABOVE", False);
	Atom sticky = XInternAtom(dpy, "_NET_WM_STATE_STICKY", False);
	Atom skipTb = XInternAtom(dpy, "_NET_WM_STATE_SKIP_TASKBAR", False);
	Atom skipPg = XInternAtom(dpy, "_NET_WM_STATE_SKIP_PAGER", False);
	if (above != None) states[nStates++] = above;
	if (sticky != None) states[nStates++] = sticky;
	if (skipTb != None) states[nStates++] = skipTb;
	if (skipPg != None) states[nStates++] = skipPg;
	if (stateAtom != None && nStates > 0) {
		XChangeProperty(dpy, win, stateAtom, XA_ATOM, 32, PropModeReplace, (unsigned char *)states, nStates);
	}
	return win;
}

static void mf_x11_set_click_through(Display *dpy, Window win, int clickThrough) {
	if (!win) return;
	if (clickThrough) {
		XserverRegion reg = XFixesCreateRegion(dpy, NULL, 0);
		XFixesSetWindowShapeRegion(dpy, win, ShapeInput, 0, 0, reg);
		XFixesDestroyRegion(dpy, reg);
	} else {
		XFixesSetWindowShapeRegion(dpy, win, ShapeInput, 0, 0, 0);
	}
}

static void mf_x11_put_bgra(Display *dpy, Window win, GC gc, Visual *vis, int depth, void *bgra, int w, int h) {
	if (!dpy || !win || !gc || !vis || !bgra || w <= 0 || h <= 0) return;
	XImage *img = XCreateImage(dpy, vis, (unsigned int)depth, ZPixmap, 0, (char *)bgra, (unsigned int)w, (unsigned int)h, 32, w * 4);
	if (!img) return;
	XPutImage(dpy, win, gc, img, 0, 0, 0, 0, (unsigned int)w, (unsigned int)h);
	img->data = NULL;
	XDestroyImage(img);
}

static Window mf_x11_event_window(const XEvent *ev) {
	return ev->xany.window;
}

static int mf_x11_event_type(const XEvent *ev) {
	return ev->type;
}
*/
import "C"

import (
	"fmt"
	"image"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/overlaydraw"
)

type x11SurfaceBuf struct {
	win    C.Window
	gc     C.GC
	w, h   int
	mapped bool
	cBuf   unsafe.Pointer
	cCap   int
	surf   overlaydraw.Surface
}

func (b *x11SurfaceBuf) ensureCBuffer(nBytes int) unsafe.Pointer {
	if nBytes <= 0 {
		return nil
	}
	if b.cCap < nBytes {
		if b.cBuf != nil {
			C.free(b.cBuf)
			b.cBuf = nil
		}
		b.cBuf = C.calloc(C.size_t(nBytes), 1)
		if b.cBuf == nil {
			b.cCap = 0
			return nil
		}
		b.cCap = nBytes
	}
	return b.cBuf
}

func (b *x11SurfaceBuf) free(dpy *C.Display) {
	if b.cBuf != nil {
		C.free(b.cBuf)
		b.cBuf = nil
		b.cCap = 0
	}
	if dpy != nil {
		if b.gc != nil {
			C.XFreeGC(dpy, b.gc)
			b.gc = nil
		}
		if b.win != 0 {
			C.XDestroyWindow(dpy, b.win)
			b.win = 0
		}
	}
	b.mapped = false
}

type x11Overlay struct {
	cb     ActionCallbacks
	covers *miniCoverLoader

	mu       sync.Mutex
	cfg      config.Config
	ov       OverlayState
	shell    ShellState
	dirtyAll bool
	dirtyLyr bool
	dirtyMin bool
	closed   bool

	wakeR *os.File
	wakeW *os.File
	done  chan struct{}

	// Owned exclusively by runLoop goroutine:
	dpy    *C.Display
	screen C.int
	vinfo  C.XVisualInfo
	cmap   C.Colormap
	scrW   int
	scrH   int
	dpi    float32

	lyricWin   x11SurfaceBuf
	miniWin    x11SurfaceBuf
	volWin     x11SurfaceBuf
	queueWin   x11SurfaceBuf
	lyricStyle overlaydraw.LyricStyle
	lyricLay   overlaydraw.LyricLayout
	lyricMask  *image.Alpha
	lyricX     int
	lyricY     int
	lyricLock  bool

	miniFonts      overlaydraw.FontSet
	miniLay        overlaydraw.MiniLayout
	miniX, miniY   int
	miniHovered    bool
	miniHoverHit   overlaydraw.MiniHitKind
	miniDragging   bool
	miniDragStartX int
	miniDragStartY int
	miniDragWinX   int
	miniDragWinY   int

	volOpen      bool
	volFromWheel bool
	volHideAt    time.Time
	volTrack     image.Rectangle
	volDragging  bool
	volX, volY   int
	volW, volH   int

	queueOpen     bool
	queueLay      overlaydraw.MiniQueueLayout
	queueScroll   int
	queueHoverRow int
	queueX        int
	queueY        int

	lyricDragging   bool
	lyricDragMoved  bool
	lyricDragStartX int
	lyricDragStartY int
	lyricDragWinX   int
	lyricDragWinY   int
	lyricClickTimes []time.Time
	lastLyricSig    string
}

func startX11Overlay(cfg config.Config, cb ActionCallbacks) (*x11Overlay, error) {
	ensureX11Init()
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	x := &x11Overlay{
		cb:            cb,
		cfg:           cfg,
		dirtyAll:      true,
		dirtyLyr:      true,
		dirtyMin:      true,
		wakeR:         r,
		wakeW:         w,
		done:          make(chan struct{}),
		queueHoverRow: -1,
		dpi:           1.0,
	}
	x.covers = newMiniCoverLoader(func() {
		x.mu.Lock()
		x.dirtyMin = true
		x.mu.Unlock()
		x.signal()
	})
	ready := make(chan error, 1)
	go x.runLoop(ready)
	if err := <-ready; err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil, err
	}
	return x, nil
}

func (x *x11Overlay) signal() {
	if x == nil || x.wakeW == nil {
		return
	}
	_, _ = x.wakeW.Write([]byte{1})
}

func (x *x11Overlay) ApplyConfig(cfg config.Config) {
	x.mu.Lock()
	x.cfg = cfg
	x.dirtyAll = true
	x.dirtyLyr = true
	x.dirtyMin = true
	x.mu.Unlock()
	x.signal()
}

func (x *x11Overlay) UpdateLyric(ov OverlayState) {
	x.mu.Lock()
	x.ov = ov
	x.dirtyLyr = true
	if x.shell.MiniMode {
		x.dirtyMin = true
	}
	x.mu.Unlock()
	x.signal()
}

func (x *x11Overlay) UpdateShell(st ShellState) {
	x.mu.Lock()
	x.shell = st
	x.dirtyMin = true
	x.mu.Unlock()
	x.signal()
}

func (x *x11Overlay) Close() {
	if x == nil {
		return
	}
	x.mu.Lock()
	if x.closed {
		x.mu.Unlock()
		return
	}
	x.closed = true
	x.mu.Unlock()
	x.signal()
	<-x.done
}

func (x *x11Overlay) runLoop(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(x.done)

	dpy := C.XOpenDisplay(nil)
	if dpy == nil {
		ready <- fmt.Errorf("XOpenDisplay failed")
		return
	}
	screen := C.XDefaultScreen(dpy)
	var vinfo C.XVisualInfo
	if C.XMatchVisualInfo(dpy, screen, 32, C.TrueColor, &vinfo) == 0 {
		C.XCloseDisplay(dpy)
		ready <- fmt.Errorf("no 32-bit TrueColor visual")
		return
	}
	root := C.XRootWindow(dpy, screen)
	cmap := C.XCreateColormap(dpy, root, vinfo.visual, C.AllocNone)
	x.dpy = dpy
	x.screen = screen
	x.vinfo = vinfo
	x.cmap = cmap
	x.scrW = int(C.XDisplayWidth(dpy, screen))
	x.scrH = int(C.XDisplayHeight(dpy, screen))
	if x.scrW <= 0 {
		x.scrW = 1920
	}
	if x.scrH <= 0 {
		x.scrH = 1080
	}
	x.dpi = detectX11DPI(dpy, screen)
	ready <- nil

	defer func() {
		x.lyricLay.Close()
		x.miniFonts.Release()
		x.lyricWin.free(dpy)
		x.miniWin.free(dpy)
		x.volWin.free(dpy)
		x.queueWin.free(dpy)
		C.XFreeColormap(dpy, cmap)
		C.XCloseDisplay(dpy)
		_ = x.wakeR.Close()
		_ = x.wakeW.Close()
	}()

	xFd := C.int(C.XConnectionNumber(dpy))
	wakeFd := C.int(x.wakeR.Fd())
	drainBuf := make([]byte, 64)

	x.processPending()

	for {
		x.mu.Lock()
		closed := x.closed
		x.mu.Unlock()
		if closed {
			return
		}
		timeout := C.int(250)
		if x.volOpen && x.volFromWheel && !x.volHideAt.IsZero() {
			rem := time.Until(x.volHideAt)
			if rem <= 0 {
				x.volOpen = false
				x.volFromWheel = false
				x.hideWindow(&x.volWin)
				x.renderMini()
			} else if rem < 250*time.Millisecond {
				timeout = C.int(rem.Milliseconds()) + 1
			}
		}

		for C.XPending(dpy) > 0 {
			var ev C.XEvent
			C.XNextEvent(dpy, &ev)
			x.handleXEvent(&ev)
		}

		mask := C.mf_x11_poll2(xFd, wakeFd, timeout)
		if mask < 0 {
			return
		}
		if mask&2 != 0 {
			_, _ = x.wakeR.Read(drainBuf)
		}
		x.processPending()
	}
}

func detectX11DPI(dpy *C.Display, screen C.int) float32 {
	px := float64(C.XDisplayWidth(dpy, screen))
	mm := float64(C.XDisplayWidthMM(dpy, screen))
	if px > 0 && mm > 0 {
		dpi := float32((px / (mm / 25.4)) / 96.0)
		if dpi >= 0.85 && dpi <= 3.0 {
			return dpi
		}
	}
	return 1.0
}

func (x *x11Overlay) ensureWindow(b *x11SurfaceBuf, wx, wy, w, h int, clickThrough bool) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	evMask := C.ulong(C.ExposureMask | C.ButtonPressMask | C.ButtonReleaseMask |
		C.PointerMotionMask | C.EnterWindowMask | C.LeaveWindowMask)
	if b.win == 0 {
		win := C.mf_x11_create_argb_win(x.dpy, x.screen, &x.vinfo, x.cmap, C.int(wx), C.int(wy), C.int(w), C.int(h), evMask)
		if win == 0 {
			return false
		}
		b.win = win
		b.gc = C.XCreateGC(x.dpy, C.Drawable(win), 0, nil)
		b.w, b.h = w, h
		C.mf_x11_set_click_through(x.dpy, win, boolToCInt(clickThrough))
	} else if b.w != w || b.h != h {
		C.XMoveResizeWindow(x.dpy, b.win, C.int(wx), C.int(wy), C.uint(w), C.uint(h))
		b.w, b.h = w, h
	} else {
		C.XMoveWindow(x.dpy, b.win, C.int(wx), C.int(wy))
	}
	return true
}

func (x *x11Overlay) showWindow(b *x11SurfaceBuf) {
	if b.win != 0 && !b.mapped {
		C.XMapRaised(x.dpy, b.win)
		b.mapped = true
	}
}

func (x *x11Overlay) hideWindow(b *x11SurfaceBuf) {
	if b.win != 0 && b.mapped {
		C.XUnmapWindow(x.dpy, b.win)
		b.mapped = false
	}
}

func (x *x11Overlay) commitSurface(b *x11SurfaceBuf) {
	if b.win == 0 || b.surf.W <= 0 || b.surf.H <= 0 {
		return
	}
	nBytes := b.surf.W * b.surf.H * 4
	cptr := b.ensureCBuffer(nBytes)
	if cptr == nil {
		return
	}
	dst := unsafe.Slice((*byte)(cptr), nBytes)
	b.surf.CopyPremultipliedBGRA(dst)
	C.mf_x11_put_bgra(x.dpy, b.win, b.gc, x.vinfo.visual, x.vinfo.depth, cptr, C.int(b.surf.W), C.int(b.surf.H))
	C.XFlush(x.dpy)
}

func boolToCInt(v bool) C.int {
	if v {
		return 1
	}
	return 0
}

func (x *x11Overlay) processPending() {
	x.mu.Lock()
	doAll := x.dirtyAll
	doLyr := x.dirtyLyr
	doMin := x.dirtyMin
	cfg := x.cfg
	ov := x.ov
	st := x.shell
	x.dirtyAll = false
	x.dirtyLyr = false
	x.dirtyMin = false
	x.mu.Unlock()

	if doAll || doLyr {
		x.renderLyric(cfg, ov, doAll)
	}
	if doAll || doMin {
		x.updateMiniState(cfg, st, ov)
	}
}

func (x *x11Overlay) renderLyric(cfg config.Config, ov OverlayState, styleDirty bool) {
	if !cfg.Lyric.Enabled {
		x.hideWindow(&x.lyricWin)
		return
	}
	line1, line2 := ov.Line1, ov.Line2
	if !ov.DoubleLine {
		line2 = ""
	}
	if line1 == "" && line2 == "" && cfg.Lyric.Locked {
		x.hideWindow(&x.lyricWin)
		return
	}

	if styleDirty || x.lyricLay.MainSlot == nil {
		x.lyricLay.Close()
		x.lyricStyle = buildLyricStyleFromConfig(cfg, x.dpi)
		x.lyricLay = overlaydraw.ComputeLyricLayout(x.lyricStyle, x.scrW)
		lx := cfg.Lyric.X
		if lx == -1 {
			lx = (x.scrW - x.lyricLay.Width) / 2
		}
		ly := cfg.Lyric.Y
		lx, ly = overlaydraw.ClampRectToBounds(lx, ly, x.lyricLay.Width, x.lyricLay.Height, 0, -4, x.scrW, x.scrH)
		x.lyricX, x.lyricY = lx, ly
	}

	if x.ensureWindow(&x.lyricWin, x.lyricX, x.lyricY, x.lyricLay.Width, x.lyricLay.Height, cfg.Lyric.Locked) {
		if x.lyricLock != cfg.Lyric.Locked {
			x.lyricLock = cfg.Lyric.Locked
			C.mf_x11_set_click_through(x.dpy, x.lyricWin.win, boolToCInt(cfg.Lyric.Locked))
		}
		sig := fmt.Sprintf("%s|%s|%d|%v|%v|%dx%d", line1, line2, int(ov.SweepRatio*50), cfg.Lyric.Locked, ov.DoubleLine, x.lyricLay.Width, x.lyricLay.Height)
		if styleDirty || sig != x.lastLyricSig || !x.lyricWin.mapped {
			x.lastLyricSig = sig
			if x.lyricMask == nil || x.lyricMask.Bounds().Dx() != x.lyricLay.Width || x.lyricMask.Bounds().Dy() != x.lyricLay.Height {
				x.lyricMask = image.NewAlpha(image.Rect(0, 0, x.lyricLay.Width, x.lyricLay.Height))
			}
			overlaydraw.RenderDesktopLyric(&x.lyricWin.surf, x.lyricMask, x.lyricLay, x.lyricStyle, overlaydraw.LyricState{
				Line1:      line1,
				Line2:      line2,
				SweepRatio: ov.SweepRatio,
				Locked:     cfg.Lyric.Locked,
				DoubleLine: ov.DoubleLine,
				Playing:    ov.Playing,
			})
			x.showWindow(&x.lyricWin)
			x.commitSurface(&x.lyricWin)
		}
	}
}

func (x *x11Overlay) updateMiniState(cfg config.Config, st ShellState, ov OverlayState) {
	if !st.MiniMode {
		x.volOpen = false
		x.queueOpen = false
		x.hideWindow(&x.volWin)
		x.hideWindow(&x.queueWin)
		x.hideWindow(&x.miniWin)
		return
	}
	x.miniLay = overlaydraw.ComputeMiniLayout(x.dpi)
	if !x.miniDragging {
		if cfg.MiniX < 0 || cfg.MiniY < 0 {
			margin := overlaydraw.DpPx(20, x.dpi)
			x.miniX, x.miniY = overlaydraw.ClampRectToBounds(x.scrW-x.miniLay.WinW-margin, margin, x.miniLay.WinW, x.miniLay.WinH, 0, 0, x.scrW, x.scrH)
		} else {
			x.miniX, x.miniY = overlaydraw.ClampRectToBounds(cfg.MiniX, cfg.MiniY, x.miniLay.WinW, x.miniLay.WinH, 0, 0, x.scrW, x.scrH)
		}
	}
	x.renderMini()
	if x.volOpen {
		x.renderMiniVol()
	}
	if x.queueOpen {
		x.renderMiniQueue()
	}
}

func (x *x11Overlay) renderMini() {
	x.mu.Lock()
	cfg := x.cfg
	st := x.shell
	ov := x.ov
	x.mu.Unlock()
	if !st.MiniMode {
		return
	}
	l := x.miniLay
	if l.WinW <= 0 {
		l = overlaydraw.ComputeMiniLayout(x.dpi)
		x.miniLay = l
	}
	covSz := l.CoverRect.Dx() - 1
	cov := x.covers.Get(st.TrackID, st.PicURL, cfg.ProxyMode, covSz)
	if x.ensureWindow(&x.miniWin, x.miniX, x.miniY, l.WinW, l.WinH, false) {
		overlaydraw.RenderMiniBar(&x.miniWin.surf, &x.miniFonts, l, overlaydraw.MiniBarState{
			TrackName: st.TrackName,
			Artist:    st.Artist,
			LyricLine: ov.Line1,
			Liked:     st.Liked,
			Playing:   st.Playing,
			Volume:    st.Volume,
			QueueOpen: x.queueOpen,
			VolOpen:   x.volOpen,
			Hovered:   x.miniHovered,
			HoverHit:  x.miniHoverHit,
			Cover:     cov,
		})
		x.showWindow(&x.miniWin)
		x.commitSurface(&x.miniWin)
	}
}

func (x *x11Overlay) renderMiniVol() {
	x.mu.Lock()
	st := x.shell
	x.mu.Unlock()
	x.volW = overlaydraw.DpPx(overlaydraw.MiniVolCapWDP, x.dpi)
	x.volH = overlaydraw.DpPx(overlaydraw.MiniVolCapHDP, x.dpi)
	gap := overlaydraw.DpPx(6, x.dpi)
	cx := x.miniX + (x.miniLay.VolBtn.Min.X+x.miniLay.VolBtn.Max.X)/2
	vy := x.miniY + x.miniLay.WinH + gap
	if vy+x.volH > x.scrH && x.miniY-gap-x.volH >= 0 {
		vy = x.miniY - gap - x.volH
	}
	x.volX, x.volY = overlaydraw.ClampRectToBounds(cx-x.volW/2, vy, x.volW, x.volH, 0, 0, x.scrW, x.scrH)
	if x.ensureWindow(&x.volWin, x.volX, x.volY, x.volW, x.volH, false) {
		x.volTrack = overlaydraw.RenderMiniVolume(&x.volWin.surf, &x.miniFonts, x.dpi, st.Volume)
		x.showWindow(&x.volWin)
		x.commitSurface(&x.volWin)
	}
}

func (x *x11Overlay) renderMiniQueue() {
	x.mu.Lock()
	st := x.shell
	x.mu.Unlock()
	ql := overlaydraw.ComputeMiniQueueLayout(len(st.Queue), x.dpi)
	x.queueLay = ql
	gap := overlaydraw.DpPx(4, x.dpi)
	qy := x.miniY + x.miniLay.WinH + gap
	if qy+ql.Height > x.scrH && x.miniY-gap-ql.Height >= 0 {
		qy = x.miniY - gap - ql.Height
	}
	x.queueX, x.queueY = overlaydraw.ClampRectToBounds(x.miniX, qy, ql.Width, ql.Height, 0, 0, x.scrW, x.scrH)
	x.queueScroll = overlaydraw.EnsureQueueIndexVisible(x.queueScroll, st.QueueIndex, len(st.Queue))
	items := make([]overlaydraw.MiniTrackItem, len(st.Queue))
	for i, it := range st.Queue {
		items[i] = overlaydraw.MiniTrackItem{ID: it.ID, Name: it.Name, Artist: it.Artist}
	}
	if x.ensureWindow(&x.queueWin, x.queueX, x.queueY, ql.Width, ql.Height, false) {
		overlaydraw.RenderMiniQueue(&x.queueWin.surf, &x.miniFonts, ql, overlaydraw.MiniQueueState{
			Queue:      items,
			QueueIndex: st.QueueIndex,
			Playing:    st.Playing,
			Scroll:     x.queueScroll,
			HoverRow:   x.queueHoverRow,
		})
		x.showWindow(&x.queueWin)
		x.commitSurface(&x.queueWin)
	}
}

func (x *x11Overlay) handleXEvent(ev *C.XEvent) {
	win := C.mf_x11_event_window(ev)
	typ := int(C.mf_x11_event_type(ev))
	switch win {
	case x.lyricWin.win:
		x.handleLyricXEvent(ev, typ)
	case x.miniWin.win:
		x.handleMiniXEvent(ev, typ)
	case x.volWin.win:
		x.handleVolXEvent(ev, typ)
	case x.queueWin.win:
		x.handleQueueXEvent(ev, typ)
	}
}

func (x *x11Overlay) handleLyricXEvent(ev *C.XEvent, typ int) {
	switch typ {
	case C.Expose:
		x.commitSurface(&x.lyricWin)
	case C.ButtonPress:
		be := (*C.XButtonEvent)(unsafe.Pointer(ev))
		switch be.button {
		case 1:
			x.lyricDragging = true
			x.lyricDragMoved = false
			x.lyricDragStartX = int(be.x_root)
			x.lyricDragStartY = int(be.y_root)
			x.lyricDragWinX = x.lyricX
			x.lyricDragWinY = x.lyricY
		case 4, 5:
			delta := float32(2)
			if be.button == 5 {
				delta = -2
			}
			x.mu.Lock()
			nextSz := x.cfg.Lyric.FontSize + delta
			if nextSz < 12 {
				nextSz = 12
			}
			if nextSz > 72 {
				nextSz = 72
			}
			x.cfg.Lyric.FontSize = nextSz
			w := x.cfg.Lyric.Width
			lx, ly := x.lyricX, x.lyricY
			x.dirtyAll = true
			x.mu.Unlock()
			if x.cb.OnPositionSaved != nil {
				go x.cb.OnPositionSaved(lx, ly, w, nextSz)
			}
		case 3:
			if x.cb.OnToggleLock != nil {
				go x.cb.OnToggleLock()
			}
		}
	case C.MotionNotify:
		if !x.lyricDragging {
			return
		}
		me := (*C.XMotionEvent)(unsafe.Pointer(ev))
		dx := int(me.x_root) - x.lyricDragStartX
		dy := int(me.y_root) - x.lyricDragStartY
		if math.Abs(float64(dx)) > 4 || math.Abs(float64(dy)) > 4 {
			x.lyricDragMoved = true
		}
		nx, ny := overlaydraw.ClampRectToBounds(x.lyricDragWinX+dx, x.lyricDragWinY+dy, x.lyricLay.Width, x.lyricLay.Height, 0, -4, x.scrW, x.scrH)
		x.lyricX, x.lyricY = nx, ny
		C.XMoveWindow(x.dpy, x.lyricWin.win, C.int(nx), C.int(ny))
	case C.ButtonRelease:
		be := (*C.XButtonEvent)(unsafe.Pointer(ev))
		if be.button != 1 || !x.lyricDragging {
			return
		}
		x.lyricDragging = false
		if x.lyricDragMoved {
			x.mu.Lock()
			x.cfg.Lyric.X = x.lyricX
			x.cfg.Lyric.Y = x.lyricY
			w := x.cfg.Lyric.Width
			fs := x.cfg.Lyric.FontSize
			x.mu.Unlock()
			if x.cb.OnPositionSaved != nil {
				go x.cb.OnPositionSaved(x.lyricX, x.lyricY, w, fs)
			}
			return
		}
		now := time.Now()
		x.mu.Lock()
		triple := x.cfg.Lyric.TripleClickControl
		x.mu.Unlock()
		if triple {
			x.lyricClickTimes = append(x.lyricClickTimes, now)
			if len(x.lyricClickTimes) >= 3 && now.Sub(x.lyricClickTimes[len(x.lyricClickTimes)-3]) <= 700*time.Millisecond {
				x.lyricClickTimes = nil
				if x.cb.OnToggleLock != nil {
					go x.cb.OnToggleLock()
				}
			}
		} else if x.cb.OnToggleLock != nil {
			go x.cb.OnToggleLock()
		}
	}
}

func (x *x11Overlay) handleMiniXEvent(ev *C.XEvent, typ int) {
	switch typ {
	case C.Expose:
		x.commitSurface(&x.miniWin)
	case C.EnterNotify:
		x.miniHovered = true
		x.renderMini()
	case C.LeaveNotify:
		if !x.miniDragging {
			x.miniHovered = false
			x.miniHoverHit = overlaydraw.MiniHitNone
			x.renderMini()
		}
	case C.MotionNotify:
		me := (*C.XMotionEvent)(unsafe.Pointer(ev))
		if x.miniDragging {
			dx := int(me.x_root) - x.miniDragStartX
			dy := int(me.y_root) - x.miniDragStartY
			nx, ny := overlaydraw.ClampRectToBounds(x.miniDragWinX+dx, x.miniDragWinY+dy, x.miniLay.WinW, x.miniLay.WinH, 0, 0, x.scrW, x.scrH)
			x.miniX, x.miniY = nx, ny
			C.XMoveWindow(x.dpy, x.miniWin.win, C.int(nx), C.int(ny))
			if x.volOpen {
				x.renderMiniVol()
			}
			if x.queueOpen {
				x.renderMiniQueue()
			}
			return
		}
		hit := overlaydraw.HitTestMiniTopBar(x.miniLay, x.miniHovered, int(me.x), int(me.y))
		if hit != x.miniHoverHit {
			x.miniHoverHit = hit
			x.renderMini()
		}
	case C.ButtonPress:
		be := (*C.XButtonEvent)(unsafe.Pointer(ev))
		if be.button == 4 || be.button == 5 {
			delta := 0.05
			if be.button == 5 {
				delta = -0.05
			}
			x.mu.Lock()
			v := x.shell.Volume + delta
			if v < 0 {
				v = 0
			} else if v > 1 {
				v = 1
			}
			x.shell.Volume = v
			x.mu.Unlock()
			if x.cb.OnSetVolume != nil {
				go x.cb.OnSetVolume(v)
			}
			x.volOpen = true
			x.volFromWheel = true
			x.volHideAt = time.Now().Add(1600 * time.Millisecond)
			x.renderMiniVol()
			x.renderMini()
			return
		}
		if be.button != 1 {
			return
		}
		hit := overlaydraw.HitTestMiniTopBar(x.miniLay, x.miniHovered, int(be.x), int(be.y))
		switch hit {
		case overlaydraw.MiniHitDrag:
			x.miniDragging = true
			x.miniDragStartX = int(be.x_root)
			x.miniDragStartY = int(be.y_root)
			x.miniDragWinX = x.miniX
			x.miniDragWinY = x.miniY
		case overlaydraw.MiniHitPrev:
			if x.cb.OnPrev != nil {
				go x.cb.OnPrev()
			}
		case overlaydraw.MiniHitPlayPause:
			if x.cb.OnToggle != nil {
				go x.cb.OnToggle()
			}
		case overlaydraw.MiniHitNext:
			if x.cb.OnNext != nil {
				go x.cb.OnNext()
			}
		case overlaydraw.MiniHitLike:
			if x.cb.OnLike != nil {
				go x.cb.OnLike()
			}
		case overlaydraw.MiniHitVolume:
			x.volOpen = !x.volOpen
			x.volFromWheel = false
			if x.volOpen {
				x.renderMiniVol()
			} else {
				x.hideWindow(&x.volWin)
			}
			x.renderMini()
		case overlaydraw.MiniHitQueue:
			x.queueOpen = !x.queueOpen
			if x.queueOpen {
				x.renderMiniQueue()
			} else {
				x.hideWindow(&x.queueWin)
			}
			x.renderMini()
		case overlaydraw.MiniHitCloseToTray:
			x.volOpen = false
			x.queueOpen = false
			x.hideWindow(&x.volWin)
			x.hideWindow(&x.queueWin)
			x.hideWindow(&x.miniWin)
			if x.cb.OnCloseMiniToTray != nil {
				go x.cb.OnCloseMiniToTray()
			}
		case overlaydraw.MiniHitRestoreFull:
			x.volOpen = false
			x.queueOpen = false
			x.hideWindow(&x.volWin)
			x.hideWindow(&x.queueWin)
			x.hideWindow(&x.miniWin)
			if x.cb.OnOpenUI != nil {
				go x.cb.OnOpenUI()
			}
		}
	case C.ButtonRelease:
		be := (*C.XButtonEvent)(unsafe.Pointer(ev))
		if be.button == 1 && x.miniDragging {
			x.miniDragging = false
			if x.cb.OnMiniPosSaved != nil {
				go x.cb.OnMiniPosSaved(x.miniX, x.miniY)
			}
		}
	}
}

func (x *x11Overlay) handleVolXEvent(ev *C.XEvent, typ int) {
	switch typ {
	case C.Expose:
		x.commitSurface(&x.volWin)
	case C.ButtonPress:
		be := (*C.XButtonEvent)(unsafe.Pointer(ev))
		if be.button == 1 {
			x.volDragging = true
			x.volFromWheel = false
			x.setVolAtLocalX(int(be.x))
		}
	case C.MotionNotify:
		if x.volDragging {
			me := (*C.XMotionEvent)(unsafe.Pointer(ev))
			x.setVolAtLocalX(int(me.x))
		}
	case C.ButtonRelease:
		x.volDragging = false
	}
}

func (x *x11Overlay) setVolAtLocalX(px int) {
	tr := x.volTrack
	if tr.Dx() <= 0 {
		return
	}
	v := float64(px-tr.Min.X) / float64(tr.Dx())
	if v < 0 {
		v = 0
	} else if v > 1 {
		v = 1
	}
	x.mu.Lock()
	x.shell.Volume = v
	x.mu.Unlock()
	if x.cb.OnSetVolume != nil {
		go x.cb.OnSetVolume(v)
	}
	x.renderMiniVol()
	x.renderMini()
}

func (x *x11Overlay) handleQueueXEvent(ev *C.XEvent, typ int) {
	switch typ {
	case C.Expose:
		x.commitSurface(&x.queueWin)
	case C.LeaveNotify:
		if x.queueHoverRow != -1 {
			x.queueHoverRow = -1
			x.renderMiniQueue()
		}
	case C.MotionNotify:
		me := (*C.XMotionEvent)(unsafe.Pointer(ev))
		x.mu.Lock()
		n := len(x.shell.Queue)
		x.mu.Unlock()
		row := overlaydraw.HitTestMiniQueueRow(x.queueLay, x.queueScroll, n, int(me.x), int(me.y))
		if row != x.queueHoverRow {
			x.queueHoverRow = row
			x.renderMiniQueue()
		}
	case C.ButtonPress:
		be := (*C.XButtonEvent)(unsafe.Pointer(ev))
		x.mu.Lock()
		n := len(x.shell.Queue)
		x.mu.Unlock()
		switch be.button {
		case 4:
			x.queueScroll = overlaydraw.ClampQueueScroll(x.queueScroll-2, n)
			x.renderMiniQueue()
		case 5:
			x.queueScroll = overlaydraw.ClampQueueScroll(x.queueScroll+2, n)
			x.renderMiniQueue()
		case 1:
			row := overlaydraw.HitTestMiniQueueRow(x.queueLay, x.queueScroll, n, int(be.x), int(be.y))
			if row >= 0 && x.cb.OnPlayQueueIndex != nil {
				go x.cb.OnPlayQueueIndex(row)
			}
		}
	}
}

func IsX11Available() bool {
	return strings.TrimSpace(os.Getenv("DISPLAY")) != ""
}
