package player

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/gopxl/beep/v2"
	aacpcm "github.com/tphakala/go-aac/pcm"
	"github.com/tphakala/go-m4a"
	"github.com/tphakala/go-m4a/aacm4a"
)

const (
	aacFrameSamples   = 1024
	maxM4AMemoryBytes = 256 << 20
)

func decodeM4A(r io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error) {
	if r == nil {
		return nil, beep.Format{}, errors.New("nil m4a/aac reader")
	}

	var (
		rs    io.ReadSeeker
		closeFn = func() error { return r.Close() }
	)
	if directRS, ok := r.(io.ReadSeeker); ok {
		rs = directRS
	} else {
		buf, err := io.ReadAll(io.LimitReader(r, maxM4AMemoryBytes+1))
		_ = r.Close()
		if err != nil {
			return nil, beep.Format{}, err
		}
		if len(buf) > maxM4AMemoryBytes {
			return nil, beep.Format{}, fmt.Errorf("m4a stream exceeds %d bytes", maxM4AMemoryBytes)
		}
		rs = bytes.NewReader(buf)
		closeFn = func() error { return nil }
	}

	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		_ = closeFn()
		return nil, beep.Format{}, err
	}
	var hdr [12]byte
	n, _ := io.ReadFull(rs, hdr[:])
	_, _ = rs.Seek(0, io.SeekStart)

	if !isMP4BoxHeader(hdr[:n]) && isADTSHeader(hdr[:n]) {
		s, fmtInfo, err := decodeADTSStream(rs, closeFn)
		if err != nil {
			_ = closeFn()
			return nil, beep.Format{}, err
		}
		return s, fmtInfo, nil
	}

	dec, info, err := aacm4a.NewSeekableDecoder(rs)
	if err == nil {
		return newM4AContainerStreamer(dec, info, closeFn)
	}

	// Fallback: if an ADTS .aac stream (optionally with an ID3 tag) was labeled .m4a without an ftyp box.
	if !isMP4BoxHeader(hdr[:n]) {
		if _, seekErr := rs.Seek(0, io.SeekStart); seekErr == nil {
			if s, fmtInfo, adtsErr := decodeADTSStream(rs, closeFn); adtsErr == nil {
				return s, fmtInfo, nil
			}
		}
	}

	_ = closeFn()
	return nil, beep.Format{}, err
}

func isMP4BoxHeader(hdr []byte) bool {
	return len(hdr) >= 8 && bytes.Equal(hdr[4:8], []byte("ftyp"))
}

func isADTSHeader(hdr []byte) bool {
	return len(hdr) >= 2 && hdr[0] == 0xFF && (hdr[1]&0xF6) == 0xF0
}

type m4aContainerStreamer struct {
	dec          *aacm4a.Decoder
	closeFn      func() error
	channels     int
	frameCount   int
	encoderDelay int64
	length       int
	pos          int
	pendingSkip  int
	buf          []byte
	err          error
	closed       bool
}

func newM4AContainerStreamer(dec *aacm4a.Decoder, info m4a.Info, closeFn func() error) (*m4aContainerStreamer, beep.Format, error) {
	if info.SampleRate <= 0 || info.Channels <= 0 {
		return nil, beep.Format{}, fmt.Errorf("invalid m4a stream metadata: rate=%d ch=%d", info.SampleRate, info.Channels)
	}
	totalRaw := int64(info.FrameCount) * aacFrameSamples
	delay := max(int64(0), info.EncoderDelay)
	if totalRaw > 0 && delay > totalRaw {
		delay = totalRaw
	}

	presented := int(max(int64(0), totalRaw-delay))
	if info.Duration > 0 {
		durSamples := int(math.Round(info.Duration.Seconds() * float64(info.SampleRate)))
		if durSamples >= 0 && (totalRaw == 0 || durSamples <= int(totalRaw-delay)) {
			presented = durSamples
		}
	}

	s := &m4aContainerStreamer{
		dec:          dec,
		closeFn:      closeFn,
		channels:     info.Channels,
		frameCount:   info.FrameCount,
		encoderDelay: delay,
		length:       presented,
	}
	if err := s.Seek(0); err != nil && !errors.Is(err, m4a.ErrOutOfRange) {
		return nil, beep.Format{}, err
	}
	fmtInfo := beep.Format{
		SampleRate:  beep.SampleRate(info.SampleRate),
		NumChannels: 2,
		Precision:   2,
	}
	return s, fmtInfo, nil
}

