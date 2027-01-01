package player

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	maxID3Tags       = 16
	maxID3TotalBytes = 64 << 20 // 64 MiB safety cap for chained ID3v2 headers
	maxID3ProbeWait  = 16 << 20 // 16 MiB max wait when probing progressive downloads
	maxMP3ScanBytes  = 512 << 10
	mp3ProbeReadStep = 16 << 10
)

var asfHeaderMagic = []byte{0x30, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}

func parseID3v2TagLen(hdr []byte) (int64, bool) {
	if len(hdr) < 10 || hdr[0] != 'I' || hdr[1] != 'D' || hdr[2] != '3' {
		return 0, false
	}
	if hdr[3] == 0xFF || hdr[4] == 0xFF {
		return 0, false
	}
	if hdr[6]&0x80 != 0 || hdr[7]&0x80 != 0 || hdr[8]&0x80 != 0 || hdr[9]&0x80 != 0 {
		return 0, false
	}
	size := (int64(hdr[6]) << 21) | (int64(hdr[7]) << 14) | (int64(hdr[8]) << 7) | int64(hdr[9])
	total := int64(10) + size
	if hdr[3] == 4 && (hdr[5]&0x10) != 0 {
		total += 10 // ID3v2.4 footer
	}
	return total, true
}

func skipID3v2Slice(b []byte) (rest []byte, skipped int, incomplete bool) {
	rest = b
	for i := 0; i < maxID3Tags && len(rest) >= 3; i++ {
		if !bytes.HasPrefix(rest, []byte("ID3")) {
			break
		}
		if len(rest) < 10 {
			return rest, skipped, true
		}
		tagLen, ok := parseID3v2TagLen(rest[:10])
		if !ok {
			break
		}
		if tagLen > int64(len(rest)) {
			return rest, skipped, true
		}
		rest = rest[int(tagLen):]
		skipped += int(tagLen)
	}
	return rest, skipped, false
}

func skipID3v2Offset(rs io.ReadSeeker) (int64, error) {
	var (
		offset int64
		hdr    [10]byte
	)
	for i := 0; i < maxID3Tags; i++ {
		if _, err := rs.Seek(offset, io.SeekStart); err != nil {
			return 0, err
		}
		n, err := io.ReadFull(rs, hdr[:])
		if n < 10 || (err != nil && err != io.EOF && err != io.ErrUnexpectedEOF) {
			break
		}
		tagLen, ok := parseID3v2TagLen(hdr[:n])
		if !ok || tagLen <= 10 || offset+tagLen > maxID3TotalBytes {
			break
		}
		offset += tagLen
	}
	return offset, nil
}

func skipID3v2Sequential(r io.ReadCloser) (io.ReadCloser, error) {
	var hdr [10]byte
	for i := 0; i < maxID3Tags; i++ {
		n, err := io.ReadFull(r, hdr[:])
		if n == 0 && err != nil {
			if err == io.EOF {
				return r, nil
			}
			return nil, err
		}
		if n < 10 {
			return prependReadCloser(hdr[:n], r), nil
		}
		tagLen, ok := parseID3v2TagLen(hdr[:])
		if !ok || tagLen <= 10 || tagLen > maxID3TotalBytes {
			return prependReadCloser(hdr[:n], r), nil
		}
		if _, err := io.CopyN(io.Discard, r, tagLen-10); err != nil {
			if err == io.EOF {
				return r, nil
			}
			return nil, err
		}
	}
	return r, nil
}

type multiReadCloser struct {
	r io.Reader
	c io.Closer
}

func (m *multiReadCloser) Read(p []byte) (int, error) { return m.r.Read(p) }
func (m *multiReadCloser) Close() error               { return m.c.Close() }

func prependReadCloser(prefix []byte, tail io.ReadCloser) io.ReadCloser {
	if len(prefix) == 0 {
		return tail
	}
	cp := append([]byte(nil), prefix...)
	return &multiReadCloser{
		r: io.MultiReader(bytes.NewReader(cp), tail),
		c: tail,
	}
}

