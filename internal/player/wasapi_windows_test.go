//go:build windows

package player

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
	"golang.org/x/sys/windows"
)

type silentStreamer struct {
	remaining int
}

func (s *silentStreamer) Stream(samples [][2]float64) (int, bool) {
	if s.remaining <= 0 {
		return 0, false
	}
	n := len(samples)
	if n > s.remaining {
		n = s.remaining
	}
	for i := 0; i < n; i++ {
		samples[i] = [2]float64{}
	}
	s.remaining -= n
	return n, true
}

func (s *silentStreamer) Err() error { return nil }

func TestWASAPISinkLifecycleAndHotSwitch(t *testing.T) {
	sink, err := newWASAPISink("default", false)
	if err != nil {
		// On headless machines without an active audio render endpoint, verify fallback works.
		fb, fbErr := newAudioSink("default", false)
		if fbErr != nil {
			t.Skipf("no audio endpoint and fallback speaker unavailable: wasapi=%v fallback=%v", err, fbErr)
		}
		_ = fb.Close()
		t.Skipf("no WASAPI render endpoint on host (%v); verified fallback speakerSink", err)
	}
	defer sink.Close()

	ctrl := &beep.Ctrl{Streamer: &silentStreamer{remaining: 44100}, Paused: false}
	sink.Play(ctrl)
	time.Sleep(80 * time.Millisecond)

	// Hot-switch enhancements flag mid-stream without losing ctrl.
	if err := sink.SetOutputConfig("default", true); err != nil {
		t.Fatalf("SetOutputConfig(default, true) failed: %v", err)
	}
	time.Sleep(60 * time.Millisecond)
	if err := sink.SetOutputConfig("default", false); err != nil {
		t.Fatalf("SetOutputConfig(default, false) failed: %v", err)
	}

	if sink.ActiveDeviceID() == "" {
		t.Fatalf("expected non-empty ActiveDeviceID")
	}

	sink.Lock()
	ctrl.Paused = true
	sink.Unlock()
	sink.Clear()
}

type silentSeekCloser struct {
	pos int
	len int
}

func (s *silentSeekCloser) Stream(samples [][2]float64) (int, bool) {
	if s.pos >= s.len {
		return 0, false
	}
	n := len(samples)
	if s.pos+n > s.len {
		n = s.len - s.pos
	}
	for i := 0; i < n; i++ {
		samples[i] = [2]float64{}
	}
	s.pos += n
	return n, true
}

func (s *silentSeekCloser) Err() error    { return nil }
func (s *silentSeekCloser) Len() int      { return s.len }
func (s *silentSeekCloser) Position() int { return s.pos }
func (s *silentSeekCloser) Close() error  { return nil }
func (s *silentSeekCloser) Seek(p int) error {
	if p < 0 || p > s.len {
		p = 0
	}
	s.pos = p
	return nil
}

func TestEngineSetOutputConfigPreservesPosition(t *testing.T) {
	eng := NewEngine(0.0, nil)
	defer eng.Close()

	if err := eng.SetOutputConfig("default", false); err != nil {
		t.Fatalf("SetOutputConfig before sink init failed: %v", err)
	}
	if err := eng.ensureSpeaker(); err != nil {
		t.Skipf("audio init unavailable on host: %v", err)
	}

	st := &silentSeekCloser{len: 44100 * 10}
	fmtInfo := beep.Format{SampleRate: 44100, NumChannels: 2, Precision: 2}
	gen := eng.gen.Add(1)
	if err := eng.startDecoded(nil, gen, nil, "", st, fmtInfo, 0.0); err != nil {
		t.Fatalf("startDecoded failed: %v", err)
	}
	if err := eng.SeekMs(2500); err != nil {
		t.Fatalf("SeekMs failed: %v", err)
	}
	posBefore, durBefore, playingBefore := eng.PositionMs()
	if !playingBefore || durBefore < 9000 || posBefore < 2400 {
		t.Fatalf("unexpected position before SetOutputConfig: pos=%d dur=%d playing=%v", posBefore, durBefore, playingBefore)
	}

	if err := eng.SetOutputConfig("default", true); err != nil {
		t.Fatalf("SetOutputConfig after sink init failed: %v", err)
	}
	time.Sleep(60 * time.Millisecond)

	posAfter, durAfter, playingAfter := eng.PositionMs()
	if !playingAfter || durAfter != durBefore || posAfter < posBefore {
		t.Fatalf("position/state lost across SetOutputConfig: before=(%d,%d,%v) after=(%d,%d,%v)",
			posBefore, durBefore, playingBefore, posAfter, durAfter, playingAfter)
	}
}

