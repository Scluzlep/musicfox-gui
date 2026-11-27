package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"image/color"
	"image/png"
	"os"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

type navTab int

const (
	tabSearch navTab = iota
	tabLiked
	tabPlaylists
	tabCloud
	tabSettings
)

type App struct {
	win    *app.Window
	th     *material.Theme
	client *protocol.Client
	covers *CoverManager

	mu       sync.Mutex
	snap     protocol.PlayerSnapshot
	asyncErr string

	activeTab      navTab
	showNowPlaying bool

	// Navigation buttons
	navSearch    widget.Clickable
	navLiked     widget.Clickable
	navPlaylists widget.Clickable
	navCloud     widget.Clickable
	navSettings  widget.Clickable

	// Search state
	searchEditor     widget.Editor
	searchType       int
	searchLoading    bool
	searchSongs      []protocol.Track
	searchPlaylists  []protocol.Playlist
	searchTrackList  widget.List
	searchRowState   []trackRowWidgets
	searchPlList     widget.List
	searchPlClicks   []widget.Clickable
	btnSearchGo      widget.Clickable
	btnSearchTabSong widget.Clickable
	btnSearchTabPl   widget.Clickable

	// Liked state
	likedLoaded     bool
	likedLoading    bool
	likedTracks     []protocol.Track
	likedTrackList  widget.List
	likedRowState   []trackRowWidgets
	btnRefreshLiked widget.Clickable

	// Playlists state
	playlistsLoaded      bool
	playlistsLoading     bool
	playlists            []protocol.Playlist
	playlistsList        widget.List
	playlistClicks       []widget.Clickable
	selectedPlaylist     *protocol.Playlist
	playlistTracks       []protocol.Track
	playlistTrackLoading bool
	plDetailList         widget.List
	plDetailRowState     []trackRowWidgets
	btnRefreshPl         widget.Clickable
	btnPlBack            widget.Clickable
	btnPlPlayAll         widget.Clickable

	// Cloud disk state
	cloudLoaded     bool
	cloudLoading    bool
	cloudTotal      int
	cloudHasMore    bool
	cloudTracks     []protocol.Track
	cloudTrackList  widget.List
	cloudRowState   []trackRowWidgets
	btnRefreshCloud widget.Clickable
	btnCloudMore    widget.Clickable

	// Settings state
	settingsList   widget.List
	btnSetLock     widget.Clickable
	btnSetResetTop widget.Clickable
	btnSetDouble   widget.Clickable
	btnSetTriple   widget.Clickable
	btnOffsetMinus widget.Clickable
	btnOffsetPlus  widget.Clickable
	qualityClicks  []widget.Clickable

	// Add-to-playlist modal
	addTargetTrack *protocol.Track
	addPlList      widget.List
	addPlClicks    []widget.Clickable
	btnCloseAddPl  widget.Clickable

	// QR login modal
	qrVisible      bool
	qrCancel       context.CancelFunc
	qrOp           paint.ImageOp
	qrReady        bool
	qrStatus       string
	btnOpenQR      widget.Clickable
	btnCenterLogin widget.Clickable
	btnCloseQR     widget.Clickable
	btnLogout      widget.Clickable

	// Mini player & Now playing controls
	seekFloat      widget.Float
	seeking        bool
	seekPreview    float32
	volFloat       widget.Float
	volDragging    bool
	btnMiniExpand  widget.Clickable
	btnMiniExpand2 widget.Clickable
	btnMiniPrev    widget.Clickable
	btnMiniPlay    widget.Clickable
	btnMiniNext    widget.Clickable
	btnMiniLock    widget.Clickable

	btnBackLib   widget.Clickable
	btnNpLock    widget.Clickable
	btnNpQuality widget.Clickable
	btnNpHeart   widget.Clickable
	btnNpMode    widget.Clickable
	btnNpPrev    widget.Clickable
	btnNpPlay    widget.Clickable
	btnNpNext    widget.Clickable

	lyricList      widget.List
	lyricClicks    []widget.Clickable
	lastLyricLine  int
	manualScrollAt time.Time

	fluidPhase   float64
	coverScale   float32
	lastAnimTime time.Time
}

