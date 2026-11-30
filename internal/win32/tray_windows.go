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
	procCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	procAppendMenuW         = user32.NewProc("AppendMenuW")
	procDestroyMenu         = user32.NewProc("DestroyMenu")
	procTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
)

const (
	nimAdd    = 0x00000000
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfChecked   = 0x00000008
	mfGrayed    = 0x00000001
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020

	cmdOpenUI        = 1001
	cmdTogglePlay    = 1002
	cmdPrevTrack     = 1003
	cmdNextTrack     = 1004
	cmdLikeTrack     = 1005
	cmdToggleLock    = 1006
	cmdResetTopEdge  = 1007
	cmdToggleDouble  = 1008
	cmdToggleTriple  = 1009
	cmdRunAsAdmin    = 1010
	cmdToggleEnabled = 1011
	cmdQuit          = 1099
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
	hwnd  uintptr
	cfg   config.Config
	cb    ActionCallbacks
	hIcon uintptr
	added bool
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
	}
}

func (t *trayManager) install() {
	nid := t.baseNID()
	nid.UFlags = nifMessage | nifIcon | nifTip
	nid.UCallbackMsg = wmTrayCallback
	nid.HIcon = t.hIcon
	tip, _ := syscall.UTF16FromString("MusicFox")
	copy(nid.SzTip[:], tip)

	r, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	if r != 0 {
		t.added = true
	}
}

func (t *trayManager) updateConfig(cfg config.Config) {
	t.cfg = cfg
}

func (t *trayManager) remove() {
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
		if msg == wmLButtonUp && t.cb.OnOpenUI != nil {
			go t.cb.OnOpenUI()
		}
	case wmRButtonUp:
		t.showMenu()
	}
}

func (t *trayManager) showMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	addItem := func(flags uintptr, id uintptr, label string) {
		var lp *uint16
		if label != "" {
			lp = utf16Ptr(label)
		}
		_, _, _ = procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(lp)))
	}

	addItem(mfString, cmdOpenUI, "打开 MusicFox")
	addItem(mfSeparator, 0, "")
	addItem(mfString, cmdTogglePlay, "播放 / 暂停")
	addItem(mfString, cmdPrevTrack, "上一首")
	addItem(mfString, cmdNextTrack, "下一首")
	addItem(mfString, cmdLikeTrack, "喜欢")
	addItem(mfSeparator, 0, "")

	enabledFlags := uintptr(mfString)
	if t.cfg.Lyric.Enabled {
		enabledFlags |= mfChecked
	}
	addItem(enabledFlags, cmdToggleEnabled, "显示桌面歌词")

	lockFlags := uintptr(mfString)
	if t.cfg.Lyric.Locked {
		lockFlags |= mfChecked
	}
	addItem(lockFlags, cmdToggleLock, "锁定歌词")

	doubleFlags := uintptr(mfString)
	if t.cfg.Lyric.DoubleLine {
		doubleFlags |= mfChecked
	}
	addItem(doubleFlags, cmdToggleDouble, "双行歌词")

	tripleFlags := uintptr(mfString)
	if t.cfg.Lyric.TripleClickControl {
		tripleFlags |= mfChecked
	}
	addItem(tripleFlags, cmdToggleTriple, "三击控制")
	addItem(mfString, cmdResetTopEdge, "贴顶归位")

	addItem(mfSeparator, 0, "")
	if IsElevated() {
		addItem(mfString|mfChecked|mfGrayed, cmdRunAsAdmin, "管理员权限 (已生效)")
	} else {
		addItem(mfString, cmdRunAsAdmin, "管理员权限")
	}
	addItem(mfSeparator, 0, "")
	addItem(mfString, cmdQuit, "退出")

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(t.hwnd)
	_, _, _ = procTrackPopupMenu.Call(menu, tpmRightButton|tpmBottomAlign, uintptr(pt.X), uintptr(pt.Y), 0, t.hwnd, 0)
	_, _, _ = procPostMessageW.Call(t.hwnd, 0, 0, 0)
}

func (t *trayManager) handleCommand(id uint16) {
	switch id {
	case cmdOpenUI:
		if t.cb.OnOpenUI != nil {
			go t.cb.OnOpenUI()
		}
	case cmdTogglePlay:
		if t.cb.OnToggle != nil {
			go t.cb.OnToggle()
		}
	case cmdPrevTrack:
		if t.cb.OnPrev != nil {
			go t.cb.OnPrev()
		}
	case cmdNextTrack:
		if t.cb.OnNext != nil {
			go t.cb.OnNext()
		}
	case cmdLikeTrack:
		if t.cb.OnLike != nil {
			go t.cb.OnLike()
		}
	case cmdToggleEnabled:
		if t.cb.OnToggleEnabled != nil {
			go t.cb.OnToggleEnabled()
		}
	case cmdToggleLock:
		if t.cb.OnToggleLock != nil {
			go t.cb.OnToggleLock()
		}
	case cmdResetTopEdge:
		if t.cb.OnResetTopEdge != nil {
			go t.cb.OnResetTopEdge()
		}
	case cmdToggleDouble:
		if t.cb.OnToggleDouble != nil {
			go t.cb.OnToggleDouble()
		}
	case cmdToggleTriple:
		if t.cb.OnToggleTriple != nil {
			go t.cb.OnToggleTriple()
		}
	case cmdRunAsAdmin:
		if !IsElevated() {
			go func() {
				if err := EnableSilentAdminAndRelaunch(t.cfg.AutoStart); err == nil && t.cb.OnQuit != nil {
					t.cb.OnQuit()
				}
			}()
		}
	case cmdQuit:
		if t.cb.OnQuit != nil {
			go t.cb.OnQuit()
		}
	}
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
