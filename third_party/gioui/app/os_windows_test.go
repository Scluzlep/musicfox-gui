// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"fmt"
	"image"
	"runtime"
	"sync"
	"testing"
	"unsafe"

	"gioui.org/app/internal/windows"
	"gioui.org/widget"
)

var (
	win32TestOnce sync.Once
	win32TestJobs chan func()
)

func runOnWin32TestThread(fn func()) {
	win32TestOnce.Do(func() {
		win32TestJobs = make(chan func())
		ready := make(chan struct{})
		go func() {
			runtime.LockOSThread()
			windows.SetThreadDpiAwarenessContext()
			close(ready)
			for job := range win32TestJobs {
				job()
			}
		}()
		<-ready
	})
	done := make(chan struct{})
	win32TestJobs <- func() {
		defer close(done)
		fn()
	}
	<-done
}

// withHiddenWin32Window creates a hidden Win32 window on a dedicated locked OS
// thread and runs fn on that same thread so Win32 messages stay single-threaded
// and no window is ever shown on screen.
func withHiddenWin32Window(t *testing.T, fn func(w *window) error) {
	t.Helper()

	var runErr error
	var panicked any
	runOnWin32TestThread(func() {
		defer func() {
			if r := recover(); r != nil {
				panicked = r
			}
		}()

		gw := new(Window)
		gw.nocontext = true
		gw.decorations.Decorations = new(widget.Decorations)
		cb := &callbacks{w: gw}
		w := &window{w: cb}
		w.loop = newEventLoop(cb, func() {})
		w.loop.delivering = true
		cb.SetDriver(w)
		if err := w.init(); err != nil {
			runErr = fmt.Errorf("w.init() failed (class=%#x handle=%#x): %w", resources.class, resources.handle, err)
			return
		}
		winMap.Store(w.hwnd, w)
		defer func() {
			winMap.Delete(w.hwnd)
			if w.hwnd != 0 {
				windows.DestroyWindow(w.hwnd)
				w.hwnd = 0
			}
			w.hdc = 0
		}()

		runErr = fn(w)
	})

	if panicked != nil {
		t.Fatalf("panic in hidden win32 window goroutine: %v", panicked)
	}
	if runErr != nil {
		t.Fatal(runErr)
	}
}

func TestUpdatePreservesFullscreenWithOverlappedStyle(t *testing.T) {
	withHiddenWin32Window(t, func(w *window) error {
		windows.SetWindowPos(
			w.hwnd,
			0,
			80, 90, 960, 640,
			windows.SWP_NOZORDER|windows.SWP_NOACTIVATE,
		)

		w.inFullscreen = false
		w.update()
		if got := w.config.Mode; got != Windowed {
			return fmt.Errorf("initial Mode = %v, want %v", got, Windowed)
		}
		if w.w.w.coalesced.cfg == nil || w.w.w.coalesced.cfg.Config.Mode != Windowed {
			return fmt.Errorf("expected initial Windowed ConfigEvent, got %+v", w.w.w.coalesced.cfg)
		}
		w.w.w.coalesced.cfg = nil

		// Keep WS_OVERLAPPEDWINDOW set on the HWND while inFullscreen=true to verify
		// transient style bits / WindowPos changes cannot misclassify Fullscreen as Windowed.
		style := windows.GetWindowLong(w.hwnd, windows.GWL_STYLE)
		if style&windows.WS_OVERLAPPEDWINDOW == 0 {
			return fmt.Errorf("expected WS_OVERLAPPEDWINDOW on test HWND, got style=%#x", style)
		}
		w.inFullscreen = true
		w.config.Mode = Fullscreen
		w.configured = true

		// Resizing via SetWindowPos synchronously dispatches WM_WINDOWPOSCHANGED -> w.update().
		windows.SetWindowPos(
			w.hwnd,
			0,
			0, 0, 1040, 720,
			windows.SWP_NOZORDER|windows.SWP_NOACTIVATE,
		)
		cr := windows.GetClientRect(w.hwnd)
		curSize := image.Pt(int(cr.Right-cr.Left), int(cr.Bottom-cr.Top))
		if got := w.config.Mode; got != Fullscreen {
			return fmt.Errorf("WM_WINDOWPOSCHANGED misclassified fullscreen window as %v", got)
		}
		if w.config.Size != curSize {
			return fmt.Errorf("w.config.Size = %v, want %v", w.config.Size, curSize)
		}
		if w.w.w.coalesced.cfg == nil || w.w.w.coalesced.cfg.Config.Mode != Fullscreen {
			return fmt.Errorf("expected Fullscreen ConfigEvent on resize while fullscreen, got %+v", w.w.w.coalesced.cfg)
		}
		w.w.w.coalesced.cfg = nil

		// Subsequent update() with unchanged size must remain Fullscreen and emit nothing.
		w.update()
		if got := w.config.Mode; got != Fullscreen {
			return fmt.Errorf("update() misclassified fullscreen window with WS_OVERLAPPEDWINDOW as %v", got)
		}
		if w.w.w.coalesced.cfg != nil {
			return fmt.Errorf("unexpected ConfigEvent emitted while fullscreen: %+v", w.w.w.coalesced.cfg.Config)
		}

		// Clearing inFullscreen returns classification to Windowed.
		w.inFullscreen = false
		w.update()
		if got := w.config.Mode; got != Windowed {
			return fmt.Errorf("after exiting fullscreen Mode = %v, want %v", got, Windowed)
		}
		if w.w.w.coalesced.cfg == nil || w.w.w.coalesced.cfg.Config.Mode != Windowed {
			return fmt.Errorf("expected Windowed ConfigEvent after exiting fullscreen, got %+v", w.w.w.coalesced.cfg)
		}
		return nil
	})
}

