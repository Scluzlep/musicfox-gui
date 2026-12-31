//go:build windows

package player

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/gopxl/beep/v2"
	"golang.org/x/sys/windows"
)

var (
	modOle32             = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")

	modAvrt                           = windows.NewLazySystemDLL("avrt.dll")
	procAvSetMmThreadCharacteristicsW = modAvrt.NewProc("AvSetMmThreadCharacteristicsW")
	procAvRevertMmThreadCharacteristics = modAvrt.NewProc("AvRevertMmThreadCharacteristics")
	procAvSetMmThreadPriority         = modAvrt.NewProc("AvSetMmThreadPriority")

	uuidIAudioClient2       = windows.GUID{Data1: 0x726778cd, Data2: 0xf60a, Data3: 0x4eda, Data4: [8]byte{0x82, 0xde, 0xe4, 0x76, 0x10, 0xcd, 0x78, 0xaa}}
	uuidIAudioRenderClient  = windows.GUID{Data1: 0xf294acfc, Data2: 0x3146, Data3: 0x4483, Data4: [8]byte{0xa7, 0xbf, 0xad, 0xdc, 0xa7, 0xc2, 0x60, 0xe2}}
	uuidIMMDeviceEnumerator = windows.GUID{Data1: 0xa95664d2, Data2: 0x9614, Data3: 0x4f35, Data4: [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	uuidMMDeviceEnumerator  = windows.GUID{Data1: 0xbcde0395, Data2: 0xe52f, Data3: 0x467c, Data4: [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	ksSubtypeIEEEFloat      = windows.GUID{Data1: 0x00000003, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
)

const (
	clsctxAll = 0x17

	eRender  = 0
	eConsole = 0

	audclntShareModeShared              = 0
	audclntStreamFlagsEventCallback     = 0x00040000
	audclntStreamFlagsNoPersist         = 0x00080000
	audclntStreamFlagsSrcDefaultQuality = 0x08000000
	audclntStreamFlagsAutoconvertPCM    = 0x80000000

	audclntStreamOptionsNone = 0x0
	audclntStreamOptionsRaw  = 0x1
	audioCategoryMedia       = 11

	audclntEDeviceInvalidated    = 0x88890004
	audclntEDeviceInUse          = 0x8889000a
	audclntEServiceNotRunning    = 0x88890010
	audclntEResourcesInvalidated = 0x88890026

	wasapiStalledTimeoutThreshold = 2
	wasapiEventTimeoutThreshold   = 3

	speakerFrontLeft  = 0x1
	speakerFrontRight = 0x2
	waveFormatExt     = 0xFFFE
)

type audioClientProperties struct {
	cbSize     uint32
	bIsOffload int32
	eCategory  int32
	options    uint32
}

type waveFormatExtensible struct {
	wFormatTag      uint16
	nChannels       uint16
	nSamplesPerSec  uint32
	nAvgBytesPerSec uint32
	nBlockAlign     uint16
	wBitsPerSample  uint16
	cbSize          uint16
	samples         uint16
	dwChannelMask   uint32
	subFormat       windows.GUID
}

type wasapiIUnknownVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
}

type wasapiIMMDeviceEnumerator struct {
	vtbl *struct {
		wasapiIUnknownVtbl
		EnumAudioEndpoints                     uintptr
		GetDefaultAudioEndpoint                uintptr
		GetDevice                              uintptr
		RegisterEndpointNotificationCallback   uintptr
		UnregisterEndpointNotificationCallback uintptr
	}
}

type wasapiIMMDevice struct {
	vtbl *struct {
		wasapiIUnknownVtbl
		Activate          uintptr
		OpenPropertyStore uintptr
		GetId             uintptr
		GetState          uintptr
	}
}

type wasapiIAudioClient2 struct {
	vtbl *struct {
		wasapiIUnknownVtbl
		Initialize          uintptr
		GetBufferSize       uintptr
		GetStreamLatency    uintptr
		GetCurrentPadding   uintptr
		IsFormatSupported   uintptr
		GetMixFormat        uintptr
		GetDevicePeriod     uintptr
		Start               uintptr
		Stop                uintptr
		Reset               uintptr
		SetEventHandle      uintptr
		GetService          uintptr
		IsOffloadCapable    uintptr
		SetClientProperties uintptr
		GetBufferSizeLimits uintptr
	}
}

type wasapiIAudioRenderClient struct {
	vtbl *struct {
		wasapiIUnknownVtbl
		GetBuffer     uintptr
		ReleaseBuffer uintptr
	}
}

type wasapiSink struct {
	mu    sync.Mutex
	mixer beep.Mixer

	cfgMu            sync.Mutex
	wantDeviceID     string
	wantEnhancements bool
	configDirty      bool
	switchWaiters    []chan error
	closing          bool
	activeDeviceID      atomic.Value
	pausedHint          atomic.Bool
	defaultRouteChanged atomic.Bool

	sampleReadyEvent windows.Handle
	controlEvent     windows.Handle
	doneCh           chan struct{}
	closeOnce        sync.Once

	sampleBuf [][2]float64
	pcmBuf    []float32

	// Diagnostics updated only from the render thread.
	lastWriteAt time.Time
	lastDiagAt  time.Time
	maxLockWait time.Duration
	maxWriteDur time.Duration
	maxWriteGap time.Duration
}

func newAudioSink(deviceID string, enhancements bool) (audioSink, error) {
	ws, err := newWASAPISink(deviceID, enhancements)
	if err == nil {
		return ws, nil
	}
	return newSpeakerSink(deviceID, enhancements)
}

func newWASAPISink(deviceID string, enhancements bool) (*wasapiSink, error) {
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = "default"
	}

	sampleEv, err := windows.CreateEventEx(nil, nil, 0, windows.EVENT_ALL_ACCESS)
	if err != nil {
		return nil, err
	}
	ctrlEv, err := windows.CreateEventEx(nil, nil, 0, windows.EVENT_ALL_ACCESS)
	if err != nil {
		_ = windows.CloseHandle(sampleEv)
		return nil, err
	}

	s := &wasapiSink{
		wantDeviceID:     dev,
		wantEnhancements: enhancements,
		sampleReadyEvent: sampleEv,
		controlEvent:     ctrlEv,
		doneCh:           make(chan struct{}),
	}
	s.activeDeviceID.Store("default")

	readyCh := make(chan error, 1)
	go s.runLoop(readyCh)
	if err := <-readyCh; err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func (s *wasapiSink) Lock() {
	s.mu.Lock()
}

func (s *wasapiSink) Unlock() {
	s.mu.Unlock()
}

func (s *wasapiSink) Play(st beep.Streamer) {
	s.mu.Lock()
	s.mixer.Add(st)
	s.mu.Unlock()
}

func (s *wasapiSink) Clear() {
	s.mu.Lock()
	s.mixer.Clear()
	s.mu.Unlock()
	s.pausedHint.Store(false)
}

func (s *wasapiSink) SetPlaybackActive(active bool) {
	s.pausedHint.Store(!active)
}

func (s *wasapiSink) hasActivePlayback() bool {
	s.mu.Lock()
	hasStreams := s.mixer.Len() > 0
	s.mu.Unlock()
	return hasStreams && !s.pausedHint.Load()
}

func (s *wasapiSink) ActiveDeviceID() string {
	if v, ok := s.activeDeviceID.Load().(string); ok && v != "" {
		return v
	}
	return "default"
}

func (s *wasapiSink) isWantDefault() bool {
	s.cfgMu.Lock()
	want := s.wantDeviceID == "default"
	s.cfgMu.Unlock()
	return want
}

func (s *wasapiSink) notifyDefaultRouteChanged() {
	s.defaultRouteChanged.Store(true)
	if s.controlEvent != 0 {
		_ = windows.SetEvent(s.controlEvent)
	}
}

func (s *wasapiSink) SetOutputConfig(deviceID string, enhancements bool) error {
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = "default"
	}

	ack := make(chan error, 1)
	s.cfgMu.Lock()
	if s.closing {
		s.cfgMu.Unlock()
		return nil
	}
	if !s.configDirty && s.wantDeviceID == dev && s.wantEnhancements == enhancements {
		s.cfgMu.Unlock()
		return nil
	}
	s.wantDeviceID = dev
	s.wantEnhancements = enhancements
	s.configDirty = true
	s.switchWaiters = append(s.switchWaiters, ack)
	s.cfgMu.Unlock()

	if s.controlEvent != 0 {
		_ = windows.SetEvent(s.controlEvent)
	}

	select {
	case err := <-ack:
		return err
	case <-s.doneCh:
		return nil
	case <-time.After(3 * time.Second):
		return fmt.Errorf("wasapi output switch timeout")
	}
}

func (s *wasapiSink) Close() error {
	if s == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		s.cfgMu.Lock()
		s.closing = true
		waiters := s.switchWaiters
		s.switchWaiters = nil
		s.cfgMu.Unlock()
		for _, ch := range waiters {
			ch <- nil
		}
		if s.controlEvent != 0 {
			_ = windows.SetEvent(s.controlEvent)
		}
		<-s.doneCh
		if s.sampleReadyEvent != 0 {
			_ = windows.CloseHandle(s.sampleReadyEvent)
			s.sampleReadyEvent = 0
		}
		if s.controlEvent != 0 {
			_ = windows.CloseHandle(s.controlEvent)
			s.controlEvent = 0
		}
	})
	return nil
}

type wasapiTimeoutTracker struct {
	consecutiveTimeouts  int
	stalledWriteTimeouts int
}

func (t *wasapiTimeoutTracker) reset() {
	t.consecutiveTimeouts = 0
	t.stalledWriteTimeouts = 0
}

func (t *wasapiTimeoutTracker) onTimeout(active bool, writeErr error, wroteFrames int) (reopen, release bool) {
	if !active {
		t.reset()
		return false, false
	}
	if writeErr != nil {
		t.reset()
		if isInvalidatedErr(writeErr) {
			return true, false
		}
		return false, true
	}
	t.consecutiveTimeouts++
	if wroteFrames <= 0 {
		t.stalledWriteTimeouts++
	} else {
		t.stalledWriteTimeouts = 0
	}
	if t.stalledWriteTimeouts >= wasapiStalledTimeoutThreshold || t.consecutiveTimeouts >= wasapiEventTimeoutThreshold {
		t.reset()
		return true, false
	}
	return false, false
}

type wasapiLoopDriver interface {
	initThread() error
	uninitThread()
	openStream(wantDev string, wantEnh bool) error
	releaseStream()
	closeAll()
	hasStream() bool
	writeFrames() (int, error)
	waitActive(timeoutMs uint32) (uint32, error)
	waitIdle(timeoutMs uint32) (uint32, error)
}

func enterMMCSSProAudio() uintptr {
	if err := procAvSetMmThreadCharacteristicsW.Find(); err != nil {
		return 0
	}
	for _, taskName := range []string{"Pro Audio", "Audio"} {
		namePtr, err := windows.UTF16PtrFromString(taskName)
		if err != nil {
			continue
		}
		var taskIndex uint32
		h, _, _ := procAvSetMmThreadCharacteristicsW.Call(
			uintptr(unsafe.Pointer(namePtr)),
			uintptr(unsafe.Pointer(&taskIndex)),
		)
		runtime.KeepAlive(namePtr)
		if h != 0 {
			if procAvSetMmThreadPriority.Find() == nil {
				const avrtPriorityHigh = 1
				_, _, _ = procAvSetMmThreadPriority.Call(h, uintptr(avrtPriorityHigh))
			}
			return h
		}
	}
	return 0
}

func leaveMMCSS(handle uintptr) {
	if handle == 0 {
		return
	}
	if procAvRevertMmThreadCharacteristics.Find() == nil {
		_, _, _ = procAvRevertMmThreadCharacteristics.Call(handle)
	}
}

type realWASAPILoopDriver struct {
	sink           *wasapiSink
	enum           *wasapiIMMDeviceEnumerator
	client         *wasapiIAudioClient2
	renderClient   *wasapiIAudioRenderClient
	bufferFrames   uint32
	openedDeviceID string
	handles        []windows.Handle
	mmcssHandle    uintptr
	watchStop      chan struct{}
	watchOnce      sync.Once
}

func (d *realWASAPILoopDriver) initThread() error {
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && !errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		return err
	}
	d.mmcssHandle = enterMMCSSProAudio()
	d.handles = []windows.Handle{d.sink.sampleReadyEvent, d.sink.controlEvent}
	d.watchStop = make(chan struct{})
	go d.watchDefaultDevice(d.watchStop)
	return nil
}

