//go:build linux && !android

package linux

import (
	"fmt"
	"os"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const (
	mprisPath         = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	mprisIfaceRoot    = "org.mpris.MediaPlayer2"
	mprisIfacePlayer  = "org.mpris.MediaPlayer2.Player"
	mprisBusBase      = "org.mpris.MediaPlayer2.musicfox"
)

type MPRISController struct {
	conn  *dbus.Conn
	props *prop.Properties
	cb    ActionCallbacks

	mu       sync.Mutex
	closed   bool
	lastSt   ShellState
	trackID  int64
	title    string
	artist   string
	album    string
	picURL   string
	durMs    int64
	posMs    int64
	playing  bool
	volume   float64
	playMode string
}

func NewMPRIS(cb ActionCallbacks) (*MPRISController, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, nil
	}

	ctrl := &MPRISController{
		conn:     conn,
		cb:       cb,
		volume:   0.8,
		playMode: "loop",
	}

	name := mprisBusBase
	reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		name = fmt.Sprintf("%s.instance%d", mprisBusBase, os.Getpid())
		_, _ = conn.RequestName(name, dbus.NameFlagDoNotQueue)
	}

	root := &mprisRoot{ctrl: ctrl}
	player := &mprisPlayer{ctrl: ctrl}

	if err := conn.Export(root, mprisPath, mprisIfaceRoot); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.ExportWithMap(player, map[string]string{"DbusSeek": "Seek"}, mprisPath, mprisIfacePlayer); err != nil {
		_ = conn.Close()
		return nil, err
	}

	propsSpec := prop.Map{
		mprisIfaceRoot: {
			"CanQuit":             {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanRaise":            {Value: true, Writable: false, Emit: prop.EmitTrue},
			"HasTrackList":        {Value: false, Writable: false, Emit: prop.EmitFalse},
			"Identity":            {Value: "MusicFox", Writable: false, Emit: prop.EmitTrue},
			"DesktopEntry":        {Value: "musicfox", Writable: false, Emit: prop.EmitTrue},
			"SupportedUriSchemes": {Value: []string{}, Writable: false, Emit: prop.EmitFalse},
			"SupportedMimeTypes":  {Value: []string{}, Writable: false, Emit: prop.EmitFalse},
		},
		mprisIfacePlayer: {
			"PlaybackStatus": {Value: "Stopped", Writable: false, Emit: prop.EmitTrue},
			"LoopStatus": {
				Value:    "Playlist",
				Writable: true,
				Emit:     prop.EmitTrue,
				Callback: ctrl.onSetLoopStatus,
			},
			"Rate":        {Value: float64(1.0), Writable: true, Emit: prop.EmitTrue},
			"Shuffle":     {Value: false, Writable: true, Emit: prop.EmitTrue, Callback: ctrl.onSetShuffle},
			"Metadata":    {Value: map[string]dbus.Variant{}, Writable: false, Emit: prop.EmitTrue},
			"Volume":      {Value: float64(0.8), Writable: true, Emit: prop.EmitTrue, Callback: ctrl.onSetVolume},
			"Position":    {Value: int64(0), Writable: false, Emit: prop.EmitFalse},
			"MinimumRate": {Value: float64(1.0), Writable: false, Emit: prop.EmitFalse},
			"MaximumRate": {Value: float64(1.0), Writable: false, Emit: prop.EmitFalse},
			"CanGoNext":   {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanGoPrevious": {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanPlay":     {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanPause":    {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanSeek":     {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanControl":  {Value: true, Writable: false, Emit: prop.EmitFalse},
		},
	}

	props, err := prop.Export(conn, mprisPath, propsSpec)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	ctrl.props = props

	node := &introspect.Node{
		Name: string(mprisPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name: mprisIfaceRoot,
				Methods: []introspect.Method{
					{Name: "Raise"},
					{Name: "Quit"},
				},
				Properties: props.Introspection(mprisIfaceRoot),
			},
			{
				Name: mprisIfacePlayer,
				Methods: []introspect.Method{
					{Name: "Next"},
					{Name: "Previous"},
					{Name: "Pause"},
					{Name: "PlayPause"},
					{Name: "Stop"},
					{Name: "Play"},
					{Name: "Seek", Args: []introspect.Arg{{Name: "Offset", Type: "x", Direction: "in"}}},
					{Name: "SetPosition", Args: []introspect.Arg{
						{Name: "TrackId", Type: "o", Direction: "in"},
						{Name: "Position", Type: "x", Direction: "in"},
					}},
					{Name: "OpenUri", Args: []introspect.Arg{{Name: "Uri", Type: "s", Direction: "in"}}},
				},
				Signals: []introspect.Signal{
					{Name: "Seeked", Args: []introspect.Arg{{Name: "Position", Type: "x"}}},
				},
				Properties: props.Introspection(mprisIfacePlayer),
			},
		},
	}
	_ = conn.Export(introspect.NewIntrospectable(node), mprisPath, "org.freedesktop.DBus.Introspectable")
	return ctrl, nil
}

func (m *MPRISController) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	conn := m.conn
	m.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (m *MPRISController) UpdateTrack(id int64, title, artist, album, picURL string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed || m.props == nil {
		m.mu.Unlock()
		return
	}
	changed := m.trackID != id || m.title != title || m.artist != artist || m.album != album || m.picURL != picURL
	m.trackID = id
	m.title = title
	m.artist = artist
	m.album = album
	m.picURL = picURL
	durMs := m.durMs
	props := m.props
	m.mu.Unlock()
	if !changed {
		return
	}
	meta := buildMPRISMetadata(id, title, artist, album, picURL, durMs)
	_ = props.Set(mprisIfacePlayer, "Metadata", dbus.MakeVariant(meta))
}

func (m *MPRISController) UpdatePlayback(playing bool, posMs, durMs int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed || m.props == nil {
		m.mu.Unlock()
		return
	}
	prevPlaying := m.playing
	prevDur := m.durMs
	prevPos := m.posMs
	id := m.trackID
	title, artist, album, picURL := m.title, m.artist, m.album, m.picURL
	m.playing = playing
	m.posMs = posMs
	m.durMs = durMs
	props := m.props
	conn := m.conn
	m.mu.Unlock()

	_ = props.Set(mprisIfacePlayer, "Position", dbus.MakeVariant(posMs*1000))
	if playing != prevPlaying || id == 0 {
		_ = props.Set(mprisIfacePlayer, "PlaybackStatus", dbus.MakeVariant(playbackStatusString(id, playing)))
	}
	if durMs != prevDur && id != 0 {
		_ = props.Set(mprisIfacePlayer, "Metadata", dbus.MakeVariant(buildMPRISMetadata(id, title, artist, album, picURL, durMs)))
	}
	if abs64(posMs-prevPos) > 1500 && conn != nil {
		_ = conn.Emit(mprisPath, mprisIfacePlayer+".Seeked", posMs*1000)
	}
}

func (m *MPRISController) UpdateShell(st ShellState) {
	if m == nil {
		return
	}
	m.UpdateTrack(st.TrackID, st.TrackName, st.Artist, st.Album, st.PicURL)
	m.UpdatePlayback(st.Playing, st.PositionMs, st.DurationMs)

	m.mu.Lock()
	if m.closed || m.props == nil {
		m.mu.Unlock()
		return
	}
	volChanged := m.volume != st.Volume
	modeChanged := m.playMode != st.PlayMode
	m.volume = st.Volume
	m.playMode = st.PlayMode
	props := m.props
	m.mu.Unlock()

	if volChanged {
		_ = props.Set(mprisIfacePlayer, "Volume", dbus.MakeVariant(st.Volume))
	}
	if modeChanged {
		loopStr, shuffle := playModeToMPRIS(st.PlayMode)
		_ = props.Set(mprisIfacePlayer, "LoopStatus", dbus.MakeVariant(loopStr))
		_ = props.Set(mprisIfacePlayer, "Shuffle", dbus.MakeVariant(shuffle))
	}
}

func (m *MPRISController) onSetVolume(c *prop.Change) *dbus.Error {
	v, ok := c.Value.(float64)
	if !ok {
		return nil
	}
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	if m.cb.OnSetVolume != nil {
		go m.cb.OnSetVolume(v)
	}
	return nil
}

func (m *MPRISController) onSetLoopStatus(c *prop.Change) *dbus.Error {
	s, ok := c.Value.(string)
	if !ok {
		return nil
	}
	mode := mprisToPlayMode(s, false)
	if m.cb.OnSetPlayMode != nil {
		go m.cb.OnSetPlayMode(mode)
	}
	return nil
}

func (m *MPRISController) onSetShuffle(c *prop.Change) *dbus.Error {
	shuf, ok := c.Value.(bool)
	if !ok {
		return nil
	}
	mode := "loop"
	if shuf {
		mode = "shuffle"
	}
	if m.cb.OnSetPlayMode != nil {
		go m.cb.OnSetPlayMode(mode)
	}
	return nil
}

func playbackStatusString(trackID int64, playing bool) string {
	if playing {
		return "Playing"
	}
	if trackID == 0 {
		return "Stopped"
	}
	return "Paused"
}

func playModeToMPRIS(mode string) (loopStatus string, shuffle bool) {
	switch mode {
	case "single":
		return "Track", false
	case "list":
		return "None", false
	case "shuffle":
		return "Playlist", true
	default:
		return "Playlist", false
	}
}

func mprisToPlayMode(loopStatus string, shuffle bool) string {
	if shuffle {
		return "shuffle"
	}
	switch loopStatus {
	case "Track":
		return "single"
	case "None":
		return "list"
	default:
		return "loop"
	}
}

func buildMPRISMetadata(id int64, title, artist, album, picURL string, durMs int64) map[string]dbus.Variant {
	if id == 0 && title == "" {
		return map[string]dbus.Variant{}
	}
	meta := map[string]dbus.Variant{
		"mpris:trackid": dbus.MakeVariant(dbus.ObjectPath(fmt.Sprintf("/org/mpris/MediaPlayer2/track/%d", id))),
	}
	if title != "" {
		meta["xesam:title"] = dbus.MakeVariant(title)
	}
	if artist != "" {
		meta["xesam:artist"] = dbus.MakeVariant([]string{artist})
	}
	if album != "" {
		meta["xesam:album"] = dbus.MakeVariant(album)
	}
	if picURL != "" {
		meta["mpris:artUrl"] = dbus.MakeVariant(picURL)
	}
	if durMs > 0 {
		meta["mpris:length"] = dbus.MakeVariant(durMs * 1000)
	}
	return meta
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

type mprisRoot struct{ ctrl *MPRISController }

func (r *mprisRoot) Raise() *dbus.Error {
	if r.ctrl.cb.OnOpenUI != nil {
		go r.ctrl.cb.OnOpenUI()
	}
	return nil
}

func (r *mprisRoot) Quit() *dbus.Error {
	if r.ctrl.cb.OnQuit != nil {
		go r.ctrl.cb.OnQuit()
	}
	return nil
}

type mprisPlayer struct{ ctrl *MPRISController }

func (p *mprisPlayer) Next() *dbus.Error {
	if p.ctrl.cb.OnNext != nil {
		go p.ctrl.cb.OnNext()
	}
	return nil
}

func (p *mprisPlayer) Previous() *dbus.Error {
	if p.ctrl.cb.OnPrev != nil {
		go p.ctrl.cb.OnPrev()
	}
	return nil
}

func (p *mprisPlayer) Pause() *dbus.Error {
	if p.ctrl.cb.OnPause != nil {
		go p.ctrl.cb.OnPause()
	}
	return nil
}

func (p *mprisPlayer) PlayPause() *dbus.Error {
	if p.ctrl.cb.OnToggle != nil {
		go p.ctrl.cb.OnToggle()
	}
	return nil
}

func (p *mprisPlayer) Stop() *dbus.Error {
	if p.ctrl.cb.OnPause != nil {
		go p.ctrl.cb.OnPause()
	}
	return nil
}

func (p *mprisPlayer) Play() *dbus.Error {
	if p.ctrl.cb.OnPlay != nil {
		go p.ctrl.cb.OnPlay()
	}
	return nil
}

func (p *mprisPlayer) DbusSeek(offsetUs int64) *dbus.Error {
	p.ctrl.mu.Lock()
	pos := p.ctrl.posMs + offsetUs/1000
	if pos < 0 {
		pos = 0
	}
	if p.ctrl.durMs > 0 && pos > p.ctrl.durMs {
		pos = p.ctrl.durMs
	}
	p.ctrl.mu.Unlock()
	if p.ctrl.cb.OnSeek != nil {
		go p.ctrl.cb.OnSeek(pos)
	}
	return nil
}

func (p *mprisPlayer) SetPosition(_ dbus.ObjectPath, positionUs int64) *dbus.Error {
	if positionUs < 0 {
		positionUs = 0
	}
	if p.ctrl.cb.OnSeek != nil {
		go p.ctrl.cb.OnSeek(positionUs / 1000)
	}
	return nil
}

func (p *mprisPlayer) OpenUri(_ string) *dbus.Error { return nil }
