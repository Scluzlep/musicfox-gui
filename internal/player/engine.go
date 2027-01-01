package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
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

var audioDiagnostic = log.Printf

const outputSampleRate = beep.SampleRate(44100)

var androidOutputRateHz atomic.Int32

// SetAndroidOutputSampleRate configures the hardware output sample rate used on Android.
func SetAndroidOutputSampleRate(hz int) {
	if hz <= 0 {
		hz = 48000
	} else if hz < 44100 {
		hz = 44100
	} else if hz > 96000 {
		hz = 96000
	}
	androidOutputRateHz.Store(int32(hz))
}

func outputSampleRateForPlatform() beep.SampleRate {
	if runtime.GOOS == "android" {
		if hz := int(androidOutputRateHz.Load()); hz >= 44100 && hz <= 96000 {
			return beep.SampleRate(hz)
		}
		return beep.SampleRate(48000)
	}
	return outputSampleRate
}

type audioSink interface {
	Lock()
	Unlock()
	Play(s beep.Streamer)
	Clear()
	Close() error
	SetOutputConfig(deviceID string, enhancements bool) error
	ActiveDeviceID() string
}

func sinkRate(s audioSink) beep.SampleRate {
	if v, ok := s.(interface{ OutputRate() beep.SampleRate }); ok {
		return v.OutputRate()
	}
	return outputSampleRateForPlatform()
}

type playbackStateSink interface {
	SetPlaybackActive(active bool)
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
	bassOpMu          sync.Mutex
	gen               atomic.Uint64
	playing           atomic.Bool
	sink              audioSink
	audioEngineMode   string
	audioDeviceID     string
	audioEnhancements bool
	bassAPI           bassAPI
	bassInited        bool
	bassDefaultDev    int
	bassDevs          map[int]bool
	bass              *bassTrack

	ctrl            *beep.Ctrl
	vol             *effects.Volume
	loud            *loudnessStreamer
	pcmBuf          *asyncPCMBuffer
	streamer        beep.StreamSeekCloser
	format          beep.Format
	streamCloser    io.Closer
	streamFile      *progressiveFile
	streamCachePath string
	cancelDL        context.CancelFunc

	loudnessEnabled atomic.Bool
	loudGen         uint64
	loudInfo        LoudnessInfo
	loudValid       bool
	closed          bool
	analyzeCtx      context.Context
	analyzeCancel   context.CancelFunc
	analyzeWg       sync.WaitGroup
	cleanupWg       sync.WaitGroup

	pending       bool
	pendingPaused bool
	pendingSeekMs int64
	pendingCancel context.CancelFunc
	pendingFile   *progressiveFile

	cache              *AudioCache
	volumeLevel        float64
	durationMs         int64
	seekWaitTimeout    time.Duration
	onEnded            func()
	onStreamError      func(err error)
	onDownloadComplete func()
	systemProxy        atomic.Bool
	httpTrans          *http.Transport
	httpClient         *http.Client

	prefetchMu     sync.Mutex
	prefetchID     uint64
	prefetchTrack  int64
	prefetchQual   string
	prefetchCancel context.CancelFunc
	prefetchDone   chan struct{}
}

