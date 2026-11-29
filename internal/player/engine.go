package player

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/effects"
	"github.com/gopxl/beep/v2/flac"
	"github.com/gopxl/beep/v2/mp3"
	"github.com/gopxl/beep/v2/speaker"
	"github.com/gopxl/beep/v2/vorbis"
	"github.com/gopxl/beep/v2/wav"
)

const outputSampleRate = beep.SampleRate(44100)

type audioSink interface {
	Lock()
	Unlock()
	Play(s beep.Streamer)
	Clear()
	Close() error
	SetOutputConfig(deviceID string, enhancements bool) error
	ActiveDeviceID() string
}

type speakerSink struct {
	deviceID string
}

func newSpeakerSink(deviceID string, enhancements bool) (audioSink, error) {
	if err := speaker.Init(outputSampleRate, outputSampleRate.N(120*time.Millisecond)); err != nil {
		return nil, err
	}
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = "default"
	}
	return &speakerSink{deviceID: dev}, nil
}

func (s *speakerSink) Lock()                  { speaker.Lock() }
func (s *speakerSink) Unlock()                { speaker.Unlock() }
func (s *speakerSink) Play(st beep.Streamer)  { speaker.Play(st) }
func (s *speakerSink) Clear()                 { speaker.Clear() }
func (s *speakerSink) Close() error           { speaker.Close(); return nil }
func (s *speakerSink) ActiveDeviceID() string { return "default" }
func (s *speakerSink) SetOutputConfig(deviceID string, enhancements bool) error {
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = "default"
	}
	s.deviceID = dev
	return nil
}

type Engine struct {
	mu                sync.Mutex
	speakerOpMu       sync.Mutex
	gen               atomic.Uint64
	playing           atomic.Bool
	sink              audioSink
	audioDeviceID     string
	audioEnhancements bool

	ctrl            *beep.Ctrl
	vol             *effects.Volume
	streamer        beep.StreamSeekCloser
	format          beep.Format
	streamCloser    io.Closer
	streamFile      *progressiveFile
	streamCachePath string
	cancelDL        context.CancelFunc

	pending       bool
	pendingPaused bool
	pendingCancel context.CancelFunc
	pendingFile   *progressiveFile

	cache           *AudioCache
	volumeLevel     float64
	durationMs      int64
	seekWaitTimeout time.Duration
	onEnded         func()
	onStreamError   func(err error)
	systemProxy     atomic.Bool
	httpTrans       *http.Transport
	httpClient      *http.Client
}

type detachedState struct {
	sink            audioSink
	cancelDL        context.CancelFunc
	pendingCancel   context.CancelFunc
	streamCloser    io.Closer
	streamCachePath string
	pendingFile     *progressiveFile
	streamer        beep.StreamSeekCloser
}

func NewEngine(initialVolume float64, onEnded func()) *Engine {
	if initialVolume < 0 {
		initialVolume = 0
	}
	if initialVolume > 1 {
		initialVolume = 1
	}
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.TLSHandshakeTimeout = 8 * time.Second
	tr.ResponseHeaderTimeout = 20 * time.Second
	e := &Engine{
		audioDeviceID: "default",
		volumeLevel:   initialVolume,
		onEnded:       onEnded,
		httpTrans:     tr,
		cache:         NewAudioCache("", 0, nil),
	}
	tr.Proxy = func(req *http.Request) (*url.URL, error) {
		if e.systemProxy.Load() {
			return config.SystemProxyForRequest(req)
		}
		return nil, nil
	}
	e.httpClient = &http.Client{
		Timeout:   0,
		Transport: tr,
	}
	return e
}

// SetOnStreamError registers a callback invoked when active stream decoding fails mid-playback.
func (e *Engine) SetOnStreamError(fn func(err error)) {
	e.mu.Lock()
	e.onStreamError = fn
	e.mu.Unlock()
}

// ConfigureCache updates the audio disk cache directory, size limit, and change hook.
func (e *Engine) ConfigureCache(dir string, maxMB int64, onChanged func()) error {
	e.mu.Lock()
	c := e.cache
	if onChanged != nil {
		c.mu.Lock()
		c.onChanged = onChanged
		c.mu.Unlock()
	}
	e.mu.Unlock()
	return c.Configure(dir, maxMB)
}

// ClearCache removes persisted audio cache files except active open handles.
func (e *Engine) ClearCache() error {
	return e.cache.Clear()
}

// CacheStats returns the current audio cache directory, limit, byte usage, and file count.
func (e *Engine) CacheStats() CacheStats {
	return e.cache.Stats()
}

// SetProxyMode configures whether audio downloads use system proxy env vars or connect directly.
func (e *Engine) SetProxyMode(mode string) {
	useSys := mode == "system"
	if e.systemProxy.Swap(useSys) != useSys && e.httpTrans != nil {
		e.httpTrans.CloseIdleConnections()
	}
}

func (e *Engine) ensureSpeaker() error {
	e.speakerOpMu.Lock()
	defer e.speakerOpMu.Unlock()

	e.mu.Lock()
	alreadyInit := e.sink != nil
	devID := e.audioDeviceID
	enh := e.audioEnhancements
	e.mu.Unlock()
	if alreadyInit {
		return nil
	}
	sink, err := newAudioSink(devID, enh)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.sink = sink
	e.mu.Unlock()
	return nil
}

