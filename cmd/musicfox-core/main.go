package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/lyric"
	"github.com/Scluzlep/musicfox-gui/internal/netease"
	"github.com/Scluzlep/musicfox-gui/internal/player"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/smtc"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

type coreService struct {
	mu       sync.RWMutex
	cfg      config.Config
	ncm      *netease.Client
	player   *player.Engine
	winMgr   *win32.Manager
	smtcCtrl *smtc.Controller
	token    string
	addr     string
	server   *http.Server
	quitOnce sync.Once
	quitCh   chan struct{}

	user       *protocol.UserProfile
	qm         playbackQueue
	current    *protocol.Track
	lyrics     []protocol.LyricLine
	statusNote string
	likeVer    uint64

	subMu       sync.Mutex
	subscribers map[chan protocol.PlayerSnapshot]struct{}

	uiMu  sync.Mutex
	uiPid int
}

type persistedQueue struct {
	Queue     []protocol.Track `json:"queue"`
	OrigQueue []protocol.Track `json:"orig_queue,omitempty"`
	Index     int              `json:"index"`
}

func main() {
	win32.EnableDPIAwareness()
	win32.SetAppUserModelID("MusicFox")

	if len(os.Args) > 1 && os.Args[1] == "--elevated-relaunch" {
		var oldPID int
		if info, err := config.LoadDaemonInfo(); err == nil {
			oldPID = info.PID
		}
		if c, err := protocol.NewClientFromDaemonFile(); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = c.Control(ctx, protocol.ControlRequest{Action: "quit"})
			cancel()
			for i := 0; i < 20; i++ {
				time.Sleep(100 * time.Millisecond)
				ctx2, cancel2 := context.WithTimeout(context.Background(), 300*time.Millisecond)
				err := c.Ping(ctx2)
				cancel2()
				if err != nil {
					break
				}
			}
		}
		if oldPID > 0 && oldPID != os.Getpid() {
			win32.WaitPIDExit(oldPID, 3*time.Second)
		}
	} else if c, err := protocol.NewClientFromDaemonFile(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		err := c.Ping(ctx)
		cancel()
		if err == nil {
			// Core already running: focus/open UI and exit duplicate launch cleanly.
			ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
			_ = c.Control(ctx2, protocol.ControlRequest{Action: "open_ui"})
			cancel2()
			return
		}
	}

	jar, err := config.NewPersistentCookieJar()
	if err != nil {
		os.Exit(1)
	}
	cfg := config.LoadConfig()
	netease.ApplyProxyMode(cfg.ProxyMode)
	ncm := netease.NewClient(jar)

	svc := &coreService{
		cfg:         cfg,
		ncm:         ncm,
		token:       config.NewToken(),
		quitCh:      make(chan struct{}),
		subscribers: make(map[chan protocol.PlayerSnapshot]struct{}),
		qm:          playbackQueue{activeIdx: -1},
	}
	svc.player = player.NewEngine(cfg.Volume, svc.onTrackEnded)
	svc.player.SetProxyMode(cfg.ProxyMode)
	if err := svc.player.ConfigureCache(cfg.CacheDir, cfg.CacheMaxMB, svc.broadcastSnapshot); err != nil {
		cfg.CacheDir = config.DefaultCacheDir()
		_ = svc.player.ConfigureCache(cfg.CacheDir, cfg.CacheMaxMB, svc.broadcastSnapshot)
	}
	svc.loadSavedQueue()
	svc.smtcCtrl = smtc.New(smtc.Callbacks{
		OnPlay: svc.playOrResume,
		OnPause: func() {
			svc.player.Pause()
			svc.broadcastSnapshot()
		},
		OnNext: func() { svc.stepTrack(1) },
		OnPrev: func() { svc.stepTrack(-1) },
	})
	if svc.current != nil {
		svc.syncSMTCTrack(svc.current)
	}

	if ncm.HasLoginCookie() {
		if prof, err := ncm.AccountInfo(); err == nil {
			svc.user = prof
			go func(uid int64) {
				if err := svc.ncm.RefreshLikes(uid); err == nil {
					svc.mu.Lock()
					svc.likeVer++
					svc.mu.Unlock()
				}
				svc.refreshQueueLikeFlags()
			}(prof.UserID)
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(1)
	}
	svc.addr = ln.Addr().String()
	svc.server = &http.Server{Handler: svc.routes()}
	if err := config.SaveDaemonInfo(config.DaemonInfo{
		Addr:  svc.addr,
		Token: svc.token,
		PID:   os.Getpid(),
	}); err != nil {
		os.Exit(1)
	}

	mgr, err := win32.StartManager(cfg, win32.ActionCallbacks{
		OnToggle:        svc.togglePlay,
		OnNext:          func() { svc.stepTrack(1) },
		OnPrev:          func() { svc.stepTrack(-1) },
		OnLike:          func() { _ = svc.toggleLikeCurrent() },
		OnToggleEnabled: svc.toggleLyricEnabled,
		OnToggleLock:    svc.toggleLyricLock,
		OnToggleDouble:  svc.toggleDoubleLine,
		OnToggleTriple:  svc.toggleTripleClick,
		OnResetTopEdge:  svc.resetTopEdge,
		OnOpenUI:        svc.openUI,
		OnQuit:          svc.shutdown,
		OnPositionSaved: func(x, y, width int, fontSize float32) {
			svc.mu.Lock()
			svc.cfg.Lyric.X = x
			svc.cfg.Lyric.Y = y
			if width > 0 {
				svc.cfg.Lyric.Width = width
			}
			svc.cfg.Lyric.FontSize = fontSize
			config.NormalizeLyricConfig(&svc.cfg.Lyric)
			c := svc.cfg
			svc.mu.Unlock()
			_ = config.SaveConfig(c)
			svc.broadcastSnapshot()
		},
	})
	if err != nil {
		config.RemoveDaemonInfoIfPID(os.Getpid())
		os.Exit(1)
	}
	svc.winMgr = mgr

	go func() {
		_ = svc.server.Serve(ln)
	}()
	go svc.tickerLoop()

	<-svc.quitCh
	svc.cleanup()
}

