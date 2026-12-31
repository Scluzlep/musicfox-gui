//go:build windows

package win32

import (
	"fmt"
	"math"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

const (
	wsPopup             = 0x80000000
	wsExTopmost         = 0x00000008
	wsExTransparent     = 0x00000020
	wsExToolWindow      = 0x00000080
	wsExLayered         = 0x00080000
	wsExNoActivate      = 0x08000000
	swShowNA            = 8
	swHide              = 0
	swpNoSize           = 0x0001
	swpNoMove           = 0x0002
	swpNoActivate       = 0x0010
	swpFrameChanged     = 0x0020
	gwlExStyle          = -20
	hwndTopmost         = ^uintptr(0) // (HWND)-1
	wmDestroy           = 0x0002
	wmPaint             = 0x000F
	wmClose             = 0x0010
	wmQueryEndSession   = 0x0011
	wmEndSession        = 0x0016
	wmCancelMode        = 0x001F
	wmSetCursor         = 0x0020
	wmMouseActivate     = 0x0021
	wmNcHitTest         = 0x0084
	wmCommand           = 0x0111
	wmTimer             = 0x0113
	wmMouseMove         = 0x0200
	wmLButtonDown       = 0x0201
	wmLButtonUp         = 0x0202
	wmLButtonDblClk     = 0x0203
	wmRButtonUp         = 0x0205
	wmMouseWheel        = 0x020A
	wmCaptureChanged    = 0x0215
	wmDpiChanged        = 0x02E0
	wmHotKey            = 0x0312
	wmInput             = 0x00FF
	wmAppUpdateLyric    = 0x8001
	wmAppApplyConfig    = 0x8002
	wmAppQuit           = 0x8003
	wmAppSuspendHotkeys = 0x8004
	wmAppUpdateShell    = 0x8005
	wmTrayCallback      = 0x8010
	maNoActivate        = 3
	htClient            = 1
	htTransparent       = ^uintptr(0) // -1
	idcArrow            = 32512
	idcSizeWE           = 32644
	idcSizeAll          = 32646
	edgeResizeMargin    = 12
	timerTopmostGuard   = 1
)

var (
	procRegisterClassExW       = user32.NewProc("RegisterClassExW")
	procRegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")
	procCreateWindowExW        = user32.NewProc("CreateWindowExW")
	procDestroyWindow          = user32.NewProc("DestroyWindow")
	procDefWindowProcW         = user32.NewProc("DefWindowProcW")
	procGetMessageW            = user32.NewProc("GetMessageW")
	procTranslateMessage       = user32.NewProc("TranslateMessage")
	procDispatchMessageW       = user32.NewProc("DispatchMessageW")
	procPostMessageW           = user32.NewProc("PostMessageW")
	procPostQuitMessage        = user32.NewProc("PostQuitMessage")
	procShowWindow             = user32.NewProc("ShowWindow")
	procSetWindowPos           = user32.NewProc("SetWindowPos")
	procGetWindowLongPtrW      = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW      = user32.NewProc("SetWindowLongPtrW")
	procGetCursorPos           = user32.NewProc("GetCursorPos")
	procLoadCursorW            = user32.NewProc("LoadCursorW")
	procSetCursor              = user32.NewProc("SetCursor")
	procSetCapture             = user32.NewProc("SetCapture")
	procReleaseCapture         = user32.NewProc("ReleaseCapture")
	procSetTimer               = user32.NewProc("SetTimer")
	procKillTimer              = user32.NewProc("KillTimer")
	procGetModuleHandleW       = kernel32.NewProc("GetModuleHandleW")
)

type ActionCallbacks struct {
	OnToggle          func()
	OnNext            func()
	OnPrev            func()
	OnLike            func()
	OnToggleEnabled   func()
	OnToggleLock      func()
	OnToggleDouble    func()
	OnToggleTriple    func()
	OnResetTopEdge    func()
	OnOpenUI          func()
	OnOpenSettings    func()
	OnQuit            func()
	OnPositionSaved   func(x, y, width int, fontSize float32)
	OnSetVolume       func(float64)
	OnSetPlayMode     func(string)
	OnSetMiniMode     func(bool)
	OnCloseMiniToTray func()
	OnPlayQueueIndex  func(int)
	OnMiniPosSaved    func(x, y int)
}

type OverlayState struct {
	Line1      string
	Line2      string
	SweepRatio float64
	Locked     bool
	DoubleLine bool
	Playing    bool
}

type MiniTrackItem struct {
	ID     int64
	Name   string
	Artist string
}

type ShellState struct {
	TrackID    int64
	TrackName  string
	Artist     string
	PicURL     string
	Liked      bool
	Playing    bool
	Volume     float64
	PlayMode   string
	MiniMode   bool
	Queue      []MiniTrackItem
	QueueIndex int
	QueueVer   uint64
}

type Manager struct {
	mu                sync.RWMutex
	cfg               config.Config
	state             OverlayState
	shellState        ShellState
	cb                ActionCallbacks
	hwnd              uintptr
	ready             chan error
	done              chan struct{}
	overlay           *lyricOverlay
	hotkeys           *hotkeyManager
	hotkeysSuspended  bool
	tray              *trayManager
	mini              *miniWindow
	msgTaskbarCreated uint32
	cursorArrow       uintptr
	cursorSizeWE      uintptr
	cursorSizeAll     uintptr
	dragging          bool
	dragMoved         bool
	resizingEdge      int // -1 left, 0 none, +1 right
	dragCurX          int32
	dragCurY          int32
	dragWinX          int
	dragWinY          int
	dragWinW          int

	lastPostValid   bool
	lastPostLine1   string
	lastPostLine2   string
	lastPostSweep   int
	lastPostLocked  bool
	lastPostDouble  bool
	lastPostPlaying bool

	lastShellValid bool
	lastShellPost  ShellState
}

var (
	activeManagerMu sync.Mutex
	activeManager   *Manager
	wndProcCB       = syscall.NewCallback(globalWndProc)
)

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type point struct {
	X int32
	Y int32
}

type msg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

func cloneShellState(st ShellState) ShellState {
	if len(st.Queue) > 0 {
		q := make([]MiniTrackItem, len(st.Queue))
		copy(q, st.Queue)
		st.Queue = q
	} else {
		st.Queue = nil
	}
	return st
}

func shellStateEqual(a, b ShellState) bool {
	if a.TrackID != b.TrackID ||
		a.TrackName != b.TrackName ||
		a.Artist != b.Artist ||
		a.PicURL != b.PicURL ||
		a.Liked != b.Liked ||
		a.Playing != b.Playing ||
		math.Abs(a.Volume-b.Volume) >= 1e-4 ||
		a.PlayMode != b.PlayMode ||
		a.MiniMode != b.MiniMode ||
		a.QueueIndex != b.QueueIndex ||
		len(a.Queue) != len(b.Queue) {
		return false
	}
	if a.QueueVer != 0 && b.QueueVer != 0 {
		return a.QueueVer == b.QueueVer
	}
	for i := range a.Queue {
		if a.Queue[i] != b.Queue[i] {
			return false
		}
	}
	return true
}

func StartManager(cfg config.Config, cb ActionCallbacks) (*Manager, error) {
	m := &Manager{
		cfg:   cfg,
		cb:    cb,
		ready: make(chan error, 1),
		done:  make(chan struct{}),
		state: OverlayState{
			Locked:     cfg.Lyric.Locked,
			DoubleLine: cfg.Lyric.DoubleLine,
		},
		shellState: ShellState{
			Volume:   cfg.Volume,
			PlayMode: config.NormalizePlayMode(cfg.PlayMode),
		},
	}
	activeManagerMu.Lock()
	activeManager = m
	activeManagerMu.Unlock()

	go m.runLoop()
	if err := <-m.ready; err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) UpdateShellState(st ShellState) {
	if st.QueueVer == 0 {
		st = cloneShellState(st)
		m.mu.Lock()
	} else {
		m.mu.Lock()
		if m.shellState.QueueVer == st.QueueVer && len(m.shellState.Queue) == len(st.Queue) {
			st.Queue = m.shellState.Queue
		} else {
			st = cloneShellState(st)
		}
	}
	enteredMini := st.MiniMode && !m.shellState.MiniMode
	m.shellState = st
	if enteredMini {
		m.lastPostValid = false
	}
	hwnd := m.hwnd
	same := m.lastShellValid && shellStateEqual(m.lastShellPost, st)
	if hwnd == 0 || same {
		m.mu.Unlock()
		return
	}
	m.lastShellValid = true
	m.lastShellPost = st
	m.mu.Unlock()
	_, _, _ = procPostMessageW.Call(hwnd, wmAppUpdateShell, 0, 0)
}

func (m *Manager) shouldAcceptLyricUpdateLocked(st OverlayState, sweepKey int) bool {
	lyricActive := m.cfg.Lyric.Enabled || (m.overlay != nil && m.overlay.isVisible())
	if !lyricActive && !m.shellState.MiniMode {
		return false
	}
	same := m.lastPostValid &&
		st.Line1 == m.lastPostLine1 &&
		st.Line2 == m.lastPostLine2 &&
		sweepKey == m.lastPostSweep &&
		st.Locked == m.lastPostLocked &&
		st.DoubleLine == m.lastPostDouble &&
		st.Playing == m.lastPostPlaying
	return !same
}

func (m *Manager) recordLyricPostLocked(st OverlayState, sweepKey int) {
	m.lastPostValid = true
	m.lastPostLine1 = st.Line1
	m.lastPostLine2 = st.Line2
	m.lastPostSweep = sweepKey
	m.lastPostLocked = st.Locked
	m.lastPostDouble = st.DoubleLine
	m.lastPostPlaying = st.Playing
}

func (m *Manager) UpdateLyric(st OverlayState) {
	sweepKey := int(math.Round(st.SweepRatio * 800))
	m.mu.Lock()
	m.state = st
	hwnd := m.hwnd
	if hwnd == 0 || !m.shouldAcceptLyricUpdateLocked(st, sweepKey) {
		m.mu.Unlock()
		return
	}
	m.recordLyricPostLocked(st, sweepKey)
	m.mu.Unlock()
	_, _, _ = procPostMessageW.Call(hwnd, wmAppUpdateLyric, 0, 0)
}

func (m *Manager) SetHotkeysSuspended(suspended bool) {
	m.mu.Lock()
	changed := m.hotkeysSuspended != suspended
	m.hotkeysSuspended = suspended
	hwnd := m.hwnd
	m.mu.Unlock()
	if changed && hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppSuspendHotkeys, 0, 0)
	}
}