type offsetReadSeekCloser struct {
	rs     io.ReadSeeker
	closer io.Closer
	base   int64
}

func (o *offsetReadSeekCloser) Read(p []byte) (int, error) {
	return o.rs.Read(p)
}

func (o *offsetReadSeekCloser) Seek(offset int64, whence int) (int64, error) {
	var target int64
	switch whence {
	case io.SeekStart:
		target = o.base + offset
	case io.SeekCurrent:
		cur, err := o.rs.Seek(0, io.SeekCurrent)
		if err != nil {
			return 0, err
		}
		target = cur + offset
	case io.SeekEnd:
		end, err := o.rs.Seek(offset, io.SeekEnd)
		if err != nil {
			return 0, err
		}
		if end < o.base {
			_, _ = o.rs.Seek(o.base, io.SeekStart)
			return 0, fmt.Errorf("negative seek position %d", end-o.base)
		}
		return end - o.base, nil
	default:
		return 0, fmt.Errorf("invalid whence %d", whence)
	}
	if target < o.base {
		return 0, fmt.Errorf("negative seek position %d", target-o.base)
	}
	pos, err := o.rs.Seek(target, io.SeekStart)
	if err != nil {
		return 0, err
	}
	return pos - o.base, nil
}

func (o *offsetReadSeekCloser) Close() error {
	if o.closer != nil {
		return o.closer.Close()
	}
	return nil
}

func skipID3v2Reader(r io.ReadCloser) (io.ReadCloser, error) {
	if r == nil {
		return nil, errors.New("nil audio reader")
	}
	if rs, ok := r.(io.ReadSeeker); ok {
		off, err := skipID3v2Offset(rs)
		if err != nil {
			return nil, err
		}
		if _, err := rs.Seek(off, io.SeekStart); err != nil {
			return nil, err
		}
		if off == 0 {
			return r, nil
		}
		return &offsetReadSeekCloser{rs: rs, closer: r, base: off}, nil
	}
	return skipID3v2Sequential(r)
}

type mp3FrameInfo struct {
	version       int
	sampleRateIdx int
	frameLen      int
	gomp3FrameLen int
}

func parseMP3FrameHeader(b []byte) (mp3FrameInfo, bool) {
	if len(b) < 4 {
		return mp3FrameInfo{}, false
	}
	if b[0] != 0xFF || (b[1]&0xE0) != 0xE0 {
		return mp3FrameInfo{}, false
	}
	version := int((b[1] >> 3) & 0x03)
	if version == 1 {
		return mp3FrameInfo{}, false
	}
	layer := int((b[1] >> 1) & 0x03)
	if layer != 1 {
		return mp3FrameInfo{}, false
	}
	bitrateIdx := int((b[2] >> 4) & 0x0F)
	if bitrateIdx == 0 || bitrateIdx == 15 {
		return mp3FrameInfo{}, false
	}
	srIdx := int((b[2] >> 2) & 0x03)
	if srIdx == 3 {
		return mp3FrameInfo{}, false
	}
	if (b[3] & 0x03) == 2 {
		return mp3FrameInfo{}, false
	}

	baseSR := [3]int{44100, 48000, 32000}[srIdx]
	padding := int((b[2] >> 1) & 0x01)
	var sr, bitrate, frameLen, gomp3Len int
	if version == 3 {
		sr = baseSR
		bitrate = [16]int{0, 32000, 40000, 48000, 56000, 64000, 80000, 96000, 112000, 128000, 160000, 192000, 224000, 256000, 320000, 0}[bitrateIdx]
		frameLen = (144*bitrate)/sr + padding
		gomp3Len = frameLen
	} else {
		if version == 2 {
			sr = baseSR / 2
		} else {
			sr = baseSR / 4
		}
		bitrate = [16]int{0, 8000, 16000, 24000, 32000, 40000, 48000, 56000, 64000, 80000, 96000, 112000, 128000, 144000, 160000, 0}[bitrateIdx]
		frameLen = (72*bitrate)/sr + padding
		gomp3Len = ((144*bitrate)/sr + padding) >> 1
	}
	if frameLen < 4 || gomp3Len < 4 {
		return mp3FrameInfo{}, false
	}
	return mp3FrameInfo{
		version:       version,
		sampleRateIdx: srIdx,
		frameLen:      frameLen,
		gomp3FrameLen: gomp3Len,
	}, true
}