// SetOutputConfig updates the preferred WASAPI output device and audio enhancements mode,
// hot-switching live playback mid-song without resetting the active decoder/timeline.
func (e *Engine) SetOutputConfig(deviceID string, enhancements bool) error {
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = "default"
	}
	e.speakerOpMu.Lock()
	defer e.speakerOpMu.Unlock()

	e.mu.Lock()
	e.audioDeviceID = dev
	e.audioEnhancements = enhancements
	sink := e.sink
	e.mu.Unlock()

	if sink != nil {
		return sink.SetOutputConfig(dev, enhancements)
	}
	return nil
}

// ActiveDeviceID returns the currently active WASAPI endpoint ID (or configured preference).
func (e *Engine) ActiveDeviceID() string {
	e.mu.Lock()
	sink := e.sink
	pref := e.audioDeviceID
	e.mu.Unlock()
	if sink != nil {
		return sink.ActiveDeviceID()
	}
	if pref != "" {
		return pref
	}
	return "default"
}

func volumeToGain(v float64) (gain float64, silent bool) {
	if v <= 0.001 {
		return 0, true
	}
	if v > 1 {
		v = 1
	}
	// Base 2: -5..0 gives smooth perceptual curve.
	return math.Log2(v) * 1.5, false
}

func (e *Engine) SetVolume(v float64) {
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	e.mu.Lock()
	e.volumeLevel = v
	vol := e.vol
	sink := e.sink
	curGen := e.gen.Load()
	e.mu.Unlock()

	if vol != nil && sink != nil {
		gain, silent := volumeToGain(v)
		sink.Lock()
		if e.gen.Load() == curGen {
			vol.Volume = gain
			vol.Silent = silent
		}
		sink.Unlock()
	}
}

func (e *Engine) Volume() float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.volumeLevel
}

func (e *Engine) IsPlaying() bool {
	return e.playing.Load()
}

func (e *Engine) PlayURL(rawURL, extHint string, fallbackDurationMs int64) error {
	return e.PlayTrack(0, "", fallbackDurationMs, func() (string, string, error) {
		return rawURL, extHint, nil
	})
}

// PreparePlay increments the playback generation, stops any previous track, and marks
// the engine as pending so Pause/Resume calls during buffering are preserved.
func (e *Engine) PreparePlay(fallbackDurationMs int64) uint64 {
	e.mu.Lock()
	myGen := e.gen.Add(1)
	prev := e.detachLocked()
	e.pending = true
	e.pendingPaused = false
	e.durationMs = fallbackDurationMs
	e.mu.Unlock()

	e.cleanupDetached(prev)
	return myGen
}

// PlayTrack plays an audio track, hitting the persistent disk cache when available or
// resolving and progressively caching the stream via resolveURL on miss.
func (e *Engine) PlayTrack(trackID int64, quality string, fallbackDurationMs int64, resolveURL func() (rawURL, extHint string, err error)) error {
	myGen := e.PreparePlay(fallbackDurationMs)
	return e.PlayTrackWithGen(myGen, trackID, quality, fallbackDurationMs, func(_ context.Context) (protocol.ResolvedStream, error) {
		rawURL, extHint, err := resolveURL()
		if err != nil {
			return protocol.ResolvedStream{}, err
		}
		return protocol.ResolvedStream{
			URL:           rawURL,
			Ext:           extHint,
			ActualQuality: quality,
		}, nil
	})
}

