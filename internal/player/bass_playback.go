package player

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

type bassTrack struct {
	gen                uint64
	api                bassAPI
	handle             atomic.Uint32
	sourcePath         string
	baseOffset         uint64
	formatKind         string
	pf                 *progressiveFile
	closer             io.Closer
	cachePath          string
	cancelDL           context.CancelFunc
	abortIO            func()
	streamCleanup      func()
	syncDetach         func()
	loudDetach         func()
	loudUpdate         func(enabled bool, linearGain float64)
	info               bassChannelInfo
	durationMs         int64
	fallbackDurationMs int64
	isBufferedUser     bool
	endOnce            sync.Once
	upgradeMu          sync.Mutex
	closed             bool
	mu                 sync.Mutex
	deviceID           int
	paused             bool
	lastPosMs          atomic.Int64
	volumeLevel        float64
	loudEnabled        bool
	loudGain           float64
}

func (t *bassTrack) AbortIO() {
	if t == nil {
		return
	}
	if t.abortIO != nil {
		t.abortIO()
	}
	if t.pf != nil {
		t.pf.notifyClosed()
	}
}

func (t *bassTrack) currentHandle() uint32 {
	if t == nil {
		return 0
	}
	return t.handle.Load()
}

func (t *bassTrack) SetVolume(v float64) {
	if t == nil {
		return
	}
	h := t.currentHandle()
	if h == 0 {
		return
	}
	t.mu.Lock()
	t.volumeLevel = v
	t.mu.Unlock()
	_ = t.api.ChannelSetAttribute(h, bassAttribVol, bassVolumeToLinear(v))
}

func (t *bassTrack) SetLoudness(enabled bool, gainDB, peak float64, hasGain bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.loudEnabled = enabled
	if hasGain {
		t.loudGain = computeClampedLinearGain(gainDB, peak)
	}
	g := t.loudGain
	upd := t.loudUpdate
	t.mu.Unlock()
	if g <= 0 {
		g = 1.0
	}
	if upd != nil {
		upd(enabled, g)
	}
}

func (t *bassTrack) PositionMs() (posMs, durMs int64) {
	if t == nil {
		return 0, 0
	}
	h := t.currentHandle()
	if h == 0 {
		return t.lastPosMs.Load(), t.durationMs
	}
	posBytes, err := t.api.ChannelGetPosition(h)
	if err == nil {
		if sec := t.api.ChannelBytes2Seconds(h, posBytes); sec >= 0 {
			posMs = int64(sec * 1000.0)
			t.lastPosMs.Store(posMs)
		} else {
			posMs = t.lastPosMs.Load()
		}
	} else {
		posMs = t.lastPosMs.Load()
	}
	durMs = t.durationMs
	if lenBytes, lerr := t.api.ChannelGetLength(h); lerr == nil && lenBytes > 0 {
		if sec := t.api.ChannelBytes2Seconds(h, lenBytes); sec > 0 {
			durMs = int64(sec * 1000.0)
		}
	}
	if durMs <= 0 {
		durMs = t.fallbackDurationMs
	}
	return posMs, durMs
}

func (t *bassTrack) cleanup() {
	if t == nil {
		return
	}
	t.AbortIO()
	t.upgradeMu.Lock()
	t.closed = true
	h := t.handle.Swap(0)
	t.mu.Lock()
	syncDet := t.syncDetach
	loudDet := t.loudDetach
	stClean := t.streamCleanup
	t.syncDetach = nil
	t.loudDetach = nil
	t.loudUpdate = nil
	t.streamCleanup = nil
	t.mu.Unlock()
	t.upgradeMu.Unlock()

	if syncDet != nil {
		syncDet()
	}
	if loudDet != nil {
		loudDet()
	}
	if h != 0 {
		_ = t.api.ChannelStop(h)
		t.api.StreamFree(h)
	}
	if stClean != nil {
		stClean()
	}
}

// SetAudioEngineMode configures "auto" (default), "bass", or "legacy".
// An optional MUSICFOX_AUDIO_ENGINE environment variable overrides config when set.
func (e *Engine) SetAudioEngineMode(mode string) {
	norm := config.NormalizeAudioEngine(mode)
	e.mu.Lock()
	e.audioEngineMode = norm
	e.mu.Unlock()
}