func TestWASAPIInvalidatedErrorsAndTimeoutTracker(t *testing.T) {
	for _, code := range []uint32{
		audclntEDeviceInvalidated,
		audclntEResourcesInvalidated,
		audclntEServiceNotRunning,
		audclntEDeviceInUse,
	} {
		if !isInvalidatedErr(hresultError{op: "test", code: code}) {
			t.Fatalf("expected HRESULT 0x%08x to be treated as invalidated/recoverable", code)
		}
	}
	if isInvalidatedErr(hresultError{op: "test", code: 0x80070057}) || isInvalidatedErr(errors.New("plain err")) {
		t.Fatal("unexpected true from isInvalidatedErr for non-WASAPI-invalidated error")
	}

	var tr wasapiTimeoutTracker

	// Inactive/paused timeouts must never trigger stream reopen/release.
	for i := 0; i < 5; i++ {
		reopen, release := tr.onTimeout(false, nil, 0)
		if reopen || release {
			t.Fatalf("inactive timeout iteration %d unexpectedly triggered (%v, %v)", i, reopen, release)
		}
	}

	// Active timeouts with stalled writes (0 frames written) reopen at threshold 2.
	if reopen, release := tr.onTimeout(true, nil, 0); reopen || release {
		t.Fatalf("1st stalled timeout should only probe, got (%v, %v)", reopen, release)
	}
	if reopen, release := tr.onTimeout(true, nil, 0); !reopen || release {
		t.Fatalf("2nd stalled timeout must trigger reopen, got (%v, %v)", reopen, release)
	}

	// Active timeouts with advancing frames (event stalled) reopen at threshold 3.
	if reopen, _ := tr.onTimeout(true, nil, 128); reopen {
		t.Fatal("1st advancing timeout should not reopen yet")
	}
	if reopen, _ := tr.onTimeout(true, nil, 128); reopen {
		t.Fatal("2nd advancing timeout should not reopen yet")
	}
	if reopen, release := tr.onTimeout(true, nil, 128); !reopen || release {
		t.Fatalf("3rd advancing timeout must trigger reopen, got (%v, %v)", reopen, release)
	}

	// WAIT_OBJECT_0 reset clears accumulated timeouts.
	_, _ = tr.onTimeout(true, nil, 0)
	tr.reset()
	if reopen, _ := tr.onTimeout(true, nil, 0); reopen {
		t.Fatal("expected reset() to clear stalled timeout count")
	}

	// Error during timeout probe triggers immediate reopen (invalidated) or release (other error).
	if reopen, release := tr.onTimeout(true, hresultError{op: "GetCurrentPadding", code: audclntEServiceNotRunning}, 0); !reopen || release {
		t.Fatalf("AUDCLNT_E_SERVICE_NOT_RUNNING must reopen immediately, got (%v, %v)", reopen, release)
	}
	if reopen, release := tr.onTimeout(true, hresultError{op: "GetCurrentPadding", code: audclntEDeviceInUse}, 0); !reopen || release {
		t.Fatalf("AUDCLNT_E_DEVICE_IN_USE must reopen immediately, got (%v, %v)", reopen, release)
	}
	if reopen, release := tr.onTimeout(true, errors.New("unexpected com error"), 0); reopen || !release {
		t.Fatalf("non-invalidated error must release stream, got (%v, %v)", reopen, release)
	}
}