func (m *Manager) ApplyConfig(cfg config.Config) {
	m.mu.Lock()
	m.cfg = cfg
	m.state.Locked = cfg.Lyric.Locked
	m.state.DoubleLine = cfg.Lyric.DoubleLine
	m.lastPostValid = false
	hwnd := m.hwnd
	m.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppApplyConfig, 0, 0)
	}
}

func (m *Manager) Close() {
	m.mu.RLock()
	hwnd := m.hwnd
	m.mu.RUnlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppQuit, 0, 0)
		<-m.done
	}
}

func (m *Manager) runLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(m.done)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	m.cursorArrow, _, _ = procLoadCursorW.Call(0, idcArrow)
	m.cursorSizeWE, _, _ = procLoadCursorW.Call(0, idcSizeWE)
	m.cursorSizeAll, _, _ = procLoadCursorW.Call(0, idcSizeAll)
	className := utf16Ptr("MusicfoxLyricOverlayClass")

	wc := wndClassExW{
		Size:      uint32(unsafe.Sizeof(wndClassExW{})),
		Style:     0x0003, // CS_HREDRAW | CS_VREDRAW
		WndProc:   wndProcCB,
		Instance:  hInst,
		Cursor:    m.cursorArrow,
		ClassName: className,
	}
	atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		// Ignore ERROR_CLASS_ALREADY_EXISTS (1410)
		if errno, ok := err.(syscall.Errno); !ok || errno != 1410 {
			m.ready <- fmt.Errorf("RegisterClassExW: %v", err)
			return
		}
	}

	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()

	exStyle := uintptr(wsExLayered | wsExTopmost | wsExToolWindow | wsExNoActivate)
	if cfg.Lyric.Locked {
		exStyle |= wsExTransparent
	}

	hwnd, _, err := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(utf16Ptr("Musicfox Lyric"))),
		wsPopup,
		0, 0, 800, 80,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		m.ready <- fmt.Errorf("CreateWindowExW: %v", err)
		return
	}

	m.mu.Lock()
	m.hwnd = hwnd
	m.overlay = newLyricOverlay(hwnd, cfg)
	m.hotkeys = newHotkeyManager(hwnd, cfg, m.cb)
	m.tray = newTrayManager(hwnd, cfg, m.cb)
	m.mini = newMiniWindow(hwnd, cfg, m.cb)
	m.mu.Unlock()

	taskbarMsgName := utf16Ptr("TaskbarCreated")
	if msgID, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(taskbarMsgName))); msgID != 0 {
		m.mu.Lock()
		m.msgTaskbarCreated = uint32(msgID)
		m.mu.Unlock()
	}
	runtime.KeepAlive(taskbarMsgName)

	m.overlay.applyConfig(cfg)
	initOv := m.snapshotState()
	initShell := m.snapshotShellState()
	m.overlay.render(initOv)
	m.hotkeys.registerAll(cfg)
	m.tray.updateShellState(initShell)
	m.tray.install()
	m.mini.updateShellState(initShell, initOv, cfg)
	_, _, _ = procSetTimer.Call(hwnd, timerTopmostGuard, 1500, 0)

	m.ready <- nil

	var message msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&message)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&message)))
	}

	m.mu.Lock()
	m.hwnd = 0
	m.mu.Unlock()

	_, _, _ = procKillTimer.Call(hwnd, timerTopmostGuard)
	if m.mini != nil {
		m.mini.cleanup()
	}
	if m.tray != nil {
		m.tray.remove()
	}
	if m.hotkeys != nil {
		m.hotkeys.cleanup()
	}
	if m.overlay != nil {
		m.overlay.cleanup()
	}
}

