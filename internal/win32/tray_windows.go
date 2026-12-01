//go:build windows

package win32

import (
	"runtime"
	"syscall"
	"unsafe"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

var (
	shell32 = syscall.NewLazyDLL("shell32.dll")

	procShellNotifyIconW    = shell32.NewProc("Shell_NotifyIconW")
	procCreateIconIndirect  = user32.NewProc("CreateIconIndirect")
	procLoadImageW          = user32.NewProc("LoadImageW")
	procDestroyIcon         = user32.NewProc("DestroyIcon")
	procCreateBitmap        = gdi32.NewProc("CreateBitmap")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
)

const (
	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type notifyIconDataW struct {
	Size         uint32
	HWnd         uintptr
	UID          uint32
	UFlags       uint32
	UCallbackMsg uint32
	HIcon        uintptr
	SzTip        [128]uint16
	DwState      uint32
	DwStateMask  uint32
	SzInfo       [256]uint16
	UVersion     uint32
	SzInfoTitle  [64]uint16
	DwInfoFlags  uint32
	GuidItem     guid
	HBalloonIcon uintptr
}

type iconInfo struct {
	Icon     int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

type trayManager struct {
	hwnd    uintptr
	cfg     config.Config
	shell   ShellState
	cb      ActionCallbacks
	hIcon   uintptr
	added   bool
	popup   *trayPopup
	lastTip string
}

func loadAppTrayIcon() uintptr {
	hInst, _, _ := procGetModuleHandleW.Call(0)
	if hInst != 0 && procLoadImageW.Find() == nil {
		// IMAGE_ICON = 1, resource ID #1, 32x32, LR_DEFAULTCOLOR = 0
		hIcon, _, _ := procLoadImageW.Call(hInst, 1, 1, 32, 32, 0)
		if hIcon != 0 {
			return hIcon
		}
	}
	return createTrayIcon()
}

func newTrayManager(hwnd uintptr, cfg config.Config, cb ActionCallbacks) *trayManager {
	return &trayManager{
		hwnd:  hwnd,
		cfg:   cfg,
		cb:    cb,
		hIcon: loadAppTrayIcon(),
		popup: newTrayPopup(hwnd, cfg, cb),
		shell: ShellState{
			Volume:   cfg.Volume,
			PlayMode: config.NormalizePlayMode(cfg.PlayMode),
		},
	}
}

func (t *trayManager) install() {
	nid := t.baseNID()
	nid.UFlags = nifMessage | nifIcon | nifTip
	nid.UCallbackMsg = wmTrayCallback
	nid.HIcon = t.hIcon
	tipStr := formatTrayTitle(t.shell)
	tip, _ := syscall.UTF16FromString(tipStr)
	if len(tip) > len(nid.SzTip) {
		tip = tip[:len(nid.SzTip)-1]
		tip = append(tip, 0)
	}
	copy(nid.SzTip[:], tip)

	r, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	if r != 0 {
		t.added = true
		t.lastTip = tipStr
	}
}

func (t *trayManager) updateConfig(cfg config.Config) {
	t.cfg = cfg
	if t.popup != nil {
		t.popup.updateConfig(cfg)
	}
}

func (t *trayManager) updateShellState(st ShellState) {
	t.shell = st
	if t.popup != nil {
		t.popup.updateShellState(st)
	}
	tipStr := formatTrayTitle(st)
	if t.added && tipStr != t.lastTip {
		nid := t.baseNID()
		nid.UFlags = nifTip
		tip, _ := syscall.UTF16FromString(tipStr)
		if len(tip) > len(nid.SzTip) {
			tip = tip[:len(nid.SzTip)-1]
			tip = append(tip, 0)
		}
		copy(nid.SzTip[:], tip)
		_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
		t.lastTip = tipStr
	}
}

func (t *trayManager) remove() {
	if t.popup != nil {
		t.popup.cleanup()
	}
	if t.added {
		nid := t.baseNID()
		_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
		t.added = false
	}
	if t.hIcon != 0 {
		_, _, _ = procDestroyIcon.Call(t.hIcon)
		t.hIcon = 0
	}
}

func (t *trayManager) baseNID() notifyIconDataW {
	return notifyIconDataW{
		Size: uint32(unsafe.Sizeof(notifyIconDataW{})),
		HWnd: t.hwnd,
		UID:  1,
	}
}

func (t *trayManager) handleTrayEvent(lParam uintptr) {
	msg := uint32(lParam & 0xffff)
	switch msg {
	case wmLButtonDblClk, wmLButtonUp:
		if msg == wmLButtonUp {
			if t.popup != nil && t.popup.visible {
				t.popup.dismiss()
			}
			if t.cb.OnOpenUI != nil {
				go t.cb.OnOpenUI()
			}
		}
	case wmRButtonUp:
		t.showMenu()
	}
}

func (t *trayManager) showMenu() {
	if t.popup == nil {
		return
	}
	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	t.popup.show(pt.X, pt.Y, t.cfg, t.shell)
}

func createTrayIcon() uintptr {
	const sz = 32
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return 0
	}
	defer procReleaseDC.Call(0, screenDC)

	dc, bmp, oldBmp, bits := createTopDownDIB(screenDC, sz, sz)
	if bmp == 0 || len(bits) < sz*sz*4 {
		return 0
	}
	defer procDeleteObject.Call(bmp)

	// Draw rounded cyan-coral music badge icon in 32x32 ARGB
	for y := 0; y < sz; y++ {
		for x := 0; x < sz; x++ {
			dx := float64(x) - 15.5
			dy := float64(y) - 15.5
			r := dx*dx + dy*dy
			off := (y*sz + x) * 4
			if r > 15.0*15.0 {
				continue
			}
			// Background circle gradient (#F43F5E -> #0EA5E9)
			t := float64(x+y) / float64(2*sz)
			cR := uint8(244*(1-t) + 14*t)
			cG := uint8(63*(1-t) + 165*t)
			cB := uint8(94*(1-t) + 233*t)

			// Simple crisp white eighth-note glyph inside circle
			inStem := x >= 17 && x <= 19 && y >= 7 && y <= 21
			inFlag := x >= 19 && x <= 24 && y >= 7 && y <= 12 && (x-19)+(y-7) <= 7
			noteDx := float64(x) - 14.0
			noteDy := float64(y) - 21.0
			inHead := noteDx*noteDx*0.75+noteDy*noteDy <= 16.0
			if inStem || inFlag || inHead {
				cR, cG, cB = 255, 255, 255
			}
			bits[off+0] = cB
			bits[off+1] = cG
			bits[off+2] = cR
			bits[off+3] = 255
		}
	}

	// Deselect bmp from dc and delete dc before passing HbmColor to CreateIconIndirect.
	if oldBmp != 0 {
		_, _, _ = procSelectObject.Call(dc, oldBmp)
	}
	_, _, _ = procDeleteDC.Call(dc)

	maskZero := make([]byte, sz*4)
	maskBmp, _, _ := procCreateBitmap.Call(sz, sz, 1, 1, uintptr(unsafe.Pointer(&maskZero[0])))
	runtime.KeepAlive(maskZero)
	if maskBmp == 0 {
		return 0
	}
	defer procDeleteObject.Call(maskBmp)
	ii := iconInfo{
		Icon:     1,
		HbmMask:  maskBmp,
		HbmColor: bmp,
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hIcon
}
