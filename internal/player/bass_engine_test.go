package player

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/gopxl/beep/v2"
)

type fakeBassStream struct {
	handle     uint32
	path       string
	offset     uint64
	flags      uint32
	isProg     bool
	info       bassChannelInfo
	lenBytes   uint64
	posBytes   uint64
	playing    bool
	paused     bool
	freed      bool
	aborted    bool
	device     int
	attrs      map[uint32]float32
	loudEn     bool
	loudGain   float64
	onEnd      func()
	onDevFail  func()
}

type fakeBassAPI struct {
	mu             sync.Mutex
	available      bool
	hasFLAC        bool
	loadErr        error
	createErr      error
	progCreateErr  error
	seekErr        error
	seekErrProgOnly bool
	devices        map[uint32]bassDeviceInfo
	initedDevs     map[int]bool
	activeDev      int
	nextHandle     uint32
	customLenBytes uint64
	streams        map[uint32]*fakeBassStream
	createCalls    int
	progCalls      int
	setDevCalls    []int
	chSetDevCalls  []uint32
	lastProgPF     *progressiveFile
}

func newFakeBassAPI() *fakeBassAPI {
	return &fakeBassAPI{
		available:  true,
		hasFLAC:    true,
		devices:    make(map[uint32]bassDeviceInfo),
		initedDevs: make(map[int]bool),
		activeDev:  -1,
		nextHandle: 1,
		streams:    make(map[uint32]*fakeBassStream),
	}
}

func (f *fakeBassAPI) Load() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loadErr
}

func (f *fakeBassAPI) Available() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.available
}

func (f *fakeBassAPI) HasFLACPlugin() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.available && f.hasFLAC
}

func (f *fakeBassAPI) Close() {}

func (f *fakeBassAPI) InitDevice(device int, _ uint32) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	actual := device
	if actual < 0 {
		for i := uint32(1); i < 128; i++ {
			if d, ok := f.devices[i]; ok && d.Flags&bassDeviceEnabled != 0 && d.Flags&bassDeviceDefault != 0 {
				actual = int(i)
				break
			}
		}
		if actual < 0 {
			actual = 1 // concrete default device index
		}
	}
	f.initedDevs[actual] = true
	return actual, nil
}

func (f *fakeBassAPI) FreeDevice(device int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.initedDevs, device)
}

func (f *fakeBassAPI) SetDevice(device int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if device < 0 {
		return &bassError{op: "SetDevice(-1 forbidden)", code: bassErrDevice}
	}
	f.activeDev = device
	f.setDevCalls = append(f.setDevCalls, device)
	return nil
}

func (f *fakeBassAPI) GetDeviceInfo(device uint32) (bassDeviceInfo, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.devices[device]
	return d, ok
}

func (f *fakeBassAPI) CreateFileStream(device int, path string, offset, _ uint64, flags uint32) (uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if device < 0 {
		return 0, &bassError{op: "CreateFileStream(-1 forbidden)", code: bassErrDevice}
	}
	f.createCalls++
	if f.createErr != nil {
		return 0, f.createErr
	}
	h := f.nextHandle
	f.nextHandle++
	lenB := f.customLenBytes
	if lenB == 0 {
		lenB = uint64(44100 * 2 * 4 * 10) // 10s float32 stereo
	}
	f.streams[h] = &fakeBassStream{
		handle:   h,
		path:     path,
		offset:   offset,
		flags:    flags,
		info:     bassChannelInfo{Freq: 44100, Chans: 2, Flags: flags},
		lenBytes: lenB,
		device:   device,
		attrs:    make(map[uint32]float32),
	}
	return h, nil
}

func (f *fakeBassAPI) CreateProgressiveStream(device int, pf *progressiveFile, baseOffset uint64, flags uint32) (uint32, func(), func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if device < 0 {
		return 0, nil, nil, &bassError{op: "CreateProgressiveStream(-1 forbidden)", code: bassErrDevice}
	}
	f.progCalls++
	f.lastProgPF = pf
	if f.progCreateErr != nil {
		return 0, nil, nil, f.progCreateErr
	}
	h := f.nextHandle
	f.nextHandle++
	lenB := f.customLenBytes
	if lenB == 0 {
		lenB = uint64(44100 * 2 * 4 * 10)
	}
	st := &fakeBassStream{
		handle:   h,
		path:     pf.path,
		offset:   baseOffset,
		flags:    flags,
		isProg:   true,
		info:     bassChannelInfo{Freq: 44100, Chans: 2, Flags: flags},
		lenBytes: lenB,
		device:   device,
		attrs:    make(map[uint32]float32),
	}
	f.streams[h] = st
	abortIO := func() {
		f.mu.Lock()
		st.aborted = true
		f.mu.Unlock()
	}
	cleanup := func() {
		f.mu.Lock()
		st.aborted = true
		f.mu.Unlock()
	}
	return h, abortIO, cleanup, nil
}