func (m *Manager) snapshotState() OverlayState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.state
}

func (m *Manager) snapshotShellState() ShellState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneShellState(m.shellState)
}

func globalWndProc(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	activeManagerMu.Lock()
	m := activeManager
	activeManagerMu.Unlock()
	if m == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
		return r
	}
	m.mu.RLock()
	mHwnd := m.hwnd
	ready := m.overlay != nil && m.hotkeys != nil && m.tray != nil
	m.mu.RUnlock()
	if mHwnd == 0 || mHwnd != hwnd || !ready {
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
		return r
	}
	return m.handleMessage(hwnd, uMsg, wParam, lParam)
}

func (m *Manager) edgeAtCursor() int {
	if m.overlay == nil || m.overlay.winW <= 0 {
		return 0
	}
	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	relX := int(pt.X) - m.overlay.winX
	if relX >= 0 && relX <= edgeResizeMargin {
		return -1
	}
	if relX >= m.overlay.winW-edgeResizeMargin && relX <= m.overlay.winW {
		return 1
	}
	return 0
}

func exceedDragThreshold(dx, dy int32, dpi float32) bool {
	if dpi <= 0 {
		dpi = 1.0
	}
	thresh := int32(4 * dpi)
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	return dx > thresh || dy > thresh
}

func (m *Manager) beginLyricDrag(pt point, edge, winX, winY, winW int) {
	m.dragging = true
	m.dragMoved = false
	m.resizingEdge = edge
	m.dragCurX = pt.X
	m.dragCurY = pt.Y
	m.dragWinX = winX
	m.dragWinY = winY
	m.dragWinW = winW
}

