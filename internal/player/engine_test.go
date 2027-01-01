package player

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/gopxl/beep/v2"
	mewkizflac "github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"
)

type mockSink struct {
	mu       sync.Mutex
	mixer    beep.Mixer
	deviceID string
}

func (s *mockSink) Lock()                  { s.mu.Lock() }
func (s *mockSink) Unlock()                { s.mu.Unlock() }
func (s *mockSink) Play(st beep.Streamer)  { s.mu.Lock(); s.mixer.Add(st); s.mu.Unlock() }
func (s *mockSink) Clear()                 { s.mu.Lock(); s.mixer.Clear(); s.mu.Unlock() }
func (s *mockSink) Close() error           { s.Clear(); return nil }
func (s *mockSink) ActiveDeviceID() string { return s.deviceID }
func (s *mockSink) SetOutputConfig(deviceID string, _ bool) error {
	s.deviceID = deviceID
	return nil
}

func (s *mockSink) drainFrames(frames int) (int, bool) {
	buf := make([][2]float64, frames)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mixer.Stream(buf)
}

func (s *mockSink) drainSamples(frames int) ([][2]float64, int, bool) {
	buf := make([][2]float64, frames)
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.mixer.Stream(buf)
	return buf[:n], n, ok
}

func buildTestWAV(sampleRate, numFrames int) []byte {
	const channels = 2
	const bitsPerSample = 16
	blockAlign := channels * bitsPerSample / 8
	dataSize := numFrames * blockAlign
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*blockAlign))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(blockAlign))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(bitsPerSample))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	for i := 0; i < numFrames; i++ {
		v := int16(i % 30000)
		_ = binary.Write(&buf, binary.LittleEndian, v)
		_ = binary.Write(&buf, binary.LittleEndian, -v)
	}
	return buf.Bytes()
}

func buildTestMP3(numFrames int) []byte {
	// MPEG1 Layer III, 128 kbps, 44100 Hz, Stereo, no CRC, no padding -> 417 bytes per frame (1152 samples).
	const frameSize = 417
	frame := make([]byte, frameSize)
	frame[0] = 0xFF
	frame[1] = 0xFB
	frame[2] = 0x90
	frame[3] = 0x00
	out := make([]byte, 0, numFrames*frameSize)
	for i := 0; i < numFrames; i++ {
		out = append(out, frame...)
	}
	return out
}

func TestEngineProxyTransportConfig(t *testing.T) {
	eng := NewEngine(0.8, nil)
	defer eng.Close()

	if eng.httpTrans.TLSHandshakeTimeout != 8*time.Second {
		t.Fatalf("TLSHandshakeTimeout = %v, want 8s", eng.httpTrans.TLSHandshakeTimeout)
	}
	if eng.httpTrans.ResponseHeaderTimeout != 20*time.Second {
		t.Fatalf("ResponseHeaderTimeout = %v, want 20s", eng.httpTrans.ResponseHeaderTimeout)
	}
	req, _ := http.NewRequest(http.MethodGet, "https://example.com/a.mp3", nil)
	eng.SetProxyMode("direct")
	u, err := eng.httpTrans.Proxy(req)
	if err != nil || u != nil {
		t.Fatalf("direct mode Proxy = (%v, %v), want (nil, nil)", u, err)
	}
}

func TestProgressiveFileReadAtPreservesWriteOffset(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "pf-*.tmp")
	if err != nil {
		t.Fatal(err)
	}
	pf := newProgressiveFileFromFile(f, -1)
	defer pf.Close()

	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		pf.consumeWithCancel(ctx, cancel, pr)
	}()

	var expected bytes.Buffer
	chunk1 := bytes.Repeat([]byte("A"), 4096)
	chunk2 := bytes.Repeat([]byte("B"), 4096)
	chunk3 := bytes.Repeat([]byte("C"), 4096)
	expected.Write(chunk1)
	expected.Write(chunk2)
	expected.Write(chunk3)

	if _, err := pw.Write(chunk1); err != nil {
		t.Fatal(err)
	}
	if err := pf.waitForBytes(ctx, 4096); err != nil {
		t.Fatal(err)
	}

	// Read from offset 0 and offset 1024 concurrently with subsequent sequential writes.
	got1 := make([]byte, 100)
	n, err := pf.readAt(got1, 1024)
	if err != nil || n != 100 || !bytes.Equal(got1, bytes.Repeat([]byte("A"), 100)) {
		t.Fatalf("readAt(1024) = (%d, %v), data mismatch", n, err)
	}

	if _, err := pw.Write(chunk2); err != nil {
		t.Fatal(err)
	}
	if err := pf.waitForBytes(ctx, 8192); err != nil {
		t.Fatal(err)
	}
	got2 := make([]byte, 128)
	n, err = pf.readAt(got2, 4096)
	if err != nil || n != 128 || !bytes.Equal(got2, bytes.Repeat([]byte("B"), 128)) {
		t.Fatalf("readAt(4096) = (%d, %v), data mismatch", n, err)
	}

	if _, err := pw.Write(chunk3); err != nil {
		t.Fatal(err)
	}
	_ = pw.Close()

	// Wait for consume to reach EOF.
	deadline := time.Now().Add(2 * time.Second)
	for !pf.isEOF() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !pf.isEOF() {
		t.Fatal("expected progressiveFile to reach EOF")
	}

	full := make([]byte, expected.Len())
	off := 0
	for off < len(full) {
		rn, rerr := pf.readAt(full[off:], int64(off))
		off += rn
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			t.Fatalf("readAt full failed at %d: %v", off, rerr)
		}
	}
	if !bytes.Equal(full, expected.Bytes()) {
		t.Fatalf("sequential writes corrupted by concurrent readAt calls")
	}
}

func TestProgressiveFileConsumeStallTimeout(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "stall-*.tmp")
	if err != nil {
		t.Fatal(err)
	}
	tmpPath := f.Name()
	pf := newProgressiveFileFromFile(f, 1024*1024)
	pf.stallTimeout = 80 * time.Millisecond

	committed := atomic.Bool{}
	pf.cacheDir = t.TempDir()
	pf.cacheTarget = filepath.Join(pf.cacheDir, "mf_1_std.mp3")
	pf.onCommit = func(_, _, _ string) { committed.Store(true) }

	pr, pw := io.Pipe()
	defer pw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		pf.consumeWithCancel(ctx, cancel, pr)
		close(done)
	}()

	// Write a tiny burst, then stall forever.
	_, _ = pw.Write(bytes.Repeat([]byte("x"), 5000))

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("consumeWithCancel did not abort on stall timeout")
	}
	if pf.streamErr() == nil {
		t.Fatal("expected non-nil stall error on pf")
	}
	_ = pf.Close()
	if committed.Load() {
		t.Fatal("stalled incomplete download must not be committed to cache")
	}
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Fatalf("expected aborted temp file %q to be deleted", tmpPath)
	}
}

func TestProgressiveStreamWrapperMP3StreamingAndUpgradeOnSeek(t *testing.T) {
	mp3Data := buildTestMP3(300) // ~125 KB, > 96 KB
	if len(mp3Data) <= 96*1024 {
		t.Fatalf("test MP3 too small: %d", len(mp3Data))
	}

	f, err := os.CreateTemp(t.TempDir(), "mp3-*.tmp")
	if err != nil {
		t.Fatal(err)
	}
	pf := newProgressiveFileFromFile(f, int64(len(mp3Data)))
	defer pf.Close()

	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go pf.consumeWithCancel(ctx, cancel, pr)

	// Feed first 100 KB (not EOF yet!).
	split := 100 * 1024
	go func() {
		_, _ = pw.Write(mp3Data[:split])
	}()

	if err := pf.waitForBytes(ctx, 96*1024); err != nil {
		t.Fatal(err)
	}
	if pf.isEOF() {
		t.Fatal("expected pf not to be at EOF yet")
	}

	dec, fmtInfo, err := decodeAudioReader("mp3", &progressiveSeqView{pf: pf})
	if err != nil {
		t.Fatalf("mp3 decode over progressiveSeqView failed: %v", err)
	}
	wrapper := &progressiveStreamWrapper{
		formatKind:         "mp3",
		pf:                 pf,
		format:             fmtInfo,
		fallbackDurationMs: 12000,
		cur:                dec,
	}
	defer wrapper.Close()

	// Len returns fallbackDurationMs samples until upgraded.
	wantFallbackSamples := fmtInfo.SampleRate.N(12000 * time.Millisecond)
	if gotLen := wrapper.Len(); gotLen != wantFallbackSamples {
		t.Fatalf("wrapper.Len() before upgrade = %d, want %d", gotLen, wantFallbackSamples)
	}

	// Seeking before EOF must fail immediately without blocking.
	if err := wrapper.Seek(44100); !errors.Is(err, errStreamBuffering) {
		t.Fatalf("Seek before EOF = %v, want errStreamBuffering", err)
	}

	// Stream a bit sequentially while still downloading.
	pcm := make([][2]float64, 512)
	if n, ok := wrapper.Stream(pcm); !ok || n == 0 {
		t.Fatalf("Stream while progressive = (%d, %v)", n, ok)
	}

	// Finish download and reach EOF.
	if _, err := pw.Write(mp3Data[split:]); err != nil {
		t.Fatal(err)
	}
	_ = pw.Close()
	deadline := time.Now().Add(2 * time.Second)
	for !pf.isEOF() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !pf.isEOF() {
		t.Fatal("expected pf to reach EOF")
	}

	// Seek now upgrades to seekableView decoder with true Len().
	targetSample := 44100 * 2
	if err := wrapper.Seek(targetSample); err != nil {
		t.Fatalf("Seek after EOF failed: %v", err)
	}
	if !wrapper.isUpgraded() {
		t.Fatal("expected wrapper to be upgraded after Seek at EOF")
	}
	if wrapper.Len() == wantFallbackSamples || wrapper.Len() <= 0 {
		t.Fatalf("expected upgraded Len() to reflect decoded length, got %d", wrapper.Len())
	}
	if pos := wrapper.Position(); pos != targetSample {
		t.Fatalf("Position() after Seek = %d, want %d", pos, targetSample)
	}
}