func (f *fakeBassAPI) StreamFree(handle uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if st, ok := f.streams[handle]; ok {
		st.freed = true
		st.playing = false
	}
}

func (f *fakeBassAPI) ChannelPlay(handle uint32, restart bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.streams[handle]
	if !ok {
		return &bassError{op: "play", code: bassErrHandle}
	}
	if restart {
		st.posBytes = 0
	}
	st.playing = true
	st.paused = false
	return nil
}

func (f *fakeBassAPI) ChannelPause(handle uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.streams[handle]
	if !ok {
		return &bassError{op: "pause", code: bassErrHandle}
	}
	st.playing = false
	st.paused = true
	return nil
}

func (f *fakeBassAPI) ChannelStop(handle uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.streams[handle]
	if !ok {
		return &bassError{op: "stop", code: bassErrHandle}
	}
	st.playing = false
	return nil
}

func (f *fakeBassAPI) ChannelIsActive(handle uint32) uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.streams[handle]
	if !ok || st.freed {
		return bassActiveStopped
	}
	if st.playing {
		return bassActivePlaying
	}
	if st.paused {
		return bassActivePaused
	}
	return bassActiveStopped
}

func (f *fakeBassAPI) ChannelGetInfo(handle uint32) (bassChannelInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.streams[handle]
	if !ok {
		return bassChannelInfo{}, &bassError{op: "info", code: bassErrHandle}
	}
	return st.info, nil
}

func (f *fakeBassAPI) ChannelGetLength(handle uint32) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.streams[handle]
	if !ok {
		return 0, &bassError{op: "len", code: bassErrHandle}
	}
	return st.lenBytes, nil
}

func (f *fakeBassAPI) ChannelGetPosition(handle uint32) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.streams[handle]
	if !ok {
		return 0, &bassError{op: "pos", code: bassErrHandle}
	}
	return st.posBytes, nil
}

func (f *fakeBassAPI) ChannelSetPosition(handle uint32, pos uint64, _ uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.streams[handle]
	if !ok {
		return &bassError{op: "setpos", code: bassErrHandle}
	}
	if f.seekErr != nil && (!f.seekErrProgOnly || st.isProg) {
		return f.seekErr
	}
	st.posBytes = pos
	return nil
}

func (f *fakeBassAPI) ChannelBytes2Seconds(_ uint32, pos uint64) float64 {
	return float64(pos) / float64(44100*2*4)
}

func (f *fakeBassAPI) ChannelSeconds2Bytes(_ uint32, sec float64) uint64 {
	if sec < 0 {
		sec = 0
	}
	return uint64(sec * float64(44100*2*4))
}

func (f *fakeBassAPI) ChannelSetAttribute(handle uint32, attrib uint32, val float32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.streams[handle]
	if !ok {
		return &bassError{op: "setattr", code: bassErrHandle}
	}
	st.attrs[attrib] = val
	return nil
}

func (f *fakeBassAPI) ChannelGetAttribute(handle uint32, attrib uint32) (float32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.streams[handle]
	if !ok {
		return 0, &bassError{op: "getattr", code: bassErrHandle}
	}
	return st.attrs[attrib], nil
}

func (f *fakeBassAPI) ChannelSetDevice(handle uint32, device uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.streams[handle]
	if !ok {
		return &bassError{op: "chsetdev", code: bassErrHandle}
	}
	st.device = int(device)
	f.chSetDevCalls = append(f.chSetDevCalls, device)
	return nil
}

func (f *fakeBassAPI) ChannelGetData(_ uint32, _ []byte) (int, error) {
	return 0, nil
}