func (s *coreService) cleanup() {
	snap := s.buildSnapshot(true)
	snap.Quitting = true
	s.broadcast(snap)
	time.Sleep(80 * time.Millisecond)

	config.RemoveDaemonInfoIfPID(os.Getpid())
	_ = win32.CloseWindowByTitle("MusicFox")

	if s.smtcCtrl != nil {
		s.smtcCtrl.Close()
	}
	s.player.Close()
	if s.winMgr != nil {
		s.winMgr.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	_ = s.server.Shutdown(ctx)
	cancel()

	s.uiMu.Lock()
	uiPid := s.uiPid
	s.uiMu.Unlock()
	if uiPid > 0 {
		win32.WaitPIDExit(uiPid, 200*time.Millisecond)
		win32.KillPID(uiPid)
	}
}

func (s *coreService) shutdown() {
	s.quitOnce.Do(func() {
		close(s.quitCh)
	})
}

func (s *coreService) loadSavedQueue() {
	dir, err := config.DataDir()
	if err != nil {
		return
	}
	var saved persistedQueue
	if err := config.ReadJSON(filepath.Join(dir, "queue.json"), &saved); err != nil {
		return
	}
	if len(saved.Queue) == 0 && len(saved.OrigQueue) == 0 {
		return
	}
	s.qm.LoadPersisted(saved.OrigQueue, saved.Queue, saved.Index, s.cfg.PlayMode)
	if cur, _ := s.qm.Current(s.cfg.PlayMode); cur != nil {
		s.current = cur
	}
}

func (s *coreService) saveQueueAsync() {
	s.mu.RLock()
	act := cloneTracks(s.qm.Active(s.cfg.PlayMode))
	orig := cloneTracks(s.qm.Orig())
	idx := s.qm.ActiveIndex(s.cfg.PlayMode)
	s.mu.RUnlock()

	go func() {
		dir, err := config.DataDir()
		if err != nil {
			return
		}
		_ = config.WriteJSONAtomic(filepath.Join(dir, "queue.json"), persistedQueue{
			Queue:     act,
			OrigQueue: orig,
			Index:     idx,
		})
	}()
}

func (s *coreService) refreshQueueLikeFlags() {
	s.mu.Lock()
	s.qm.UpdateLikes(s.ncm.IsLiked)
	if s.current != nil {
		s.current.Liked = s.ncm.IsLiked(s.current.ID)
	}
	s.mu.Unlock()
	s.broadcastFullSnapshot()
}

func (s *coreService) tickerLoop() {
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()

	wasPlaying := false
	idleTicks := 0
	for {
		select {
		case <-s.quitCh:
			return
		case <-ticker.C:
			playing := s.player.IsPlaying()
			if !playing {
				if wasPlaying {
					wasPlaying = false
					idleTicks = 0
					snap := s.buildSnapshot(true)
					s.pushOverlay(snap)
					if s.smtcCtrl != nil {
						s.smtcCtrl.UpdatePlayback(snap.Playing, snap.PositionMs, snap.DurationMs)
					}
					s.broadcast(snap)
					continue
				}
				idleTicks++
				if idleTicks >= 150 { // ~6s lightweight SSE keepalive while paused/idle
					idleTicks = 0
					s.broadcast(s.buildSnapshot(true))
				}
				continue
			}

			wasPlaying = true
			idleTicks = 0
			snap := s.buildSnapshot(true)
			s.pushOverlay(snap)
			if s.smtcCtrl != nil {
				s.smtcCtrl.UpdatePlayback(snap.Playing, snap.PositionMs, snap.DurationMs)
			}
			s.broadcast(snap)
		}
	}
}

func (s *coreService) syncSMTCTrack(tr *protocol.Track) {
	if s.smtcCtrl == nil {
		return
	}
	if tr == nil {
		s.smtcCtrl.UpdateTrack(0, "", "", "", "")
		return
	}
	s.smtcCtrl.UpdateTrack(tr.ID, tr.Name, tr.Artist, tr.Album, tr.PicURL)
}

func (s *coreService) pushOverlay(snap protocol.PlayerSnapshot) {
	if s.winMgr == nil {
		return
	}
	var line1, line2 string
	if snap.ActiveLine >= 0 && snap.ActiveLine < len(snap.Lyrics) {
		cur := snap.Lyrics[snap.ActiveLine]
		line1 = cur.Text
		if snap.DoubleLine {
			if cur.Translation != "" {
				line2 = cur.Translation
			} else if snap.ActiveLine+1 < len(snap.Lyrics) {
				line2 = snap.Lyrics[snap.ActiveLine+1].Text
			}
		}
	} else if snap.Current != nil && len(snap.Lyrics) == 0 {
		line1 = snap.Current.Name
		if snap.DoubleLine {
			line2 = snap.Current.Artist
		}
	}
	s.winMgr.UpdateLyric(win32.OverlayState{
		Line1:      line1,
		Line2:      line2,
		SweepRatio: snap.WordProgress,
		Locked:     snap.LyricLocked,
		DoubleLine: snap.DoubleLine,
		Playing:    snap.Playing,
	})
}

func (s *coreService) buildSnapshot(lite bool) protocol.PlayerSnapshot {
	posMs, durMs, playing := s.player.PositionMs()

	s.mu.RLock()
	defer s.mu.RUnlock()

	if durMs <= 0 && s.current != nil {
		durMs = s.current.DurationMs
	}
	activeLine, sweep := lyric.ComputeProgress(s.lyrics, posMs+s.cfg.Lyric.OffsetMs)

	var curCopy *protocol.Track
	if s.current != nil {
		c := *s.current
		c.Liked = s.ncm.IsLiked(c.ID)
		curCopy = &c
	}
	var userCopy *protocol.UserProfile
	if s.user != nil {
		u := *s.user
		userCopy = &u
	}

	actIdx := s.qm.ActiveIndex(s.cfg.PlayMode)
	origIdx := s.qm.OrigIndexFor(curCopy, s.cfg.PlayMode)
	cacheStats := s.player.CacheStats()
	snap := protocol.PlayerSnapshot{
		Playing:        playing,
		PositionMs:     posMs,
		DurationMs:     durMs,
		Volume:         s.player.Volume(),
		PlayMode:       s.cfg.PlayMode,
		Quality:        s.cfg.Quality,
		Current:        curCopy,
		QueueIndex:     actIdx,
		OrigQueueIndex: origIdx,
		Lyrics:         s.lyrics,
		ActiveLine:     activeLine,
		WordProgress:   sweep,
		LyricEnabled:        s.cfg.Lyric.Enabled,
		LyricLocked:         s.cfg.Lyric.Locked,
		LyricWidth:          s.cfg.Lyric.Width,
		LyricFontSize:       s.cfg.Lyric.FontSize,
		LyricFontFamily:     s.cfg.Lyric.FontFamily,
		LyricFontWeight:     s.cfg.Lyric.FontWeight,
		LyricHighlightColor: s.cfg.Lyric.HighlightColor,
		LyricNormalColor:    s.cfg.Lyric.NormalColor,
		LyricSubColor:       s.cfg.Lyric.SubColor,
		LyricOutlineColor:   s.cfg.Lyric.OutlineColor,
		DoubleLine:          s.cfg.Lyric.DoubleLine,
		TripleClick:         s.cfg.Lyric.TripleClickControl,
		OffsetMs:            s.cfg.Lyric.OffsetMs,
		Theme:               s.cfg.Theme,
		DisableHWAccel:      s.cfg.DisableHWAccel,
		ProxyMode:           s.cfg.ProxyMode,
		CacheDir:            s.cfg.CacheDir,
		CacheMaxMB:          s.cfg.CacheMaxMB,
		CacheUsedBytes:      cacheStats.UsedBytes,
		CacheFiles:          cacheStats.Files,
		Hotkeys:             s.cfg.Hotkeys,
		IsAdmin:             win32.IsElevated(),
		StatusNote:          s.statusNote,
		User:                userCopy,
		LikeVer:             s.likeVer,
	}
	if !lite {
		snap.Queue = cloneTracks(s.qm.Active(s.cfg.PlayMode))
		snap.OrigQueue = cloneTracks(s.qm.Orig())
	}
	return snap
}

func (s *coreService) broadcastSnapshot() {
	snap := s.buildSnapshot(true)
	s.pushOverlay(snap)
	if s.smtcCtrl != nil {
		s.smtcCtrl.UpdatePlayback(snap.Playing, snap.PositionMs, snap.DurationMs)
	}
	s.broadcast(snap)
}

func (s *coreService) broadcastFullSnapshot() {
	snap := s.buildSnapshot(false)
	s.pushOverlay(snap)
	if s.smtcCtrl != nil {
		s.smtcCtrl.UpdatePlayback(snap.Playing, snap.PositionMs, snap.DurationMs)
	}
	s.broadcast(snap)
}

func (s *coreService) broadcast(snap protocol.PlayerSnapshot) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for ch := range s.subscribers {
		select {
		case ch <- snap:
		default:
			// Drop stale frame if slow consumer
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- snap:
			default:
			}
		}
	}
}

