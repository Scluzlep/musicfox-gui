//go:build darwin && !ios && cgo

package player

import (
	"github.com/gopxl/beep/v2"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCoreAudioRate(t *testing.T) {
	for hz, want := range map[float64]beep.SampleRate{0: 48000, 44100: 44100, 47999.99: 48000, 96000: 96000, 999999: 48000} {
		if got := sinkRate(&coreSink{rate: coreRate(hz)}); got != want {
			t.Errorf("%f: got %d want %d", hz, got, want)
		}
	}
}

func TestPCMUnderrunCountsEpisodes(t *testing.T) {
	b := &asyncPCMBuffer{rebufferFrames: 2, ring: make([][2]float64, 4)}
	b.cond = sync.NewCond(&b.mu)
	var frames [2][2]float64
	for range 2 {
		b.Stream(frames[:])
	}
	b.pushFramesLocked(frames[:])
	b.Stream(frames[:])
	b.Stream(frames[:])
	if b.underruns != 2 || b.silentFrames != 6 || b.playedFrames.Load() != 2 {
		t.Fatalf("episodes=%d silence=%d played=%d", b.underruns, b.silentFrames, b.playedFrames.Load())
	}
}

// Opt in on a Mac with an active output device. Only sends silence.
func TestCoreAudioDevice(t *testing.T) {
	if os.Getenv("MUSICFOX_TEST_COREAUDIO") != "1" {
		t.Skip("requires an output device")
	}
	sink, err := newAudioSink("default", false)
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	s := sink.(*coreSink)
	var sent atomic.Int64
	stream := beep.StreamerFunc(func(buf [][2]float64) (int, bool) {
		clear(buf)
		sent.Add(int64(len(buf)))
		return len(buf), true
	})
	for range 2 {
		sent.Store(0)
		sink.Play(stream)
		time.Sleep(1500 * time.Millisecond)
		sink.Clear()
		t.Logf("rate=%d frames=%d", s.rate, sent.Load())
		if sent.Load() < int64(s.rate) {
			t.Fatal("device failed to consume audio")
		}
	}
}

func TestRouteQueryDoesNotBlockShutdown(t *testing.T) {
	stop, ticks := make(chan struct{}), make(chan time.Time, 1)
	started, release := make(chan struct{}), make(chan struct{})
	ticks <- time.Now()
	routes := observeRoutes(stop, ticks, func() int { close(started); <-release; return 1 })
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("route watcher stalled")
	}
	close(stop)
	close(release)
	select {
	case _, ok := <-routes:
		if ok {
			t.Fatal("route delivered after shutdown")
		}
	case <-time.After(time.Second):
		t.Fatal("route watcher leaked")
	}
}

func TestCoreAudioBufferAllocLockAndRender(t *testing.T) {
	src := []float32{0.25, -0.25, 0.5, -0.5, 0.75, -0.75, 1.0, -1.0}
	got, locked, ok := coreAudioRingRoundTrip(8, src)
	if !ok {
		t.Fatal("coreAudioRingRoundTrip failed")
	}
	t.Logf("mlock status: locked=%v", locked)
	if len(got) != len(src) {
		t.Fatalf("len(got)=%d want %d", len(got), len(src))
	}
	for i := range src {
		if got[i] != src[i] {
			t.Fatalf("sample[%d]=%v want %v", i, got[i], src[i])
		}
	}
}
