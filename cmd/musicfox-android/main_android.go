//go:build android

package main

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/coresvc"
	"github.com/Scluzlep/musicfox-gui/internal/player"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/ui"
	"github.com/Scluzlep/musicfox-gui/internal/updater"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

var (
	instMu   sync.RWMutex
	coreInst *coresvc.Instance
)

type androidShellState struct {
	mu           sync.Mutex
	mediaPushMu  sync.Mutex
	cfg          config.Config
	trackID      int64
	title        string
	artist       string
	album        string
	picURL       string
	playing      bool
	posMs        int64
	durMs        int64
	lastMediaAt  time.Time
	lastTrack    int64
	lastPlaying  bool
	overlaySentEnabled bool
}

func (s *androidShellState) pushMediaLocked(force bool) {
	now := time.Now()
	changed := s.trackID != s.lastTrack || s.playing != s.lastPlaying
	if !force && !changed && now.Sub(s.lastMediaAt) < 900*time.Millisecond {
		return
	}
	s.lastTrack = s.trackID
	s.lastPlaying = s.playing
	s.lastMediaAt = now
	tid, title, artist, album, pic := s.trackID, s.title, s.artist, s.album, s.picURL
	playing, pos, dur := s.playing, s.posMs, s.durMs
	s.mu.Unlock()
	s.mediaPushMu.Lock()
	jniUpdateMedia(tid, title, artist, album, pic, playing, pos, dur)
	s.mediaPushMu.Unlock()
	s.mu.Lock()
}

func dispatchCoreAction(action string) {
	instMu.RLock()
	inst := coreInst
	instMu.RUnlock()
	if inst != nil {
		go inst.InvokeAction(action)
	}
}

func dispatchCoreSeek(posMs int64) {
	instMu.RLock()
	inst := coreInst
	instMu.RUnlock()
	if inst != nil {
		go func() {
			_ = inst.Control(protocol.ControlRequest{Action: "seek", Position: posMs})
		}()
	}
}

func main() {
	initData := <-initCh

	debug.SetGCPercent(400)
	debug.SetMemoryLimit(384 << 20)

	dataDir := initData.filesDir
	cacheBase := initData.cacheDir
	if cacheBase == "" {
		cacheBase = filepath.Join(dataDir, "cache")
	}
	audioCacheDir := filepath.Join(cacheBase, "audio-cache")
	updatesDir := filepath.Join(cacheBase, "updates")

	config.SetRuntimeDirs(dataDir, audioCacheDir)
	player.SetAndroidOutputSampleRate(initData.sampleRate)
	updater.SetDownloadDir(updatesDir)
	updater.SetAndroidEnv(initData.abis, jniInstallAPK)

	ui.RegisterAndroidDarkModeProvider(jniIsDarkMode)
	ui.RegisterAndroidSystemBarsSync(jniSyncSystemBars)
	ui.RegisterAndroidOverlayHooks(jniHasOverlayPermission, jniRequestOverlayPermission)
	win32.RegisterOpenURL(jniOpenURL)

	cfg := config.LoadConfig()
	if cfg.ProxyMode != "system" {
		_ = os.Setenv("MUSICFOX_PROXY_MODE", "direct")
	} else {
		_ = os.Setenv("MUSICFOX_PROXY_MODE", "system")
	}

	sh := &androidShellState{cfg: cfg}
	hooks := &coresvc.ExternalHooks{
		StartShell: func(c config.Config, _ coresvc.ActionCallbacks) error {
			sh.mu.Lock()
			sh.cfg = c
			sh.mu.Unlock()
			return nil
		},
		ApplyConfig: func(c config.Config) {
			sh.mu.Lock()
			sh.cfg = c
			sh.mu.Unlock()
		},
		UpdateTrackMedia: func(id int64, title, artist, album, picURL string) {
			sh.mu.Lock()
			sh.trackID = id
			sh.title = title
			sh.artist = artist
			sh.album = album
			sh.picURL = picURL
			sh.pushMediaLocked(true)
			sh.mu.Unlock()
		},
		UpdatePlayback: func(playing bool, posMs, durMs int64) {
			sh.mu.Lock()
			sh.playing = playing
			sh.posMs = posMs
			sh.durMs = durMs
			sh.pushMediaLocked(false)
			sh.mu.Unlock()
		},
		UpdateShell: func(st coresvc.ShellState) {
			sh.mu.Lock()
			sh.trackID = st.TrackID
			sh.title = st.TrackName
			sh.artist = st.Artist
			sh.album = st.Album
			sh.picURL = st.PicURL
			sh.playing = st.Playing
			sh.posMs = st.PositionMs
			sh.durMs = st.DurationMs
			sh.pushMediaLocked(false)
			sh.mu.Unlock()
		},
		UpdateOverlay: func(ov coresvc.OverlayState) {
			sh.mu.Lock()
			lc := sh.cfg.Lyric
			config.NormalizeLyricConfig(&lc)
			if !lc.Enabled && !sh.overlaySentEnabled {
				sh.mu.Unlock()
				return
			}
			sh.overlaySentEnabled = lc.Enabled
			sh.mu.Unlock()
			jniUpdateOverlayLyric(
				lc.Enabled, lc.Locked, ov.DoubleLine, ov.Playing,
				ov.Line1, ov.Line2, ov.SweepRatio, lc.FontSize,
				lc.HighlightColor, lc.NormalColor, lc.SubColor, lc.OutlineColor,
				lc.OutlineEnabled,
			)
		},
		CloseShell: func() {
			jniStopService()
		},
	}

	inst, err := coresvc.StartEmbedded(coresvc.Options{
		DataDir:  dataDir,
		CacheDir: audioCacheDir,
		Embedded: true,
		Hooks:    hooks,
	})
	if err != nil {
		return
	}
	instMu.Lock()
	coreInst = inst
	instMu.Unlock()

	// Note: ui.Run blocks in app.Main() on the Android looper and keeps process alive when views close.
	ui.Run(inst.Client())
}
