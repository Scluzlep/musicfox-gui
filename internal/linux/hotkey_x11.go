//go:build linux && !android

package linux

/*
#cgo linux pkg-config: x11
#include <errno.h>
#include <poll.h>
#include <X11/Xlib.h>
#include <X11/keysym.h>

static int mf_x11_poll_hk(int fd0, int fd1) {
	struct pollfd fds[2];
	fds[0].fd = fd0;
	fds[0].events = POLLIN;
	fds[0].revents = 0;
	fds[1].fd = fd1;
	fds[1].events = POLLIN;
	fds[1].revents = 0;
	int rc = poll(fds, 2, 250);
	if (rc < 0) return (errno == EINTR) ? 0 : -1;
	if (fds[0].revents & (POLLERR | POLLHUP | POLLNVAL)) return -1;
	if (fds[1].revents & (POLLERR | POLLNVAL)) return -1;
	if (rc == 0) return 0;
	int mask = 0;
	if (fds[0].revents & POLLIN) mask |= 1;
	if (fds[1].revents & POLLIN) mask |= 2;
	return mask;
}

static int mf_x11_hk_type(const XEvent *ev) {
	return ev->type;
}
*/
import "C"

import (
	"os"
	"runtime"
	"sync"
	"unsafe"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

type X11HotkeyManager struct {
	mu        sync.Mutex
	hotkeys   config.HotkeysConfig
	suspended bool
	dirty     bool
	closed    bool
	cb        ActionCallbacks

	wakeR *os.File
	wakeW *os.File
	done  chan struct{}
}

func StartX11Hotkeys(cfg config.Config, cb ActionCallbacks) (*X11HotkeyManager, error) {
	ensureX11Init()
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	h := &X11HotkeyManager{
		hotkeys: cfg.Hotkeys,
		dirty:   true,
		cb:      cb,
		wakeR:   r,
		wakeW:   w,
		done:    make(chan struct{}),
	}
	ready := make(chan error, 1)
	go h.runLoop(ready)
	if err := <-ready; err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil, err
	}
	return h, nil
}

func (h *X11HotkeyManager) ApplyConfig(cfg config.Config) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.hotkeys = cfg.Hotkeys
	h.dirty = true
	h.mu.Unlock()
	_, _ = h.wakeW.Write([]byte{1})
}

func (h *X11HotkeyManager) SetSuspended(suspended bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.suspended != suspended {
		h.suspended = suspended
		h.dirty = true
	}
	h.mu.Unlock()
	_, _ = h.wakeW.Write([]byte{1})
}

func (h *X11HotkeyManager) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	h.mu.Unlock()
	_, _ = h.wakeW.Write([]byte{1})
	<-h.done
}

type activeGrab struct {
	keycode C.KeyCode
	mods    C.uint
	action  string
}

