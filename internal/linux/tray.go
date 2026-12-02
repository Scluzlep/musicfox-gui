//go:build linux && !android

package linux

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/Scluzlep/musicfox-gui/assets"
	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const (
	sniPath      = dbus.ObjectPath("/StatusNotifierItem")
	sniIface     = "org.kde.StatusNotifierItem"
	menuPath     = dbus.ObjectPath("/MenuBar")
	menuIface    = "com.canonical.dbusmenu"
	watcherBus   = "org.kde.StatusNotifierWatcher"
	watcherPath  = dbus.ObjectPath("/StatusNotifierWatcher")
	watcherIface = "org.kde.StatusNotifierWatcher"
)

type sniPixmap struct {
	Width  int32
	Height int32
	Data   []byte
}

type sniTooltip struct {
	IconName string
	Pixmaps  []sniPixmap
	Title    string
	Body     string
}

type dbusMenuItem struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}

type TrayController struct {
	conn     *dbus.Conn
	service  string
	props    *prop.Properties
	mProps   *prop.Properties
	cb       ActionCallbacks
	pixmaps  []sniPixmap

	mu       sync.Mutex
	closed   bool
	revision uint32
	cfg      config.Config
	shell    ShellState
}

func buildTrayPixmaps() []sniPixmap {
	rgba, err := assets.DecodeIconRGBA(64)
	if err != nil || rgba == nil {
		return nil
	}
	w := rgba.Bounds().Dx()
	h := rgba.Bounds().Dy()
	// StatusNotifierItem IconPixmap uses ARGB32 network byte order (big-endian: A, R, G, B).
	argb := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			so := y*rgba.Stride + x*4
			do := (y*w + x) * 4
			a := rgba.Pix[so+3]
			r, g, b := rgba.Pix[so+0], rgba.Pix[so+1], rgba.Pix[so+2]
			if a > 0 && a < 255 {
				r = uint8(min(255, int(r)*255/int(a)))
				g = uint8(min(255, int(g)*255/int(a)))
				b = uint8(min(255, int(b)*255/int(a)))
			}
			argb[do+0] = a
			argb[do+1] = r
			argb[do+2] = g
			argb[do+3] = b
		}
	}
	return []sniPixmap{{Width: int32(w), Height: int32(h), Data: argb}}
}