// PlayTrackWithGen plays an audio track bound to a generation prepared by PreparePlay.
func (e *Engine) PlayTrackWithGen(myGen uint64, trackID int64, quality string, fallbackDurationMs int64, resolve func(ctx context.Context) (protocol.ResolvedStream, error)) error {
	ctx, cancel := context.WithCancel(context.Background())

	e.mu.Lock()
	if myGen == 0 || e.gen.Load() != myGen {
		e.mu.Unlock()
		cancel()
		return nil
	}
	e.pendingCancel = cancel
	volLevel := e.volumeLevel
	if e.durationMs <= 0 && fallbackDurationMs > 0 {
		e.durationMs = fallbackDurationMs
	}
	e.mu.Unlock()

	if err := e.ensureSpeaker(); err != nil {
		cancel()
		e.clearPendingIfGen(myGen)
		return err
	}

	tryCached := func(cachedPath string) (bool, error) {
		if e.gen.Load() != myGen {
			cancel()
			e.clearPendingIfGen(myGen)
			return true, nil
		}
		f, err := os.Open(cachedPath)
		if err != nil {
			return false, nil
		}
		e.cache.AcquireActive(cachedPath)
		hdr := make([]byte, 64)
		n, _ := f.Read(hdr)
		_, _ = f.Seek(0, io.SeekStart)
		formatKind := detectFormat(hdr[:n], strings.TrimPrefix(filepath.Ext(cachedPath), "."), cachedPath)
		decoded, format, decErr := decodeAudioReader(formatKind, f)
		if decErr == nil {
			cancel()
			return true, e.startDecodedWithMeta(nil, myGen, f, nil, cachedPath, decoded, format, volLevel, fallbackDurationMs)
		}
		_ = f.Close()
		e.cache.ReleaseActive(cachedPath)
		e.cache.Invalidate(cachedPath)
		return false, nil
	}

	if cachedPath, ok := e.cache.Lookup(trackID, quality); ok {
		if handled, err := tryCached(cachedPath); handled {
			return err
		}
	}

	if e.gen.Load() != myGen {
		cancel()
		e.clearPendingIfGen(myGen)
		return nil
	}

	stream, err := resolve(ctx)
	if err != nil {
		cancel()
		e.clearPendingIfGen(myGen)
		if e.gen.Load() != myGen {
			return nil
		}
		return err
	}
	if e.gen.Load() != myGen {
		cancel()
		e.clearPendingIfGen(myGen)
		return nil
	}

	cacheQuality := strings.TrimSpace(stream.ActualQuality)
	if cacheQuality == "" {
		cacheQuality = quality
	}
	if !stream.IsTrial && cacheQuality != quality {
		if cachedPath, ok := e.cache.Lookup(trackID, cacheQuality); ok {
			if handled, err := tryCached(cachedPath); handled {
				return err
			}
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, stream.URL, nil)
	if err != nil {
		cancel()
		e.clearPendingIfGen(myGen)
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	resp, err := e.httpClient.Do(req)
	if err != nil {
		cancel()
		e.clearPendingIfGen(myGen)
		if e.gen.Load() != myGen {
			return nil
		}
		return err
	}
	if resp.StatusCode >= 400 {
		resp.Body.Close()
		cancel()
		e.clearPendingIfGen(myGen)
		return fmt.Errorf("audio download http %d", resp.StatusCode)
	}

	tmpFile, cacheDir, stem, err := e.cache.PrepareTemp(trackID, cacheQuality)
	if err != nil {
		resp.Body.Close()
		cancel()
		e.clearPendingIfGen(myGen)
		return err
	}
	pf := newProgressiveFileFromFile(tmpFile, resp.ContentLength)
	pf.fallbackDurationMs = fallbackDurationMs
	if stem != "" {
		pf.onAbort = e.cache.ReleaseActive
	}

	e.mu.Lock()
	if e.gen.Load() != myGen {
		e.mu.Unlock()
		resp.Body.Close()
		cancel()
		_ = pf.Close()
		return nil
	}
	e.pendingFile = pf
	e.mu.Unlock()

	go func() {
		defer resp.Body.Close()
		pf.consumeWithCancel(ctx, cancel, resp.Body)
	}()

	// Wait until enough header bytes are buffered or EOF/error occurs.
	if err := pf.waitForBytes(ctx, 96*1024); err != nil {
		cancel()
		_ = pf.Close()
		e.clearPendingIfGen(myGen)
		if e.gen.Load() != myGen {
			return nil
		}
		return err
	}

	if e.gen.Load() != myGen {
		cancel()
		_ = pf.Close()
		return nil
	}

	formatKind := detectFormat(pf.peekHeader(), stream.Ext, stream.URL)
	pf.mu.Lock()
	pf.formatKind = formatKind
	if !stream.IsTrial && stem != "" && cacheDir != "" {
		pf.cacheDir = cacheDir
		pf.cacheTarget = filepath.Join(cacheDir, stem+"."+formatKind)
		pf.onCommit = e.cache.CommitTemp
	}
	pf.mu.Unlock()

	var decoded beep.StreamSeekCloser
	var format beep.Format
	if (formatKind == "mp3" || formatKind == "ogg") && !pf.isEOF() {
		seqView := &progressiveSeqView{pf: pf}
		dec, fmtInfo, decErr := decodeAudioReader(formatKind, seqView)
		if decErr != nil {
			cancel()
			_ = pf.Close()
			e.clearPendingIfGen(myGen)
			if e.gen.Load() != myGen {
				return nil
			}
			return fmt.Errorf("decode %s failed: %w", formatKind, decErr)
		}
		decoded = &progressiveStreamWrapper{
			formatKind:         formatKind,
			pf:                 pf,
			format:             fmtInfo,
			fallbackDurationMs: fallbackDurationMs,
			cur:                dec,
		}
		format = fmtInfo
	} else {
		_, _ = pf.Seek(0, io.SeekStart)
		dec, fmtInfo, decErr := decodeAudioReader(formatKind, pf)
		if decErr != nil {
			cancel()
			_ = pf.Close()
			e.clearPendingIfGen(myGen)
			if e.gen.Load() != myGen {
				return nil
			}
			return fmt.Errorf("decode %s failed: %w", formatKind, decErr)
		}
		decoded = dec
		format = fmtInfo
	}

	return e.startDecodedWithMeta(cancel, myGen, pf, pf, "", decoded, format, volLevel, fallbackDurationMs)
}

func decodeAudioReader(formatKind string, r io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error) {
	switch formatKind {
	case "flac":
		return flac.Decode(r)
	case "ogg":
		return vorbis.Decode(r)
	case "wav":
		return wav.Decode(r)
	default:
		return mp3.Decode(r)
	}
}

func (e *Engine) startDecoded(cancel context.CancelFunc, myGen uint64, closer io.Closer, cachePath string, decoded beep.StreamSeekCloser, format beep.Format, volLevel float64) error {
	pf, _ := closer.(*progressiveFile)
	return e.startDecodedWithMeta(cancel, myGen, closer, pf, cachePath, decoded, format, volLevel, 0)
}

func (e *Engine) startDecodedWithMeta(cancel context.CancelFunc, myGen uint64, closer io.Closer, pf *progressiveFile, cachePath string, decoded beep.StreamSeekCloser, format beep.Format, volLevel float64, fallbackDurationMs int64) error {
	if pf != nil && fallbackDurationMs >= 60_000 && format.SampleRate > 0 && decoded.Len() > 0 {
		if w, isWrapper := decoded.(*progressiveStreamWrapper); !isWrapper || w.isUpgraded() {
			knownDurMs := format.SampleRate.D(decoded.Len()).Milliseconds()
			if knownDurMs < fallbackDurationMs-15_000 {
				pf.disableCommit()
			}
		}
	}

	var root beep.Streamer = decoded
	if format.SampleRate != outputSampleRate && format.SampleRate > 0 {
		root = beep.Resample(4, format.SampleRate, outputSampleRate, decoded)
	}
	gain, silent := volumeToGain(volLevel)
	vol := &effects.Volume{
		Streamer: root,
		Base:     2,
		Volume:   gain,
		Silent:   silent,
	}
	ctrl := &beep.Ctrl{
		Streamer: vol,
		Paused:   false,
	}

	e.speakerOpMu.Lock()
	defer e.speakerOpMu.Unlock()

	e.mu.Lock()
	if e.gen.Load() != myGen || e.sink == nil {
		e.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		_ = decoded.Close()
		if closer != nil && io.Closer(decoded) != closer {
			_ = closer.Close()
		}
		if cachePath != "" {
			e.cache.ReleaseActive(cachePath)
		}
		return nil
	}
	sink := e.sink
	paused := e.pendingPaused
	ctrl.Paused = paused
	e.pending = false
	e.pendingPaused = false
	e.pendingCancel = nil
	e.pendingFile = nil
	e.cancelDL = cancel
	e.streamCloser = closer
	e.streamFile = pf
	e.streamCachePath = cachePath
	e.streamer = decoded
	e.format = format
	e.vol = vol
	e.ctrl = ctrl
	e.playing.Store(!paused)
	if format.SampleRate > 0 && decoded.Len() > 0 {
		e.durationMs = format.SampleRate.D(decoded.Len()).Milliseconds()
	}
	cb := e.onEnded
	errCb := e.onStreamError
	e.mu.Unlock()

	sink.Play(beep.Seq(ctrl, beep.Callback(func() {
		if e.gen.Load() != myGen {
			return
		}
		e.playing.Store(false)
		streamErr := decoded.Err()
		if streamErr == nil && pf != nil {
			streamErr = pf.streamErr()
		}
		if streamErr != nil {
			go func() {
				e.mu.Lock()
				var d detachedState
				hasDetached := false
				if e.gen.Load() == myGen {
					d = e.detachLocked()
					hasDetached = true
				}
				e.mu.Unlock()
				if hasDetached {
					e.cleanupDetached(d)
				}
				if cachePath != "" {
					e.cache.Invalidate(cachePath)
				}
				if errCb != nil {
					errCb(streamErr)
				}
			}()
			return
		}
		if cb != nil {
			go cb()
		}
	})))

	return nil
}

func (e *Engine) clearPendingIfGen(gen uint64) {
	e.mu.Lock()
	if e.gen.Load() == gen {
		e.pending = false
		e.pendingPaused = false
		e.pendingCancel = nil
		e.pendingFile = nil
	}
	e.mu.Unlock()
}

// IsPending reports whether a track is currently buffering/resolving before playback starts.
func (e *Engine) IsPending() bool {
	e.mu.Lock()
	pending := e.pending && e.ctrl == nil
	e.mu.Unlock()
	return pending
}

func (e *Engine) Pause() {
	e.mu.Lock()
	ctrl := e.ctrl
	sink := e.sink
	curGen := e.gen.Load()
	if e.pending && ctrl == nil {
		e.pendingPaused = true
	}
	e.playing.Store(false)
	e.mu.Unlock()
	if ctrl != nil && sink != nil {
		sink.Lock()
		if e.gen.Load() == curGen {
			ctrl.Paused = true
		}
		sink.Unlock()
	}
}

func (e *Engine) Resume() {
	e.mu.Lock()
	ctrl := e.ctrl
	sink := e.sink
	curGen := e.gen.Load()
	if e.pending && ctrl == nil {
		e.pendingPaused = false
	}
	if ctrl != nil {
		e.playing.Store(true)
	}
	e.mu.Unlock()
	if ctrl != nil && sink != nil {
		sink.Lock()
		if e.gen.Load() == curGen {
			ctrl.Paused = false
		}
		sink.Unlock()
	}
}

func (e *Engine) Toggle() bool {
	e.mu.Lock()
	playing := e.playing.Load()
	ctrl := e.ctrl
	pending := e.pending
	pendingPaused := e.pendingPaused
	e.mu.Unlock()
	if ctrl == nil {
		if pending {
			if pendingPaused {
				e.Resume()
				return true
			}
			e.Pause()
			return false
		}
		return false
	}
	if playing {
		e.Pause()
		return false
	}
	e.Resume()
	return true
}

func (e *Engine) SeekMs(ms int64) error {
	if ms < 0 {
		ms = 0
	}
	e.mu.Lock()
	st := e.streamer
	sink := e.sink
	fmtInfo := e.format
	pf := e.streamFile
	vol := e.vol
	durMs := e.durationMs
	waitDur := e.seekWaitTimeout
	curGen := e.gen.Load()
	e.mu.Unlock()
	if st == nil || sink == nil || fmtInfo.SampleRate <= 0 {
		return nil
	}
	if waitDur <= 0 {
		waitDur = 4 * time.Second
	}

	if pf != nil && !pf.isEOF() {
		_, isWrapper := st.(*progressiveStreamWrapper)
		total, _, _, _, _ := pf.progress()
		if durMs <= 0 && st.Len() > 0 {
			durMs = fmtInfo.SampleRate.D(st.Len()).Milliseconds()
		}
		var targetBytes int64
		needEOF := isWrapper || total <= 0 || durMs <= 0
		if !needEOF {
			targetBytes = (total*ms)/durMs + 64*1024
			if targetBytes > total {
				targetBytes = total
			}
		}
		pf.waitForSeek(waitDur, targetBytes, needEOF, func() bool {
			return e.gen.Load() == curGen
		})
		if e.gen.Load() != curGen {
			return nil
		}
	}

	target := fmtInfo.SampleRate.N(time.Duration(ms) * time.Millisecond)
	sink.Lock()
	if e.gen.Load() != curGen {
		sink.Unlock()
		return nil
	}
	if pf != nil {
		pf.nonBlocking.Store(true)
	}
	maxLen := st.Len()
	if maxLen > 0 && target >= maxLen {
		target = maxLen - 1
	}
	if target < 0 {
		target = 0
	}
	err := st.Seek(target)
	if err == nil && fmtInfo.SampleRate != outputSampleRate && fmtInfo.SampleRate > 0 && vol != nil {
		vol.Streamer = beep.Resample(4, fmtInfo.SampleRate, outputSampleRate, st)
	}
	if pf != nil {
		pf.nonBlocking.Store(false)
	}
	sink.Unlock()
	return err
}

func (e *Engine) PositionMs() (posMs int64, durMs int64, playing bool) {
	e.mu.Lock()
	st := e.streamer
	sink := e.sink
	fmtInfo := e.format
	playing = e.playing.Load()
	durMs = e.durationMs
	curGen := e.gen.Load()
	e.mu.Unlock()
	if st == nil || sink == nil || fmtInfo.SampleRate <= 0 {
		return 0, durMs, playing
	}
	sink.Lock()
	if e.gen.Load() != curGen {
		sink.Unlock()
		return 0, durMs, false
	}
	pos := st.Position()
	total := st.Len()
	sink.Unlock()
	posMs = fmtInfo.SampleRate.D(pos).Milliseconds()
	if total > 0 {
		durMs = fmtInfo.SampleRate.D(total).Milliseconds()
	}
	return posMs, durMs, playing
}

func (e *Engine) Stop() {
	e.mu.Lock()
	e.gen.Add(1)
	d := e.detachLocked()
	e.mu.Unlock()
	e.cleanupDetached(d)
}

func (e *Engine) Close() {
	e.Stop()
	e.speakerOpMu.Lock()
	e.mu.Lock()
	sink := e.sink
	e.sink = nil
	e.mu.Unlock()
	if sink != nil {
		_ = sink.Close()
	}
	e.speakerOpMu.Unlock()
}

func (e *Engine) detachLocked() detachedState {
	e.playing.Store(false)
	e.pending = false
	e.pendingPaused = false
	d := detachedState{
		sink:            e.sink,
		cancelDL:        e.cancelDL,
		pendingCancel:   e.pendingCancel,
		streamCloser:    e.streamCloser,
		streamCachePath: e.streamCachePath,
		pendingFile:     e.pendingFile,
		streamer:        e.streamer,
	}
	e.cancelDL = nil
	e.pendingCancel = nil
	e.streamCloser = nil
	e.streamFile = nil
	e.streamCachePath = ""
	e.pendingFile = nil
	e.streamer = nil
	e.ctrl = nil
	e.vol = nil
	return d
}

func (e *Engine) cleanupDetached(d detachedState) {
	// Cancel downloads and close stream resources BEFORE sink.Clear() so any
	// audio/seek goroutine holding sink lock unblocks from p.cond.Wait() immediately.
	if d.cancelDL != nil {
		d.cancelDL()
	}
	if d.pendingCancel != nil {
		d.pendingCancel()
	}
	if d.streamCloser != nil {
		_ = d.streamCloser.Close()
	}
	if d.streamCachePath != "" {
		e.cache.ReleaseActive(d.streamCachePath)
	}
	if d.pendingFile != nil && io.Closer(d.pendingFile) != d.streamCloser {
		_ = d.pendingFile.Close()
	}
	if d.sink != nil {
		e.speakerOpMu.Lock()
		d.sink.Clear()
		e.speakerOpMu.Unlock()
	}
	if d.streamer != nil {
		_ = d.streamer.Close()
	}
}

func detectFormat(hdr []byte, extHint, rawURL string) string {
	if len(hdr) >= 4 {
		if bytes.HasPrefix(hdr, []byte("fLaC")) {
			return "flac"
		}
		if bytes.HasPrefix(hdr, []byte("OggS")) {
			return "ogg"
		}
		if bytes.HasPrefix(hdr, []byte("RIFF")) {
			return "wav"
		}
		if bytes.HasPrefix(hdr, []byte("ID3")) {
			return "mp3"
		}
	}
	hint := strings.ToLower(extHint)
	if hint == "flac" || hint == "ogg" || hint == "wav" || hint == "mp3" {
		return hint
	}
	lowerURL := strings.ToLower(rawURL)
	switch {
	case strings.Contains(lowerURL, ".flac"):
		return "flac"
	case strings.Contains(lowerURL, ".ogg"):
		return "ogg"
	case strings.Contains(lowerURL, ".wav"):
		return "wav"
	default:
		return "mp3"
	}
}

var errStreamBuffering = errors.New("stream still buffering")

// progressiveStreamWrapper allows MP3 and OGG streams to start decoding sequentially at 96 KB
// and upgrade to a seekable decoder once the underlying progressiveFile reaches EOF.
type progressiveStreamWrapper struct {
	mu                 sync.Mutex
	formatKind         string
	pf                 *progressiveFile
	format             beep.Format
	fallbackDurationMs int64
	cur                beep.StreamSeekCloser
	upgraded           bool
}

func (w *progressiveStreamWrapper) isUpgraded() bool {
	w.mu.Lock()
	u := w.upgraded
	w.mu.Unlock()
	return u
}

func (w *progressiveStreamWrapper) Stream(samples [][2]float64) (int, bool) {
	w.mu.Lock()
	cur := w.cur
	w.mu.Unlock()
	if cur == nil {
		return 0, false
	}
	return cur.Stream(samples)
}

func (w *progressiveStreamWrapper) Err() error {
	w.mu.Lock()
	cur := w.cur
	w.mu.Unlock()
	if cur == nil {
		return nil
	}
	return cur.Err()
}

func (w *progressiveStreamWrapper) Len() int {
	w.mu.Lock()
	upgraded := w.upgraded
	cur := w.cur
	sr := w.format.SampleRate
	fbMs := w.fallbackDurationMs
	w.mu.Unlock()
	if upgraded && cur != nil {
		return cur.Len()
	}
	if cur != nil {
		if l := cur.Len(); l > 0 {
			return l
		}
	}
	if sr > 0 && fbMs > 0 {
		return sr.N(time.Duration(fbMs) * time.Millisecond)
	}
	return 0
}

func (w *progressiveStreamWrapper) Position() int {
	w.mu.Lock()
	cur := w.cur
	w.mu.Unlock()
	if cur == nil {
		return 0
	}
	return cur.Position()
}

func (w *progressiveStreamWrapper) Seek(p int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cur == nil {
		return os.ErrClosed
	}
	if w.upgraded {
		if maxLen := w.cur.Len(); maxLen > 0 && p >= maxLen {
			p = maxLen - 1
		}
		if p < 0 {
			p = 0
		}
		return w.cur.Seek(p)
	}
	if dlErr := w.pf.streamErr(); dlErr != nil {
		return dlErr
	}
	if !w.pf.isEOF() {
		return errStreamBuffering
	}
	sv := &progressiveSeekView{pf: w.pf}
	nextDec, nextFmt, err := decodeAudioReader(w.formatKind, sv)
	if err != nil {
		return err
	}
	if maxLen := nextDec.Len(); maxLen > 0 && p >= maxLen {
		p = maxLen - 1
	}
	if p < 0 {
		p = 0
	}
	if err := nextDec.Seek(p); err != nil {
		_ = nextDec.Close()
		return err
	}
	_ = w.cur.Close()
	w.cur = nextDec
	w.upgraded = true
	if nextFmt.SampleRate > 0 {
		w.format = nextFmt
	}
	return nil
}

func (w *progressiveStreamWrapper) Close() error {
	w.mu.Lock()
	cur := w.cur
	w.cur = nil
	w.mu.Unlock()
	var err error
	if cur != nil {
		err = cur.Close()
	}
	if w.pf != nil {
		_ = w.pf.Close()
	}
	return err
}

// progressiveSeqView provides an io.ReadCloser (strictly non-io.Seeker) view over progressiveFile.
type progressiveSeqView struct {
	pf  *progressiveFile
	off int64
}

func (v *progressiveSeqView) Read(dst []byte) (int, error) {
	n, err := v.pf.readAt(dst, v.off)
	v.off += int64(n)
	return n, err
}

func (v *progressiveSeqView) Close() error { return nil }

// progressiveSeekView provides an independent io.ReadSeekCloser view over progressiveFile.
type progressiveSeekView struct {
	pf  *progressiveFile
	off int64
}

func (v *progressiveSeekView) Read(dst []byte) (int, error) {
	n, err := v.pf.readAt(dst, v.off)
	v.off += int64(n)
	return n, err
}

func (v *progressiveSeekView) Seek(offset int64, whence int) (int64, error) {
	var target int64
	switch whence {
	case io.SeekStart:
		target = offset
	case io.SeekCurrent:
		target = v.off + offset
	case io.SeekEnd:
		sz, err := v.pf.endSize()
		if err != nil {
			return 0, err
		}
		target = sz + offset
	default:
		return 0, fmt.Errorf("invalid whence %d", whence)
	}
	if target < 0 {
		return 0, fmt.Errorf("negative seek position %d", target)
	}
	v.off = target
	return target, nil
}

func (v *progressiveSeekView) Close() error { return nil }

type boundedPFReader struct {
	pf   *progressiveFile
	size int64
	off  int64
}

func (b *boundedPFReader) Read(dst []byte) (int, error) {
	if b.off >= b.size {
		return 0, io.EOF
	}
	b.pf.mu.Lock()
	if b.pf.closed || b.pf.file == nil {
		b.pf.mu.Unlock()
		return 0, os.ErrClosed
	}
	avail := b.size - b.off
	toRead := len(dst)
	if int64(toRead) > avail {
		toRead = int(avail)
	}
	n, err := b.pf.file.ReadAt(dst[:toRead], b.off)
	b.pf.mu.Unlock()
	b.off += int64(n)
	if b.off >= b.size && (err == nil || err == io.EOF) {
		if n > 0 {
			err = nil
		} else {
			err = io.EOF
		}
	}
	return n, err
}

func (b *boundedPFReader) Seek(offset int64, whence int) (int64, error) {
	var target int64
	switch whence {
	case io.SeekStart:
		target = offset
	case io.SeekCurrent:
		target = b.off + offset
	case io.SeekEnd:
		target = b.size + offset
	default:
		return 0, fmt.Errorf("invalid whence %d", whence)
	}
	if target < 0 {
		return 0, fmt.Errorf("negative seek position %d", target)
	}
	b.off = target
	return target, nil
}

func (b *boundedPFReader) Close() error { return nil }

// progressiveFile provides thread-safe io.ReadSeekCloser over an actively downloading temp file.
type progressiveFile struct {
	mu                 sync.Mutex
	cond               *sync.Cond
	file               *os.File
	path               string
	pos                int64
	written            int64
	totalSize          int64
	eof                bool
	dlErr              error
	closed             bool
	nonBlocking        atomic.Bool
	stallTimeout       time.Duration
	formatKind         string
	fallbackDurationMs int64
	cacheDir           string
	cacheTarget        string
	onCommit           func(tmpPath, targetDir, targetPath string)
	onAbort            func(tmpPath string)
}

func newProgressiveFileFromFile(f *os.File, contentLength int64) *progressiveFile {
	pf := &progressiveFile{
		file:      f,
		path:      f.Name(),
		totalSize: contentLength,
	}
	pf.cond = sync.NewCond(&pf.mu)
	return pf
}

func (p *progressiveFile) isEOF() bool {
	p.mu.Lock()
	eof := p.eof
	p.mu.Unlock()
	return eof
}

func (p *progressiveFile) streamErr() error {
	p.mu.Lock()
	err := p.dlErr
	p.mu.Unlock()
	return err
}

func (p *progressiveFile) progress() (total, written int64, eof bool, dlErr error, closed bool) {
	p.mu.Lock()
	total = p.totalSize
	written = p.written
	eof = p.eof
	dlErr = p.dlErr
	closed = p.closed
	p.mu.Unlock()
	return
}

func (p *progressiveFile) disableCommit() {
	p.mu.Lock()
	p.onCommit = nil
	p.cacheTarget = ""
	p.mu.Unlock()
}

func (p *progressiveFile) endSize() (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for !p.closed && p.totalSize <= 0 && !p.eof {
		if p.nonBlocking.Load() {
			return 0, errStreamBuffering
		}
		p.cond.Wait()
	}
	if p.closed {
		return 0, os.ErrClosed
	}
	sz := p.totalSize
	if p.eof || sz <= 0 {
		sz = p.written
	}
	return sz, nil
}

func (p *progressiveFile) verifyCompleteDuration() {
	p.mu.Lock()
	needCheck := !p.closed && p.dlErr == nil && p.onCommit != nil &&
		p.fallbackDurationMs >= 60_000 && (p.formatKind == "mp3" || p.formatKind == "ogg") && p.written > 4096
	written := p.written
	formatKind := p.formatKind
	fbMs := p.fallbackDurationMs
	p.mu.Unlock()
	if !needCheck {
		return
	}
	dec, fmtInfo, err := decodeAudioReader(formatKind, &boundedPFReader{pf: p, size: written})
	if err != nil {
		p.disableCommit()
		return
	}
	if fmtInfo.SampleRate > 0 && dec.Len() > 0 {
		knownDurMs := fmtInfo.SampleRate.D(dec.Len()).Milliseconds()
		if knownDurMs < fbMs-15_000 {
			p.disableCommit()
		}
	}
	_ = dec.Close()
}

func (p *progressiveFile) consume(ctx context.Context, r io.Reader) {
	p.consumeWithCancel(ctx, nil, r)
}

func (p *progressiveFile) consumeWithCancel(ctx context.Context, cancel context.CancelFunc, r io.Reader) {
	timeout := p.stallTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	var stalled atomic.Bool
	stallErr := fmt.Errorf("audio download stalled after %s", timeout)
	timer := time.AfterFunc(timeout, func() {
		stalled.Store(true)
		p.mu.Lock()
		if !p.closed && !p.eof {
			if p.dlErr == nil {
				p.dlErr = stallErr
			}
			p.eof = true
			p.cond.Broadcast()
		}
		p.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if rc, ok := r.(io.Closer); ok {
			_ = rc.Close()
		}
	})
	defer timer.Stop()

	buf := make([]byte, 32*1024)
	for {
		if stalled.Load() || ctx.Err() != nil {
			p.mu.Lock()
			if p.dlErr == nil {
				if stalled.Load() {
					p.dlErr = stallErr
				} else {
					p.dlErr = ctx.Err()
				}
			}
			p.eof = true
			p.cond.Broadcast()
			p.mu.Unlock()
			return
		}
		n, err := r.Read(buf)
		if n > 0 {
			timer.Reset(timeout)
			p.mu.Lock()
			if !p.closed && p.file != nil {
				wn, werr := p.file.Write(buf[:n])
				if wn > 0 {
					p.written += int64(wn)
				}
				if werr != nil && p.dlErr == nil {
					p.dlErr = werr
				}
				p.cond.Broadcast()
			}
			p.mu.Unlock()
		} else if err == nil {
			time.Sleep(5 * time.Millisecond)
		}
		if err != nil {
			if err == io.EOF && !stalled.Load() {
				p.verifyCompleteDuration()
			}
			p.mu.Lock()
			if err != io.EOF && p.dlErr == nil {
				if stalled.Load() {
					p.dlErr = stallErr
				} else {
					p.dlErr = err
				}
			}
			if p.totalSize <= 0 {
				p.totalSize = p.written
			}
			p.eof = true
			p.cond.Broadcast()
			p.mu.Unlock()
			return
		}
	}
}

func (p *progressiveFile) waitForBytes(ctx context.Context, minBytes int64) error {
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			p.mu.Lock()
			p.cond.Broadcast()
			p.mu.Unlock()
		case <-done:
		}
	}()

	p.mu.Lock()
	defer p.mu.Unlock()
	for !p.closed && !p.eof && p.written < minBytes && ctx.Err() == nil {
		p.cond.Wait()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if p.dlErr != nil && p.written == 0 {
		return p.dlErr
	}
	return nil
}

func (p *progressiveFile) waitForSeek(timeout time.Duration, minBytes int64, needEOF bool, keepWaiting func() bool) {
	waitCtx, waitCancel := context.WithTimeout(context.Background(), timeout)
	defer waitCancel()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-waitCtx.Done():
			p.mu.Lock()
			p.cond.Broadcast()
			p.mu.Unlock()
		case <-done:
		}
	}()

	p.mu.Lock()
	defer p.mu.Unlock()
	for !p.closed && !p.eof && waitCtx.Err() == nil && (keepWaiting == nil || keepWaiting()) {
		if !needEOF && minBytes > 0 && p.written >= minBytes {
			break
		}
		p.cond.Wait()
	}
}

