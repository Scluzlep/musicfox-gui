//go:build windows

package win32

import (
	"time"
	"unsafe"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

var (
	procRegisterHotKey       = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey     = user32.NewProc("UnregisterHotKey")
	procRegisterRawInputDevs = user32.NewProc("RegisterRawInputDevices")
	procGetRawInputData      = user32.NewProc("GetRawInputData")
)

const (
	modNoRepeat         = 0x4000
	hotkeyIDTogglePlay  = 1
	hotkeyIDNextTrack   = 2
	hotkeyIDPrevTrack   = 3
	hotkeyIDLikeTrack   = 4
	hotkeyIDToggleLock  = 5
	hotkeyIDToggleLyric = 6

	ridInput              = 0x10000003
	rimTypeMouse          = 0
	riMouseLeftButtonDown = 0x0001
	ridevRemove           = 0x00000001
	ridevInputSink        = 0x00000100
)

type rawInputDevice struct {
	UsagePage  uint16
	Usage      uint16
	Flags      uint32
	HwndTarget uintptr
}

type rawInputHeader struct {
	Type   uint32
	Size   uint32
	Device uintptr
	WParam uintptr
}

type rawMouse struct {
	Flags            uint16
	_                uint16
	ButtonFlags      uint16
	ButtonData       uint16
	RawButtons       uint32
	LastX            int32
	LastY            int32
	ExtraInformation uint32
}

type rawInputMouse struct {
	Header rawInputHeader
	Mouse  rawMouse
}

type hotkeyManager struct {
	hwnd          uintptr
	cb            ActionCallbacks
	rawRegistered bool

	clickTimes []time.Time
	lastX      int32
	lastY      int32
	lastZone   int
}

func newHotkeyManager(hwnd uintptr, cfg config.Config, cb ActionCallbacks) *hotkeyManager {
	hm := &hotkeyManager{
		hwnd: hwnd,
		cb:   cb,
	}
	hm.updateRawInput(cfg)
	return hm
}

func (h *hotkeyManager) registerAll(cfg config.Config) {
	bindings := []struct {
		id int
		b  config.HotkeyBinding
	}{
		{hotkeyIDTogglePlay, cfg.Hotkeys.TogglePlay},
		{hotkeyIDNextTrack, cfg.Hotkeys.NextTrack},
		{hotkeyIDPrevTrack, cfg.Hotkeys.PrevTrack},
		{hotkeyIDLikeTrack, cfg.Hotkeys.LikeTrack},
		{hotkeyIDToggleLock, cfg.Hotkeys.ToggleLyricLock},
		{hotkeyIDToggleLyric, cfg.Hotkeys.ToggleLyric},
	}
	for _, item := range bindings {
		_, _, _ = procUnregisterHotKey.Call(h.hwnd, uintptr(item.id))
		if item.b.VK == 0 {
			continue
		}
		_, _, _ = procRegisterHotKey.Call(
			h.hwnd,
			uintptr(item.id),
			uintptr(item.b.Modifiers|modNoRepeat),
			uintptr(item.b.VK),
		)
	}
}

func (h *hotkeyManager) unregisterAll() {
	for id := hotkeyIDTogglePlay; id <= hotkeyIDToggleLyric; id++ {
		_, _, _ = procUnregisterHotKey.Call(h.hwnd, uintptr(id))
	}
}

func (h *hotkeyManager) handleHotKey(id int) {
	switch id {
	case hotkeyIDTogglePlay:
		if h.cb.OnToggle != nil {
			go h.cb.OnToggle()
		}
	case hotkeyIDNextTrack:
		if h.cb.OnNext != nil {
			go h.cb.OnNext()
		}
	case hotkeyIDPrevTrack:
		if h.cb.OnPrev != nil {
			go h.cb.OnPrev()
		}
	case hotkeyIDLikeTrack:
		if h.cb.OnLike != nil {
			go h.cb.OnLike()
		}
	case hotkeyIDToggleLock:
		if h.cb.OnToggleLock != nil {
			go h.cb.OnToggleLock()
		}
	case hotkeyIDToggleLyric:
		if h.cb.OnToggleEnabled != nil {
			go h.cb.OnToggleEnabled()
		}
	}
}

func (h *hotkeyManager) updateRawInput(cfg config.Config) {
	want := cfg.Lyric.Enabled && cfg.Lyric.TripleClickControl && cfg.Lyric.Locked
	if want == h.rawRegistered {
		return
	}
	if want {
		dev := rawInputDevice{
			UsagePage:  0x01,
			Usage:      0x02,
			Flags:      ridevInputSink,
			HwndTarget: h.hwnd,
		}
		r, _, _ := procRegisterRawInputDevs.Call(
			uintptr(unsafe.Pointer(&dev)),
			1,
			uintptr(unsafe.Sizeof(dev)),
		)
		if r != 0 {
			h.rawRegistered = true
		}
	} else {
		dev := rawInputDevice{
			UsagePage:  0x01,
			Usage:      0x02,
			Flags:      ridevRemove,
			HwndTarget: 0,
		}
		_, _, _ = procRegisterRawInputDevs.Call(
			uintptr(unsafe.Pointer(&dev)),
			1,
			uintptr(unsafe.Sizeof(dev)),
		)
		h.rawRegistered = false
		h.clickTimes = nil
	}
}

// handleRawInput inspects mouse button-down events without hooking WH_MOUSE_LL.
func (h *hotkeyManager) handleRawInput(lParam uintptr, winX, winY, winW, winH int) {
	if !h.rawRegistered || winW <= 0 || winH <= 0 {
		return
	}
	var raw rawInputMouse
	sz := uint32(unsafe.Sizeof(raw))
	r, _, _ := procGetRawInputData.Call(
		lParam,
		ridInput,
		uintptr(unsafe.Pointer(&raw)),
		uintptr(unsafe.Pointer(&sz)),
		uintptr(unsafe.Sizeof(raw.Header)),
	)
	if int32(r) <= 0 || raw.Header.Type != rimTypeMouse {
		return
	}
	if raw.Mouse.ButtonFlags&riMouseLeftButtonDown == 0 {
		return
	}

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))

	top := winY
	bottom := winY + winH
	if int(pt.X) < winX || int(pt.X) > winX+winW || int(pt.Y) < top || int(pt.Y) > bottom {
		h.clickTimes = nil
		return
	}

	relX := int(pt.X) - winX
	zone := 1 // middle -> toggle
	if relX < winW/3 {
		zone = 0 // left -> prev
	} else if relX > (winW*2)/3 {
		zone = 2 // right -> next
	}

	now := time.Now()
	dx := pt.X - h.lastX
	dy := pt.Y - h.lastY
	if dx*dx+dy*dy > 24*24 || zone != h.lastZone {
		h.clickTimes = nil
	}
	h.lastX = pt.X
	h.lastY = pt.Y
	h.lastZone = zone

	recent := h.clickTimes[:0]
	for _, ts := range h.clickTimes {
		if now.Sub(ts) <= 450*time.Millisecond {
			recent = append(recent, ts)
		}
	}
	recent = append(recent, now)
	h.clickTimes = recent

	if len(h.clickTimes) >= 3 {
		h.clickTimes = nil
		switch zone {
		case 0:
			if h.cb.OnPrev != nil {
				go h.cb.OnPrev()
			}
		case 1:
			if h.cb.OnToggle != nil {
				go h.cb.OnToggle()
			}
		case 2:
			if h.cb.OnNext != nil {
				go h.cb.OnNext()
			}
		}
	}
}

func (h *hotkeyManager) cleanup() {
	for id := hotkeyIDTogglePlay; id <= hotkeyIDToggleLyric; id++ {
		_, _, _ = procUnregisterHotKey.Call(h.hwnd, uintptr(id))
	}
	if h.rawRegistered {
		dev := rawInputDevice{
			UsagePage:  0x01,
			Usage:      0x02,
			Flags:      ridevRemove,
			HwndTarget: 0,
		}
		_, _, _ = procRegisterRawInputDevs.Call(
			uintptr(unsafe.Pointer(&dev)),
			1,
			uintptr(unsafe.Sizeof(dev)),
		)
		h.rawRegistered = false
	}
}