func matchSecondMP3Frame(buf []byte, pos int, first mp3FrameInfo) bool {
	candidates := [2]int{pos + first.gomp3FrameLen, pos + first.frameLen}
	for idx, nextPos := range candidates {
		if idx == 1 && nextPos == candidates[0] {
			continue
		}
		if nextPos+4 <= len(buf) {
			second, ok := parseMP3FrameHeader(buf[nextPos:])
			if ok && second.version == first.version && second.sampleRateIdx == first.sampleRateIdx {
				return true
			}
		}
	}
	return false
}

func findMP3SyncInBuffer(buf []byte, allowSingle bool) (pos int, verified bool, ok bool) {
	firstMpeg12 := -1
	firstAny := -1
	limit := len(buf) - 4
	for i := 0; i <= limit; i++ {
		if buf[i] != 0xFF || (buf[i+1]&0xE0) != 0xE0 {
			continue
		}
		info, valid := parseMP3FrameHeader(buf[i:])
		if !valid {
			continue
		}
		if info.version == 2 || info.version == 3 {
			if firstMpeg12 < 0 {
				firstMpeg12 = i
			}
			if matchSecondMP3Frame(buf, i, info) {
				return i, true, true
			}
		} else if firstAny < 0 {
			firstAny = i
		}
	}
	if allowSingle {
		if firstMpeg12 >= 0 {
			return firstMpeg12, false, true
		}
		if firstAny >= 0 {
			return firstAny, false, true
		}
	}
	return -1, false, false
}

func alignMP3Reader(r io.ReadCloser) (io.ReadCloser, error) {
	if r == nil {
		return nil, errors.New("nil mp3 reader")
	}
	if rs, ok := r.(io.ReadSeeker); ok {
		id3End, err := skipID3v2Offset(rs)
		if err != nil {
			return nil, err
		}
		if _, err := rs.Seek(id3End, io.SeekStart); err != nil {
			return nil, err
		}
		buf := make([]byte, 0, mp3ProbeReadStep)
		tmp := make([]byte, mp3ProbeReadStep)
		atEOF := false
		for len(buf) < maxMP3ScanBytes {
			n, rerr := rs.Read(tmp)
			if n > 0 {
				buf = append(buf, tmp[:n]...)
			}
			if rerr == io.EOF {
				atEOF = true
			} else if rerr != nil {
				return nil, rerr
			}
			pos, verified, found := findMP3SyncInBuffer(buf, atEOF)
			if found && (verified || atEOF) {
				alignedOff := id3End + int64(pos)
				if _, serr := rs.Seek(alignedOff, io.SeekStart); serr != nil {
					return nil, serr
				}
				if alignedOff == 0 {
					return r, nil
				}
				return &offsetReadSeekCloser{rs: rs, closer: r, base: alignedOff}, nil
			}
			if atEOF {
				break
			}
		}
		if pos, _, found := findMP3SyncInBuffer(buf, true); found {
			alignedOff := id3End + int64(pos)
			if _, serr := rs.Seek(alignedOff, io.SeekStart); serr != nil {
				return nil, serr
			}
			if alignedOff == 0 {
				return r, nil
			}
			return &offsetReadSeekCloser{rs: rs, closer: r, base: alignedOff}, nil
		}
		return nil, errors.New("mp3: no valid layer3 frame header found")
	}

	seq, err := skipID3v2Sequential(r)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 0, mp3ProbeReadStep)
	tmp := make([]byte, mp3ProbeReadStep)
	atEOF := false
	for len(buf) < maxMP3ScanBytes {
		n, rerr := seq.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
		}
		if rerr == io.EOF {
			atEOF = true
		} else if rerr != nil {
			return nil, rerr
		}
		pos, verified, found := findMP3SyncInBuffer(buf, atEOF)
		if found && (verified || atEOF) {
			return prependReadCloser(buf[pos:], seq), nil
		}
		if atEOF {
			break
		}
	}
	if pos, _, found := findMP3SyncInBuffer(buf, true); found {
		return prependReadCloser(buf[pos:], seq), nil
	}
	return nil, errors.New("mp3: no valid layer3 frame header found")
}