func (p *progressiveFile) peekHeader() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.file == nil || p.written == 0 {
		return nil
	}
	n := int(min64(64, p.written))
	buf := make([]byte, n)
	rn, _ := p.file.ReadAt(buf, 0)
	return buf[:rn]
}

func (p *progressiveFile) readAt(dst []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("negative read offset %d", off)
	}
	if len(dst) == 0 {
		return 0, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for !p.closed && !p.eof && off >= p.written {
		if p.nonBlocking.Load() {
			return 0, errStreamBuffering
		}
		p.cond.Wait()
	}
	if p.closed {
		return 0, os.ErrClosed
	}
	if off >= p.written {
		if p.dlErr != nil {
			return 0, p.dlErr
		}
		return 0, io.EOF
	}
	avail := p.written - off
	toRead := len(dst)
	if int64(toRead) > avail {
		toRead = int(avail)
	}
	n, err := p.file.ReadAt(dst[:toRead], off)
	if err == io.EOF && (!p.eof || n > 0) {
		err = nil
	}
	return n, err
}

func (p *progressiveFile) Read(dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for !p.closed && !p.eof && p.pos >= p.written {
		if p.nonBlocking.Load() {
			return 0, errStreamBuffering
		}
		p.cond.Wait()
	}
	if p.closed {
		return 0, os.ErrClosed
	}
	if p.pos >= p.written {
		if p.dlErr != nil {
			return 0, p.dlErr
		}
		return 0, io.EOF
	}
	avail := p.written - p.pos
	toRead := len(dst)
	if int64(toRead) > avail {
		toRead = int(avail)
	}
	n, err := p.file.ReadAt(dst[:toRead], p.pos)
	p.pos += int64(n)
	if err == io.EOF && (!p.eof || n > 0) {
		err = nil
	}
	return n, err
}

