package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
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

	user             *protocol.UserProfile
	qm               playbackQueue
	queueVer         uint64
	current          *protocol.Track
	playSource       *protocol.PlaySource
	endedAtQueueTail bool
	resumePosMs      int64
	lyrics           []protocol.LyricLine
	lyricsVer        uint64
	statusNote       string
	likeVer          uint64
	miniMode         bool
	openRoute        string
	openRouteSeq     uint64
	cachedQueueVer   uint64
	cachedMiniQueue  []win32.MiniTrackItem

	audioMu         sync.RWMutex
	audioDevices    []protocol.AudioDevice
	sysVolPct       int
	sysMuted        bool
	spatialActive   bool
	lastAudioPoll   time.Time
	audioRefreshing atomic.Bool

	subMu       sync.Mutex
	subscribers map[chan protocol.PlayerSnapshot]struct{}

	uiMu             sync.Mutex
	uiPid            int
	uiStartedAt      time.Time
	uiOpening        bool
	hotkeySuspendGen uint64
	silentAdmin      bool
	autoStartActual  bool

	onOpenUI      func(route string)
	onCloseUI     func()
	onOverlayPush func(win32.OverlayState)
	onShellPush   func(win32.ShellState)

	saveQueueOnce sync.Once
	saveQueueCh   chan struct{}
	saveQueueDone chan struct{}
}

type coreFlags struct {
	elevatedRelaunch bool
	waitPID          int
	dataDir          string
	reopenUI         bool
	setupTask        bool
	removeTask       bool
	fromTask         bool
	autoStartLaunch  bool
	taskAutoStart    bool
	userSID          string
}

func parseCoreFlags(args []string) coreFlags {
	var out coreFlags
	fs := flag.NewFlagSet("musicfox-core", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&out.elevatedRelaunch, "elevated-relaunch", false, "")
	fs.IntVar(&out.waitPID, "wait-pid", 0, "")
	fs.StringVar(&out.dataDir, "data-dir", "", "")
	fs.BoolVar(&out.reopenUI, "reopen-ui", false, "")
	fs.BoolVar(&out.setupTask, "setup-task", false, "")
	fs.BoolVar(&out.removeTask, "remove-task", false, "")
	fs.BoolVar(&out.fromTask, "from-task", false, "")
	fs.BoolVar(&out.autoStartLaunch, "autostart", false, "")
	fs.BoolVar(&out.taskAutoStart, "auto-start", false, "")
	fs.StringVar(&out.userSID, "user-sid", "", "")
	_ = fs.Parse(args)
	out.dataDir = strings.TrimSpace(out.dataDir)
	out.userSID = strings.TrimSpace(out.userSID)
	return out
}

func focusExistingUI() {
	win32.AllowForeground()
	if win32.FocusWindowByTitle("MusicFox") {
		return
	}
	if c, err := protocol.NewClientFromDaemonFile(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		_ = c.Control(ctx, protocol.ControlRequest{Action: "open_ui"})
		cancel()
	}
}

type persistedQueue struct {
	Queue      []protocol.Track     `json:"queue"`
	OrigQueue  []protocol.Track     `json:"orig_queue,omitempty"`
	Index      int                  `json:"index"`
	Source     *protocol.PlaySource `json:"source,omitempty"`
	PositionMs int64                `json:"position_ms,omitempty"`
	TrackID    int64                `json:"track_id,omitempty"`
}

