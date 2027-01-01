//go:build (darwin && !ios && cgo) || (linux && !android && cgo) || (windows && amd64)

package player

import (
	"archive/zip"
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func requireNativeBassTests() bool {
	return os.Getenv("MUSICFOX_REQUIRE_NATIVE_BASS_TESTS") == "1" || os.Getenv("CI") != ""
}

func extractZipMemberTo(t *testing.T, zipPath, member, outPath string) {
	t.Helper()
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip %s: %v", zipPath, err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == member {
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open member %s: %v", member, err)
			}
			defer rc.Close()
			out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if err != nil {
				t.Fatalf("create %s: %v", outPath, err)
			}
			if _, err := io.Copy(out, rc); err != nil {
				_ = out.Close()
				t.Fatalf("extract %s: %v", member, err)
			}
			_ = out.Close()
			return
		}
	}
	t.Fatalf("member %s not found in %s", member, zipPath)
}

var (
	testNativeBassOnce sync.Once
	testNativeBassAPI  bassAPI
	testNativeBassErr  string
	testNativeBassDir  string
)

func loadNativeBassForTest(t *testing.T) bassAPI {
	t.Helper()
	testNativeBassOnce.Do(func() {
		repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
		if err != nil {
			testNativeBassErr = "resolve repo root: " + err.Error()
			return
		}
		ciDir := filepath.Join(repoRoot, "dist", "bass-test-"+runtime.GOOS+"-"+runtime.GOARCH)
		if runtime.GOOS == "windows" {
			ciDir = filepath.Join(repoRoot, "dist", "bass-test-windows")
		}
		var libName, flacName string
		switch runtime.GOOS {
		case "darwin":
			libName, flacName = "libbass.dylib", "libbassflac.dylib"
		case "linux":
			libName, flacName = "libbass.so", "libbassflac.so"
		case "windows":
			libName, flacName = "bass.dll", "bassflac.dll"
		}
		if isRegularFile(filepath.Join(ciDir, libName)) && isRegularFile(filepath.Join(ciDir, flacName)) {
			testNativeBassDir = ciDir
		} else {
			sdkDir := filepath.Join(repoRoot, "dist", "bass-sdk")
			tmp := filepath.Join(repoRoot, "dist", ".bass-native-test-"+runtime.GOOS+"-"+runtime.GOARCH)
			if mkErr := os.MkdirAll(tmp, 0o755); mkErr != nil {
				testNativeBassErr = mkErr.Error()
				return
			}
			switch runtime.GOOS {
			case "darwin":
				zBass := filepath.Join(sdkDir, "bass24-osx.zip")
				zFlac := filepath.Join(sdkDir, "bassflac24-osx.zip")
				if !isRegularFile(zBass) || !isRegularFile(zFlac) {
					testNativeBassErr = "official BASS SDK zips not staged in dist/bass-sdk/"
					return
				}
				bp := filepath.Join(tmp, libName)
				fp := filepath.Join(tmp, flacName)
				extractZipMemberTo(t, zBass, libName, bp)
				extractZipMemberTo(t, zFlac, flacName, fp)
				_ = exec.Command("install_name_tool", "-id", "@loader_path/libbass.dylib", bp).Run()
				_ = exec.Command("install_name_tool", "-id", "@loader_path/libbassflac.dylib", "-change", "@rpath/libbass.dylib", "@loader_path/libbass.dylib", fp).Run()
				testNativeBassDir = tmp
			case "linux":
				zBass := filepath.Join(sdkDir, "bass24-linux.zip")
				zFlac := filepath.Join(sdkDir, "bassflac24-linux.zip")
				if !isRegularFile(zBass) || !isRegularFile(zFlac) {
					testNativeBassErr = "official BASS SDK zips not staged in dist/bass-sdk/"
					return
				}
				archDir := "x86_64"
				if runtime.GOARCH == "arm64" {
					archDir = "aarch64"
				}
				extractZipMemberTo(t, zBass, "libs/"+archDir+"/"+libName, filepath.Join(tmp, libName))
				extractZipMemberTo(t, zFlac, "libs/"+archDir+"/"+flacName, filepath.Join(tmp, flacName))
				testNativeBassDir = tmp
			case "windows":
				zBass := filepath.Join(sdkDir, "bass24.zip")
				zFlac := filepath.Join(sdkDir, "bassflac24.zip")
				if !isRegularFile(zBass) || !isRegularFile(zFlac) {
					testNativeBassErr = "official BASS SDK zips not staged in dist/bass-sdk/"
					return
				}
				extractZipMemberTo(t, zBass, "x64/"+libName, filepath.Join(tmp, libName))
				extractZipMemberTo(t, zFlac, "x64/"+flacName, filepath.Join(tmp, flacName))
				testNativeBassDir = tmp
			default:
				testNativeBassErr = "unsupported platform for native BASS smoke test"
				return
			}
		}

		setBassTestLibDirOverride(testNativeBassDir)
		defer setBassTestLibDirOverride("")
		api := newNativeBassAPI()
		if err := api.Load(); err != nil {
			testNativeBassErr = "native BASS Load() failed: " + err.Error()
			return
		}
		if !api.Available() {
			testNativeBassErr = "native BASS reported unavailable after Load()"
			return
		}
		if !api.HasFLACPlugin() {
			testNativeBassErr = "native BASSFLAC plugin failed to load"
			return
		}
		actualDev, err := api.InitDevice(0, 44100)
		if err != nil {
			testNativeBassErr = "BASS_Init(0, 44100) failed: " + err.Error()
			return
		}
		if actualDev != 0 {
			testNativeBassErr = "expected concrete device 0"
			return
		}
		if err := api.SetDevice(0); err != nil {
			testNativeBassErr = "BASS_SetDevice(0) failed: " + err.Error()
			return
		}
		testNativeBassAPI = api
	})

	if testNativeBassErr != "" {
		if requireNativeBassTests() || testNativeBassDir != "" {
			t.Fatalf("native BASS test setup failed: %s", testNativeBassErr)
		}
		t.Skip(testNativeBassErr)
	}
	return testNativeBassAPI
}

