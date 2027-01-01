package coresvc

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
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
)

type Options struct {
	DataDir      string
	CacheDir     string
	Embedded     bool
	DisableShell bool
	Hooks        *ExternalHooks
}

type Instance struct {
	svc    *coreService
	client *protocol.Client
	doneCh chan struct{}
}

func (i *Instance) Addr() string             { return i.svc.addr }
func (i *Instance) Token() string            { return i.svc.token }
func (i *Instance) Client() *protocol.Client { return i.client }
func (i *Instance) Done() <-chan struct{}    { return i.doneCh }
func (i *Instance) Shutdown()                { i.svc.shutdown() }
func (i *Instance) Control(req protocol.ControlRequest) error {
	return i.svc.handleControl(req)
}
func (i *Instance) Snapshot() protocol.PlayerSnapshot {
	return i.svc.buildSnapshot(false)
}
func (i *Instance) SaveLyricPosition(x, y, width int, fontSize float32) {
	i.svc.saveLyricPosition(x, y, width, fontSize)
}
func (i *Instance) InvokeAction(action string) {
	cb := i.svc.actionCallbacks()
	switch action {
	case "play":
		if cb.OnPlay != nil {
			cb.OnPlay()
		}
	case "pause":
		if cb.OnPause != nil {
			cb.OnPause()
		}
	case "toggle":
		if cb.OnToggle != nil {
			cb.OnToggle()
		}
	case "next":
		if cb.OnNext != nil {
			cb.OnNext()
		}
	case "prev":
		if cb.OnPrev != nil {
			cb.OnPrev()
		}
	case "like":
		if cb.OnLike != nil {
			cb.OnLike()
		}
	case "toggle_lyric":
		if cb.OnToggleEnabled != nil {
			cb.OnToggleEnabled()
		}
	case "toggle_menu_bar_lyric":
		if cb.OnToggleMenuBar != nil {
			cb.OnToggleMenuBar()
		}
	case "toggle_lyric_lock":
		if cb.OnToggleLock != nil {
			cb.OnToggleLock()
		}
	}
}