func isValidADTSProbe(b []byte) bool {
	if len(b) < 2 || b[0] != 0xFF || (b[1]&0xF6) != 0xF0 {
		return false
	}
	if len(b) < 7 {
		return true
	}
	sampleFreqIdx := (b[2] >> 2) & 0x0F
	if sampleFreqIdx >= 13 {
		return false
	}
	frameLen := ((int(b[3]) & 0x03) << 11) | (int(b[4]) << 3) | ((int(b[5]) & 0xE0) >> 5)
	return frameLen >= 7
}

func detectMagicFormat(payload []byte) (string, bool) {
	if len(payload) >= len(asfHeaderMagic) && bytes.HasPrefix(payload, asfHeaderMagic) {
		return "wma", true
	}
	if len(payload) >= 8 && bytes.Equal(payload[4:8], []byte("ftyp")) {
		return "m4a", true
	}
	if len(payload) >= 4 {
		if bytes.HasPrefix(payload, []byte("fLaC")) {
			return "flac", true
		}
		if bytes.HasPrefix(payload, []byte("OggS")) {
			head := payload
			if len(head) > 64 {
				head = head[:64]
			}
			if bytes.Contains(head, []byte("OpusHead")) {
				return "opus", true
			}
			return "ogg", true
		}
		if bytes.HasPrefix(payload, []byte("RIFF")) {
			return "wav", true
		}
		if bytes.HasPrefix(payload, []byte("MAC ")) {
			return "ape", true
		}
	}
	if isValidADTSProbe(payload) {
		return "aac", true
	}
	if len(payload) >= 4 {
		if _, ok := parseMP3FrameHeader(payload[:4]); ok {
			return "mp3", true
		}
	}
	if _, _, ok := findMP3SyncInBuffer(payload, false); ok {
		return "mp3", true
	}
	return "", false
}

func detectFormatHint(extHint, rawURL string) (string, bool) {
	hint := strings.ToLower(strings.TrimSpace(extHint))
	switch hint {
	case "flac", "ogg", "wav", "mp3", "m4a", "aac", "wma", "opus", "ape":
		return hint, true
	case "mp4":
		return "m4a", true
	case "asf":
		return "wma", true
	}
	lowerURL := strings.ToLower(rawURL)
	pathOnly := lowerURL
	if idx := strings.IndexByte(pathOnly, '?'); idx >= 0 {
		pathOnly = pathOnly[:idx]
	}
	for _, candidate := range []string{pathOnly, lowerURL} {
		switch {
		case strings.Contains(candidate, ".flac"):
			return "flac", true
		case strings.Contains(candidate, ".m4a"), strings.Contains(candidate, ".mp4"):
			return "m4a", true
		case strings.Contains(candidate, ".aac"):
			return "aac", true
		case strings.Contains(candidate, ".wma"), strings.Contains(candidate, ".asf"):
			return "wma", true
		case strings.Contains(candidate, ".opus"):
			return "opus", true
		case strings.Contains(candidate, ".ape"):
			return "ape", true
		case strings.Contains(candidate, ".ogg"):
			return "ogg", true
		case strings.Contains(candidate, ".wav"):
			return "wav", true
		case strings.Contains(candidate, ".mp3"):
			return "mp3", true
		}
	}
	return "", false
}