func TestNCCalcSizeTreatsInFullscreenAsFullscreen(t *testing.T) {
	withHiddenWin32Window(t, func(w *window) error {
		w.config.Decorated = false
		w.inFullscreen = true
		w.config.Mode = Minimized

		orig := windows.Rect{Left: 0, Top: 0, Right: 1280, Bottom: 720}
		params := windows.NCCalcSizeParams{
			Rgrc: [3]windows.Rect{orig},
		}
		ret := windowProc(w.hwnd, windows.WM_NCCALCSIZE, 1, uintptr(unsafe.Pointer(&params)))
		if ret != 0 {
			return fmt.Errorf("WM_NCCALCSIZE returned %d, want 0", ret)
		}
		if params.Rgrc[0] != orig {
			return fmt.Errorf("WM_NCCALCSIZE modified fullscreen rect: got %+v, want %+v", params.Rgrc[0], orig)
		}
		return nil
	})
}

func TestFullscreenRestoreRectInvariants(t *testing.T) {
	saved := windows.Rect{Left: 120, Top: 140, Right: 1240, Bottom: 880} // 1120x740

	t.Run("WindowedExitIgnoresMismatchedConfigSize", func(t *testing.T) {
		w := &window{
			inFullscreen: true,
			savedRect:    saved,
			config: Config{
				Mode:      Fullscreen,
				Size:      image.Pt(1920, 1080),
				Decorated: true,
			},
		}
		wasFullscreen := w.inFullscreen || w.config.Mode == Fullscreen
		if !wasFullscreen {
			t.Fatal("expected wasFullscreen to be true")
		}

		gotSaved, useSaved := w.consumeFullscreenRestore(wasFullscreen)
		if !useSaved {
			t.Fatal("expected useSavedRect to be true")
		}
		if w.inFullscreen {
			t.Fatal("expected inFullscreen to be false after exit")
		}
		if hasValidRect(w.savedRect) {
			t.Fatalf("expected savedRect to be cleared, got %+v", w.savedRect)
		}

		// Upper layer may pass fullscreen size (1920x1080) or an explicit Size(...) different from prevSize.
		for _, cnfSize := range []image.Point{
			{X: 1920, Y: 1080},
			{X: 900, Y: 600},
			{},
		} {
			cnf := Config{Mode: Windowed, Size: cnfSize, Decorated: true}
			x, y, width, height := resolveWindowedRect(useSaved, gotSaved, cnf, windows.WS_OVERLAPPEDWINDOW)
			if x != saved.Left || y != saved.Top || width != 1120 || height != 740 {
				t.Fatalf("cnf.Size=%v: got (%d,%d,%d,%d), want (%d,%d,1120,740)",
					cnfSize, x, y, width, height, saved.Left, saved.Top)
			}
		}
	})

	t.Run("RepeatedFullscreenDoesNotOverwriteSavedRect", func(t *testing.T) {
		withHiddenWin32Window(t, func(w *window) error {
			windows.SetWindowPos(
				w.hwnd,
				0,
				100, 110, 920, 610,
				windows.SWP_NOZORDER|windows.SWP_NOACTIVATE,
			)
			initialRect := windows.GetWindowRect(w.hwnd)

			w.inFullscreen = false
			w.config.Mode = Windowed
			wasFullscreen := w.inFullscreen || w.config.Mode == Fullscreen
			w.enterFullscreen(wasFullscreen, windows.GetWindowPlacement(w.hwnd))
			if !w.inFullscreen {
				return fmt.Errorf("expected inFullscreen to be true")
			}
			if w.savedRect != initialRect {
				return fmt.Errorf("captured savedRect=%+v, want %+v", w.savedRect, initialRect)
			}

			// Simulate monitor-sized HWND and intermediate modes (e.g. OS minimize while fullscreen).
			windows.SetWindowPos(
				w.hwnd,
				0,
				0, 0, 1280, 720,
				windows.SWP_NOZORDER|windows.SWP_NOACTIVATE,
			)
			for _, prevMode := range []WindowMode{Fullscreen, Minimized, Windowed} {
				w.config.Mode = prevMode
				wasFullscreen = w.inFullscreen || prevMode == Fullscreen
				if !wasFullscreen {
					return fmt.Errorf("prevMode=%v with inFullscreen=true should yield wasFullscreen=true", prevMode)
				}
				w.enterFullscreen(wasFullscreen, windows.GetWindowPlacement(w.hwnd))
				if w.savedRect != initialRect {
					return fmt.Errorf("prevMode=%v overwrote savedRect to %+v, want %+v", prevMode, w.savedRect, initialRect)
				}
			}

			// Transitioning out to Minimized or Maximized clears inFullscreen and savedRect cleanly.
			gotSaved, useSaved := w.consumeFullscreenRestore(true)
			if !useSaved || gotSaved != initialRect {
				return fmt.Errorf("got (%+v, %v), want (%+v, true)", gotSaved, useSaved, initialRect)
			}
			if w.inFullscreen || hasValidRect(w.savedRect) {
				return fmt.Errorf("expected clean state after exit, got inFullscreen=%v savedRect=%+v", w.inFullscreen, w.savedRect)
			}
			return nil
		})
	})

	t.Run("FullscreenToMinimizedAndMaximizedClearsState", func(t *testing.T) {
		w := &window{
			inFullscreen: true,
			savedRect:    saved,
			savedMax:     true,
			config: Config{
				Mode: Fullscreen,
				Size: image.Pt(1920, 1080),
			},
		}
		wasFullscreen := w.inFullscreen || w.config.Mode == Fullscreen
		gotSaved, useSaved := w.consumeFullscreenRestore(wasFullscreen)
		if !useSaved {
			t.Fatal("expected useSavedRect to be true")
		}
		x, y, width, height := rectOriginAndSize(gotSaved)
		if x != saved.Left || y != saved.Top || width != 1120 || height != 740 {
			t.Fatalf("Minimized restore rect got (%d,%d,%d,%d), want (%d,%d,1120,740)",
				x, y, width, height, saved.Left, saved.Top)
		}
		if w.inFullscreen || w.savedMax || hasValidRect(w.savedRect) {
			t.Fatalf("expected cleared fullscreen state, got inFullscreen=%v savedMax=%v savedRect=%+v",
				w.inFullscreen, w.savedMax, w.savedRect)
		}

		// Maximized -> Fullscreen -> Maximized also clears inFullscreen, savedRect, and savedMax.
		w.inFullscreen = true
		w.savedRect = saved
		w.savedMax = true
		w.config.Mode = Fullscreen
		w.consumeFullscreenRestore(w.inFullscreen || w.config.Mode == Fullscreen)
		if w.inFullscreen || w.savedMax || hasValidRect(w.savedRect) {
			t.Fatalf("expected cleared fullscreen state after Maximized exit, got inFullscreen=%v savedMax=%v savedRect=%+v",
				w.inFullscreen, w.savedMax, w.savedRect)
		}
	})

	t.Run("NormalWindowedResizeWithoutSavedRectUsesConfigSize", func(t *testing.T) {
		w := &window{
			inFullscreen: false,
			config: Config{
				Mode: Windowed,
				Size: image.Pt(800, 600),
			},
		}
		gotSaved, useSaved := w.consumeFullscreenRestore(false)
		if useSaved {
			t.Fatal("expected useSavedRect to be false when not exiting fullscreen")
		}
		_, _, width, height := resolveWindowedRect(useSaved, gotSaved, Config{
			Mode:      Windowed,
			Size:      image.Pt(1024, 768),
			Decorated: false,
		}, windows.WS_OVERLAPPEDWINDOW)
		if width != 1024 || height != 768 {
			t.Fatalf("got (%d,%d), want (1024,768)", width, height)
		}
	})
}