func Run(client *protocol.Client) {
	go func() {
		w := new(app.Window)
		w.Option(
			app.Title("Musicfox GUI"),
			app.Size(unit.Dp(1080), unit.Dp(720)),
			app.MinSize(unit.Dp(820), unit.Dp(540)),
		)

		a := &App{
			win:          w,
			th:           NewTheme(),
			client:       client,
			activeTab:    tabLiked,
			searchType:   1,
			coverScale:   0.92,
			lastAnimTime: time.Now(),
		}
		a.searchEditor.SingleLine = true
		a.searchEditor.Submit = true
		a.searchTrackList.List.Axis = layout.Vertical
		a.searchPlList.List.Axis = layout.Vertical
		a.likedTrackList.List.Axis = layout.Vertical
		a.playlistsList.List.Axis = layout.Vertical
		a.plDetailList.List.Axis = layout.Vertical
		a.cloudTrackList.List.Axis = layout.Vertical
		a.settingsList.List.Axis = layout.Vertical
		a.addPlList.List.Axis = layout.Vertical
		a.lyricList.List.Axis = layout.Vertical

		a.covers = NewCoverManager(func() {
			w.Invalidate()
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go a.subscribeLoop(ctx)

		var ops op.Ops
		for {
			ev := w.Event()
			switch e := ev.(type) {
			case app.DestroyEvent:
				// Process exits on window close so GPU/VRAM & heap drop immediately to 0 MB.
				os.Exit(0)
			case app.FrameEvent:
				gtx := app.NewContext(&ops, e)
				a.handleGlobalKeys(gtx)
				a.renderFrame(gtx)
				e.Frame(gtx.Ops)
			}
		}
	}()
	app.Main()
}

func (a *App) handleGlobalKeys(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: key.NameEscape},
		)
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			if ke.Name == key.NameEscape && a.showNowPlaying {
				a.showNowPlaying = false
			}
		}
	}
}

func (a *App) renderFrame(gtx layout.Context) {
	a.mu.Lock()
	snapCopy := a.snap
	errText := a.asyncErr
	a.mu.Unlock()

	// Sync initial user playlists automatically once logged in.
	if snapCopy.User != nil && snapCopy.User.UserID != 0 && !a.likedLoaded && !a.likedLoading {
		a.ensureLikedLoaded()
	}

	paint.FillShape(gtx.Ops, colBg, clip.Rect{Max: gtx.Constraints.Max}.Op())

	layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if a.showNowPlaying {
				return a.layoutNowPlaying(gtx)
			}
			return a.layoutMainWorkspace(gtx)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if a.qrVisible {
				return a.layoutQRModal(gtx)
			}
			if a.addTargetTrack != nil {
				return a.layoutAddPlaylistModal(gtx)
			}
			return layout.Dimensions{}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if errText == "" {
				return layout.Dimensions{}
			}
			return layout.S.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(86)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Stack{}.Layout(gtx,
						layout.Expanded(func(gtx layout.Context) layout.Dimensions {
							fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(8)), color.NRGBA{R: 127, G: 29, B: 29, A: 230})
							return layout.Dimensions{Size: gtx.Constraints.Min}
						}),
						layout.Stacked(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(12), errText)
								lbl.Color = colTextPrimary
								return lbl.Layout(gtx)
							})
						}),
					)
				})
			})
		}),
	)
}

func (a *App) subscribeLoop(ctx context.Context) {
	if s, err := a.client.State(ctx); err == nil {
		a.mu.Lock()
		a.snap = s
		a.mu.Unlock()
		a.win.Invalidate()
	}
	for {
		if ctx.Err() != nil {
			return
		}
		err := a.client.StreamEvents(ctx, func(s protocol.PlayerSnapshot) {
			a.mu.Lock()
			a.snap = s
			a.mu.Unlock()
			a.win.Invalidate()
		})
		if err != nil && ctx.Err() == nil {
			time.Sleep(500 * time.Millisecond)
		}
	}
}