func (d *realWASAPILoopDriver) uninitThread() {
	d.watchOnce.Do(func() {
		if d.watchStop != nil {
			close(d.watchStop)
		}
	})
	leaveMMCSS(d.mmcssHandle)
	d.mmcssHandle = 0
	windows.CoUninitialize()
}

func (d *realWASAPILoopDriver) watchDefaultDevice(stop <-chan struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && !errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		return
	}
	defer windows.CoUninitialize()
	enum, err := createDeviceEnumerator()
	if err != nil {
		return
	}
	defer enum.Release()

	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			if !d.sink.isWantDefault() {
				continue
			}
			defDev, err := enum.GetDefaultAudioEndpoint(eRender, eConsole)
			if err != nil || defDev == nil {
				continue
			}
			defID, idErr := defDev.GetId()
			defDev.Release()
			cur := d.sink.ActiveDeviceID()
			if idErr == nil && defID != "" && cur != "" && cur != "default" && !strings.EqualFold(defID, cur) {
				d.sink.notifyDefaultRouteChanged()
			}
		}
	}
}

func (d *realWASAPILoopDriver) hasStream() bool {
	return d.client != nil && d.renderClient != nil
}

func (d *realWASAPILoopDriver) releaseStream() {
	if d.client != nil {
		_ = d.client.Stop()
	}
	if d.renderClient != nil {
		d.renderClient.Release()
		d.renderClient = nil
	}
	if d.client != nil {
		d.client.Release()
		d.client = nil
	}
	d.bufferFrames = 0
	d.openedDeviceID = ""
}