func decodeAllFloat32(t *testing.T, api bassAPI, handle uint32) (totalBytes int, maxAbs float32) {
	t.Helper()
	buf := make([]byte, 16384)
	stallDeadline := time.Now().Add(3 * time.Second)
	for {
		n, err := api.ChannelGetData(handle, buf)
		if err != nil {
			if code, ok := bassErrorCode(err); ok && code == bassErrEnded {
				break
			}
			t.Fatalf("ChannelGetData failed: %v", err)
		}
		if n < 0 {
			break
		}
		if n == 0 {
			if api.ChannelIsActive(handle) == bassActiveStopped || time.Now().After(stallDeadline) {
				break
			}
			time.Sleep(5 * time.Millisecond)
			continue
		}
		totalBytes += n
		for i := 0; i+3 < n; i += 4 {
			bits := uint32(buf[i]) | uint32(buf[i+1])<<8 | uint32(buf[i+2])<<16 | uint32(buf[i+3])<<24
			s := math.Abs(float64(math.Float32frombits(bits)))
			if float32(s) > maxAbs {
				maxAbs = float32(s)
			}
		}
	}
	return totalBytes, maxAbs
}

func TestNativeBassAttributeAndTimeConversions(t *testing.T) {
	api := loadNativeBassForTest(t)
	wavPath := filepath.Join(t.TempDir(), "conv.wav")
	if err := os.WriteFile(wavPath, buildTestWAV(44100, 44100*2), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := api.CreateFileStream(0, wavPath, 0, 0, bassSampleFloat|bassStreamDecode)
	if err != nil {
		t.Fatalf("CreateFileStream failed: %v", err)
	}
	defer api.StreamFree(h)

	// Verify float32 ChannelSetAttribute / ChannelGetAttribute (catches Windows SyscallN XMM ABI bugs).
	for _, tc := range []struct {
		name string
		attr uint32
		val  float32
	}{
		{"VOL", bassAttribVol, 0.35},
		{"VOLDSP", bassAttribVolDSP, 0.75},
	} {
		if err := api.ChannelSetAttribute(h, tc.attr, tc.val); err != nil {
			t.Fatalf("SetAttribute(%s, %v): %v", tc.name, tc.val, err)
		}
		got, err := api.ChannelGetAttribute(h, tc.attr)
		if err != nil {
			t.Fatalf("GetAttribute(%s): %v", tc.name, err)
		}
		if math.Abs(float64(got-tc.val)) > 1e-4 {
			t.Fatalf("%s round-trip: got %v, want %v", tc.name, got, tc.val)
		}
	}

	// Verify float64 Bytes2Seconds / Seconds2Bytes round-trip.
	lenBytes, err := api.ChannelGetLength(h)
	if err != nil || lenBytes == 0 {
		t.Fatalf("ChannelGetLength: len=%d err=%v", lenBytes, err)
	}
	durSec := api.ChannelBytes2Seconds(h, lenBytes)
	if math.Abs(durSec-2.0) > 0.05 {
		t.Fatalf("Bytes2Seconds(len) = %v, want ~2.0", durSec)
	}
	wantBytes := api.ChannelSeconds2Bytes(h, 1.25)
	backSec := api.ChannelBytes2Seconds(h, wantBytes)
	if math.Abs(backSec-1.25) > 0.01 {
		t.Fatalf("Seconds2Bytes/Bytes2Seconds round-trip: got %v (bytes=%d), want 1.25", backSec, wantBytes)
	}
}

func flacCRC8(data []byte) byte {
	var crc byte
	for _, b := range data {
		crc ^= b
		for i := 0; i < 8; i++ {
			if crc&0x80 != 0 {
				crc = (crc << 1) ^ 0x07
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func flacCRC16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x8005
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func appendFLACUTF8(dst []byte, v uint64) []byte {
	if v < 0x80 {
		return append(dst, byte(v))
	}
	if v < 0x800 {
		return append(dst, byte(0xC0|(v>>6)), byte(0x80|(v&0x3F)))
	}
	if v < 0x10000 {
		return append(dst, byte(0xE0|(v>>12)), byte(0x80|((v>>6)&0x3F)), byte(0x80|(v&0x3F)))
	}
	return append(dst, byte(0xF0|(v>>18)), byte(0x80|((v>>12)&0x3F)), byte(0x80|((v>>6)&0x3F)), byte(0x80|(v&0x3F)))
}

// buildValidTestFLAC emits a strictly spec-compliant 16-bit stereo FLAC stream
// (fixed 1024-sample verbatim frames, exact STREAMINFO + MD5 + CRC-8 + CRC-16).
func buildValidTestFLAC(t *testing.T, sampleRate, numFrames int) []byte {
	t.Helper()
	const blockSize = 1024
	if sampleRate != 44100 {
		t.Fatalf("unsupported sampleRate %d", sampleRate)
	}
	// Trim to whole 1024-sample blocks so fixed block size header stays simple and valid.
	numFrames = (numFrames / blockSize) * blockSize
	if numFrames < blockSize {
		numFrames = blockSize
	}

	var framesBuf bytes.Buffer
	md5h := md5.New()
	var pcmLE [4]byte
	var minFrameSize, maxFrameSize uint32 = 0xFFFFFFFF, 0

	totalBlocks := uint64(numFrames / blockSize)
	for blk := uint64(0); blk < totalBlocks; blk++ {
		var fr bytes.Buffer
		// Sync code (14 bits: 0x3FFE) + reserved(0) + blocking strategy(0=fixed) -> 0xFFF8.
		// Block size code 0b1100 (4096) / 0b1011 (1024)? Wait: 0b0110 = 8-bit (n-1), 0b0111 = 16-bit (n-1).
		// Per FLAC spec: block size 1024 is code 0b1010 (10)! Sample rate 44100Hz is code 0b1001 (9)!
		// Byte 2: (0xA << 4) | 0x9 = 0xA9.
		// Byte 3: channel=0b0001 (2ch L/R), bps=0b100 (16-bit), reserved=0 -> (0x1 << 4) | (0x4 << 1) = 0x18.
		hdr := []byte{0xFF, 0xF8, 0xA9, 0x18}
		hdr = appendFLACUTF8(hdr, blk)
		hdr = append(hdr, flacCRC8(hdr))
		fr.Write(hdr)

		baseSample := int(blk * blockSize)
		// Subframe 0 (Left): zero(0) | type=000001 (verbatim) | wasted=0 -> 0x02.
		fr.WriteByte(0x02)
		var leftSamples [blockSize]int16
		var rightSamples [blockSize]int16
		for i := 0; i < blockSize; i++ {
			v := int16(math.Sin(2*math.Pi*440*float64(baseSample+i)/float64(sampleRate)) * 8000)
			leftSamples[i] = v
			rightSamples[i] = -v
			fr.WriteByte(byte(uint16(v) >> 8))
			fr.WriteByte(byte(uint16(v)))
		}
		// Subframe 1 (Right): verbatim -> 0x02.
		fr.WriteByte(0x02)
		for i := 0; i < blockSize; i++ {
			v := rightSamples[i]
			fr.WriteByte(byte(uint16(v) >> 8))
			fr.WriteByte(byte(uint16(v)))
			binary.LittleEndian.PutUint16(pcmLE[0:2], uint16(leftSamples[i]))
			binary.LittleEndian.PutUint16(pcmLE[2:4], uint16(v))
			md5h.Write(pcmLE[:])
		}

		// Footer: big-endian CRC-16 of entire frame bytes.
		crc := flacCRC16(fr.Bytes())
		fr.WriteByte(byte(crc >> 8))
		fr.WriteByte(byte(crc))

		sz := uint32(fr.Len())
		if sz < minFrameSize {
			minFrameSize = sz
		}
		if sz > maxFrameSize {
			maxFrameSize = sz
		}
		framesBuf.Write(fr.Bytes())
	}

	var out bytes.Buffer
	out.WriteString("fLaC")
	// Metadata block header: last=1 (0x80) | type=0 (STREAMINFO), length=34 (0x000022).
	out.Write([]byte{0x80, 0x00, 0x00, 0x22})
	var si [34]byte
	binary.BigEndian.PutUint16(si[0:2], blockSize)
	binary.BigEndian.PutUint16(si[2:4], blockSize)
	si[4] = byte(minFrameSize >> 16)
	si[5] = byte(minFrameSize >> 8)
	si[6] = byte(minFrameSize)
	si[7] = byte(maxFrameSize >> 16)
	si[8] = byte(maxFrameSize >> 8)
	si[9] = byte(maxFrameSize)
	// Bytes 10..17 (64 bits):
	// sample_rate (20 bits) | (channels-1) (3 bits) | (bps-1) (5 bits) | total_samples (36 bits)
	meta64 := (uint64(sampleRate) << 44) | (uint64(2-1) << 41) | (uint64(16-1) << 36) | (uint64(numFrames) & ((1 << 36) - 1))
	binary.BigEndian.PutUint64(si[10:18], meta64)
	copy(si[18:34], md5h.Sum(nil))
	out.Write(si[:])
	out.Write(framesBuf.Bytes())
	return out.Bytes()
}

func TestNativeBassHeadlessDecodeSyntheticFLACMP3WAV(t *testing.T) {
	api := loadNativeBassForTest(t)
	tmp := t.TempDir()

	wavPath := filepath.Join(tmp, "synth.wav")
	mp3Path := filepath.Join(tmp, "synth.mp3")
	flacPath := filepath.Join(tmp, "synth.flac")
	if err := os.WriteFile(wavPath, buildTestWAV(44100, 44100), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mp3Path, buildTestMP3(60), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(flacPath, buildValidTestFLAC(t, 44100, 44100), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		path string
	}{
		{"WAV", wavPath},
		{"MP3", mp3Path},
		{"FLAC", flacPath},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			flags := uint32(bassSampleFloat | bassStreamDecode)
			if tc.name == "MP3" {
				flags |= bassStreamPrescan
			}
			h, err := api.CreateFileStream(0, tc.path, 0, 0, flags)
			if err != nil {
				t.Fatalf("CreateFileStream(%s) failed: %v", tc.name, err)
			}
			defer api.StreamFree(h)

			info, err := api.ChannelGetInfo(h)
			if err != nil {
				t.Fatalf("ChannelGetInfo failed: %v", err)
			}
			if info.Freq != 44100 || info.Chans != 2 {
				t.Fatalf("unexpected info for %s: freq=%d chans=%d", tc.name, info.Freq, info.Chans)
			}
			lenBytes, err := api.ChannelGetLength(h)
			if err != nil || lenBytes == 0 {
				t.Fatalf("unexpected length for %s: %d err=%v", tc.name, lenBytes, err)
			}
			durSec := api.ChannelBytes2Seconds(h, lenBytes)
			if durSec <= 0.2 {
				t.Fatalf("unexpected duration for %s: %v", tc.name, durSec)
			}

			// Verify seek round-trip via Seconds2Bytes + SetPosition.
			seekTarget := api.ChannelSeconds2Bytes(h, durSec*0.4)
			if err := api.ChannelSetPosition(h, seekTarget, bassPosByte|bassPosFlush); err != nil {
				t.Fatalf("ChannelSetPosition(%s) failed: %v", tc.name, err)
			}
			if err := api.ChannelSetPosition(h, 0, bassPosByte|bassPosFlush); err != nil {
				t.Fatalf("ChannelSetPosition(0, %s) failed: %v", tc.name, err)
			}

			gotBytes, maxAbs := decodeAllFloat32(t, api, h)
			if gotBytes < 16384 {
				t.Fatalf("decoded too few bytes for %s: %d", tc.name, gotBytes)
			}
			t.Logf("%s decoded %d bytes (dur=%.3fs, maxAbs=%.4f)", tc.name, gotBytes, durSec, maxAbs)
		})
	}
}

func TestNativeBassCreateProgressiveInvalidNoFDLeak(t *testing.T) {
	api := loadNativeBassForTest(t)
	garbage := make([]byte, 8192)
	for i := range garbage {
		garbage[i] = byte((i * 37) ^ 0xA5)
	}
	f, err := os.CreateTemp(t.TempDir(), "invalid-*.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(garbage); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	pf := newProgressiveFileFromFile(f, int64(len(garbage)))
	pf.mu.Lock()
	pf.written = int64(len(garbage))
	pf.eof = true
	pf.mu.Unlock()
	defer pf.Close()

	countOpenFDs := func() int {
		if runtime.GOOS == "windows" {
			return -1
		}
		entries, err := os.ReadDir("/dev/fd")
		if err != nil {
			return -1
		}
		return len(entries)
	}

	before := countOpenFDs()
	for i := 0; i < 120; i++ {
		h, abortIO, cleanup, err := api.CreateProgressiveStream(0, pf, 0, bassSampleFloat|bassStreamDecode)
		if err == nil {
			abortIO()
			api.StreamFree(h)
			cleanup()
			t.Fatalf("iteration %d: expected error for invalid audio", i)
		}
	}
	after := countOpenFDs()
	if before >= 0 && after >= 0 && after > before+10 {
		t.Fatalf("possible FD leak across failed CreateProgressiveStream calls: before=%d after=%d", before, after)
	}
	t.Logf("120 invalid CreateProgressiveStream calls completed cleanly (fds before=%d after=%d)", before, after)
}

func TestNativeBassProgressiveStallAndCancel(t *testing.T) {
	api := loadNativeBassForTest(t)

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"FLAC", buildValidTestFLAC(t, 44100, 44100*2)},
		{"MP3", buildTestMP3(80)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := os.CreateTemp(t.TempDir(), "prog-*."+tc.name)
			if err != nil {
				t.Fatal(err)
			}
			pf := newProgressiveFileFromFile(f, int64(len(tc.data)))

			split := len(tc.data) / 3
			if split > 32768 {
				split = 32768
			}
			if split < 4096 {
				split = len(tc.data) / 2
			}
			pf.mu.Lock()
			_, err = pf.file.Write(tc.data[:split])
			if err == nil {
				pf.written = int64(split)
			}
			pf.mu.Unlock()
			if err != nil {
				_ = pf.Close()
				t.Fatal(err)
			}

			// Producer stalls for 250ms mid-stream, then finishes writing safely under pf.mu.
			prodDone := make(chan struct{})
			go func() {
				defer close(prodDone)
				time.Sleep(250 * time.Millisecond)
				var fn func(int64, int64, bool)
				var w, tot int64
				pf.mu.Lock()
				if !pf.closed && pf.file != nil {
					if _, werr := pf.file.Write(tc.data[split:]); werr == nil {
						pf.written = int64(len(tc.data))
						pf.eof = true
						fn = pf.onProgress
						w = pf.written
						tot = pf.totalSize
						pf.cond.Broadcast()
					}
				}
				pf.mu.Unlock()
				if fn != nil {
					fn(w, tot, true)
				}
			}()

			defer func() {
				<-prodDone
				_ = pf.Close()
			}()

			h, abortIO, cleanup, err := api.CreateProgressiveStream(0, pf, 0, bassSampleFloat|bassStreamDecode)
			if err != nil {
				t.Fatalf("CreateProgressiveStream(%s) failed: %v", tc.name, err)
			}
			defer func() {
				abortIO()
				api.StreamFree(h)
				cleanup()
			}()

			start := time.Now()
			gotBytes, _ := decodeAllFloat32(t, api, h)
			elapsed := time.Since(start)
			minExpected := 600000 // ~2s stereo float32 (704KB for FLAC, 733KB for MP3)
			if gotBytes < minExpected {
				t.Fatalf("progressive %s decoded too few bytes: %d (want >= %d)", tc.name, gotBytes, minExpected)
			}
			t.Logf("progressive %s survived 250ms stall: decoded %d bytes in %s", tc.name, gotBytes, elapsed)
		})
	}

	// Cancellation test: aborting a stalled progressive file must unblock promptly (<500ms).
	t.Run("CancelStalledRead", func(t *testing.T) {
		data := buildValidTestFLAC(t, 44100, 44100*2)
		f, err := os.CreateTemp(t.TempDir(), "cancel-*.flac")
		if err != nil {
			t.Fatal(err)
		}
		pf := newProgressiveFileFromFile(f, int64(len(data)))
		defer pf.Close()
		head := 8192
		if head > len(data)/2 {
			head = len(data) / 2
		}
		if _, err := pf.file.Write(data[:head]); err != nil {
			t.Fatal(err)
		}
		pf.mu.Lock()
		pf.written = int64(head)
		pf.mu.Unlock()

		h, abortIO, cleanup, err := api.CreateProgressiveStream(0, pf, 0, bassSampleFloat|bassStreamDecode)
		if err != nil {
			t.Fatalf("CreateProgressiveStream(cancel) failed: %v", err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			buf := make([]byte, 16384)
			for {
				n, err := api.ChannelGetData(h, buf)
				if err != nil {
					return
				}
				if n == 0 {
					if api.ChannelIsActive(h) == bassActiveStopped {
						return
					}
					time.Sleep(5 * time.Millisecond)
					continue
				}
				if n < 0 {
					return
				}
			}
		}()
		time.Sleep(80 * time.Millisecond)
		t0 := time.Now()
		abortIO()
		select {
		case <-done:
			if d := time.Since(t0); d > 500*time.Millisecond {
				t.Fatalf("abort took too long: %s", d)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("stalled BASS progressive read did not unblock on abortIO")
		}
		api.StreamFree(h)
		cleanup()
	})
}

func TestNativeBassLoudnessDSPAndSoftLimiter(t *testing.T) {
	api := loadNativeBassForTest(t)
	wavPath := filepath.Join(t.TempDir(), "loud.wav")
	if err := os.WriteFile(wavPath, buildTestWAV(44100, 44100/2), 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := api.CreateFileStream(0, wavPath, 0, 0, bassSampleFloat|bassStreamDecode)
	if err != nil {
		t.Fatalf("CreateFileStream failed: %v", err)
	}
	defer api.StreamFree(h)

	upd, det := api.AttachLoudness(h, true, 4.0) // +12 dB
	defer det()
	_, maxBoosted := decodeAllFloat32(t, api, h)
	if runtime.GOOS != "windows" && maxBoosted > 0.995 {
		t.Fatalf("expected soft-knee limiter to cap peak <= 0.995, got %v", maxBoosted)
	}

	upd(false, 4.0)
	_ = api.ChannelSetPosition(h, 0, bassPosByte|bassPosFlush)
	_, maxDry := decodeAllFloat32(t, api, h)
	if maxDry > maxBoosted && maxBoosted > 0.1 {
		t.Fatalf("expected disabled loudness (%v) <= boosted (%v)", maxDry, maxBoosted)
	}
}