func detectFormat(hdr []byte, extHint, rawURL string) string {
	payload, _, incompleteID3 := skipID3v2Slice(hdr)
	if !incompleteID3 && len(payload) > 0 {
		if fmtKind, ok := detectMagicFormat(payload); ok {
			return fmtKind
		}
	}
	if fmtKind, ok := detectFormatHint(extHint, rawURL); ok {
		return fmtKind
	}
	return "mp3"
}

func detectFormatFromSeeker(rs io.ReadSeeker, extHint, rawURL string) (string, int64) {
	if rs == nil {
		return detectFormat(nil, extHint, rawURL), 0
	}
	id3End, err := skipID3v2Offset(rs)
	if err != nil {
		_, _ = rs.Seek(0, io.SeekStart)
		return detectFormat(nil, extHint, rawURL), 0
	}
	if _, err := rs.Seek(id3End, io.SeekStart); err != nil {
		_, _ = rs.Seek(0, io.SeekStart)
		return detectFormat(nil, extHint, rawURL), id3End
	}
	probe := make([]byte, 32*1024)
	n, _ := io.ReadFull(rs, probe)
	_, _ = rs.Seek(0, io.SeekStart)
	if fmtKind, ok := detectMagicFormat(probe[:n]); ok {
		return fmtKind, id3End
	}
	if fmtKind, ok := detectFormatHint(extHint, rawURL); ok {
		return fmtKind, id3End
	}
	return "mp3", id3End
}

func detectID3OffsetFromPF(ctx context.Context, pf *progressiveFile) int64 {
	if pf == nil {
		return 0
	}
	var (
		off int64
		hdr [10]byte
	)
	for i := 0; i < maxID3Tags; i++ {
		if off+10 > maxID3ProbeWait {
			break
		}
		if !pf.isEOF() && pf.writtenBytes() < off+10 {
			_ = pf.waitForBytesTimeout(ctx, off+10, 2*time.Second)
		}
		n, _ := pf.readAtNonBlocking(hdr[:], off)
		if n < 10 {
			break
		}
		tagLen, ok := parseID3v2TagLen(hdr[:n])
		if !ok || tagLen <= 10 || off+tagLen > maxID3ProbeWait {
			break
		}
		off += tagLen
	}
	return off
}

func detectFormatFromPF(ctx context.Context, pf *progressiveFile, extHint, rawURL string) string {
	if pf == nil {
		return detectFormat(nil, extHint, rawURL)
	}
	var (
		off int64
		hdr [10]byte
	)
	for i := 0; i < maxID3Tags; i++ {
		if off+10 > maxID3ProbeWait {
			break
		}
		if !pf.isEOF() && pf.writtenBytes() < off+10 {
			_ = pf.waitForBytesTimeout(ctx, off+10, 5*time.Second)
		}
		n, _ := pf.readAtNonBlocking(hdr[:], off)
		if n < 10 {
			break
		}
		tagLen, ok := parseID3v2TagLen(hdr[:n])
		if !ok || tagLen <= 10 || off+tagLen > maxID3ProbeWait {
			break
		}
		off += tagLen
	}

	if !pf.isEOF() && pf.writtenBytes() < off+64 {
		_ = pf.waitForBytesTimeout(ctx, off+64, 5*time.Second)
	}
	probeLen := 32 * 1024
	if off > 0 && !pf.isEOF() && pf.writtenBytes() < off+4096 {
		_ = pf.waitForBytesTimeout(ctx, off+4096, 1500*time.Millisecond)
	}
	probe := make([]byte, probeLen)
	n, _ := pf.readAtNonBlocking(probe, off)
	if n > 0 {
		if fmtKind, ok := detectMagicFormat(probe[:n]); ok {
			return fmtKind
		}
	}
	if fmtKind, ok := detectFormatHint(extHint, rawURL); ok {
		return fmtKind
	}
	return "mp3"
}