func (m *Manager) shouldMoveLyricDrag(pt point, dpi float32) bool {
	if !m.dragging {
		return false
	}
	if m.resizingEdge != 0 {
		m.dragMoved = true
		return true
	}
	if !m.dragMoved {
		if !exceedDragThreshold(pt.X-m.dragCurX, pt.Y-m.dragCurY, dpi) {
			return false
		}
		m.dragMoved = true
	}
	return true
}

func (m *Manager) endLyricDrag() (triggerLock, shouldSave bool) {
	if !m.dragging {
		return false, false
	}
	moved := m.dragMoved
	edge := m.resizingEdge
	m.dragging = false
	m.resizingEdge = 0
	m.dragMoved = false
	if !moved && edge == 0 {
		return true, false
	}
	return false, moved
}

func (m *Manager) finishDrag() {
	x := m.overlay.winX
	y := m.overlay.winY
	w := m.overlay.logicalW
	if w <= 0 {
		w = 1100
	}
	if x == -1 {
		// Avoid colliding with the -1 horizontal-center sentinel on negative multi-monitor drag.
		x = -2
		m.overlay.moveTo(x, y)
	}
	m.mu.Lock()
	m.cfg.Lyric.X = x
	m.cfg.Lyric.Y = y
	m.cfg.Lyric.Width = w
	m.mu.Unlock()
	if m.cb.OnPositionSaved != nil {
		fontSize := m.overlay.fontSize
		go m.cb.OnPositionSaved(x, y, w, fontSize)
	}
}

