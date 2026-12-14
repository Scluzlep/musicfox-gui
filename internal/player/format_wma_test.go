package player

import (
	"bytes"
	"context"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

type wmaCloseTracker struct {
	*bytes.Reader
	closeFn func() error
}

func (w *wmaCloseTracker) Close() error {
	if w.closeFn != nil {
		return w.closeFn()
	}
	return nil
}

func mustDecodeTestASFWMAv2(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "sine_wmav2.wma"))
	if err != nil {
		t.Fatalf("read testdata/sine_wmav2.wma failed: %v", err)
	}
	return b
}

func makeWMAID3v2Tag(bodySize int) []byte {
	tag := make([]byte, 10+bodySize)
	tag[0], tag[1], tag[2] = 'I', 'D', '3'
	tag[3], tag[4], tag[5] = 3, 0, 0
	tag[6] = byte((bodySize >> 21) & 0x7F)
	tag[7] = byte((bodySize >> 14) & 0x7F)
	tag[8] = byte((bodySize >> 7) & 0x7F)
	tag[9] = byte(bodySize & 0x7F)
	copy(tag[10:], []byte("APIC"))
	// Inject misleading MP3-like sync bytes inside ID3 padding to ensure scanner doesn't mistake ID3 or payload for MP3.
	if bodySize > 200 {
		tag[10+128] = 0xFF
		tag[10+129] = 0xFB
	}
	return tag
}

func TestDetectMagicAndHintsForWMAOpusAPE(t *testing.T) {
	wma := mustDecodeTestASFWMAv2(t)

	if kind, ok := detectMagicFormat(wma); !ok || kind != "wma" {
		t.Fatalf("detectMagicFormat(wma) = (%q, %v), want (wma, true)", kind, ok)
	}
	if kind, ok := detectMagicFormat([]byte("MAC \x96\x0f\x00\x00")); !ok || kind != "ape" {
		t.Fatalf("detectMagicFormat(ape) = (%q, %v), want (ape, true)", kind, ok)
	}
	opusHead := append([]byte("OggS\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01\x13"), []byte("OpusHead")...)
	if kind, ok := detectMagicFormat(opusHead); !ok || kind != "opus" {
		t.Fatalf("detectMagicFormat(opus) = (%q, %v), want (opus, true)", kind, ok)
	}
	vorbisHead := append([]byte("OggS\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01\x1e"), []byte("\x01vorbis")...)
	if kind, ok := detectMagicFormat(vorbisHead); !ok || kind != "ogg" {
		t.Fatalf("detectMagicFormat(ogg) = (%q, %v), want (ogg, true)", kind, ok)
	}

	for _, tc := range []struct {
		ext  string
		url  string
		want string
	}{
		{"wma", "", "wma"},
		{"asf", "", "wma"},
		{"opus", "", "opus"},
		{"ape", "", "ape"},
		{"", "https://cdn.example.com/a.wma?auth=1", "wma"},
		{"", "https://cdn.example.com/a.asf?auth=1", "wma"},
		{"", "https://cdn.example.com/a.opus?auth=1", "opus"},
		{"", "https://cdn.example.com/a.ape?auth=1", "ape"},
	} {
		if got, ok := detectFormatHint(tc.ext, tc.url); !ok || got != tc.want {
			t.Fatalf("detectFormatHint(%q, %q) = (%q, %v), want (%q, true)", tc.ext, tc.url, got, ok, tc.want)
		}
	}

	id3 := makeWMAID3v2Tag(60 * 1024)
	wrapped := append(append([]byte(nil), id3...), wma...)

	if got := detectFormat(wrapped[:128], "mp3", "https://cdn.example.com/liangmenpai.mp3"); got != "mp3" {
		// Header prefix too small for 60KB ID3v2 falls back to hint until seeker/pf inspects after ID3.
		t.Fatalf("detectFormat(truncated ID3) = %q, want mp3 fallback", got)
	}
	if got := detectFormat(append(append([]byte(nil), makeWMAID3v2Tag(32)...), wma...), "mp3", "https://cdn.example.com/liangmenpai.mp3"); got != "wma" {
		t.Fatalf("detectFormat(small ID3+WMA) = %q, want wma", got)
	}
	if kind, off := detectFormatFromSeeker(bytes.NewReader(wrapped), "mp3", "https://cdn.example.com/liangmenpai.mp3"); kind != "wma" || off != int64(len(id3)) {
		t.Fatalf("detectFormatFromSeeker = (%q, %d), want (wma, %d)", kind, off, len(id3))
	}

	tmpF, err := os.CreateTemp(t.TempDir(), "wma_pf_*.bin")
	if err != nil {
		t.Fatalf("CreateTemp failed: %v", err)
	}
	defer tmpF.Close()
	pf2 := newProgressiveFileFromFile(tmpF, int64(len(wrapped)))
	defer pf2.Close()
	go pf2.consume(context.Background(), bytes.NewReader(wrapped))
	if err := pf2.waitForBytes(context.Background(), int64(len(wrapped))); err != nil {
		t.Fatalf("pf waitForBytes failed: %v", err)
	}
	if got := detectFormatFromPF(context.Background(), pf2, "mp3", "https://cdn.example.com/liangmenpai.mp3"); got != "wma" {
		t.Fatalf("detectFormatFromPF(60KB ID3 + WMA) = %q, want wma", got)
	}
}

func TestDecodeFFmpegFallbackWMA(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed on PATH; skipping optional FFmpeg fallback test")
	}
	wma := mustDecodeTestASFWMAv2(t)
	id3 := makeWMAID3v2Tag(60 * 1024)
	wrapped := append(append([]byte(nil), id3...), wma...)

	closed := false
	clean, err := skipID3v2Reader(&wmaCloseTracker{
		Reader:  bytes.NewReader(wrapped),
		closeFn: func() error { closed = true; return nil },
	})
	if err != nil {
		t.Fatalf("skipID3v2Reader failed: %v", err)
	}
	raw, err := io.ReadAll(clean)
	if err != nil {
		t.Fatalf("ReadAll failed: %v", err)
	}

	st, fmtInfo, err := decodeFFmpegFallback("wma", raw, func() error { closed = true; return nil })
	if err != nil {
		t.Fatalf("decodeFFmpegFallback failed: %v", err)
	}
	if fmtInfo.SampleRate != 44100 || st.Len() <= 0 {
		_ = st.Close()
		t.Fatalf("unexpected format/len from FFmpeg fallback: fmt=%+v len=%d", fmtInfo, st.Len())
	}

	buf := make([][2]float64, 512)
	var sumSq float64
	total := 0
	for i := 0; i < 4; i++ {
		n, ok := st.Stream(buf)
		for j := 0; j < n; j++ {
			sumSq += buf[j][0]*buf[j][0] + buf[j][1]*buf[j][1]
		}
		total += n
		if !ok {
			break
		}
	}
	if total == 0 || math.Sqrt(sumSq/float64(total*2)) < 0.01 {
		_ = st.Close()
		t.Fatalf("expected non-silent decoded PCM from FFmpeg fallback, total=%d", total)
	}

	if err := st.Seek(st.Len() / 2); err != nil {
		_ = st.Close()
		t.Fatalf("Seek failed: %v", err)
	}
	if n, ok := st.Stream(buf); n == 0 || !ok {
		_ = st.Close()
		t.Fatalf("Stream after Seek failed: n=%d ok=%v err=%v", n, ok, st.Err())
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if !closed {
		t.Fatalf("expected underlying closer to be called on Close()")
	}
}
