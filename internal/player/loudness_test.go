package player

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func buildSineWAV(sampleRate int, segments []struct {
	amp      float64
	freqHz   float64
	duration float64
}) []byte {
	const channels = 2
	const bitsPerSample = 16
	blockAlign := channels * bitsPerSample / 8

	var totalFrames int
	for _, seg := range segments {
		totalFrames += int(math.Round(seg.duration * float64(sampleRate)))
	}
	dataSize := totalFrames * blockAlign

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

	frameIdx := 0
	for _, seg := range segments {
		nFrames := int(math.Round(seg.duration * float64(sampleRate)))
		for i := 0; i < nFrames; i++ {
			t := float64(frameIdx) / float64(sampleRate)
			v := seg.amp * math.Sin(2*math.Pi*seg.freqHz*t)
			if v > 1 {
				v = 1
			} else if v < -1 {
				v = -1
			}
			s := int16(math.Round(v * 32767.0))
			_ = binary.Write(&buf, binary.LittleEndian, s)
			_ = binary.Write(&buf, binary.LittleEndian, s)
			frameIdx++
		}
	}
	return buf.Bytes()
}

type sliceStreamer struct {
	samples [][2]float64
	pos     int
}

func (s *sliceStreamer) Stream(out [][2]float64) (int, bool) {
	if s.pos >= len(s.samples) {
		return 0, false
	}
	n := len(out)
	if s.pos+n > len(s.samples) {
		n = len(s.samples) - s.pos
	}
	copy(out[:n], s.samples[s.pos:s.pos+n])
	s.pos += n
	return n, true
}

func (s *sliceStreamer) Err() error { return nil }

func TestComputeClampedLinearGain(t *testing.T) {
	// Gain clamps to [-24, +6] dB.
	if g := computeClampedLinearGain(-40.0, 0); math.Abs(g-math.Pow(10, -24.0/20.0)) > 1e-9 {
		t.Fatalf("min clamp gain = %v, want -24 dB", g)
	}
	if g := computeClampedLinearGain(20.0, 0); math.Abs(g-math.Pow(10, 6.0/20.0)) > 1e-9 {
		t.Fatalf("max clamp gain = %v, want +6 dB", g)
	}

	// Peak ceiling clamps g so g*peak <= 0.98.
	g := computeClampedLinearGain(6.0, 0.8) // 1.995 * 0.8 = 1.596 > 0.98
	want := 0.98 / 0.8
	if math.Abs(g-want) > 1e-9 {
		t.Fatalf("peak-clamped gain = %v, want %v", g, want)
	}

	// NaN/Inf fall back safely to unity.
	if g := computeClampedLinearGain(math.NaN(), 0.5); g != 1.0 {
		t.Fatalf("NaN gain = %v, want 1.0", g)
	}
	if g := computeClampedLinearGain(math.Inf(1), 0.5); g != 1.0 {
		t.Fatalf("Inf gain = %v, want 1.0", g)
	}
}

func TestLoudnessStreamerPassThroughGainAndSoftLimiter(t *testing.T) {
	in := [][2]float64{
		{0.10, -0.10},
		{0.50, -0.50},
		{0.95, -0.95},
		{1.00, -1.00},
	}

	// Disabled: passes samples verbatim even when gain is set.
	ls := newLoudnessStreamer(&sliceStreamer{samples: append([][2]float64(nil), in...)}, false)
	ls.SetGain(-6.0, 1.0)
	out := make([][2]float64, len(in))
	n, ok := ls.Stream(out)
	if !ok || n != len(in) {
		t.Fatalf("disabled Stream = (%d, %v)", n, ok)
	}
	for i := range in {
		if out[i] != in[i] {
			t.Fatalf("disabled sample[%d] = %v, want %v", i, out[i], in[i])
		}
	}

	// Enabled with near-unity gain (|g-1| <= 1e-4): exact pass-through.
	lsUnity := newLoudnessStreamer(&sliceStreamer{samples: append([][2]float64(nil), in...)}, true)
	lsUnity.SetGain(0.0005, 0.5)
	n, ok = lsUnity.Stream(out)
	if !ok || n != len(in) || out[1] != in[1] {
		t.Fatalf("near-unity Stream modified sample: %v vs %v", out[1], in[1])
	}

	// Enabled with +6 dB gain and peak=0 -> soft-knee limiter keeps output strictly within ±0.99.
	// Gain = 10^(6/20) ~= 1.9952623.
	// 0.10 * g ~= 0.1995 (below 0.95 knee -> linear).
	// 0.50 * g ~= 0.9976 (above 0.95 knee -> soft limited < 0.99).
	// 1.00 * g ~= 1.9953 (heavily driven -> still <= 0.99).
	lsHot := newLoudnessStreamer(&sliceStreamer{samples: append([][2]float64(nil), in...)}, true)
	lsHot.SetGain(6.0, 0) // peak=0 skips peak clamp to exercise soft-knee limiter
	n, ok = lsHot.Stream(out)
	if !ok || n != len(in) {
		t.Fatalf("hot Stream = (%d, %v)", n, ok)
	}
	g6 := math.Pow(10.0, 6.0/20.0)
	if math.Abs(out[0][0]-0.10*g6) > 1e-9 || math.Abs(out[0][1]+0.10*g6) > 1e-9 {
		t.Fatalf("below-knee sample[0] = %v, want (%v, %v)", out[0], 0.10*g6, -0.10*g6)
	}
	for i := 1; i < n; i++ {
		if out[i][0] <= 0.95 || out[i][0] > 0.99 {
			t.Fatalf("positive sample[%d] = %v out of (0.95, 0.99]", i, out[i][0])
		}
		if out[i][1] >= -0.95 || out[i][1] < -0.99 {
			t.Fatalf("negative sample[%d] = %v out of [-0.99, -0.95)", i, out[i][1])
		}
	}
}