func (p *progressiveFile) Seek(offset int64, whence int) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0, os.ErrClosed
	}
	var target int64
	switch whence {
	case io.SeekStart:
		target = offset
	case io.SeekCurrent:
		target = p.pos + offset
	case io.SeekEnd:
		for !p.closed && p.totalSize <= 0 && !p.eof {
			if p.nonBlocking.Load() {
				return 0, errStreamBuffering
			}
			p.cond.Wait()
		}
		if p.closed {
			return 0, os.ErrClosed
		}
		sz := p.totalSize
		if p.eof || sz <= 0 {
			sz = p.written
		}
		target = sz + offset
	default:
		return 0, fmt.Errorf("invalid whence %d", whence)
	}
	if target < 0 {
		return 0, fmt.Errorf("negative seek position %d", target)
	}
	p.pos = target
	return target, nil
}

func (p *progressiveFile) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.cond.Broadcast()
	var err error
	if p.file != nil {
		err = p.file.Close()
		p.file = nil
	}
	complete := p.eof && p.dlErr == nil && p.written > 4096 && (p.totalSize <= 0 || p.written >= p.totalSize)
	tmpPath := p.path
	cacheDir := p.cacheDir
	cacheTarget := p.cacheTarget
	onCommit := p.onCommit
	onAbort := p.onAbort
	p.mu.Unlock()

	if tmpPath != "" {
		if complete && cacheTarget != "" && onCommit != nil {
			onCommit(tmpPath, cacheDir, cacheTarget)
		} else {
			if onAbort != nil {
				onAbort(tmpPath)
			}
			_ = os.Remove(tmpPath)
		}
	}
	return err
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