func main() {
	win32.EnableDPIAwareness()
	win32.SetAppUserModelID(win32.AppUserModelID)

	flags := parseCoreFlags(os.Args[1:])
	if flags.dataDir != "" {
		_ = os.Setenv("MUSICFOX_DATA_DIR", flags.dataDir)
	}

	if flags.removeTask {
		if err := win32.UnregisterSilentElevationTask(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if flags.setupTask {
		coreExe, exeErr := os.Executable()
		if exeErr != nil {
			if !flags.elevatedRelaunch {
				os.Exit(1)
			}
		} else if regErr := win32.RegisterSilentElevationTask(coreExe, flags.userSID, flags.taskAutoStart); regErr != nil {
			if !flags.elevatedRelaunch {
				os.Exit(1)
			}
		} else if flags.taskAutoStart {
			_ = win32.SetRegistryAutoStart(false, "")
		}
		if !flags.elevatedRelaunch {
			os.Exit(0)
		}
	}

	if flags.elevatedRelaunch {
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
		if oldPID > 0 && oldPID != os.Getpid() && oldPID != flags.waitPID {
			win32.WaitPIDExit(oldPID, 5*time.Second)
		}
	}
	if flags.waitPID > 0 && flags.waitPID != os.Getpid() {
		win32.WaitPIDExit(flags.waitPID, 5*time.Second)
	}

	dataDir, err := config.DataDir()
	if err != nil {
		os.Exit(1)
	}
	releaseMutex, alreadyExists, err := acquireCoreSingletonMutex(dataDir)
	if err != nil {
		os.Exit(1)
	}
	if alreadyExists {
		if flags.reopenUI {
			focusExistingUI()
		}
		return
	}
	defer releaseMutex()

	debug.SetGCPercent(800)
	debug.SetMemoryLimit(192 << 20) // 192 MiB soft memory ceiling without frequent background GC cycles

	jar, err := config.NewPersistentCookieJar()
	if err != nil {
		os.Exit(1)
	}
	cfg := config.LoadConfig()
	config.NormalizeCacheConfig(&cfg)
	netease.ApplyProxyMode(cfg.ProxyMode)
	ncm := netease.NewClient(jar)

	svc := &coreService{
		cfg:         cfg,
		ncm:         ncm,
		token:       config.NewToken(),
		quitCh:      make(chan struct{}),
		subscribers: make(map[chan protocol.PlayerSnapshot]struct{}),
		qm:          playbackQueue{activeIdx: -1},
		queueVer:    1,
		sysVolPct:   -1,
	}
	svc.player = player.NewEngine(cfg.Volume, svc.onTrackEnded)
	svc.player.SetLoudnessNormalization(cfg.LoudnessNorm)
	svc.player.SetOnStreamError(svc.onStreamError)
	svc.player.SetOnDownloadComplete(svc.triggerPrefetchNext)
	svc.player.SetProxyMode(cfg.ProxyMode)
	_ = svc.player.SetOutputConfig(cfg.AudioDeviceID, cfg.AudioEnhancements)

	svc.initCacheDir(&cfg)
	svc.syncStartupStatus()

	go func() {
		targetExe := resolveIdentityExe()
		win32.EnsureAppIdentity(win32.AppUserModelID, "MusicFox", targetExe, targetExe)
	}()
	go svc.refreshAudioEnv()

	svc.loadSavedQueue()
	svc.smtcCtrl = smtc.New(smtc.Callbacks{
		OnPlay: svc.playOrResume,
		OnPause: func() {
			svc.player.Pause()
			svc.saveQueueAsync()
			svc.broadcastSnapshot()
		},
		OnNext: func() { svc.stepTrack(1) },
		OnPrev: func() { svc.stepTrack(-1) },
	})
	svc.mu.RLock()
	initCur := svc.current
	initPosMs := svc.resumePosMs
	svc.mu.RUnlock()
	if initCur != nil {
		svc.syncSMTCTrack(initCur)
		svc.smtcCtrl.UpdatePlayback(false, initPosMs, initCur.DurationMs)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(1)
	}
	svc.addr = ln.Addr().String()
	svc.server = &http.Server{
		Handler:           svc.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	if err := config.SaveDaemonInfo(config.DaemonInfo{
		Addr:  svc.addr,
		Token: svc.token,
		PID:   os.Getpid(),
	}); err != nil {
		os.Exit(1)
	}

	mgr, err := win32.StartManager(cfg, svc.win32Callbacks())
	if err != nil {
		config.RemoveDaemonInfoIfPID(os.Getpid())
		os.Exit(1)
	}
	svc.winMgr = mgr
	_, initOv := svc.buildSnapshotAndOverlay(true)
	svc.pushOverlayState(initOv)
	svc.pushShellState()

	go func() {
		_ = svc.server.Serve(ln)
	}()
	go svc.tickerLoop()
	shouldOpenUI := flags.reopenUI || ((flags.autoStartLaunch || (flags.fromTask && svc.isAutoStartEnabled())) && svc.isAutoStartOpenUI())
	if shouldOpenUI {
		go svc.openUI()
	}

	if ncm.HasLoginCookie() {
		go func() {
			if prof, err := svc.ncm.AccountInfo(); err == nil && prof != nil {
				svc.mu.Lock()
				svc.user = prof
				svc.mu.Unlock()
				svc.broadcastSnapshot()
				if err := svc.ncm.RefreshLikes(prof.UserID); err == nil {
					svc.mu.Lock()
					svc.likeVer++
					svc.mu.Unlock()
				}
				svc.refreshQueueLikeFlags()
			}
		}()
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		svc.shutdown()
	}()

	<-svc.quitCh
	svc.cleanup()
}

func (s *coreService) cleanup() {
	s.capturePositionBeforeClose()
	snap := s.buildSnapshot(true)
	snap.Quitting = true
	s.broadcast(snap)
	time.Sleep(80 * time.Millisecond)

	if s.winMgr != nil {
		s.winMgr.Close()
	}
	config.RemoveDaemonInfoIfPID(os.Getpid())
	_ = win32.CloseWindowByTitle("MusicFox")

	if s.smtcCtrl != nil {
		s.smtcCtrl.Close()
	}
	s.player.Close()
	s.flushQueueSave()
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

func (s *coreService) effectivePositionMs() (posMs, durMs int64, playing bool) {
	if s.player != nil {
		posMs, durMs, playing = s.player.PositionMs()
		if s.player.HasLoadedTrack() {
			s.mu.RLock()
			if durMs <= 0 && s.current != nil {
				durMs = s.current.DurationMs
			}
			s.mu.RUnlock()
			return posMs, durMs, playing
		}
	}
	s.mu.RLock()
	if s.current != nil {
		if s.resumePosMs > 0 {
			posMs = s.resumePosMs
		}
		if durMs <= 0 {
			durMs = s.current.DurationMs
		}
	}
	s.mu.RUnlock()
	return posMs, durMs, false
}

func (s *coreService) capturePositionBeforeClose() {
	if s.player != nil {
		s.player.Pause()
	}
	posMs, _, _ := s.effectivePositionMs()
	s.mu.Lock()
	if s.current != nil {
		if s.current.DurationMs > 0 && posMs >= s.current.DurationMs {
			posMs = max(0, s.current.DurationMs-1000)
		}
		s.resumePosMs = posMs
	} else {
		s.resumePosMs = 0
	}
	s.mu.Unlock()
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
	var curID int64
	s.mu.Lock()
	s.qm.LoadPersisted(saved.OrigQueue, saved.Queue, saved.Index, s.cfg.PlayMode)
	s.playSource = clonePlaySource(saved.Source)
	s.resumePosMs = 0
	if cur, _ := s.qm.Current(s.cfg.PlayMode); cur != nil {
		s.current = cur
		curID = cur.ID
		if saved.PositionMs > 0 && (saved.TrackID == 0 || saved.TrackID == cur.ID) {
			pos := saved.PositionMs
			if cur.DurationMs > 0 && pos >= cur.DurationMs {
				pos = max(0, cur.DurationMs-1000)
			}
			s.resumePosMs = pos
		}
	}
	s.queueVer++
	s.mu.Unlock()
	if curID > 0 {
		s.fetchLyricsAsync(curID)
	}
}

func clonePlaySource(src *protocol.PlaySource) *protocol.PlaySource {
	if src == nil || strings.TrimSpace(src.Kind) == "" {
		return nil
	}
	cp := *src
	return &cp
}

func (s *coreService) ensureQueueWriter() {
	s.saveQueueOnce.Do(func() {
		s.saveQueueCh = make(chan struct{}, 1)
		s.saveQueueDone = make(chan struct{})
		go s.queueWriterLoop()
	})
}

func (s *coreService) queueWriterLoop() {
	defer close(s.saveQueueDone)
	for {
		select {
		case <-s.quitCh:
			return
		case <-s.saveQueueCh:
			s.writeQueueSnapshot()
		}
	}
}

func (s *coreService) writeQueueSnapshot() {
	dir, err := config.DataDir()
	if err != nil {
		return
	}
	posMs, _, _ := s.effectivePositionMs()
	s.mu.RLock()
	mode := s.cfg.PlayMode
	var qTracks []protocol.Track
	if mode == "shuffle" {
		qTracks = cloneTracks(s.qm.Active(mode))
	} else {
		qTracks = cloneTracks(s.qm.Shuffled())
	}
	orig := cloneTracks(s.qm.Orig())
	idx := s.qm.ActiveIndex(mode)
	src := clonePlaySource(s.playSource)
	var curID int64
	if s.current != nil {
		curID = s.current.ID
	}
	s.mu.RUnlock()

	_ = config.WriteJSONAtomic(filepath.Join(dir, "queue.json"), persistedQueue{
		Queue:      qTracks,
		OrigQueue:  orig,
		Index:      idx,
		Source:     src,
		PositionMs: posMs,
		TrackID:    curID,
	})
}

func (s *coreService) saveQueueAsync() {
	s.ensureQueueWriter()
	select {
	case s.saveQueueCh <- struct{}{}:
	default:
	}
}

func (s *coreService) flushQueueSave() {
	if s.saveQueueDone != nil {
		<-s.saveQueueDone
	}
	s.writeQueueSnapshot()
}

func (s *coreService) refreshQueueLikeFlags() {
	s.mu.Lock()
	s.qm.UpdateLikes(s.ncm.IsLiked)
	if s.current != nil {
		cur := *s.current
		cur.Liked = s.ncm.IsLiked(cur.ID)
		s.current = &cur
	}
	s.queueVer++
	s.mu.Unlock()
	s.broadcastFullSnapshot()
}

func resolveIdentityExe() string {
	exeDir := config.ExeDir()
	if exeDir != "" {
		launcher := filepath.Join(exeDir, "MusicFox.exe")
		if _, err := os.Stat(launcher); err == nil {
			return launcher
		}
	}
	if exe, err := os.Executable(); err == nil {
		return exe
	}
	return ""
}

func (s *coreService) initCacheDir(cfg *config.Config) {
	if err := os.MkdirAll(cfg.CacheDir, 0o755); err != nil {
		cfg.CacheDir = config.DefaultCacheDir()
		_ = os.MkdirAll(cfg.CacheDir, 0o755)
		_ = config.SaveConfig(*cfg)
	}
	s.mu.Lock()
	s.cfg = *cfg
	s.mu.Unlock()
	onCacheChanged := func() { go s.broadcastSnapshot() }
	if err := s.player.ConfigureCache(cfg.CacheDir, cfg.CacheMaxMB, onCacheChanged); err != nil {
		cfg.CacheDir = config.DefaultCacheDir()
		_ = os.MkdirAll(cfg.CacheDir, 0o755)
		s.mu.Lock()
		s.cfg = *cfg
		s.mu.Unlock()
		if cfgErr := s.player.ConfigureCache(cfg.CacheDir, cfg.CacheMaxMB, onCacheChanged); cfgErr == nil {
			_ = config.SaveConfig(*cfg)
		}
	}
}

func (s *coreService) hasSubscribers() bool {
	s.subMu.Lock()
	n := len(s.subscribers)
	s.subMu.Unlock()
	return n > 0
}

func (s *coreService) refreshAudioEnv() (protocol.AudioEnvStatus, bool) {
	s.mu.RLock()
	selID := s.cfg.AudioDeviceID
	s.mu.RUnlock()

	rawDevs, volPct, muted, spatial := win32.QueryAudioEnv(selID)
	devs := make([]protocol.AudioDevice, 0, len(rawDevs))
	for _, d := range rawDevs {
		devs = append(devs, protocol.AudioDevice{
			ID:        d.ID,
			Name:      d.Name,
			IsDefault: d.IsDefault,
		})
	}
	activeID := selID
	if s.player != nil {
		if a := s.player.ActiveDeviceID(); a != "" {
			activeID = a
		}
	}

	s.audioMu.Lock()
	changed := s.sysVolPct != volPct || s.sysMuted != muted || s.spatialActive != spatial
	s.audioDevices = devs
	s.sysVolPct = volPct
	s.sysMuted = muted
	s.spatialActive = spatial
	s.lastAudioPoll = time.Now()
	s.audioMu.Unlock()

	return protocol.AudioEnvStatus{
		Devices:             devs,
		ActiveDeviceID:      activeID,
		SystemVolumePercent: volPct,
		SystemMuted:         muted,
		SpatialAudioActive:  spatial,
	}, changed
}

func (s *coreService) maybePollAudioEnv() {
	if !s.hasSubscribers() {
		return
	}
	s.audioMu.RLock()
	due := time.Since(s.lastAudioPoll) >= 5*time.Second
	s.audioMu.RUnlock()
	if !due || !s.audioRefreshing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.audioRefreshing.Store(false)
		if _, changed := s.refreshAudioEnv(); changed && s.hasSubscribers() {
			s.broadcastSnapshot()
		}
	}()
}

func (s *coreService) tickerLoop() {
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()

	wasPlaying := false
	idleTicks := 0
	playTick := 0
	lastBroadcastLine := -2
	for {
		select {
		case <-s.quitCh:
			return
		case <-ticker.C:
			s.maybePollAudioEnv()
			playing := s.player.IsPlaying()
			if !playing {
				if wasPlaying {
					wasPlaying = false
					idleTicks = 0
					playTick = 0
					lastBroadcastLine = -2
					s.broadcastSnapshot()
					continue
				}
				idleTicks++
				if idleTicks >= 150 { // ~6s lightweight SSE keepalive while paused/idle
					idleTicks = 0
					if s.hasSubscribers() {
						s.broadcast(s.buildSnapshot(true))
					}
				}
				continue
			}

			wasPlaying = true
			idleTicks = 0
			lastBroadcastLine = s.tickPlaying(playTick, lastBroadcastLine)
			playTick++
			if playTick%250 == 0 {
				s.saveQueueAsync()
			}
		}
	}
}

func (s *coreService) tickPlaying(tick, lastLine int) int {
	hasSubs := s.hasSubscribers()
	if !hasSubs {
		s.mu.RLock()
		needOverlay := s.cfg.Lyric.Enabled || s.miniMode
		s.mu.RUnlock()
		if !needOverlay {
			if tick%25 == 0 {
				posMs, durMs, playing := s.effectivePositionMs()
				if s.smtcCtrl != nil {
					s.smtcCtrl.UpdatePlayback(playing, posMs, durMs)
				}
			}
			return -1
		}
		posMs, durMs, playing := s.effectivePositionMs()
		s.mu.RLock()
		ov, activeLine, _ := s.computeOverlayStateLocked(posMs, playing)
		s.mu.RUnlock()
		s.pushOverlayState(ov)
		if s.smtcCtrl != nil {
			s.smtcCtrl.UpdatePlayback(playing, posMs, durMs)
		}
		return activeLine
	}

	posMs, durMs, playing := s.effectivePositionMs()
	s.mu.RLock()
	needOverlay := s.cfg.Lyric.Enabled || s.miniMode
	ov, activeLine, hasYRC := s.computeOverlayStateLocked(posMs, playing)
	s.mu.RUnlock()

	if hasYRC || activeLine != lastLine || tick%5 == 0 {
		s.broadcastSnapshot()
		return activeLine
	}
	if needOverlay {
		s.pushOverlayState(ov)
	}
	if s.smtcCtrl != nil {
		s.smtcCtrl.UpdatePlayback(playing, posMs, durMs)
	}
	return lastLine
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

func (s *coreService) pushOverlayState(ov win32.OverlayState) {
	if s.onOverlayPush != nil {
		s.onOverlayPush(ov)
	}
	if s.winMgr == nil {
		return
	}
	s.winMgr.UpdateLyric(ov)
}

func (s *coreService) buildShellState() win32.ShellState {
	_, _, playing := s.effectivePositionMs()
	var vol float64
	if s.player != nil {
		vol = s.player.Volume()
	}

	s.mu.RLock()
	if s.cachedQueueVer == s.queueVer {
		st := s.buildShellStateLocked(playing, vol)
		s.mu.RUnlock()
		return st
	}
	s.mu.RUnlock()

	s.mu.Lock()
	if s.cachedQueueVer != s.queueVer {
		act := s.qm.Active(s.cfg.PlayMode)
		if len(act) == 0 {
			s.cachedMiniQueue = nil
		} else {
			items := make([]win32.MiniTrackItem, len(act))
			for i, tr := range act {
				items[i] = win32.MiniTrackItem{
					ID:     tr.ID,
					Name:   tr.Name,
					Artist: tr.Artist,
				}
			}
			s.cachedMiniQueue = items
		}
		s.cachedQueueVer = s.queueVer
	}
	st := s.buildShellStateLocked(playing, vol)
	s.mu.Unlock()
	return st
}

func (s *coreService) buildShellStateLocked(playing bool, vol float64) win32.ShellState {
	var trackID int64
	var trackName, artist, picURL string
	var liked bool
	if s.current != nil {
		trackID = s.current.ID
		trackName = s.current.Name
		artist = s.current.Artist
		picURL = s.current.PicURL
		if s.ncm != nil {
			liked = s.ncm.IsLiked(s.current.ID)
		} else {
			liked = s.current.Liked
		}
	}
	return win32.ShellState{
		TrackID:    trackID,
		TrackName:  trackName,
		Artist:     artist,
		PicURL:     picURL,
		Liked:      liked,
		Playing:    playing,
		Volume:     vol,
		PlayMode:   s.cfg.PlayMode,
		MiniMode:   s.miniMode,
		Queue:      s.cachedMiniQueue,
		QueueIndex: s.qm.ActiveIndex(s.cfg.PlayMode),
	}
}

func (s *coreService) pushShellState() {
	if s.winMgr == nil && s.onShellPush == nil {
		return
	}
	st := s.buildShellState()
	if s.onShellPush != nil {
		s.onShellPush(st)
	}
	if s.winMgr != nil {
		s.winMgr.UpdateShellState(st)
	}
}

func (s *coreService) buildSnapshot(lite bool) protocol.PlayerSnapshot {
	snap, _ := s.buildSnapshotAndOverlay(lite)
	return snap
}

func (s *coreService) computeOverlayStateLocked(posMs int64, playing bool) (ov win32.OverlayState, activeLine int, hasYRC bool) {
	activeLine, sweep := lyric.ComputeProgress(s.lyrics, posMs+s.cfg.Lyric.OffsetMs)
	if activeLine >= 0 && activeLine < len(s.lyrics) && len(s.lyrics[activeLine].Words) > 0 {
		hasYRC = true
	}

	var line1, line2 string
	if activeLine >= 0 && activeLine < len(s.lyrics) {
		cur := s.lyrics[activeLine]
		line1 = cur.Text
		if s.cfg.Lyric.DoubleLine {
			if cur.Translation != "" {
				line2 = cur.Translation
			} else if activeLine+1 < len(s.lyrics) {
				line2 = s.lyrics[activeLine+1].Text
			}
		}
	} else if s.current != nil && len(s.lyrics) == 0 {
		line1 = s.current.Name
		if s.cfg.Lyric.DoubleLine {
			line2 = s.current.Artist
		}
	}

	ov = win32.OverlayState{
		Line1:      line1,
		Line2:      line2,
		SweepRatio: sweep,
		Locked:     s.cfg.Lyric.Locked,
		DoubleLine: s.cfg.Lyric.DoubleLine,
		Playing:    playing,
	}
	return ov, activeLine, hasYRC
}

func (s *coreService) buildSnapshotAndOverlay(lite bool) (protocol.PlayerSnapshot, win32.OverlayState) {
	posMs, durMs, playing := s.effectivePositionMs()

	s.mu.RLock()
	defer s.mu.RUnlock()

	ov, activeLine, _ := s.computeOverlayStateLocked(posMs, playing)
	sweep := ov.SweepRatio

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

	s.audioMu.RLock()
	sysVolPct := s.sysVolPct
	sysMuted := s.sysMuted
	spatialActive := s.spatialActive
	s.audioMu.RUnlock()

	actIdx := s.qm.ActiveIndex(s.cfg.PlayMode)
	origIdx := s.qm.OrigIndexFor(curCopy, s.cfg.PlayMode)
	cacheStats := s.player.CacheStats()
	snap := protocol.PlayerSnapshot{
		Playing:             playing,
		PositionMs:          posMs,
		DurationMs:          durMs,
		Volume:              s.player.Volume(),
		PlayMode:            s.cfg.PlayMode,
		Quality:             s.cfg.Quality,
		Current:             curCopy,
		QueueIndex:          actIdx,
		OrigQueueIndex:      origIdx,
		QueueVer:            s.queueVer,
		LyricsVer:           s.lyricsVer,
		ActiveLine:          activeLine,
		WordProgress:        sweep,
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
		LyricOutlineEnabled: s.cfg.Lyric.OutlineEnabled,
		LyricOutlineWidth:   s.cfg.Lyric.OutlineWidth,
		DoubleLine:          s.cfg.Lyric.DoubleLine,
		TripleClick:         s.cfg.Lyric.TripleClickControl,
		OffsetMs:            s.cfg.Lyric.OffsetMs,
		Theme:               s.cfg.Theme,
		AccentColor:         s.cfg.AccentColor,
		DisableHWAccel:      s.cfg.DisableHWAccel,
		ProxyMode:           s.cfg.ProxyMode,
		UIFontFamily:        s.cfg.UIFontFamily,
		UIFontWeight:        s.cfg.UIFontWeight,
		UIFontSize:          s.cfg.UIFontSize,
		NPLyricFontFamily:   s.cfg.NPLyricFontFamily,
		NPLyricFontWeight:   s.cfg.NPLyricFontWeight,
		NPLyricFontSize:     s.cfg.NPLyricFontSize,
		LyricsBackground:    s.cfg.LyricsBackground,
		Source:              clonePlaySource(s.playSource),
		ShowClock:           s.cfg.ShowClock,
		AudioDeviceID:       s.cfg.AudioDeviceID,
		AudioEnhancements:   s.cfg.AudioEnhancements,
		LoudnessNorm:        s.cfg.LoudnessNorm,
		SystemVolumePercent: sysVolPct,
		SystemMuted:         sysMuted,
		SpatialAudioActive:  spatialActive,
		CacheDir:            s.cfg.CacheDir,
		CacheMaxMB:          s.cfg.CacheMaxMB,
		CacheUsedBytes:      cacheStats.UsedBytes,
		CacheFiles:          cacheStats.Files,
		Hotkeys:             s.cfg.Hotkeys,
		IsAdmin:             win32.IsElevated(),
		SilentAdmin:         s.silentAdmin,
		AutoStart:           s.autoStartActual,
		AutoStartOpenUI:     s.cfg.AutoStartOpenUI,
		MiniMode:            s.miniMode,
		OpenRoute:           s.openRoute,
		OpenRouteSeq:        s.openRouteSeq,
		StatusNote:          s.statusNote,
		User:                userCopy,
		LikeVer:             s.likeVer,
	}
	if !lite {
		if len(s.lyrics) > 0 {
			snap.Lyrics = append([]protocol.LyricLine(nil), s.lyrics...)
		}
		snap.Queue = cloneTracks(s.qm.Active(s.cfg.PlayMode))
		snap.OrigQueue = cloneTracks(s.qm.Orig())
	}
	return snap, ov
}

func (s *coreService) broadcastSnapshot() {
	snap, ov := s.buildSnapshotAndOverlay(true)
	s.pushOverlayState(ov)
	s.pushShellState()
	if s.smtcCtrl != nil {
		s.smtcCtrl.UpdatePlayback(snap.Playing, snap.PositionMs, snap.DurationMs)
	}
	s.broadcast(snap)
}

func (s *coreService) broadcastFullSnapshot() {
	snap, ov := s.buildSnapshotAndOverlay(false)
	s.pushOverlayState(ov)
	s.pushShellState()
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

func (s *coreService) fetchLyricsAsync(songID int64) {
	if songID <= 0 || s.ncm == nil {
		return
	}
	go func() {
		lines, err := s.ncm.Lyrics(songID)
		if err != nil {
			return
		}
		s.mu.Lock()
		updated := false
		if s.current != nil && s.current.ID == songID {
			s.lyrics = lines
			s.lyricsVer++
			updated = true
		}
		s.mu.Unlock()
		if updated {
			s.broadcastFullSnapshot()
		}
	}()
}

func (s *coreService) playAtIndex(idx int) {
	s.playAtIndexFrom(idx, 0)
}

func (s *coreService) playAtIndexFrom(idx int, startPosMs int64) {
	if startPosMs < 0 {
		startPosMs = 0
	}
	s.mu.Lock()
	act := s.qm.Active(s.cfg.PlayMode)
	if idx < 0 || idx >= len(act) {
		s.mu.Unlock()
		return
	}
	s.qm.activeIdx = idx
	s.endedAtQueueTail = false
	s.resumePosMs = 0
	tr := act[idx]
	tr.Liked = s.ncm.IsLiked(tr.ID)
	sameTrackWithLyrics := s.current != nil && s.current.ID == tr.ID && len(s.lyrics) > 0
	curCopy := tr
	s.current = &curCopy
	if !sameTrackWithLyrics {
		s.lyrics = nil
		s.lyricsVer++
	}
	s.statusNote = ""
	quality := s.cfg.Quality
	myGen := s.player.PreparePlayAt(tr.DurationMs, startPosMs)
	s.mu.Unlock()

	s.saveQueueAsync()
	s.syncSMTCTrack(&tr)
	s.broadcastFullSnapshot()

	if !sameTrackWithLyrics {
		s.fetchLyricsAsync(tr.ID)
	}

	go func(gen uint64, track protocol.Track, qual string, initPos int64) {
		err := s.player.PlayTrackWithGen(gen, track.ID, qual, track.DurationMs, func(ctx context.Context) (protocol.ResolvedStream, error) {
			return s.ncm.ResolveSongStream(ctx, track.ID, qual)
		})
		if err != nil {
			s.mu.Lock()
			if s.current != nil && s.current.ID == track.ID {
				s.statusNote = "播放失败: " + err.Error()
				if initPos > 0 && !s.player.HasLoadedTrack() {
					s.resumePosMs = initPos
				}
			}
			s.mu.Unlock()
		}
		s.broadcastSnapshot()
	}(myGen, tr, quality, startPosMs)
}

func (s *coreService) onStreamError(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	s.statusNote = "播放失败: " + err.Error()
	s.mu.Unlock()
	s.broadcastSnapshot()
}

func (s *coreService) triggerPrefetchNext() {
	s.mu.RLock()
	if s.current == nil || s.endedAtQueueTail {
		s.mu.RUnlock()
		return
	}
	nextTrack, ok := s.qm.PeekNext(s.cfg.PlayMode)
	qual := s.cfg.Quality
	s.mu.RUnlock()
	if !ok {
		s.player.CancelPrefetch()
		return
	}
	s.player.PrefetchTrack(nextTrack.ID, qual, nextTrack.DurationMs, func(ctx context.Context) (protocol.ResolvedStream, error) {
		return s.ncm.ResolveSongStream(ctx, nextTrack.ID, qual)
	})
}

func (s *coreService) hasLoadedTrackForPrefetch() bool {
	if s.player.IsPending() {
		return true
	}
	_, durMs, playing := s.player.PositionMs()
	return playing || durMs > 0
}

func (s *coreService) playOrResume() {
	s.mu.RLock()
	cur := s.current
	idx := s.qm.ActiveIndex(s.cfg.PlayMode)
	endedTail := s.endedAtQueueTail
	resumePos := s.resumePosMs
	actLen := len(s.qm.Active(s.cfg.PlayMode))
	s.mu.RUnlock()

	_, _, playing := s.player.PositionMs()
	if playing {
		return
	}
	if s.player.HasLoadedTrack() {
		s.player.Resume()
		s.broadcastSnapshot()
		return
	}
	if endedTail && actLen > 0 {
		s.playAtIndex(0)
		return
	}
	if cur != nil && idx >= 0 {
		s.playAtIndexFrom(idx, resumePos)
	}
}

func (s *coreService) togglePlay() {
	_, _, playing := s.player.PositionMs()
	if playing {
		s.player.Pause()
		s.saveQueueAsync()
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
	if !ok {
		s.endedAtQueueTail = true
		s.resumePosMs = 0
		s.mu.Unlock()
		s.player.Stop()
		s.saveQueueAsync()
		s.broadcastSnapshot()
		return
	}
	s.mu.Unlock()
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
	if s.cfg.Lyric.Enabled {
		// Turning lyrics ON always starts unlocked to prevent accidental passthrough confusion.
		s.cfg.Lyric.Locked = false
	}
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

func clampVolume(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func uiLaunchArgs(route string) []string {
	route = strings.TrimSpace(route)
	if route == "" {
		return nil
	}
	return []string{"--route=" + route}
}

func (s *coreService) win32Callbacks() win32.ActionCallbacks {
	return win32.ActionCallbacks{
		OnToggle:          s.togglePlay,
		OnNext:            func() { s.stepTrack(1) },
		OnPrev:            func() { s.stepTrack(-1) },
		OnLike:            func() { _ = s.toggleLikeCurrent() },
		OnToggleEnabled:   s.toggleLyricEnabled,
		OnToggleLock:      s.toggleLyricLock,
		OnToggleDouble:    s.toggleDoubleLine,
		OnToggleTriple:    s.toggleTripleClick,
		OnResetTopEdge:    s.resetTopEdge,
		OnOpenUI:          func() { s.exitMiniAndOpenUI("") },
		OnOpenSettings:    func() { s.exitMiniAndOpenUI("settings") },
		OnQuit:            s.shutdown,
		OnPositionSaved:   s.saveLyricPosition,
		OnSetVolume:       s.setVolume,
		OnSetPlayMode:     s.setPlayMode,
		OnSetMiniMode:     s.setMiniMode,
		OnCloseMiniToTray: s.closeMiniToTray,
		OnPlayQueueIndex:  s.playAtIndex,
		OnMiniPosSaved:    s.saveMiniPos,
	}
}

func (s *coreService) saveLyricPosition(x, y, width int, fontSize float32) {
	s.mu.Lock()
	s.cfg.Lyric.X = x
	s.cfg.Lyric.Y = y
	if width > 0 {
		s.cfg.Lyric.Width = width
	}
	s.cfg.Lyric.FontSize = fontSize
	config.NormalizeLyricConfig(&s.cfg.Lyric)
	c := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(c)
	s.broadcastSnapshot()
}

func (s *coreService) setVolume(v float64) {
	v = clampVolume(v)
	s.player.SetVolume(v)
	s.mu.Lock()
	s.cfg.Volume = s.player.Volume()
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(cfg)
	s.broadcastSnapshot()
}

func (s *coreService) setPlayMode(mode string) {
	norm := config.NormalizePlayMode(mode)
	s.mu.Lock()
	oldMode := s.cfg.PlayMode
	s.cfg.PlayMode = norm
	s.qm.SwitchMode(oldMode, norm)
	if oldMode != norm && (oldMode == "shuffle" || norm == "shuffle") {
		s.queueVer++
	}
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(cfg)
	s.saveQueueAsync()
	s.broadcastFullSnapshot()
	if s.hasLoadedTrackForPrefetch() {
		s.triggerPrefetchNext()
	}
}

func (s *coreService) setMiniMode(mini bool) {
	if !mini {
		s.exitMiniAndOpenUI("")
		return
	}
	s.mu.Lock()
	s.miniMode = true
	s.mu.Unlock()
	s.broadcastSnapshot()
	if s.onCloseUI != nil {
		s.onCloseUI()
	} else {
		_ = win32.CloseWindowByTitle("MusicFox")
	}
}

func (s *coreService) closeMiniToTray() {
	s.mu.Lock()
	s.miniMode = false
	s.mu.Unlock()
	s.broadcastSnapshot()
}

func (s *coreService) saveMiniPos(x, y int) {
	s.mu.Lock()
	s.cfg.MiniX = x
	s.cfg.MiniY = y
	c := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(c)
	if s.winMgr != nil {
		s.winMgr.ApplyConfig(c)
	}
	s.broadcastSnapshot()
}

func (s *coreService) exitMiniAndOpenUI(route string) {
	cleanRoute := strings.TrimSpace(route)
	s.mu.Lock()
	s.miniMode = false
	if cleanRoute != "" {
		s.openRoute = cleanRoute
		s.openRouteSeq++
	} else {
		s.openRoute = ""
	}
	s.mu.Unlock()

	s.broadcastSnapshot()
	if s.onOpenUI != nil {
		s.onOpenUI(cleanRoute)
		return
	}
	s.openUIWithRoute(cleanRoute)
}

func (s *coreService) openUI() {
	s.openUIWithRoute("")
}

func (s *coreService) openUIWithRoute(route string) {
	s.uiMu.Lock()
	if win32.FocusWindowByTitle("MusicFox") {
		s.uiMu.Unlock()
		return
	}
	if s.uiOpening || (s.uiPid != 0 && time.Since(s.uiStartedAt) < 2500*time.Millisecond) {
		s.uiMu.Unlock()
		return
	}

	exe, err := os.Executable()
	if err != nil {
		s.uiMu.Unlock()
		return
	}
	s.uiOpening = true
	uiPath := filepath.Join(filepath.Dir(exe), "musicfox-ui.exe")
	win32.AllowForeground()
	proc, err := win32.StartGUIProcess(uiPath, uiLaunchArgs(route)...)
	if err != nil {
		s.uiOpening = false
		s.uiMu.Unlock()
		return
	}
	pid := proc.Pid
	s.uiPid = pid
	s.uiStartedAt = time.Now()
	s.uiOpening = false
	s.uiMu.Unlock()

	go func(p *os.Process, pid int) {
		_, _ = p.Wait()
		s.uiMu.Lock()
		if s.uiPid == pid {
			s.uiPid = 0
		}
		s.uiMu.Unlock()
	}(proc, pid)
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	return json.NewDecoder(r.Body).Decode(dst)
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

	mux.HandleFunc("/api/audio/status", auth(func(w http.ResponseWriter, r *http.Request) {
		status, _ := s.refreshAudioEnv()
		writeJSON(w, http.StatusOK, status)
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

		writeSSE(w, flusher, s.buildSnapshot(false))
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
		if err := decodeJSONBody(w, r, &req); err != nil {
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
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		res, err := s.ncm.StartQRLogin()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/login/qr/check", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			UniKey string `json:"unikey"`
		}
		if err := decodeJSONBody(w, r, &body); err != nil {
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
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.player.CancelPrefetch()
		s.ncm.Logout()
		s.mu.Lock()
		s.user = nil
		s.likeVer++
		s.mu.Unlock()
		s.refreshQueueLikeFlags()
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
			s.refreshQueueLikeFlags()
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

	mux.HandleFunc("/api/playlist/detail", auth(func(w http.ResponseWriter, r *http.Request) {
		pid, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil || pid <= 0 {
			http.Error(w, "invalid playlist id", http.StatusBadRequest)
			return
		}
		detail, err := s.ncm.PlaylistDetail(pid)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, detail)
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
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.ManipulatePlaylistRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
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

	mux.HandleFunc("/api/artist/albums", auth(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid artist id", http.StatusBadRequest)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if limit <= 0 || limit > 100 {
			limit = 50
		}
		if offset < 0 {
			offset = 0
		}
		res, err := s.ncm.ArtistAlbums(id, limit, offset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/album/sublist", auth(func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		u := s.user
		s.mu.RUnlock()
		if (u == nil || u.UserID == 0) && !s.ncm.HasLoginCookie() {
			http.Error(w, "not logged in", http.StatusUnauthorized)
			return
		}
		res, err := s.ncm.SubscribedAlbums(100, 0)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/album/sub", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.SubRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.ncm.SubAlbum(req.ID, req.Subscribe); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/artist/sublist", auth(func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		u := s.user
		s.mu.RUnlock()
		if (u == nil || u.UserID == 0) && !s.ncm.HasLoginCookie() {
			http.Error(w, "not logged in", http.StatusUnauthorized)
			return
		}
		res, err := s.ncm.SubscribedArtists(100, 0)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/artist/sub", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.SubRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.ncm.SubArtist(req.ID, req.Subscribe); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/playlist/create", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.CreatePlaylistRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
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
		if err := decodeJSONBody(w, r, &req); err != nil {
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
		s.saveQueueAsync()
		s.broadcastSnapshot()
	case "toggle":
		s.togglePlay()
	case "next":
		s.stepTrack(1)
	case "prev":
		s.stepTrack(-1)
	case "seek":
		if s.player.HasLoadedTrack() {
			_ = s.player.SeekMs(req.Position)
			s.mu.Lock()
			s.resumePosMs = 0
			s.mu.Unlock()
		} else {
			pos := req.Position
			if pos < 0 {
				pos = 0
			}
			s.mu.Lock()
			if s.current != nil {
				if s.current.DurationMs > 0 && pos > s.current.DurationMs {
					pos = s.current.DurationMs
				}
				s.resumePosMs = pos
			}
			s.mu.Unlock()
		}
		s.saveQueueAsync()
		s.broadcastSnapshot()
	case "volume":
		s.setVolume(req.Volume)
	case "mode":
		reqMode := strings.ToLower(strings.TrimSpace(req.Mode))
		if reqMode == "loop" || reqMode == "list" || reqMode == "single" || reqMode == "shuffle" {
			s.setPlayMode(reqMode)
		}
	case "quality":
		if req.Quality != "" {
			s.mu.Lock()
			s.cfg.Quality = req.Quality
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
			if s.hasLoadedTrackForPrefetch() {
				s.triggerPrefetchNext()
			}
		}
	case "play_queue":
		if len(req.Queue) > 0 {
			s.mu.Lock()
			s.playSource = clonePlaySource(req.Source)
			s.endedAtQueueTail = false
			startIdx := s.qm.Set(req.Queue, req.Index, req.RandomStart || req.Index < 0, s.cfg.PlayMode)
			s.queueVer++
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
			s.queueVer++
			s.mu.Unlock()
			if needPlay {
				s.playAtIndex(idx)
			} else {
				s.saveQueueAsync()
				s.broadcastFullSnapshot()
				if s.hasLoadedTrackForPrefetch() {
					s.triggerPrefetchNext()
				}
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
			wasEnabled := s.cfg.Lyric.Enabled
			s.cfg.Lyric.Enabled = *req.Enabled
			if req.Locked != nil {
				s.cfg.Lyric.Locked = *req.Locked
			} else if *req.Enabled && !wasEnabled {
				s.cfg.Lyric.Locked = false
			}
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
		if req.LyricOutlineEnabled != nil {
			s.cfg.Lyric.OutlineEnabled = *req.LyricOutlineEnabled
		}
		if req.LyricOutlineWidth > 0 {
			s.cfg.Lyric.OutlineWidth = req.LyricOutlineWidth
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
		if theme == "system" || theme == "light" || theme == "dark" {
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
	case "set_accent_color":
		if req.AccentColor != nil {
			s.mu.Lock()
			s.cfg.AccentColor = config.NormalizeAccentColor(*req.AccentColor)
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_ui_font":
		if req.UIFontFamily != nil {
			s.mu.Lock()
			s.cfg.UIFontFamily = strings.TrimSpace(*req.UIFontFamily)
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_ui_typography":
		changed := false
		s.mu.Lock()
		if req.UIFontFamily != nil {
			s.cfg.UIFontFamily = strings.TrimSpace(*req.UIFontFamily)
			changed = true
		}
		if req.UIFontWeight != nil {
			s.cfg.UIFontWeight = config.NormalizeUIFontWeight(*req.UIFontWeight)
			changed = true
		}
		if req.UIFontSize != nil {
			s.cfg.UIFontSize = config.NormalizeUIFontSize(*req.UIFontSize)
			changed = true
		}
		cfg := s.cfg
		s.mu.Unlock()
		if changed {
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_np_lyric_style":
		changed := false
		s.mu.Lock()
		if req.NPLyricFontFamily != nil {
			s.cfg.NPLyricFontFamily = strings.TrimSpace(*req.NPLyricFontFamily)
			changed = true
		}
		if req.NPLyricFontWeight != nil {
			s.cfg.NPLyricFontWeight = config.NormalizeNPLyricFontWeight(*req.NPLyricFontWeight)
			changed = true
		}
		if req.NPLyricFontSize != nil {
			s.cfg.NPLyricFontSize = config.NormalizeNPLyricFontSize(*req.NPLyricFontSize)
			changed = true
		}
		if req.LyricsBackground != nil {
			s.cfg.LyricsBackground = config.NormalizeLyricsBackground(*req.LyricsBackground)
			changed = true
		}
		cfg := s.cfg
		s.mu.Unlock()
		if changed {
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_show_clock":
		if req.ShowClock != nil {
			s.mu.Lock()
			s.cfg.ShowClock = *req.ShowClock
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_audio_device":
		devID := strings.TrimSpace(req.AudioDeviceID)
		if devID == "" {
			devID = "default"
		}
		s.mu.RLock()
		enh := s.cfg.AudioEnhancements
		s.mu.RUnlock()
		if err := s.player.SetOutputConfig(devID, enh); err != nil {
			return err
		}
		s.mu.Lock()
		s.cfg.AudioDeviceID = devID
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		_, _ = s.refreshAudioEnv()
		s.broadcastSnapshot()
	case "set_audio_enhancements":
		if req.AudioEnhancements != nil {
			enh := *req.AudioEnhancements
			s.mu.RLock()
			devID := s.cfg.AudioDeviceID
			s.mu.RUnlock()
			if err := s.player.SetOutputConfig(devID, enh); err != nil {
				return err
			}
			s.mu.Lock()
			s.cfg.AudioEnhancements = enh
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			_, _ = s.refreshAudioEnv()
			s.broadcastSnapshot()
		}
	case "set_loudness_norm":
		if req.LoudnessNorm == nil {
			return fmt.Errorf("missing loudness_norm")
		}
		enabled := *req.LoudnessNorm
		s.mu.Lock()
		s.cfg.LoudnessNorm = enabled
		cfg := s.cfg
		s.mu.Unlock()
		s.player.SetLoudnessNormalization(enabled)
		_ = config.SaveConfig(cfg)
		s.broadcastSnapshot()
	case "enter_mini_mode":
		s.mu.Lock()
		s.miniMode = true
		s.mu.Unlock()
		s.broadcastSnapshot()
	case "exit_mini_mode":
		s.exitMiniAndOpenUI("")
	case "open_sound_settings":
		mode := req.Mode
		go func() {
			_ = win32.OpenSoundSettings(mode)
		}()
	case "set_cache_config":
		s.mu.Lock()
		nextCfg := s.cfg
		s.mu.Unlock()
		if trimmedDir := strings.TrimSpace(req.CacheDir); trimmedDir != "" {
			nextCfg.CacheDir = trimmedDir
		} else if req.CacheMaxMB == nil {
			nextCfg.CacheDir = ""
		}
		if req.CacheMaxMB != nil {
			nextCfg.CacheMaxMB = *req.CacheMaxMB
		}
		config.NormalizeCacheConfig(&nextCfg)
		if err := os.MkdirAll(nextCfg.CacheDir, 0o755); err != nil {
			return err
		}
		if err := s.player.ConfigureCache(nextCfg.CacheDir, nextCfg.CacheMaxMB, func() { go s.broadcastSnapshot() }); err != nil {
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
	case "suspend_hotkeys":
		susp := req.Enabled != nil && *req.Enabled
		s.mu.Lock()
		s.hotkeySuspendGen++
		gen := s.hotkeySuspendGen
		mgr := s.winMgr
		s.mu.Unlock()
		if mgr != nil {
			mgr.SetHotkeysSuspended(susp)
		}
		if susp {
			time.AfterFunc(60*time.Second, func() {
				s.mu.RLock()
				curGen := s.hotkeySuspendGen
				curMgr := s.winMgr
				s.mu.RUnlock()
				if curGen == gen && curMgr != nil {
					curMgr.SetHotkeysSuspended(false)
				}
			})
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
		case "toggle_lyric":
			s.cfg.Hotkeys.ToggleLyric = *req.Hotkey
		default:
			s.mu.Unlock()
			return fmt.Errorf("unknown hotkey_action %q", req.HotkeyAction)
		}
		clearConflictingHotkey(&s.cfg.Hotkeys, req.HotkeyAction, *req.Hotkey)
		s.hotkeySuspendGen++
		cfg := s.cfg
		mgr := s.winMgr
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		if mgr != nil {
			mgr.SetHotkeysSuspended(false)
			mgr.ApplyConfig(cfg)
		}
		s.broadcastSnapshot()
	case "set_auto_start":
		if req.AutoStart == nil {
			return fmt.Errorf("missing auto_start")
		}
		want := *req.AutoStart
		coreExe, err := os.Executable()
		if err != nil {
			return err
		}
		silentInstalled := win32.IsSilentElevationTaskInstalledFor(coreExe)
		if silentInstalled {
			if win32.IsElevated() {
				if err := win32.RegisterSilentElevationTask(coreExe, "", want); err != nil {
					return err
				}
			} else {
				if err := win32.RunSetupTaskElevated(coreExe, want); err != nil {
					if win32.IsUserCancelledError(err) {
						return fmt.Errorf("已取消 UAC 授权")
					}
					return err
				}
			}
			_ = win32.SetRegistryAutoStart(false, "")
		} else {
			if err := win32.SetRegistryAutoStart(want, coreExe); err != nil {
				return err
			}
		}
		s.mu.Lock()
		s.cfg.AutoStart = want
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		s.syncStartupStatus()
		s.broadcastSnapshot()
	case "set_auto_start_open_ui":
		if req.AutoStartOpenUI == nil {
			return fmt.Errorf("missing auto_start_open_ui")
		}
		s.mu.Lock()
		s.cfg.AutoStartOpenUI = *req.AutoStartOpenUI
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		s.broadcastSnapshot()
	case "set_silent_admin":
		if req.SilentAdmin == nil {
			return fmt.Errorf("missing silent_admin")
		}
		want := *req.SilentAdmin
		coreExe, err := os.Executable()
		if err != nil {
			return err
		}
		s.mu.RLock()
		wantAutoStart := s.autoStartActual || s.cfg.AutoStart
		s.mu.RUnlock()
		if want {
			if win32.IsElevated() {
				if err := win32.RegisterSilentElevationTask(coreExe, "", wantAutoStart); err != nil {
					return err
				}
				_ = win32.SetRegistryAutoStart(false, "")
				s.syncStartupStatus()
				s.broadcastSnapshot()
			} else {
				if err := win32.EnableSilentAdminAndRelaunch(wantAutoStart); err != nil {
					if win32.IsUserCancelledError(err) {
						return fmt.Errorf("已取消 UAC 授权")
					}
					return err
				}
			}
		} else {
			if win32.IsElevated() {
				if err := win32.UnregisterSilentElevationTask(); err != nil {
					return err
				}
			} else if win32.IsSilentElevationTaskInstalledFor(coreExe) {
				if err := win32.RunRemoveTaskElevated(coreExe); err != nil {
					if win32.IsUserCancelledError(err) {
						return fmt.Errorf("已取消 UAC 授权")
					}
					return err
				}
			}
			if wantAutoStart {
				_ = win32.SetRegistryAutoStart(true, coreExe)
			}
			s.syncStartupStatus()
			s.broadcastSnapshot()
		}
	case "restart_admin":
		if !win32.IsElevated() {
			if err := win32.RestartAsAdmin(); err != nil {
				if win32.IsUserCancelledError(err) {
					return fmt.Errorf("已取消 UAC 授权")
				}
				return err
			}
		}
	case "open_ui":
		s.exitMiniAndOpenUI("")
	case "quit":
		s.shutdown()
	}
	return nil
}

func (s *coreService) isAutoStartEnabled() bool {
	s.mu.RLock()
	enabled := s.autoStartActual
	s.mu.RUnlock()
	return enabled
}

func (s *coreService) isAutoStartOpenUI() bool {
	s.mu.RLock()
	openUI := s.cfg.AutoStartOpenUI
	s.mu.RUnlock()
	return openUI
}

func (s *coreService) syncStartupStatus() {
	coreExe, err := os.Executable()
	if err != nil || strings.TrimSpace(coreExe) == "" {
		return
	}
	st, qErr := win32.QuerySilentElevationTask()
	silentInstalled := qErr == nil && st.Exists && st.Enabled && st.RunHighest && st.HasEventTrigger && win32.SameExePath(st.Command, coreExe)
	regEnabled := win32.IsRegistryAutoStartEnabledFor(coreExe)

	s.mu.RLock()
	cfgAuto := s.cfg.AutoStart
	s.mu.RUnlock()

	actualAuto := regEnabled
	if silentInstalled {
		actualAuto = st.HasLogonTrigger
		if cfgAuto != st.HasLogonTrigger && win32.IsElevated() {
			if regErr := win32.RegisterSilentElevationTask(coreExe, "", cfgAuto); regErr == nil {
				actualAuto = cfgAuto
			}
		}
		if regEnabled {
			_ = win32.SetRegistryAutoStart(false, "")
		}
	}

	s.mu.Lock()
	changed := s.cfg.AutoStart != actualAuto
	s.silentAdmin = silentInstalled
	s.autoStartActual = actualAuto
	s.cfg.AutoStart = actualAuto
	cfg := s.cfg
	s.mu.Unlock()
	if changed {
		_ = config.SaveConfig(cfg)
	}
}

func clearConflictingHotkey(hk *config.HotkeysConfig, keepAction string, target config.HotkeyBinding) {
	if hk == nil || target.VK == 0 {
		return
	}
	slots := []struct {
		action string
		bind   *config.HotkeyBinding
	}{
		{"toggle_play", &hk.TogglePlay},
		{"next_track", &hk.NextTrack},
		{"prev_track", &hk.PrevTrack},
		{"like_track", &hk.LikeTrack},
		{"toggle_lyric_lock", &hk.ToggleLyricLock},
		{"toggle_lyric", &hk.ToggleLyric},
	}
	for _, slot := range slots {
		if slot.action != keepAction && slot.bind.VK == target.VK && slot.bind.Modifiers == target.Modifiers {
			*slot.bind = config.HotkeyBinding{}
		}
	}
}

func (s *coreService) removeQueueIndex(idx int) {
	_, _, wasPlaying := s.player.PositionMs()

	s.mu.Lock()
	mode := s.cfg.PlayMode
	actLen := len(s.qm.Active(mode))
	wasCurrent, nextIdx, empty := s.qm.RemoveActiveIndex(idx, mode)
	if idx >= 0 && idx < actLen {
		s.queueVer++
	}
	if empty {
		s.current = nil
		s.resumePosMs = 0
		s.lyrics = nil
		s.lyricsVer++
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
		s.resumePosMs = 0
		s.lyrics = nil
		s.lyricsVer++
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
	if s.hasLoadedTrackForPrefetch() {
		s.triggerPrefetchNext()
	}
}

func (s *coreService) clearQueue() {
	s.mu.Lock()
	s.qm.Clear()
	s.current = nil
	s.resumePosMs = 0
	s.playSource = nil
	s.endedAtQueueTail = false
	s.lyrics = nil
	s.lyricsVer++
	s.queueVer++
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

var sseBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 2048))
	},
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, snap protocol.PlayerSnapshot) {
	buf := sseBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	buf.WriteString("data: ")
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(snap); err != nil {
		sseBufPool.Put(buf)
		return
	}
	buf.WriteByte('\n')
	_, _ = w.Write(buf.Bytes())
	if buf.Cap() <= 64<<10 {
		sseBufPool.Put(buf)
	}
	flusher.Flush()
}