func (f *fakeBassAPI) AttachLoudness(handle uint32, enabled bool, linearGain float64) (func(bool, float64), func()) {
	f.mu.Lock()
	st := f.streams[handle]
	if st != nil {
		st.loudEn = enabled
		st.loudGain = linearGain
	}
	f.mu.Unlock()
	upd := func(e bool, g float64) {
		f.mu.Lock()
		if st != nil {
			st.loudEn = e
			st.loudGain = g
		}
		f.mu.Unlock()
	}
	return upd, func() {}
}

func (f *fakeBassAPI) SetSyncCallbacks(handle uint32, onEnd func(), onDevFail func()) func() {
	f.mu.Lock()
	if st, ok := f.streams[handle]; ok {
		st.onEnd = onEnd
		st.onDevFail = onDevFail
	}
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		if st, ok := f.streams[handle]; ok {
			st.onEnd = nil
			st.onDevFail = nil
		}
		f.mu.Unlock()
	}
}

type stubNoopSink struct {
	mu       sync.Mutex
	rate     beep.SampleRate
	devID    string
	played   bool
	cleared  bool
	closed   bool
}

func newStubNoopSink() *stubNoopSink {
	return &stubNoopSink{rate: 44100, devID: "default"}
}
func (s *stubNoopSink) Lock()                            { s.mu.Lock() }
func (s *stubNoopSink) Unlock()                          { s.mu.Unlock() }
func (s *stubNoopSink) Play(_ beep.Streamer)             { s.mu.Lock(); s.played = true; s.mu.Unlock() }
func (s *stubNoopSink) Clear()                           { s.mu.Lock(); s.cleared = true; s.mu.Unlock() }
func (s *stubNoopSink) Close() error                     { s.mu.Lock(); s.closed = true; s.mu.Unlock(); return nil }
func (s *stubNoopSink) ActiveDeviceID() string           { return s.devID }
func (s *stubNoopSink) SetOutputConfig(id string, _ bool) error { s.devID = id; return nil }
func (s *stubNoopSink) OutputRate() beep.SampleRate      { return s.rate }

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestBassVolumeToLinearCurve(t *testing.T) {
	if got := bassVolumeToLinear(0); got != 0 {
		t.Fatalf("vol 0 = %v, want 0", got)
	}
	if got := bassVolumeToLinear(0.0005); got != 0 {
		t.Fatalf("vol 0.0005 = %v, want 0", got)
	}
	if got := bassVolumeToLinear(1.0); math.Abs(float64(got-1.0)) > 1e-5 {
		t.Fatalf("vol 1 = %v, want 1", got)
	}
	for _, v := range []float64{0.1, 0.25, 0.5, 0.8} {
		gain, silent := volumeToGain(v)
		if silent {
			t.Fatalf("vol %v unexpectedly silent", v)
		}
		want := math.Pow(2, gain)
		got := float64(bassVolumeToLinear(v))
		if math.Abs(got-want) > 1e-4 {
			t.Fatalf("vol %v: bass=%v legacy_linear=%v", v, got, want)
		}
	}
}

func TestFindAppLocalBassLibs(t *testing.T) {
	dir := t.TempDir()
	libName := "libbass.so"
	flacName := "libbassflac.so"
	if runtime.GOOS == "darwin" {
		libName = "libbass.dylib"
		flacName = "libbassflac.dylib"
	} else if runtime.GOOS == "windows" {
		libName = "bass.dll"
		flacName = "bassflac.dll"
	}
	setBassTestLibDirOverride(dir)
	defer setBassTestLibDirOverride("")

	if bp, fp := findAppLocalBassLibs("", libName, flacName); bp != "" || fp != "" {
		t.Fatalf("expected empty on empty dir, got %q %q", bp, fp)
	}
	if err := os.WriteFile(filepath.Join(dir, libName), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, flacName), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	bp, fp := findAppLocalBassLibs("", libName, flacName)
	if !filepath.IsAbs(bp) || !filepath.IsAbs(fp) {
		t.Fatalf("expected absolute app-local paths, got %q %q", bp, fp)
	}
}