func (d *realWASAPILoopDriver) closeAll() {
	d.releaseStream()
	if d.enum != nil {
		d.enum.Release()
		d.enum = nil
	}
}

func (d *realWASAPILoopDriver) openStream(wantDev string, wantEnh bool) error {
	d.releaseStream()
	if d.enum == nil {
		var err error
		d.enum, err = createDeviceEnumerator()
		if err != nil {
			return err
		}
	}

	var dev *wasapiIMMDevice
	var err error
	usedExplicit := false
	if wantDev != "" && wantDev != "default" {
		dev, err = d.enum.GetDevice(wantDev)
		if err != nil {
			dev = nil
		} else {
			usedExplicit = true
		}
	}
	if dev == nil {
		dev, err = d.enum.GetDefaultAudioEndpoint(eRender, eConsole)
		if err != nil {
			return err
		}
	}

	actualID, _ := dev.GetId()

	cl, frames, rc, err := activateAndInitClient(dev, wantEnh, d.sink.sampleReadyEvent)
	if err != nil && usedExplicit {
		dev.Release()
		dev, err = d.enum.GetDefaultAudioEndpoint(eRender, eConsole)
		if err != nil {
			return err
		}
		actualID, _ = dev.GetId()
		cl, frames, rc, err = activateAndInitClient(dev, wantEnh, d.sink.sampleReadyEvent)
	}
	dev.Release()
	if err != nil {
		return err
	}
	d.client = cl
	d.renderClient = rc
	d.bufferFrames = frames
	d.openedDeviceID = actualID
	if actualID != "" {
		d.sink.activeDeviceID.Store(actualID)
	} else {
		d.sink.activeDeviceID.Store("default")
	}
	return nil
}