type mockWaitStep struct {
	ev       uint32
	waitErr  error
	wrote    int
	writeErr error
}

type mockWASAPILoopDriver struct {
	sink      *wasapiSink
	stepCh    chan mockWaitStep
	openCh    chan struct{}
	openCount atomic.Int32
	mu        sync.Mutex
	opened    bool
	curStep   mockWaitStep
}

func (d *mockWASAPILoopDriver) initThread() error { return nil }
func (d *mockWASAPILoopDriver) uninitThread()     {}
func (d *mockWASAPILoopDriver) closeAll()         { d.releaseStream() }

func (d *mockWASAPILoopDriver) openStream(wantDev string, wantEnh bool) error {
	d.mu.Lock()
	d.opened = true
	d.mu.Unlock()
	d.openCount.Add(1)
	select {
	case d.openCh <- struct{}{}:
	default:
	}
	return nil
}

func (d *mockWASAPILoopDriver) releaseStream() {
	d.mu.Lock()
	d.opened = false
	d.mu.Unlock()
}

func (d *mockWASAPILoopDriver) hasStream() bool {
	d.mu.Lock()
	ok := d.opened
	d.mu.Unlock()
	return ok
}

func (d *mockWASAPILoopDriver) writeFrames() (int, error) {
	d.mu.Lock()
	step := d.curStep
	d.mu.Unlock()
	return step.wrote, step.writeErr
}

func (d *mockWASAPILoopDriver) waitActive(_ uint32) (uint32, error) {
	step, ok := <-d.stepCh
	if !ok {
		return windows.WAIT_OBJECT_0 + 1, nil
	}
	d.mu.Lock()
	d.curStep = step
	d.mu.Unlock()
	return step.ev, step.waitErr
}

func (d *mockWASAPILoopDriver) waitIdle(_ uint32) (uint32, error) {
	return windows.WAIT_OBJECT_0, nil
}