type detachedState struct {
	sink            audioSink
	bass            *bassTrack
	cancelDL        context.CancelFunc
	pendingCancel   context.CancelFunc
	streamCloser    io.Closer
	streamCachePath string
	pendingFile     *progressiveFile
	pcmBuf          *asyncPCMBuffer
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
	analyzeCtx, analyzeCancel := context.WithCancel(context.Background())
	e := &Engine{
		audioEngineMode: "auto",
		audioDeviceID:   "default",
		bassDefaultDev:  -1,
		volumeLevel:     initialVolume,
		onEnded:       onEnded,
		httpTrans:     tr,
		cache:         NewAudioCache("", 0, nil),
		analyzeCtx:    analyzeCtx,
		analyzeCancel: analyzeCancel,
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

// SetOnDownloadComplete registers a callback invoked once the active track is cached or finishes downloading.
func (e *Engine) SetOnDownloadComplete(fn func()) {
	e.mu.Lock()
	e.onDownloadComplete = fn
	e.mu.Unlock()
}

func (e *Engine) notifyDownloadComplete(expectedGen uint64) {
	if expectedGen != 0 && e.gen.Load() != expectedGen {
		return
	}
	e.mu.Lock()
	cb := e.onDownloadComplete
	e.mu.Unlock()
	if cb != nil {
		go cb()
	}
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
	e.cancelPrefetch(true)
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
	bt := e.bass
	mode := e.audioEngineMode
	e.mu.Unlock()

	if bt != nil && mode != "legacy" {
		if reqDev, ok := e.resolveBassDevice(bt.api, dev); ok {
			if actualDev, err := e.ensureBassDeviceInit(bt.api, reqDev); err == nil && actualDev >= 0 {
				if h := bt.currentHandle(); h != 0 {
					if err := bt.api.ChannelSetDevice(h, uint32(actualDev)); err == nil {
						bt.mu.Lock()
						bt.deviceID = actualDev
						bt.mu.Unlock()
					}
				}
			}
		}
	}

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
	bt := e.bass
	curGen := e.gen.Load()
	e.mu.Unlock()

	if bt != nil && e.gen.Load() == curGen {
		bt.SetVolume(v)
	}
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

// SetLoudnessNormalization toggles ITU-R BS.1770-4 loudness normalization on the live stream without reopening it.
func (e *Engine) SetLoudnessNormalization(enabled bool) {
	e.loudnessEnabled.Store(enabled)
	e.mu.Lock()
	loud := e.loud
	bt := e.bass
	e.mu.Unlock()
	if loud != nil {
		loud.SetEnabled(enabled)
	}
	if bt != nil {
		bt.SetLoudness(enabled, 0, 0, false)
	}
}

// LoudnessNormalization reports whether loudness normalization is enabled.
func (e *Engine) LoudnessNormalization() bool {
	return e.loudnessEnabled.Load()
}

func (e *Engine) applyAnalyzedLoudness(myGen uint64, gainDB, peak float64) {
	if myGen == 0 {
		return
	}
	e.mu.Lock()
	if e.gen.Load() == myGen {
		e.loudGen = myGen
		e.loudInfo = LoudnessInfo{GainDB: gainDB, Peak: peak}
		e.loudValid = true
		if e.loud != nil {
			e.loud.SetGain(gainDB, peak)
		}
		if e.bass != nil {
			e.bass.SetLoudness(e.loudnessEnabled.Load(), gainDB, peak, true)
		}
	}
	e.mu.Unlock()
}

func (e *Engine) startAnalyzeCachedTrack(myGen uint64, trackID int64, cachedPath, formatKind string) {
	if trackID <= 0 || cachedPath == "" || myGen == 0 {
		return
	}
	e.mu.Lock()
	if e.closed || e.gen.Load() != myGen {
		e.mu.Unlock()
		return
	}
	e.cache.AcquireActive(cachedPath)
	e.analyzeWg.Add(1)
	ctx := e.analyzeCtx
	e.mu.Unlock()

	go func() {
		defer e.analyzeWg.Done()
		defer e.cache.ReleaseActive(cachedPath)
		gainDB, peak, ok := analyzeFileLoudnessCtx(ctx, cachedPath, formatKind)
		if !ok {
			return
		}
		e.cache.SaveLoudness(trackID, gainDB, peak)
		e.applyAnalyzedLoudness(myGen, gainDB, peak)
	}()
}

func (e *Engine) analyzeDownloadedPF(myGen uint64, trackID int64, pf *progressiveFile, formatKind string, fallbackDurationMs int64, saveToCache bool) {
	if pf == nil || myGen == 0 {
		return
	}
	if trackID > 0 {
		if info, ok := e.cache.GetLoudness(trackID); ok {
			e.applyAnalyzedLoudness(myGen, info.GainDB, info.Peak)
			return
		}
	}

	e.mu.Lock()
	if e.closed || e.gen.Load() != myGen {
		e.mu.Unlock()
		return
	}
	pf.mu.Lock()
	closed := pf.closed
	dlErr := pf.dlErr
	written := pf.written
	cacheTarget := pf.cacheTarget
	hasCommit := pf.onCommit != nil
	pf.mu.Unlock()
	if closed || dlErr != nil || written <= 4096 {
		e.mu.Unlock()
		return
	}
	e.analyzeWg.Add(1)
	ctx := e.analyzeCtx
	e.mu.Unlock()

	defer e.analyzeWg.Done()

	gainDB, peak, durMs, ok := analyzeReaderLoudnessCtx(ctx, &boundedPFReader{pf: pf, size: written}, formatKind)
	if !ok {
		return
	}
	truncated := fallbackDurationMs >= 60_000 && durMs > 0 && durMs < fallbackDurationMs-15_000
	if saveToCache && !truncated && hasCommit && cacheTarget != "" && trackID > 0 {
		e.cache.SaveLoudness(trackID, gainDB, peak)
	}
	e.applyAnalyzedLoudness(myGen, gainDB, peak)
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
	return e.PreparePlayAt(fallbackDurationMs, 0)
}

// PreparePlayAt behaves like PreparePlay and records an initial seek offset (in ms) applied before decoding starts.
func (e *Engine) PreparePlayAt(fallbackDurationMs, initialSeekMs int64) uint64 {
	myGen, cleanup := e.PreparePlayAtAsync(fallbackDurationMs, initialSeekMs)
	cleanup()
	return myGen
}

// PreparePlayAtAsync increments the playback generation and detaches any previous track
// without blocking on slow stream/sink cleanup. Callers must run the returned cleanup
// function outside any outer service locks.
func (e *Engine) PreparePlayAtAsync(fallbackDurationMs, initialSeekMs int64) (uint64, func()) {
	if initialSeekMs < 0 {
		initialSeekMs = 0
	}
	e.CancelPrefetch()
	e.mu.Lock()
	myGen := e.gen.Add(1)
	prev := e.detachLocked()
	e.pending = true
	e.pendingPaused = false
	e.pendingSeekMs = initialSeekMs
	e.durationMs = fallbackDurationMs
	e.mu.Unlock()

	if prev.cancelDL != nil {
		prev.cancelDL()
	}
	if prev.pendingCancel != nil {
		prev.pendingCancel()
	}
	if prev.pcmBuf != nil {
		prev.pcmBuf.SignalStop()
	}
	if prev.bass != nil {
		prev.bass.AbortIO()
	}

	var once sync.Once
	return myGen, func() {
		once.Do(func() {
			e.cleanupDetached(prev)
		})
	}
}

// HasLoadedTrack reports whether a track is buffering or actively loaded into the player.
func (e *Engine) HasLoadedTrack() bool {
	e.mu.Lock()
	loaded := e.pending || e.bass != nil || e.pcmBuf != nil || e.streamer != nil
	e.mu.Unlock()
	return loaded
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
	return e.playTrackWithGen(myGen, trackID, quality, fallbackDurationMs, false, func(ctx context.Context, _ string) (protocol.ResolvedStream, error) {
		return resolve(ctx)
	})
}

// PlayTrackWithGenAndFallback plays an audio track bound to myGen and falls back
// once to "standard" quality if decoding a higher-quality online stream fails.
func (e *Engine) PlayTrackWithGenAndFallback(myGen uint64, trackID int64, quality string, fallbackDurationMs int64, resolve func(ctx context.Context, quality string) (protocol.ResolvedStream, error)) error {
	return e.playTrackWithGen(myGen, trackID, quality, fallbackDurationMs, true, resolve)
}

func isStandardQuality(q string) bool {
	return strings.EqualFold(strings.TrimSpace(q), "standard")
}

func (e *Engine) playTrackWithGen(myGen uint64, trackID int64, quality string, fallbackDurationMs int64, allowFallback bool, resolve func(ctx context.Context, quality string) (protocol.ResolvedStream, error)) error {
	e.mu.Lock()
	if myGen == 0 || e.closed || e.gen.Load() != myGen {
		e.mu.Unlock()
		return nil
	}
	volLevel := e.volumeLevel
	if e.durationMs <= 0 && fallbackDurationMs > 0 {
		e.durationMs = fallbackDurationMs
	}
	e.mu.Unlock()

	if e.effectiveAudioEngineMode() == "legacy" {
		if err := e.ensureSpeaker(); err != nil {
			e.clearPendingIfGen(myGen)
			return err
		}
	}

	attemptPlay := func(targetQuality string, isFallback bool) (retryStandard bool, err error) {
		ctx, cancel := context.WithCancel(context.Background())

		e.mu.Lock()
		if e.closed || e.gen.Load() != myGen {
			e.mu.Unlock()
			cancel()
			return false, nil
		}
		e.pendingCancel = cancel
		e.mu.Unlock()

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
			formatKind, id3Off := detectFormatFromSeeker(f, strings.TrimPrefix(filepath.Ext(cachedPath), "."), cachedPath)
			initLoud, hasInitLoud := e.cache.GetLoudness(trackID)
			bassBaseOff := int64(0)
			if formatKind != "mp3" && id3Off > 0 {
				bassBaseOff = id3Off
			}
			if handled, startErr := e.tryOpenBassStreamFromFile(myGen, cachedPath, formatKind, bassBaseOff, f, volLevel, fallbackDurationMs, trackID, initLoud, hasInitLoud); handled {
				cancel()
				if startErr != nil {
					_ = f.Close()
					e.cache.ReleaseActive(cachedPath)
					return true, startErr
				}
				if !hasInitLoud && trackID > 0 {
					e.startAnalyzeCachedTrack(myGen, trackID, cachedPath, formatKind)
				}
				return true, nil
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				_ = f.Close()
				e.cache.ReleaseActive(cachedPath)
				return false, nil
			}
			if err := e.ensureSpeaker(); err != nil {
				cancel()
				_ = f.Close()
				e.cache.ReleaseActive(cachedPath)
				e.clearPendingIfGen(myGen)
				return true, err
			}
			decoded, format, decErr := decodeAudioReader(formatKind, f)
			if decErr == nil {
				cancel()
				if startErr := e.startDecodedWithLoudness(nil, myGen, f, nil, cachedPath, decoded, format, volLevel, fallbackDurationMs, trackID, initLoud, hasInitLoud); startErr != nil {
					return true, startErr
				}
				if !hasInitLoud && trackID > 0 {
					e.startAnalyzeCachedTrack(myGen, trackID, cachedPath, formatKind)
				}
				return true, nil
			}
			_ = f.Close()
			e.cache.ReleaseActive(cachedPath)
			e.cache.Invalidate(cachedPath)
			return false, nil
		}

		if cachedPath, ok := e.cache.Lookup(trackID, targetQuality); ok {
			if handled, err := tryCached(cachedPath); handled {
				if err == nil {
					e.notifyDownloadComplete(myGen)
				}
				return false, err
			}
		}
		if cachedPath, ok := e.cache.LookupResolved(trackID, targetQuality); ok {
			if handled, err := tryCached(cachedPath); handled {
				if err == nil {
					e.notifyDownloadComplete(myGen)
				}
				return false, err
			}
		}

		if e.gen.Load() != myGen {
			cancel()
			e.clearPendingIfGen(myGen)
			return false, nil
		}

		stream, err := resolve(ctx, targetQuality)
		if err != nil {
			cancel()
			e.clearPendingIfGen(myGen)
			if e.gen.Load() != myGen {
				return false, nil
			}
			return false, err
		}
		if e.gen.Load() != myGen {
			cancel()
			e.clearPendingIfGen(myGen)
			return false, nil
		}

		cacheQuality := strings.TrimSpace(stream.ActualQuality)
		if cacheQuality == "" {
			cacheQuality = targetQuality
		}
		var initLoud LoudnessInfo
		var hasInitLoud bool
		if stream.HasLoudness {
			initLoud = LoudnessInfo{GainDB: stream.GainDB, Peak: stream.Peak}
			hasInitLoud = true
			e.cache.SaveLoudness(trackID, stream.GainDB, stream.Peak)
		} else if trackID > 0 {
			if info, ok := e.cache.GetLoudness(trackID); ok {
				initLoud = info
				hasInitLoud = true
			}
		}
		if !stream.IsTrial && cacheQuality != targetQuality {
			if cachedPath, ok := e.cache.Lookup(trackID, cacheQuality); ok {
				if handled, err := tryCached(cachedPath); handled {
					if err == nil {
						if !stream.IsTrial {
							e.cache.RememberTier(trackID, quality, cacheQuality)
						}
						e.notifyDownloadComplete(myGen)
					}
					return false, err
				}
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, stream.URL, nil)
		if err != nil {
			cancel()
			e.clearPendingIfGen(myGen)
			return false, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
		resp, err := e.httpClient.Do(req)
		if err != nil {
			cancel()
			e.clearPendingIfGen(myGen)
			if e.gen.Load() != myGen {
				return false, nil
			}
			return false, err
		}
		if resp.StatusCode >= 400 {
			resp.Body.Close()
			cancel()
			e.clearPendingIfGen(myGen)
			return false, fmt.Errorf("audio download http %d", resp.StatusCode)
		}

		tmpFile, cacheDir, stem, err := e.cache.PrepareTemp(trackID, cacheQuality)
		if err != nil {
			resp.Body.Close()
			cancel()
			e.clearPendingIfGen(myGen)
			return false, err
		}
		pf := newProgressiveFileFromFile(tmpFile, resp.ContentLength)
		pf.fallbackDurationMs = fallbackDurationMs
		pf.deferComplete = true
		if stem != "" {
			pf.onAbort = e.cache.ReleaseActive
		}
		pf.onComplete = func() {
			e.notifyDownloadComplete(myGen)
			if hasInitLoud {
				return
			}
			pf.mu.Lock()
			fmtKind := pf.formatKind
			pf.mu.Unlock()
			if fmtKind == "" {
				fmtKind = detectFormatFromPF(e.analyzeCtx, pf, stream.Ext, stream.URL)
			}
			e.analyzeDownloadedPF(myGen, trackID, pf, fmtKind, fallbackDurationMs, !stream.IsTrial)
		}

		e.mu.Lock()
		if e.gen.Load() != myGen {
			e.mu.Unlock()
			resp.Body.Close()
			cancel()
			_ = pf.Close()
			return false, nil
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
				return false, nil
			}
			return false, err
		}

		if e.gen.Load() != myGen {
			cancel()
			_ = pf.Close()
			return false, nil
		}

		// Give high-bitrate lossless/Hi-Res streams up to 1.5s to accumulate a 512 KB initial cushion.
		if isHighBitrateQuality(cacheQuality) && !pf.isEOF() {
			if err := pf.waitForBytesTimeout(ctx, 512*1024, 1500*time.Millisecond); err != nil && ctx.Err() != nil {
				cancel()
				_ = pf.Close()
				e.clearPendingIfGen(myGen)
				if e.gen.Load() != myGen {
					return false, nil
				}
				return false, err
			}
			if e.gen.Load() != myGen {
				cancel()
				_ = pf.Close()
				return false, nil
			}
		}

		formatKind := detectFormatFromPF(ctx, pf, stream.Ext, stream.URL)
		var cacheTarget string
		var onCommit func(tmpPath, targetDir, targetPath string)
		if !stream.IsTrial && stem != "" && cacheDir != "" {
			cacheTarget = filepath.Join(cacheDir, stem+"."+formatKind)
			onCommit = e.cache.CommitTemp
		}

		e.mu.Lock()
		initSeekMs := e.pendingSeekMs
		waitDur := e.seekWaitTimeout
		e.mu.Unlock()
		if waitDur <= 0 {
			waitDur = 8 * time.Second
		}
		if initSeekMs > 0 && !pf.isEOF() {
			if formatKind == "mp3" || formatKind == "ogg" {
				pf.waitForSeek(waitDur, 0, true, func() bool {
					return e.gen.Load() == myGen && ctx.Err() == nil
				})
			} else {
				total, _, _, _, _ := pf.progress()
				needEOF := total <= 0 || fallbackDurationMs <= 0
				var targetBytes int64
				if !needEOF {
					targetBytes = (total*initSeekMs)/fallbackDurationMs + 128*1024
					if targetBytes > total {
						targetBytes = total
					}
				}
				pf.waitForSeek(waitDur, targetBytes, needEOF, func() bool {
					return e.gen.Load() == myGen && ctx.Err() == nil
				})
			}
			if e.gen.Load() != myGen || ctx.Err() != nil {
				cancel()
				_ = pf.Close()
				e.clearPendingIfGen(myGen)
				return false, nil
			}
		}

		// Try native BASS engine first on the already-opened progressiveFile (zero second HTTP request!).
		bassBaseOff := int64(0)
		if formatKind != "mp3" {
			bassBaseOff = detectID3OffsetFromPF(ctx, pf)
		}
		if handled, bassErr := e.tryOpenBassStreamFromPF(myGen, pf, formatKind, bassBaseOff, cancel, volLevel, fallbackDurationMs, trackID, initLoud, hasInitLoud); handled {
			if bassErr != nil {
				pf.disableCommit()
				cancel()
				_ = pf.Close()
				e.clearPendingIfGen(myGen)
				return false, bassErr
			}
			if !stream.IsTrial {
				e.cache.RememberTier(trackID, quality, cacheQuality)
			}
			pf.markHeaderConfigured(formatKind, cacheDir, cacheTarget, onCommit)
			return false, nil
		}

		if err := e.ensureSpeaker(); err != nil {
			cancel()
			_ = pf.Close()
			e.clearPendingIfGen(myGen)
			return false, err
		}

		var decoded beep.StreamSeekCloser
		var format beep.Format
		useSeqView := (formatKind == "mp3" || formatKind == "ogg") && !pf.isEOF()
		if useSeqView {
			seqView := &progressiveSeqView{pf: pf}
			dec, fmtInfo, decErr := decodeAudioReader(formatKind, seqView)
			if decErr == nil {
				decoded = &progressiveStreamWrapper{
					formatKind:         formatKind,
					pf:                 pf,
					format:             fmtInfo,
					fallbackDurationMs: fallbackDurationMs,
					cur:                dec,
				}
				format = fmtInfo
			} else if e.gen.Load() == myGen && ctx.Err() == nil {
				// Retry with seekable pf (allows format re-detection and platform/FFmpeg fallback).
				_, _ = pf.Seek(0, io.SeekStart)
				detected, _ := detectFormatFromSeeker(pf, formatKind, stream.URL)
				if detected == "" {
					detected = formatKind
				}
				_, _ = pf.Seek(0, io.SeekStart)
				fbDec, fbFmt, fbErr := decodeAudioReader(detected, pf)
				if fbErr == nil {
					formatKind = detected
					if !stream.IsTrial && stem != "" && cacheDir != "" {
						cacheTarget = filepath.Join(cacheDir, stem+"."+formatKind)
					}
					decoded = fbDec
					format = fbFmt
					decErr = nil
				} else {
					decErr = fbErr
				}
			}
			if decErr != nil {
				pf.disableCommit()
				cancel()
				_ = pf.Close()
				if e.gen.Load() != myGen {
					e.clearPendingIfGen(myGen)
					return false, nil
				}
				canFallback := allowFallback && !isFallback && !isStandardQuality(targetQuality) && !isStandardQuality(cacheQuality)
				if canFallback {
					e.mu.Lock()
					if e.gen.Load() == myGen {
						e.pendingFile = nil
						e.pendingCancel = nil
					}
					e.mu.Unlock()
					return true, fmt.Errorf("decode %s failed: %w", formatKind, decErr)
				}
				e.clearPendingIfGen(myGen)
				return false, fmt.Errorf("decode %s failed: %w", formatKind, decErr)
			}
		} else {
			_, _ = pf.Seek(0, io.SeekStart)
			dec, fmtInfo, decErr := decodeAudioReader(formatKind, pf)
			if decErr != nil {
				pf.disableCommit()
				cancel()
				_ = pf.Close()
				if e.gen.Load() != myGen {
					e.clearPendingIfGen(myGen)
					return false, nil
				}
				canFallback := allowFallback && !isFallback && !isStandardQuality(targetQuality) && !isStandardQuality(cacheQuality)
				if canFallback {
					e.mu.Lock()
					if e.gen.Load() == myGen {
						e.pendingFile = nil
						e.pendingCancel = nil
					}
					e.mu.Unlock()
					return true, fmt.Errorf("decode %s failed: %w", formatKind, decErr)
				}
				e.clearPendingIfGen(myGen)
				return false, fmt.Errorf("decode %s failed: %w", formatKind, decErr)
			}
			decoded = dec
			format = fmtInfo
		}

		if !stream.IsTrial {
			e.cache.RememberTier(trackID, quality, cacheQuality)
		}
		pf.markHeaderConfigured(formatKind, cacheDir, cacheTarget, onCommit)
		return false, e.startDecodedWithLoudness(cancel, myGen, pf, pf, "", decoded, format, volLevel, fallbackDurationMs, trackID, initLoud, hasInitLoud)
	}

	retryStd, err := attemptPlay(quality, false)
	if retryStd && e.gen.Load() == myGen {
		_, fbErr := attemptPlay("standard", true)
		return fbErr
	}
	return err
}

const maxExternalDecodeBytes = 256 << 20

func isPrimaryAudioFormat(formatKind string) bool {
	switch formatKind {
	case "flac", "ogg", "wav", "m4a", "aac", "mp3":
		return true
	default:
		return false
	}
}

func tryPrimaryDecode(formatKind string, r io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error) {
	switch formatKind {
	case "flac":
		clean, err := skipID3v2Reader(r)
		if err != nil {
			return nil, beep.Format{}, err
		}
		return flac.Decode(clean)
	case "ogg":
		clean, err := skipID3v2Reader(r)
		if err != nil {
			return nil, beep.Format{}, err
		}
		return vorbis.Decode(clean)
	case "wav":
		clean, err := skipID3v2Reader(r)
		if err != nil {
			return nil, beep.Format{}, err
		}
		return wav.Decode(clean)
	case "m4a", "aac":
		clean, err := skipID3v2Reader(r)
		if err != nil {
			return nil, beep.Format{}, err
		}
		return decodeM4A(clean)
	default:
		clean, err := alignMP3Reader(r)
		if err != nil {
			return nil, beep.Format{}, err
		}
		return mp3.Decode(clean)
	}
}

func decodeFallbackReader(formatKind string, r io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error) {
	if r == nil {
		return nil, beep.Format{}, errors.New("nil audio reader")
	}
	clean, err := skipID3v2Reader(r)
	if err != nil {
		return nil, beep.Format{}, err
	}
	data, err := io.ReadAll(io.LimitReader(clean, maxExternalDecodeBytes+1))
	if err != nil {
		return nil, beep.Format{}, err
	}
	if len(data) > maxExternalDecodeBytes {
		return nil, beep.Format{}, fmt.Errorf("audio stream exceeds %d bytes", maxExternalDecodeBytes)
	}
	if magicKind, ok := detectMagicFormat(data); ok {
		formatKind = magicKind
	}

	var pfErr error
	if st, fmtInfo, err := decodePlatformFallback(formatKind, data, r.Close); err == nil {
		return st, fmtInfo, nil
	} else {
		pfErr = err
	}
	if st, fmtInfo, ffErr := decodeFFmpegFallback(formatKind, data, r.Close); ffErr == nil {
		return st, fmtInfo, nil
	} else {
		return nil, beep.Format{}, fmt.Errorf("%w (ffmpeg fallback: %v)", pfErr, ffErr)
	}
}

func decodeAudioReader(formatKind string, r io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error) {
	switch formatKind {
	case "wma", "opus", "ape":
		return decodeFallbackReader(formatKind, r)
	}

	st, fmtInfo, primaryErr := tryPrimaryDecode(formatKind, r)
	if primaryErr == nil {
		return st, fmtInfo, nil
	}

	rs, ok := r.(io.ReadSeeker)
	if !ok {
		return nil, beep.Format{}, primaryErr
	}

	if _, serr := rs.Seek(0, io.SeekStart); serr != nil {
		return nil, beep.Format{}, primaryErr
	}
	actualKind, _ := detectFormatFromSeeker(rs, formatKind, "")
	if actualKind != "" && actualKind != formatKind && isPrimaryAudioFormat(actualKind) {
		if _, serr := rs.Seek(0, io.SeekStart); serr == nil {
			if st2, fmt2, err2 := tryPrimaryDecode(actualKind, r); err2 == nil {
				return st2, fmt2, nil
			}
		}
	}

	if _, serr := rs.Seek(0, io.SeekStart); serr == nil {
		if actualKind == "" {
			actualKind = formatKind
		}
		if fbSt, fbFmt, fbErr := decodeFallbackReader(actualKind, r); fbErr == nil {
			return fbSt, fbFmt, nil
		}
	}
	return nil, beep.Format{}, primaryErr
}

func (e *Engine) startDecoded(cancel context.CancelFunc, myGen uint64, closer io.Closer, cachePath string, decoded beep.StreamSeekCloser, format beep.Format, volLevel float64) error {
	pf, _ := closer.(*progressiveFile)
	return e.startDecodedWithMeta(cancel, myGen, closer, pf, cachePath, decoded, format, volLevel, 0)
}

func isHighBitrateQuality(q string) bool {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "lossless", "hires", "jymaster", "sky", "jyeffect", "dolby":
		return true
	default:
		return false
	}
}

func (e *Engine) startDecodedWithMeta(cancel context.CancelFunc, myGen uint64, closer io.Closer, pf *progressiveFile, cachePath string, decoded beep.StreamSeekCloser, format beep.Format, volLevel float64, fallbackDurationMs int64) error {
	return e.startDecodedWithLoudness(cancel, myGen, closer, pf, cachePath, decoded, format, volLevel, fallbackDurationMs, 0, LoudnessInfo{}, false)
}

func (e *Engine) startDecodedWithLoudness(cancel context.CancelFunc, myGen uint64, closer io.Closer, pf *progressiveFile, cachePath string, decoded beep.StreamSeekCloser, format beep.Format, volLevel float64, fallbackDurationMs, trackID int64, initLoud LoudnessInfo, hasInitLoud bool) error {
	if pf != nil && fallbackDurationMs >= 60_000 && format.SampleRate > 0 && decoded.Len() > 0 {
		if w, isWrapper := decoded.(*progressiveStreamWrapper); !isWrapper || w.isUpgraded() {
			knownDurMs := format.SampleRate.D(decoded.Len()).Milliseconds()
			if knownDurMs < fallbackDurationMs-15_000 {
				pf.disableCommit()
			}
		}
	}

	e.mu.Lock()
	rate := sinkRate(e.sink)
	var initSeekMs int64
	if e.gen.Load() == myGen {
		initSeekMs = e.pendingSeekMs
	}
	e.mu.Unlock()
	if initSeekMs > 0 && format.SampleRate > 0 {
		target := format.SampleRate.N(time.Duration(initSeekMs) * time.Millisecond)
		if maxLen := decoded.Len(); maxLen > 0 && target >= maxLen {
			target = maxLen - 1
		}
		if target > 0 {
			if pf != nil {
				pf.nonBlocking.Store(true)
			}
			_ = decoded.Seek(target)
			if pf != nil {
				pf.nonBlocking.Store(false)
			}
		}
	}

	pcmBuf := newAsyncPCMBufferAtRate(decoded, format, pf, rate)
	loud := newLoudnessStreamer(pcmBuf, e.loudnessEnabled.Load())
	if hasInitLoud {
		loud.SetGain(initLoud.GainDB, initLoud.Peak)
	}
	gain, silent := volumeToGain(volLevel)
	vol := &effects.Volume{
		Streamer: loud,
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
	if e.closed || e.gen.Load() != myGen || e.sink == nil {
		e.mu.Unlock()
		pcmBuf.SignalStop()
		if cancel != nil {
			cancel()
		}
		if pf != nil && closer != nil {
			_ = closer.Close()
		}
		pcmBuf.WaitDone()
		_ = decoded.Close()
		if closer != nil && !pfClosedByCloser(pf, closer) && io.Closer(decoded) != closer {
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
	e.pendingSeekMs = 0
	e.pendingCancel = nil
	e.pendingFile = nil
	e.cancelDL = cancel
	e.streamCloser = closer
	e.streamFile = pf
	e.streamCachePath = cachePath
	e.pcmBuf = pcmBuf
	e.loud = loud
	loud.SetEnabled(e.loudnessEnabled.Load())
	if hasInitLoud {
		e.loudGen = myGen
		e.loudInfo = initLoud
		e.loudValid = true
	} else if e.loudValid && e.loudGen == myGen {
		loud.SetGain(e.loudInfo.GainDB, e.loudInfo.Peak)
	} else if trackID > 0 {
		if info, ok := e.cache.GetLoudness(trackID); ok {
			loud.SetGain(info.GainDB, info.Peak)
			e.loudGen = myGen
			e.loudInfo = info
			e.loudValid = true
		}
	}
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

	sink.Clear()
	if ps, ok := sink.(playbackStateSink); ok {
		ps.SetPlaybackActive(!paused)
	}
	sink.Play(beep.Seq(ctrl, beep.Callback(func() {
		if e.gen.Load() != myGen {
			return
		}
		e.playing.Store(false)
		if ps, ok := sink.(playbackStateSink); ok {
			ps.SetPlaybackActive(false)
		}
		decErr := decoded.Err()
		var dlErr error
		if pf != nil {
			dlErr = pf.streamErr()
		}
		streamErr := decErr
		if streamErr == nil {
			streamErr = dlErr
		}
		if streamErr != nil {
			playedMs := pcmBuf.PlayedMs()
			e.mu.Lock()
			eDurMs := e.durationMs
			e.mu.Unlock()
			if eDurMs <= 0 {
				eDurMs = fallbackDurationMs
			}
			durMs := pcmBuf.DurationMs(eDurMs)
			nearEnd := isNearEndDecodeError(playedMs, durMs, decErr, dlErr)
			go func() {
				if nearEnd && pf != nil {
					pf.disableCommit()
				}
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
				if nearEnd {
					if hasDetached && cb != nil {
						cb()
					}
					return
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

func isNearEndDecodeError(playedMs, durMs int64, decErr, dlErr error) bool {
	if decErr == nil || dlErr != nil || durMs <= 0 || playedMs <= 0 {
		return false
	}
	if playedMs*100 >= durMs*95 {
		return true
	}
	return durMs >= 10_000 && playedMs >= durMs-3000
}

func pfClosedByCloser(pf *progressiveFile, closer io.Closer) bool {
	return pf != nil && closer != nil
}

func (e *Engine) clearPendingIfGen(gen uint64) {
	e.mu.Lock()
	if e.gen.Load() == gen {
		e.pending = false
		e.pendingPaused = false
		e.pendingSeekMs = 0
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
	bt := e.bass
	curGen := e.gen.Load()
	if e.pending && ctrl == nil && bt == nil {
		e.pendingPaused = true
	}
	e.playing.Store(false)
	e.mu.Unlock()
	if bt != nil {
		if h := bt.currentHandle(); h != 0 && e.gen.Load() == curGen {
			_ = bt.api.ChannelPause(h)
			bt.mu.Lock()
			bt.paused = true
			bt.mu.Unlock()
		}
		return
	}
	if ctrl != nil && sink != nil {
		sink.Lock()
		if e.gen.Load() == curGen {
			ctrl.Paused = true
			if ps, ok := sink.(playbackStateSink); ok {
				ps.SetPlaybackActive(false)
			}
		}
		sink.Unlock()
	}
}

func (e *Engine) Resume() {
	e.mu.Lock()
	ctrl := e.ctrl
	sink := e.sink
	bt := e.bass
	curGen := e.gen.Load()
	if e.pending && ctrl == nil && bt == nil {
		e.pendingPaused = false
	}
	if ctrl != nil || bt != nil {
		e.playing.Store(true)
	}
	e.mu.Unlock()
	if bt != nil {
		if h := bt.currentHandle(); h != 0 && e.gen.Load() == curGen {
			_ = bt.api.ChannelPlay(h, false)
			bt.mu.Lock()
			bt.paused = false
			bt.mu.Unlock()
		}
		return
	}
	if ctrl != nil && sink != nil {
		sink.Lock()
		if e.gen.Load() == curGen {
			ctrl.Paused = false
			if ps, ok := sink.(playbackStateSink); ok {
				ps.SetPlaybackActive(true)
			}
		}
		sink.Unlock()
	}
}

func (e *Engine) Toggle() bool {
	e.mu.Lock()
	playing := e.playing.Load()
	ctrl := e.ctrl
	bt := e.bass
	pending := e.pending
	pendingPaused := e.pendingPaused
	e.mu.Unlock()
	if ctrl == nil && bt == nil {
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
	bt := e.bass
	fmtInfo := e.format
	pf := e.streamFile
	durMs := e.durationMs
	waitDur := e.seekWaitTimeout
	curGen := e.gen.Load()
	if bt != nil {
		e.mu.Unlock()
		return e.seekBassTrack(bt, ms)
	}
	if st == nil && e.pending {
		if durMs > 0 && ms > durMs {
			ms = durMs
		}
		e.pendingSeekMs = ms
		e.mu.Unlock()
		return nil
	}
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

	e.speakerOpMu.Lock()
	defer e.speakerOpMu.Unlock()

	e.mu.Lock()
	if e.gen.Load() != curGen {
		e.mu.Unlock()
		return nil
	}
	st = e.streamer
	sink = e.sink
	fmtInfo = e.format
	pf = e.streamFile
	vol := e.vol
	oldBuf := e.pcmBuf
	oldLoud := e.loud
	e.mu.Unlock()
	if st == nil || sink == nil || fmtInfo.SampleRate <= 0 {
		return nil
	}

	if pf != nil && !pf.isEOF() {
		if w, isWrapper := st.(*progressiveStreamWrapper); isWrapper && !w.isUpgraded() && pf.streamErr() == nil {
			return errStreamBuffering
		}
	}

	if oldBuf != nil {
		if vol != nil {
			sink.Lock()
			if e.gen.Load() != curGen {
				sink.Unlock()
				return nil
			}
			vol.Streamer = seekHoldStreamer{}
			sink.Unlock()
		}
		oldBuf.StopLoop()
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
	if pf != nil {
		pf.nonBlocking.Store(false)
	}
	var newBuf *asyncPCMBuffer
	var newLoud *loudnessStreamer
	if vol != nil {
		newBuf = newAsyncPCMBufferAtRate(st, fmtInfo, pf, sinkRate(sink))
		newLoud = newLoudnessStreamer(newBuf, e.loudnessEnabled.Load())
		if oldLoud != nil {
			newLoud.linearGainBits.Store(oldLoud.linearGainBits.Load())
		}
		vol.Streamer = newLoud
	}
	sink.Unlock()

	if newBuf != nil {
		e.mu.Lock()
		if e.gen.Load() == curGen {
			e.pcmBuf = newBuf
			e.loud = newLoud
			newLoud.SetEnabled(e.loudnessEnabled.Load())
			if e.loudValid && e.loudGen == curGen {
				newLoud.SetGain(e.loudInfo.GainDB, e.loudInfo.Peak)
			} else if oldLoud != nil {
				newLoud.linearGainBits.Store(oldLoud.linearGainBits.Load())
			}
			if fmtInfo.SampleRate > 0 && st.Len() > 0 {
				e.durationMs = fmtInfo.SampleRate.D(st.Len()).Milliseconds()
			}
			e.mu.Unlock()
		} else {
			e.mu.Unlock()
			newBuf.StopLoop()
		}
	}
	return err
}

func (e *Engine) PositionMs() (posMs int64, durMs int64, playing bool) {
	e.mu.Lock()
	st := e.streamer
	sink := e.sink
	bt := e.bass
	fmtInfo := e.format
	pcmBuf := e.pcmBuf
	pending := e.pending
	pendingSeekMs := e.pendingSeekMs
	playing = e.playing.Load()
	durMs = e.durationMs
	curGen := e.gen.Load()
	e.mu.Unlock()
	if bt != nil {
		p, d := bt.PositionMs()
		if d <= 0 {
			d = durMs
		}
		return p, d, playing
	}
	if pcmBuf != nil {
		return pcmBuf.PlayedMs(), pcmBuf.DurationMs(durMs), playing
	}
	if st == nil || sink == nil || fmtInfo.SampleRate <= 0 {
		if pending && pendingSeekMs > 0 {
			return pendingSeekMs, durMs, playing
		}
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
	e.CancelPrefetch()
	e.mu.Lock()
	e.gen.Add(1)
	d := e.detachLocked()
	e.mu.Unlock()
	e.cleanupDetached(d)
}

func (e *Engine) Close() {
	e.Stop()
	e.cancelPrefetch(true)
	e.mu.Lock()
	e.closed = true
	cancelAnalyze := e.analyzeCancel
	e.mu.Unlock()
	if cancelAnalyze != nil {
		cancelAnalyze()
	}
	e.analyzeWg.Wait()
	e.cleanupWg.Wait()
	e.speakerOpMu.Lock()
	e.mu.Lock()
	sink := e.sink
	e.sink = nil
	e.mu.Unlock()
	if sink != nil {
		_ = sink.Close()
	}
	e.speakerOpMu.Unlock()

	e.bassOpMu.Lock()
	e.mu.Lock()
	bAPI := e.bassAPI
	devs := e.bassDevs
	e.bassDevs = nil
	e.bassInited = false
	e.mu.Unlock()
	if bAPI != nil {
		for devIdx := range devs {
			bAPI.FreeDevice(devIdx)
		}
		bAPI.Close()
	}
	e.bassOpMu.Unlock()
}

func (e *Engine) detachLocked() detachedState {
	e.playing.Store(false)
	e.pending = false
	e.pendingPaused = false
	e.pendingSeekMs = 0
	d := detachedState{
		sink:            e.sink,
		bass:            e.bass,
		cancelDL:        e.cancelDL,
		pendingCancel:   e.pendingCancel,
		streamCloser:    e.streamCloser,
		streamCachePath: e.streamCachePath,
		pendingFile:     e.pendingFile,
		pcmBuf:          e.pcmBuf,
		streamer:        e.streamer,
	}
	e.bass = nil
	e.cancelDL = nil
	e.pendingCancel = nil
	e.streamCloser = nil
	e.streamFile = nil
	e.streamCachePath = ""
	e.pendingFile = nil
	e.pcmBuf = nil
	e.loud = nil
	e.loudGen = 0
	e.loudInfo = LoudnessInfo{}
	e.loudValid = false
	e.streamer = nil
	e.ctrl = nil
	e.vol = nil
	return d
}

func (e *Engine) cleanupDetached(d detachedState) {
	e.cleanupWg.Add(1)
	defer e.cleanupWg.Done()

	if d.cancelDL != nil {
		d.cancelDL()
	}
	if d.pendingCancel != nil {
		d.pendingCancel()
	}
	if d.bass != nil {
		d.bass.AbortIO()
		d.bass.cleanup()
	}
	if d.pcmBuf != nil {
		d.pcmBuf.SignalStop()
		if d.pcmBuf.pf == nil {
			// Cached file handles must not close concurrently with fillLoop reads.
			d.pcmBuf.WaitDone()
		}
	}
	if d.streamCloser != nil {
		_ = d.streamCloser.Close()
	}
	if d.pcmBuf != nil && d.pcmBuf.pf != nil {
		d.pcmBuf.WaitDone()
	}
	if d.streamCachePath != "" {
		e.cache.ReleaseActive(d.streamCachePath)
	}
	if d.pendingFile != nil && io.Closer(d.pendingFile) != d.streamCloser {
		_ = d.pendingFile.Close()
	}
	if d.sink != nil {
		e.speakerOpMu.Lock()
		e.mu.Lock()
		clearSink := !e.closed && e.sink == d.sink && e.ctrl == nil
		e.mu.Unlock()
		if clearSink {
			d.sink.Clear()
			if ps, ok := d.sink.(playbackStateSink); ok {
				ps.SetPlaybackActive(false)
			}
		}
		e.speakerOpMu.Unlock()
	}
	if d.streamer != nil {
		_ = d.streamer.Close()
	}
}

type seekHoldStreamer struct{}

func (seekHoldStreamer) Stream(samples [][2]float64) (int, bool) {
	clear(samples)
	return len(samples), true
}

func (seekHoldStreamer) Err() error { return nil }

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
	rf := b.pf.readFile
	if rf == nil {
		rf = b.pf.file
	}
	if b.pf.closed || rf == nil {
		b.pf.mu.Unlock()
		return 0, os.ErrClosed
	}
	avail := b.size - b.off
	toRead := len(dst)
	if int64(toRead) > avail {
		toRead = int(avail)
	}
	b.pf.activeIO++
	b.pf.mu.Unlock()

	n, err := rf.ReadAt(dst[:toRead], b.off)

	b.pf.mu.Lock()
	b.pf.activeIO--
	if b.pf.closed && b.pf.activeIO == 0 {
		b.pf.cond.Broadcast()
	}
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
	readFile           *os.File
	path               string
	pos                int64
	written            int64
	maxReadOff         int64
	activeIO           int
	totalSize          int64
	eof                bool
	dlErr              error
	closed             bool
	deferComplete      bool
	completePending    bool
	commitDisabled     bool
	nonBlocking        atomic.Bool
	stallTimeout       time.Duration
	formatKind         string
	fallbackDurationMs int64
	cacheDir           string
	cacheTarget        string
	onCommit           func(tmpPath, targetDir, targetPath string)
	onAbort            func(tmpPath string)
	onComplete         func()
	onProgress         func(written, total int64, eof bool)
	onClose            func()
}

func (p *progressiveFile) setProgressHooks(onProgress func(written, total int64, eof bool), onClose func()) {
	p.mu.Lock()
	p.onProgress = onProgress
	p.onClose = onClose
	p.mu.Unlock()
}

func (p *progressiveFile) notifyClosed() {
	p.mu.Lock()
	fn := p.onClose
	p.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func newProgressiveFileFromFile(f *os.File, contentLength int64) *progressiveFile {
	var rf *os.File
	var name string
	if f != nil {
		name = f.Name()
		if name != "" {
			if opened, err := os.Open(name); err == nil {
				rf = opened
			}
		}
		if rf == nil {
			rf = f
		}
	}
	pf := &progressiveFile{
		file:      f,
		readFile:  rf,
		path:      name,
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
	p.commitDisabled = true
	p.onCommit = nil
	p.cacheTarget = ""
	p.mu.Unlock()
}

func (p *progressiveFile) markHeaderConfigured(formatKind, cacheDir, cacheTarget string, onCommit func(tmpPath, targetDir, targetPath string)) {
	p.mu.Lock()
	p.formatKind = formatKind
	if !p.commitDisabled && cacheTarget != "" {
		p.cacheDir = cacheDir
		p.cacheTarget = cacheTarget
		p.onCommit = onCommit
	}
	p.deferComplete = false
	runDeferred := p.completePending && !p.closed && p.dlErr == nil
	onComplete := p.onComplete
	p.completePending = false
	if runDeferred {
		p.activeIO++
	}
	p.mu.Unlock()

	if runDeferred {
		p.verifyCompleteDuration()
		p.mu.Lock()
		p.activeIO--
		if p.closed && p.activeIO == 0 {
			p.cond.Broadcast()
		}
		closed := p.closed
		dlErr := p.dlErr
		p.mu.Unlock()
		if onComplete != nil && !closed && dlErr == nil {
			go onComplete()
		}
	}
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
	needCheck := !p.closed && p.dlErr == nil && !p.commitDisabled && p.onCommit != nil &&
		p.fallbackDurationMs >= 60_000 && isPrimaryAudioFormat(p.formatKind) && p.written > 4096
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
		var progFn func(int64, int64, bool)
		var w, tot int64
		p.mu.Lock()
		if !p.closed && !p.eof {
			if p.dlErr == nil {
				p.dlErr = stallErr
			}
			p.eof = true
			progFn = p.onProgress
			w = p.written
			tot = p.totalSize
			p.cond.Broadcast()
		}
		p.mu.Unlock()
		if progFn != nil {
			progFn(w, tot, true)
		}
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
			closed := p.closed
			wf := p.file
			if !closed && wf != nil {
				p.activeIO++
			}
			p.mu.Unlock()
			if !closed && wf != nil {
				wn, werr := wf.Write(buf[:n])
				var progFn func(int64, int64, bool)
				var pw, pt int64
				p.mu.Lock()
				p.activeIO--
				if wn > 0 {
					p.written += int64(wn)
					progFn = p.onProgress
					pw = p.written
					pt = p.totalSize
				}
				if werr != nil && p.dlErr == nil {
					p.dlErr = werr
				}
				if (p.closed && p.activeIO == 0) || wn > 0 || werr != nil {
					p.cond.Broadcast()
				}
				p.mu.Unlock()
				if progFn != nil {
					progFn(pw, pt, false)
				}
			}
		} else if err == nil {
			time.Sleep(5 * time.Millisecond)
		}
		if err != nil {
			if err == io.EOF && !stalled.Load() {
				p.mu.Lock()
				if p.deferComplete {
					if p.totalSize <= 0 {
						p.totalSize = p.written
					}
					p.eof = true
					if p.dlErr == nil && !p.closed {
						p.completePending = true
					}
					progFn := p.onProgress
					pw := p.written
					pt := p.totalSize
					p.cond.Broadcast()
					p.mu.Unlock()
					if progFn != nil {
						progFn(pw, pt, true)
					}
					return
				}
				p.mu.Unlock()
				p.verifyCompleteDuration()
			}
			var onComplete func()
			var progFn func(int64, int64, bool)
			var pw, pt int64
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
			progFn = p.onProgress
			pw = p.written
			pt = p.totalSize
			if err == io.EOF && !stalled.Load() && p.dlErr == nil && !p.closed {
				onComplete = p.onComplete
			}
			p.cond.Broadcast()
			p.mu.Unlock()
			if progFn != nil {
				progFn(pw, pt, true)
			}
			if onComplete != nil {
				go onComplete()
			}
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

func (p *progressiveFile) waitForBytesTimeout(ctx context.Context, minBytes int64, maxWait time.Duration) error {
	done := make(chan struct{})
	defer close(done)
	var timedOut atomic.Bool
	timer := time.AfterFunc(maxWait, func() {
		timedOut.Store(true)
		p.mu.Lock()
		p.cond.Broadcast()
		p.mu.Unlock()
	})
	defer timer.Stop()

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
	for !p.closed && !p.eof && p.written < minBytes && ctx.Err() == nil && !timedOut.Load() {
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

func (p *progressiveFile) unreadLocked() int64 {
	readPos := p.pos
	if p.maxReadOff > readPos {
		readPos = p.maxReadOff
	}
	unread := p.written - readPos
	if unread < 0 {
		return 0
	}
	return unread
}

func (p *progressiveFile) unreadBytes() int64 {
	p.mu.Lock()
	unread := p.unreadLocked()
	p.mu.Unlock()
	return unread
}

func (p *progressiveFile) waitReadableOrStop(stopCh <-chan struct{}, aheadBytes int64) bool {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return false
	}
	if p.eof || p.unreadLocked() >= aheadBytes {
		p.mu.Unlock()
		return true
	}
	p.mu.Unlock()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-stopCh:
			p.mu.Lock()
			p.cond.Broadcast()
			p.mu.Unlock()
		case <-done:
		}
	}()

	p.mu.Lock()
	defer p.mu.Unlock()
	for !p.closed && !p.eof && p.unreadLocked() < aheadBytes {
		select {
		case <-stopCh:
			return false
		default:
		}
		p.cond.Wait()
	}
	if p.closed {
		return false
	}
	select {
	case <-stopCh:
		return false
	default:
		return true
	}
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

func (p *progressiveFile) writtenBytes() int64 {
	p.mu.Lock()
	w := p.written
	p.mu.Unlock()
	return w
}

func (p *progressiveFile) readAtNonBlocking(dst []byte, off int64) (int, error) {
	if off < 0 || len(dst) == 0 {
		return 0, nil
	}
	p.mu.Lock()
	rf := p.readFile
	if rf == nil {
		rf = p.file
	}
	if p.closed || rf == nil || off >= p.written {
		p.mu.Unlock()
		return 0, io.EOF
	}
	avail := p.written - off
	toRead := len(dst)
	if int64(toRead) > avail {
		toRead = int(avail)
	}
	p.activeIO++
	p.mu.Unlock()

	n, err := rf.ReadAt(dst[:toRead], off)

	p.mu.Lock()
	p.activeIO--
	if p.closed && p.activeIO == 0 {
		p.cond.Broadcast()
	}
	p.mu.Unlock()
	if n > 0 && err == io.EOF {
		err = nil
	}
	return n, err
}

func (p *progressiveFile) peekHeader() []byte {
	p.mu.Lock()
	rf := p.readFile
	if rf == nil {
		rf = p.file
	}
	if p.closed || rf == nil || p.written == 0 {
		p.mu.Unlock()
		return nil
	}
	n := int(min64(64, p.written))
	p.activeIO++
	p.mu.Unlock()

	buf := make([]byte, n)
	rn, _ := rf.ReadAt(buf, 0)

	p.mu.Lock()
	p.activeIO--
	if p.closed && p.activeIO == 0 {
		p.cond.Broadcast()
	}
	p.mu.Unlock()
	if rn < 0 {
		rn = 0
	}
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
	for !p.closed && !p.eof && off >= p.written {
		if p.nonBlocking.Load() {
			p.mu.Unlock()
			return 0, errStreamBuffering
		}
		p.cond.Wait()
	}
	if p.closed {
		p.mu.Unlock()
		return 0, os.ErrClosed
	}
	if off >= p.written {
		dlErr := p.dlErr
		p.mu.Unlock()
		if dlErr != nil {
			return 0, dlErr
		}
		return 0, io.EOF
	}
	rf := p.readFile
	if rf == nil {
		rf = p.file
	}
	if rf == nil {
		p.mu.Unlock()
		return 0, os.ErrClosed
	}
	avail := p.written - off
	toRead := len(dst)
	if int64(toRead) > avail {
		toRead = int(avail)
	}
	p.activeIO++
	p.mu.Unlock()

	n, err := rf.ReadAt(dst[:toRead], off)

	p.mu.Lock()
	p.activeIO--
	if end := off + int64(n); end > p.maxReadOff {
		p.maxReadOff = end
	}
	eof := p.eof
	if p.closed && p.activeIO == 0 {
		p.cond.Broadcast()
	}
	p.mu.Unlock()
	if err == io.EOF && (!eof || n > 0) {
		err = nil
	}
	return n, err
}

func (p *progressiveFile) Read(dst []byte) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	p.mu.Lock()
	for !p.closed && !p.eof && p.pos >= p.written {
		if p.nonBlocking.Load() {
			p.mu.Unlock()
			return 0, errStreamBuffering
		}
		p.cond.Wait()
	}
	if p.closed {
		p.mu.Unlock()
		return 0, os.ErrClosed
	}
	if p.pos >= p.written {
		dlErr := p.dlErr
		p.mu.Unlock()
		if dlErr != nil {
			return 0, dlErr
		}
		return 0, io.EOF
	}
	rf := p.readFile
	if rf == nil {
		rf = p.file
	}
	if rf == nil {
		p.mu.Unlock()
		return 0, os.ErrClosed
	}
	off := p.pos
	avail := p.written - off
	toRead := len(dst)
	if int64(toRead) > avail {
		toRead = int(avail)
	}
	p.activeIO++
	p.mu.Unlock()

	n, err := rf.ReadAt(dst[:toRead], off)

	p.mu.Lock()
	p.activeIO--
	p.pos += int64(n)
	if p.pos > p.maxReadOff {
		p.maxReadOff = p.pos
	}
	eof := p.eof
	if p.closed && p.activeIO == 0 {
		p.cond.Broadcast()
	}
	p.mu.Unlock()
	if err == io.EOF && (!eof || n > 0) {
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
	p.completePending = false
	closeFn := p.onClose
	p.cond.Broadcast()
	if closeFn != nil {
		p.mu.Unlock()
		closeFn()
		p.mu.Lock()
	}
	for p.activeIO > 0 {
		p.cond.Wait()
	}
	var err error
	if p.readFile != nil && p.readFile != p.file {
		_ = p.readFile.Close()
	}
	p.readFile = nil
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

const (
	asyncPCMBufferSeconds  = 6 // 6s stereo PCM ring cushion
	asyncPCMChunkFrames    = 1024
	asyncPCMPrefillFrames  = 16384
	asyncPCMPrefillMaxWait = 20 * time.Millisecond
	asyncPCMMinAheadBytes  = 48 * 1024
)

type asyncPCMBuffer struct {
	src               beep.Streamer
	pf                *progressiveFile
	outRate           beep.SampleRate
	rebufferFrames    int
	rebufferMinFrames int
	rebufferMaxFrames int

	mu                      sync.Mutex
	cond                    *sync.Cond
	ring                    [][2]float64
	head                    int
	count                   int
	eof                     bool
	rebuffering             bool
	stopped                 bool
	durMs                   int64
	playedFrames            atomic.Int64
	underruns, silentFrames int64
	consecutiveUnderruns    int
	healthyFrames           int64
	decodeMaxNs             int64
	decodeSlowCount         int64
	streamLockMaxNs         int64
	streamLockSlowCount     int64
	lastStreamAt            time.Time
	streamGapMaxNs          int64

	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
}

func newAsyncPCMBuffer(decoded beep.StreamSeekCloser, format beep.Format, pf *progressiveFile) *asyncPCMBuffer {
	return newAsyncPCMBufferAtRate(decoded, format, pf, outputSampleRateForPlatform())
}

func newAsyncPCMBufferAtRate(decoded beep.StreamSeekCloser, format beep.Format, pf *progressiveFile, targetRate beep.SampleRate) *asyncPCMBuffer {
	if targetRate <= 0 {
		targetRate = outputSampleRate
	}
	var src beep.Streamer = decoded
	if format.SampleRate != targetRate && format.SampleRate > 0 {
		src = beep.Resample(4, format.SampleRate, targetRate, decoded)
	}
	var durMs int64
	var startFrames int64
	if format.SampleRate > 0 {
		if l := decoded.Len(); l > 0 {
			durMs = format.SampleRate.D(l).Milliseconds()
		}
		if pos := decoded.Position(); pos > 0 {
			startFrames = (int64(pos) * int64(targetRate)) / int64(format.SampleRate)
		}
	}
	ringFrames := int(targetRate) * asyncPCMBufferSeconds
	rebufferMin := int(targetRate) / 8 // 125ms fast recovery target on first underrun
	rebufferMax := int(targetRate) / 2 // 500ms upper bound on sustained starvation
	b := &asyncPCMBuffer{
		src:               src,
		pf:                pf,
		outRate:           targetRate,
		rebufferFrames:    rebufferMin,
		rebufferMinFrames: rebufferMin,
		rebufferMaxFrames: rebufferMax,
		ring:              make([][2]float64, ringFrames),
		durMs:             durMs,
		stopCh:            make(chan struct{}),
		doneCh:            make(chan struct{}),
	}
	b.cond = sync.NewCond(&b.mu)
	b.playedFrames.Store(startFrames)

	var chunk [asyncPCMChunkFrames][2]float64
	prefillStart := time.Now()
	for b.count < asyncPCMPrefillFrames && !b.eof {
		if b.count >= 4096 && time.Since(prefillStart) >= asyncPCMPrefillMaxWait {
			break
		}
		if pf != nil && !pf.isEOF() && pf.unreadBytes() < asyncPCMMinAheadBytes {
			break
		}
		n, ok := src.Stream(chunk[:])
		if n > 0 {
			b.pushFramesLocked(chunk[:n])
		}
		if !ok {
			b.eof = true
			break
		}
	}
	go b.fillLoop()
	return b
}

func (b *asyncPCMBuffer) pushFramesLocked(frames [][2]float64) {
	capLen := len(b.ring)
	n := len(frames)
	if n > capLen-b.count {
		n = capLen - b.count
	}
	writePos := (b.head + b.count) % capLen
	first := capLen - writePos
	if first >= n {
		copy(b.ring[writePos:writePos+n], frames[:n])
	} else {
		copy(b.ring[writePos:], frames[:first])
		copy(b.ring[:n-first], frames[first:n])
	}
	b.count += n
}

func (b *asyncPCMBuffer) fillLoop() {
	defer func() {
		b.mu.Lock()
		if !b.stopped && !b.eof {
			b.eof = true
			b.cond.Broadcast()
		}
		b.mu.Unlock()
		close(b.doneCh)
	}()
	var chunk [asyncPCMChunkFrames][2]float64
	for {
		b.mu.Lock()
		for !b.stopped && !b.eof && len(b.ring)-b.count < asyncPCMChunkFrames {
			b.cond.Wait()
		}
		done := b.stopped || b.eof
		b.mu.Unlock()
		if done {
			return
		}
		if b.pf != nil && !b.pf.waitReadableOrStop(b.stopCh, asyncPCMMinAheadBytes) {
			b.mu.Lock()
			if !b.stopped && !b.eof {
				b.eof = true
				b.cond.Broadcast()
			}
			b.mu.Unlock()
			return
		}
		decStart := time.Now()
		n, ok := b.src.Stream(chunk[:])
		decDur := time.Since(decStart)
		b.mu.Lock()
		if decDur.Nanoseconds() > b.decodeMaxNs {
			b.decodeMaxNs = decDur.Nanoseconds()
		}
		if decDur >= 25*time.Millisecond {
			b.decodeSlowCount++
		}
		if b.stopped {
			b.mu.Unlock()
			return
		}
		if n > 0 {
			b.pushFramesLocked(chunk[:n])
			b.cond.Broadcast()
		}
		if !ok {
			b.eof = true
			b.cond.Broadcast()
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
	}
}

func (b *asyncPCMBuffer) Stream(samples [][2]float64) (int, bool) {
	lockStart := time.Now()
	b.mu.Lock()
	lockWait := time.Since(lockStart)
	if lockWait.Nanoseconds() > b.streamLockMaxNs {
		b.streamLockMaxNs = lockWait.Nanoseconds()
	}
	if lockWait >= 5*time.Millisecond {
		b.streamLockSlowCount++
	}
	now := time.Now()
	if !b.lastStreamAt.IsZero() {
		if gap := now.Sub(b.lastStreamAt); gap < 2*time.Second && gap.Nanoseconds() > b.streamGapMaxNs {
			b.streamGapMaxNs = gap.Nanoseconds()
		}
	}
	b.lastStreamAt = now
	if b.stopped {
		b.mu.Unlock()
		return 0, false
	}
	if len(samples) == 0 {
		b.mu.Unlock()
		return 0, true
	}
	if b.rebuffering {
		rebuffTarget := b.rebufferFrames
		if rebuffTarget <= 0 {
			rebuffTarget = int(outputSampleRate) / 2
		}
		if !b.eof && !b.stopped && b.count < rebuffTarget {
			b.cond.Signal()
			b.silentFrames += int64(len(samples))
			b.mu.Unlock()
			clear(samples)
			return len(samples), true
		}
		b.rebuffering = false
	}
	if b.count == 0 {
		if b.eof || b.stopped {
			b.mu.Unlock()
			return 0, false
		}
		b.underruns++
		b.consecutiveUnderruns++
		b.healthyFrames = 0
		if b.rebufferMaxFrames > b.rebufferMinFrames && b.rebufferMinFrames > 0 {
			switch b.consecutiveUnderruns {
			case 1:
				b.rebufferFrames = b.rebufferMinFrames
			case 2:
				next := b.rebufferMinFrames * 2
				if next > b.rebufferMaxFrames {
					next = b.rebufferMaxFrames
				}
				b.rebufferFrames = next
			default:
				b.rebufferFrames = b.rebufferMaxFrames
			}
		}
		if b.underruns <= 5 && b.outRate > 0 {
			ep := b.underruns
			rate := b.outRate
			rebufMs := int64(b.rebufferFrames) * 1000 / int64(rate)
			lmaxMs := b.streamLockMaxNs / 1e6
			dmaxMs := b.decodeMaxNs / 1e6
			gmaxMs := b.streamGapMaxNs / 1e6
			go audioDiagnostic("PCM starvation episode=%d rate=%d rebuf=%dms maxLockWait=%dms maxDecode=%dms maxFeedGap=%dms",
				ep, rate, rebufMs, lmaxMs, dmaxMs, gmaxMs)
		}
		b.rebuffering = true
		b.cond.Signal()
		b.silentFrames += int64(len(samples))
		b.mu.Unlock()
		clear(samples)
		return len(samples), true
	}
	n := len(samples)
	if n > b.count {
		n = b.count
	}
	capLen := len(b.ring)
	first := capLen - b.head
	if first >= n {
		copy(samples[:n], b.ring[b.head:b.head+n])
	} else {
		copy(samples[:first], b.ring[b.head:])
		copy(samples[first:n], b.ring[:n-first])
	}
	b.head = (b.head + n) % capLen
	b.count -= n
	if b.consecutiveUnderruns > 0 && b.outRate > 0 {
		b.healthyFrames += int64(n)
		if b.healthyFrames >= int64(b.outRate)*5 {
			b.consecutiveUnderruns = 0
			b.healthyFrames = 0
			if b.rebufferMinFrames > 0 {
				b.rebufferFrames = b.rebufferMinFrames
			}
		}
	}
	if capLen-b.count >= asyncPCMChunkFrames {
		b.cond.Signal()
	}
	b.mu.Unlock()
	b.playedFrames.Add(int64(n))
	return n, true
}

func (b *asyncPCMBuffer) Err() error { return nil }

func (b *asyncPCMBuffer) SignalStop() {
	b.stopOnce.Do(func() {
		close(b.stopCh)
		b.mu.Lock()
		b.stopped = true
		count, frames := b.underruns, b.silentFrames
		lockMax, lockSlow := b.streamLockMaxNs, b.streamLockSlowCount
		decMax, decSlow := b.decodeMaxNs, b.decodeSlowCount
		gapMax := b.streamGapMaxNs
		b.cond.Broadcast()
		b.mu.Unlock()
		if (count > 0 || lockSlow > 0 || decSlow > 0) && b.outRate > 0 {
			audioDiagnostic("PCM stats rate=%d underruns=%d silence=%dms maxLockWait=%dms(slow=%d) maxDecode=%dms(slow=%d) maxFeedGap=%dms",
				b.outRate, count, frames*1000/int64(b.outRate), lockMax/1e6, lockSlow, decMax/1e6, decSlow, gapMax/1e6)
		}
		if b.pf != nil {
			b.pf.mu.Lock()
			b.pf.cond.Broadcast()
			b.pf.mu.Unlock()
		}
	})
}

func (b *asyncPCMBuffer) WaitDone() {
	<-b.doneCh
}

func (b *asyncPCMBuffer) StopLoop() {
	b.SignalStop()
	b.WaitDone()
}

func (b *asyncPCMBuffer) PlayedMs() int64 {
	rate := int64(b.outRate)
	if rate <= 0 {
		rate = int64(outputSampleRateForPlatform())
	}
	return (b.playedFrames.Load() * 1000) / rate
}

// clampFloat64ToFloat32Stereo converts stereo [2]float64 frames to interleaved
// float32 samples clamped cleanly to [-1, 1], replacing NaN with 0 silence.
func clampFloat64ToFloat32Stereo(src [][2]float64, dst []float32) int {
	n := len(src)
	if maxF := len(dst) / 2; n > maxF {
		n = maxF
	}
	for i := 0; i < n; i++ {
		l := src[i][0]
		if math.IsNaN(l) {
			l = 0
		} else if l > 1.0 {
			l = 1.0
		} else if l < -1.0 {
			l = -1.0
		}
		r := src[i][1]
		if math.IsNaN(r) {
			r = 0
		} else if r > 1.0 {
			r = 1.0
		} else if r < -1.0 {
			r = -1.0
		}
		dst[2*i] = float32(l)
		dst[2*i+1] = float32(r)
	}
	return n
}

func (b *asyncPCMBuffer) DurationMs(fallback int64) int64 {
	if b.durMs > 0 {
		return b.durMs
	}
	return fallback
}

// IsDownloading reports whether a foreground stream resolve or download is active.
func (e *Engine) IsDownloading() bool {
	e.mu.Lock()
	downloading := (e.pendingFile != nil && !e.pendingFile.isEOF()) ||
		(e.streamFile != nil && !e.streamFile.isEOF()) ||
		(e.pending && e.ctrl == nil && e.pendingFile == nil)
	e.mu.Unlock()
	return downloading
}

// CancelPrefetch cancels any active background next-track prefetch without blocking.
func (e *Engine) CancelPrefetch() {
	e.cancelPrefetch(false)
}

func (e *Engine) cancelPrefetch(wait bool) {
	e.prefetchMu.Lock()
	cancel := e.prefetchCancel
	done := e.prefetchDone
	e.prefetchCancel = nil
	e.prefetchDone = nil
	e.prefetchTrack = 0
	e.prefetchQual = ""
	e.prefetchMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if wait && done != nil {
		<-done
	}
}

// PrefetchTrack downloads and caches an upcoming track in the background while idle.
func (e *Engine) PrefetchTrack(trackID int64, quality string, fallbackDurationMs int64, resolve func(ctx context.Context) (protocol.ResolvedStream, error)) {
	if trackID <= 0 || resolve == nil || e.cache == nil || !e.cache.Enabled() || e.IsDownloading() {
		return
	}
	if _, ok := e.cache.Lookup(trackID, quality); ok {
		return
	}
	if _, ok := e.cache.LookupResolved(trackID, quality); ok {
		return
	}
	sanQual := sanitizeQuality(quality)

	e.prefetchMu.Lock()
	if e.prefetchCancel != nil && e.prefetchTrack == trackID && e.prefetchQual == sanQual {
		e.prefetchMu.Unlock()
		return
	}
	prevCancel := e.prefetchCancel
	prevDone := e.prefetchDone
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	e.prefetchID++
	myID := e.prefetchID
	e.prefetchTrack = trackID
	e.prefetchQual = sanQual
	e.prefetchCancel = cancel
	e.prefetchDone = done
	e.prefetchMu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	go e.runPrefetch(ctx, cancel, prevDone, myID, trackID, quality, fallbackDurationMs, resolve, done)
}

func (e *Engine) runPrefetch(
	ctx context.Context,
	cancel context.CancelFunc,
	prevDone chan struct{},
	myID uint64,
	trackID int64,
	quality string,
	fallbackDurationMs int64,
	resolve func(ctx context.Context) (protocol.ResolvedStream, error),
	done chan struct{},
) {
	defer func() {
		cancel()
		e.prefetchMu.Lock()
		if e.prefetchID == myID {
			e.prefetchCancel = nil
			e.prefetchDone = nil
			e.prefetchTrack = 0
			e.prefetchQual = ""
		}
		e.prefetchMu.Unlock()
		close(done)
	}()

	if prevDone != nil {
		select {
		case <-prevDone:
		case <-ctx.Done():
			return
		}
	}
	if ctx.Err() != nil || e.IsDownloading() || e.cache == nil || !e.cache.Enabled() {
		return
	}

	stream, err := resolve(ctx)
	if err != nil || ctx.Err() != nil || stream.IsTrial || strings.TrimSpace(stream.URL) == "" {
		return
	}
	if stream.HasLoudness {
		e.cache.SaveLoudness(trackID, stream.GainDB, stream.Peak)
	}

	cacheQuality := strings.TrimSpace(stream.ActualQuality)
	if cacheQuality == "" {
		cacheQuality = quality
	}
	e.cache.RememberTier(trackID, quality, cacheQuality)
	if _, ok := e.cache.Lookup(trackID, cacheQuality); ok {
		return
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, stream.URL, nil)
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return
	}
	if resp.StatusCode >= 400 {
		_ = resp.Body.Close()
		return
	}

	tmpFile, cacheDir, stem, err := e.cache.PrepareTemp(trackID, cacheQuality)
	if err != nil {
		_ = resp.Body.Close()
		return
	}
	if stem == "" || cacheDir == "" {
		tmpName := tmpFile.Name()
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		_ = resp.Body.Close()
		return
	}

	pf := newProgressiveFileFromFile(tmpFile, resp.ContentLength)
	pf.fallbackDurationMs = fallbackDurationMs
	pf.onAbort = e.cache.ReleaseActive

	consumeDone := make(chan struct{})
	go func() {
		defer close(consumeDone)
		defer resp.Body.Close()
		pf.consumeWithCancel(ctx, cancel, resp.Body)
	}()

	if err := pf.waitForBytes(ctx, 4096); err != nil {
		cancel()
		_ = pf.Close()
		<-consumeDone
		return
	}

	formatKind := detectFormatFromPF(ctx, pf, stream.Ext, stream.URL)
	pf.markHeaderConfigured(formatKind, cacheDir, filepath.Join(cacheDir, stem+"."+formatKind), e.cache.CommitTemp)

	<-consumeDone

	if pf.isEOF() && pf.streamErr() == nil && ctx.Err() == nil {
		pf.mu.Lock()
		written := pf.written
		pf.mu.Unlock()
		if written > 4096 && fallbackDurationMs >= 60_000 {
			dec, fmtInfo, decErr := decodeAudioReader(formatKind, &boundedPFReader{pf: pf, size: written})
			if decErr != nil {
				pf.disableCommit()
			} else {
				if fmtInfo.SampleRate > 0 && dec.Len() > 0 {
					knownDurMs := fmtInfo.SampleRate.D(dec.Len()).Milliseconds()
					if knownDurMs < fallbackDurationMs-15_000 {
						pf.disableCommit()
					}
				}
				_ = dec.Close()
			}
		}
		pf.mu.Lock()
		canCommit := pf.onCommit != nil
		pf.mu.Unlock()
		if canCommit && !stream.HasLoudness && written > 4096 {
			if _, has := e.cache.GetLoudness(trackID); !has {
				if gainDB, peak, durMs, ok := analyzeReaderLoudnessCtx(ctx, &boundedPFReader{pf: pf, size: written}, formatKind); ok {
					if fallbackDurationMs < 60_000 || durMs <= 0 || durMs >= fallbackDurationMs-15_000 {
						e.cache.SaveLoudness(trackID, gainDB, peak)
					}
				}
			}
		}
	} else {
		pf.disableCommit()
	}
	_ = pf.Close()
}
