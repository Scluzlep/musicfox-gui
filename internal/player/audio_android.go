//go:build android

package player

/*
#cgo CFLAGS: -std=c11 -O2
#cgo LDFLAGS: -laaudio -llog

#include <aaudio/AAudio.h>
#include <android/log.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
	AAudioStream *stream;
	float *ring;
	uint32_t cap_frames; // Strictly a power of 2 so r & cap_mask is wraparound-safe across UINT32_MAX
	uint32_t cap_mask;
	int32_t sample_rate;
	_Atomic uint32_t read_frames;
	_Atomic uint32_t write_frames;
	_Atomic int32_t disconnected;
	_Atomic int32_t closed;
} mf_aaudio_ctx;

static uint32_t mf_pow2_ring_frames(int32_t sample_rate) {
	// Guarantee >= 500ms cushion while keeping capacity an exact power of 2.
	uint32_t target = (uint32_t)(sample_rate > 0 ? sample_rate / 2 : 24000);
	uint32_t p = 16384U;
	while (p < target && p < (1U << 20)) {
		p <<= 1;
	}
	return p;
}

static aaudio_data_callback_result_t mf_aaudio_data_cb(
	AAudioStream *stream,
	void *userData,
	void *audioData,
	int32_t numFrames
) {
	(void)stream;
	if (!audioData || numFrames <= 0) {
		return AAUDIO_CALLBACK_RESULT_CONTINUE;
	}
	mf_aaudio_ctx *ctx = (mf_aaudio_ctx *)userData;
	size_t total_bytes = (size_t)numFrames * 2U * sizeof(float);
	if (!ctx || atomic_load_explicit(&ctx->closed, memory_order_acquire) != 0) {
		memset(audioData, 0, total_bytes);
		return AAUDIO_CALLBACK_RESULT_STOP;
	}

	uint32_t w = atomic_load_explicit(&ctx->write_frames, memory_order_acquire);
	uint32_t r = atomic_load_explicit(&ctx->read_frames, memory_order_relaxed);
	uint32_t avail = w - r;
	if (avail > ctx->cap_frames) {
		avail = ctx->cap_frames;
		r = w - avail;
	}
	uint32_t want = (uint32_t)numFrames;
	uint32_t to_copy = avail < want ? avail : want;
	float *out = (float *)audioData;

	if (to_copy > 0 && ctx->ring != NULL && ctx->cap_frames > 0) {
		uint32_t r_idx = r & ctx->cap_mask;
		uint32_t first = ctx->cap_frames - r_idx;
		if (first > to_copy) {
			first = to_copy;
		}
		memcpy(out, ctx->ring + ((size_t)r_idx * 2U), (size_t)first * 2U * sizeof(float));
		uint32_t rem = to_copy - first;
		if (rem > 0) {
			memcpy(out + ((size_t)first * 2U), ctx->ring, (size_t)rem * 2U * sizeof(float));
		}
		atomic_store_explicit(&ctx->read_frames, r + to_copy, memory_order_release);
	}
	if (to_copy < want) {
		memset(out + ((size_t)to_copy * 2U), 0, (size_t)(want - to_copy) * 2U * sizeof(float));
	}
	return AAUDIO_CALLBACK_RESULT_CONTINUE;
}

static void mf_aaudio_error_cb(AAudioStream *stream, void *userData, aaudio_result_t error) {
	(void)stream;
	(void)error;
	mf_aaudio_ctx *ctx = (mf_aaudio_ctx *)userData;
	if (ctx) {
		atomic_store_explicit(&ctx->disconnected, 1, memory_order_release);
	}
}

static int mf_aaudio_open_stream(mf_aaudio_ctx *ctx) {
	if (!ctx) {
		return AAUDIO_ERROR_NULL;
	}
	AAudioStreamBuilder *b = NULL;
	aaudio_result_t rc = AAudio_createStreamBuilder(&b);
	if (rc != AAUDIO_OK || !b) {
		return (int)rc;
	}

	int32_t req_rate = ctx->sample_rate;
	if (req_rate < 44100 || req_rate > 96000) {
		req_rate = 48000;
		ctx->sample_rate = req_rate;
	}
	int32_t hw_cap = (req_rate * 2) / 5; // ~400ms hardware buffer capacity
	int32_t hw_target = (hw_cap * 3) / 4; // ~300ms active hardware buffer size

	// Clear disconnected BEFORE opening/starting so concurrent error callbacks cannot be lost.
	atomic_store_explicit(&ctx->disconnected, 0, memory_order_release);

	AAudioStreamBuilder_setDirection(b, AAUDIO_DIRECTION_OUTPUT);
	AAudioStreamBuilder_setSharingMode(b, AAUDIO_SHARING_MODE_SHARED);
	AAudioStreamBuilder_setUsage(b, AAUDIO_USAGE_MEDIA);
	AAudioStreamBuilder_setContentType(b, AAUDIO_CONTENT_TYPE_MUSIC);
	AAudioStreamBuilder_setPerformanceMode(b, AAUDIO_PERFORMANCE_MODE_NONE);
	AAudioStreamBuilder_setFormat(b, AAUDIO_FORMAT_PCM_FLOAT);
	AAudioStreamBuilder_setChannelCount(b, 2);
	AAudioStreamBuilder_setSampleRate(b, req_rate);
	AAudioStreamBuilder_setBufferCapacityInFrames(b, hw_cap);
	AAudioStreamBuilder_setDataCallback(b, mf_aaudio_data_cb, ctx);
	AAudioStreamBuilder_setErrorCallback(b, mf_aaudio_error_cb, ctx);

	AAudioStream *stream = NULL;
	rc = AAudioStreamBuilder_openStream(b, &stream);
	AAudioStreamBuilder_delete(b);
	if (rc != AAUDIO_OK || !stream) {
		return (int)rc;
	}

	int32_t actual_cap = AAudioStream_getBufferCapacityInFrames(stream);
	int32_t set_frames = hw_target;
	if (actual_cap > 0 && set_frames > actual_cap) {
		set_frames = actual_cap;
	}
	if (set_frames > 0) {
		AAudioStream_setBufferSizeInFrames(stream, set_frames);
	}

	int32_t actual_rate = AAudioStream_getSampleRate(stream);
	if (actual_rate >= 44100 && actual_rate <= 96000) {
		ctx->sample_rate = actual_rate;
	}

	rc = AAudioStream_requestStart(stream);
	if (rc != AAUDIO_OK) {
		AAudioStream_close(stream);
		return (int)rc;
	}

	ctx->stream = stream;
	return AAUDIO_OK;
}

static mf_aaudio_ctx *mf_aaudio_create(int32_t sample_rate, int *out_rc) {
	if (sample_rate < 44100 || sample_rate > 96000) {
		sample_rate = 48000;
	}
	mf_aaudio_ctx *ctx = (mf_aaudio_ctx *)calloc(1, sizeof(mf_aaudio_ctx));
	if (!ctx) {
		if (out_rc) *out_rc = AAUDIO_ERROR_NO_MEMORY;
		return NULL;
	}
	uint32_t cap = mf_pow2_ring_frames(sample_rate);
	ctx->ring = (float *)calloc((size_t)cap * 2U, sizeof(float));
	if (!ctx->ring) {
		free(ctx);
		if (out_rc) *out_rc = AAUDIO_ERROR_NO_MEMORY;
		return NULL;
	}
	ctx->cap_frames = cap;
	ctx->cap_mask = cap - 1U;
	ctx->sample_rate = sample_rate;
	atomic_init(&ctx->read_frames, 0U);
	atomic_init(&ctx->write_frames, 0U);
	atomic_init(&ctx->disconnected, 0);
	atomic_init(&ctx->closed, 0);

	int rc = mf_aaudio_open_stream(ctx);
	if (out_rc) *out_rc = rc;
	if (rc != AAUDIO_OK) {
		free(ctx->ring);
		free(ctx);
		return NULL;
	}
	return ctx;
}

static uint32_t mf_ring_used_frames(mf_aaudio_ctx *ctx) {
	if (!ctx) return 0U;
	uint32_t r = atomic_load_explicit(&ctx->read_frames, memory_order_acquire);
	uint32_t w = atomic_load_explicit(&ctx->write_frames, memory_order_relaxed);
	uint32_t used = w - r;
	if (used > ctx->cap_frames) {
		return ctx->cap_frames;
	}
	return used;
}

static uint32_t mf_ring_free_frames(mf_aaudio_ctx *ctx) {
	if (!ctx || ctx->cap_frames == 0) return 0U;
	uint32_t used = mf_ring_used_frames(ctx);
	return ctx->cap_frames - used;
}

static uint32_t mf_ring_write(mf_aaudio_ctx *ctx, const float *interleaved, uint32_t frames) {
	if (!ctx || !interleaved || frames == 0 || !ctx->ring || ctx->cap_frames == 0) {
		return 0U;
	}
	uint32_t r = atomic_load_explicit(&ctx->read_frames, memory_order_acquire);
	uint32_t w = atomic_load_explicit(&ctx->write_frames, memory_order_relaxed);
	uint32_t used = w - r;
	if (used >= ctx->cap_frames) {
		return 0U;
	}
	uint32_t free_f = ctx->cap_frames - used;
	uint32_t n = frames < free_f ? frames : free_f;
	uint32_t w_idx = w & ctx->cap_mask;
	uint32_t first = ctx->cap_frames - w_idx;
	if (first > n) {
		first = n;
	}
	memcpy(ctx->ring + ((size_t)w_idx * 2U), interleaved, (size_t)first * 2U * sizeof(float));
	uint32_t rem = n - first;
	if (rem > 0) {
		memcpy(ctx->ring, interleaved + ((size_t)first * 2U), (size_t)rem * 2U * sizeof(float));
	}
	atomic_store_explicit(&ctx->write_frames, w + n, memory_order_release);
	return n;
}

static int mf_aaudio_reopen(mf_aaudio_ctx *ctx, int clear_ring) {
	if (!ctx || atomic_load_explicit(&ctx->closed, memory_order_acquire) != 0) {
		return AAUDIO_ERROR_INVALID_STATE;
	}
	if (ctx->stream) {
		AAudioStream_requestStop(ctx->stream);
		AAudioStream_close(ctx->stream);
		ctx->stream = NULL;
	}
	if (clear_ring && ctx->ring && ctx->cap_frames > 0) {
		atomic_store_explicit(&ctx->read_frames, 0U, memory_order_relaxed);
		atomic_store_explicit(&ctx->write_frames, 0U, memory_order_release);
		memset(ctx->ring, 0, (size_t)ctx->cap_frames * 2U * sizeof(float));
	}
	int rc = mf_aaudio_open_stream(ctx);
	if (rc != AAUDIO_OK) {
		atomic_store_explicit(&ctx->disconnected, 1, memory_order_release);
		__android_log_print(ANDROID_LOG_WARN, "MusicFoxAAudio", "AAudio reopen failed: rc=%d", rc);
	}
	return rc;
}

static void mf_aaudio_clear_ring(mf_aaudio_ctx *ctx) {
	if (!ctx || atomic_load_explicit(&ctx->closed, memory_order_acquire) != 0) {
		return;
	}
	if (!ctx->stream) {
		atomic_store_explicit(&ctx->read_frames, 0U, memory_order_relaxed);
		atomic_store_explicit(&ctx->write_frames, 0U, memory_order_release);
		return;
	}
	aaudio_stream_state_t st = AAudioStream_getState(ctx->stream);
	int paused_cleanly = 0;
	if (st == AAUDIO_STREAM_STATE_STARTED || st == AAUDIO_STREAM_STATE_STARTING) {
		if (AAudioStream_requestPause(ctx->stream) == AAUDIO_OK) {
			aaudio_stream_state_t cur = AAUDIO_STREAM_STATE_PAUSING;
			aaudio_stream_state_t next = AAUDIO_STREAM_STATE_UNKNOWN;
			for (int i = 0; i < 3; i++) {
				aaudio_result_t wr = AAudioStream_waitForStateChange(ctx->stream, cur, &next, 25000000LL);
				if (next == AAUDIO_STREAM_STATE_PAUSED || next == AAUDIO_STREAM_STATE_STOPPED) {
					paused_cleanly = 1;
					break;
				}
				if (wr != AAUDIO_OK ||
					next == AAUDIO_STREAM_STATE_DISCONNECTED ||
					next == AAUDIO_STREAM_STATE_CLOSING ||
					next == AAUDIO_STREAM_STATE_CLOSED) {
					break;
				}
				cur = next;
			}
		}
	} else if (st == AAUDIO_STREAM_STATE_PAUSED || st == AAUDIO_STREAM_STATE_STOPPED || st == AAUDIO_STREAM_STATE_FLUSHED) {
		paused_cleanly = 1;
	}

	if (paused_cleanly) {
		if (AAudioStream_requestFlush(ctx->stream) == AAUDIO_OK) {
			aaudio_stream_state_t fnext = AAUDIO_STREAM_STATE_UNKNOWN;
			AAudioStream_waitForStateChange(ctx->stream, AAUDIO_STREAM_STATE_FLUSHING, &fnext, 15000000LL);
		}
		atomic_store_explicit(&ctx->read_frames, 0U, memory_order_relaxed);
		atomic_store_explicit(&ctx->write_frames, 0U, memory_order_release);
		if (ctx->ring && ctx->cap_frames > 0) {
			memset(ctx->ring, 0, (size_t)ctx->cap_frames * 2U * sizeof(float));
		}
		if (AAudioStream_requestStart(ctx->stream) == AAUDIO_OK) {
			return;
		}
	}
	mf_aaudio_reopen(ctx, 1);
}

static int mf_aaudio_is_disconnected(mf_aaudio_ctx *ctx) {
	if (!ctx) return 0;
	return atomic_load_explicit(&ctx->disconnected, memory_order_acquire) != 0 ? 1 : 0;
}

static void mf_aaudio_destroy(mf_aaudio_ctx *ctx) {
	if (!ctx) return;
	atomic_store_explicit(&ctx->closed, 1, memory_order_release);
	if (ctx->stream) {
		AAudioStream_requestStop(ctx->stream);
		AAudioStream_close(ctx->stream);
		ctx->stream = NULL;
	}
	if (ctx->ring) {
		free(ctx->ring);
		ctx->ring = NULL;
	}
	free(ctx);
}
*/
import "C"

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/gopxl/beep/v2"
)