type non44100TestStreamer struct {
	mu  sync.Mutex
	pos int
	len int
	err error
}

func (s *non44100TestStreamer) Stream(samples [][2]float64) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil || s.pos >= s.len {
		return 0, false
	}
	n := len(samples)
	if s.pos+n > s.len {
		n = s.len - s.pos
	}
	for i := 0; i < n; i++ {
		val := float64(s.pos+i) / float64(s.len)
		samples[i] = [2]float64{val, val}
	}
	s.pos += n
	return n, true
}
func (s *non44100TestStreamer) Err() error    { s.mu.Lock(); defer s.mu.Unlock(); return s.err }
func (s *non44100TestStreamer) Len() int      { return s.len }
func (s *non44100TestStreamer) Position() int { s.mu.Lock(); defer s.mu.Unlock(); return s.pos }
func (s *non44100TestStreamer) Seek(p int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p < 0 || p > s.len {
		return errors.New("out of bounds")
	}
	s.pos = p
	return nil
}
func (s *non44100TestStreamer) Close() error { return nil }

func TestEngineSeekResetsResamplerAndPendingPauseResume(t *testing.T) {
	eng := NewEngine(1.0, nil)
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	// Pause while pending before startDecoded -> starts Paused: true.
	gen1 := eng.PreparePlay(10000)
	if !eng.IsPending() {
		t.Fatal("expected IsPending() == true after PreparePlay")
	}
	eng.Pause()
	if !eng.IsPending() {
		t.Fatal("expected IsPending() == true after Pause while buffering")
	}

	st1 := &non44100TestStreamer{len: 22050 * 10}
	fmt22 := beep.Format{SampleRate: 22050, NumChannels: 2, Precision: 2}
	if err := eng.startDecodedWithMeta(nil, gen1, nil, nil, "", st1, fmt22, 1.0, 10000); err != nil {
		t.Fatalf("startDecodedWithMeta failed: %v", err)
	}
	if eng.IsPending() {
		t.Fatal("expected IsPending() == false after startDecoded")
	}
	if eng.IsPlaying() {
		t.Fatal("expected IsPlaying() == false because Pause() was called while pending")
	}
	eng.Resume()
	if !eng.IsPlaying() {
		t.Fatal("expected IsPlaying() == true after Resume")
	}

	// Drain near end so Resampler hits r.end, then seek backward to verify Resampler reset!
	sink.drainFrames(1000)
	eng.mu.Lock()
	resamplerBefore := eng.vol.Streamer
	eng.mu.Unlock()

	if err := eng.SeekMs(5000); err != nil {
		t.Fatalf("SeekMs failed: %v", err)
	}
	eng.mu.Lock()
	resamplerAfter := eng.vol.Streamer
	eng.mu.Unlock()
	if resamplerAfter == resamplerBefore {
		t.Fatal("expected vol.Streamer resampler to be replaced on SeekMs")
	}

	// Seek to near end, drain to end, then seek back to 1000ms and confirm audio still streams!
	if err := eng.SeekMs(9990); err != nil {
		t.Fatal(err)
	}
	sink.drainFrames(2048)
	if err := eng.SeekMs(1000); err != nil {
		t.Fatal(err)
	}
	n, ok := sink.drainFrames(512)
	if !ok || n != 512 {
		t.Fatalf("expected resampled audio after backward seek from EOF, got (%d, %v)", n, ok)
	}

	// Resume while pending clears pendingPaused -> starts playing!
	gen2 := eng.PreparePlay(5000)
	eng.Pause()
	eng.Resume()
	st2 := &non44100TestStreamer{len: 44100 * 5}
	fmt44 := beep.Format{SampleRate: 44100, NumChannels: 2, Precision: 2}
	if err := eng.startDecodedWithMeta(nil, gen2, nil, nil, "", st2, fmt44, 1.0, 5000); err != nil {
		t.Fatal(err)
	}
	if !eng.IsPlaying() {
		t.Fatal("expected IsPlaying() == true when Resume() cleared pendingPaused")
	}
}

func TestEngineStreamErrorInvalidatesCacheAndSkipsOnEnded(t *testing.T) {
	cacheDir := t.TempDir()
	var endedCalled atomic.Int32
	var errCalled atomic.Int32

	eng := NewEngine(1.0, func() { endedCalled.Add(1) })
	eng.SetOnStreamError(func(err error) {
		if err != nil {
			errCalled.Add(1)
		}
	})
	if err := eng.ConfigureCache(cacheDir, 64, nil); err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	// Put a file in cache and acquire active hold just like PlayTrackWithGen does.
	f, d, stem, err := eng.cache.PrepareTemp(999, "standard")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write(buildTestWAV(44100, 44100))
	_ = f.Close()
	cachePath := filepath.Join(d, stem+".wav")
	eng.cache.CommitTemp(f.Name(), d, cachePath)

	openFile, err := os.Open(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	eng.cache.AcquireActive(cachePath)

	broken := &non44100TestStreamer{len: 1000, err: errors.New("corrupted stream")}
	gen := eng.PreparePlay(1000)
	if err := eng.startDecodedWithMeta(nil, gen, openFile, nil, cachePath, broken, beep.Format{SampleRate: 44100, NumChannels: 2, Precision: 2}, 1.0, 1000); err != nil {
		t.Fatal(err)
	}

	sink.drainFrames(512)

	deadline := time.Now().Add(2 * time.Second)
	for errCalled.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if errCalled.Load() != 1 {
		t.Fatalf("expected onStreamError to be called once, got %d", errCalled.Load())
	}
	if endedCalled.Load() != 0 {
		t.Fatalf("onEnded must NOT fire on stream error, got %d", endedCalled.Load())
	}
	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Fatalf("expected corrupted cached file %q to be invalidated/removed, err=%v", cachePath, err)
	}
}

func TestPlayTrackWithGenTrialAndActualQualityCaching(t *testing.T) {
	wavFull := buildTestWAV(44100, 44100*2) // 2s valid WAV (>4KB)
	if len(wavFull) <= 4096 {
		t.Fatalf("test wav too small: %d", len(wavFull))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(wavFull)
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	eng := NewEngine(0.5, nil)
	if err := eng.ConfigureCache(cacheDir, 64, nil); err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	waitEOF := func() {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			eng.mu.Lock()
			pf := eng.streamFile
			eng.mu.Unlock()
			if pf != nil && pf.isEOF() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("timed out waiting for stream download EOF")
	}

	// 1. IsTrial == true must NOT cache even if fallbackDurationMs is small.
	gen1 := eng.PreparePlay(2000)
	err := eng.PlayTrackWithGen(gen1, 5001, "exhigh", 2000, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{
			URL:           srv.URL + "/trial.wav",
			Ext:           "wav",
			ActualQuality: "standard",
			IsTrial:       true,
		}, nil
	})
	if err != nil {
		t.Fatalf("PlayTrackWithGen(trial) failed: %v", err)
	}
	waitEOF()
	eng.Stop()
	if st := eng.CacheStats(); st.Files != 0 {
		t.Fatalf("expected 0 cached files after IsTrial stream, got %+v", st)
	}

	// 2. Truncated duration (fallbackDurationMs >= 60s but decoded < fallbackDurationMs - 15s) must NOT cache.
	gen2 := eng.PreparePlay(180000)
	err = eng.PlayTrackWithGen(gen2, 5002, "exhigh", 180000, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{
			URL:           srv.URL + "/short.wav",
			Ext:           "wav",
			ActualQuality: "exhigh",
			IsTrial:       false,
		}, nil
	})
	if err != nil {
		t.Fatalf("PlayTrackWithGen(truncated) failed: %v", err)
	}
	waitEOF()
	eng.Stop()
	if st := eng.CacheStats(); st.Files != 0 {
		t.Fatalf("expected 0 cached files after truncated stream, got %+v", st)
	}

	// 3. Full non-trial stream caches under ActualQuality ("exhigh") rather than requested ("jymaster").
	gen3 := eng.PreparePlay(2000)
	err = eng.PlayTrackWithGen(gen3, 5003, "jymaster", 2000, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{
			URL:           srv.URL + "/full.wav",
			Ext:           "wav",
			ActualQuality: "exhigh",
			IsTrial:       false,
		}, nil
	})
	if err != nil {
		t.Fatalf("PlayTrackWithGen(full) failed: %v", err)
	}
	waitEOF()
	eng.Stop()
	if _, ok := eng.cache.Lookup(5003, "jymaster"); ok {
		t.Fatal("must not cache downgraded stream under requested quality 'jymaster'")
	}
	if p, ok := eng.cache.Lookup(5003, "exhigh"); !ok || p == "" {
		t.Fatal("expected stream to be cached under ActualQuality 'exhigh'")
	}
}