func NewTray(cfg config.Config, cb ActionCallbacks) (*TrayController, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, nil
	}

	service := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	_, _ = conn.RequestName(service, dbus.NameFlagDoNotQueue)

	t := &TrayController{
		conn:     conn,
		service:  service,
		cb:       cb,
		pixmaps:  buildTrayPixmaps(),
		revision: 1,
		cfg:      cfg,
	}

	itemObj := &sniObject{t: t}
	menuObj := &dbusMenuObject{t: t}
	if err := conn.Export(itemObj, sniPath, sniIface); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Export(menuObj, menuPath, menuIface); err != nil {
		_ = conn.Close()
		return nil, err
	}

	itemPropsSpec := prop.Map{
		sniIface: {
			"Category":   {Value: "ApplicationStatus", Writable: false, Emit: prop.EmitFalse},
			"Id":         {Value: "MusicFox", Writable: false, Emit: prop.EmitFalse},
			"Title":      {Value: "MusicFox", Writable: false, Emit: prop.EmitTrue},
			"Status":     {Value: "Active", Writable: false, Emit: prop.EmitTrue},
			"IconName":   {Value: "musicfox", Writable: false, Emit: prop.EmitFalse},
			"IconPixmap": {Value: t.pixmaps, Writable: false, Emit: prop.EmitFalse},
			"ItemIsMenu": {Value: false, Writable: false, Emit: prop.EmitFalse},
			"Menu":       {Value: menuPath, Writable: false, Emit: prop.EmitFalse},
			"ToolTip": {
				Value: sniTooltip{
					IconName: "musicfox",
					Title:    "MusicFox",
					Body:     "MusicFox 云音乐",
				},
				Writable: false,
				Emit:     prop.EmitTrue,
			},
		},
	}
	props, err := prop.Export(conn, sniPath, itemPropsSpec)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	t.props = props

	menuPropsSpec := prop.Map{
		menuIface: {
			"Version":       {Value: uint32(3), Writable: false, Emit: prop.EmitFalse},
			"TextDirection": {Value: "ltr", Writable: false, Emit: prop.EmitFalse},
			"Status":        {Value: "normal", Writable: false, Emit: prop.EmitFalse},
			"IconThemePath": {Value: []string{}, Writable: false, Emit: prop.EmitFalse},
		},
	}
	mProps, err := prop.Export(conn, menuPath, menuPropsSpec)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	t.mProps = mProps

	sniNode := &introspect.Node{
		Name: string(sniPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name: sniIface,
				Methods: []introspect.Method{
					{Name: "Activate", Args: []introspect.Arg{{Name: "x", Type: "i", Direction: "in"}, {Name: "y", Type: "i", Direction: "in"}}},
					{Name: "SecondaryActivate", Args: []introspect.Arg{{Name: "x", Type: "i", Direction: "in"}, {Name: "y", Type: "i", Direction: "in"}}},
					{Name: "ContextMenu", Args: []introspect.Arg{{Name: "x", Type: "i", Direction: "in"}, {Name: "y", Type: "i", Direction: "in"}}},
					{Name: "Scroll", Args: []introspect.Arg{{Name: "delta", Type: "i", Direction: "in"}, {Name: "orientation", Type: "s", Direction: "in"}}},
				},
				Properties: props.Introspection(sniIface),
			},
		},
	}
	_ = conn.Export(introspect.NewIntrospectable(sniNode), sniPath, "org.freedesktop.DBus.Introspectable")

	menuNode := &introspect.Node{
		Name: string(menuPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name: menuIface,
				Methods: []introspect.Method{
					{
						Name: "GetLayout",
						Args: []introspect.Arg{
							{Name: "parentId", Type: "i", Direction: "in"},
							{Name: "recursionDepth", Type: "i", Direction: "in"},
							{Name: "propertyNames", Type: "as", Direction: "in"},
							{Name: "revision", Type: "u", Direction: "out"},
							{Name: "layout", Type: "(ia{sv}av)", Direction: "out"},
						},
					},
					{
						Name: "GetGroupProperties",
						Args: []introspect.Arg{
							{Name: "ids", Type: "ai", Direction: "in"},
							{Name: "propertyNames", Type: "as", Direction: "in"},
							{Name: "properties", Type: "a(ia{sv})", Direction: "out"},
						},
					},
					{
						Name: "GetProperty",
						Args: []introspect.Arg{
							{Name: "id", Type: "i", Direction: "in"},
							{Name: "name", Type: "s", Direction: "in"},
							{Name: "value", Type: "v", Direction: "out"},
						},
					},
					{
						Name: "Event",
						Args: []introspect.Arg{
							{Name: "id", Type: "i", Direction: "in"},
							{Name: "eventId", Type: "s", Direction: "in"},
							{Name: "data", Type: "v", Direction: "in"},
							{Name: "timestamp", Type: "u", Direction: "in"},
						},
					},
					{
						Name: "AboutToShow",
						Args: []introspect.Arg{
							{Name: "id", Type: "i", Direction: "in"},
							{Name: "needUpdate", Type: "b", Direction: "out"},
						},
					},
				},
				Signals: []introspect.Signal{
					{Name: "LayoutUpdated", Args: []introspect.Arg{{Name: "revision", Type: "u"}, {Name: "parent", Type: "i"}}},
				},
				Properties: mProps.Introspection(menuIface),
			},
		},
	}
	_ = conn.Export(introspect.NewIntrospectable(menuNode), menuPath, "org.freedesktop.DBus.Introspectable")

	t.registerWatcher()
	return t, nil
}