const (
	androidFeedBatchFrames = 2048
	androidMinFreeFrames   = 1024
)

type androidAudioSink struct {
	mu       sync.Mutex
	ctrlMu   sync.Mutex
	mixer    beep.Mixer
	deviceID string

	ctx        *C.mf_aaudio_ctx
	capFrames  uint32
	clearGen   atomic.Uint64
	hasStream  atomic.Bool
	closed     atomic.Bool
	stopCh     chan struct{}
	wakeCh     chan struct{}
	closeOnce  sync.Once
	wg         sync.WaitGroup
}

func newAudioSink(deviceID string, _ bool) (audioSink, error) {
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = "default"
	}
	rate := int32(outputSampleRateForPlatform())
	var rc C.int
	ctx := C.mf_aaudio_create(C.int32_t(rate), &rc)
	if ctx == nil {
		return nil, fmt.Errorf("aaudio create failed (rc=%d)", int(rc))
	}
	if actualRate := int(ctx.sample_rate); actualRate != int(rate) {
		SetAndroidOutputSampleRate(actualRate)
	}
	capFrames := uint32(ctx.cap_frames)
	s := &androidAudioSink{
		deviceID:  dev,
		ctx:       ctx,
		capFrames: capFrames,
		stopCh:    make(chan struct{}),
		wakeCh:    make(chan struct{}, 1),
	}
	s.wg.Add(1)
	go s.feederLoop()
	return s, nil
}

