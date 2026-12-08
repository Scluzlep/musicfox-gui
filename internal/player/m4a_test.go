package player

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	aacpcm "github.com/tphakala/go-aac/pcm"
	"github.com/tphakala/go-m4a/aacm4a"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func buildTestSinePCM16Stereo(sampleRate, numFrames int, freqHz float64) []byte {
	buf := make([]byte, numFrames*4)
	for i := 0; i < numFrames; i++ {
		v := math.Sin(2*math.Pi*freqHz*float64(i)/float64(sampleRate)) * 0.5
		s := int16(v * 32767)
		binary.LittleEndian.PutUint16(buf[i*4:i*4+2], uint16(s))
		binary.LittleEndian.PutUint16(buf[i*4+2:i*4+4], uint16(s))
	}
	return buf
}

func buildTestM4A(t *testing.T, sampleRate int, durationSec float64) []byte {
	t.Helper()
	numFrames := int(math.Round(float64(sampleRate) * durationSec))
	pcm := buildTestSinePCM16Stereo(sampleRate, numFrames, 440)
	dir := t.TempDir()
	path := filepath.Join(dir, "test.m4a")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	err = aacm4a.EncodeInterleaved(f, aacpcm.Config{
		SampleRate: sampleRate,
		BitDepth:   16,
		Channels:   2,
		Bitrate:    128000,
	}, pcm)
	_ = f.Close()
	if err != nil {
		t.Fatalf("aacm4a.EncodeInterleaved failed: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func buildTestADTSAAC(t *testing.T, sampleRate int, durationSec float64) []byte {
	t.Helper()
	numFrames := int(math.Round(float64(sampleRate) * durationSec))
	pcm := buildTestSinePCM16Stereo(sampleRate, numFrames, 523.25)
	var out bytes.Buffer
	enc, err := aacpcm.NewEncoder(&out, aacpcm.Config{
		SampleRate: sampleRate,
		BitDepth:   16,
		Channels:   2,
		Bitrate:    128000,
	})
	if err != nil {
		t.Fatalf("aacpcm.NewEncoder failed: %v", err)
	}
	if _, err := enc.Write(pcm); err != nil {
		t.Fatalf("enc.Write failed: %v", err)
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("enc.Close failed: %v", err)
	}
	return out.Bytes()
}

type seekableBytesReadCloser struct {
	*bytes.Reader
}

func (s seekableBytesReadCloser) Close() error { return nil }

func TestDetectFormatAndDecodeM4AContainerSeekAndLoudness(t *testing.T) {
	m4aData := buildTestM4A(t, 44100, 1.5)
	if got := detectFormat(m4aData[:16], "", "https://cdn.example.com/track"); got != "m4a" {
		t.Fatalf("detectFormat ftyp = %q, want m4a", got)
	}
	if got := detectFormat(nil, "mp4", ""); got != "m4a" {
		t.Fatalf("detectFormat mp4 hint = %q, want m4a", got)
	}
	if got := detectFormat(nil, "", "https://cdn.example.com/song.m4a?auth=1"); got != "m4a" {
		t.Fatalf("detectFormat .m4a url = %q, want m4a", got)
	}

	st, fmtInfo, err := decodeAudioReader("m4a", seekableBytesReadCloser{bytes.NewReader(m4aData)})
	if err != nil {
		t.Fatalf("decodeAudioReader(m4a) failed: %v", err)
	}
	defer st.Close()

	if fmtInfo.SampleRate != 44100 || fmtInfo.NumChannels != 2 {
		t.Fatalf("unexpected m4a format: %+v", fmtInfo)
	}
	totalLen := st.Len()
	if totalLen < 44100 || totalLen > 44100*2 {
		t.Fatalf("unexpected decoded m4a Len=%d (~66150 expected)", totalLen)
	}

	buf := make([][2]float64, 4096)
	readTotal := 0
	maxAmp := 0.0
	for {
		n, ok := st.Stream(buf)
		for i := 0; i < n; i++ {
			if a := math.Abs(buf[i][0]); a > maxAmp {
				maxAmp = a
			}
			if a := math.Abs(buf[i][1]); a > maxAmp {
				maxAmp = a
			}
		}
		readTotal += n
		if !ok {
			break
		}
	}
	if st.Err() != nil {
		t.Fatalf("m4a stream err = %v", st.Err())
	}
	if readTotal != totalLen || st.Position() != totalLen {
		t.Fatalf("decoded %d samples (pos=%d), want %d", readTotal, st.Position(), totalLen)
	}
	if maxAmp < 0.05 {
		t.Fatalf("decoded m4a appears silent (maxAmp=%v)", maxAmp)
	}

	// Verify Seek to middle and back to 0.
	mid := totalLen / 2
	if err := st.Seek(mid); err != nil {
		t.Fatalf("Seek(%d) failed: %v", mid, err)
	}
	if st.Position() != mid {
		t.Fatalf("Position after Seek(%d) = %d", mid, st.Position())
	}
	n, ok := st.Stream(buf[:1024])
	if !ok || n == 0 || st.Err() != nil {
		t.Fatalf("Stream after Seek(%d) returned (%d, %v, err=%v)", mid, n, ok, st.Err())
	}
	if err := st.Seek(0); err != nil {
		t.Fatalf("Seek(0) failed: %v", err)
	}
	n, ok = st.Stream(buf[:512])
	if !ok || n != 512 || st.Position() != 512 {
		t.Fatalf("Stream after Seek(0) returned (%d, %v, pos=%d)", n, ok, st.Position())
	}

	// Verify AnalyzeFileLoudness works on .m4a files.
	m4aPath := filepath.Join(t.TempDir(), "loudness.m4a")
	if err := os.WriteFile(m4aPath, m4aData, 0o644); err != nil {
		t.Fatal(err)
	}
	_, peak, ok := AnalyzeFileLoudness(m4aPath, "m4a")
	if !ok || peak <= 0.05 {
		t.Fatalf("AnalyzeFileLoudness(m4a) failed or silent: ok=%v peak=%v", ok, peak)
	}
}

func TestDecodeADTSAACAndEngineStreamM4ACache(t *testing.T) {
	adtsData := buildTestADTSAAC(t, 48000, 0.8)
	if got := detectFormat(adtsData[:8], "", ""); got != "aac" {
		t.Fatalf("detectFormat ADTS = %q, want aac", got)
	}

	adtsSt, adtsFmt, err := decodeAudioReader("aac", io.NopCloser(bytes.NewReader(adtsData)))
	if err != nil {
		t.Fatalf("decodeAudioReader(aac) failed: %v", err)
	}
	defer adtsSt.Close()
	if adtsFmt.SampleRate != 48000 || adtsSt.Len() <= 0 {
		t.Fatalf("unexpected ADTS format/len: %+v len=%d", adtsFmt, adtsSt.Len())
	}
	sampleBuf := make([][2]float64, 2048)
	n, ok := adtsSt.Stream(sampleBuf)
	if !ok || n == 0 {
		t.Fatalf("expected initial ADTS samples, got (%d, %v, err=%v)", n, ok, adtsSt.Err())
	}
	if err := adtsSt.Seek(adtsSt.Len() / 3); err != nil {
		t.Fatalf("ADTS Seek failed: %v", err)
	}
	n2, ok2 := adtsSt.Stream(sampleBuf[:512])
	if !ok2 || n2 == 0 {
		t.Fatalf("ADTS Stream after seek failed: (%d, %v, err=%v)", n2, ok2, adtsSt.Err())
	}

	// End-to-end Engine.PlayTrackWithGen streaming & caching an .m4a file over HTTP.
	m4aData := buildTestM4A(t, 44100, 1.2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mp4")
		_, _ = w.Write(m4aData)
	}))
	defer srv.Close()

	var (
		mu       sync.Mutex
		finished bool
	)
	eng := NewEngine(0.5, func() {
		mu.Lock()
		finished = true
		mu.Unlock()
	})
	defer eng.Close()

	sink := &mockSink{deviceID: "default"}
	eng.mu.Lock()
	eng.sink = sink
	eng.mu.Unlock()

	cacheDir := filepath.Join(t.TempDir(), "cache")
	if err := eng.ConfigureCache(cacheDir, 128, nil); err != nil {
		t.Fatalf("ConfigureCache failed: %v", err)
	}

	gen := eng.PreparePlay(1200)
	err = eng.PlayTrackWithGen(gen, 7701, "exhigh", 1200, func(context.Context) (protocol.ResolvedStream, error) {
		return protocol.ResolvedStream{
			URL:           srv.URL + "/cloud.m4a",
			Ext:           "m4a",
			ActualQuality: "exhigh",
		}, nil
	})
	if err != nil {
		t.Fatalf("Engine PlayTrackWithGen(m4a) failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := finished
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	eng.Stop()

	if cachedPath, ok := eng.cache.Lookup(7701, "exhigh"); !ok || filepath.Ext(cachedPath) != ".m4a" {
		t.Fatalf("expected .m4a file cached cleanly, got (%q, %v)", cachedPath, ok)
	}
}