func (t *TrayController) registerWatcher() {
	if t.conn == nil {
		return
	}
	obj := t.conn.Object(watcherBus, watcherPath)
	_ = obj.Call(watcherIface+".RegisterStatusNotifierItem", 0, t.service).Err
}

func (t *TrayController) Close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	conn := t.conn
	t.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (t *TrayController) ApplyConfig(cfg config.Config) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.cfg = cfg
	t.revision++
	rev := t.revision
	conn := t.conn
	t.mu.Unlock()
	if conn != nil {
		_ = conn.Emit(menuPath, menuIface+".LayoutUpdated", rev, int32(0))
	}
}

func (t *TrayController) UpdateShell(st ShellState) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	changed := t.shell.TrackID != st.TrackID ||
		t.shell.TrackName != st.TrackName ||
		t.shell.Artist != st.Artist ||
		t.shell.Playing != st.Playing ||
		t.shell.Liked != st.Liked ||
		t.shell.PlayMode != st.PlayMode ||
		t.shell.MiniMode != st.MiniMode
	t.shell = st
	if changed {
		t.revision++
	}
	rev := t.revision
	conn := t.conn
	props := t.props
	t.mu.Unlock()

	if !changed {
		return
	}
	if props != nil {
		body := "MusicFox 云音乐"
		if st.TrackName != "" {
			body = st.TrackName
			if st.Artist != "" {
				body += " - " + st.Artist
			}
		}
		_ = props.Set(sniIface, "ToolTip", dbus.MakeVariant(sniTooltip{
			IconName: "musicfox",
			Title:    "MusicFox",
			Body:     body,
		}))
	}
	if conn != nil {
		_ = conn.Emit(sniPath, sniIface+".NewToolTip")
		_ = conn.Emit(menuPath, menuIface+".LayoutUpdated", rev, int32(0))
	}
}

const (
	menuRoot int32 = 0
	menuNowPlaying int32 = 1
	menuSep1 int32 = 2
	menuOpenUI int32 = 3
	menuTogglePlay int32 = 4
	menuPrev int32 = 5
	menuNext int32 = 6
	menuLike int32 = 7
	menuModeSub int32 = 8
	menuModeLoop int32 = 9
	menuModeList int32 = 10
	menuModeSingle int32 = 11
	menuModeShuffle int32 = 12
	menuSep2 int32 = 13
	menuMiniMode int32 = 14
	menuLyricEnabled int32 = 15
	menuLyricLocked int32 = 16
	menuSettings int32 = 17
	menuSep3 int32 = 18
	menuQuit int32 = 19
)