func (s *androidAudioSink) Lock()   { s.mu.Lock() }
func (s *androidAudioSink) Unlock() { s.mu.Unlock() }

func (s *androidAudioSink) Play(st beep.Streamer) {
	if st == nil || s.closed.Load() {
		return
	}
	s.mu.Lock()
	s.mixer.Add(st)
	s.hasStream.Store(true)
	s.mu.Unlock()
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

func (s *androidAudioSink) Clear() {
	s.mu.Lock()
	s.clearGen.Add(1)
	s.mixer.Clear()
	s.hasStream.Store(false)
	s.mu.Unlock()

	s.ctrlMu.Lock()
	if s.ctx != nil && !s.closed.Load() {
		C.mf_aaudio_clear_ring(s.ctx)
	}
	s.ctrlMu.Unlock()
}

func (s *androidAudioSink) SetOutputConfig(deviceID string, _ bool) error {
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = "default"
	}
	s.mu.Lock()
	s.deviceID = dev
	s.mu.Unlock()
	return nil
}

func (s *androidAudioSink) ActiveDeviceID() string {
	s.mu.Lock()
	dev := s.deviceID
	s.mu.Unlock()
	if dev == "" {
		return "default"
	}
	return dev
}

func (s *androidAudioSink) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		close(s.stopCh)
	})
	s.wg.Wait()

	s.ctrlMu.Lock()
	ctx := s.ctx
	s.ctx = nil
	s.ctrlMu.Unlock()
	if ctx != nil {
		C.mf_aaudio_destroy(ctx)
	}
	return nil
}

