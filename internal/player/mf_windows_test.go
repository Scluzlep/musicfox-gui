//go:build windows

package player

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestMediaFoundationDecodeAndSeekWMA(t *testing.T) {
	if err := mfCheckProcs(); err != nil {
		t.Skipf("Windows Media Foundation procs unavailable: %v", err)
	}
	wma := mustDecodeTestASFWMAv2(t)
	id3 := makeWMAID3v2Tag(60 * 1024)
	wrapped := append(append([]byte(nil), id3...), wma...)

	for _, hintKind := range []string{"wma", "mp3"} {
		t.Run("hint_"+hintKind, func(t *testing.T) {
			closed := false
			st, fmtInfo, err := decodeAudioReader(hintKind, &wmaCloseTracker{
				Reader:  bytes.NewReader(wrapped),
				closeFn: func() error { closed = true; return nil },
			})
			if err != nil {
				t.Skipf("Media Foundation WMA codec unavailable in this Windows environment: %v", err)
			}
			if fmtInfo.SampleRate != 44100 || fmtInfo.NumChannels != 2 || st.Len() <= 0 {
				_ = st.Close()
				t.Fatalf("unexpected decoded format: fmt=%+v len=%d", fmtInfo, st.Len())
			}

			buf := make([][2]float64, 512)
			var sumSq float64
			total := 0
			for {
				n, ok := st.Stream(buf)
				for i := 0; i < n; i++ {
					sumSq += buf[i][0]*buf[i][0] + buf[i][1]*buf[i][1]
				}
				total += n
				if !ok {
					break
				}
			}
			if st.Err() != nil {
				_ = st.Close()
				t.Fatalf("unexpected stream error: %v", st.Err())
			}
			if total < 4000 {
				_ = st.Close()
				t.Fatalf("expected ~0.4s of decoded PCM (~17640 samples), got %d", total)
			}
			if rms := math.Sqrt(sumSq / float64(total*2)); rms < 0.01 {
				_ = st.Close()
				t.Fatalf("expected audible 440Hz sine RMS >= 0.01, got %f", rms)
			}

			half := st.Len() / 2
			if err := st.Seek(half); err != nil {
				_ = st.Close()
				t.Fatalf("Seek(%d) failed: %v", half, err)
			}
			if n, ok := st.Stream(buf); n == 0 || !ok {
				_ = st.Close()
				t.Fatalf("Stream after Seek failed: n=%d ok=%v err=%v", n, ok, st.Err())
			}

			if err := st.Close(); err != nil {
				t.Fatalf("Close() failed: %v", err)
			}
			if !closed {
				t.Fatalf("expected underlying reader closer to run")
			}
		})
	}
}

func TestAnalyzeFileLoudnessDisguisedWMA(t *testing.T) {
	if err := mfCheckProcs(); err != nil {
		t.Skipf("Windows Media Foundation procs unavailable: %v", err)
	}
	wma := mustDecodeTestASFWMAv2(t)
	id3 := makeWMAID3v2Tag(60 * 1024)
	wrapped := append(append([]byte(nil), id3...), wma...)

	p := filepath.Join(t.TempDir(), "disguised_wma.mp3")
	if err := os.WriteFile(p, wrapped, 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	gainDB, peak, ok := AnalyzeFileLoudness(p, "mp3")
	if !ok {
		t.Skip("loudness analysis skipped (no WMA codec available in runner)")
	}
	if peak <= 0 || math.IsNaN(gainDB) || math.IsInf(gainDB, 0) {
		t.Fatalf("unexpected loudness result: gainDB=%v peak=%v", gainDB, peak)
	}
}

func TestMediaFoundationExternalFile(t *testing.T) {
	p := os.Getenv("MUSICFOX_TEST_WMA_FILE")
	if p == "" {
		t.Skip("MUSICFOX_TEST_WMA_FILE not set")
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatalf("open %s: %v", p, err)
	}
	defer f.Close()
	kind, off := detectFormatFromSeeker(f, "mp3", p)
	if kind != "wma" || off == 0 {
		t.Fatalf("detectFormatFromSeeker = (%q, %d), want (wma, >0)", kind, off)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatalf("seek: %v", err)
	}
	st, fmtInfo, err := decodeAudioReader("mp3", f)
	if err != nil {
		t.Fatalf("decodeAudioReader(mp3 hint) failed: %v", err)
	}
	defer st.Close()
	if fmtInfo.SampleRate != 44100 || st.Len() <= 0 {
		t.Fatalf("unexpected fmt/len: fmt=%+v len=%d", fmtInfo, st.Len())
	}
	buf := make([][2]float64, 1024)
	n, ok := st.Stream(buf)
	if n == 0 || !ok || st.Err() != nil {
		t.Fatalf("initial Stream failed: n=%d ok=%v err=%v", n, ok, st.Err())
	}
	if err := st.Seek(st.Len() / 2); err != nil {
		t.Fatalf("Seek failed: %v", err)
	}
	n2, ok2 := st.Stream(buf)
	if n2 == 0 || !ok2 || st.Err() != nil {
		t.Fatalf("Stream after Seek failed: n=%d ok=%v err=%v", n2, ok2, st.Err())
	}
	t.Logf("decoded external %s: kind=%s id3Off=%d sr=%d ch=%d lenSamples=%d durSec=%.2f", p, kind, off, fmtInfo.SampleRate, fmtInfo.NumChannels, st.Len(), float64(st.Len())/float64(fmtInfo.SampleRate))
}