func (e *Engine) effectiveAudioEngineMode() string {
	if env := strings.TrimSpace(os.Getenv("MUSICFOX_AUDIO_ENGINE")); env != "" {
		return config.NormalizeAudioEngine(env)
	}
	e.mu.Lock()
	m := e.audioEngineMode
	e.mu.Unlock()
	if m == "" {
		return "auto"
	}
	return m
}

// ActiveBackendName reports the currently active audio backend ("bass" or "legacy").
func (e *Engine) ActiveBackendName() string {
	e.mu.Lock()
	if e.bass != nil {
		e.mu.Unlock()
		return "bass"
	}
	if e.ctrl != nil || e.streamer != nil || e.sink != nil {
		e.mu.Unlock()
		return "legacy"
	}
	e.mu.Unlock()

	if e.effectiveAudioEngineMode() == "legacy" {
		return "legacy"
	}
	if api, err := e.ensureBassLoaded(); err == nil && api != nil && api.Available() {
		return "bass"
	}
	return "legacy"
}

func (e *Engine) ensureBassLoaded() (bassAPI, error) {
	e.bassOpMu.Lock()
	defer e.bassOpMu.Unlock()

	e.mu.Lock()
	api := e.bassAPI
	if api == nil {
		api = newNativeBassAPI()
		e.bassAPI = api
	}
	inited := e.bassInited
	e.mu.Unlock()

	if err := api.Load(); err != nil {
		return nil, err
	}
	if !api.Available() {
		return nil, errBassUnavailable
	}
	if !inited {
		e.mu.Lock()
		e.bassInited = true
		e.mu.Unlock()
	}
	return api, nil
}

func (e *Engine) resolveBassDevice(api bassAPI, deviceID string) (devIdx int, matched bool) {
	want := strings.TrimSpace(deviceID)
	if want == "" || strings.EqualFold(want, "default") {
		e.mu.Lock()
		cachedDef := e.bassDefaultDev
		e.mu.Unlock()
		if cachedDef >= 0 {
			return cachedDef, true
		}
		for i := uint32(1); i < 128; i++ {
			info, ok := api.GetDeviceInfo(i)
			if !ok {
				break
			}
			if info.Flags&bassDeviceEnabled != 0 && info.Flags&bassDeviceDefault != 0 {
				return int(i), true
			}
		}
		return -1, true
	}
	for i := uint32(1); i < 128; i++ {
		info, ok := api.GetDeviceInfo(i)
		if !ok {
			break
		}
		if info.Flags&bassDeviceEnabled == 0 {
			continue
		}
		if info.Driver != "" && strings.EqualFold(strings.TrimSpace(info.Driver), want) {
			return int(i), true
		}
		if info.Name != "" && strings.EqualFold(strings.TrimSpace(info.Name), want) {
			return int(i), true
		}
	}
	return 0, false
}

func (e *Engine) ensureBassDeviceInit(api bassAPI, reqDev int) (int, error) {
	e.bassOpMu.Lock()
	defer e.bassOpMu.Unlock()

	e.mu.Lock()
	if e.bassDevs == nil {
		e.bassDevs = make(map[int]bool)
	}
	if reqDev >= 0 && e.bassDevs[reqDev] {
		e.mu.Unlock()
		return reqDev, api.SetDevice(reqDev)
	}
	if reqDev < 0 && e.bassDefaultDev >= 0 && e.bassDevs[e.bassDefaultDev] {
		def := e.bassDefaultDev
		e.mu.Unlock()
		return def, api.SetDevice(def)
	}
	e.mu.Unlock()

	freq := uint32(outputSampleRateForPlatform())
	if freq == 0 {
		freq = bassDefaultFreqHz
	}
	actualDev, err := api.InitDevice(reqDev, freq)
	if err != nil {
		return -1, err
	}
	if actualDev < 0 {
		return -1, &bassError{op: "resolveBassDefaultDevice", code: bassErrDevice}
	}
	if err := api.SetDevice(actualDev); err != nil {
		return -1, err
	}
	e.mu.Lock()
	if e.bassDevs == nil {
		e.bassDevs = make(map[int]bool)
	}
	e.bassDevs[actualDev] = true
	if reqDev < 0 {
		e.bassDefaultDev = actualDev
	}
	e.mu.Unlock()
	return actualDev, nil
}