func (s *androidAudioSink) feederLoop() {
	defer s.wg.Done()
	var mixBuf [androidFeedBatchFrames][2]float64
	var outBuf [androidFeedBatchFrames * 2]float32

	// Target ~300ms steady fill inside the power-of-2 ring buffer (comfortably > 60% of 500ms).
	highWaterFrames := func(sr int32) uint32 {
		if sr <= 0 {
			sr = 48000
		}
		target := uint32((sr * 3) / 10)
		maxSafe := s.capFrames
		if maxSafe > androidMinFreeFrames {
			maxSafe -= androidMinFreeFrames
		}
		if target > maxSafe {
			target = maxSafe
		}
		if target < androidMinFreeFrames {
			target = androidMinFreeFrames
		}
		return target
	}

	idleWait := func(d time.Duration) bool {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-s.stopCh:
			return false
		case <-s.wakeCh:
			return true
		case <-t.C:
			return true
		}
	}

	for {
		if s.closed.Load() {
			return
		}

		s.ctrlMu.Lock()
		ctx := s.ctx
		if ctx == nil || s.closed.Load() {
			s.ctrlMu.Unlock()
			return
		}
		if C.mf_aaudio_is_disconnected(ctx) != 0 {
			prevRate := ctx.sample_rate
			rc := C.mf_aaudio_reopen(ctx, 0)
			newRate := ctx.sample_rate
			s.ctrlMu.Unlock()
			if rc == 0 && newRate != prevRate && newRate >= 44100 && newRate <= 96000 {
				SetAndroidOutputSampleRate(int(newRate))
			}
			if rc != 0 {
				if !idleWait(100 * time.Millisecond) {
					return
				}
				continue
			}
		} else {
			s.ctrlMu.Unlock()
		}

		if !s.hasStream.Load() {
			if !idleWait(40 * time.Millisecond) {
				return
			}
			continue
		}

		drained := false
		for !s.closed.Load() {
			s.ctrlMu.Lock()
			if s.ctx == nil || s.closed.Load() {
				s.ctrlMu.Unlock()
				return
			}
			if C.mf_aaudio_is_disconnected(s.ctx) != 0 {
				s.ctrlMu.Unlock()
				break
			}
			used := uint32(C.mf_ring_used_frames(s.ctx))
			free := uint32(C.mf_ring_free_frames(s.ctx))
			hwTarget := highWaterFrames(int32(s.ctx.sample_rate))
			s.ctrlMu.Unlock()

			if used > hwTarget || free < androidMinFreeFrames {
				break
			}
			batch := int(free)
			if batch > androidFeedBatchFrames {
				batch = androidFeedBatchFrames
			}

			s.mu.Lock()
			if s.mixer.Len() == 0 {
				s.hasStream.Store(false)
				drained = true
				s.mu.Unlock()
				break
			}
			gen := s.clearGen.Load()
			n, _ := s.mixer.Stream(mixBuf[:batch])
			if s.mixer.Len() == 0 {
				s.hasStream.Store(false)
				drained = true
			}
			s.mu.Unlock()

			if n <= 0 {
				break
			}
			writtenFrames := clampFloat64ToFloat32Stereo(mixBuf[:n], outBuf[:n*2])
			if writtenFrames > 0 {
				s.ctrlMu.Lock()
				if s.ctx != nil && !s.closed.Load() && s.clearGen.Load() == gen {
					C.mf_ring_write(s.ctx, (*C.float)(unsafe.Pointer(&outBuf[0])), C.uint32_t(writtenFrames))
				}
				s.ctrlMu.Unlock()
			}
			if drained {
				break
			}
		}

		waitDur := 16 * time.Millisecond
		if drained {
			waitDur = 40 * time.Millisecond
		}
		if !idleWait(waitDur) {
			return
		}
	}
}