func (s *coreService) playAtIndex(idx int) {
	s.mu.Lock()
	act := s.qm.Active(s.cfg.PlayMode)
	if idx < 0 || idx >= len(act) {
		s.mu.Unlock()
		return
	}
	s.qm.activeIdx = idx
	tr := act[idx]
	tr.Liked = s.ncm.IsLiked(tr.ID)
	s.current = &tr
	s.lyrics = nil
	s.statusNote = ""
	quality := s.cfg.Quality
	s.mu.Unlock()

	s.saveQueueAsync()
	s.syncSMTCTrack(&tr)
	s.broadcastFullSnapshot()

	// Fetch lyrics concurrently with audio stream resolution.
	go func(songID int64) {
		lines, err := s.ncm.Lyrics(songID)
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.current != nil && s.current.ID == songID {
			s.lyrics = lines
		}
		s.mu.Unlock()
		s.broadcastSnapshot()
	}(tr.ID)

	go func(track protocol.Track, qual string) {
		err := s.player.PlayTrack(track.ID, qual, track.DurationMs, func() (string, string, error) {
			return s.ncm.SongURL(track.ID, qual)
		})
		if err != nil {
			s.mu.Lock()
			if s.current != nil && s.current.ID == track.ID {
				s.statusNote = "播放失败: " + err.Error()
			}
			s.mu.Unlock()
		}
		s.broadcastSnapshot()
	}(tr, quality)
}