func TestBassEngineCacheHitPlaybackControlsAndLoudness(t *testing.T) {
	fake := newFakeBassAPI()
	cacheDir := t.TempDir()
	wavData := buildTestWAV(44100, 44100*2)
	cacheFile := filepath.Join(cacheDir, "mf_101_standard.wav")
	if err := os.WriteFile(cacheFile, wavData, 0o644); err != nil {
		t.Fatal(err)
	}

	var ended atomic.Int32
	eng := NewEngine(0.5, func() { ended.Add(1) })
	defer eng.Close()
	eng.bassAPI = fake
	eng.sink = newStubNoopSink()
	if err := eng.ConfigureCache(cacheDir, 100, nil); err != nil {
		t.Fatal(err)
	}
	eng.SetLoudnessNormalization(true)

	gen := eng.PreparePlayAt(2000, 500)
	if err := eng.PlayTrackWithGen(gen, 101, "standard", 2000, func(context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{}, errors.New("should not resolve on cache hit")
	}); err != nil {
		t.Fatalf("PlayTrackWithGen cache hit failed: %v", err)
	}
	if eng.ActiveBackendName() != "bass" {
		t.Fatalf("ActiveBackendName = %q, want bass", eng.ActiveBackendName())
	}

	pos, dur, playing := eng.PositionMs()
	if !playing || dur != 10000 || pos != 500 {
		t.Fatalf("unexpected initial state: pos=%d dur=%d playing=%v", pos, dur, playing)
	}

	// Pause / Resume / Toggle.
	eng.Pause()
	if eng.IsPlaying() {
		t.Fatal("expected paused")
	}
	eng.Resume()
	if !eng.IsPlaying() {
		t.Fatal("expected resumed")
	}
	if eng.Toggle() {
		t.Fatal("expected Toggle to pause")
	}
	if !eng.Toggle() {
		t.Fatal("expected Toggle to resume")
	}

	// Volume + Loudness live update.
	eng.SetVolume(0.25)
	eng.applyAnalyzedLoudness(gen, -6.0, 0.9)
	fake.mu.Lock()
	st := fake.streams[1]
	volAttr := st.attrs[bassAttribVol]
	loudEn := st.loudEn
	loudGain := st.loudGain
	fake.mu.Unlock()
	if math.Abs(float64(volAttr-bassVolumeToLinear(0.25))) > 1e-4 {
		t.Fatalf("BASS volume attr = %v, want %v", volAttr, bassVolumeToLinear(0.25))
	}
	wantGain := computeClampedLinearGain(-6.0, 0.9)
	if !loudEn || math.Abs(loudGain-wantGain) > 1e-5 {
		t.Fatalf("loudness state = (%v, %v), want (true, %v)", loudEn, loudGain, wantGain)
	}

	// Seek.
	if err := eng.SeekMs(3250); err != nil {
		t.Fatalf("SeekMs failed: %v", err)
	}
	pos, _, _ = eng.PositionMs()
	if pos != 3250 {
		t.Fatalf("pos after seek = %d, want 3250", pos)
	}

	// Track end callback fires once.
	fake.mu.Lock()
	onEnd := st.onEnd
	fake.mu.Unlock()
	onEnd()
	onEnd()
	deadline := time.Now().Add(time.Second)
	for ended.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if ended.Load() != 1 {
		t.Fatalf("onEnded count = %d, want 1", ended.Load())
	}
}

func TestBassEngineProgressiveSingleHTTPRequestAndSeekUpgrade(t *testing.T) {
	fake := newFakeBassAPI()
	wavData := buildTestWAV(44100, 44100*3)
	var httpCount atomic.Int32

	eng := NewEngine(0.8, nil)
	defer eng.Close()
	eng.bassAPI = fake
	eng.sink = newStubNoopSink()
	eng.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			httpCount.Add(1)
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(wavData)),
				Body:          io.NopCloser(bytes.NewReader(wavData)),
				Header:        make(http.Header),
			}, nil
		}),
	}
	cacheDir := t.TempDir()
	if err := eng.ConfigureCache(cacheDir, 100, nil); err != nil {
		t.Fatal(err)
	}
	dlDone := make(chan struct{}, 1)
	eng.SetOnDownloadComplete(func() {
		select {
		case dlDone <- struct{}{}:
		default:
		}
	})

	gen := eng.PreparePlay(3000)
	err := eng.PlayTrackWithGen(gen, 202, "standard", 3000, func(context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{URL: "http://example.invalid/track.wav", Ext: "wav", ActualQuality: "standard"}, nil
	})
	if err != nil {
		t.Fatalf("PlayTrackWithGen failed: %v", err)
	}
	if httpCount.Load() != 1 {
		t.Fatalf("HTTP request count = %d, want 1", httpCount.Load())
	}
	if eng.ActiveBackendName() != "bass" {
		t.Fatalf("expected bass backend, got %q", eng.ActiveBackendName())
	}
	select {
	case <-dlDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for download complete notification")
	}

	// Simulate buffered stream returning BASS_ERROR_NOTAVAIL on seek after EOF -> upgrades to file stream!
	fake.mu.Lock()
	fake.streams[1].isProg = true
	eng.mu.Lock()
	if eng.bass != nil {
		eng.bass.isBufferedUser = true
	}
	eng.mu.Unlock()
	fake.seekErr = &bassError{op: "setpos", code: bassErrNotAvail}
	fake.seekErrProgOnly = true
	fake.mu.Unlock()

	if err := eng.SeekMs(1500); err != nil {
		t.Fatalf("expected seek upgrade to succeed, got %v", err)
	}
	fake.mu.Lock()
	fake.seekErr = nil
	fake.seekErrProgOnly = false
	fake.mu.Unlock()
	if httpCount.Load() != 1 {
		t.Fatalf("seek upgrade triggered extra HTTP request: count=%d", httpCount.Load())
	}
}

