package player

import (
	"context"
	"io"
	"math"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gopxl/beep/v2"
)

var (
	loudnessPaceInterval = 8 * time.Millisecond
	loudnessPaceSleep    = 4 * time.Millisecond
)

const (
	loudnessTargetLUFS = -14.0
	loudnessMinGainDB  = -24.0
	loudnessMaxGainDB  = 6.0
	loudnessPeakCeil   = 0.98
	limiterKneeThresh  = 0.95
	limiterKneeRange   = 0.04
	absGateLUFS        = -70.0
	relGateOffsetLU    = -10.0
)

// computeClampedLinearGain converts loudness target gain (dB) and sample peak
// into a safe linear multiplier clamped to [-24, +6] dB and <= 0.98/peak.
func computeClampedLinearGain(gainDB, peak float64) float64 {
	if math.IsNaN(gainDB) || math.IsInf(gainDB, 0) {
		return 1.0
	}
	if gainDB < loudnessMinGainDB {
		gainDB = loudnessMinGainDB
	} else if gainDB > loudnessMaxGainDB {
		gainDB = loudnessMaxGainDB
	}
	g := math.Pow(10.0, gainDB/20.0)
	if !math.IsNaN(peak) && !math.IsInf(peak, 0) && peak > 0 && g*peak > loudnessPeakCeil {
		g = loudnessPeakCeil / peak
	}
	if math.IsNaN(g) || math.IsInf(g, 0) || g <= 0 {
		return 1.0
	}
	return g
}

func softLimitSample(x float64) float64 {
	if x > limiterKneeThresh {
		return limiterKneeThresh + limiterKneeRange*math.Tanh((x-limiterKneeThresh)/limiterKneeRange)
	}
	if x < -limiterKneeThresh {
		return -(limiterKneeThresh + limiterKneeRange*math.Tanh((-x-limiterKneeThresh)/limiterKneeRange))
	}
	return x
}

// loudnessStreamer wraps a beep.Streamer to apply atomic loudness normalization
// gain with a soft-knee limiter above 0.95 so output stays within ±0.99.
type loudnessStreamer struct {
	src            beep.Streamer
	enabled        atomic.Bool
	linearGainBits atomic.Uint64
}

func newLoudnessStreamer(src beep.Streamer, enabled bool) *loudnessStreamer {
	l := &loudnessStreamer{src: src}
	l.enabled.Store(enabled)
	l.linearGainBits.Store(math.Float64bits(1.0))
	return l
}

func (l *loudnessStreamer) SetEnabled(enabled bool) {
	l.enabled.Store(enabled)
}

func (l *loudnessStreamer) Enabled() bool {
	return l.enabled.Load()
}

func (l *loudnessStreamer) SetGain(gainDB, peak float64) {
	l.linearGainBits.Store(math.Float64bits(computeClampedLinearGain(gainDB, peak)))
}

func (l *loudnessStreamer) ResetGain() {
	l.linearGainBits.Store(math.Float64bits(1.0))
}

func (l *loudnessStreamer) LinearGain() float64 {
	return math.Float64frombits(l.linearGainBits.Load())
}

func (l *loudnessStreamer) Stream(samples [][2]float64) (int, bool) {
	n, ok := l.src.Stream(samples)
	if n <= 0 || !l.enabled.Load() {
		return n, ok
	}
	g := math.Float64frombits(l.linearGainBits.Load())
	if math.Abs(g-1.0) <= 1e-4 {
		return n, ok
	}
	for i := 0; i < n; i++ {
		samples[i][0] = softLimitSample(samples[i][0] * g)
		samples[i][1] = softLimitSample(samples[i][1] * g)
	}
	return n, ok
}

func (l *loudnessStreamer) Err() error {
	return l.src.Err()
}

type biquadCoeffs struct {
	b0, b1, b2 float64
	a1, a2     float64
}

type biquadState struct {
	z1, z2 float64
}

func (s *biquadState) process(x float64, c biquadCoeffs) float64 {
	y := c.b0*x + s.z1
	s.z1 = c.b1*x - c.a1*y + s.z2
	s.z2 = c.b2*x - c.a2*y
	return y
}

