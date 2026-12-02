//go:build linux && !android

package linux

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/godbus/dbus/v5"
)

const (
	portalDest  = "org.freedesktop.portal.Desktop"
	portalPath  = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	portalIface = "org.freedesktop.portal.GlobalShortcuts"
	reqIface    = "org.freedesktop.portal.Request"
)

type portalShortcut struct {
	ID    string
	Props map[string]dbus.Variant
}

type PortalHotkeyManager struct {
	mu        sync.Mutex
	hotkeys   config.HotkeysConfig
	suspended bool
	closed    bool
	cb        ActionCallbacks

	conn        *dbus.Conn
	sessionPath dbus.ObjectPath
	stopCh      chan struct{}
	rebindCh    chan struct{}
	done        chan struct{}
}

// StartPortalHotkeys asynchronously registers global shortcuts via org.freedesktop.portal.GlobalShortcuts.
// It never blocks StartManager if a desktop portal is absent or requires user confirmation.
func StartPortalHotkeys(cfg config.Config, cb ActionCallbacks) (*PortalHotkeyManager, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	p := &PortalHotkeyManager{
		hotkeys:  cfg.Hotkeys,
		cb:       cb,
		conn:     conn,
		stopCh:   make(chan struct{}),
		rebindCh: make(chan struct{}, 1),
		done:     make(chan struct{}),
	}
	go p.run()
	return p, nil
}

func (p *PortalHotkeyManager) ApplyConfig(cfg config.Config) {
	if p == nil {
		return
	}
	p.mu.Lock()
	changed := p.hotkeys != cfg.Hotkeys
	p.hotkeys = cfg.Hotkeys
	canRebind := changed && !p.closed && p.sessionPath != ""
	p.mu.Unlock()
	if canRebind {
		select {
		case p.rebindCh <- struct{}{}:
		default:
		}
	}
}

func (p *PortalHotkeyManager) SetSuspended(suspended bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.suspended = suspended
	p.mu.Unlock()
}

func (p *PortalHotkeyManager) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	conn := p.conn
	sess := p.sessionPath
	close(p.stopCh)
	p.mu.Unlock()

	if conn != nil {
		if sess != "" {
			_ = conn.Object(portalDest, sess).Call("org.freedesktop.portal.Session.Close", 0).Err
		}
		_ = conn.Close()
	}
	<-p.done
}

func (p *PortalHotkeyManager) run() {
	defer close(p.done)

	sigCh := make(chan *dbus.Signal, 16)
	p.conn.Signal(sigCh)
	defer p.conn.RemoveSignal(sigCh)

	_ = p.conn.AddMatchSignal(dbus.WithMatchInterface(reqIface), dbus.WithMatchMember("Response"))
	_ = p.conn.AddMatchSignal(
		dbus.WithMatchObjectPath(portalPath),
		dbus.WithMatchInterface(portalIface),
		dbus.WithMatchMember("Activated"),
	)

	pid := os.Getpid()
	reqTok := fmt.Sprintf("musicfox_req_%d_%d", pid, time.Now().UnixNano())
	sessTok := fmt.Sprintf("musicfox_sess_%d_%d", pid, time.Now().UnixNano())

	obj := p.conn.Object(portalDest, portalPath)
	var createReq dbus.ObjectPath
	err := obj.Call(portalIface+".CreateSession", 0, map[string]dbus.Variant{
		"handle_token":         dbus.MakeVariant(reqTok),
		"session_handle_token": dbus.MakeVariant(sessTok),
	}).Store(&createReq)
	if err != nil {
		return
	}

	sessPath, ok := p.waitPortalResponse(sigCh, createReq)
	if !ok || sessPath == "" {
		return
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.sessionPath = sessPath
	hk := p.hotkeys
	p.mu.Unlock()

	rebindNow := func(hkCfg config.HotkeysConfig) {
		bindTok := fmt.Sprintf("musicfox_bind_%d_%d", pid, time.Now().UnixNano())
		shortcuts := buildPortalShortcuts(hkCfg)
		if len(shortcuts) == 0 {
			return
		}
		var bindReq dbus.ObjectPath
		_ = obj.Call(portalIface+".BindShortcuts", 0, sessPath, shortcuts, "", map[string]dbus.Variant{
			"handle_token": dbus.MakeVariant(bindTok),
		}).Store(&bindReq)
		if bindReq != "" {
			_, _ = p.waitPortalResponse(sigCh, bindReq)
		}
	}
	rebindNow(hk)

	for {
		select {
		case <-p.stopCh:
			return
		case <-p.rebindCh:
			p.mu.Lock()
			nextHK := p.hotkeys
			closed := p.closed
			p.mu.Unlock()
			if !closed {
				rebindNow(nextHK)
			}
		case sig, open := <-sigCh:
			if !open || sig == nil {
				return
			}
			if sig.Name != portalIface+".Activated" || len(sig.Body) < 2 {
				continue
			}
			shPath, _ := sig.Body[0].(dbus.ObjectPath)
			shortcutID, _ := sig.Body[1].(string)
			p.mu.Lock()
			sess := p.sessionPath
			susp := p.suspended
			p.mu.Unlock()
			if susp || (sess != "" && shPath != "" && shPath != sess) {
				continue
			}
			p.dispatchAction(shortcutID)
		}
	}
}

func (p *PortalHotkeyManager) waitPortalResponse(sigCh <-chan *dbus.Signal, reqPath dbus.ObjectPath) (dbus.ObjectPath, bool) {
	timer := time.NewTimer(60 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-p.stopCh:
			return "", false
		case <-timer.C:
			return "", false
		case sig, open := <-sigCh:
			if !open || sig == nil {
				return "", false
			}
			if sig.Name != reqIface+".Response" || sig.Path != reqPath || len(sig.Body) < 2 {
				continue
			}
			code, ok := sig.Body[0].(uint32)
			if !ok || code != 0 {
				return "", false
			}
			results, _ := sig.Body[1].(map[string]dbus.Variant)
			if sh, exists := results["session_handle"]; exists {
				if s, ok := sh.Value().(string); ok {
					return dbus.ObjectPath(s), true
				}
			}
			return "", true
		}
	}
}