func (t *TrayController) buildMenuTreeLocked() dbusMenuItem {
	trackLabel := "MusicFox · 未播放"
	if t.shell.TrackName != "" {
		trackLabel = t.shell.TrackName
		if t.shell.Artist != "" {
			trackLabel += " - " + t.shell.Artist
		}
	}
	playLabel := "播放"
	if t.shell.Playing {
		playLabel = "暂停"
	}
	likeLabel := "收藏歌曲"
	if t.shell.Liked {
		likeLabel = "取消收藏"
	}
	boolToggle := func(v bool) int32 {
		if v {
			return 1
		}
		return 0
	}
	mode := config.NormalizePlayMode(t.shell.PlayMode)

	makeItem := func(id int32, label string, extra map[string]dbus.Variant, children ...dbusMenuItem) dbusMenuItem {
		props := map[string]dbus.Variant{
			"label":   dbus.MakeVariant(label),
			"enabled": dbus.MakeVariant(true),
			"visible": dbus.MakeVariant(true),
		}
		for k, v := range extra {
			props[k] = v
		}
		var childVars []dbus.Variant
		for _, ch := range children {
			childVars = append(childVars, dbus.MakeVariant(ch))
		}
		return dbusMenuItem{ID: id, Properties: props, Children: childVars}
	}
	sep := func(id int32) dbusMenuItem {
		return dbusMenuItem{
			ID: id,
			Properties: map[string]dbus.Variant{
				"type":    dbus.MakeVariant("separator"),
				"visible": dbus.MakeVariant(true),
			},
		}
	}

	modeSub := makeItem(menuModeSub, "播放模式", map[string]dbus.Variant{
		"children-display": dbus.MakeVariant("submenu"),
	},
		makeItem(menuModeLoop, "列表循环", map[string]dbus.Variant{"toggle-type": dbus.MakeVariant("radio"), "toggle-state": dbus.MakeVariant(boolToggle(mode == "loop"))}),
		makeItem(menuModeList, "顺序播放", map[string]dbus.Variant{"toggle-type": dbus.MakeVariant("radio"), "toggle-state": dbus.MakeVariant(boolToggle(mode == "list"))}),
		makeItem(menuModeSingle, "单曲循环", map[string]dbus.Variant{"toggle-type": dbus.MakeVariant("radio"), "toggle-state": dbus.MakeVariant(boolToggle(mode == "single"))}),
		makeItem(menuModeShuffle, "随机播放", map[string]dbus.Variant{"toggle-type": dbus.MakeVariant("radio"), "toggle-state": dbus.MakeVariant(boolToggle(mode == "shuffle"))}),
	)

	return makeItem(menuRoot, "", map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")},
		makeItem(menuNowPlaying, trackLabel, map[string]dbus.Variant{"enabled": dbus.MakeVariant(false)}),
		sep(menuSep1),
		makeItem(menuOpenUI, "打开主界面", nil),
		makeItem(menuTogglePlay, playLabel, nil),
		makeItem(menuPrev, "上一曲", nil),
		makeItem(menuNext, "下一曲", nil),
		makeItem(menuLike, likeLabel, map[string]dbus.Variant{"enabled": dbus.MakeVariant(t.shell.TrackID != 0)}),
		modeSub,
		sep(menuSep2),
		makeItem(menuMiniMode, "迷你模式", map[string]dbus.Variant{"toggle-type": dbus.MakeVariant("checkmark"), "toggle-state": dbus.MakeVariant(boolToggle(t.shell.MiniMode))}),
		makeItem(menuLyricEnabled, "桌面歌词", map[string]dbus.Variant{"toggle-type": dbus.MakeVariant("checkmark"), "toggle-state": dbus.MakeVariant(boolToggle(t.cfg.Lyric.Enabled))}),
		makeItem(menuLyricLocked, "锁定歌词", map[string]dbus.Variant{"toggle-type": dbus.MakeVariant("checkmark"), "toggle-state": dbus.MakeVariant(boolToggle(t.cfg.Lyric.Locked))}),
		makeItem(menuSettings, "设置", nil),
		sep(menuSep3),
		makeItem(menuQuit, "退出 MusicFox", nil),
	)
}

func findMenuItem(root dbusMenuItem, id int32) (dbusMenuItem, bool) {
	if root.ID == id {
		return root, true
	}
	for _, chVar := range root.Children {
		if ch, ok := chVar.Value().(dbusMenuItem); ok {
			if found, ok := findMenuItem(ch, id); ok {
				return found, true
			}
		}
	}
	return dbusMenuItem{}, false
}