func (d *realWASAPILoopDriver) writeFrames() (int, error) {
	return d.sink.writeAvailableFrames(d.client, d.renderClient, d.bufferFrames)
}

func (d *realWASAPILoopDriver) waitActive(timeoutMs uint32) (uint32, error) {
	return windows.WaitForMultipleObjects(d.handles, false, timeoutMs)
}

func (d *realWASAPILoopDriver) waitIdle(timeoutMs uint32) (uint32, error) {
	return windows.WaitForMultipleObjects([]windows.Handle{d.sink.controlEvent}, false, timeoutMs)
}

func (s *wasapiSink) runLoop(readyCh chan<- error) {
	s.runLoopWithDriver(readyCh, &realWASAPILoopDriver{sink: s})
}

func (s *wasapiSink) runLoopWithDriver(readyCh chan<- error, drv wasapiLoopDriver) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(s.doneCh)

	if err := drv.initThread(); err != nil {
		readyCh <- err
		return
	}
	defer drv.uninitThread()
	defer drv.closeAll()

	s.cfgMu.Lock()
	initDev := s.wantDeviceID
	initEnh := s.wantEnhancements
	s.cfgMu.Unlock()

	if err := drv.openStream(initDev, initEnh); err != nil {
		readyCh <- err
		return
	}
	readyCh <- nil

	var tracker wasapiTimeoutTracker
	s.lastDiagAt = time.Now()

	for {
		s.cfgMu.Lock()
		closing := s.closing
		dirty := s.configDirty
		wantDev := s.wantDeviceID
		wantEnh := s.wantEnhancements
		var waiters []chan error
		if dirty {
			s.configDirty = false
			waiters = s.switchWaiters
			s.switchWaiters = nil
		}
		s.cfgMu.Unlock()

		if closing {
			for _, w := range waiters {
				w <- nil
			}
			return
		}

		routeChanged := wantDev == "default" && s.defaultRouteChanged.Swap(false)
		if dirty || routeChanged {
			err := drv.openStream(wantDev, wantEnh)
			if err == nil {
				tracker.reset()
				s.lastWriteAt = time.Time{}
			}
			for _, w := range waiters {
				w <- err
			}
		}

		if !drv.hasStream() {
			ev, _ := drv.waitIdle(500)
			if ev == windows.WAIT_OBJECT_0 {
				continue
			}
			if err := drv.openStream(wantDev, wantEnh); err == nil {
				tracker.reset()
				s.lastWriteAt = time.Time{}
			}
			continue
		}

		ev, waitErr := drv.waitActive(1000)
		isTimeout := errors.Is(waitErr, windows.WAIT_TIMEOUT) || (waitErr == nil && ev == uint32(windows.WAIT_TIMEOUT))
		if waitErr != nil && !isTimeout {
			drv.releaseStream()
			tracker.reset()
			continue
		}

		if ev == windows.WAIT_OBJECT_0+1 {
			continue
		}

		if ev == windows.WAIT_OBJECT_0 {
			now := time.Now()
			active := s.hasActivePlayback()
			if active && !s.lastWriteAt.IsZero() {
				if gap := now.Sub(s.lastWriteAt); gap < 2*time.Second && gap > s.maxWriteGap {
					s.maxWriteGap = gap
				}
			}
			s.lastWriteAt = now
			_, err := drv.writeFrames()
			if active {
				if wdur := time.Since(now); wdur > s.maxWriteDur {
					s.maxWriteDur = wdur
				}
				if now.Sub(s.lastDiagAt) >= 2*time.Second {
					if s.maxLockWait >= 10*time.Millisecond || s.maxWriteDur >= 40*time.Millisecond || s.maxWriteGap >= 100*time.Millisecond {
						audioDiagnostic("WASAPI stats maxWriteGap=%dms maxLockWait=%dms maxWrite=%dms",
							s.maxWriteGap.Milliseconds(), s.maxLockWait.Milliseconds(), s.maxWriteDur.Milliseconds())
					}
					s.maxLockWait, s.maxWriteDur, s.maxWriteGap = 0, 0, 0
					s.lastDiagAt = now
				}
			}
			if err != nil {
				tracker.reset()
				if isInvalidatedErr(err) {
					_ = drv.openStream(wantDev, wantEnh)
					s.lastWriteAt = time.Time{}
					continue
				}
				drv.releaseStream()
				continue
			}
			tracker.reset()
		} else if isTimeout {
			if s.hasActivePlayback() {
				wrote, err := drv.writeFrames()
				reopen, release := tracker.onTimeout(true, err, wrote)
				if reopen {
					_ = drv.openStream(wantDev, wantEnh)
					s.lastWriteAt = time.Time{}
					continue
				}
				if release {
					drv.releaseStream()
					continue
				}
			} else {
				tracker.reset()
			}
		}
	}
}