func (h *X11HotkeyManager) runLoop(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(h.done)

	dpy := C.XOpenDisplay(nil)
	if dpy == nil {
		ready <- os.ErrInvalid
		return
	}
	root := C.XDefaultRootWindow(dpy)
	ready <- nil

	var grabs []activeGrab
	defer func() {
		C.XUngrabKey(dpy, C.AnyKey, C.AnyModifier, root)
		C.XCloseDisplay(dpy)
		_ = h.wakeR.Close()
		_ = h.wakeW.Close()
	}()

	xFd := C.int(C.XConnectionNumber(dpy))
	wakeFd := C.int(h.wakeR.Fd())
	drain := make([]byte, 32)

	rebind := func(hk config.HotkeysConfig, suspended bool) {
		C.XUngrabKey(dpy, C.AnyKey, C.AnyModifier, root)
		grabs = nil
		if suspended {
			C.XFlush(dpy)
			return
		}
		slots := []struct {
			action string
			bind   config.HotkeyBinding
		}{
			{"toggle_play", hk.TogglePlay},
			{"next_track", hk.NextTrack},
			{"prev_track", hk.PrevTrack},
			{"like_track", hk.LikeTrack},
			{"toggle_lyric_lock", hk.ToggleLyricLock},
			{"toggle_lyric", hk.ToggleLyric},
		}
		lockVariants := []C.uint{0, C.LockMask, C.Mod2Mask, C.LockMask | C.Mod2Mask}
		for _, s := range slots {
			ks := vkToX11KeySym(s.bind.VK)
			if ks == 0 {
				continue
			}
			kc := C.XKeysymToKeycode(dpy, ks)
			if kc == 0 {
				continue
			}
			baseMods := configModsToX11(s.bind.Modifiers)
			grabs = append(grabs, activeGrab{keycode: kc, mods: baseMods, action: s.action})
			for _, extra := range lockVariants {
				C.XGrabKey(dpy, C.int(kc), baseMods|extra, root, C.False, C.GrabModeAsync, C.GrabModeAsync)
			}
		}
		C.XFlush(dpy)
	}

	for {
		h.mu.Lock()
		closed := h.closed
		dirty := h.dirty
		hk := h.hotkeys
		susp := h.suspended
		h.dirty = false
		h.mu.Unlock()
		if closed {
			return
		}
		if dirty {
			rebind(hk, susp)
		}

		for C.XPending(dpy) > 0 {
			var ev C.XEvent
			C.XNextEvent(dpy, &ev)
			if int(C.mf_x11_hk_type(&ev)) == C.KeyPress {
				ke := (*C.XKeyEvent)(unsafe.Pointer(&ev))
				cleanState := C.uint(ke.state) &^ (C.LockMask | C.Mod2Mask)
				for _, g := range grabs {
					if C.KeyCode(ke.keycode) == g.keycode && cleanState == g.mods {
						h.dispatchAction(g.action)
						break
					}
				}
			}
		}

		mask := C.mf_x11_poll_hk(xFd, wakeFd)
		if mask < 0 {
			return
		}
		if mask&2 != 0 {
			_, _ = h.wakeR.Read(drain)
		}
	}
}

func (h *X11HotkeyManager) dispatchAction(action string) {
	switch action {
	case "toggle_play":
		if h.cb.OnToggle != nil {
			go h.cb.OnToggle()
		}
	case "next_track":
		if h.cb.OnNext != nil {
			go h.cb.OnNext()
		}
	case "prev_track":
		if h.cb.OnPrev != nil {
			go h.cb.OnPrev()
		}
	case "like_track":
		if h.cb.OnLike != nil {
			go h.cb.OnLike()
		}
	case "toggle_lyric_lock":
		if h.cb.OnToggleLock != nil {
			go h.cb.OnToggleLock()
		}
	case "toggle_lyric":
		if h.cb.OnToggleEnabled != nil {
			go h.cb.OnToggleEnabled()
		}
	}
}

func configModsToX11(m uint32) C.uint {
	var out C.uint
	if m&config.ModControl != 0 {
		out |= C.ControlMask
	}
	if m&config.ModAlt != 0 {
		out |= C.Mod1Mask
	}
	if m&config.ModShift != 0 {
		out |= C.ShiftMask
	}
	if m&config.ModWin != 0 {
		out |= C.Mod4Mask
	}
	return out
}

func vkToX11KeySym(vk uint32) C.KeySym {
	switch {
	case vk >= 'A' && vk <= 'Z':
		return C.KeySym('a' + (vk - 'A'))
	case vk >= '0' && vk <= '9':
		return C.KeySym(vk)
	case vk >= 0x70 && vk <= 0x7B:
		return C.KeySym(C.XK_F1 + (vk - 0x70))
	}
	switch vk {
	case 0x20:
		return C.XK_space
	case 0x21:
		return C.XK_Page_Up
	case 0x22:
		return C.XK_Page_Down
	case 0x23:
		return C.XK_End
	case 0x24:
		return C.XK_Home
	case 0x25:
		return C.XK_Left
	case 0x26:
		return C.XK_Up
	case 0x27:
		return C.XK_Right
	case 0x28:
		return C.XK_Down
	case 0x2E:
		return C.XK_Delete
	case 0x0D:
		return C.XK_Return
	case 0xBA:
		return C.XK_semicolon
	case 0xBB:
		return C.XK_equal
	case 0xBC:
		return C.XK_comma
	case 0xBD:
		return C.XK_minus
	case 0xBE:
		return C.XK_period
	case 0xBF:
		return C.XK_slash
	case 0xC0:
		return C.XK_grave
	case 0xDB:
		return C.XK_bracketleft
	case 0xDD:
		return C.XK_bracketright
	case 0xDE:
		return C.XK_apostrophe
	}
	return 0
}
