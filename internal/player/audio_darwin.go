//go:build darwin && !ios && cgo

package player

/*
#cgo LDFLAGS: -framework AudioToolbox -framework CoreAudio
#include <AudioToolbox/AudioToolbox.h>
#include <CoreAudio/CoreAudio.h>
#include <pthread/qos.h>
#include <sys/mman.h>
#include <unistd.h>
#include <stdint.h>
#include <stdlib.h>
#include <stdatomic.h>
#include <string.h>
#include <os/log.h>

static void mfLog(const char *msg) {
    os_log(OS_LOG_DEFAULT, "MusicFox Audio %{public}s", msg);
}

typedef struct {
    AudioDeviceID id;
    double rate;
} mfRoute;

static mfRoute mfRouteNow(void) {
    mfRoute r = {0};
    AudioObjectPropertyAddress key = {kAudioHardwarePropertyDefaultOutputDevice,
        kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain};
    UInt32 size = sizeof(r.id);
    if (AudioObjectGetPropertyData(kAudioObjectSystemObject, &key, 0, NULL, &size, &r.id) || !r.id)
        return r;
    key.mSelector = kAudioDevicePropertyNominalSampleRate;
    size = sizeof(r.rate);
    if (AudioObjectGetPropertyData(r.id, &key, 0, NULL, &size, &r.rate))
        r.rate = 0;
    return r;
}

// Single producer (Go pump), single consumer (HAL). No Go, locks or allocation
// on the render thread. Counters are in interleaved stereo frames.
typedef struct {
    AudioUnit unit;
    _Atomic uint64_t read, written, missing;
    uint32_t capacity;
    size_t alloc_bytes;
    int locked;
    float pcm[];
} mfOutput;

static mfOutput *mfAlloc(uint32_t frames) {
    long ps = sysconf(_SC_PAGESIZE);
    size_t pageSize = (ps > 0) ? (size_t)ps : 16384;
    size_t rawBytes = sizeof(mfOutput) + (size_t)frames * 2 * sizeof(float);
    size_t alignedBytes = (rawBytes + pageSize - 1) & ~(pageSize - 1);
    void *ptr = NULL;
    if (posix_memalign(&ptr, pageSize, alignedBytes) != 0 || !ptr) {
        return NULL;
    }
    // Explicitly prefault every page into physical RAM before mlock.
    memset(ptr, 0, alignedBytes);
    mfOutput *s = (mfOutput *)ptr;
    s->capacity = frames;
    s->alloc_bytes = alignedBytes;
    s->locked = (mlock(ptr, alignedBytes) == 0) ? 1 : 0;
    return s;
}

static void mfFree(mfOutput *s) {
    if (!s) return;
    if (s->locked && s->alloc_bytes > 0) {
        munlock(s, s->alloc_bytes);
    }
    free(s);
}

static void mfElevateAudioThread(void) {
    pthread_set_qos_class_self_np(QOS_CLASS_USER_INTERACTIVE, 0);
}

static uint32_t mfQueued(mfOutput *s) {
    return atomic_load(&s->written) - atomic_load(&s->read);
}

static void mfWrite(mfOutput *s, float *src, uint32_t n) {
    uint64_t w = atomic_load(&s->written);
    uint32_t i = w % s->capacity, first = s->capacity-i;
    if (first > n) first = n;
    memcpy(s->pcm+2*i, src, first*2*sizeof(float));
    memcpy(s->pcm, src+2*first, (n-first)*2*sizeof(float));
    atomic_store(&s->written, w+n);
}

static OSStatus mfRender(void *ctx, AudioUnitRenderActionFlags *flags,
    const AudioTimeStamp *ts, UInt32 bus, UInt32 frames, AudioBufferList *out) {
    mfOutput *s = ctx;
    if (!out || out->mNumberBuffers != 1 || !out->mBuffers[0].mData ||
        out->mBuffers[0].mDataByteSize < frames*2*sizeof(float)) return kAudio_ParamError;
    float *dst = out->mBuffers[0].mData;
    uint64_t r = atomic_load(&s->read);
    uint32_t n = atomic_load(&s->written)-r;
    if (n > frames) n = frames;
    uint32_t i = r % s->capacity, first = s->capacity-i;
    if (first > n) first = n;
    memcpy(dst, s->pcm+2*i, first*2*sizeof(float));
    memcpy(dst+2*first, s->pcm, (n-first)*2*sizeof(float));
    atomic_store(&s->read, r+n);
    if (n < frames) {
        memset(dst+2*n, 0, (frames-n)*2*sizeof(float));
        atomic_fetch_add(&s->missing, frames-n);
    }
    return noErr;
}

static uint64_t mfMissing(mfOutput *s) { return atomic_exchange(&s->missing, 0); }

static void mfStop(mfOutput *s) {
    if (!s->unit) return;
    AudioOutputUnitStop(s->unit);
    AudioUnitUninitialize(s->unit);
    AudioComponentInstanceDispose(s->unit);
    s->unit = NULL;
}

static OSStatus mfOpen(mfOutput *s, double rate) {
    AudioComponentDescription d = {kAudioUnitType_Output, kAudioUnitSubType_DefaultOutput,
        kAudioUnitManufacturer_Apple, 0, 0};
    AudioComponent c = AudioComponentFindNext(NULL, &d);
    if (!c) return kAudio_ParamError;
    OSStatus err = AudioComponentInstanceNew(c, &s->unit);
    if (err) return err;
    AudioStreamBasicDescription fmt = {rate, kAudioFormatLinearPCM,
        kAudioFormatFlagsNativeFloatPacked, 8, 1, 8, 2, 32, 0};
    AURenderCallbackStruct cb = {mfRender, s};
    err = AudioUnitSetProperty(s->unit, kAudioUnitProperty_StreamFormat,
        kAudioUnitScope_Input, 0, &fmt, sizeof(fmt));
    if (!err) err = AudioUnitSetProperty(s->unit, kAudioUnitProperty_SetRenderCallback,
        kAudioUnitScope_Input, 0, &cb, sizeof(cb));
    if (!err) err = AudioUnitInitialize(s->unit);
    if (err) mfStop(s);
    return err;
}
static OSStatus mfStart(mfOutput *s) { return AudioOutputUnitStart(s->unit); }
static void mfReset(mfOutput *s) { atomic_store(&s->read, atomic_load(&s->written)); }
*/
import "C"