type coreService struct {
	mu           sync.RWMutex
	cfg          config.Config
	ncm          *netease.Client
	player       *player.Engine
	drv          PlatformDriver
	shellStarted bool
	embedded     bool
	token        string
	addr         string
	server       *http.Server
	quitOnce       sync.Once
	quitCh         chan struct{}
	stopTickerOnce sync.Once
	stopTickerCh   chan struct{}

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
	cachedQueueVer     uint64
	cachedMiniQueue    []MiniTrackItem
	shellPushMu        sync.Mutex
	lastShellSentValid bool
	lastShellSent      ShellState

	playGen              uint64
	playLoadedAt         time.Time
	session              *playSession
	loginRefreshInterval time.Duration
	autoSkipSeq          uint64
	autoSkipFailCount    int
	hasAutoSkipFails     atomic.Bool
	autoSkipDelay        time.Duration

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
	onOverlayPush func(OverlayState)
	onShellPush   func(ShellState)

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

func focusExistingUI(drv PlatformDriver) {
	if drv != nil {
		drv.AllowForeground()
		if drv.FocusMainWindow("MusicFox") {
			return
		}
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

// RunCLI runs the standalone daemon CLI (used by cmd/musicfox-core on Windows and Linux).
func RunCLI(args []string) int {
	drv := newPlatformDriver(nil)
	drv.EnableDPIAwareness()

	flags := parseCoreFlags(args)
	if flags.dataDir != "" {
		_ = os.Setenv("MUSICFOX_DATA_DIR", flags.dataDir)
	}

	if handled, code := handleWindowsCLIControlFlags(flags); handled {
		return code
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
			drv.WaitPIDExit(oldPID, 5*time.Second)
		}
	}
	if flags.waitPID > 0 && flags.waitPID != os.Getpid() {
		drv.WaitPIDExit(flags.waitPID, 5*time.Second)
	}

	dataDir, err := config.DataDir()
	if err != nil {
		return 1
	}
	releaseMutex, alreadyExists, err := acquireCoreSingletonMutex(dataDir)
	if err != nil {
		return 1
	}
	if alreadyExists {
		if flags.reopenUI {
			focusExistingUI(drv)
		}
		return 0
	}
	defer releaseMutex()

	debug.SetGCPercent(800)
	debug.SetMemoryLimit(192 << 20)

	inst, err := startService(Options{}, flags, drv)
	if err != nil {
		return 1
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		inst.Shutdown()
	}()

	<-inst.Done()
	return 0
}

// StartEmbedded launches the core service in-process (used by single-process Android builds).
func StartEmbedded(opts Options) (*Instance, error) {
	opts.Embedded = true
	if opts.DataDir != "" || opts.CacheDir != "" {
		config.SetRuntimeDirs(opts.DataDir, opts.CacheDir)
	}
	drv := newPlatformDriver(opts.Hooks)
	return startService(opts, coreFlags{}, drv)
}

func startService(opts Options, flags coreFlags, drv PlatformDriver) (*Instance, error) {
	if drv == nil {
		drv = newPlatformDriver(opts.Hooks)
	}
	jar, err := config.NewPersistentCookieJar()
	if err != nil {
		return nil, err
	}
	cfg := config.LoadConfig()
	config.NormalizeCacheConfig(&cfg)
	netease.ApplyProxyMode(cfg.ProxyMode)
	ncm := netease.NewClient(jar)

	svc := &coreService{
		cfg:         cfg,
		ncm:         ncm,
		drv:         drv,
		embedded:    opts.Embedded,
		token:       config.NewToken(),
		quitCh:       make(chan struct{}),
		stopTickerCh: make(chan struct{}),
		subscribers:  make(map[chan protocol.PlayerSnapshot]struct{}),
		qm:          playbackQueue{activeIdx: -1},
		queueVer:    1,
		sysVolPct:   -1,
	}
	svc.player = player.NewEngine(cfg.Volume, svc.onTrackEnded)
	svc.player.SetAudioEngineMode(cfg.AudioEngine)
	svc.player.SetLoudnessNormalization(cfg.LoudnessNorm)
	svc.player.SetOnStreamError(svc.onStreamError)
	svc.player.SetOnDownloadComplete(svc.triggerPrefetchNext)
	svc.player.SetProxyMode(cfg.ProxyMode)
	_ = svc.player.SetOutputConfig(cfg.AudioDeviceID, cfg.AudioEnhancements)

	svc.initCacheDir(&cfg)
	svc.syncStartupStatus()

	if !opts.Embedded {
		go func() {
			targetExe := resolveIdentityExe()
			drv.SetAppIdentity(targetExe)
		}()
	}
	go svc.refreshAudioEnv()

	svc.loadSavedQueue()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		svc.player.Close()
		return nil, err
	}
	svc.addr = ln.Addr().String()
	svc.server = &http.Server{
		Handler:           svc.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	if !opts.Embedded {
		if err := config.SaveDaemonInfo(config.DaemonInfo{
			Addr:  svc.addr,
			Token: svc.token,
			PID:   os.Getpid(),
		}); err != nil {
			_ = ln.Close()
			svc.player.Close()
			return nil, err
		}
	}

	if !opts.DisableShell {
		if err := drv.StartShellManager(cfg, svc.actionCallbacks()); err != nil {
			if !opts.Embedded {
				config.RemoveDaemonInfoIfPID(os.Getpid())
			}
			_ = ln.Close()
			svc.player.Close()
			return nil, err
		}
		svc.shellStarted = true
	}

	svc.mu.RLock()
	initCur := svc.current
	initPosMs := svc.resumePosMs
	svc.mu.RUnlock()
	if initCur != nil {
		svc.syncSMTCTrack(initCur)
		drv.UpdatePlaybackMedia(false, initPosMs, initCur.DurationMs)
	}

	_, initOv := svc.buildSnapshotAndOverlay(true)
	svc.pushOverlayState(initOv)
	svc.pushShellState()

	go func() {
		_ = svc.server.Serve(ln)
	}()
	go svc.tickerLoop()
	go svc.loginRefreshLoop()
	if !opts.Embedded {
		shouldOpenUI := flags.reopenUI || ((flags.autoStartLaunch || (flags.fromTask && svc.isAutoStartEnabled())) && svc.isAutoStartOpenUI())
		if shouldOpenUI {
			go svc.openUI()
		}
	}

	if ncm.HasLoginCookie() {
		go func() {
			rCtx, rCancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = svc.ncm.RefreshLogin(rCtx)
			rCancel()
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

	doneCh := make(chan struct{})
	go func() {
		<-svc.quitCh
		svc.cleanup()
		close(doneCh)
	}()

	return &Instance{
		svc:    svc,
		client: protocol.NewClient(svc.addr, svc.token),
		doneCh: doneCh,
	}, nil
}

func (s *coreService) cleanup() {
	s.capturePositionBeforeClose()
	s.mu.Lock()
	quitRep := s.finishPlaySessionLocked("interrupt")
	s.mu.Unlock()
	if quitRep != nil && s.ncm != nil && s.ncm.HasLoginCookie() {
		rCtx, rCancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		_ = s.ncm.ReportPlayEnd(rCtx, *quitRep)
		rCancel()
	}
	snap := s.buildSnapshot(true)
	snap.Quitting = true
	s.broadcast(snap)
	time.Sleep(80 * time.Millisecond)

	if s.stopTickerCh != nil {
		s.stopTickerOnce.Do(func() {
			close(s.stopTickerCh)
		})
	}
	if s.player != nil {
		s.player.Close()
	}
	if s.drv != nil {
		s.drv.CloseShell()
		s.shellPushMu.Lock()
		s.lastShellSentValid = false
		s.lastShellSent = ShellState{}
		s.shellPushMu.Unlock()
	}
	if !s.embedded {
		config.RemoveDaemonInfoIfPID(os.Getpid())
		if s.drv != nil {
			_ = s.drv.CloseMainWindow("MusicFox")
		}
	}

	s.flushQueueSave()
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	_ = s.server.Shutdown(ctx)
	cancel()

	if !s.embedded {
		s.uiMu.Lock()
		uiPid := s.uiPid
		s.uiMu.Unlock()
		if uiPid > 0 && s.drv != nil {
			s.drv.WaitPIDExit(uiPid, 200*time.Millisecond)
			s.drv.KillPID(uiPid)
		}
	}
}

func (s *coreService) shutdown() {
	s.quitOnce.Do(func() {
		close(s.quitCh)
	})
}

func (s *coreService) activeAudioBackendName() string {
	if s.player == nil {
		return ""
	}
	return s.player.ActiveBackendName()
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
		launcher := filepath.Join(exeDir, exeFileName("MusicFox"))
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

	var devs []protocol.AudioDevice
	volPct, muted, spatial := 100, false, false
	if s.drv != nil {
		devs, volPct, muted, spatial = s.drv.QueryAudioEnv(selID)
	}
	if len(devs) == 0 {
		devs = []protocol.AudioDevice{{ID: "default", Name: "系统默认输出设备", IsDefault: true}}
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
		case <-s.stopTickerCh:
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
			if playTick >= 50 && s.hasAutoSkipFails.Load() {
				s.resetAutoSkipFailures()
			}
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
		needOverlay := s.cfg.Lyric.Enabled || s.cfg.Lyric.MenuBarEnabled || s.miniMode
		s.mu.RUnlock()
		if !needOverlay {
			if tick%25 == 0 {
				posMs, durMs, playing := s.effectivePositionMs()
				if s.drv != nil {
					s.drv.UpdatePlaybackMedia(playing, posMs, durMs)
				}
			}
			return -1
		}
		posMs, durMs, playing := s.effectivePositionMs()
		s.mu.RLock()
		ov, activeLine, _ := s.computeOverlayStateLocked(posMs, playing)
		s.mu.RUnlock()
		s.pushOverlayState(ov)
		if s.drv != nil {
			s.drv.UpdatePlaybackMedia(playing, posMs, durMs)
		}
		return activeLine
	}

	posMs, durMs, playing := s.effectivePositionMs()
	s.mu.RLock()
	needOverlay := s.cfg.Lyric.Enabled || s.cfg.Lyric.MenuBarEnabled || s.miniMode
	ov, activeLine, hasYRC := s.computeOverlayStateLocked(posMs, playing)
	s.mu.RUnlock()

	if hasYRC || activeLine != lastLine || tick%5 == 0 {
		s.broadcastSnapshot()
		return activeLine
	}
	if needOverlay {
		s.pushOverlayState(ov)
	}
	if s.drv != nil {
		s.drv.UpdatePlaybackMedia(playing, posMs, durMs)
	}
	return lastLine
}

func (s *coreService) syncSMTCTrack(tr *protocol.Track) {
	if s.drv == nil {
		return
	}
	if tr == nil {
		s.drv.UpdateTrackMedia(0, "", "", "", "")
		return
	}
	s.drv.UpdateTrackMedia(tr.ID, tr.Name, tr.Artist, tr.Album, tr.PicURL)
}

func (s *coreService) pushOverlayState(ov OverlayState) {
	if s.onOverlayPush != nil {
		s.onOverlayPush(ov)
	}
	if s.drv != nil && s.shellStarted {
		s.drv.UpdateOverlay(ov)
	}
}

func (s *coreService) buildShellState() ShellState {
	posMs, durMs, playing := s.effectivePositionMs()
	var vol float64
	if s.player != nil {
		vol = s.player.Volume()
	}

	s.mu.RLock()
	if s.cachedQueueVer == s.queueVer {
		st := s.buildShellStateLocked(playing, vol, posMs, durMs)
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
			items := make([]MiniTrackItem, len(act))
			for i, tr := range act {
				items[i] = MiniTrackItem{
					ID:     tr.ID,
					Name:   tr.Name,
					Artist: tr.Artist,
				}
			}
			s.cachedMiniQueue = items
		}
		s.cachedQueueVer = s.queueVer
	}
	st := s.buildShellStateLocked(playing, vol, posMs, durMs)
	s.mu.Unlock()
	return st
}

func (s *coreService) buildShellStateLocked(playing bool, vol float64, posMs, durMs int64) ShellState {
	var trackID int64
	var trackName, artist, album, picURL string
	var liked bool
	if s.current != nil {
		trackID = s.current.ID
		trackName = s.current.Name
		artist = s.current.Artist
		album = s.current.Album
		picURL = s.current.PicURL
		if s.ncm != nil {
			liked = s.ncm.IsLiked(s.current.ID)
		} else {
			liked = s.current.Liked
		}
	}
	return ShellState{
		TrackID:    trackID,
		TrackName:  trackName,
		Artist:     artist,
		Album:      album,
		PicURL:     picURL,
		Liked:      liked,
		Playing:    playing,
		Volume:     vol,
		PlayMode:   s.cfg.PlayMode,
		MiniMode:   s.miniMode,
		Queue:      s.cachedMiniQueue,
		QueueIndex: s.qm.ActiveIndex(s.cfg.PlayMode),
		QueueVer:   s.queueVer,
		PositionMs: posMs,
		DurationMs: durMs,
	}
}

func shellStateMetaEqual(a, b ShellState) bool {
	return a.TrackID == b.TrackID &&
		a.TrackName == b.TrackName &&
		a.Artist == b.Artist &&
		a.Album == b.Album &&
		a.PicURL == b.PicURL &&
		a.Liked == b.Liked &&
		a.Playing == b.Playing &&
		math.Abs(a.Volume-b.Volume) < 1e-4 &&
		a.PlayMode == b.PlayMode &&
		a.MiniMode == b.MiniMode &&
		a.QueueVer == b.QueueVer &&
		a.QueueIndex == b.QueueIndex &&
		len(a.Queue) == len(b.Queue)
}

func (s *coreService) pushShellState() {
	if !s.shellStarted && s.onShellPush == nil {
		return
	}
	st := s.buildShellState()
	if s.onShellPush != nil {
		s.onShellPush(st)
	}
	if s.drv != nil && s.shellStarted {
		s.shellPushMu.Lock()
		if s.lastShellSentValid && shellStateMetaEqual(s.lastShellSent, st) {
			s.shellPushMu.Unlock()
			return
		}
		s.lastShellSentValid = true
		s.lastShellSent = st
		s.shellPushMu.Unlock()
		s.drv.UpdateShell(st)
	}
}

func (s *coreService) buildSnapshot(lite bool) protocol.PlayerSnapshot {
	snap, _ := s.buildSnapshotAndOverlay(lite)
	return snap
}

func (s *coreService) computeOverlayStateLocked(posMs int64, playing bool) (ov OverlayState, activeLine int, hasYRC bool) {
	activeLine, sweep := lyric.ComputeProgress(s.lyrics, posMs+s.cfg.Lyric.OffsetMs)
	if activeLine >= 0 && activeLine < len(s.lyrics) && len(s.lyrics[activeLine].Words) > 0 {
		hasYRC = true
	}

	var line1, line2 string
	if activeLine >= 0 && activeLine < len(s.lyrics) {
		cur := s.lyrics[activeLine]
		line1 = cur.Text
		ov.LineStartMs = cur.StartMs
		ov.LineElapsedMs = posMs + s.cfg.Lyric.OffsetMs - cur.StartMs
		ov.LineDurationMs = cur.EndMs - cur.StartMs
		if activeLine+1 < len(s.lyrics) {
			if gap := s.lyrics[activeLine+1].StartMs - cur.StartMs; gap > 0 && (ov.LineDurationMs <= 0 || gap < ov.LineDurationMs) {
				ov.LineDurationMs = gap
			}
		}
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

	ov.Line1, ov.Line2 = line1, line2
	ov.SweepRatio = sweep
	ov.Locked, ov.DoubleLine = s.cfg.Lyric.Locked, s.cfg.Lyric.DoubleLine
	ov.Playing = playing
	return ov, activeLine, hasYRC
}

func (s *coreService) buildSnapshotAndOverlay(lite bool) (protocol.PlayerSnapshot, OverlayState) {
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
		MenuBarLyricEnabled: s.cfg.Lyric.MenuBarEnabled,
		MenuBarFixed:        s.cfg.Lyric.MenuBarFixed,
		MenuBarWidth:        s.cfg.Lyric.MenuBarWidth,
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
		AudioEngine:         config.NormalizeAudioEngine(s.cfg.AudioEngine),
		ActiveAudioBackend:  s.activeAudioBackendName(),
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
		IsAdmin:             s.drv != nil && s.drv.IsElevated(),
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
	if s.drv != nil {
		s.drv.UpdatePlaybackMedia(snap.Playing, snap.PositionMs, snap.DurationMs)
	}
	s.broadcast(snap)
}

func (s *coreService) broadcastFullSnapshot() {
	snap, ov := s.buildSnapshotAndOverlay(false)
	s.pushOverlayState(ov)
	s.pushShellState()
	if s.drv != nil {
		s.drv.UpdatePlaybackMedia(snap.Playing, snap.PositionMs, snap.DurationMs)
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
	srcCopy := clonePlaySource(s.playSource)
	prevRep := s.finishPlaySessionLocked("ui")
	s.autoSkipSeq++
	myGen, cleanupPrev := s.player.PreparePlayAtAsync(tr.DurationMs, startPosMs)
	s.playGen = myGen
	s.playLoadedAt = time.Time{}
	s.mu.Unlock()

	s.reportPlayEndAsync(prevRep)
	s.saveQueueAsync()
	s.syncSMTCTrack(&tr)
	s.broadcastFullSnapshot()

	if !sameTrackWithLyrics {
		s.fetchLyricsAsync(tr.ID)
	}

	go func(gen uint64, cleanup func(), track protocol.Track, qual string, initPos int64, src *protocol.PlaySource) {
		if cleanup != nil {
			cleanup()
		}
		err := s.player.PlayTrackWithGenAndFallback(gen, track.ID, qual, track.DurationMs, func(ctx context.Context, q string) (protocol.ResolvedStream, error) {
			return s.ncm.ResolveTrackStream(ctx, track, q)
		})
		if err == nil {
			var shouldReportStart bool
			s.mu.Lock()
			if s.playGen == gen && s.current != nil && s.current.ID == track.ID {
				s.playLoadedAt = time.Now()
				s.startPlaySessionLocked(gen, track, src)
				shouldReportStart = true
			}
			s.mu.Unlock()
			if shouldReportStart {
				s.reportPlayStartAsync(track.ID, src)
			}
			s.broadcastSnapshot()
			return
		}
		s.mu.Lock()
		if s.playGen != gen || s.current == nil || s.current.ID != track.ID {
			s.mu.Unlock()
			return
		}
		s.playLoadedAt = time.Time{}
		s.statusNote = "播放失败: " + err.Error()
		if initPos > 0 && !s.player.HasLoadedTrack() {
			s.resumePosMs = initPos
		}
		s.onPlaybackFailedLocked(err)
		s.mu.Unlock()
		s.broadcastSnapshot()
	}(myGen, cleanupPrev, tr, quality, startPosMs, srcCopy)
}

func (s *coreService) resetAutoSkipFailuresLocked() {
	s.autoSkipFailCount = 0
	s.hasAutoSkipFails.Store(false)
}

func (s *coreService) resetAutoSkipFailures() {
	s.mu.Lock()
	s.resetAutoSkipFailuresLocked()
	s.mu.Unlock()
}

func (s *coreService) onPlaybackFailedLocked(err error) {
	if err == nil {
		return
	}
	select {
	case <-s.quitCh:
		return
	default:
	}
	mode := s.cfg.PlayMode
	act := s.qm.Active(mode)
	qLen := len(act)
	curIdx := s.qm.ActiveIndex(mode)
	if qLen <= 1 || mode == "single" {
		return
	}
	if mode == "list" && (curIdx < 0 || curIdx+1 >= qLen) {
		return
	}
	s.autoSkipFailCount++
	s.hasAutoSkipFails.Store(true)
	maxSkips := min(5, qLen-1)
	if s.autoSkipFailCount > maxSkips {
		s.statusNote = "连续多首播放失败，已停止: " + err.Error()
		return
	}
	s.autoSkipSeq++
	seq := s.autoSkipSeq
	delay := s.autoSkipDelay
	if delay <= 0 {
		delay = 300 * time.Millisecond
	}
	time.AfterFunc(delay, func() {
		s.runAutoSkip(seq)
	})
}

func (s *coreService) runAutoSkip(seq uint64) {
	select {
	case <-s.quitCh:
		return
	default:
	}
	s.mu.Lock()
	if s.autoSkipSeq != seq {
		s.mu.Unlock()
		return
	}
	mode := s.cfg.PlayMode
	act := s.qm.Active(mode)
	if len(act) <= 1 || mode == "single" {
		s.mu.Unlock()
		return
	}
	next, ok := s.qm.Step(1, true, mode)
	if !ok {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.playAtIndex(next)
}

func (s *coreService) onStreamError(err error) {
	if err == nil {
		return
	}
	if s.player != nil && s.player.HasLoadedTrack() {
		return
	}
	s.mu.Lock()
	if s.current == nil || s.endedAtQueueTail || (s.player != nil && s.player.HasLoadedTrack()) {
		s.mu.Unlock()
		return
	}
	if !s.playLoadedAt.IsZero() && time.Since(s.playLoadedAt) >= 2*time.Second {
		s.resetAutoSkipFailuresLocked()
	}
	s.playLoadedAt = time.Time{}
	errRep := s.finishPlaySessionLocked("exception")
	s.statusNote = "播放失败: " + err.Error()
	s.onPlaybackFailedLocked(err)
	s.mu.Unlock()
	s.reportPlayEndAsync(errRep)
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
		return s.ncm.ResolveTrackStream(ctx, nextTrack, qual)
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
		s.mu.Lock()
		s.resumePlaySessionLocked()
		s.mu.Unlock()
		s.player.Resume()
		s.broadcastSnapshot()
		return
	}
	if endedTail && actLen > 0 {
		s.resetAutoSkipFailures()
		s.playAtIndex(0)
		return
	}
	if cur != nil && idx >= 0 {
		s.resetAutoSkipFailures()
		s.playAtIndexFrom(idx, resumePos)
	}
}

func (s *coreService) pausePlayback() {
	s.mu.Lock()
	s.autoSkipSeq++
	s.pausePlaySessionLocked()
	s.mu.Unlock()
	s.player.Pause()
	s.saveQueueAsync()
	s.broadcastSnapshot()
}

func (s *coreService) togglePlay() {
	_, _, playing := s.player.PositionMs()
	if playing {
		s.pausePlayback()
		return
	}
	s.playOrResume()
}

func (s *coreService) stepTrack(delta int) {
	s.mu.Lock()
	s.resetAutoSkipFailuresLocked()
	s.autoSkipSeq++
	next, ok := s.qm.Step(delta, false, s.cfg.PlayMode)
	s.mu.Unlock()
	if !ok {
		return
	}
	s.playAtIndex(next)
}

func (s *coreService) onTrackEnded() {
	s.mu.Lock()
	s.resetAutoSkipFailuresLocked()
	s.autoSkipSeq++
	s.playLoadedAt = time.Time{}
	endRep := s.finishPlaySessionLocked("playend")
	next, ok := s.qm.Step(1, true, s.cfg.PlayMode)
	if !ok {
		s.endedAtQueueTail = true
		s.resumePosMs = 0
		s.playGen = 0
		s.mu.Unlock()
		s.reportPlayEndAsync(endRep)
		s.player.Stop()
		s.saveQueueAsync()
		s.broadcastSnapshot()
		return
	}
	s.mu.Unlock()
	s.reportPlayEndAsync(endRep)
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

func (s *coreService) applyConfigToDriver(cfg config.Config) {
	if s.drv != nil && s.shellStarted {
		s.drv.ApplyConfig(cfg)
	}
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
	s.applyConfigToDriver(cfg)
	s.broadcastSnapshot()
}

func (s *coreService) toggleLyricMenuBar() {
	s.mu.Lock()
	s.cfg.Lyric.MenuBarEnabled = !s.cfg.Lyric.MenuBarEnabled
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(cfg)
	s.applyConfigToDriver(cfg)
	s.broadcastSnapshot()
}

func (s *coreService) toggleLyricLock() {
	s.mu.Lock()
	s.cfg.Lyric.Locked = !s.cfg.Lyric.Locked
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(cfg)
	s.applyConfigToDriver(cfg)
	s.broadcastSnapshot()
}

func (s *coreService) toggleDoubleLine() {
	s.mu.Lock()
	s.cfg.Lyric.DoubleLine = !s.cfg.Lyric.DoubleLine
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(cfg)
	s.applyConfigToDriver(cfg)
	s.broadcastSnapshot()
}

func (s *coreService) toggleTripleClick() {
	s.mu.Lock()
	s.cfg.Lyric.TripleClickControl = !s.cfg.Lyric.TripleClickControl
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(cfg)
	s.applyConfigToDriver(cfg)
	s.broadcastSnapshot()
}

func (s *coreService) resetTopEdge() {
	s.mu.Lock()
	s.cfg.Lyric.X = -1
	s.cfg.Lyric.Y = -3
	cfg := s.cfg
	s.mu.Unlock()
	_ = config.SaveConfig(cfg)
	s.applyConfigToDriver(cfg)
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

func (s *coreService) actionCallbacks() ActionCallbacks {
	return ActionCallbacks{
		OnPlay:            s.playOrResume,
		OnPause:           s.pausePlayback,
		OnSeek:            func(posMs int64) { _ = s.handleControl(protocol.ControlRequest{Action: "seek", Position: posMs}) },
		OnToggle:          s.togglePlay,
		OnNext:            func() { s.stepTrack(1) },
		OnPrev:            func() { s.stepTrack(-1) },
		OnLike:            func() { _ = s.toggleLikeCurrent() },
		OnToggleEnabled:   s.toggleLyricEnabled,
		OnToggleMenuBar:   s.toggleLyricMenuBar,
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
	} else if s.drv != nil {
		_ = s.drv.CloseMainWindow("MusicFox")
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
	s.applyConfigToDriver(c)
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
	if s.embedded || s.drv == nil {
		return
	}
	s.uiMu.Lock()
	if s.drv.FocusMainWindow("MusicFox") {
		s.uiMu.Unlock()
		return
	}
	if s.uiOpening || (s.uiPid != 0 && time.Since(s.uiStartedAt) < 2500*time.Millisecond) {
		s.uiMu.Unlock()
		return
	}
	if runtime.GOOS != "windows" && (s.uiPid != 0 || s.hasSubscribers()) {
		s.uiMu.Unlock()
		return
	}

	exe, err := os.Executable()
	if err != nil {
		s.uiMu.Unlock()
		return
	}
	s.uiOpening = true
	uiPath := filepath.Join(filepath.Dir(exe), exeFileName("musicfox-ui"))
	s.drv.AllowForeground()
	proc, err := s.drv.StartGUIProcess(uiPath, uiLaunchArgs(route)...)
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
	if s.embedded || s.drv == nil {
		return
	}
	coreExe, err := os.Executable()
	if err != nil || strings.TrimSpace(coreExe) == "" {
		return
	}

	s.mu.RLock()
	cfgAuto := s.cfg.AutoStart
	s.mu.RUnlock()

	actualAuto, silentInstalled, updatedCfg := s.drv.QueryStartupState(coreExe, cfgAuto)

	s.mu.Lock()
	changed := s.cfg.AutoStart != actualAuto || updatedCfg != nil
	s.silentAdmin = silentInstalled
	s.autoStartActual = actualAuto
	if updatedCfg != nil {
		s.cfg.AutoStart = *updatedCfg
	} else {
		s.cfg.AutoStart = actualAuto
	}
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
		prevRep := s.finishPlaySessionLocked("ui")
		s.current = nil
		s.resumePosMs = 0
		s.lyrics = nil
		s.lyricsVer++
		s.statusNote = ""
		s.playGen = 0
		s.playLoadedAt = time.Time{}
		s.autoSkipSeq++
		s.resetAutoSkipFailuresLocked()
		s.mu.Unlock()
		s.reportPlayEndAsync(prevRep)
		s.player.Stop()
		s.saveQueueAsync()
		s.syncSMTCTrack(nil)
		s.broadcastFullSnapshot()
		return
	}

	if wasCurrent {
		s.autoSkipSeq++
		s.resetAutoSkipFailuresLocked()
		if wasPlaying {
			s.mu.Unlock()
			s.playAtIndex(nextIdx)
			return
		}
		prevRep := s.finishPlaySessionLocked("ui")
		tr, _ := s.qm.Current(mode)
		if tr != nil {
			tr.Liked = s.ncm.IsLiked(tr.ID)
		}
		s.current = tr
		s.resumePosMs = 0
		s.lyrics = nil
		s.lyricsVer++
		s.statusNote = ""
		s.playGen = 0
		s.playLoadedAt = time.Time{}
		s.mu.Unlock()
		s.reportPlayEndAsync(prevRep)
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
	prevRep := s.finishPlaySessionLocked("ui")
	s.qm.Clear()
	s.current = nil
	s.resumePosMs = 0
	s.playSource = nil
	s.endedAtQueueTail = false
	s.lyrics = nil
	s.lyricsVer++
	s.queueVer++
	s.statusNote = ""
	s.playGen = 0
	s.playLoadedAt = time.Time{}
	s.autoSkipSeq++
	s.resetAutoSkipFailuresLocked()
	s.mu.Unlock()
	s.reportPlayEndAsync(prevRep)
	s.player.Stop()
	s.saveQueueAsync()
	s.syncSMTCTrack(nil)
	s.broadcastFullSnapshot()
}

type playSession struct {
	gen         uint64
	trackID     int64
	durationMs  int64
	source      *protocol.PlaySource
	accumulated time.Duration
	resumedAt   time.Time
	endReported bool
}

func (s *coreService) startPlaySessionLocked(gen uint64, track protocol.Track, src *protocol.PlaySource) {
	if track.ID <= 0 {
		s.session = nil
		return
	}
	s.session = &playSession{
		gen:        gen,
		trackID:    track.ID,
		durationMs: track.DurationMs,
		source:     clonePlaySource(src),
		resumedAt:  time.Now(),
	}
}

func (s *coreService) pausePlaySessionLocked() {
	if s.session == nil || s.session.resumedAt.IsZero() {
		return
	}
	s.session.accumulated += time.Since(s.session.resumedAt)
	s.session.resumedAt = time.Time{}
}

func (s *coreService) resumePlaySessionLocked() {
	if s.session == nil || !s.session.resumedAt.IsZero() {
		return
	}
	s.session.resumedAt = time.Now()
}

func (s *coreService) finishPlaySessionLocked(endType string) *netease.PlayReport {
	sess := s.session
	if sess == nil || sess.endReported || sess.trackID <= 0 {
		s.session = nil
		return nil
	}
	if !sess.resumedAt.IsZero() {
		sess.accumulated += time.Since(sess.resumedAt)
		sess.resumedAt = time.Time{}
	}
	sess.endReported = true
	s.session = nil

	playedSec := int64(sess.accumulated / time.Second)
	durSec := sess.durationMs / 1000
	if endType == "playend" && durSec > 0 && playedSec <= 0 {
		playedSec = durSec
	}
	if durSec > 0 && playedSec > durSec {
		playedSec = durSec
	}
	minSec := int64(5)
	if endType == "playend" {
		minSec = 1
	}
	if playedSec < minSec {
		return nil
	}
	srcType, srcID := netease.MapPlaySourceToWeblog(sess.source)
	return &netease.PlayReport{
		SongID:     sess.trackID,
		SourceType: srcType,
		SourceID:   srcID,
		PlayedSec:  playedSec,
		EndType:    endType,
	}
}

func (s *coreService) reportPlayStartAsync(trackID int64, src *protocol.PlaySource) {
	if trackID <= 0 || s.ncm == nil || !s.ncm.HasLoginCookie() {
		return
	}
	srcType, srcID := netease.MapPlaySourceToWeblog(src)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = s.ncm.ReportPlayStart(ctx, trackID, srcType, srcID)
	}()
}

func (s *coreService) reportPlayEndAsync(rep *netease.PlayReport) {
	if rep == nil || rep.SongID <= 0 || s.ncm == nil || !s.ncm.HasLoginCookie() {
		return
	}
	r := *rep
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = s.ncm.ReportPlayEnd(ctx, r)
	}()
}

func (s *coreService) loginRefreshLoop() {
	s.mu.RLock()
	interval := s.loginRefreshInterval
	s.mu.RUnlock()
	if interval <= 0 {
		interval = 6 * time.Hour
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.quitCh:
			return
		case <-ticker.C:
			if s.ncm != nil && s.ncm.HasLoginCookie() {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				_ = s.ncm.RefreshLogin(ctx)
				cancel()
			}
		}
	}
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