func TestBassEngineCancellationIgnoresStaleEndAndFallbackNoSecondHTTP(t *testing.T) {
	fake := newFakeBassAPI()
	wavData := buildTestWAV(44100, 44100*2)
	var httpCount atomic.Int32
	var ended atomic.Int32

	eng := NewEngine(0.8, func() { ended.Add(1) })
	defer eng.Close()
	eng.bassAPI = fake
	eng.sink = newStubNoopSink()
	eng.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			httpCount.Add(1)
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(wavData)),
				Body:          io.NopCloser(bytes.NewReader(wavData)),
				Header:        make(http.Header),
			}, nil
		}),
	}

	// 1. Start track 1 on BASS, then stop -> stale onEnd MUST be ignored.
	gen1 := eng.PreparePlay(2000)
	if err := eng.PlayTrackWithGen(gen1, 301, "standard", 2000, func(context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{URL: "http://example.invalid/t1.wav", Ext: "wav", ActualQuality: "standard"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	staleEnd := fake.streams[1].onEnd
	fake.mu.Unlock()
	eng.Stop()
	if staleEnd != nil {
		staleEnd()
	}
	time.Sleep(30 * time.Millisecond)
	if ended.Load() != 0 {
		t.Fatalf("stale onEnd fired %d times after Stop", ended.Load())
	}

	// 2. Fallback to legacy when BASS returns BASS_ERROR_FILEFORM -> ZERO second HTTP request!
	httpCount.Store(0)
	fake.createErr = &bassError{op: "open", code: bassErrFileForm}
	fake.progCreateErr = &bassError{op: "open", code: bassErrFileForm}
	gen2 := eng.PreparePlay(2000)
	if err := eng.PlayTrackWithGen(gen2, 302, "standard", 2000, func(context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{URL: "http://example.invalid/t2.wav", Ext: "wav", ActualQuality: "standard"}, nil
	}); err != nil {
		t.Fatalf("fallback to legacy failed: %v", err)
	}
	if httpCount.Load() != 1 {
		t.Fatalf("fallback issued %d HTTP requests, want 1", httpCount.Load())
	}
	if eng.ActiveBackendName() != "legacy" {
		t.Fatalf("expected legacy backend after BASS fallback, got %q", eng.ActiveBackendName())
	}
	eng.Stop()

	// 3. Explicit legacy mode skips BASS entirely.
	fake.createErr = nil
	fake.progCreateErr = nil
	eng.SetAudioEngineMode("legacy")
	if eng.ActiveBackendName() != "legacy" {
		t.Fatalf("expected legacy when mode=legacy, got %q", eng.ActiveBackendName())
	}
}

func TestBassEngineMidStreamErrorAndLiveDeviceSwitch(t *testing.T) {
	fake := newFakeBassAPI()
	fake.devices[1] = bassDeviceInfo{Name: "Speakers", Driver: "dev-speakers", Flags: bassDeviceEnabled | bassDeviceDefault}
	fake.devices[2] = bassDeviceInfo{Name: "USB DAC", Driver: "dev-usb-dac", Flags: bassDeviceEnabled}

	cacheDir := t.TempDir()
	wavData := buildTestWAV(44100, 44100*2)
	cacheFile := filepath.Join(cacheDir, "mf_401_standard.wav")
	if err := os.WriteFile(cacheFile, wavData, 0o644); err != nil {
		t.Fatal(err)
	}

	var streamErr atomic.Value
	eng := NewEngine(0.8, nil)
	defer eng.Close()
	eng.bassAPI = fake
	eng.sink = newStubNoopSink()
	eng.SetOnStreamError(func(err error) { streamErr.Store(err) })
	if err := eng.ConfigureCache(cacheDir, 100, nil); err != nil {
		t.Fatal(err)
	}

	gen := eng.PreparePlay(2000)
	if err := eng.PlayTrackWithGen(gen, 401, "standard", 2000, func(context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{}, errors.New("unexpected")
	}); err != nil {
		t.Fatal(err)
	}

	// Live device switch must move the active channel without resetting playback.
	if err := eng.SetOutputConfig("dev-usb-dac", false); err != nil {
		t.Fatalf("SetOutputConfig failed: %v", err)
	}
	fake.mu.Lock()
	switched := len(fake.chSetDevCalls) == 1 && fake.chSetDevCalls[0] == 2
	fake.mu.Unlock()
	if !switched {
		t.Fatalf("expected ChannelSetDevice(2), got %v", fake.chSetDevCalls)
	}

	// Simulate mid-stream download error on a progressive file.
	pf := &progressiveFile{dlErr: errors.New("network reset")}
	pf.cond = sync.NewCond(&pf.mu)
	eng.mu.Lock()
	eng.bass.pf = pf
	bt := eng.bass
	eng.mu.Unlock()
	eng.onBassTrackEnd(bt)

	deadline := time.Now().Add(time.Second)
	for streamErr.Load() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if streamErr.Load() == nil {
		t.Fatal("expected onStreamError for mid-stream download failure")
	}
}

func TestBassEngineDefaultProductionPathUsesRealDefaultDevice(t *testing.T) {
	fake := newFakeBassAPI()
	fake.devices[1] = bassDeviceInfo{Name: "Built-in Output", Driver: "builtin", Flags: bassDeviceEnabled}
	fake.devices[2] = bassDeviceInfo{Name: "Default DAC", Driver: "dac", Flags: bassDeviceEnabled | bassDeviceDefault}

	cacheDir := t.TempDir()
	wavData := buildTestWAV(44100, 44100*3)
	if err := os.WriteFile(filepath.Join(cacheDir, "mf_501_standard.wav"), wavData, 0o644); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(0.8, nil)
	defer eng.Close()
	eng.bassAPI = fake
	eng.sink = newStubNoopSink()
	if err := eng.ConfigureCache(cacheDir, 100, nil); err != nil {
		t.Fatal(err)
	}

	gen := eng.PreparePlayAt(3000, 750)
	if err := eng.PlayTrackWithGen(gen, 501, "standard", 3000, func(context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{}, errors.New("unexpected resolve")
	}); err != nil {
		t.Fatalf("PlayTrackWithGen failed: %v", err)
	}
	if eng.ActiveBackendName() != "bass" {
		t.Fatalf("expected bass backend, got %q", eng.ActiveBackendName())
	}
	fake.mu.Lock()
	st := fake.streams[1]
	dev := st.device
	setCalls := append([]int(nil), fake.setDevCalls...)
	fake.mu.Unlock()
	if dev != 2 {
		t.Fatalf("expected real default device index 2, got %d", dev)
	}
	for _, c := range setCalls {
		if c < 0 {
			t.Fatalf("SetDevice called with negative index %d", c)
		}
	}
	pos, _, _ := eng.PositionMs()
	if pos != 750 {
		t.Fatalf("startup seek pos = %d, want 750", pos)
	}
}

func TestBassEngineStartupSeekFailureNotSilentlyIgnored(t *testing.T) {
	fake := newFakeBassAPI()
	fake.seekErr = &bassError{op: "setpos", code: bassErrPosition}

	cacheDir := t.TempDir()
	wavData := buildTestWAV(44100, 44100*2)
	if err := os.WriteFile(filepath.Join(cacheDir, "mf_502_standard.wav"), wavData, 0o644); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(0.8, nil)
	defer eng.Close()
	eng.bassAPI = fake
	eng.sink = newStubNoopSink()
	if err := eng.ConfigureCache(cacheDir, 100, nil); err != nil {
		t.Fatal(err)
	}

	gen := eng.PreparePlayAt(2000, 500)
	if err := eng.PlayTrackWithGen(gen, 502, "standard", 2000, func(context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{}, errors.New("unexpected")
	}); err != nil {
		t.Fatalf("expected clean fallback on startup seek failure, got %v", err)
	}
	// BASS must have fallen back cleanly instead of silently ignoring startup seek.
	if eng.ActiveBackendName() != "legacy" {
		t.Fatalf("expected legacy fallback when BASS startup seek fails, got %q", eng.ActiveBackendName())
	}
	fake.mu.Lock()
	freed := fake.streams[1].freed
	fake.mu.Unlock()
	if !freed {
		t.Fatal("failed BASS stream handle was not freed")
	}
}

func TestBassEngineWindowsCustomEnhancementsFallback(t *testing.T) {
	orig := isWindowsPlatform
	isWindowsPlatform = func() bool { return true }
	defer func() { isWindowsPlatform = orig }()

	fake := newFakeBassAPI()
	eng := NewEngine(0.8, nil)
	defer eng.Close()
	eng.bassAPI = fake
	eng.sink = newStubNoopSink()

	// Default Windows config (enhancements=false, mode=auto) uses BASS.
	if _, _, ok := eng.canUseBassForTrack("flac"); !ok {
		t.Fatal("expected Windows default config (enhancements=false) to use BASS")
	}

	// Custom Windows enhanced audio preference (enhancements=true, mode=auto) falls back to legacy WASAPI.
	if err := eng.SetOutputConfig("default", true); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := eng.canUseBassForTrack("flac"); ok {
		t.Fatal("expected Windows enhancements=true in auto mode to fall back to legacy")
	}

	// Explicit mode="bass" still honors BASS choice.
	eng.SetAudioEngineMode("bass")
	if _, _, ok := eng.canUseBassForTrack("flac"); !ok {
		t.Fatal("expected explicit mode=bass to use BASS even with enhancements=true")
	}
}

func TestBassEngineConcurrentUpgradeAndStopRace(t *testing.T) {
	fake := newFakeBassAPI()
	wavData := buildTestWAV(44100, 44100*2)
	eng := NewEngine(0.8, nil)
	defer eng.Close()
	eng.bassAPI = fake
	eng.sink = newStubNoopSink()
	eng.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(wavData)),
				Body:          io.NopCloser(bytes.NewReader(wavData)),
				Header:        make(http.Header),
			}, nil
		}),
	}

	for i := 0; i < 20; i++ {
		gen := eng.PreparePlay(2000)
		if err := eng.PlayTrackWithGen(gen, int64(600+i), "standard", 2000, func(context.Context) (protocol.ResolvedStream, error) {
			return protocol.ResolvedStream{URL: "http://example.invalid/race.wav", Ext: "wav", ActualQuality: "standard"}, nil
		}); err != nil {
			t.Fatal(err)
		}
		eng.mu.Lock()
		bt := eng.bass
		if bt != nil {
			bt.isBufferedUser = true
		}
		eng.mu.Unlock()
		fake.mu.Lock()
		fake.seekErr = &bassError{op: "setpos", code: bassErrNotAvail}
		fake.mu.Unlock()

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = eng.SeekMs(500)
		}()
		go func() {
			defer wg.Done()
			eng.Stop()
		}()
		wg.Wait()
		fake.mu.Lock()
		fake.seekErr = nil
		fake.mu.Unlock()
	}
}