// kWeightingCoeffs computes ITU-R BS.1770-4 Stage 1 (pre-filter shelf) and
// Stage 2 (RLB high-pass) biquad coefficients for sampleRate Hz.
func kWeightingCoeffs(sampleRate int) (pre, rlb biquadCoeffs) {
	fs := float64(sampleRate)

	// Stage 1: acoustic head-effect high-shelf.
	const (
		f0Pre = 1681.974450955533
		gPre  = 3.999843853973347
		qPre  = 0.7071752369554196
	)
	k1 := math.Tan(math.Pi * f0Pre / fs)
	vh := math.Pow(10.0, gPre/20.0)
	vb := math.Pow(vh, 0.4996667741545416)
	a0Pre := 1.0 + k1/qPre + k1*k1
	pre = biquadCoeffs{
		b0: (vh + vb*k1/qPre + k1*k1) / a0Pre,
		b1: 2.0 * (k1*k1 - vh) / a0Pre,
		b2: (vh - vb*k1/qPre + k1*k1) / a0Pre,
		a1: 2.0 * (k1*k1 - 1.0) / a0Pre,
		a2: (1.0 - k1/qPre + k1*k1) / a0Pre,
	}

	// Stage 2: RLB high-pass.
	const (
		f0RLB = 38.13547087602444
		qRLB  = 0.5003270373238773
	)
	k2 := math.Tan(math.Pi * f0RLB / fs)
	a0RLB := 1.0 + k2/qRLB + k2*k2
	rlb = biquadCoeffs{
		b0: 1.0,
		b1: -2.0,
		b2: 1.0,
		a1: 2.0 * (k2*k2 - 1.0) / a0RLB,
		a2: (1.0 - k2/qRLB + k2*k2) / a0RLB,
	}
	return pre, rlb
}

type peakTrackStreamer struct {
	src  beep.Streamer
	peak float64
}

func (p *peakTrackStreamer) Stream(samples [][2]float64) (int, bool) {
	n, ok := p.src.Stream(samples)
	for i := 0; i < n; i++ {
		if a := math.Abs(samples[i][0]); a > p.peak {
			p.peak = a
		}
		if a := math.Abs(samples[i][1]); a > p.peak {
			p.peak = a
		}
	}
	return n, ok
}

func (p *peakTrackStreamer) Err() error {
	return p.src.Err()
}

// AnalyzeFileLoudness decodes an audio file (mp3/flac/ogg/wav) in pure Go and measures
// integrated loudness per ITU-R BS.1770-4 (-14.0 LUFS target) and linear sample peak.
func AnalyzeFileLoudness(path, ext string) (gainDB, peak float64, ok bool) {
	return analyzeFileLoudnessCtx(context.Background(), path, ext)
}