func (s *wasapiSink) writeAvailableFrames(client *wasapiIAudioClient2, renderClient *wasapiIAudioRenderClient, bufferFrames uint32) (int, error) {
	padding, err := client.GetCurrentPadding()
	if err != nil {
		return 0, err
	}
	if padding >= bufferFrames {
		return 0, nil
	}
	frames := int(bufferFrames - padding)
	if frames <= 0 {
		return 0, nil
	}

	dstPtr, err := renderClient.GetBuffer(uint32(frames))
	if err != nil {
		return 0, err
	}

	if cap(s.sampleBuf) < frames {
		s.sampleBuf = make([][2]float64, frames)
	}
	samples := s.sampleBuf[:frames]

	lockStart := time.Now()
	s.mu.Lock()
	if lwait := time.Since(lockStart); lwait > s.maxLockWait {
		s.maxLockWait = lwait
	}
	n, ok := s.mixer.Stream(samples)
	s.mu.Unlock()
	if !ok || n < frames {
		clear(samples[n:])
	}

	neededFloats := frames * 2
	if cap(s.pcmBuf) < neededFloats {
		s.pcmBuf = make([]float32, neededFloats)
	}
	pcm := s.pcmBuf[:neededFloats]
	for i := 0; i < frames; i++ {
		l := samples[i][0]
		if l > 1 {
			l = 1
		} else if l < -1 {
			l = -1
		}
		r := samples[i][1]
		if r > 1 {
			r = 1
		} else if r < -1 {
			r = -1
		}
		pcm[i*2] = float32(l)
		pcm[i*2+1] = float32(r)
	}

	copy(unsafe.Slice((*float32)(unsafe.Pointer(dstPtr)), neededFloats), pcm)
	if err := renderClient.ReleaseBuffer(uint32(frames), 0); err != nil {
		return 0, err
	}
	return frames, nil
}