func TestHitTestResizeBorderLShapedCornersAndGuards(t *testing.T) {
	const W, H = 1120, 740
	winSize := image.Pt(W, H)
	borderSize := image.Pt(4, 4)

	for _, dpi := range []int{96, 144, 192} {
		t.Run(fmt.Sprintf("DPI_%d", dpi), func(t *testing.T) {
			cases := []struct {
				name string
				x, y int
				want uintptr
			}{
				// L-shaped corner arms on all 4 corners (including outside unscaled 4px border).
				{name: "TopLeft_VerticalArm", x: 2, y: 15, want: windows.HTTOPLEFT},
				{name: "TopLeft_HorizontalArm", x: 15, y: 2, want: windows.HTTOPLEFT},
				{name: "TopRight_VerticalArm", x: W - 2, y: 15, want: windows.HTTOPRIGHT},
				{name: "TopRight_HorizontalArm", x: W - 15, y: 2, want: windows.HTTOPRIGHT},
				{name: "BottomLeft_VerticalArm", x: 2, y: H - 15, want: windows.HTBOTTOMLEFT},
				{name: "BottomLeft_HorizontalArm", x: 15, y: H - 2, want: windows.HTBOTTOMLEFT},
				{name: "BottomRight_VerticalArm", x: W - 2, y: H - 15, want: windows.HTBOTTOMRIGHT},
				{name: "BottomRight_HorizontalArm", x: W - 15, y: H - 2, want: windows.HTBOTTOMRIGHT},

				// Mid-edge hits inside scaled edge band (edge >= 6dp even when borderSize is 4px).
				{name: "TopEdge", x: W / 2, y: 5, want: windows.HTTOP},
				{name: "BottomEdge", x: W / 2, y: H - 5, want: windows.HTBOTTOM},
				{name: "LeftEdge", x: 5, y: H / 2, want: windows.HTLEFT},
				{name: "RightEdge", x: W - 5, y: H / 2, want: windows.HTRIGHT},

				// Interior close button and interior client pixels must return 0.
				{name: "CloseButtonInterior", x: W - 20, y: 20, want: 0},
				{name: "WindowCenter", x: W / 2, y: H / 2, want: 0},
			}
			for _, tc := range cases {
				got := hitTestResizeBorder(tc.x, tc.y, winSize, borderSize, dpi)
				if got != tc.want {
					t.Errorf("%s (%d,%d) @ %d DPI: got %d, want %d", tc.name, tc.x, tc.y, dpi, got, tc.want)
				}
			}
		})
	}

	t.Run("WindowHitTestGuards", func(t *testing.T) {
		newTestWin := func(mode WindowMode, minSz, maxSz image.Point, dpi int) *window {
			gw := new(Window)
			return &window{
				w:          &callbacks{w: gw},
				borderSize: borderSize,
				lastDPI:    dpi,
				config: Config{
					Mode:    mode,
					Size:    winSize,
					MinSize: minSz,
					MaxSize: maxSz,
				},
			}
		}

		// Resizable Windowed window with MaxSize == (0,0) and zero lastDPI falls back to 96 DPI.
		wResizable := newTestWin(Windowed, image.Pt(800, 600), image.Point{}, 0)
		if got := wResizable.hitTest(W-2, H-15); got != windows.HTBOTTOMRIGHT {
			t.Fatalf("resizable window corner arm (W-2, H-15): got %d, want HTBOTTOMRIGHT (%d)", got, windows.HTBOTTOMRIGHT)
		}
		if got := wResizable.hitTest(W-20, 20); got != windows.HTCLIENT {
			t.Fatalf("resizable window close button (W-20, 20): got %d, want HTCLIENT (%d)", got, windows.HTCLIENT)
		}

		// Resizable Windowed window with distinct MinSize != MaxSize allows resize.
		wBounded := newTestWin(Windowed, image.Pt(800, 600), image.Pt(1600, 1200), 144)
		if got := wBounded.hitTest(W-15, H-2); got != windows.HTBOTTOMRIGHT {
			t.Fatalf("bounded resizable window corner arm: got %d, want HTBOTTOMRIGHT (%d)", got, windows.HTBOTTOMRIGHT)
		}

		// Non-resizable window (MinSize == MaxSize != 0) must NOT return resize handles.
		wFixed := newTestWin(Windowed, winSize, winSize, 96)
		for _, pt := range []image.Point{{X: 2, Y: 15}, {X: W - 2, Y: H - 15}, {X: W / 2, Y: 2}, {X: 2, Y: H / 2}} {
			if got := wFixed.hitTest(pt.X, pt.Y); got != windows.HTCLIENT {
				t.Fatalf("fixed-size window at %v: got %d, want HTCLIENT (%d)", pt, got, windows.HTCLIENT)
			}
		}

		// Non-Windowed modes (Maximized / Fullscreen) must NOT return resize handles.
		for _, mode := range []WindowMode{Maximized, Fullscreen} {
			wNonWin := newTestWin(mode, image.Pt(800, 600), image.Point{}, 96)
			if got := wNonWin.hitTest(W-2, H-15); got != windows.HTCLIENT {
				t.Fatalf("mode %v at corner arm: got %d, want HTCLIENT (%d)", mode, got, windows.HTCLIENT)
			}
		}
	})
}