func (s *coreService) playOrResume() {
	s.mu.RLock()
	cur := s.current
	idx := s.qm.ActiveIndex(s.cfg.PlayMode)
	s.mu.RUnlock()

	_, _, playing := s.player.PositionMs()
	if playing {
		return
	}
	posMs, durMs, _ := s.player.PositionMs()
	if posMs > 0 || durMs > 0 {
		s.player.Resume()
		if _, _, nowPlaying := s.player.PositionMs(); nowPlaying {
			s.broadcastSnapshot()
			return
		}
	}
	if cur != nil && idx >= 0 {
		s.playAtIndex(idx)
	}
}

func (s *coreService) togglePlay() {
	_, _, playing := s.player.PositionMs()
	if playing {
		s.player.Pause()
		s.broadcastSnapshot()
		return
	}
	s.playOrResume()
}

func (s *coreService) stepTrack(delta int) {
	s.mu.Lock()
	next, ok := s.qm.Step(delta, false, s.cfg.PlayMode)
	s.mu.Unlock()
	if !ok {
		return
	}
	s.playAtIndex(next)
}

func (s *coreService) onTrackEnded() {
	s.mu.Lock()
	next, ok := s.qm.Step(1, true, s.cfg.PlayMode)
	s.mu.Unlock()
	if !ok {
		return
	}
	s.playAtIndex(next)
}