func (e *Engine) canUseBassForTrack(formatKind string) (bassAPI, int, bool) {
	mode := e.effectiveAudioEngineMode()
	if mode == "legacy" {
		return nil, 0, false
	}
	if !bassSupportedFormat(formatKind) {
		return nil, 0, false
	}
	e.mu.Lock()
	devID := e.audioDeviceID
	enh := e.audioEnhancements
	e.mu.Unlock()
	// On Windows in auto mode, honor custom enhanced-audio preference using legacy WASAPI.
	if isWindowsPlatform() && mode == "auto" && enh {
		return nil, 0, false
	}
	api, err := e.ensureBassLoaded()
	if err != nil || api == nil || !api.Available() {
		return nil, 0, false
	}
	if formatKind == "flac" && !api.HasFLACPlugin() {
		return nil, 0, false
	}
	reqDev, ok := e.resolveBassDevice(api, devID)
	if !ok {
		return nil, 0, false
	}
	actualDev, err := e.ensureBassDeviceInit(api, reqDev)
	if err != nil || actualDev < 0 {
		audioDiagnostic("BASS device init failed (req=%d): %v; falling back to legacy engine", reqDev, err)
		return nil, 0, false
	}
	return api, actualDev, true
}

func (e *Engine) startBassTrack(
	api bassAPI,
	devIdx int,
	myGen uint64,
	handle uint32,
	sourcePath string,
	baseOffset uint64,
	formatKind string,
	cancel context.CancelFunc,
	closer io.Closer,
	pf *progressiveFile,
	abortIO func(),
	streamCleanup func(),
	cachePath string,
	volLevel float64,
	fallbackDurationMs, trackID int64,
	initLoud LoudnessInfo,
	hasInitLoud bool,
	isBufferedUser bool,
) (bool, error) {
	info, _ := api.ChannelGetInfo(handle)
	var durMs int64
	if lenBytes, err := api.ChannelGetLength(handle); err == nil && lenBytes > 0 {
		if sec := api.ChannelBytes2Seconds(handle, lenBytes); sec > 0 {
			durMs = int64(sec * 1000.0)
		}
	}
	if durMs <= 0 {
		durMs = fallbackDurationMs
	}

	if pf != nil && fallbackDurationMs >= 60_000 && durMs > 0 && (!isBufferedUser || (formatKind != "mp3" && formatKind != "ogg")) {
		if durMs < fallbackDurationMs-15_000 {
			pf.disableCommit()
		}
	}

	loudGain := 1.0
	loudEnabled := e.loudnessEnabled.Load()
	if hasInitLoud {
		loudGain = computeClampedLinearGain(initLoud.GainDB, initLoud.Peak)
	} else if trackID > 0 {
		if saved, ok := e.cache.GetLoudness(trackID); ok {
			initLoud = saved
			hasInitLoud = true
			loudGain = computeClampedLinearGain(saved.GainDB, saved.Peak)
		}
	}

	e.mu.Lock()
	initSeekMs := e.pendingSeekMs
	e.mu.Unlock()
	appliedSeekMs := int64(0)
	if initSeekMs > 0 {
		targetSec := float64(initSeekMs) / 1000.0
		targetBytes := api.ChannelSeconds2Bytes(handle, targetSec)
		if targetBytes == ^uint64(0) {
			api.StreamFree(handle)
			if streamCleanup != nil {
				streamCleanup()
			}
			return false, nil
		}
		if lenBytes, lerr := api.ChannelGetLength(handle); lerr == nil && lenBytes > 0 && targetBytes >= lenBytes {
			targetBytes = clampBassSeekPos(lenBytes, info)
		}
		if serr := api.ChannelSetPosition(handle, targetBytes, bassPosByte|bassPosFlush); serr != nil {
			audioDiagnostic("BASS startup seek to %dms failed: %v; falling back to legacy decoder", initSeekMs, serr)
			api.StreamFree(handle)
			if streamCleanup != nil {
				streamCleanup()
			}
			return false, nil
		}
		appliedSeekMs = initSeekMs
	}

	_ = api.ChannelSetAttribute(handle, bassAttribVol, bassVolumeToLinear(volLevel))
	loudUpd, loudDet := api.AttachLoudness(handle, loudEnabled, loudGain)

	bt := &bassTrack{
		gen:                myGen,
		api:                api,
		sourcePath:         sourcePath,
		baseOffset:         baseOffset,
		formatKind:         formatKind,
		pf:                 pf,
		closer:             closer,
		cachePath:          cachePath,
		cancelDL:           cancel,
		abortIO:            abortIO,
		streamCleanup:      streamCleanup,
		loudDetach:         loudDet,
		loudUpdate:         loudUpd,
		info:               info,
		durationMs:         durMs,
		fallbackDurationMs: fallbackDurationMs,
		isBufferedUser:     isBufferedUser,
		deviceID:           devIdx,
		volumeLevel:        volLevel,
		loudEnabled:        loudEnabled,
		loudGain:           loudGain,
	}
	bt.handle.Store(handle)
	if appliedSeekMs > 0 {
		bt.lastPosMs.Store(appliedSeekMs)
	}

	onEnd := func() { e.onBassTrackEnd(bt) }
	onDevFail := func() { e.onBassDeviceFail(bt) }
	bt.syncDetach = api.SetSyncCallbacks(handle, onEnd, onDevFail)

	e.mu.Lock()
	if e.closed || e.gen.Load() != myGen {
		e.mu.Unlock()
		bt.cleanup()
		return false, nil
	}
	paused := e.pendingPaused
	bt.paused = paused
	e.pending = false
	e.pendingPaused = false
	e.pendingSeekMs = 0
	e.pendingCancel = nil
	e.pendingFile = nil
	e.cancelDL = cancel
	e.streamCloser = closer
	e.streamFile = pf
	e.streamCachePath = cachePath
	e.bass = bt
	if hasInitLoud {
		e.loudGen = myGen
		e.loudInfo = initLoud
		e.loudValid = true
	} else if e.loudValid && e.loudGen == myGen {
		bt.SetLoudness(loudEnabled, e.loudInfo.GainDB, e.loudInfo.Peak, true)
	}
	e.playing.Store(!paused)
	if durMs > 0 {
		e.durationMs = durMs
	}
	e.mu.Unlock()

	if !paused {
		if err := api.ChannelPlay(handle, false); err != nil {
			e.mu.Lock()
			if e.gen.Load() == myGen && e.bass == bt {
				e.bass = nil
				e.cancelDL = nil
				e.streamCloser = nil
				e.streamFile = nil
				e.streamCachePath = ""
				e.playing.Store(false)
			}
			e.mu.Unlock()
			bt.cleanup()
			return false, err
		}
	}
	audioDiagnostic("BASS playback started gen=%d fmt=%s rate=%d ch=%d buffered=%v dev=%d",
		myGen, formatKind, info.Freq, info.Chans, isBufferedUser, devIdx)
	return true, nil
}

