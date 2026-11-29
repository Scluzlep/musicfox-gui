//go:build windows

package player

import (
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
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