func (t *TrayController) handleMenuClick(id int32) {
	switch id {
	case menuOpenUI:
		if t.cb.OnOpenUI != nil {
			go t.cb.OnOpenUI()
		}
	case menuTogglePlay:
		if t.cb.OnToggle != nil {
			go t.cb.OnToggle()
		}
	case menuPrev:
		if t.cb.OnPrev != nil {
			go t.cb.OnPrev()
		}
	case menuNext:
		if t.cb.OnNext != nil {
			go t.cb.OnNext()
		}
	case menuLike:
		if t.cb.OnLike != nil {
			go t.cb.OnLike()
		}
	case menuModeLoop:
		if t.cb.OnSetPlayMode != nil {
			go t.cb.OnSetPlayMode("loop")
		}
	case menuModeList:
		if t.cb.OnSetPlayMode != nil {
			go t.cb.OnSetPlayMode("list")
		}
	case menuModeSingle:
		if t.cb.OnSetPlayMode != nil {
			go t.cb.OnSetPlayMode("single")
		}
	case menuModeShuffle:
		if t.cb.OnSetPlayMode != nil {
			go t.cb.OnSetPlayMode("shuffle")
		}
	case menuMiniMode:
		t.mu.Lock()
		nextMini := !t.shell.MiniMode
		t.mu.Unlock()
		if t.cb.OnSetMiniMode != nil {
			go t.cb.OnSetMiniMode(nextMini)
		}
	case menuLyricEnabled:
		if t.cb.OnToggleEnabled != nil {
			go t.cb.OnToggleEnabled()
		}
	case menuLyricLocked:
		if t.cb.OnToggleLock != nil {
			go t.cb.OnToggleLock()
		}
	case menuSettings:
		if t.cb.OnOpenSettings != nil {
			go t.cb.OnOpenSettings()
		}
	case menuQuit:
		if t.cb.OnQuit != nil {
			go t.cb.OnQuit()
		}
	}
}

type sniObject struct{ t *TrayController }

func (s *sniObject) Activate(_, _ int32) *dbus.Error {
	if s.t.cb.OnOpenUI != nil {
		go s.t.cb.OnOpenUI()
	}
	return nil
}

func (s *sniObject) SecondaryActivate(_, _ int32) *dbus.Error {
	if s.t.cb.OnToggle != nil {
		go s.t.cb.OnToggle()
	}
	return nil
}

func (s *sniObject) ContextMenu(_, _ int32) *dbus.Error { return nil }

func (s *sniObject) Scroll(delta int32, orientation string) *dbus.Error {
	if strings.EqualFold(orientation, "horizontal") {
		return nil
	}
	s.t.mu.Lock()
	vol := s.t.shell.Volume
	s.t.mu.Unlock()
	step := 0.05
	if delta < 0 {
		vol -= step
	} else if delta > 0 {
		vol += step
	}
	if vol < 0 {
		vol = 0
	}
	if vol > 1 {
		vol = 1
	}
	if s.t.cb.OnSetVolume != nil {
		go s.t.cb.OnSetVolume(vol)
	}
	return nil
}

type dbusMenuObject struct{ t *TrayController }

func (m *dbusMenuObject) GetLayout(parentID, _ int32, _ []string) (uint32, dbusMenuItem, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	root := m.t.buildMenuTreeLocked()
	if item, ok := findMenuItem(root, parentID); ok {
		return m.t.revision, item, nil
	}
	return m.t.revision, root, nil
}

func (m *dbusMenuObject) GetGroupProperties(ids []int32, _ []string) ([]struct {
	ID    int32
	Props map[string]dbus.Variant
}, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	root := m.t.buildMenuTreeLocked()
	var out []struct {
		ID    int32
		Props map[string]dbus.Variant
	}
	for _, id := range ids {
		if item, ok := findMenuItem(root, id); ok {
			out = append(out, struct {
				ID    int32
				Props map[string]dbus.Variant
			}{ID: id, Props: item.Properties})
		}
	}
	return out, nil
}

func (m *dbusMenuObject) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	root := m.t.buildMenuTreeLocked()
	if item, ok := findMenuItem(root, id); ok {
		if v, exists := item.Properties[name]; exists {
			return v, nil
		}
	}
	return dbus.MakeVariant(""), nil
}

func (m *dbusMenuObject) Event(id int32, eventID string, _ dbus.Variant, _ uint32) *dbus.Error {
	if eventID == "clicked" {
		m.t.handleMenuClick(id)
	}
	return nil
}

func (m *dbusMenuObject) AboutToShow(_ int32) (bool, *dbus.Error) {
	return false, nil
}