func clampBassSeekPos(lenBytes uint64, info bassChannelInfo) uint64 {
	frameBytes := uint64(info.Chans) * 4
	if frameBytes == 0 {
		frameBytes = 8
	}
	if lenBytes > frameBytes {
		return lenBytes - frameBytes
	}
	return 0
}

func (e *Engine) onBassTrackEnd(bt *bassTrack) {
	if bt == nil {
		return
	}
	bt.endOnce.Do(func() {
		if e.gen.Load() != bt.gen {
			return
		}
		e.playing.Store(false)
		playedMs, durMs := bt.PositionMs()
		var dlErr error
		if bt.pf != nil {
			dlErr = bt.pf.streamErr()
		}
		e.mu.Lock()
		if e.gen.Load() != bt.gen {
			e.mu.Unlock()
			return
		}
		cb := e.onEnded
		errCb := e.onStreamError
		eDur := e.durationMs
		e.mu.Unlock()
		if durMs <= 0 {
			durMs = eDur
		}

		if dlErr != nil {
			nearEnd := isNearEndDecodeError(playedMs, durMs, dlErr, dlErr)
			if nearEnd && bt.pf != nil {
				bt.pf.disableCommit()
			}
			e.mu.Lock()
			var d detachedState
			hasDetached := false
			if e.gen.Load() == bt.gen {
				d = e.detachLocked()
				hasDetached = true
			}
			e.mu.Unlock()
			if hasDetached {
				e.cleanupDetached(d)
			}
			if bt.cachePath != "" {
				e.cache.Invalidate(bt.cachePath)
			}
			if nearEnd {
				if hasDetached && cb != nil {
					go cb()
				}
				return
			}
			if errCb != nil {
				go errCb(dlErr)
			}
			return
		}
		if cb != nil {
			go cb()
		}
	})
}