func analyzeFileLoudnessCtx(ctx context.Context, path, ext string) (gainDB, peak float64, ok bool) {
	if strings.TrimSpace(path) == "" {
		return 0, 0, false
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()

	hint := strings.TrimPrefix(strings.TrimSpace(ext), ".")
	formatKind, _ := detectFormatFromSeeker(f, hint, path)

	gainDB, peak, _, ok = analyzeReaderLoudnessCtx(ctx, f, formatKind)
	return gainDB, peak, ok
}

func analyzeReaderLoudnessCtx(ctx context.Context, r io.ReadCloser, formatKind string) (gainDB, peak float64, durMs int64, ok bool) {
	decoded, format, err := decodeAudioReader(formatKind, r)
	if err != nil {
		return 0, 0, 0, false
	}
	defer decoded.Close()

	if format.SampleRate > 0 && decoded.Len() > 0 {
		durMs = format.SampleRate.D(decoded.Len()).Milliseconds()
	}
	gainDB, peak, ok = analyzeStreamerLoudnessCtx(ctx, decoded, format.SampleRate)
	if err := decoded.Err(); err != nil {
		return 0, 0, durMs, false
	}
	return gainDB, peak, durMs, ok
}

func analyzeStreamerLoudnessCtx(ctx context.Context, decoded beep.Streamer, sr beep.SampleRate) (gainDB, peak float64, ok bool) {
	if decoded == nil || sr <= 0 {
		return 0, 0, false
	}

	var (
		src         beep.Streamer = decoded
		peakTracker *peakTrackStreamer
		fs          = int(sr)
	)
	if sr != 44100 && sr != 48000 {
		peakTracker = &peakTrackStreamer{src: decoded}
		src = beep.Resample(4, sr, outputSampleRate, peakTracker)
		fs = int(outputSampleRate)
	}

	stepFrames := fs / 10
	if stepFrames <= 0 {
		return 0, 0, false
	}
	blockFrames := 4 * stepFrames

	pre, rlb := kWeightingCoeffs(fs)
	var l1, l2, r1, r2 biquadState

	buf := make([][2]float64, 4096)
	var (
		subBlocks    []float64
		curStepSum   float64
		curStepCount int
		totalSum     float64
		totalFrames  int
	)

	sliceStart := time.Now()
	for {
		if ctx != nil && ctx.Err() != nil {
			return 0, 0, false
		}
		n, streamOK := src.Stream(buf)
		for i := 0; i < n; i++ {
			sl, srSample := buf[i][0], buf[i][1]
			if peakTracker == nil {
				if al := math.Abs(sl); al > peak {
					peak = al
				}
				if ar := math.Abs(srSample); ar > peak {
					peak = ar
				}
			}
			yl := l2.process(l1.process(sl, pre), rlb)
			yr := r2.process(r1.process(srSample, pre), rlb)
			p := yl*yl + yr*yr
			curStepSum += p
			totalSum += p
			curStepCount++
			totalFrames++
			if curStepCount == stepFrames {
				subBlocks = append(subBlocks, curStepSum)
				curStepSum = 0
				curStepCount = 0
			}
		}
		if !streamOK {
			break
		}
		if loudnessPaceInterval > 0 && time.Since(sliceStart) >= loudnessPaceInterval {
			if loudnessPaceSleep > 0 {
				t := time.NewTimer(loudnessPaceSleep)
				if ctx != nil {
					select {
					case <-ctx.Done():
						if !t.Stop() {
							<-t.C
						}
						return 0, 0, false
					case <-t.C:
					}
				} else {
					<-t.C
				}
			} else {
				runtime.Gosched()
			}
			sliceStart = time.Now()
		}
	}

	if ctx != nil && ctx.Err() != nil {
		return 0, 0, false
	}
	if peakTracker != nil {
		peak = peakTracker.peak
	}
	if err := decoded.Err(); err != nil || totalFrames == 0 {
		return 0, 0, false
	}

	var blocks []float64
	if len(subBlocks) >= 4 {
		blocks = make([]float64, 0, len(subBlocks)-3)
		invBlock := 1.0 / float64(blockFrames)
		for i := 0; i <= len(subBlocks)-4; i++ {
			z := (subBlocks[i] + subBlocks[i+1] + subBlocks[i+2] + subBlocks[i+3]) * invBlock
			blocks = append(blocks, z)
		}
	} else {
		blocks = []float64{totalSum / float64(totalFrames)}
	}

	// Gate 1: absolute threshold -70.0 LUFS.
	var absGated []float64
	var absSum float64
	for _, z := range blocks {
		if z <= 0 {
			continue
		}
		if -0.691+10.0*math.Log10(z) > absGateLUFS {
			absGated = append(absGated, z)
			absSum += z
		}
	}
	if len(absGated) == 0 {
		return 0, peak, false
	}

	// Gate 2: relative threshold (-10.0 LU below absolute-gated average).
	meanZ1 := absSum / float64(len(absGated))
	relThreshLUFS := -0.691 + 10.0*math.Log10(meanZ1) + relGateOffsetLU

	var relSum float64
	var relCount int
	for _, z := range absGated {
		if -0.691+10.0*math.Log10(z) > relThreshLUFS {
			relSum += z
			relCount++
		}
	}
	if relCount == 0 {
		return 0, peak, false
	}

	meanZ2 := relSum / float64(relCount)
	lufs := -0.691 + 10.0*math.Log10(meanZ2)
	if math.IsNaN(lufs) || math.IsInf(lufs, 0) {
		return 0, peak, false
	}
	gainDB = loudnessTargetLUFS - lufs
	if math.IsNaN(gainDB) || math.IsInf(gainDB, 0) {
		return 0, peak, false
	}
	return gainDB, peak, true
}