func TestWASAPISinkRunLoopTimeoutRecovery(t *testing.T) {
	s := &wasapiSink{
		wantDeviceID: "default",
		doneCh:       make(chan struct{}),
	}
	s.activeDeviceID.Store("default")
	drv := &mockWASAPILoopDriver{
		sink:   s,
		stepCh: make(chan mockWaitStep, 32),
		openCh: make(chan struct{}, 16),
	}

	readyCh := make(chan error, 1)
	go s.runLoopWithDriver(readyCh, drv)
	if err := <-readyCh; err != nil {
		t.Fatalf("runLoopWithDriver init failed: %v", err)
	}
	<-drv.openCh // drain initial openStream (openCount == 1)

	drainOpen := func(expect bool, label string) {
		t.Helper()
		if expect {
			select {
			case <-drv.openCh:
			case <-time.After(time.Second):
				t.Fatalf("%s: expected openStream recovery call", label)
			}
			return
		}
		// Ensure all queued steps are processed via a control barrier step.
		drv.stepCh <- mockWaitStep{ev: windows.WAIT_OBJECT_0 + 1}
		time.Sleep(20 * time.Millisecond)
		select {
		case <-drv.openCh:
			t.Fatalf("%s: unexpected openStream call", label)
		default:
		}
	}

	// 1. Idle (mixer empty): 3 timeouts must NOT rebuild stream.
	for i := 0; i < 3; i++ {
		drv.stepCh <- mockWaitStep{ev: uint32(windows.WAIT_TIMEOUT)}
	}
	drainOpen(false, "idle mixer empty")

	// 2. Paused (mixer non-empty, SetPlaybackActive(false)): 3 timeouts must NOT rebuild stream.
	ctrl := &beep.Ctrl{Streamer: &silentStreamer{remaining: 44100 * 10}, Paused: true}
	s.Play(ctrl)
	s.SetPlaybackActive(false)
	for i := 0; i < 3; i++ {
		drv.stepCh <- mockWaitStep{ev: uint32(windows.WAIT_TIMEOUT)}
	}
	drainOpen(false, "paused active stream")

	// 3. Active playback: 1st timeout + WAIT_OBJECT_0 resets counter (no rebuild).
	s.SetPlaybackActive(true)
	drv.stepCh <- mockWaitStep{ev: uint32(windows.WAIT_TIMEOUT), wrote: 0}
	drv.stepCh <- mockWaitStep{ev: windows.WAIT_OBJECT_0, wrote: 256}
	drv.stepCh <- mockWaitStep{ev: uint32(windows.WAIT_TIMEOUT), wrote: 0}
	drainOpen(false, "timeout reset by WAIT_OBJECT_0")

	// 4. Active playback: 2nd consecutive stalled timeout (wrote=0) triggers openStream rebuild.
	drv.stepCh <- mockWaitStep{ev: uint32(windows.WAIT_TIMEOUT), wrote: 0}
	drainOpen(true, "2 consecutive stalled timeouts")

	// 5. Active playback: 3 consecutive advancing timeouts (wrote>0, event stalled) trigger openStream rebuild.
	for i := 0; i < 3; i++ {
		drv.stepCh <- mockWaitStep{ev: uint32(windows.WAIT_TIMEOUT), wrote: 64}
	}
	drainOpen(true, "3 consecutive event-dead timeouts")

	// 6. Active playback: timeout probe returning AUDCLNT_E_DEVICE_IN_USE triggers immediate reopen.
	drv.stepCh <- mockWaitStep{
		ev:       uint32(windows.WAIT_TIMEOUT),
		writeErr: hresultError{op: "GetCurrentPadding", code: audclntEDeviceInUse},
	}
	drainOpen(true, "AUDCLNT_E_DEVICE_IN_USE on timeout probe")

	// Clean shutdown of runLoopWithDriver.
	s.cfgMu.Lock()
	s.closing = true
	s.cfgMu.Unlock()
	close(drv.stepCh)
	select {
	case <-s.doneCh:
	case <-time.After(time.Second):
		t.Fatal("runLoopWithDriver did not exit on closing")
	}
	if got := drv.openCount.Load(); got != 4 {
		t.Fatalf("total openCount = %d, want 4 (1 initial + 3 recoveries)", got)
	}
}

func TestWASAPISinkAsyncDefaultDeviceSwitchAndMMCSS(t *testing.T) {
	// Best-effort MMCSS smoke check (may return 0 in restricted sandboxes).
	h := enterMMCSSProAudio()
	leaveMMCSS(h)

	s := &wasapiSink{
		wantDeviceID: "default",
		doneCh:       make(chan struct{}),
	}
	s.activeDeviceID.Store("dev-old")
	drv := &mockWASAPILoopDriver{
		sink:   s,
		stepCh: make(chan mockWaitStep, 8),
		openCh: make(chan struct{}, 8),
	}

	readyCh := make(chan error, 1)
	go s.runLoopWithDriver(readyCh, drv)
	if err := <-readyCh; err != nil {
		t.Fatalf("runLoopWithDriver init failed: %v", err)
	}
	<-drv.openCh // drain initial openStream

	// Async watcher notification wakes the loop and triggers stream reopen.
	s.notifyDefaultRouteChanged()
	drv.stepCh <- mockWaitStep{ev: windows.WAIT_OBJECT_0 + 1}
	select {
	case <-drv.openCh:
	case <-time.After(time.Second):
		t.Fatal("expected notifyDefaultRouteChanged to trigger openStream")
	}

	s.cfgMu.Lock()
	s.closing = true
	s.cfgMu.Unlock()
	close(drv.stepCh)
	select {
	case <-s.doneCh:
	case <-time.After(time.Second):
		t.Fatal("runLoopWithDriver did not exit on closing")
	}
	if got := drv.openCount.Load(); got != 2 {
		t.Fatalf("total openCount = %d, want 2 (1 initial + 1 route switch)", got)
	}
}