func TestEngineSeekMsWaitsOutsideSinkLockAndNonBlocking(t *testing.T) {
	mp3Data := buildTestMP3(300) // ~125 KB, ~7.8s
	split := 100 * 1024
	releaseTail := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(mp3Data[:split])
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-releaseTail:
			_, _ = w.Write(mp3Data[split:])
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()

	eng := NewEngine(0.5, nil)
	eng.seekWaitTimeout = 60 * time.Millisecond
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	gen := eng.PreparePlay(7800)
	if err := eng.PlayTrackWithGen(gen, 6001, "standard", 7800, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{URL: srv.URL + "/song.mp3", Ext: "mp3", ActualQuality: "standard"}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGen failed: %v", err)
	}

	// While tail hasn't finished yet, SeekMs times out at 60ms without blocking sink.Lock().
	if err := eng.SeekMs(2000); !errors.Is(err, errStreamBuffering) {
		t.Fatalf("SeekMs while still downloading = %v, want errStreamBuffering", err)
	}
	// Reset wait timeout, release tail, and SeekMs should wait for EOF and upgrade cleanly.
	eng.mu.Lock()
	eng.seekWaitTimeout = 2 * time.Second
	eng.mu.Unlock()
	close(releaseTail)

	if err := eng.SeekMs(2000); err != nil {
		t.Fatalf("SeekMs after tail release failed: %v", err)
	}
	posMs, _, _ := eng.PositionMs()
	if posMs < 1900 {
		t.Fatalf("PositionMs after SeekMs(2000) = %d, want >= 1900", posMs)
	}
}

func TestPlayTrackWithGenTruncatedMP3NotCached(t *testing.T) {
	mp3Data := buildTestMP3(300) // ~7.8s MP3
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(mp3Data)
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	eng := NewEngine(0.5, nil)
	if err := eng.ConfigureCache(cacheDir, 64, nil); err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	// Fallback duration is 180s, actual MP3 is ~7.8s (< 180s - 15s) -> must NOT cache on EOF/Stop.
	gen := eng.PreparePlay(180000)
	if err := eng.PlayTrackWithGen(gen, 6002, "standard", 180000, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{URL: srv.URL + "/trial.mp3", Ext: "mp3", ActualQuality: "standard"}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGen failed: %v", err)
	}
	// Wait briefly for download EOF verification to complete, then Stop() -> Close().
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		eng.mu.Lock()
		pf := eng.streamFile
		eng.mu.Unlock()
		if pf != nil && pf.isEOF() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	eng.Stop()
	if st := eng.CacheStats(); st.Files != 0 {
		t.Fatalf("expected truncated MP3 not to be cached, got %+v", st)
	}
}

type blockingPCMTestStreamer struct {
	mu       sync.Mutex
	pos      int
	len      int
	pauseAt  int
	resumeCh chan struct{}
	stopCh   chan struct{}
}

func (s *blockingPCMTestStreamer) Stream(samples [][2]float64) (int, bool) {
	s.mu.Lock()
	pos := s.pos
	s.mu.Unlock()
	if pos >= s.pauseAt && s.pauseAt > 0 {
		select {
		case <-s.resumeCh:
		case <-s.stopCh:
			return 0, false
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pos >= s.len {
		return 0, false
	}
	n := len(samples)
	if s.pos+n > s.len {
		n = s.len - s.pos
	}
	for i := 0; i < n; i++ {
		samples[i] = [2]float64{0.25, -0.25}
	}
	s.pos += n
	return n, true
}
func (s *blockingPCMTestStreamer) Err() error { return nil }
func (s *blockingPCMTestStreamer) Len() int   { return s.len }
func (s *blockingPCMTestStreamer) Position() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pos
}
func (s *blockingPCMTestStreamer) Seek(p int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p < 0 || p > s.len {
		return errors.New("out of bounds")
	}
	s.pos = p
	return nil
}
func (s *blockingPCMTestStreamer) Close() error { return nil }

func TestAsyncPCMBufferRingReadAheadSpeakerSyncAndUnderrun(t *testing.T) {
	var endedCalled atomic.Int32
	eng := NewEngine(1.0, func() { endedCalled.Add(1) })
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	st := &blockingPCMTestStreamer{
		len:      44100 * 3,
		pauseAt:  44100, // pause upstream after 1s is decoded ahead
		resumeCh: make(chan struct{}),
		stopCh:   make(chan struct{}),
	}
	defer close(st.stopCh)

	fmt44 := beep.Format{SampleRate: 44100, NumChannels: 2, Precision: 2}
	gen := eng.PreparePlay(3000)
	if err := eng.startDecodedWithMeta(nil, gen, nil, nil, "", st, fmt44, 1.0, 3000); err != nil {
		t.Fatalf("startDecodedWithMeta failed: %v", err)
	}

	// Wait until async fillLoop decodes 1.0s ahead without speaker draining yet.
	deadline := time.Now().Add(2 * time.Second)
	for st.Position() < 44100 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if st.Position() < 44100 {
		t.Fatalf("expected fillLoop read-ahead >= 44100 frames, got %d", st.Position())
	}

	// PositionMs must still report ~0ms (synced to speaker output, not read-ahead cursor).
	posMs, _, playing := eng.PositionMs()
	if !playing || posMs != 0 {
		t.Fatalf("before drain: PositionMs=(%d, playing=%v), want (0, true)", posMs, playing)
	}

	// Drain 100ms (4410 frames) -> PositionMs advances to 100ms.
	n, ok := sink.drainFrames(4410)
	if !ok || n != 4410 {
		t.Fatalf("drainFrames(4410) = (%d, %v)", n, ok)
	}
	posMs, _, _ = eng.PositionMs()
	if posMs < 95 || posMs > 105 {
		t.Fatalf("after 100ms drain: posMs = %d, want ~100", posMs)
	}

	// Drain rest of buffered 1s + hit upstream stall -> underrun returns silence (ok=true) and does NOT end playback.
	sink.drainFrames(44100 - 4410)
	n, ok = sink.drainFrames(512)
	if !ok || n != 512 {
		t.Fatalf("underrun drainFrames = (%d, %v), want (512, true)", n, ok)
	}
	if endedCalled.Load() != 0 || !eng.IsPlaying() {
		t.Fatalf("underrun must not finish track prematurely: ended=%d playing=%v", endedCalled.Load(), eng.IsPlaying())
	}

	// Unblock upstream -> fillLoop completes remaining 2s and draining reaches natural EOF triggering onEnded once.
	close(st.resumeCh)
	deadline = time.Now().Add(2 * time.Second)
	for endedCalled.Load() == 0 && time.Now().Before(deadline) {
		sink.drainFrames(4096)
		time.Sleep(5 * time.Millisecond)
	}
	if endedCalled.Load() != 1 {
		t.Fatalf("expected onEnded to fire once after full drain, got %d", endedCalled.Load())
	}
}

func TestEnginePrefetchTrackAndDownloadComplete(t *testing.T) {
	wavFull := buildTestWAV(44100, 44100*2)
	slowStarted := make(chan struct{})
	slowCanceled := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow.wav" {
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wavFull[:4096])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			close(slowStarted)
			<-r.Context().Done()
			close(slowCanceled)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(wavFull)
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	eng := NewEngine(0.5, nil)
	if err := eng.ConfigureCache(cacheDir, 64, nil); err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	// Trigger prefetch of Track 5002 ("jymaster" -> ActualQuality "exhigh") on Track 5001 download completion.
	prefetchCalled := make(chan struct{}, 1)
	eng.SetOnDownloadComplete(func() {
		eng.PrefetchTrack(5002, "jymaster", 2000, func(_ context.Context) (protocol.ResolvedStream, error) {
			return protocol.ResolvedStream{
				URL:           srv.URL + "/t2.wav",
				Ext:           "wav",
				ActualQuality: "exhigh",
			}, nil
		})
		select {
		case prefetchCalled <- struct{}{}:
		default:
		}
	})

	gen1 := eng.PreparePlay(2000)
	if err := eng.PlayTrackWithGen(gen1, 5001, "exhigh", 2000, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{
			URL:           srv.URL + "/t1.wav",
			Ext:           "wav",
			ActualQuality: "exhigh",
		}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGen(5001) failed: %v", err)
	}

	select {
	case <-prefetchCalled:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SetOnDownloadComplete to trigger prefetch")
	}

	// Wait for prefetched Track 5002 to commit under ActualQuality ("exhigh") and tier fallback map.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := eng.cache.Lookup(5002, "exhigh"); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := eng.cache.Lookup(5002, "exhigh"); !ok {
		t.Fatal("expected Track 5002 to be cached via background prefetch")
	}
	if _, ok := eng.cache.Lookup(5002, "jymaster"); ok {
		t.Fatal("exact Lookup for downgraded tier must still return false")
	}
	if _, ok := eng.cache.LookupResolved(5002, "jymaster"); !ok {
		t.Fatal("expected LookupResolved(5002, jymaster) to hit prefetched cache")
	}

	// Switching to Track 5002 with quality "jymaster" must hit cache with 0 resolve() calls.
	eng.SetOnDownloadComplete(nil)
	var t2ResolveCalls atomic.Int32
	gen2 := eng.PreparePlay(2000)
	if err := eng.PlayTrackWithGen(gen2, 5002, "jymaster", 2000, func(_ context.Context) (protocol.ResolvedStream, error) {
		t2ResolveCalls.Add(1)
		return protocol.ResolvedStream{URL: srv.URL + "/t2.wav", Ext: "wav", ActualQuality: "exhigh"}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGen(5002) failed: %v", err)
	}
	if t2ResolveCalls.Load() != 0 {
		t.Fatalf("expected 0 API resolve calls for prefetched downgraded track, got %d", t2ResolveCalls.Load())
	}

	// Stopping foreground track and starting a slow prefetch must cancel immediately on PreparePlay.
	eng.Stop()
	eng.PrefetchTrack(5003, "lossless", 2000, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{URL: srv.URL + "/slow.wav", Ext: "wav", ActualQuality: "lossless"}, nil
	})
	select {
	case <-slowStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for slow prefetch request to start")
	}
	_ = eng.PreparePlay(2000)
	select {
	case <-slowCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected PreparePlay to cancel active slow prefetch immediately")
	}
}