func (m *Manager) applyAppUpdateLyric() {
	m.mu.RLock()
	cfgEnabled := m.cfg.Lyric.Enabled
	st := m.state
	m.mu.RUnlock()
	if m.overlay != nil && (cfgEnabled || m.overlay.isVisible()) {
		m.overlay.render(st)
	}
	if m.mini != nil {
		m.mini.updateOverlay(st)
	}
}

func (m *Manager) applyAppUpdateShell() {
	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()
	st := m.snapshotShellState()
	ov := m.snapshotState()
	if m.mini != nil && !m.mini.visible && st.MiniMode {
		m.mu.Lock()
		m.lastPostValid = false
		m.mu.Unlock()
	}
	if m.tray != nil {
		m.tray.updateShellState(st)
	}
	if m.mini != nil {
		m.mini.updateShellState(st, ov, cfg)
	}
}

func (m *Manager) handleMessage(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	m.mu.RLock()
	taskbarMsg := m.msgTaskbarCreated
	m.mu.RUnlock()
	if taskbarMsg != 0 && uMsg == taskbarMsg {
		if m.tray != nil {
			m.tray.install()
		}
		return 0
	}

	switch uMsg {
	case wmAppUpdateLyric:
		m.applyAppUpdateLyric()
		return 0
	case wmAppUpdateShell:
		m.applyAppUpdateShell()
		return 0
	case wmAppApplyConfig:
		m.mu.RLock()
		cfg := m.cfg
		st := m.state
		susp := m.hotkeysSuspended
		m.mu.RUnlock()
		if (cfg.Lyric.Locked || !cfg.Lyric.Enabled) && m.dragging {
			moved := m.dragMoved
			m.dragging = false
			m.resizingEdge = 0
			m.dragMoved = false
			_, _, _ = procReleaseCapture.Call()
			if moved {
				m.finishDrag()
				m.mu.RLock()
				cfg.Lyric.X = m.cfg.Lyric.X
				cfg.Lyric.Y = m.cfg.Lyric.Y
				cfg.Lyric.Width = m.cfg.Lyric.Width
				m.mu.RUnlock()
			}
		}
		m.setClickThrough(hwnd, cfg.Lyric.Locked)
		m.overlay.applyConfig(cfg)
		m.overlay.render(st)
		if susp {
			m.hotkeys.unregisterAll()
		} else {
			m.hotkeys.registerAll(cfg)
		}
		m.hotkeys.updateRawInput(cfg)
		m.tray.updateConfig(cfg)
		if m.mini != nil {
			m.mini.applyConfig(cfg)
		}
		return 0
	case wmAppSuspendHotkeys:
		m.mu.RLock()
		cfg := m.cfg
		susp := m.hotkeysSuspended
		m.mu.RUnlock()
		if susp {
			m.hotkeys.unregisterAll()
		} else {
			m.hotkeys.registerAll(cfg)
		}
		return 0
	case wmDpiChanged:
		m.mu.Lock()
		if m.dragging {
			x := m.overlay.winX
			if x == -1 {
				x = -2
			}
			m.cfg.Lyric.X = x
			m.cfg.Lyric.Y = m.overlay.winY
		}
		cfg := m.cfg
		st := m.state
		m.mu.Unlock()
		m.overlay.applyConfig(cfg)
		m.overlay.render(st)
		return 0
	case wmAppQuit:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmTimer:
		if wParam == timerTopmostGuard {
			if !m.dragging {
				m.overlay.ensureTopmost()
			}
			if m.mini != nil {
				m.mini.ensureTopmost()
			}
		}
		return 0
	case wmHotKey:
		m.mu.RLock()
		susp := m.hotkeysSuspended
		m.mu.RUnlock()
		if !susp {
			m.hotkeys.handleHotKey(int(wParam))
		}
		return 0
	case wmInput:
		x, y, w, h := m.overlay.winX, m.overlay.winY, m.overlay.winW, m.overlay.winH
		visible := m.overlay.isVisible()
		if visible {
			m.hotkeys.handleRawInput(lParam, x, y, w, h)
		}
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
		return r
	case wmTrayCallback:
		m.tray.handleTrayEvent(lParam)
		return 0
	case wmMouseActivate:
		return maNoActivate
	case wmNcHitTest:
		m.mu.RLock()
		locked := m.cfg.Lyric.Locked
		m.mu.RUnlock()
		if locked {
			return htTransparent
		}
		return htClient
	case wmSetCursor:
		hitTest := uint16(lParam & 0xffff)
		if hitTest == htClient {
			cur := m.cursorArrow
			m.mu.RLock()
			locked := m.cfg.Lyric.Locked
			m.mu.RUnlock()
			if !locked {
				if m.resizingEdge != 0 || (!m.dragging && m.edgeAtCursor() != 0) {
					cur = m.cursorSizeWE
				} else if m.dragging {
					cur = m.cursorSizeAll
				}
			}
			if cur != 0 {
				_, _, _ = procSetCursor.Call(cur)
			}
			return 1
		}
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
		return r
	case wmLButtonDown:
		m.mu.RLock()
		locked := m.cfg.Lyric.Locked
		m.mu.RUnlock()
		if !locked {
			var pt point
			_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			m.beginLyricDrag(pt, m.edgeAtCursor(), m.overlay.winX, m.overlay.winY, m.overlay.winW)
			if m.resizingEdge != 0 && m.cursorSizeWE != 0 {
				_, _, _ = procSetCursor.Call(m.cursorSizeWE)
			} else if m.cursorSizeAll != 0 {
				_, _, _ = procSetCursor.Call(m.cursorSizeAll)
			}
			_, _, _ = procSetCapture.Call(hwnd)
		}
		return 0
	case wmMouseMove:
		if m.dragging {
			var pt point
			_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			dpi := m.overlay.dpiScale
			if dpi <= 0 {
				dpi = 1.0
			}
			if !m.shouldMoveLyricDrag(pt, dpi) {
				return 0
			}
			if m.resizingEdge != 0 {
				minPx := int(400 * dpi)
				maxPx := int(2400 * dpi)
				delta := int(pt.X - m.dragCurX)
				newW := m.dragWinW
				newX := m.dragWinX
				if m.resizingEdge > 0 {
					newW = m.dragWinW + delta
				} else {
					newW = m.dragWinW - delta
					newX = m.dragWinX + delta
				}
				if newW < minPx {
					if m.resizingEdge < 0 {
						newX -= (minPx - newW)
					}
					newW = minPx
				}
				if newW > maxPx {
					if m.resizingEdge < 0 {
						newX += (newW - maxPx)
					}
					newW = maxPx
				}
				logicalW := int(float32(newW)/dpi + 0.5)
				if logicalW < 400 {
					logicalW = 400
				}
				if logicalW > 2400 {
					logicalW = 2400
				}
				if newX == -1 {
					newX = -2
				}
				m.mu.Lock()
				m.cfg.Lyric.X = newX
				m.cfg.Lyric.Y = m.dragWinY
				m.cfg.Lyric.Width = logicalW
				cfg := m.cfg
				st := m.state
				m.mu.Unlock()
				m.overlay.applyConfig(cfg)
				m.overlay.render(st)
				return 0
			}
			newX := m.dragWinX + int(pt.X-m.dragCurX)
			newY := m.dragWinY + int(pt.Y-m.dragCurY)
			_, monTop, _, monBottom := MonitorRectAtPoint(pt.X, pt.Y)
			if newY < monTop-20 {
				newY = monTop - 20
			}
			if newY > monBottom-24 {
				newY = monBottom - 24
			}
			m.overlay.moveTo(newX, newY)
		}
		return 0
	case wmLButtonUp:
		if m.dragging {
			triggerLock, shouldSave := m.endLyricDrag()
			_, _, _ = procReleaseCapture.Call()
			if m.cursorArrow != 0 {
				_, _, _ = procSetCursor.Call(m.cursorArrow)
			}
			if triggerLock {
				if m.cb.OnToggleLock != nil {
					go m.cb.OnToggleLock()
				}
			} else if shouldSave {
				m.finishDrag()
			}
		}
		return 0
	case wmCancelMode, wmCaptureChanged:
		if m.dragging && (uMsg == wmCancelMode || lParam != hwnd) {
			_, shouldSave := m.endLyricDrag()
			if shouldSave {
				m.finishDrag()
			}
		}
		return 0
	case wmMouseWheel:
		m.mu.RLock()
		locked := m.cfg.Lyric.Locked
		m.mu.RUnlock()
		if !locked {
			delta := int16(wParam >> 16)
			step := float32(1.5)
			if delta < 0 {
				step = -1.5
			}
			newSize := m.overlay.fontSize + step
			if newSize < 12 {
				newSize = 12
			}
			if newSize > 72 {
				newSize = 72
			}
			m.mu.Lock()
			if m.dragging {
				m.dragMoved = true
				x := m.overlay.winX
				if x == -1 {
					x = -2
				}
				m.cfg.Lyric.X = x
				m.cfg.Lyric.Y = m.overlay.winY
			}
			m.cfg.Lyric.FontSize = newSize
			cfg := m.cfg
			st := m.state
			m.mu.Unlock()
			m.overlay.applyConfig(cfg)
			m.overlay.render(st)
			if m.cb.OnPositionSaved != nil {
				go m.cb.OnPositionSaved(cfg.Lyric.X, cfg.Lyric.Y, cfg.Lyric.Width, newSize)
			}
		}
		return 0
	case wmQueryEndSession:
		return 1
	case wmEndSession:
		if wParam != 0 && m.cb.OnQuit != nil {
			go m.cb.OnQuit()
		}
		return 0
	case wmClose:
		if m.cb.OnQuit != nil {
			go m.cb.OnQuit()
		}
		return 0
	case wmDestroy:
		m.mu.Lock()
		m.hwnd = 0
		m.mu.Unlock()
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	default:
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
		return r
	}
}

func (m *Manager) setClickThrough(hwnd uintptr, locked bool) {
	style, _, _ := procGetWindowLongPtrW.Call(hwnd, ^uintptr(19)) // GWL_EXSTYLE = -20
	if locked {
		style |= wsExTransparent | wsExNoActivate
	} else {
		style &^= wsExTransparent
		style |= wsExNoActivate
	}
	_, _, _ = procSetWindowLongPtrW.Call(hwnd, ^uintptr(19), style)
	_, _, _ = procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpFrameChanged)
}