func (s *coreService) toggleLikeCurrent() error {
	s.mu.RLock()
	cur := s.current
	s.mu.RUnlock()
	if cur == nil {
		return nil
	}
	next := !s.ncm.IsLiked(cur.ID)
	if err := s.ncm.SetLike(cur.ID, next); err != nil {
		s.mu.Lock()
		s.statusNote = "红心操作失败: " + err.Error()
		s.mu.Unlock()
		s.broadcastSnapshot()
		return err
	}
	s.mu.Lock()
	s.likeVer++
	s.mu.Unlock()
	s.refreshQueueLikeFlags()
	return nil
}

func (s *coreService) toggleLyricEnabled() {
	s.mu.Lock()
	s.cfg.Lyric.Enabled = !s.cfg.Lyric.Enabled
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(cfg)
	if s.winMgr != nil {
		s.winMgr.ApplyConfig(cfg)
	}
	s.broadcastSnapshot()
}

func (s *coreService) toggleLyricLock() {
	s.mu.Lock()
	s.cfg.Lyric.Locked = !s.cfg.Lyric.Locked
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(cfg)
	if s.winMgr != nil {
		s.winMgr.ApplyConfig(cfg)
	}
	s.broadcastSnapshot()
}

func (s *coreService) toggleDoubleLine() {
	s.mu.Lock()
	s.cfg.Lyric.DoubleLine = !s.cfg.Lyric.DoubleLine
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(cfg)
	if s.winMgr != nil {
		s.winMgr.ApplyConfig(cfg)
	}
	s.broadcastSnapshot()
}

func (s *coreService) toggleTripleClick() {
	s.mu.Lock()
	s.cfg.Lyric.TripleClickControl = !s.cfg.Lyric.TripleClickControl
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(cfg)
	if s.winMgr != nil {
		s.winMgr.ApplyConfig(cfg)
	}
	s.broadcastSnapshot()
}

func (s *coreService) resetTopEdge() {
	s.mu.Lock()
	s.cfg.Lyric.X = -1
	s.cfg.Lyric.Y = -3
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(cfg)
	if s.winMgr != nil {
		s.winMgr.ApplyConfig(cfg)
	}
	s.broadcastSnapshot()
}

func (s *coreService) openUI() {
	if win32.FocusWindowByTitle("MusicFox") {
		return
	}

	exe, err := os.Executable()
	if err != nil {
		return
	}
	uiPath := filepath.Join(filepath.Dir(exe), "musicfox-ui.exe")
	proc, err := win32.StartDetached(uiPath)
	if err != nil {
		return
	}
	pid := proc.Pid
	_ = proc.Release()
	s.uiMu.Lock()
	s.uiPid = pid
	s.uiMu.Unlock()
}