func activateAndInitClient(dev *wasapiIMMDevice, enhancements bool, eventHandle windows.Handle) (*wasapiIAudioClient2, uint32, *wasapiIAudioRenderClient, error) {
	const channels = 2
	const bitsPerSample = 32
	const sampleRate = uint32(outputSampleRate)
	blockAlign := uint16(channels * bitsPerSample / 8)
	wf := waveFormatExtensible{
		wFormatTag:      waveFormatExt,
		nChannels:       channels,
		nSamplesPerSec:  sampleRate,
		nAvgBytesPerSec: sampleRate * uint32(blockAlign),
		nBlockAlign:     blockAlign,
		wBitsPerSample:  bitsPerSample,
		cbSize:          0x16,
		samples:         bitsPerSample,
		dwChannelMask:   speakerFrontLeft | speakerFrontRight,
		subFormat:       ksSubtypeIEEEFloat,
	}

	streamFlags := uint32(audclntStreamFlagsEventCallback | audclntStreamFlagsNoPersist | audclntStreamFlagsAutoconvertPCM | audclntStreamFlagsSrcDefaultQuality)
	defaultBufDur := int64(150 * time.Millisecond / 100)

	tryAttempt := func(options uint32, bufDur int64) (*wasapiIAudioClient2, error) {
		clPtr, err := dev.Activate(&uuidIAudioClient2, clsctxAll, nil)
		if err != nil {
			return nil, err
		}
		cl := (*wasapiIAudioClient2)(clPtr)

		props := audioClientProperties{
			cbSize:     uint32(unsafe.Sizeof(audioClientProperties{})),
			bIsOffload: 0,
			eCategory:  audioCategoryMedia,
			options:    options,
		}
		if err := cl.SetClientProperties(&props); err != nil && options != audclntStreamOptionsNone {
			cl.Release()
			return nil, err
		}
		if err := cl.Initialize(audclntShareModeShared, streamFlags, bufDur, 0, &wf, nil); err != nil {
			cl.Release()
			return nil, err
		}
		return cl, nil
	}

	var (
		cl  *wasapiIAudioClient2
		err error
	)
	if !enhancements {
		cl, err = tryAttempt(audclntStreamOptionsRaw, defaultBufDur)
	}
	if cl == nil {
		cl, err = tryAttempt(audclntStreamOptionsNone, defaultBufDur)
	}
	if cl == nil {
		cl, err = tryAttempt(audclntStreamOptionsNone, 0)
	}
	if cl == nil {
		return nil, 0, nil, err
	}

	frames, err := cl.GetBufferSize()
	if err != nil {
		cl.Release()
		return nil, 0, nil, err
	}
	rcPtr, err := cl.GetService(&uuidIAudioRenderClient)
	if err != nil {
		cl.Release()
		return nil, 0, nil, err
	}
	rc := (*wasapiIAudioRenderClient)(rcPtr)

	if err := cl.SetEventHandle(eventHandle); err != nil {
		rc.Release()
		cl.Release()
		return nil, 0, nil, err
	}
	if err := cl.Start(); err != nil {
		rc.Release()
		cl.Release()
		return nil, 0, nil, err
	}

	return cl, frames, rc, nil
}

func isInvalidatedErr(err error) bool {
	if err == nil {
		return false
	}
	var hr hresultError
	if errors.As(err, &hr) {
		switch hr.code {
		case audclntEDeviceInvalidated,
			audclntEResourcesInvalidated,
			audclntEServiceNotRunning,
			audclntEDeviceInUse:
			return true
		}
	}
	return false
}

type hresultError struct {
	op   string
	code uint32
}

func (e hresultError) Error() string {
	return fmt.Sprintf("wasapi %s failed: 0x%08x", e.op, e.code)
}

func createDeviceEnumerator() (*wasapiIMMDeviceEnumerator, error) {
	var ptr unsafe.Pointer
	r, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&uuidMMDeviceEnumerator)),
		0,
		clsctxAll,
		uintptr(unsafe.Pointer(&uuidIMMDeviceEnumerator)),
		uintptr(unsafe.Pointer(&ptr)),
	)
	if uint32(r) != uint32(windows.S_OK) || ptr == nil {
		return nil, hresultError{op: "CoCreateInstance(MMDeviceEnumerator)", code: uint32(r)}
	}
	return (*wasapiIMMDeviceEnumerator)(ptr), nil
}