func (e *Engine) onBassDeviceFail(bt *bassTrack) {
	if bt == nil || e.gen.Load() != bt.gen {
		return
	}
	e.mu.Lock()
	if e.closed || e.gen.Load() != bt.gen || e.bass != bt {
		e.mu.Unlock()
		return
	}
	devID := e.audioDeviceID
	wasPlaying := e.playing.Load()
	e.mu.Unlock()

	reqDev, ok := e.resolveBassDevice(bt.api, devID)
	if !ok {
		reqDev = -1
	}
	// Force re-init on recovery attempt.
	e.mu.Lock()
	if e.bassDevs != nil && reqDev >= 0 {
		delete(e.bassDevs, reqDev)
	}
	if reqDev < 0 && e.bassDefaultDev >= 0 {
		delete(e.bassDevs, e.bassDefaultDev)
		e.bassDefaultDev = -1
	}
	e.mu.Unlock()
	actualDev, err := e.ensureBassDeviceInit(bt.api, reqDev)
	if err != nil || actualDev < 0 {
		audioDiagnostic("BASS device recovery init failed: %v", err)
		return
	}
	h := bt.currentHandle()
	if h == 0 || e.gen.Load() != bt.gen {
		return
	}
	if err := bt.api.ChannelSetDevice(h, uint32(actualDev)); err != nil {
		audioDiagnostic("BASS ChannelSetDevice recovery failed: %v", err)
		return
	}
	bt.mu.Lock()
	bt.deviceID = actualDev
	bt.mu.Unlock()
	if wasPlaying && e.gen.Load() == bt.gen {
		_ = bt.api.ChannelPlay(h, false)
	}
	audioDiagnostic("BASS device recovery succeeded dev=%d", actualDev)
}

func (e *Engine) seekBassTrack(bt *bassTrack, ms int64) error {
	if ms < 0 {
		ms = 0
	}
	curGen := bt.gen
	e.mu.Lock()
	waitDur := e.seekWaitTimeout
	e.mu.Unlock()
	if waitDur <= 0 {
		waitDur = 4 * time.Second
	}

	if bt.pf != nil && !bt.pf.isEOF() {
		total, _, _, _, _ := bt.pf.progress()
		durMs := bt.durationMs
		if durMs <= 0 {
			durMs = bt.fallbackDurationMs
		}
		var targetBytes int64
		needEOF := bt.isBufferedUser || total <= 0 || durMs <= 0
		if !needEOF {
			targetBytes = (total*ms)/durMs + 64*1024
			if targetBytes > total {
				targetBytes = total
			}
		}
		bt.pf.waitForSeek(waitDur, targetBytes, needEOF, func() bool {
			return e.gen.Load() == curGen
		})
		if e.gen.Load() != curGen {
			return nil
		}
	}

	h := bt.currentHandle()
	if h == 0 || e.gen.Load() != curGen {
		return nil
	}
	targetSec := float64(ms) / 1000.0
	posBytes := bt.api.ChannelSeconds2Bytes(h, targetSec)
	if posBytes == ^uint64(0) {
		return fmt.Errorf("bass seek position conversion failed")
	}
	if lenBytes, lerr := bt.api.ChannelGetLength(h); lerr == nil && lenBytes > 0 && posBytes >= lenBytes {
		posBytes = clampBassSeekPos(lenBytes, bt.info)
	}
	if err := bt.api.ChannelSetPosition(h, posBytes, bassPosByte|bassPosFlush); err == nil {
		bt.lastPosMs.Store(ms)
		return nil
	} else {
		// Upgrade buffered progressive stream to direct file stream once download finishes.
		if bt.isBufferedUser && bt.pf != nil && bt.pf.isEOF() && bt.sourcePath != "" {
			if upErr := e.upgradeBassTrackToFile(bt, ms); upErr == nil {
				return nil
			}
		}
		if bt.pf != nil && !bt.pf.isEOF() && bt.pf.streamErr() == nil {
			return errStreamBuffering
		}
		return err
	}
}