func (s *coreService) routes() http.Handler {
	mux := http.NewServeMux()
	auth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			tok := r.Header.Get(protocol.TokenHeader)
			if subtle.ConstantTimeCompare([]byte(tok), []byte(s.token)) != 1 {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next(w, r)
		}
	}

	mux.HandleFunc("/api/ping", auth(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))

	mux.HandleFunc("/api/fonts", auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, win32.ListSystemFonts())
	}))

	mux.HandleFunc("/api/state", auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.buildSnapshot(false))
	}))

	mux.HandleFunc("/api/events", auth(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		ch := make(chan protocol.PlayerSnapshot, 4)
		s.subMu.Lock()
		s.subscribers[ch] = struct{}{}
		s.subMu.Unlock()
		defer func() {
			s.subMu.Lock()
			delete(s.subscribers, ch)
			s.subMu.Unlock()
		}()

		writeSSE(w, flusher, s.buildSnapshot(true))
		for {
			select {
			case <-r.Context().Done():
				return
			case <-s.quitCh:
				return
			case snap := <-ch:
				writeSSE(w, flusher, snap)
			}
		}
	}))

	mux.HandleFunc("/api/control", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.ControlRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.handleControl(req); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/likes", auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.ncm.LikedIDs())
	}))

	mux.HandleFunc("/api/login/qr/start", auth(func(w http.ResponseWriter, r *http.Request) {
		res, err := s.ncm.StartQRLogin()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/login/qr/check", auth(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			UniKey string `json:"unikey"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res, err := s.ncm.CheckQRLogin(body.UniKey)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if res.Code == 803 {
			if res.Profile == nil {
				if prof, accErr := s.ncm.AccountInfo(); accErr == nil && prof != nil {
					res.Profile = prof
				} else if accErr != nil && res.Message == "" {
					res.Message = accErr.Error()
				}
			}
			if res.Profile != nil {
				s.mu.Lock()
				s.user = res.Profile
				s.mu.Unlock()
				if err := s.ncm.RefreshLikes(res.Profile.UserID); err == nil {
					s.mu.Lock()
					s.likeVer++
					s.mu.Unlock()
				}
				s.refreshQueueLikeFlags()
			}
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/logout", auth(func(w http.ResponseWriter, r *http.Request) {
		s.ncm.Logout()
		s.mu.Lock()
		s.user = nil
		s.likeVer++
		s.mu.Unlock()
		s.broadcastSnapshot()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/playlists", auth(func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		u := s.user
		s.mu.RUnlock()
		if u == nil || u.UserID == 0 {
			http.Error(w, "not logged in", http.StatusUnauthorized)
			return
		}
		if err := s.ncm.RefreshLikes(u.UserID); err == nil {
			s.mu.Lock()
			s.likeVer++
			s.mu.Unlock()
		}
		pls, err := s.ncm.UserPlaylists(u.UserID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, pls)
	}))

	mux.HandleFunc("/api/playlist/tracks", auth(func(w http.ResponseWriter, r *http.Request) {
		pid, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil || pid <= 0 {
			http.Error(w, "invalid playlist id", http.StatusBadRequest)
			return
		}
		tracks, err := s.ncm.PlaylistTracks(pid)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, tracks)
	}))

	mux.HandleFunc("/api/cloud", auth(func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if limit <= 0 {
			limit = 100
		}
		res, err := s.ncm.CloudTracks(limit, offset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/search", auth(func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		typ, _ := strconv.Atoi(r.URL.Query().Get("type"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if q == "" {
			writeJSON(w, http.StatusOK, protocol.SearchResponse{})
			return
		}
		res, err := s.ncm.Search(q, typ, limit, offset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/playlist/manipulate", auth(func(w http.ResponseWriter, r *http.Request) {
		var req protocol.ManipulatePlaylistRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.ncm.ManipulatePlaylist(req.Op, req.Pid, req.TrackID); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/recommend/songs", auth(func(w http.ResponseWriter, r *http.Request) {
		tracks, err := s.ncm.RecommendSongs()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, tracks)
	}))

	mux.HandleFunc("/api/recommend/playlists", auth(func(w http.ResponseWriter, r *http.Request) {
		pls, err := s.ncm.RecommendPlaylists()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, pls)
	}))

	mux.HandleFunc("/api/fm", auth(func(w http.ResponseWriter, r *http.Request) {
		tracks, err := s.ncm.PersonalFM()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, tracks)
	}))

	mux.HandleFunc("/api/toplists", auth(func(w http.ResponseWriter, r *http.Request) {
		pls, err := s.ncm.Toplists()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, pls)
	}))

	mux.HandleFunc("/api/explore/playlists", auth(func(w http.ResponseWriter, r *http.Request) {
		cat := strings.TrimSpace(r.URL.Query().Get("cat"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		pls, err := s.ncm.ExplorePlaylists(cat, limit, offset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, pls)
	}))

	mux.HandleFunc("/api/album", auth(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid album id", http.StatusBadRequest)
			return
		}
		res, err := s.ncm.AlbumDetail(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/artist", auth(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid artist id", http.StatusBadRequest)
			return
		}
		res, err := s.ncm.ArtistDetail(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/playlist/create", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.CreatePlaylistRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		pl, err := s.ncm.CreatePlaylist(req.Name, req.Privacy)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, pl)
	}))

	mux.HandleFunc("/api/playlist/delete", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.DeletePlaylistRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.ID <= 0 {
			if pid, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64); err == nil {
				req.ID = pid
			}
		}
		if req.ID <= 0 {
			http.Error(w, "invalid playlist id", http.StatusBadRequest)
			return
		}
		if err := s.ncm.DeletePlaylist(req.ID); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	return mux
}

