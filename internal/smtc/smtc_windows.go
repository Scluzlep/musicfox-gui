//go:build windows

package smtc

import (
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	winrt "github.com/saltosystems/winrt-go"
	"github.com/saltosystems/winrt-go/windows/foundation"
	"github.com/saltosystems/winrt-go/windows/media"
	"github.com/saltosystems/winrt-go/windows/media/playback"
	"github.com/saltosystems/winrt-go/windows/storage/streams"
	"golang.org/x/sys/windows"
)

const (
	roInitMultithreaded = 1
	ticksPerMillisecond = 10_000
)

var (
	modCombase         = windows.NewLazySystemDLL("combase.dll")
	procRoUninitialize = modCombase.NewProc("RoUninitialize")
)

type Callbacks struct {
	OnPlay  func()
	OnPause func()
	OnNext  func()
	OnPrev  func()
}

type trackCmd struct {
	id     int64
	title  string
	artist string
	album  string
	picURL string
}

type playbackCmd struct {
	playing        bool
	posMs          int64
	durMs          int64
	updateStatus   bool
	updateTimeline bool
}

type Controller struct {
	cb Callbacks

	mu              sync.Mutex
	closed          bool
	hasTrack        bool
	lastTrackID     int64
	lastTitle       string
	lastArtist      string
	lastAlbum       string
	lastPicURL      string
	hasPlayback     bool
	lastPlaying     bool
	hasTimeline     bool
	lastPosMs       int64
	lastDurMs       int64
	lastTimelineAt  time.Time
	pendingTrack    *trackCmd
	pendingPlayback *playbackCmd

	wakeCh    chan struct{}
	quitCh    chan struct{}
	doneCh    chan struct{}
	closeOnce sync.Once
}

func New(cb Callbacks) *Controller {
	c := &Controller{
		cb:     cb,
		wakeCh: make(chan struct{}, 1),
		quitCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	ready := make(chan struct{})
	go c.run(ready)
	<-ready
	return c
}

func (c *Controller) UpdateTrack(id int64, title, artist, album, picURL string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if c.hasTrack &&
		id == c.lastTrackID &&
		title == c.lastTitle &&
		artist == c.lastArtist &&
		album == c.lastAlbum &&
		picURL == c.lastPicURL {
		c.mu.Unlock()
		return
	}
	c.hasTrack = true
	c.lastTrackID = id
	c.lastTitle = title
	c.lastArtist = artist
	c.lastAlbum = album
	c.lastPicURL = picURL
	c.hasTimeline = false
	c.pendingTrack = &trackCmd{
		id:     id,
		title:  title,
		artist: artist,
		album:  album,
		picURL: picURL,
	}
	c.mu.Unlock()

	c.wake()
}

func (c *Controller) UpdatePlayback(playing bool, posMs, durMs int64) {
	if c == nil {
		return
	}
	if posMs < 0 {
		posMs = 0
	}
	if durMs < 0 {
		durMs = 0
	}
	if durMs > 0 && posMs > durMs {
		posMs = durMs
	}

	now := time.Now()

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}

	statusChanged := !c.hasPlayback || playing != c.lastPlaying
	durChanged := durMs != c.lastDurMs

	seekJump := false
	if c.hasTimeline {
		if c.lastPlaying && playing {
			expected := c.lastPosMs + now.Sub(c.lastTimelineAt).Milliseconds()
			if abs64(posMs-expected) > 1500 {
				seekJump = true
			}
		} else if posMs != c.lastPosMs && abs64(posMs-c.lastPosMs) > 500 {
			seekJump = true
		}
	}

	periodicDue := !c.hasTimeline || now.Sub(c.lastTimelineAt) >= 2*time.Second
	if !statusChanged && !durChanged && !seekJump && !(periodicDue && (playing || posMs != c.lastPosMs)) {
		c.mu.Unlock()
		return
	}

	updateTimeline := statusChanged || durChanged || seekJump || periodicDue
	c.hasPlayback = true
	c.lastPlaying = playing
	if updateTimeline {
		c.hasTimeline = true
		c.lastPosMs = posMs
		c.lastDurMs = durMs
		c.lastTimelineAt = now
	}
	if c.pendingPlayback == nil {
		c.pendingPlayback = &playbackCmd{}
	}
	c.pendingPlayback.playing = playing
	c.pendingPlayback.posMs = posMs
	c.pendingPlayback.durMs = durMs
	c.pendingPlayback.updateStatus = c.pendingPlayback.updateStatus || statusChanged
	c.pendingPlayback.updateTimeline = c.pendingPlayback.updateTimeline || updateTimeline
	c.mu.Unlock()

	c.wake()
}

func (c *Controller) Close() {
	if c == nil {
		return
	}
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()
		close(c.quitCh)
		<-c.doneCh
	})
}

func (c *Controller) wake() {
	select {
	case c.wakeCh <- struct{}{}:
	default:
	}
}

func (c *Controller) popPending() (*trackCmd, *playbackCmd) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tr := c.pendingTrack
	pb := c.pendingPlayback
	c.pendingTrack = nil
	c.pendingPlayback = nil
	return tr, pb
}