func (a *App) setError(msg string) {
	a.mu.Lock()
	a.asyncErr = msg
	a.mu.Unlock()
	a.win.Invalidate()
	if msg != "" {
		go func(m string) {
			time.Sleep(4 * time.Second)
			a.mu.Lock()
			if a.asyncErr == m {
				a.asyncErr = ""
			}
			a.mu.Unlock()
			a.win.Invalidate()
		}(msg)
	}
}

func (a *App) sendControl(req protocol.ControlRequest) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.client.Control(ctx, req); err != nil {
			a.setError(err.Error())
		}
	}()
}

func (a *App) playQueue(tracks []protocol.Track, idx int) {
	cp := make([]protocol.Track, len(tracks))
	copy(cp, tracks)
	a.sendControl(protocol.ControlRequest{
		Action: "play_queue",
		Queue:  cp,
		Index:  idx,
	})
}

func (a *App) ensureLikedLoaded() {
	if a.likedLoaded || a.likedLoading {
		return
	}
	a.loadLikedTracks(false)
}

func (a *App) loadLikedTracks(force bool) {
	if a.likedLoading && !force {
		return
	}
	a.likedLoading = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		pls, err := a.client.Playlists(ctx)
		if err != nil {
			a.likedLoading = false
			a.setError("获取红心歌单失败: " + err.Error())
			a.win.Invalidate()
			return
		}
		var liked []protocol.Track
		if len(pls) > 0 {
			liked, err = a.client.PlaylistTracks(ctx, pls[0].ID)
			if err != nil {
				a.setError("加载红心歌曲失败: " + err.Error())
			}
		}
		a.mu.Lock()
		a.playlists = pls
		a.playlistsLoaded = true
		a.likedTracks = liked
		a.likedLoaded = true
		a.likedLoading = false
		a.mu.Unlock()
		a.win.Invalidate()
	}()
}

func (a *App) ensurePlaylistsLoaded() {
	if a.playlistsLoaded || a.playlistsLoading {
		return
	}
	a.loadPlaylists(false)
}

func (a *App) loadPlaylists(force bool) {
	if a.playlistsLoading && !force {
		return
	}
	a.playlistsLoading = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		pls, err := a.client.Playlists(ctx)
		if err != nil {
			a.setError("获取歌单失败: " + err.Error())
		}
		a.mu.Lock()
		if err == nil {
			a.playlists = pls
			a.playlistsLoaded = true
		}
		a.playlistsLoading = false
		a.mu.Unlock()
		a.win.Invalidate()
	}()
}

func (a *App) openPlaylistDetail(pl protocol.Playlist) {
	p := pl
	a.selectedPlaylist = &p
	a.playlistTrackLoading = true
	a.playlistTracks = nil
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		tracks, err := a.client.PlaylistTracks(ctx, pl.ID)
		if err != nil {
			a.setError("加载歌单详情失败: " + err.Error())
		}
		a.mu.Lock()
		a.playlistTracks = tracks
		a.playlistTrackLoading = false
		a.mu.Unlock()
		a.win.Invalidate()
	}()
}

func (a *App) ensureCloudLoaded() {
	if a.cloudLoaded || a.cloudLoading {
		return
	}
	a.loadCloud(true)
}

func (a *App) loadCloud(reset bool) {
	if a.cloudLoading {
		return
	}
	a.cloudLoading = true
	offset := 0
	if !reset {
		offset = len(a.cloudTracks)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := a.client.Cloud(ctx, 100, offset)
		if err != nil {
			a.setError("加载云盘失败: " + err.Error())
		}
		a.mu.Lock()
		if err == nil {
			if reset {
				a.cloudTracks = res.Tracks
			} else {
				a.cloudTracks = append(a.cloudTracks, res.Tracks...)
			}
			a.cloudTotal = res.Total
			a.cloudHasMore = res.HasMore
			a.cloudLoaded = true
		}
		a.cloudLoading = false
		a.mu.Unlock()
		a.win.Invalidate()
	}()
}