func (p *PortalHotkeyManager) dispatchAction(action string) {
	switch action {
	case "toggle_play":
		if p.cb.OnToggle != nil {
			go p.cb.OnToggle()
		}
	case "next_track":
		if p.cb.OnNext != nil {
			go p.cb.OnNext()
		}
	case "prev_track":
		if p.cb.OnPrev != nil {
			go p.cb.OnPrev()
		}
	case "like_track":
		if p.cb.OnLike != nil {
			go p.cb.OnLike()
		}
	case "toggle_lyric_lock":
		if p.cb.OnToggleLock != nil {
			go p.cb.OnToggleLock()
		}
	case "toggle_lyric":
		if p.cb.OnToggleEnabled != nil {
			go p.cb.OnToggleEnabled()
		}
	}
}

func buildPortalShortcuts(hk config.HotkeysConfig) []portalShortcut {
	defs := []struct {
		id   string
		desc string
		bind config.HotkeyBinding
	}{
		{"toggle_play", "播放 / 暂停", hk.TogglePlay},
		{"next_track", "下一首", hk.NextTrack},
		{"prev_track", "上一首", hk.PrevTrack},
		{"like_track", "喜欢 / 取消喜欢", hk.LikeTrack},
		{"toggle_lyric_lock", "锁定 / 解锁桌面歌词", hk.ToggleLyricLock},
		{"toggle_lyric", "显示 / 隐藏桌面歌词", hk.ToggleLyric},
	}
	out := make([]portalShortcut, 0, len(defs))
	for _, d := range defs {
		props := map[string]dbus.Variant{
			"description": dbus.MakeVariant(d.desc),
		}
		if trig := hotkeyToXDGTrigger(d.bind); trig != "" {
			props["preferred_trigger"] = dbus.MakeVariant(trig)
		}
		out = append(out, portalShortcut{ID: d.id, Props: props})
	}
	return out
}

func hotkeyToXDGTrigger(b config.HotkeyBinding) string {
	keyName := vkToXDGKeyName(b.VK)
	if keyName == "" {
		return ""
	}
	var parts []string
	if b.Modifiers&config.ModControl != 0 {
		parts = append(parts, "CTRL")
	}
	if b.Modifiers&config.ModAlt != 0 {
		parts = append(parts, "ALT")
	}
	if b.Modifiers&config.ModShift != 0 {
		parts = append(parts, "SHIFT")
	}
	if b.Modifiers&config.ModWin != 0 {
		parts = append(parts, "LOGO")
	}
	parts = append(parts, keyName)
	return strings.Join(parts, "+")
}

func vkToXDGKeyName(vk uint32) string {
	switch {
	case vk >= 'A' && vk <= 'Z':
		return string(rune('a' + (vk - 'A')))
	case vk >= '0' && vk <= '9':
		return string(rune(vk))
	case vk >= 0x70 && vk <= 0x7B:
		return fmt.Sprintf("F%d", vk-0x70+1)
	}
	switch vk {
	case 0x20:
		return "space"
	case 0x21:
		return "Page_Up"
	case 0x22:
		return "Page_Down"
	case 0x23:
		return "End"
	case 0x24:
		return "Home"
	case 0x25:
		return "Left"
	case 0x26:
		return "Up"
	case 0x27:
		return "Right"
	case 0x28:
		return "Down"
	case 0x2E:
		return "Delete"
	case 0x0D:
		return "Return"
	case 0xBA:
		return "semicolon"
	case 0xBB:
		return "equal"
	case 0xBC:
		return "comma"
	case 0xBD:
		return "minus"
	case 0xBE:
		return "period"
	case 0xBF:
		return "slash"
	case 0xC0:
		return "grave"
	case 0xDB:
		return "bracketleft"
	case 0xDD:
		return "bracketright"
	case 0xDE:
		return "apostrophe"
	}
	return ""
}