func (c *Controller) run(ready chan<- struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(c.doneCh)

	roInited := false
	if err := ole.RoInitialize(roInitMultithreaded); err == nil {
		roInited = true
	} else if oleErr, ok := err.(*ole.OleError); ok && oleErr.Code() == 1 {
		// S_FALSE: WinRT already initialized as MTA on this thread.
		roInited = true
	}
	defer func() {
		if roInited {
			_, _, _ = procRoUninitialize.Call()
		}
	}()

	mp, err := playback.NewMediaPlayer()
	if err != nil || mp == nil {
		close(ready)
		return
	}
	defer func() {
		_ = mp.Close()
		mp.Release()
	}()

	_ = mp.SetAudioCategory(playback.MediaPlayerAudioCategoryMedia)

	if cmdMgr, err := mp.GetCommandManager(); err == nil && cmdMgr != nil {
		_ = cmdMgr.SetIsEnabled(false)
		cmdMgr.Release()
	}

	ctrl, err := mp.GetSystemMediaTransportControls()
	if err != nil || ctrl == nil {
		close(ready)
		return
	}
	defer ctrl.Release()

	_ = ctrl.SetIsEnabled(true)
	_ = ctrl.SetIsPlayEnabled(true)
	_ = ctrl.SetIsPauseEnabled(true)
	_ = ctrl.SetIsNextEnabled(true)
	_ = ctrl.SetIsPreviousEnabled(true)

	buttonPressedIID := winrt.ParameterizedInstanceGUID(
		foundation.GUIDTypedEventHandler,
		media.SignatureSystemMediaTransportControls,
		media.SignatureSystemMediaTransportControlsButtonPressedEventArgs,
	)
	handler := foundation.NewTypedEventHandler(
		ole.NewGUID(buttonPressedIID),
		func(_ *foundation.TypedEventHandler, _ unsafe.Pointer, args unsafe.Pointer) {
			if args == nil {
				return
			}
			evArgs := (*media.SystemMediaTransportControlsButtonPressedEventArgs)(args)
			btn, err := evArgs.GetButton()
			if err != nil {
				return
			}
			switch btn {
			case media.SystemMediaTransportControlsButtonPlay:
				if c.cb.OnPlay != nil {
					go c.cb.OnPlay()
				}
			case media.SystemMediaTransportControlsButtonPause:
				if c.cb.OnPause != nil {
					go c.cb.OnPause()
				}
			case media.SystemMediaTransportControlsButtonNext:
				if c.cb.OnNext != nil {
					go c.cb.OnNext()
				}
			case media.SystemMediaTransportControlsButtonPrevious:
				if c.cb.OnPrev != nil {
					go c.cb.OnPrev()
				}
			}
		},
	)
	token, tokenErr := ctrl.AddButtonPressed(handler)
	defer func() {
		if tokenErr == nil {
			_ = ctrl.RemoveButtonPressed(token)
		}
		if handler != nil {
			handler.Release()
		}
	}()

	close(ready)

	for {
		select {
		case <-c.quitCh:
			return
		case <-c.wakeCh:
			for {
				tr, pb := c.popPending()
				if tr == nil && pb == nil {
					break
				}
				if tr != nil {
					applyTrack(ctrl, tr)
				}
				if pb != nil {
					applyPlayback(ctrl, pb)
				}
			}
		}
	}
}

func applyTrack(ctrl *media.SystemMediaTransportControls, tr *trackCmd) {
	updater, err := ctrl.GetDisplayUpdater()
	if err != nil || updater == nil {
		return
	}
	defer updater.Release()

	_ = updater.ClearAll()
	_ = updater.SetAppMediaId("MusicFox")
	if tr.id == 0 && tr.title == "" {
		_ = updater.Update()
		return
	}

	_ = updater.SetType(media.MediaPlaybackTypeMusic)
	if props, err := updater.GetMusicProperties(); err == nil && props != nil {
		if tr.title != "" {
			_ = props.SetTitle(tr.title)
		}
		if tr.artist != "" {
			_ = props.SetArtist(tr.artist)
		}
		if tr.album != "" {
			_ = props.SetAlbumTitle(tr.album)
		}
		props.Release()
	}

	if tr.picURL != "" {
		if uri, err := foundation.UriCreateUri(tr.picURL); err == nil && uri != nil {
			if thumb, err := streams.RandomAccessStreamReferenceCreateFromUri(uri); err == nil && thumb != nil {
				_ = updater.SetThumbnail(thumb)
				thumb.Release()
			}
			uri.Release()
		}
	}

	_ = updater.Update()
}

func applyPlayback(ctrl *media.SystemMediaTransportControls, pb *playbackCmd) {
	if pb.updateStatus {
		status := media.MediaPlaybackStatusPaused
		if pb.playing {
			status = media.MediaPlaybackStatusPlaying
		}
		_ = ctrl.SetPlaybackStatus(status)
	}

	if pb.updateTimeline {
		tl, err := media.NewSystemMediaTransportControlsTimelineProperties()
		if err == nil && tl != nil {
			dur := pb.durMs
			if dur < pb.posMs {
				dur = pb.posMs
			}
			_ = tl.SetStartTime(foundation.TimeSpan{Duration: 0})
			_ = tl.SetMinSeekTime(foundation.TimeSpan{Duration: 0})
			_ = tl.SetPosition(foundation.TimeSpan{Duration: pb.posMs * ticksPerMillisecond})
			_ = tl.SetEndTime(foundation.TimeSpan{Duration: dur * ticksPerMillisecond})
			_ = tl.SetMaxSeekTime(foundation.TimeSpan{Duration: dur * ticksPerMillisecond})
			_ = ctrl.UpdateTimelineProperties(tl)
			tl.Release()
		}
	}
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