func (a *App) doSearch() {
	q := a.searchEditor.Text()
	if q == "" || a.searchLoading {
		return
	}
	a.searchLoading = true
	typ := a.searchType
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := a.client.Search(ctx, q, typ, 50, 0)
		if err != nil {
			a.setError("搜索失败: " + err.Error())
		}
		a.mu.Lock()
		if err == nil {
			if typ == 1000 {
				a.searchPlaylists = res.Playlists
			} else {
				a.searchSongs = res.Songs
			}
		}
		a.searchLoading = false
		a.mu.Unlock()
		a.win.Invalidate()
	}()
}

func (a *App) openAddToPlaylist(tr protocol.Track) {
	a.ensurePlaylistsLoaded()
	cp := tr
	a.addTargetTrack = &cp
}

func (a *App) manipulatePlaylist(op string, pid, trackID int64) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.client.ManipulatePlaylist(ctx, op, pid, trackID); err != nil {
			a.setError("歌单操作失败: " + err.Error())
			return
		}
		if a.selectedPlaylist != nil && a.selectedPlaylist.ID == pid {
			a.openPlaylistDetail(*a.selectedPlaylist)
		}
	}()
}

func (a *App) doLogout() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = a.client.Logout(ctx)
		a.mu.Lock()
		a.likedTracks = nil
		a.likedLoaded = false
		a.playlists = nil
		a.playlistsLoaded = false
		a.cloudTracks = nil
		a.cloudLoaded = false
		a.mu.Unlock()
		a.win.Invalidate()
	}()
}

func (a *App) startQRModal() {
	a.closeQRModal()
	ctx, cancel := context.WithCancel(context.Background())
	a.qrCancel = cancel
	a.qrVisible = true
	a.qrReady = false
	a.qrStatus = "正在获取二维码..."

	go func() {
		startRes, err := a.client.QRStart(ctx)
		if err != nil {
			a.mu.Lock()
			a.qrStatus = "获取二维码失败: " + err.Error()
			a.mu.Unlock()
			a.win.Invalidate()
			return
		}
		pngData, err := base64.StdEncoding.DecodeString(startRes.QRPNGBase64)
		if err == nil {
			if img, err := png.Decode(bytes.NewReader(pngData)); err == nil {
				a.mu.Lock()
				a.qrOp = paint.NewImageOp(img)
				a.qrReady = true
				a.qrStatus = "请用手机网易云音乐扫一扫"
				a.mu.Unlock()
				a.win.Invalidate()
			}
		}

		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				chk, err := a.client.QRCheck(ctx, startRes.UniKey)
				if err != nil {
					continue
				}
				switch chk.Code {
				case 800:
					a.mu.Lock()
					a.qrStatus = "二维码已过期，请关闭重试"
					a.mu.Unlock()
					a.win.Invalidate()
					return
				case 801:
					a.mu.Lock()
					a.qrStatus = "等待扫码..."
					a.mu.Unlock()
				case 802:
					a.mu.Lock()
					a.qrStatus = "扫码成功，请在手机上确认登录"
					a.mu.Unlock()
					a.win.Invalidate()
				case 803:
					a.mu.Lock()
					a.qrVisible = false
					a.likedLoaded = false
					a.playlistsLoaded = false
					a.cloudLoaded = false
					a.mu.Unlock()
					a.ensureLikedLoaded()
					a.win.Invalidate()
					return
				}
			}
		}
	}()
}

func (a *App) closeQRModal() {
	if a.qrCancel != nil {
		a.qrCancel()
		a.qrCancel = nil
	}
	a.qrVisible = false
}