func (s *coreService) handleControl(req protocol.ControlRequest) error {
	switch req.Action {
	case "play":
		s.playOrResume()
	case "pause":
		s.player.Pause()
		s.broadcastSnapshot()
	case "toggle":
		s.togglePlay()
	case "next":
		s.stepTrack(1)
	case "prev":
		s.stepTrack(-1)
	case "seek":
		_ = s.player.SeekMs(req.Position)
		s.broadcastSnapshot()
	case "volume":
		s.player.SetVolume(req.Volume)
		s.mu.Lock()
		s.cfg.Volume = s.player.Volume()
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		s.broadcastSnapshot()
	case "mode":
		if req.Mode == "list" || req.Mode == "single" || req.Mode == "shuffle" {
			s.mu.Lock()
			oldMode := s.cfg.PlayMode
			s.cfg.PlayMode = req.Mode
			s.qm.SwitchMode(oldMode, req.Mode)
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.saveQueueAsync()
			s.broadcastFullSnapshot()
		}
	case "quality":
		if req.Quality != "" {
			s.mu.Lock()
			s.cfg.Quality = req.Quality
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "play_queue":
		if len(req.Queue) > 0 {
			s.mu.Lock()
			startIdx := s.qm.Set(req.Queue, req.Index, req.RandomStart || req.Index < 0, s.cfg.PlayMode)
			s.mu.Unlock()
			if startIdx >= 0 {
				s.playAtIndex(startIdx)
			}
		}
	case "play_index":
		s.playAtIndex(req.Index)
	case "play_orig_index":
		s.mu.Lock()
		resolved, ok := s.qm.ResolveOrigIndex(req.OrigIndex, s.cfg.PlayMode)
		s.mu.Unlock()
		if ok {
			s.playAtIndex(resolved)
		}
	case "play_next":
		if req.Track != nil && req.Track.ID > 0 {
			tr := *req.Track
			tr.Liked = s.ncm.IsLiked(tr.ID)
			s.mu.Lock()
			needPlay, idx := s.qm.PlayNext(tr, s.cfg.PlayMode)
			s.mu.Unlock()
			if needPlay {
				s.playAtIndex(idx)
			} else {
				s.saveQueueAsync()
				s.broadcastFullSnapshot()
			}
		}
	case "remove_queue_index":
		s.removeQueueIndex(req.Index)
	case "clear_queue":
		s.clearQueue()
	case "like":
		if req.TrackID > 0 {
			like := !s.ncm.IsLiked(req.TrackID)
			if req.Liked != nil {
				like = *req.Liked
			}
			if err := s.ncm.SetLike(req.TrackID, like); err != nil {
				return err
			}
			s.mu.Lock()
			s.likeVer++
			s.mu.Unlock()
			s.refreshQueueLikeFlags()
			return nil
		}
		return s.toggleLikeCurrent()
	case "lyric_enabled":
		if req.Enabled != nil {
			s.mu.Lock()
			s.cfg.Lyric.Enabled = *req.Enabled
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			if s.winMgr != nil {
				s.winMgr.ApplyConfig(cfg)
			}
			s.broadcastSnapshot()
		} else {
			s.toggleLyricEnabled()
		}
	case "lyric_lock":
		if req.Locked != nil {
			s.mu.Lock()
			s.cfg.Lyric.Locked = *req.Locked
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			if s.winMgr != nil {
				s.winMgr.ApplyConfig(cfg)
			}
			s.broadcastSnapshot()
		} else {
			s.toggleLyricLock()
		}
	case "lyric_double_line":
		s.toggleDoubleLine()
	case "lyric_triple_click":
		s.toggleTripleClick()
	case "lyric_reset_top":
		s.resetTopEdge()
	case "lyric_offset":
		s.mu.Lock()
		if req.DeltaMs == 0 {
			s.cfg.Lyric.OffsetMs = 0
		} else {
			s.cfg.Lyric.OffsetMs += req.DeltaMs
		}
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		s.broadcastSnapshot()
	case "set_lyric_style":
		s.mu.Lock()
		if req.LyricWidth > 0 {
			s.cfg.Lyric.Width = req.LyricWidth
		}
		if req.LyricFontSize > 0 {
			s.cfg.Lyric.FontSize = req.LyricFontSize
		}
		if f := strings.TrimSpace(req.LyricFontFamily); f != "" {
			s.cfg.Lyric.FontFamily = f
		}
		if req.LyricFontWeight > 0 {
			s.cfg.Lyric.FontWeight = req.LyricFontWeight
		}
		if c := strings.TrimSpace(req.LyricHighlightColor); c != "" {
			s.cfg.Lyric.HighlightColor = c
		}
		if c := strings.TrimSpace(req.LyricNormalColor); c != "" {
			s.cfg.Lyric.NormalColor = c
		}
		if c := strings.TrimSpace(req.LyricSubColor); c != "" {
			s.cfg.Lyric.SubColor = c
		}
		if c := strings.TrimSpace(req.LyricOutlineColor); c != "" {
			s.cfg.Lyric.OutlineColor = c
		}
		config.NormalizeLyricConfig(&s.cfg.Lyric)
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		if s.winMgr != nil {
			s.winMgr.ApplyConfig(cfg)
		}
		s.broadcastSnapshot()
	case "set_theme":
		theme := strings.ToLower(strings.TrimSpace(req.Theme))
		if theme == "light" || theme == "dark" {
			s.mu.Lock()
			s.cfg.Theme = theme
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_hw_accel":
		if req.DisableHWAccel != nil {
			s.mu.Lock()
			s.cfg.DisableHWAccel = *req.DisableHWAccel
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_proxy_mode":
		mode := "direct"
		if strings.ToLower(strings.TrimSpace(req.ProxyMode)) == "system" {
			mode = "system"
		}
		s.mu.Lock()
		s.cfg.ProxyMode = mode
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		netease.ApplyProxyMode(mode)
		s.player.SetProxyMode(mode)
		s.broadcastSnapshot()
	case "set_cache_config":
		s.mu.Lock()
		nextCfg := s.cfg
		s.mu.Unlock()
		if strings.TrimSpace(req.CacheDir) != "" {
			nextCfg.CacheDir = req.CacheDir
		}
		if req.CacheMaxMB != nil {
			nextCfg.CacheMaxMB = *req.CacheMaxMB
		}
		config.NormalizeCacheConfig(&nextCfg)
		if err := s.player.ConfigureCache(nextCfg.CacheDir, nextCfg.CacheMaxMB, s.broadcastSnapshot); err != nil {
			return err
		}
		s.mu.Lock()
		s.cfg.CacheDir = nextCfg.CacheDir
		s.cfg.CacheMaxMB = nextCfg.CacheMaxMB
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		s.broadcastSnapshot()
	case "clear_cache":
		if err := s.player.ClearCache(); err != nil {
			return err
		}
		s.broadcastSnapshot()
	case "open_cache_dir":
		s.mu.RLock()
		dir := s.cfg.CacheDir
		s.mu.RUnlock()
		if err := win32.OpenFolder(dir); err != nil {
			return err
		}
	case "set_hotkey":
		if req.Hotkey == nil || req.HotkeyAction == "" {
			return fmt.Errorf("missing hotkey_action or hotkey")
		}
		s.mu.Lock()
		switch req.HotkeyAction {
		case "toggle_play":
			s.cfg.Hotkeys.TogglePlay = *req.Hotkey
		case "next_track":
			s.cfg.Hotkeys.NextTrack = *req.Hotkey
		case "prev_track":
			s.cfg.Hotkeys.PrevTrack = *req.Hotkey
		case "like_track":
			s.cfg.Hotkeys.LikeTrack = *req.Hotkey
		case "toggle_lyric_lock":
			s.cfg.Hotkeys.ToggleLyricLock = *req.Hotkey
		default:
			s.mu.Unlock()
			return fmt.Errorf("unknown hotkey_action %q", req.HotkeyAction)
		}
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		if s.winMgr != nil {
			s.winMgr.ApplyConfig(cfg)
		}
		s.broadcastSnapshot()
	case "open_ui":
		s.openUI()
	case "quit":
		s.shutdown()
	}
	return nil
}

func (s *coreService) removeQueueIndex(idx int) {
	_, _, wasPlaying := s.player.PositionMs()

	s.mu.Lock()
	mode := s.cfg.PlayMode
	wasCurrent, nextIdx, empty := s.qm.RemoveActiveIndex(idx, mode)
	if empty {
		s.current = nil
		s.lyrics = nil
		s.statusNote = ""
		s.mu.Unlock()
		s.player.Stop()
		s.saveQueueAsync()
		s.syncSMTCTrack(nil)
		s.broadcastFullSnapshot()
		return
	}

	if wasCurrent {
		if wasPlaying {
			s.mu.Unlock()
			s.playAtIndex(nextIdx)
			return
		}
		tr, _ := s.qm.Current(mode)
		if tr != nil {
			tr.Liked = s.ncm.IsLiked(tr.ID)
		}
		s.current = tr
		s.lyrics = nil
		s.statusNote = ""
		s.mu.Unlock()
		s.player.Stop()
		s.saveQueueAsync()
		s.syncSMTCTrack(tr)
		s.broadcastFullSnapshot()
		return
	}

	s.mu.Unlock()
	s.saveQueueAsync()
	s.broadcastFullSnapshot()
}

func (s *coreService) clearQueue() {
	s.mu.Lock()
	s.qm.Clear()
	s.current = nil
	s.lyrics = nil
	s.statusNote = ""
	s.mu.Unlock()
	s.player.Stop()
	s.saveQueueAsync()
	s.syncSMTCTrack(nil)
	s.broadcastFullSnapshot()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, snap protocol.PlayerSnapshot) {
	data, err := json.Marshal(snap)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
	flusher.Flush()
}