import (
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/gopxl/beep/v2"
)

const coreBufferMS = 300

func init() {
	audioDiagnostic = func(format string, args ...any) {
		msg := C.CString(fmt.Sprintf(format, args...))
		C.mfLog(msg)
		C.free(unsafe.Pointer(msg))
	}
}

type coreSink struct {
	sync.Mutex
	output     *C.mfOutput
	route      C.mfRoute
	rate       beep.SampleRate
	src        beep.Streamer
	running    bool
	stop, done chan struct{}
}

func coreRate(hz float64) beep.SampleRate {
	if hz >= 44100 && hz <= 192000 {
		return beep.SampleRate(hz + 0.5)
	}
	return 48000
}

func newAudioSink(_ string, _ bool) (audioSink, error) {
	// HAL property queries can stall inside a driver. A late result still
	// owns its native resources until this unbuffered handoff succeeds.
	type result struct {
		sink audioSink
		err  error
	}
	ready := make(chan result)
	expired := make(chan struct{})
	defer close(expired)
	go func() {
		sink, err := openCoreSink()
		select {
		case ready <- result{sink, err}:
		case <-expired:
			if sink != nil {
				_ = sink.Close()
			}
		}
	}()
	select {
	case r := <-ready:
		return r.sink, r.err
	case <-time.After(8 * time.Second):
		return nil, fmt.Errorf("CoreAudio: output device timed out")
	}
}

func openCoreSink() (audioSink, error) {
	route := C.mfRouteNow()
	rate := coreRate(float64(route.rate))
	out := C.mfAlloc(C.uint32_t(int(rate) * coreBufferMS / 1000))
	if out == nil {
		return nil, fmt.Errorf("CoreAudio: allocation failed")
	}
	if err := C.mfOpen(out, C.double(rate)); err != 0 {
		C.mfFree(out)
		return nil, fmt.Errorf("CoreAudio: open failed (%d)", err)
	}
	s := &coreSink{output: out, route: route, rate: rate, stop: make(chan struct{}), done: make(chan struct{})}
	audioDiagnostic("ready rate=%d buffer=%dms route=%d locked=%d", rate, coreBufferMS, route.id, int(out.locked))
	go s.pump()
	return s, nil
}

func (s *coreSink) OutputRate() beep.SampleRate        { return s.rate }
func (s *coreSink) ActiveDeviceID() string             { return "default" }
func (s *coreSink) SetOutputConfig(string, bool) error { return nil }
func (s *coreSink) Play(src beep.Streamer)             { s.Lock(); s.src = src; s.Unlock() }
func (s *coreSink) Clear() {
	s.Lock()
	defer s.Unlock()
	s.src = nil
	if s.running {
		C.AudioOutputUnitStop(s.output.unit)
		s.running = false
	}
	C.mfReset(s.output)
	C.mfMissing(s.output)
}
func (s *coreSink) Close() error {
	close(s.stop)
	<-s.done
	return nil
}

// HAL property queries can stall. Never let them block PCM delivery or shutdown.
// The observer owns no native output pointers and exits after any pending query.
func observeRoutes[T comparable](stop <-chan struct{}, ticks <-chan time.Time, query func() T) <-chan T {
	routes := make(chan T)
	go func() {
		defer close(routes)
		for {
			select {
			case <-stop:
				return
			case <-ticks:
				route := query()
				select {
				case <-stop:
					return
				default:
				}
				select {
				case routes <- route:
				case <-stop:
					return
				}
			}
		}
	}()
	return routes
}