func TestLoudnessStreamerConcurrentUpdates(t *testing.T) {
	frames := make([][2]float64, 4096)
	for i := range frames {
		frames[i] = [2]float64{0.3, -0.3}
	}
	src := &non44100TestStreamer{len: 44100 * 5}
	ls := newLoudnessStreamer(src, true)
	ls.SetGain(-3.0, 0.8)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := make([][2]float64, 256)
		for i := 0; i < 200; i++ {
			ls.Stream(buf)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			ls.SetEnabled(i%2 == 0)
			ls.SetGain(float64(i%10)-5.0, 0.9)
		}
	}()
	wg.Wait()
}

func TestAnalyzeFileLoudnessBS1770(t *testing.T) {
	dir := t.TempDir()

	// 1. 48 kHz 0 dBFS 997 Hz stereo sine -> ~0.0 LUFS => gainDB ~ -14.0 dB, peak ~ 1.0.
	wav48 := buildSineWAV(48000, []struct {
		amp      float64
		freqHz   float64
		duration float64
	}{{amp: 1.0, freqHz: 997, duration: 1.2}})
	p48 := filepath.Join(dir, "sine48.wav")
	if err := os.WriteFile(p48, wav48, 0o644); err != nil {
		t.Fatal(err)
	}
	gain48, peak48, ok := AnalyzeFileLoudness(p48, "wav")
	if !ok {
		t.Fatal("AnalyzeFileLoudness(48kHz) returned ok=false")
	}
	if math.Abs(gain48-(-14.0)) > 0.25 {
		t.Fatalf("48kHz 0dBFS gainDB = %v, want ~-14.0", gain48)
	}
	if math.Abs(peak48-1.0) > 0.01 {
		t.Fatalf("48kHz 0dBFS peak = %v, want ~1.0", peak48)
	}

	// 2. 44.1 kHz -20 dBFS (amp=0.1) 997 Hz stereo sine -> ~-20.0 LUFS => gainDB ~ +6.0 dB, peak ~ 0.1.
	wav44 := buildSineWAV(44100, []struct {
		amp      float64
		freqHz   float64
		duration float64
	}{{amp: 0.1, freqHz: 997, duration: 1.2}})
	p44 := filepath.Join(dir, "sine44.wav")
	if err := os.WriteFile(p44, wav44, 0o644); err != nil {
		t.Fatal(err)
	}
	gain44, peak44, ok := AnalyzeFileLoudness(p44, ".WAV")
	if !ok {
		t.Fatal("AnalyzeFileLoudness(44.1kHz) returned ok=false")
	}
	if math.Abs(gain44-6.0) > 0.25 {
		t.Fatalf("44.1kHz -20dBFS gainDB = %v, want ~+6.0", gain44)
	}
	if math.Abs(peak44-0.1) > 0.005 {
		t.Fatalf("44.1kHz -20dBFS peak = %v, want ~0.1", peak44)
	}

	// 3. Resampled path: 22.05 kHz -14 dBFS (amp=10^(-14/20) ~= 0.199526) -> gainDB ~ 0.0 dB.
	amp14 := math.Pow(10.0, -14.0/20.0)
	wav22 := buildSineWAV(22050, []struct {
		amp      float64
		freqHz   float64
		duration float64
	}{{amp: amp14, freqHz: 997, duration: 1.2}})
	p22 := filepath.Join(dir, "sine22.wav")
	if err := os.WriteFile(p22, wav22, 0o644); err != nil {
		t.Fatal(err)
	}
	gain22, peak22, ok := AnalyzeFileLoudness(p22, "")
	if !ok {
		t.Fatal("AnalyzeFileLoudness(22.05kHz) returned ok=false")
	}
	if math.Abs(gain22) > 0.35 {
		t.Fatalf("22.05kHz -14dBFS gainDB = %v, want ~0.0", gain22)
	}
	if math.Abs(peak22-amp14) > 0.01 {
		t.Fatalf("22.05kHz -14dBFS peak = %v, want ~%v", peak22, amp14)
	}

	// 4. Relative + absolute gating: 4.0s at -14 dBFS + 6.0s silence + 6.0s at -35 dBFS.
	// Both silence (-70 gate) and -35 LUFS (-10 relative gate) must be gated out, keeping gainDB ~ 0.0 dB
	// (ungated average across 16s would be ~ +6.0 dB).
	wavGated := buildSineWAV(48000, []struct {
		amp      float64
		freqHz   float64
		duration float64
	}{
		{amp: amp14, freqHz: 997, duration: 4.0},
		{amp: 0.0, freqHz: 997, duration: 6.0},
		{amp: math.Pow(10.0, -35.0/20.0), freqHz: 997, duration: 6.0},
	})
	pGated := filepath.Join(dir, "gated.wav")
	if err := os.WriteFile(pGated, wavGated, 0o644); err != nil {
		t.Fatal(err)
	}
	gainGated, _, ok := AnalyzeFileLoudness(pGated, "wav")
	if !ok {
		t.Fatal("AnalyzeFileLoudness(gated) returned ok=false")
	}
	if math.Abs(gainGated) > 0.25 {
		t.Fatalf("gated gainDB = %v, want ~0.0 (silence and -35 LUFS segments should be gated out)", gainGated)
	}

	// 5. Pure digital silence returns ok=false (both WAV and zero-frame MP3).
	wavSilence := buildSineWAV(44100, []struct {
		amp      float64
		freqHz   float64
		duration float64
	}{{amp: 0, freqHz: 997, duration: 1.0}})
	pSil := filepath.Join(dir, "silence.wav")
	if err := os.WriteFile(pSil, wavSilence, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := AnalyzeFileLoudness(pSil, "wav"); ok {
		t.Fatal("expected digital silence WAV to return ok=false")
	}

	pMP3Sil := filepath.Join(dir, "silence.mp3")
	if err := os.WriteFile(pMP3Sil, buildTestMP3(60), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := AnalyzeFileLoudness(pMP3Sil, "mp3"); ok {
		t.Fatal("expected zero-PCM MP3 to return ok=false")
	}

	// 6. Missing or corrupt file returns ok=false cleanly.
	if _, _, ok := AnalyzeFileLoudness(filepath.Join(dir, "missing.wav"), "wav"); ok {
		t.Fatal("expected missing file to return ok=false")
	}
	pBad := filepath.Join(dir, "bad.flac")
	if err := os.WriteFile(pBad, []byte("not-a-flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := AnalyzeFileLoudness(pBad, "flac"); ok {
		t.Fatal("expected corrupt flac to return ok=false")
	}
}

func TestAnalyzeStreamerLoudnessPacingAndCancel(t *testing.T) {
	origInterval, origSleep := loudnessPaceInterval, loudnessPaceSleep
	loudnessPaceInterval = time.Nanosecond
	loudnessPaceSleep = time.Millisecond
	t.Cleanup(func() {
		loudnessPaceInterval = origInterval
		loudnessPaceSleep = origSleep
	})

	// 1. Pacing must preserve accurate LUFS/peak results.
	amp := math.Pow(10.0, -14.0/20.0)
	samples := make([][2]float64, 48000)
	for i := range samples {
		v := amp * math.Sin(2*math.Pi*997*float64(i)/48000.0)
		samples[i] = [2]float64{v, v}
	}
	gainDB, peak, ok := analyzeStreamerLoudnessCtx(context.Background(), &sliceStreamer{samples: samples}, 48000)
	if !ok {
		t.Fatal("expected paced loudness analysis to succeed")
	}
	if math.Abs(gainDB) > 0.25 || math.Abs(peak-amp) > 0.01 {
		t.Fatalf("paced result drifted: gainDB=%v peak=%v (want ~0, ~%v)", gainDB, peak, amp)
	}

	// 2. Context cancellation during pacing aborts promptly.
	loudnessPaceSleep = 200 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	longSamples := make([][2]float64, 48000*4)
	start := time.Now()
	_, _, ok = analyzeStreamerLoudnessCtx(ctx, &sliceStreamer{samples: longSamples}, 48000)
	if ok {
		t.Fatal("expected canceled paced loudness analysis to return ok=false")
	}
	if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
		t.Fatalf("cancellation during pacing took too long: %v", elapsed)
	}
}