func (e *Engine) upgradeBassTrackToFile(bt *bassTrack, seekMs int64) error {
	e.mu.Lock()
	if e.gen.Load() != bt.gen || e.bass != bt {
		e.mu.Unlock()
		return nil
	}
	e.mu.Unlock()

	bt.mu.Lock()
	devIdx := bt.deviceID
	bt.mu.Unlock()
	flags := uint32(bassSampleFloat | bassAsyncFile)
	if bt.formatKind == "mp3" || bt.formatKind == "ogg" {
		flags |= bassStreamPrescan
	}
	newH, err := bt.api.CreateFileStream(devIdx, bt.sourcePath, bt.baseOffset, 0, flags)
	if err != nil {
		return err
	}
	newInfo, _ := bt.api.ChannelGetInfo(newH)
	newDurMs := int64(0)
	if lenBytes, lerr := bt.api.ChannelGetLength(newH); lerr == nil && lenBytes > 0 {
		if sec := bt.api.ChannelBytes2Seconds(newH, lenBytes); sec > 0 {
			newDurMs = int64(sec * 1000.0)
		}
	}
	targetBytes := bt.api.ChannelSeconds2Bytes(newH, float64(seekMs)/1000.0)
	if targetBytes != ^uint64(0) {
		if lenBytes, lerr := bt.api.ChannelGetLength(newH); lerr == nil && lenBytes > 0 && targetBytes >= lenBytes {
			targetBytes = clampBassSeekPos(lenBytes, newInfo)
		}
		if serr := bt.api.ChannelSetPosition(newH, targetBytes, bassPosByte|bassPosFlush); serr != nil {
			bt.api.StreamFree(newH)
			return serr
		}
	}

	bt.upgradeMu.Lock()
	if bt.closed || e.gen.Load() != bt.gen {
		bt.upgradeMu.Unlock()
		bt.api.StreamFree(newH)
		return nil
	}
	bt.mu.Lock()
	vol := bt.volumeLevel
	loudEn := bt.loudEnabled
	loudG := bt.loudGain
	oldSyncDet := bt.syncDetach
	oldLoudDet := bt.loudDetach
	oldStClean := bt.streamCleanup
	if newDurMs > 0 {
		bt.durationMs = newDurMs
	}
	bt.mu.Unlock()

	if devIdx >= 0 {
		_ = bt.api.ChannelSetDevice(newH, uint32(devIdx))
	}
	_ = bt.api.ChannelSetAttribute(newH, bassAttribVol, bassVolumeToLinear(vol))
	newLoudUpd, newLoudDet := bt.api.AttachLoudness(newH, loudEn, loudG)
	newSyncDet := bt.api.SetSyncCallbacks(newH, func() { e.onBassTrackEnd(bt) }, func() { e.onBassDeviceFail(bt) })

	e.mu.Lock()
	if e.gen.Load() != bt.gen || e.bass != bt || bt.closed {
		e.mu.Unlock()
		bt.upgradeMu.Unlock()
		newSyncDet()
		newLoudDet()
		bt.api.StreamFree(newH)
		return nil
	}
	wasPlaying := e.playing.Load()
	oldH := bt.handle.Swap(newH)
	bt.info = newInfo
	bt.isBufferedUser = false
	bt.mu.Lock()
	bt.syncDetach = newSyncDet
	bt.loudDetach = newLoudDet
	bt.loudUpdate = newLoudUpd
	bt.streamCleanup = nil
	bt.mu.Unlock()
	bt.lastPosMs.Store(seekMs)
	e.mu.Unlock()
	bt.upgradeMu.Unlock()

	if oldSyncDet != nil {
		oldSyncDet()
	}
	if oldLoudDet != nil {
		oldLoudDet()
	}
	if oldH != 0 {
		_ = bt.api.ChannelStop(oldH)
		bt.api.StreamFree(oldH)
	}
	if oldStClean != nil {
		oldStClean()
	}
	if wasPlaying && e.gen.Load() == bt.gen {
		_ = bt.api.ChannelPlay(newH, false)
	}
	return nil
}