func (s *coreSink) pump() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	C.mfElevateAudioThread()
	defer close(s.done)
	defer C.mfFree(s.output)
	defer C.mfStop(s.output)
	tick := time.NewTicker(5 * time.Millisecond)
	poll := time.NewTicker(time.Second)
	defer tick.Stop()
	defer poll.Stop()
	routes := observeRoutes(s.stop, poll.C, func() C.mfRoute { return C.mfRouteNow() })
	report := time.NewTicker(time.Second)
	defer report.Stop()
	chunk := make([][2]float64, int(s.rate)/100)
	pcm := make([]float32, len(chunk)*2)
	var lastTickAt time.Time
	var maxTickGap, maxLockWait, maxFillDur time.Duration
	for {
		select {
		case <-s.stop:
			return
		case route, ok := <-routes:
			if !ok {
				return
			}
			s.Lock()
			// Keep the client clock and queued frames stable across route changes.
			// DefaultOutput converts to the new hardware clock when they differ.
			if route.id != 0 && (route != s.route || s.output.unit == nil) {
				C.mfStop(s.output)
				s.running = false
				if err := C.mfOpen(s.output, C.double(s.rate)); err != 0 {
					audioDiagnostic("CoreAudio reopen: %d", err)
				} else {
					s.route = route
				}
			}
			s.Unlock()
		case <-report.C:
			s.Lock()
			missed := C.mfMissing(s.output)
			queued := C.mfQueued(s.output)
			active := s.src != nil
			s.Unlock()
			gap, lwait, fdur := maxTickGap, maxLockWait, maxFillDur
			maxTickGap, maxLockWait, maxFillDur = 0, 0, 0
			if active && (missed > 0 || gap >= 40*time.Millisecond || lwait >= 10*time.Millisecond || fdur >= 25*time.Millisecond) {
				audioDiagnostic("CoreAudio stats rate=%d underrun=%d queued=%d maxTickGap=%dms maxLockWait=%dms maxFill=%dms",
					s.rate, missed, queued, gap.Milliseconds(), lwait.Milliseconds(), fdur.Milliseconds())
			}
		case <-tick.C:
			now := time.Now()
			if !lastTickAt.IsZero() {
				if gap := now.Sub(lastTickAt); gap > maxTickGap {
					maxTickGap = gap
				}
			}
			lastTickAt = now
			lockStart := time.Now()
			s.Lock()
			if lwait := time.Since(lockStart); lwait > maxLockWait {
				maxLockWait = lwait
			}
			fillStart := time.Now()
			s.fill(chunk, pcm)
			if fdur := time.Since(fillStart); fdur > maxFillDur {
				maxFillDur = fdur
			}
			s.Unlock()
		}
	}
}

func (s *coreSink) fill(chunk [][2]float64, pcm []float32) {
	out := s.output
	if out.unit == nil {
		return
	}
	space := int(out.capacity) - int(C.mfQueued(out))
	for s.src != nil && space >= len(chunk) {
		n, ok := s.src.Stream(chunk)
		if !ok {
			s.src = nil
		}
		if n == 0 {
			break
		}
		for i, v := range chunk[:n] {
			pcm[2*i] = float32(max(-1, min(1, v[0])))
			pcm[2*i+1] = float32(max(-1, min(1, v[1])))
		}
		C.mfWrite(out, (*C.float)(unsafe.Pointer(&pcm[0])), C.uint32_t(n))
		space -= n
	}
	queued := C.mfQueued(out)
	if !s.running && queued > 0 {
		if err := C.mfStart(out); err != 0 {
			audioDiagnostic("CoreAudio start: %d", err)
			C.mfStop(out)
		} else {
			s.running = true
		}
	} else if s.running && s.src == nil && queued == 0 {
		C.AudioOutputUnitStop(out.unit)
		s.running = false
	}
}

func coreAudioRingRoundTrip(capFrames uint32, src []float32) ([]float32, bool, bool) {
	out := C.mfAlloc(C.uint32_t(capFrames))
	if out == nil {
		return nil, false, false
	}
	defer C.mfFree(out)
	locked := out.locked != 0
	if len(src) == 0 {
		return nil, locked, true
	}
	frames := uint32(len(src) / 2)
	byteLen := len(src) * 4
	cBuf := C.malloc(C.size_t(byteLen))
	if cBuf == nil {
		return nil, locked, false
	}
	defer C.free(cBuf)
	C.mfWrite(out, (*C.float)(unsafe.Pointer(&src[0])), C.uint32_t(frames))
	var abl C.AudioBufferList
	abl.mNumberBuffers = 1
	abl.mBuffers[0].mNumberChannels = 2
	abl.mBuffers[0].mDataByteSize = C.UInt32(byteLen)
	abl.mBuffers[0].mData = cBuf
	if C.mfRender(unsafe.Pointer(out), nil, nil, 0, C.UInt32(frames), &abl) != C.noErr {
		return nil, locked, false
	}
	dst := make([]float32, len(src))
	copy(dst, unsafe.Slice((*float32)(cBuf), len(src)))
	return dst, locked, true
}
