//go:build darwin && !ios && cgo

package player

/*
#cgo LDFLAGS: -framework AudioToolbox -framework CoreAudio
#include <AudioToolbox/AudioToolbox.h>
#include <CoreAudio/CoreAudio.h>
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
    float pcm[];
} mfOutput;

static mfOutput *mfAlloc(uint32_t frames) {
    mfOutput *s = calloc(1, sizeof(*s) + frames*2*sizeof(float));
    if (s) s->capacity = frames;
    return s;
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
		C.free(unsafe.Pointer(out))
		return nil, fmt.Errorf("CoreAudio: open failed (%d)", err)
	}
	s := &coreSink{output: out, route: route, rate: rate, stop: make(chan struct{}), done: make(chan struct{})}
	audioDiagnostic("ready rate=%d buffer=%dms route=%d", rate, coreBufferMS, route.id)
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
	defer close(s.done)
	defer C.free(unsafe.Pointer(s.output))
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
			active := s.src != nil
			s.Unlock()
			if active && missed > 0 {
				audioDiagnostic("CoreAudio underrun: %d silent frames at %d Hz", missed, s.rate)
			}
		case <-tick.C:
			s.Lock()
			s.fill(chunk, pcm)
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