func (e *wasapiIMMDeviceEnumerator) GetDefaultAudioEndpoint(dataFlow, role uint32) (*wasapiIMMDevice, error) {
	var dev *wasapiIMMDevice
	r, _, _ := syscall.SyscallN(
		e.vtbl.GetDefaultAudioEndpoint,
		uintptr(unsafe.Pointer(e)),
		uintptr(dataFlow),
		uintptr(role),
		uintptr(unsafe.Pointer(&dev)),
	)
	if uint32(r) != uint32(windows.S_OK) || dev == nil {
		return nil, hresultError{op: "IMMDeviceEnumerator::GetDefaultAudioEndpoint", code: uint32(r)}
	}
	return dev, nil
}

func (e *wasapiIMMDeviceEnumerator) GetDevice(id string) (*wasapiIMMDevice, error) {
	idPtr, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return nil, err
	}
	var dev *wasapiIMMDevice
	r, _, _ := syscall.SyscallN(
		e.vtbl.GetDevice,
		uintptr(unsafe.Pointer(e)),
		uintptr(unsafe.Pointer(idPtr)),
		uintptr(unsafe.Pointer(&dev)),
	)
	runtime.KeepAlive(idPtr)
	if uint32(r) != uint32(windows.S_OK) || dev == nil {
		return nil, hresultError{op: "IMMDeviceEnumerator::GetDevice", code: uint32(r)}
	}
	return dev, nil
}

func (e *wasapiIMMDeviceEnumerator) Release() {
	_, _, _ = syscall.SyscallN(e.vtbl.Release, uintptr(unsafe.Pointer(e)))
}

func (d *wasapiIMMDevice) Activate(iid *windows.GUID, dwClsCtx uint32, params unsafe.Pointer) (unsafe.Pointer, error) {
	var v unsafe.Pointer
	r, _, _ := syscall.SyscallN(
		d.vtbl.Activate,
		uintptr(unsafe.Pointer(d)),
		uintptr(unsafe.Pointer(iid)),
		uintptr(dwClsCtx),
		uintptr(params),
		uintptr(unsafe.Pointer(&v)),
	)
	runtime.KeepAlive(iid)
	if uint32(r) != uint32(windows.S_OK) || v == nil {
		return nil, hresultError{op: "IMMDevice::Activate", code: uint32(r)}
	}
	return v, nil
}

func (d *wasapiIMMDevice) GetId() (string, error) {
	var strPtr *uint16
	r, _, _ := syscall.SyscallN(d.vtbl.GetId, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(&strPtr)))
	if uint32(r) != uint32(windows.S_OK) || strPtr == nil {
		return "", hresultError{op: "IMMDevice::GetId", code: uint32(r)}
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(strPtr))
	return windows.UTF16PtrToString(strPtr), nil
}

func (d *wasapiIMMDevice) Release() {
	_, _, _ = syscall.SyscallN(d.vtbl.Release, uintptr(unsafe.Pointer(d)))
}

func (c *wasapiIAudioClient2) SetClientProperties(props *audioClientProperties) error {
	r, _, _ := syscall.SyscallN(
		c.vtbl.SetClientProperties,
		uintptr(unsafe.Pointer(c)),
		uintptr(unsafe.Pointer(props)),
	)
	runtime.KeepAlive(props)
	if uint32(r) != uint32(windows.S_OK) {
		return hresultError{op: "IAudioClient2::SetClientProperties", code: uint32(r)}
	}
	return nil
}

func (c *wasapiIAudioClient2) Initialize(shareMode, streamFlags uint32, hnsBufferDuration, hnsPeriodicity int64, format *waveFormatExtensible, sessionGUID *windows.GUID) error {
	var r uintptr
	if unsafe.Sizeof(uintptr(0)) == 8 {
		r, _, _ = syscall.SyscallN(
			c.vtbl.Initialize,
			uintptr(unsafe.Pointer(c)),
			uintptr(shareMode),
			uintptr(streamFlags),
			uintptr(hnsBufferDuration),
			uintptr(hnsPeriodicity),
			uintptr(unsafe.Pointer(format)),
			uintptr(unsafe.Pointer(sessionGUID)),
		)
	} else {
		r, _, _ = syscall.SyscallN(
			c.vtbl.Initialize,
			uintptr(unsafe.Pointer(c)),
			uintptr(shareMode),
			uintptr(streamFlags),
			uintptr(hnsBufferDuration),
			uintptr(hnsBufferDuration>>32),
			uintptr(hnsPeriodicity),
			uintptr(hnsPeriodicity>>32),
			uintptr(unsafe.Pointer(format)),
			uintptr(unsafe.Pointer(sessionGUID)),
		)
	}
	runtime.KeepAlive(format)
	runtime.KeepAlive(sessionGUID)
	if uint32(r) != uint32(windows.S_OK) {
		return hresultError{op: "IAudioClient2::Initialize", code: uint32(r)}
	}
	return nil
}

