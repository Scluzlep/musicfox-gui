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