func TestBassEngineTruncatedProgressiveNonTrialNotCached(t *testing.T) {
	shortWAV := buildTestWAV(44100, 44100*2) // 2s WAV
	shortFLAC := buildTestFLAC(t, 44100, 44100*2)

	// 1. Short non-trial progressive WAV (both completed file & buffered user stream) with 180s expected duration must NOT be cached.
	for _, tc := range []struct {
		name      string
		trackID   int64
		ext       string
		data      []byte
		slowTail  bool
	}{
		{"WAV_Complete", 701, "wav", shortWAV, false},
		{"WAV_Buffered", 702, "wav", shortWAV, true},
		{"FLAC_Buffered", 703, "flac", shortFLAC, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeBassAPI()
			fake.customLenBytes = uint64(44100 * 2 * 4 * 2) // 2s reported duration
			cacheDir := t.TempDir()
			eng := NewEngine(0.8, nil)
			defer eng.Close()
			eng.bassAPI = fake
			eng.sink = newStubNoopSink()
			if err := eng.ConfigureCache(cacheDir, 64, nil); err != nil {
				t.Fatal(err)
			}
			eng.httpClient = &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if !tc.slowTail {
						return &http.Response{
							StatusCode:    http.StatusOK,
							ContentLength: int64(len(tc.data)),
							Body:          io.NopCloser(bytes.NewReader(tc.data)),
							Header:        make(http.Header),
						}, nil
					}
					pr, pw := io.Pipe()
					split := len(tc.data) - 1024
					if split < len(tc.data)/2 {
						split = len(tc.data) / 2
					}
					go func() {
						_, _ = pw.Write(tc.data[:split])
						time.Sleep(150 * time.Millisecond)
						_, _ = pw.Write(tc.data[split:])
						_ = pw.Close()
					}()
					return &http.Response{
						StatusCode:    http.StatusOK,
						ContentLength: int64(len(tc.data)),
						Body:          pr,
						Header:        make(http.Header),
					}, nil
				}),
			}

			gen := eng.PreparePlay(180_000)
			err := eng.PlayTrackWithGen(gen, tc.trackID, "standard", 180_000, func(context.Context) (protocol.ResolvedStream, error) {
				return protocol.ResolvedStream{
					URL:           "http://example.invalid/short." + tc.ext,
					Ext:           tc.ext,
					ActualQuality: "standard",
					IsTrial:       false,
				}, nil
			})
			if err != nil {
				t.Fatalf("PlayTrackWithGen failed: %v", err)
			}
			// Wait for download to finish before stopping.
			time.Sleep(260 * time.Millisecond)
			eng.Stop()
			if st := eng.CacheStats(); st.Files != 0 {
				t.Fatalf("%s: expected 0 cached files for truncated non-trial track, got %+v", tc.name, st)
			}
		})
	}

	// 2. Verify sticky disableCommit prevents markHeaderConfigured from re-enabling commit.
	f, err := os.CreateTemp(t.TempDir(), "sticky-*.wav")
	if err != nil {
		t.Fatal(err)
	}
	pf := newProgressiveFileFromFile(f, int64(len(shortWAV)))
	pf.disableCommit()
	pf.markHeaderConfigured("wav", t.TempDir(), filepath.Join(t.TempDir(), "should_not_commit.wav"), func(_, _, _ string) {
		t.Fatal("onCommit must not be called after disableCommit")
	})
	pf.mu.Lock()
	hasCommit := pf.onCommit != nil || pf.cacheTarget != "" || !pf.commitDisabled
	pf.mu.Unlock()
	_ = pf.Close()
	if hasCommit {
		t.Fatal("markHeaderConfigured re-enabled commit after disableCommit")
	}

	// 3. Full-length non-trial progressive track (durMs == fallbackDurationMs) IS cached.
	t.Run("FullTrackCached", func(t *testing.T) {
		fake := newFakeBassAPI()
		fake.customLenBytes = uint64(44100 * 2 * 4 * 2) // matches real 2s WAV
		cacheDir := t.TempDir()
		eng := NewEngine(0.8, nil)
		defer eng.Close()
		eng.bassAPI = fake
		eng.sink = newStubNoopSink()
		if err := eng.ConfigureCache(cacheDir, 64, nil); err != nil {
			t.Fatal(err)
		}
		eng.httpClient = &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode:    http.StatusOK,
					ContentLength: int64(len(shortWAV)),
					Body:          io.NopCloser(bytes.NewReader(shortWAV)),
					Header:        make(http.Header),
				}, nil
			}),
		}
		gen := eng.PreparePlay(2_000)
		err := eng.PlayTrackWithGen(gen, 704, "standard", 2_000, func(context.Context) (protocol.ResolvedStream, error) {
			return protocol.ResolvedStream{
				URL:           "http://example.invalid/full.wav",
				Ext:           "wav",
				ActualQuality: "standard",
				IsTrial:       false,
			}, nil
		})
		if err != nil {
			t.Fatalf("PlayTrackWithGen failed: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
		eng.Stop()
		if st := eng.CacheStats(); st.Files != 1 {
			t.Fatalf("expected full non-trial track to be cached (Files=1), got %+v", st)
		}
	})
}