func (c *wasapiIAudioClient2) GetBufferSize() (uint32, error) {
	var frames uint32
	r, _, _ := syscall.SyscallN(c.vtbl.GetBufferSize, uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(&frames)))
	if uint32(r) != uint32(windows.S_OK) {
		return 0, hresultError{op: "IAudioClient2::GetBufferSize", code: uint32(r)}
	}
	return frames, nil
}

func (c *wasapiIAudioClient2) GetCurrentPadding() (uint32, error) {
	var padding uint32
	r, _, _ := syscall.SyscallN(c.vtbl.GetCurrentPadding, uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(&padding)))
	if uint32(r) != uint32(windows.S_OK) {
		return 0, hresultError{op: "IAudioClient2::GetCurrentPadding", code: uint32(r)}
	}
	return padding, nil
}

func (c *wasapiIAudioClient2) GetService(iid *windows.GUID) (unsafe.Pointer, error) {
	var v unsafe.Pointer
	r, _, _ := syscall.SyscallN(
		c.vtbl.GetService,
		uintptr(unsafe.Pointer(c)),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&v)),
	)
	runtime.KeepAlive(iid)
	if uint32(r) != uint32(windows.S_OK) || v == nil {
		return nil, hresultError{op: "IAudioClient2::GetService", code: uint32(r)}
	}
	return v, nil
}

func (c *wasapiIAudioClient2) SetEventHandle(ev windows.Handle) error {
	r, _, _ := syscall.SyscallN(c.vtbl.SetEventHandle, uintptr(unsafe.Pointer(c)), uintptr(ev))
	if uint32(r) != uint32(windows.S_OK) {
		return hresultError{op: "IAudioClient2::SetEventHandle", code: uint32(r)}
	}
	return nil
}

func (c *wasapiIAudioClient2) Start() error {
	r, _, _ := syscall.SyscallN(c.vtbl.Start, uintptr(unsafe.Pointer(c)))
	if uint32(r) != uint32(windows.S_OK) {
		return hresultError{op: "IAudioClient2::Start", code: uint32(r)}
	}
	return nil
}

func (c *wasapiIAudioClient2) Stop() error {
	r, _, _ := syscall.SyscallN(c.vtbl.Stop, uintptr(unsafe.Pointer(c)))
	if uint32(r) != uint32(windows.S_OK) && uint32(r) != uint32(windows.S_FALSE) {
		return hresultError{op: "IAudioClient2::Stop", code: uint32(r)}
	}
	return nil
}

func (c *wasapiIAudioClient2) Release() {
	_, _, _ = syscall.SyscallN(c.vtbl.Release, uintptr(unsafe.Pointer(c)))
}

func (rc *wasapiIAudioRenderClient) GetBuffer(frames uint32) (*byte, error) {
	var ptr *byte
	r, _, _ := syscall.SyscallN(
		rc.vtbl.GetBuffer,
		uintptr(unsafe.Pointer(rc)),
		uintptr(frames),
		uintptr(unsafe.Pointer(&ptr)),
	)
	if uint32(r) != uint32(windows.S_OK) || ptr == nil {
		return nil, hresultError{op: "IAudioRenderClient::GetBuffer", code: uint32(r)}
	}
	return ptr, nil
}

func (rc *wasapiIAudioRenderClient) ReleaseBuffer(frames, flags uint32) error {
	r, _, _ := syscall.SyscallN(
		rc.vtbl.ReleaseBuffer,
		uintptr(unsafe.Pointer(rc)),
		uintptr(frames),
		uintptr(flags),
	)
	if uint32(r) != uint32(windows.S_OK) {
		return hresultError{op: "IAudioRenderClient::ReleaseBuffer", code: uint32(r)}
	}
	return nil
}

func (rc *wasapiIAudioRenderClient) Release() {
	_, _, _ = syscall.SyscallN(rc.vtbl.Release, uintptr(unsafe.Pointer(rc)))
}