func TestPreparePlayAtInitialSeekMs(t *testing.T) {
	mp3Data := buildTestMP3(300) // ~7.8s MP3
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(mp3Data)
	}))
	defer srv.Close()

	eng := NewEngine(0.5, nil)
	if err := eng.ConfigureCache(t.TempDir(), 64, nil); err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	gen := eng.PreparePlayAt(7800, 2500)
	if !eng.HasLoadedTrack() || !eng.IsPending() {
		t.Fatalf("expected HasLoadedTrack=true and IsPending=true after PreparePlayAt")
	}
	posPending, _, _ := eng.PositionMs()
	if posPending != 2500 {
		t.Fatalf("pending PositionMs() = %d, want 2500", posPending)
	}
	if err := eng.SeekMs(3000); err != nil {
		t.Fatalf("pending SeekMs(3000) failed: %v", err)
	}
	if err := eng.PlayTrackWithGen(gen, 7001, "standard", 7800, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{URL: srv.URL + "/resume.mp3", Ext: "mp3", ActualQuality: "standard"}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGen failed: %v", err)
	}

	posStarted, _, playing := eng.PositionMs()
	if !playing {
		t.Fatal("expected engine playing=true after PlayTrackWithGen")
	}
	if posStarted < 2900 || posStarted > 3400 {
		t.Fatalf("started PositionMs() = %d, want ~3000 without resetting to 0", posStarted)
	}
}

func maxAbsSample(samples [][2]float64) float64 {
	var m float64
	for _, s := range samples {
		if a := math.Abs(s[0]); a > m {
			m = a
		}
		if a := math.Abs(s[1]); a > m {
			m = a
		}
	}
	return m
}

func TestEngineLoudnessNormalizationLiveToggleAndSeek(t *testing.T) {
	// 2s stereo 0.5 amplitude 997 Hz WAV.
	wavData := buildSineWAV(44100, []struct {
		amp      float64
		freqHz   float64
		duration float64
	}{{amp: 0.5, freqHz: 997, duration: 2.0}})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(wavData)
	}))
	defer srv.Close()

	eng := NewEngine(1.0, nil)
	if err := eng.ConfigureCache(t.TempDir(), 64, nil); err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	if eng.LoudnessNormalization() {
		t.Fatal("expected default LoudnessNormalization() == false")
	}

	gen := eng.PreparePlay(2000)
	if err := eng.PlayTrackWithGen(gen, 8001, "exhigh", 2000, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{
			URL:           srv.URL + "/norm.wav",
			Ext:           "wav",
			ActualQuality: "exhigh",
			HasLoudness:   true,
			GainDB:        -6.0,
			Peak:          0.5,
		}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGen failed: %v", err)
	}

	// Stream loudness metadata should be persisted immediately.
	info, ok := eng.cache.GetLoudness(8001)
	if !ok || info.GainDB != -6.0 || info.Peak != 0.5 {
		t.Fatalf("GetLoudness(8001) = (%+v, %v), want (-6.0, 0.5, true)", info, ok)
	}

	eng.mu.Lock()
	origStreamer := eng.streamer
	origLoud := eng.loud
	eng.mu.Unlock()
	if origLoud == nil {
		t.Fatal("expected engine.loud to be initialized")
	}

	// Disabled: drains at ~0.5 peak without attenuation.
	s1, n1, ok1 := sink.drainSamples(1024)
	if !ok1 || n1 == 0 {
		t.Fatalf("drainSamples(disabled) = (%d, %v)", n1, ok1)
	}
	if p := maxAbsSample(s1); math.Abs(p-0.5) > 0.02 {
		t.Fatalf("disabled peak = %v, want ~0.5", p)
	}

	// Enable mid-song: live attenuation (~0.5 * 10^(-6/20) ~= 0.2506) without reopening stream.
	eng.SetLoudnessNormalization(true)
	if !eng.LoudnessNormalization() {
		t.Fatal("expected LoudnessNormalization() == true")
	}
	eng.mu.Lock()
	afterStreamer := eng.streamer
	eng.mu.Unlock()
	if afterStreamer != origStreamer || eng.gen.Load() != gen {
		t.Fatal("SetLoudnessNormalization reopened stream instead of updating live")
	}
	s2, n2, ok2 := sink.drainSamples(1024)
	if !ok2 || n2 == 0 {
		t.Fatalf("drainSamples(enabled) = (%d, %v)", n2, ok2)
	}
	wantAtten := 0.5 * math.Pow(10.0, -6.0/20.0)
	if p := maxAbsSample(s2); math.Abs(p-wantAtten) > 0.02 {
		t.Fatalf("enabled peak = %v, want ~%v", p, wantAtten)
	}

	// SeekMs preserves enabled state and track loudness gain.
	if err := eng.SeekMs(500); err != nil {
		t.Fatalf("SeekMs failed: %v", err)
	}
	s3, n3, ok3 := sink.drainSamples(1024)
	if !ok3 || n3 == 0 {
		t.Fatalf("drainSamples(after seek) = (%d, %v)", n3, ok3)
	}
	if p := maxAbsSample(s3); math.Abs(p-wantAtten) > 0.02 {
		t.Fatalf("post-seek enabled peak = %v, want ~%v", p, wantAtten)
	}

	// Disable mid-song: immediately restores ~0.5 peak.
	eng.SetLoudnessNormalization(false)
	s4, n4, ok4 := sink.drainSamples(1024)
	if !ok4 || n4 == 0 {
		t.Fatalf("drainSamples(re-disabled) = (%d, %v)", n4, ok4)
	}
	if p := maxAbsSample(s4); math.Abs(p-0.5) > 0.02 {
		t.Fatalf("re-disabled peak = %v, want ~0.5", p)
	}
}