func (s *m4aContainerStreamer) Stream(samples [][2]float64) (int, bool) {
	if s.closed || s.err != nil || s.pos >= s.length || len(samples) == 0 {
		return 0, false
	}
	stride := s.channels * 2
	if err := s.consumePendingSkip(stride); err != nil {
		s.err = err
		return 0, false
	}

	remaining := s.length - s.pos
	wantFrames := min(len(samples), remaining)
	needBytes := wantFrames * stride
	if cap(s.buf) < needBytes {
		s.buf = make([]byte, needBytes)
	} else {
		s.buf = s.buf[:needBytes]
	}

	totalRead := 0
	for totalRead < needBytes {
		// Read aligned to whole inter-channel sample boundaries where possible.
		n, err := s.dec.Read(s.buf[totalRead:needBytes])
		totalRead += n
		if err != nil {
			if err != io.EOF {
				s.err = err
			}
			break
		}
	}

	decodedFrames := totalRead / stride
	decodeS16ToStereo(s.buf[:decodedFrames*stride], s.channels, samples[:decodedFrames])
	s.pos += decodedFrames
	if decodedFrames == 0 {
		return 0, false
	}
	return decodedFrames, true
}

func (s *m4aContainerStreamer) consumePendingSkip(stride int) error {
	if s.pendingSkip <= 0 {
		return nil
	}
	discard := make([]byte, min(s.pendingSkip*stride, 8192))
	discard = discard[:(len(discard)/stride)*stride]
	if len(discard) == 0 {
		discard = make([]byte, stride)
	}
	remBytes := s.pendingSkip * stride
	for remBytes > 0 {
		chunk := discard
		if remBytes < len(chunk) {
			chunk = discard[:remBytes]
		}
		n, err := s.dec.Read(chunk)
		remBytes -= n
		if err != nil {
			if err == io.EOF {
				s.pos = s.length
				s.pendingSkip = 0
				return nil
			}
			return err
		}
	}
	s.pendingSkip = 0
	return nil
}

func (s *m4aContainerStreamer) Err() error {
	return s.err
}

func (s *m4aContainerStreamer) Len() int {
	return s.length
}

func (s *m4aContainerStreamer) Position() int {
	return s.pos
}

func (s *m4aContainerStreamer) Seek(p int) error {
	if s.closed {
		return errors.New("m4a stream closed")
	}
	if p < 0 {
		p = 0
	}
	if p > s.length {
		p = s.length
	}
	if s.frameCount == 0 || p == s.length {
		s.pos = p
		s.pendingSkip = 0
		s.err = nil
		return nil
	}

	rawTarget := s.encoderDelay + int64(p)
	frameIdx := int(rawTarget / aacFrameSamples)
	if frameIdx >= s.frameCount {
		frameIdx = s.frameCount - 1
	}
	if err := s.dec.SeekSample(frameIdx); err != nil {
		return err
	}
	s.pos = p
	s.pendingSkip = int(rawTarget - int64(frameIdx)*aacFrameSamples)
	s.err = nil
	return nil
}

func (s *m4aContainerStreamer) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.closeFn != nil {
		return s.closeFn()
	}
	return nil
}

type adtsFrameIndex struct {
	offsets []int64
}

func scanADTSFrames(rs io.ReadSeeker) adtsFrameIndex {
	var idx adtsFrameIndex
	pos, err := rs.Seek(0, io.SeekStart)
	if err != nil || pos != 0 {
		return idx
	}
	var hdr [10]byte
	if _, err := io.ReadFull(rs, hdr[:10]); err == nil && string(hdr[:3]) == "ID3" {
		id3Len := (int64(hdr[6]&0x7F) << 21) |
			(int64(hdr[7]&0x7F) << 14) |
			(int64(hdr[8]&0x7F) << 7) |
			int64(hdr[9]&0x7F)
		pos = 10 + id3Len
	} else {
		pos = 0
	}

	var adtsHdr [7]byte
	for len(idx.offsets) < 1_000_000 {
		if _, err := rs.Seek(pos, io.SeekStart); err != nil {
			break
		}
		if _, err := io.ReadFull(rs, adtsHdr[:]); err != nil {
			break
		}
		if !isADTSHeader(adtsHdr[:2]) {
			break
		}
		frameLen := ((int(adtsHdr[3]) & 0x03) << 11) |
			(int(adtsHdr[4]) << 3) |
			((int(adtsHdr[5]) & 0xE0) >> 5)
		if frameLen < 7 {
			break
		}
		idx.offsets = append(idx.offsets, pos)
		pos += int64(frameLen)
	}
	_, _ = rs.Seek(0, io.SeekStart)
	return idx
}

type adtsStreamer struct {
	rs          io.ReadSeeker
	dec         *aacpcm.Decoder
	closeFn     func() error
	channels    int
	frames      adtsFrameIndex
	length      int
	pos         int
	pendingSkip int
	buf         []byte
	err         error
	closed      bool
}