func (e *Engine) tryOpenBassStreamFromFile(
	myGen uint64,
	cachedPath, formatKind string,
	baseOffset int64,
	fileCloser io.Closer,
	volLevel float64,
	fallbackDurationMs, trackID int64,
	initLoud LoudnessInfo,
	hasInitLoud bool,
) (bool, error) {
	api, devIdx, ok := e.canUseBassForTrack(formatKind)
	if !ok {
		return false, nil
	}
	flags := uint32(bassSampleFloat | bassAsyncFile)
	if formatKind == "mp3" || formatKind == "ogg" {
		flags |= bassStreamPrescan
	}
	var off uint64
	if baseOffset > 0 {
		off = uint64(baseOffset)
	}
	handle, err := api.CreateFileStream(devIdx, cachedPath, off, 0, flags)
	if err != nil {
		audioDiagnostic("BASS file open failed (%s, off=%d): %v; falling back to legacy decoder", formatKind, off, err)
		return false, nil
	}
	return e.startBassTrack(
		api, devIdx, myGen, handle, cachedPath, off, formatKind,
		nil, fileCloser, nil, nil, nil, cachedPath,
		volLevel, fallbackDurationMs, trackID, initLoud, hasInitLoud, false,
	)
}

func (e *Engine) tryOpenBassStreamFromPF(
	myGen uint64,
	pf *progressiveFile,
	formatKind string,
	baseOffset int64,
	cancel context.CancelFunc,
	volLevel float64,
	fallbackDurationMs, trackID int64,
	initLoud LoudnessInfo,
	hasInitLoud bool,
) (bool, error) {
	api, devIdx, ok := e.canUseBassForTrack(formatKind)
	if !ok {
		return false, nil
	}
	var off uint64
	if baseOffset > 0 {
		off = uint64(baseOffset)
	}
	if pf.isEOF() && pf.path != "" {
		flags := uint32(bassSampleFloat | bassAsyncFile)
		if formatKind == "mp3" || formatKind == "ogg" {
			flags |= bassStreamPrescan
		}
		handle, err := api.CreateFileStream(devIdx, pf.path, off, 0, flags)
		if err == nil {
			return e.startBassTrack(
				api, devIdx, myGen, handle, pf.path, off, formatKind,
				cancel, pf, pf, nil, nil, "",
				volLevel, fallbackDurationMs, trackID, initLoud, hasInitLoud, false,
			)
		}
		audioDiagnostic("BASS completed temp file open failed (%s): %v; falling back to legacy decoder", formatKind, err)
		return false, nil
	}

	// Still downloading progressively: use BASS native STREAMFILE_BUFFER backed by pure C/callback progressive reader.
	flags := uint32(bassSampleFloat)
	handle, abortIO, stClean, err := api.CreateProgressiveStream(devIdx, pf, off, flags)
	if err != nil {
		audioDiagnostic("BASS progressive open failed (%s): %v; falling back to legacy decoder", formatKind, err)
		return false, nil
	}
	return e.startBassTrack(
		api, devIdx, myGen, handle, pf.path, off, formatKind,
		cancel, pf, pf, abortIO, stClean, "",
		volLevel, fallbackDurationMs, trackID, initLoud, hasInitLoud, true,
	)
}