func TestEngineLoudnessBackgroundAnalysisOnCachedDownloadAndPrefetch(t *testing.T) {
	// 1.2s -20 dBFS WAV (amp=0.1) -> analyzed gainDB ~ +6.0 dB, peak ~ 0.1.
	wavQuiet := buildSineWAV(44100, []struct {
		amp      float64
		freqHz   float64
		duration float64
	}{{amp: 0.1, freqHz: 997, duration: 1.2}})

	// 1.2s 0 dBFS WAV (amp=1.0) -> analyzed gainDB ~ -14.0 dB, peak ~ 1.0.
	wavLoud := buildSineWAV(44100, []struct {
		amp      float64
		freqHz   float64
		duration float64
	}{{amp: 1.0, freqHz: 997, duration: 1.2}})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		switch r.URL.Path {
		case "/quiet.wav":
			_, _ = w.Write(wavQuiet)
		default:
			_, _ = w.Write(wavLoud)
		}
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	eng := NewEngine(1.0, nil)
	if err := eng.ConfigureCache(cacheDir, 64, nil); err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()
	eng.SetLoudnessNormalization(true)

	// Case A: Pre-populate cached file WITHOUT loudness.json entry -> background analysis hot-updates e.loud and saves.
	f, d, stem, err := eng.cache.PrepareTemp(9001, "exhigh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(wavQuiet); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	cachedPath := filepath.Join(d, stem+".wav")
	eng.cache.CommitTemp(f.Name(), d, cachedPath)

	gen1 := eng.PreparePlay(1200)
	if err := eng.PlayTrackWithGen(gen1, 9001, "exhigh", 1200, func(_ context.Context) (protocol.ResolvedStream, error) {
		t.Fatal("resolve should not be called on cache hit")
		return protocol.ResolvedStream{}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGen(cached) failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := eng.cache.GetLoudness(9001); ok {
			eng.mu.Lock()
			l := eng.loud
			eng.mu.Unlock()
			if l != nil && math.Abs(l.LinearGain()-math.Pow(10.0, 6.0/20.0)) < 0.1 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	infoA, okA := eng.cache.GetLoudness(9001)
	if !okA || math.Abs(infoA.GainDB-6.0) > 0.3 {
		t.Fatalf("cached background GetLoudness(9001) = (%+v, %v), want gain ~+6.0", infoA, okA)
	}
	eng.mu.Lock()
	loudA := eng.loud
	eng.mu.Unlock()
	if loudA == nil || math.Abs(loudA.LinearGain()-math.Pow(10.0, 6.0/20.0)) > 0.1 {
		t.Fatalf("expected hot-updated linear gain ~1.995, got %v", loudA)
	}
	sA, nA, okSA := sink.drainSamples(2048)
	if !okSA || nA == 0 {
		t.Fatalf("drainSamples(cached hot-update) = (%d, %v)", nA, okSA)
	}
	wantBoosted := 0.1 * math.Pow(10.0, 6.0/20.0)
	if p := maxAbsSample(sA); math.Abs(p-wantBoosted) > 0.02 {
		t.Fatalf("hot-updated cached peak = %v, want ~%v", p, wantBoosted)
	}

	// Case B: Online progressive download with HasLoudness=false -> analyzes after download completes and hot-updates.
	gen2 := eng.PreparePlay(1200)
	if err := eng.PlayTrackWithGen(gen2, 9002, "exhigh", 1200, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{
			URL:           srv.URL + "/loud.wav",
			Ext:           "wav",
			ActualQuality: "exhigh",
			HasLoudness:   false,
		}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGen(online) failed: %v", err)
	}

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := eng.cache.GetLoudness(9002); ok {
			eng.mu.Lock()
			l := eng.loud
			eng.mu.Unlock()
			if l != nil && math.Abs(l.LinearGain()-math.Pow(10.0, -14.0/20.0)) < 0.05 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	infoB, okB := eng.cache.GetLoudness(9002)
	if !okB || math.Abs(infoB.GainDB-(-14.0)) > 0.3 {
		t.Fatalf("online post-download GetLoudness(9002) = (%+v, %v), want gain ~-14.0", infoB, okB)
	}
	eng.mu.Lock()
	loudB := eng.loud
	eng.mu.Unlock()
	if loudB == nil || math.Abs(loudB.LinearGain()-math.Pow(10.0, -14.0/20.0)) > 0.05 {
		t.Fatalf("expected hot-updated linear gain ~0.1995 for 9002, got %v", loudB)
	}

	// Case C: PrefetchTrack saves HasLoudness=true directly, and analyzes HasLoudness=false on completion.
	eng.Stop()
	eng.PrefetchTrack(9003, "exhigh", 1200, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{
			URL:           srv.URL + "/quiet.wav",
			Ext:           "wav",
			ActualQuality: "exhigh",
			HasLoudness:   true,
			GainDB:        -4.5,
			Peak:          0.88,
		}, nil
	})
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := eng.cache.Lookup(9003, "exhigh"); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	infoC1, okC1 := eng.cache.GetLoudness(9003)
	if !okC1 || infoC1.GainDB != -4.5 || infoC1.Peak != 0.88 {
		t.Fatalf("prefetch HasLoudness=true GetLoudness(9003) = (%+v, %v)", infoC1, okC1)
	}

	eng.PrefetchTrack(9004, "exhigh", 1200, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{
			URL:           srv.URL + "/quiet.wav",
			Ext:           "wav",
			ActualQuality: "exhigh",
			HasLoudness:   false,
		}, nil
	})
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := eng.cache.Lookup(9004, "exhigh"); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	infoC2, okC2 := eng.cache.GetLoudness(9004)
	if !okC2 || math.Abs(infoC2.GainDB-6.0) > 0.3 {
		t.Fatalf("prefetch HasLoudness=false analyzed GetLoudness(9004) = (%+v, %v), want ~+6.0", infoC2, okC2)
	}
}

func TestEngineLoudnessInstantEOFTinyStream(t *testing.T) {
	// 0.45s 0 dBFS WAV (~79.4 KB < 96 KB waitForBytes threshold) hits io.EOF before markHeaderConfigured.
	wavTiny := buildSineWAV(44100, []struct {
		amp      float64
		freqHz   float64
		duration float64
	}{{amp: 1.0, freqHz: 997, duration: 0.45}})
	if len(wavTiny) <= 4096 || len(wavTiny) >= 96*1024 {
		t.Fatalf("unexpected wavTiny size %d, want (4096, %d)", len(wavTiny), 96*1024)
	}

	// ~2.6s MP3 (~41.7 KB < 96 KB) with 180s fallbackDurationMs to verify deferred verifyCompleteDuration.
	mp3Tiny := buildTestMP3(100)
	if len(mp3Tiny) <= 4096 || len(mp3Tiny) >= 96*1024 {
		t.Fatalf("unexpected mp3Tiny size %d, want (4096, %d)", len(mp3Tiny), 96*1024)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tiny.wav":
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wavTiny)
		default:
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(mp3Tiny)
		}
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	eng := NewEngine(1.0, nil)
	if err := eng.ConfigureCache(cacheDir, 64, nil); err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()
	eng.SetLoudnessNormalization(true)

	dlDone := make(chan struct{}, 2)
	eng.SetOnDownloadComplete(func() {
		select {
		case dlDone <- struct{}{}:
		default:
		}
	})

	gen1 := eng.PreparePlay(450)
	if err := eng.PlayTrackWithGen(gen1, 9010, "exhigh", 450, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{
			URL:           srv.URL + "/tiny.wav",
			Ext:           "wav",
			ActualQuality: "exhigh",
			HasLoudness:   false,
		}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGen(tiny.wav) failed: %v", err)
	}

	select {
	case <-dlDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for onDownloadComplete on tiny stream")
	}

	wantGain := math.Pow(10.0, -14.0/20.0)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := eng.cache.GetLoudness(9010); ok {
			eng.mu.Lock()
			l := eng.loud
			eng.mu.Unlock()
			if l != nil && math.Abs(l.LinearGain()-wantGain) < 0.05 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	info, ok := eng.cache.GetLoudness(9010)
	if !ok || math.Abs(info.GainDB-(-14.0)) > 0.3 {
		t.Fatalf("tiny stream GetLoudness(9010) = (%+v, %v), want gain ~-14.0", info, ok)
	}
	eng.mu.Lock()
	loud := eng.loud
	eng.mu.Unlock()
	if loud == nil || math.Abs(loud.LinearGain()-wantGain) > 0.05 {
		t.Fatalf("expected hot-updated linear gain ~%v for tiny stream 9010, got %v", wantGain, loud)
	}
	samples, n, okDrain := sink.drainSamples(1024)
	if !okDrain || n == 0 {
		t.Fatalf("drainSamples(tiny.wav) = (%d, %v)", n, okDrain)
	}
	if p := maxAbsSample(samples); math.Abs(p-wantGain) > 0.03 {
		t.Fatalf("tiny stream attenuated peak = %v, want ~%v", p, wantGain)
	}

	eng.Stop()
	if _, ok := eng.cache.Lookup(9010, "exhigh"); !ok {
		t.Fatal("expected tiny stream 9010 to be committed to cache after Stop")
	}

	// Truncated < 96 KB MP3 must still fail deferred verifyCompleteDuration and skip cache commit/loudness save.
	gen2 := eng.PreparePlay(180000)
	if err := eng.PlayTrackWithGen(gen2, 9011, "standard", 180000, func(_ context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{
			URL:           srv.URL + "/tiny-truncated.mp3",
			Ext:           "mp3",
			ActualQuality: "standard",
			HasLoudness:   false,
		}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGen(tiny-truncated.mp3) failed: %v", err)
	}
	select {
	case <-dlDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for onDownloadComplete on tiny truncated mp3")
	}
	eng.Stop()
	if _, ok := eng.cache.Lookup(9011, "standard"); ok {
		t.Fatal("expected tiny truncated MP3 9011 not to be cached")
	}
	if infoTrunc, okTrunc := eng.cache.GetLoudness(9011); okTrunc {
		t.Fatalf("expected tiny truncated MP3 9011 not to persist loudness, got %+v", infoTrunc)
	}
}

func TestAndroidDynamicSampleRateAndFloat32Clamp(t *testing.T) {
	defer SetAndroidOutputSampleRate(48000)

	cases := []struct {
		in   int32
		want int32
	}{
		{0, 48000},
		{-100, 48000},
		{22050, 44100},
		{44100, 44100},
		{48000, 48000},
		{96000, 96000},
		{192000, 96000},
	}
	for _, tc := range cases {
		SetAndroidOutputSampleRate(int(tc.in))
		if got := androidOutputRateHz.Load(); got != tc.want {
			t.Fatalf("SetAndroidOutputSampleRate(%d) stored %d, want %d", tc.in, got, tc.want)
		}
	}

	// Verify asyncPCMBuffer scales PlayedMs and buffer sizing accurately at 48000 Hz vs 44100 Hz.
	src44k := beep.Silence(44100) // 1000ms at 44100 Hz
	buf48 := newAsyncPCMBufferAtRate(&seekableTestStreamer{s: src44k, total: 44100}, beep.Format{SampleRate: 44100, NumChannels: 2}, nil, 48000)
	defer buf48.StopLoop()
	if len(buf48.ring) != 48000*asyncPCMBufferSeconds {
		t.Fatalf("48k ring size = %d, want %d", len(buf48.ring), 48000*asyncPCMBufferSeconds)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		buf48.mu.Lock()
		ready := buf48.count >= 24000 || buf48.eof
		buf48.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	tmp := make([][2]float64, 4096) // 24000 frames = 500ms at 48000 Hz
	var gotTotal int
	for gotTotal < 24000 {
		need := 24000 - gotTotal
		if need > len(tmp) {
			need = len(tmp)
		}
		n, ok := buf48.Stream(tmp[:need])
		if !ok {
			t.Fatalf("buf48.Stream unexpected EOF at %d frames", gotTotal)
		}
		gotTotal += n
	}
	if ms := buf48.PlayedMs(); ms != 500 {
		t.Fatalf("buf48.PlayedMs() after 24000 frames at 48kHz = %d, want 500", ms)
	}

	// Verify float64 -> float32 clamping handles [-1, 1], out-of-range saturation, and NaN.
	inSamples := [][2]float64{
		{0.5, -0.25},
		{2.75, -3.5},
		{math.NaN(), math.Inf(1)},
	}
	outF32 := make([]float32, len(inSamples)*2)
	gotFrames := clampFloat64ToFloat32Stereo(inSamples, outF32)
	if gotFrames != 3 {
		t.Fatalf("clampFloat64ToFloat32Stereo frames = %d, want 3", gotFrames)
	}
	want := []float32{0.5, -0.25, 1.0, -1.0, 0.0, 1.0}
	for i, w := range want {
		if outF32[i] != w {
			t.Fatalf("outF32[%d] = %v, want %v", i, outF32[i], w)
		}
	}
}

type seekableTestStreamer struct {
	s     beep.Streamer
	pos   int
	total int
}

func (st *seekableTestStreamer) Stream(samples [][2]float64) (int, bool) {
	n, ok := st.s.Stream(samples)
	st.pos += n
	return n, ok
}
func (st *seekableTestStreamer) Err() error      { return st.s.Err() }
func (st *seekableTestStreamer) Len() int        { return st.total }
func (st *seekableTestStreamer) Position() int   { return st.pos }
func (st *seekableTestStreamer) Seek(p int) error { st.pos = p; return nil }
func (st *seekableTestStreamer) Close() error    { return nil }

func buildID3v2Tag(body []byte, version byte, footer bool) []byte {
	var flags byte
	if version == 4 && footer {
		flags = 0x10
	}
	sz := len(body)
	out := make([]byte, 0, 10+sz+10)
	out = append(out, 'I', 'D', '3', version, 0x00, flags,
		byte((sz>>21)&0x7F), byte((sz>>14)&0x7F), byte((sz>>7)&0x7F), byte(sz&0x7F))
	out = append(out, body...)
	if version == 4 && footer {
		out = append(out, '3', 'D', 'I', version, 0x00, flags,
			byte((sz>>21)&0x7F), byte((sz>>14)&0x7F), byte((sz>>7)&0x7F), byte(sz&0x7F))
	}
	return out
}

func buildTestFLAC(t *testing.T, sampleRate, numFrames int) []byte {
	t.Helper()
	const blockSize = 1024
	p := filepath.Join(t.TempDir(), "test.flac")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	info := &meta.StreamInfo{
		BlockSizeMin:  blockSize,
		BlockSizeMax:  blockSize,
		SampleRate:    uint32(sampleRate),
		NChannels:     2,
		BitsPerSample: 16,
	}
	enc, err := mewkizflac.NewEncoder(f, info)
	if err != nil {
		_ = f.Close()
		t.Fatalf("flac.NewEncoder failed: %v", err)
	}
	written := 0
	for written < numFrames {
		bs := blockSize
		if numFrames-written < bs {
			bs = numFrames - written
		}
		left := make([]int32, bs)
		right := make([]int32, bs)
		for i := 0; i < bs; i++ {
			v := int32(math.Sin(2*math.Pi*440*float64(written+i)/float64(sampleRate)) * 8000)
			left[i] = v
			right[i] = -v
		}
		fr := &frame.Frame{
			Header: frame.Header{
				HasFixedBlockSize: bs == blockSize,
				BlockSize:         uint16(bs),
				SampleRate:        uint32(sampleRate),
				Channels:          frame.ChannelsLR,
				BitsPerSample:     16,
			},
			Subframes: []*frame.Subframe{
				{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: left, NSamples: bs},
				{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: right, NSamples: bs},
			},
		}
		if err := enc.WriteFrame(fr); err != nil {
			_ = enc.Close()
			_ = f.Close()
			t.Fatalf("flac.WriteFrame failed: %v", err)
		}
		written += bs
	}
	if err := enc.Close(); err != nil {
		_ = f.Close()
		t.Fatalf("flac.Encoder.Close failed: %v", err)
	}
	_ = f.Close()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type blockingCloser struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (c *blockingCloser) Close() error {
	c.once.Do(func() { close(c.started) })
	<-c.release
	return nil
}

func TestPreparePlayAtAsyncNonBlockingAndSingleStreamExclusivity(t *testing.T) {
	eng := NewEngine(1.0, nil)
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	// Track 1 has a slow streamCloser; also leave an extra stale streamer in sink to verify Clear() before Play().
	bc := &blockingCloser{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	gen1 := eng.PreparePlay(5000)
	st1 := &non44100TestStreamer{len: 44100 * 2}
	if err := eng.startDecodedWithMeta(nil, gen1, bc, nil, "", st1, beep.Format{SampleRate: 44100, NumChannels: 2, Precision: 2}, 1.0, 5000); err != nil {
		t.Fatal(err)
	}

	// PreparePlayAtAsync for gen2 must return immediately without waiting for bc.Close().
	start := time.Now()
	gen2, cleanup2 := eng.PreparePlayAtAsync(5000, 0)
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("PreparePlayAtAsync blocked for %v, expected immediate return", elapsed)
	}
	cleanupDone := make(chan struct{})
	go func() {
		cleanup2()
		close(cleanupDone)
	}()
	select {
	case <-bc.started:
	case <-time.After(time.Second):
		t.Fatal("expected delayed cleanup2 to reach blockingCloser.Close()")
	}

	// Rapidly switch to gen3 and start playing Track 3 BEFORE gen1's cleanup finishes.
	gen3, cleanup3 := eng.PreparePlayAtAsync(5000, 0)
	cleanup3()
	// Inject a stale stream directly into sink to verify startDecodedWithLoudness enforces single-stream exclusivity.
	sink.Play(beep.Silence(44100))
	st3 := &non44100TestStreamer{len: 44100 * 2}
	if err := eng.startDecodedWithMeta(nil, gen3, nil, nil, "", st3, beep.Format{SampleRate: 44100, NumChannels: 2, Precision: 2}, 1.0, 5000); err != nil {
		t.Fatal(err)
	}

	// Release Track 1's blocked cleanup: must NOT wipe Track 3 from sink!
	close(bc.release)
	select {
	case <-cleanupDone:
	case <-time.After(time.Second):
		t.Fatal("cleanup2 did not finish after release")
	}

	// gen2 is stale and must be a no-op if PlayTrackWithGen runs late.
	if err := eng.PlayTrackWithGen(gen2, 123, "standard", 1000, func(context.Context) (protocol.ResolvedStream, error) {
		t.Fatal("stale gen2 resolve must not be invoked")
		return protocol.ResolvedStream{}, nil
	}); err != nil {
		t.Fatalf("stale gen2 PlayTrackWithGen returned err=%v", err)
	}

	sink.mu.Lock()
	mixerLen := sink.mixer.Len()
	sink.mu.Unlock()
	if mixerLen != 1 {
		t.Fatalf("expected exactly 1 active stream in sink (single-stream exclusivity), got %d", mixerLen)
	}
	n, ok := sink.drainFrames(512)
	if !ok || n != 512 {
		t.Fatalf("expected Track 3 to keep streaming after old cleanup completed, got (%d, %v)", n, ok)
	}
}

func TestAsyncPCMBufferEarlyPFCloseSetsEOFAndStoppedReturnsFalse(t *testing.T) {
	// 1. Closing pf early (without SignalStop) makes fillLoop exit and set b.eof = true instead of infinite silence.
	f, err := os.CreateTemp(t.TempDir(), "early-pf-*.tmp")
	if err != nil {
		t.Fatal(err)
	}
	pf := newProgressiveFileFromFile(f, 1024*1024)
	// Write a tiny amount (< asyncPCMMinAheadBytes = 48 KB) and leave !pf.eof.
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go pf.consumeWithCancel(ctx, cancel, pr)
	_, _ = pw.Write(make([]byte, 4096))
	if err := pf.waitForBytes(ctx, 4096); err != nil {
		t.Fatal(err)
	}

	src := &non44100TestStreamer{len: 44100 * 5}
	buf := newAsyncPCMBufferAtRate(src, beep.Format{SampleRate: 44100, NumChannels: 2}, pf, 44100)

	// Close pf early while fillLoop is waiting in pf.waitReadableOrStop -> fillLoop exits and sets eof=true!
	_ = pw.Close()
	cancel()
	_ = pf.Close()
	buf.WaitDone()

	samples := make([][2]float64, 512)
	drained := 0
	for i := 0; i < 1000; i++ {
		n, ok := buf.Stream(samples)
		if !ok {
			break
		}
		drained += n
		if i == 999 {
			t.Fatalf("asyncPCMBuffer streamed infinite silence instead of EOF after pf closed")
		}
	}
	if _, ok := buf.Stream(samples); ok {
		t.Fatalf("expected (0, false) at EOF after early pf close")
	}
	_ = drained

	// 2. SignalStop() sets b.stopped = true and Stream() must immediately return (0, false), never infinite silence.
	src2 := &non44100TestStreamer{len: 44100 * 5}
	buf2 := newAsyncPCMBufferAtRate(src2, beep.Format{SampleRate: 44100, NumChannels: 2}, nil, 44100)
	buf2.StopLoop()
	if n, ok := buf2.Stream(samples); ok || n != 0 {
		t.Fatalf("stopped asyncPCMBuffer.Stream() = (%d, %v), want (0, false)", n, ok)
	}

	// 3. SeekMs must not spuriously fire onEnded while stopping oldBuf.
	var endedCount atomic.Int32
	eng := NewEngine(1.0, func() { endedCount.Add(1) })
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	st := &non44100TestStreamer{len: 44100 * 5}
	gen := eng.PreparePlay(5000)
	if err := eng.startDecodedWithMeta(nil, gen, nil, nil, "", st, beep.Format{SampleRate: 44100, NumChannels: 2}, 1.0, 5000); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if err := eng.SeekMs(int64(i * 400)); err != nil {
			t.Fatal(err)
		}
		sink.drainFrames(256)
	}
	time.Sleep(30 * time.Millisecond)
	if endedCount.Load() != 0 {
		t.Fatalf("SeekMs triggered spurious onEnded=%d", endedCount.Load())
	}
}

func TestEngineNearEndFLACDecodeErrorTriggersOnEndedAndInvalidatesCache(t *testing.T) {
	// ~2.5s real FLAC with trailing corrupt bytes causing "flac: frame.Frame.parseHeader: invalid sync-code" at tail (>95% played).
	validFLAC := buildTestFLAC(t, 44100, 44100*2+22050)
	corruptTailFLAC := append(append([]byte(nil), validFLAC...), []byte("BAD_TAIL_SYNC_GARBAGE_BYTES_0123456789")...)

	cacheDir := t.TempDir()
	var endedCalled atomic.Int32
	var errCalled atomic.Int32
	eng := NewEngine(1.0, func() { endedCalled.Add(1) })
	eng.SetOnStreamError(func(err error) {
		if err != nil {
			errCalled.Add(1)
		}
	})
	if err := eng.ConfigureCache(cacheDir, 64, nil); err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	f, d, stem, err := eng.cache.PrepareTemp(4201, "hires")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(corruptTailFLAC); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	cachePath := filepath.Join(d, stem+".flac")
	eng.cache.CommitTemp(f.Name(), d, cachePath)

	gen := eng.PreparePlay(2500)
	if err := eng.PlayTrackWithGen(gen, 4201, "hires", 2500, func(context.Context) (protocol.ResolvedStream, error) {
		t.Fatal("resolve should not be called on cache hit")
		return protocol.ResolvedStream{}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGen(corruptTailFLAC) failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for endedCalled.Load() == 0 && errCalled.Load() == 0 && time.Now().Before(deadline) {
		sink.drainFrames(4096)
		time.Sleep(5 * time.Millisecond)
	}
	if endedCalled.Load() != 1 || errCalled.Load() != 0 {
		t.Fatalf("near-end FLAC decode error: ended=%d err=%d, want (1, 0)", endedCalled.Load(), errCalled.Load())
	}
	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Fatalf("expected tail-corrupted cache %q to be invalidated, err=%v", cachePath, err)
	}

	// Mid-track error (well before track end, accounting for async PCM buffer) must still trigger onStreamError, NOT onEnded.
	endedCalled.Store(0)
	errCalled.Store(0)
	gen2 := eng.PreparePlay(30000)
	midBroken := &non44100TestStreamer{len: 44100 * 30}
	if err := eng.startDecodedWithMeta(nil, gen2, nil, nil, "", midBroken, beep.Format{SampleRate: 44100, NumChannels: 2}, 1.0, 30000); err != nil {
		t.Fatal(err)
	}
	sink.drainFrames(44100 * 2) // 2s drained (+ up to 6s async buffer) / 30s
	midBroken.mu.Lock()
	midBroken.err = errors.New("mid-stream decode error")
	midBroken.mu.Unlock()
	deadline = time.Now().Add(2 * time.Second)
	for endedCalled.Load() == 0 && errCalled.Load() == 0 && time.Now().Before(deadline) {
		sink.drainFrames(4096)
		time.Sleep(5 * time.Millisecond)
	}
	if errCalled.Load() != 1 || endedCalled.Load() != 0 {
		t.Fatalf("mid-track decode error: ended=%d err=%d, want (0, 1)", endedCalled.Load(), errCalled.Load())
	}
}

func TestDetectAndDecodeDoubleID3v2FakeSyncMP3AndWrappedFLACM4AAndFallback(t *testing.T) {
	// 1. Double ID3v2 (including ID3v2.4 footer and UTF-16 BOM 0xFF 0xFE inside tag + leading 0xFF 0xFE / 0xFF 0xFF garbage) + valid MP3 frames.
	id3Tag1 := buildID3v2Tag(bytes.Repeat([]byte("ART"), 80), 3, false) // > 240 bytes
	id3Tag2 := buildID3v2Tag([]byte{0x01, 0xFF, 0xFE, 'T', 0, 'E', 0, 'S', 0, 'T', 0}, 4, true)
	junkPrefix := []byte{
		0x00, 0x00, 0xFF, 0xFE, 0x90, 0x00, // UTF-16 BOM (MPEG1 Layer I -> triggers "only layer3 (want 1; got 3)" in raw go-mp3!)
		0xFF, 0xFF, 0xFF, 0xFF, // invalid sync
		0xFF, 0xFB, 0x90, 0x00, 0x11, 0x22, // isolated false MP3 sync not followed by second frame at +417
	}
	mp3Body := buildTestMP3(300) // ~125 KB
	trickyMP3 := make([]byte, 0, len(id3Tag1)+len(id3Tag2)+len(junkPrefix)+len(mp3Body))
	trickyMP3 = append(trickyMP3, id3Tag1...)
	trickyMP3 = append(trickyMP3, id3Tag2...)
	trickyMP3 = append(trickyMP3, junkPrefix...)
	trickyMP3 = append(trickyMP3, mp3Body...)

	// Confirm seekable detection & decoding (and Seek!) succeed.
	if kind, _ := detectFormatFromSeeker(bytes.NewReader(trickyMP3), "mp3", ""); kind != "mp3" {
		t.Fatalf("detectFormatFromSeeker(trickyMP3) = %q, want mp3", kind)
	}
	decMP3, fmtMP3, err := decodeAudioReader("mp3", seekableBytesReadCloser{bytes.NewReader(trickyMP3)})
	if err != nil {
		t.Fatalf("decodeAudioReader(trickyMP3 seeker) failed: %v", err)
	}
	if fmtMP3.SampleRate != 44100 || decMP3.Len() <= 0 {
		t.Fatalf("unexpected decoded trickyMP3 format/len: %+v len=%d", fmtMP3, decMP3.Len())
	}
	if err := decMP3.Seek(decMP3.Len() / 2); err != nil {
		t.Fatalf("Seek on trickyMP3 failed: %v", err)
	}
	pcm := make([][2]float64, 512)
	if n, ok := decMP3.Stream(pcm); !ok || n == 0 || decMP3.Err() != nil {
		t.Fatalf("Stream after Seek on trickyMP3 failed: (%d, %v, err=%v)", n, ok, decMP3.Err())
	}
	_ = decMP3.Close()

	// Confirm non-seeker progressive decoding also succeeds on trickyMP3!
	decMP3Seq, fmtMP3Seq, err := decodeAudioReader("mp3", io.NopCloser(bytes.NewReader(trickyMP3)))
	if err != nil {
		t.Fatalf("decodeAudioReader(trickyMP3 non-seeker) failed: %v", err)
	}
	if fmtMP3Seq.SampleRate != 44100 {
		t.Fatalf("unexpected non-seeker trickyMP3 rate: %v", fmtMP3Seq.SampleRate)
	}
	if n, ok := decMP3Seq.Stream(pcm); !ok || n == 0 || decMP3Seq.Err() != nil {
		t.Fatalf("Stream on non-seeker trickyMP3 failed: (%d, %v, err=%v)", n, ok, decMP3Seq.Err())
	}
	_ = decMP3Seq.Close()

	// 2. Large (>64B) double ID3v2-wrapped FLAC with misleading .mp3 hint -> detects "flac", decodes & seeks cleanly!
	flacData := buildTestFLAC(t, 44100, 44100*2)
	wrappedFLAC := append(append(append([]byte(nil), id3Tag1...), id3Tag2...), flacData...)
	if kind, off := detectFormatFromSeeker(bytes.NewReader(wrappedFLAC), "mp3", "https://cdn.example.com/misleading.mp3"); kind != "flac" || off != int64(len(id3Tag1)+len(id3Tag2)) {
		t.Fatalf("detectFormatFromSeeker(wrappedFLAC) = (%q, %d), want (flac, %d)", kind, off, len(id3Tag1)+len(id3Tag2))
	}
	decFLAC, fmtFLAC, err := decodeAudioReader("flac", seekableBytesReadCloser{bytes.NewReader(wrappedFLAC)})
	if err != nil {
		t.Fatalf("decodeAudioReader(wrappedFLAC) failed: %v", err)
	}
	if fmtFLAC.SampleRate != 44100 || decFLAC.Len() != 44100*2 {
		t.Fatalf("unexpected wrappedFLAC format/len: %+v len=%d", fmtFLAC, decFLAC.Len())
	}
	if err := decFLAC.Seek(44100); err != nil {
		t.Fatalf("Seek on wrappedFLAC failed: %v", err)
	}
	if n, ok := decFLAC.Stream(pcm); !ok || n == 0 || decFLAC.Err() != nil {
		t.Fatalf("Stream after Seek on wrappedFLAC failed: (%d, %v, err=%v)", n, ok, decFLAC.Err())
	}
	_ = decFLAC.Close()

	flacPath := filepath.Join(t.TempDir(), "wrapped.mp3")
	if err := os.WriteFile(flacPath, wrappedFLAC, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, peak, ok := AnalyzeFileLoudness(flacPath, "mp3"); !ok || peak <= 0.05 {
		t.Fatalf("AnalyzeFileLoudness(wrappedFLAC) failed: ok=%v peak=%v", ok, peak)
	}

	// 3. Large (>64B) double ID3v2-wrapped M4A with misleading .mp3 hint -> detects "m4a", decodes & seeks cleanly!
	m4aData := buildTestM4A(t, 44100, 1.2)
	wrappedM4A := append(append(append([]byte(nil), id3Tag1...), id3Tag2...), m4aData...)
	if kind, off := detectFormatFromSeeker(bytes.NewReader(wrappedM4A), "mp3", "https://cdn.example.com/track.mp3"); kind != "m4a" || off != int64(len(id3Tag1)+len(id3Tag2)) {
		t.Fatalf("detectFormatFromSeeker(wrappedM4A) = (%q, %d), want (m4a, %d)", kind, off, len(id3Tag1)+len(id3Tag2))
	}
	decM4A, fmtM4A, err := decodeAudioReader("m4a", seekableBytesReadCloser{bytes.NewReader(wrappedM4A)})
	if err != nil {
		t.Fatalf("decodeAudioReader(wrappedM4A) failed: %v", err)
	}
	if fmtM4A.SampleRate != 44100 || decM4A.Len() <= 0 {
		t.Fatalf("unexpected wrappedM4A format/len: %+v len=%d", fmtM4A, decM4A.Len())
	}
	if err := decM4A.Seek(decM4A.Len() / 2); err != nil {
		t.Fatalf("Seek on wrappedM4A failed: %v", err)
	}
	if n, ok := decM4A.Stream(pcm); !ok || n == 0 || decM4A.Err() != nil {
		t.Fatalf("Stream after Seek on wrappedM4A failed: (%d, %v, err=%v)", n, ok, decM4A.Err())
	}
	_ = decM4A.Close()

	// 4. Online progressiveFile probe across large ID3v2 (> 96 KB) + PlayTrackWithGenAndFallback high-tier decode error -> falls back to "standard".
	bigTag := buildID3v2Tag(bytes.Repeat([]byte("Z"), 110*1024), 3, false)
	bigWrappedFLAC := append(append([]byte(nil), bigTag...), flacData...)
	badHiRes := append([]byte{0xFF, 0xFE, 0x90, 0x00}, bytes.Repeat([]byte("NOT_AUDIO_"), 12000)...)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big-id3.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(bigWrappedFLAC)
		case "/bad-hires.flac":
			w.Header().Set("Content-Type", "audio/flac")
			_, _ = w.Write(badHiRes)
		case "/good-std.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(trickyMP3)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	eng := NewEngine(1.0, nil)
	if err := eng.ConfigureCache(cacheDir, 64, nil); err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()
	defer eng.Close()

	// Online stream with >96 KB ID3v2 wrapping FLAC should be detected and played as FLAC (and cached as .flac).
	genBig := eng.PreparePlay(2000)
	if err := eng.PlayTrackWithGenAndFallback(genBig, 2150816664, "hires", 2000, func(_ context.Context, _ string) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{
			URL:           srv.URL + "/big-id3.mp3",
			Ext:           "mp3",
			ActualQuality: "hires",
		}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGenAndFallback(big-id3 wrapped FLAC) failed: %v", err)
	}
	if n, ok := sink.drainFrames(1024); !ok || n == 0 {
		t.Fatalf("expected audio frames from big-id3 wrapped FLAC, got (%d, %v)", n, ok)
	}
	eng.Stop()
	if cached, ok := eng.cache.Lookup(2150816664, "hires"); !ok || filepath.Ext(cached) != ".flac" {
		t.Fatalf("expected big-id3 wrapped FLAC cached with .flac ext, got (%q, %v)", cached, ok)
	}

	// Broken "hires" stream triggers automatic fallback to "standard" trickyMP3 and must NOT cache broken hires.
	var resolvedQuals []string
	genFB := eng.PreparePlay(3000)
	if err := eng.PlayTrackWithGenAndFallback(genFB, 2150816665, "hires", 3000, func(_ context.Context, q string) (protocol.ResolvedStream, error) {
		resolvedQuals = append(resolvedQuals, q)
		if q == "standard" {
			return protocol.ResolvedStream{
				URL:           srv.URL + "/good-std.mp3",
				Ext:           "mp3",
				ActualQuality: "standard",
			}, nil
		}
		return protocol.ResolvedStream{
			URL:           srv.URL + "/bad-hires.flac",
			Ext:           "flac",
			ActualQuality: "hires",
		}, nil
	}); err != nil {
		t.Fatalf("PlayTrackWithGenAndFallback(fallback to standard) failed: %v", err)
	}
	if len(resolvedQuals) != 2 || resolvedQuals[0] != "hires" || resolvedQuals[1] != "standard" {
		t.Fatalf("unexpected fallback quality sequence: %v", resolvedQuals)
	}
	if n, ok := sink.drainFrames(1024); !ok || n == 0 {
		t.Fatalf("expected audio frames from standard fallback, got (%d, %v)", n, ok)
	}
	if _, ok := eng.cache.Lookup(2150816665, "hires"); ok {
		t.Fatal("broken hires download must not be cached")
	}
}

func TestAsyncPCMBufferAdaptiveRebufferAndDiagnostics(t *testing.T) {
	const sr = beep.SampleRate(48000)
	b := &asyncPCMBuffer{
		outRate:           sr,
		rebufferFrames:    int(sr) / 8,
		rebufferMinFrames: int(sr) / 8,
		rebufferMaxFrames: int(sr) / 2,
		ring:              make([][2]float64, int(sr)),
	}
	b.cond = sync.NewCond(&b.mu)

	buf := make([][2]float64, 512)
	// Episode 1: underrun keeps initial 125ms target (6000 frames).
	b.Stream(buf)
	if b.consecutiveUnderruns != 1 || b.rebufferFrames != 6000 {
		t.Fatalf("ep1: consec=%d target=%d want (1, 6000)", b.consecutiveUnderruns, b.rebufferFrames)
	}
	// Refill to exit rebuffering, then drain to trigger episode 2 -> 250ms (12000).
	b.rebuffering = false
	b.count = 0
	b.Stream(buf)
	if b.consecutiveUnderruns != 2 || b.rebufferFrames != 12000 {
		t.Fatalf("ep2: consec=%d target=%d want (2, 12000)", b.consecutiveUnderruns, b.rebufferFrames)
	}
	// Episode 3 -> capped at 500ms (24000).
	b.rebuffering = false
	b.count = 0
	b.Stream(buf)
	if b.consecutiveUnderruns != 3 || b.rebufferFrames != 24000 {
		t.Fatalf("ep3: consec=%d target=%d want (3, 24000)", b.consecutiveUnderruns, b.rebufferFrames)
	}
	// Episode 4 stays capped at 500ms (24000).
	b.rebuffering = false
	b.count = 0
	b.Stream(buf)
	if b.rebufferFrames != 24000 {
		t.Fatalf("ep4: target=%d want 24000", b.rebufferFrames)
	}
	// Sustained 5s healthy delivery resets target back to 125ms (6000).
	b.rebuffering = false
	b.healthyFrames = int64(sr)*5 - int64(len(buf))
	b.count = len(buf)
	b.Stream(buf)
	if b.consecutiveUnderruns != 0 || b.rebufferFrames != 6000 {
		t.Fatalf("after healthy 5s: consec=%d target=%d want (0, 6000)", b.consecutiveUnderruns, b.rebufferFrames)
	}
}