func decodeADTSStream(rs io.ReadSeeker, closeFn func() error) (beep.StreamSeekCloser, beep.Format, error) {
	frames := scanADTSFrames(rs)
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return nil, beep.Format{}, err
	}
	dec, err := aacpcm.NewDecoder(rs)
	if err != nil {
		return nil, beep.Format{}, err
	}
	info := dec.Info()
	if info.SampleRate <= 0 || info.Channels <= 0 {
		return nil, beep.Format{}, fmt.Errorf("invalid aac stream metadata: rate=%d ch=%d", info.SampleRate, info.Channels)
	}
	s := &adtsStreamer{
		rs:       rs,
		dec:      dec,
		closeFn:  closeFn,
		channels: info.Channels,
		frames:   frames,
		length:   len(frames.offsets) * aacFrameSamples,
	}
	fmtInfo := beep.Format{
		SampleRate:  beep.SampleRate(info.SampleRate),
		NumChannels: 2,
		Precision:   2,
	}
	return s, fmtInfo, nil
}

func (s *adtsStreamer) Stream(samples [][2]float64) (int, bool) {
	if s.closed || s.err != nil || len(samples) == 0 {
		return 0, false
	}
	if s.length > 0 && s.pos >= s.length {
		return 0, false
	}
	stride := s.channels * 2
	for s.pendingSkip > 0 {
		discard := make([]byte, min(s.pendingSkip*stride, 8192))
		discard = discard[:(len(discard)/stride)*stride]
		n, err := s.dec.Read(discard)
		s.pendingSkip -= n / stride
		if err != nil {
			if err != io.EOF {
				s.err = err
			}
			return 0, false
		}
	}

	wantFrames := len(samples)
	if s.length > 0 && wantFrames > s.length-s.pos {
		wantFrames = s.length - s.pos
	}
	needBytes := wantFrames * stride
	if cap(s.buf) < needBytes {
		s.buf = make([]byte, needBytes)
	} else {
		s.buf = s.buf[:needBytes]
	}

	totalRead := 0
	for totalRead < needBytes {
		n, err := s.dec.Read(s.buf[totalRead:needBytes])
		totalRead += n
		if err != nil {
			if err != io.EOF {
				s.err = err
			}
			break
		}
	}

	decodedFrames := totalRead / stride
	decodeS16ToStereo(s.buf[:decodedFrames*stride], s.channels, samples[:decodedFrames])
	s.pos += decodedFrames
	if decodedFrames == 0 {
		return 0, false
	}
	return decodedFrames, true
}

func (s *adtsStreamer) Err() error {
	return s.err
}

func (s *adtsStreamer) Len() int {
	return s.length
}

func (s *adtsStreamer) Position() int {
	return s.pos
}

func (s *adtsStreamer) Seek(p int) error {
	if s.closed {
		return errors.New("aac stream closed")
	}
	if p < 0 {
		p = 0
	}
	if s.length > 0 && p > s.length {
		p = s.length
	}
	if p == 0 {
		if _, err := s.rs.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := s.dec.Reset(s.rs); err != nil {
			return err
		}
		s.pos = 0
		s.pendingSkip = 0
		s.err = nil
		return nil
	}
	if len(s.frames.offsets) == 0 {
		return errors.New("aac stream does not support random seek")
	}
	if p == s.length {
		s.pos = p
		s.pendingSkip = 0
		s.err = nil
		return nil
	}

	frameIdx := min(p/aacFrameSamples, len(s.frames.offsets)-1)
	startFrame := max(0, frameIdx-2) // 2 frames pre-roll for MDCT overlap-add
	if _, err := s.rs.Seek(s.frames.offsets[startFrame], io.SeekStart); err != nil {
		return err
	}
	if err := s.dec.Reset(s.rs); err != nil {
		return err
	}
	s.pos = p
	s.pendingSkip = p - startFrame*aacFrameSamples
	s.err = nil
	return nil
}

func (s *adtsStreamer) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.closeFn != nil {
		return s.closeFn()
	}
	return nil
}

func decodeS16ToStereo(pcm []byte, channels int, dst [][2]float64) {
	if channels <= 0 || len(dst) == 0 {
		return
	}
	const scale = 1.0 / 32768.0
	stride := channels * 2
	for i := range dst {
		off := i * stride
		l := float64(int16(binary.LittleEndian.Uint16(pcm[off:off+2]))) * scale
		var r float64
		if channels == 1 {
			r = l
		} else {
			r = float64(int16(binary.LittleEndian.Uint16(pcm[off+2:off+4]))) * scale
		}
		dst[i][0] = l
		dst[i][1] = r
	}
}
