package player

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/effects"
	"github.com/gopxl/beep/v2/flac"
	"github.com/gopxl/beep/v2/mp3"
	"github.com/gopxl/beep/v2/speaker"
	"github.com/gopxl/beep/v2/vorbis"
	"github.com/gopxl/beep/v2/wav"
)

const outputSampleRate = beep.SampleRate(44100)

type Engine struct {
	mu          sync.Mutex
	speakerOpMu sync.Mutex
	gen         atomic.Uint64
	playing     atomic.Bool
	speakerInit bool

	ctrl       *beep.Ctrl
	vol        *effects.Volume
	streamer   beep.StreamSeekCloser
	format     beep.Format
	streamFile *progressiveFile
	cancelDL   context.CancelFunc

	pendingCancel context.CancelFunc
	pendingFile   *progressiveFile

	volumeLevel float64
	durationMs  int64
	onEnded     func()
	systemProxy atomic.Bool
	httpTrans   *http.Transport
	httpClient  *http.Client
}

type detachedState struct {
	speakerInit   bool
	cancelDL      context.CancelFunc
	pendingCancel context.CancelFunc
	streamFile    *progressiveFile
	pendingFile   *progressiveFile
	streamer      beep.StreamSeekCloser
}

func NewEngine(initialVolume float64, onEnded func()) *Engine {
	if initialVolume < 0 {
		initialVolume = 0
	}
	if initialVolume > 1 {
		initialVolume = 1
	}
	tr := &http.Transport{
		ResponseHeaderTimeout: 20 * time.Second,
	}
	e := &Engine{
		volumeLevel: initialVolume,
		onEnded:     onEnded,
		httpTrans:   tr,
	}
	tr.Proxy = func(req *http.Request) (*url.URL, error) {
		if e.systemProxy.Load() {
			return http.ProxyFromEnvironment(req)
		}
		return nil, nil
	}
	e.httpClient = &http.Client{
		Timeout:   0,
		Transport: tr,
	}
	return e
}

// SetProxyMode configures whether audio downloads use system proxy env vars or connect directly.
func (e *Engine) SetProxyMode(mode string) {
	useSys := mode == "system"
	if e.systemProxy.Swap(useSys) != useSys && e.httpTrans != nil {
		e.httpTrans.CloseIdleConnections()
	}
}

func (e *Engine) ensureSpeaker() error {
	e.speakerOpMu.Lock()
	defer e.speakerOpMu.Unlock()

	e.mu.Lock()
	alreadyInit := e.speakerInit
	e.mu.Unlock()
	if alreadyInit {
		return nil
	}
	if err := speaker.Init(outputSampleRate, outputSampleRate.N(120*time.Millisecond)); err != nil {
		return err
	}
	e.mu.Lock()
	e.speakerInit = true
	e.mu.Unlock()
	return nil
}

func volumeToGain(v float64) (gain float64, silent bool) {
	if v <= 0.001 {
		return 0, true
	}
	if v > 1 {
		v = 1
	}
	// Base 2: -5..0 gives smooth perceptual curve.
	return math.Log2(v) * 1.5, false
}

func (e *Engine) SetVolume(v float64) {
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	e.mu.Lock()
	e.volumeLevel = v
	vol := e.vol
	curGen := e.gen.Load()
	e.mu.Unlock()

	if vol != nil {
		gain, silent := volumeToGain(v)
		speaker.Lock()
		if e.gen.Load() == curGen {
			vol.Volume = gain
			vol.Silent = silent
		}
		speaker.Unlock()
	}
}

func (e *Engine) Volume() float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.volumeLevel
}

func (e *Engine) IsPlaying() bool {
	return e.playing.Load()
}

func (e *Engine) PlayURL(rawURL, extHint string, fallbackDurationMs int64) error {
	ctx, cancel := context.WithCancel(context.Background())

	e.mu.Lock()
	myGen := e.gen.Add(1)
	prev := e.detachLocked()
	e.pendingCancel = cancel
	volLevel := e.volumeLevel
	e.durationMs = fallbackDurationMs
	e.mu.Unlock()

	e.cleanupDetached(prev)

	if err := e.ensureSpeaker(); err != nil {
		cancel()
		e.clearPendingIfGen(myGen)
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		cancel()
		e.clearPendingIfGen(myGen)
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	resp, err := e.httpClient.Do(req)
	if err != nil {
		cancel()
		e.clearPendingIfGen(myGen)
		if e.gen.Load() != myGen {
			return nil
		}
		return err
	}
	if resp.StatusCode >= 400 {
		resp.Body.Close()
		cancel()
		e.clearPendingIfGen(myGen)
		return fmt.Errorf("audio download http %d", resp.StatusCode)
	}

	pf, err := newProgressiveFile(resp.ContentLength)
	if err != nil {
		resp.Body.Close()
		cancel()
		e.clearPendingIfGen(myGen)
		return err
	}

	e.mu.Lock()
	if e.gen.Load() != myGen {
		e.mu.Unlock()
		resp.Body.Close()
		cancel()
		_ = pf.Close()
		return nil
	}
	e.pendingFile = pf
	e.mu.Unlock()

	go func() {
		defer resp.Body.Close()
		pf.consume(ctx, resp.Body)
	}()

	// Wait until enough header bytes are buffered or EOF/error occurs.
	if err := pf.waitForBytes(ctx, 96*1024); err != nil {
		cancel()
		_ = pf.Close()
		e.clearPendingIfGen(myGen)
		if e.gen.Load() != myGen {
			return nil
		}
		return err
	}

	if e.gen.Load() != myGen {
		cancel()
		_ = pf.Close()
		return nil
	}

	formatKind := detectFormat(pf.peekHeader(), extHint, rawURL)
	_, _ = pf.Seek(0, io.SeekStart)

	var (
		decoded beep.StreamSeekCloser
		format  beep.Format
	)
	switch formatKind {
	case "flac":
		decoded, format, err = flac.Decode(pf)
	case "ogg":
		decoded, format, err = vorbis.Decode(pf)
	case "wav":
		decoded, format, err = wav.Decode(pf)
	default:
		decoded, format, err = mp3.Decode(pf)
	}
	if err != nil {
		cancel()
		_ = pf.Close()
		e.clearPendingIfGen(myGen)
		if e.gen.Load() != myGen {
			return nil
		}
		return fmt.Errorf("decode %s failed: %w", formatKind, err)
	}

	var root beep.Streamer = decoded
	if format.SampleRate != outputSampleRate && format.SampleRate > 0 {
		root = beep.Resample(4, format.SampleRate, outputSampleRate, decoded)
	}
	gain, silent := volumeToGain(volLevel)
	vol := &effects.Volume{
		Streamer: root,
		Base:     2,
		Volume:   gain,
		Silent:   silent,
	}
	ctrl := &beep.Ctrl{
		Streamer: vol,
		Paused:   false,
	}

	e.speakerOpMu.Lock()
	defer e.speakerOpMu.Unlock()

	e.mu.Lock()
	if e.gen.Load() != myGen {
		e.mu.Unlock()
		cancel()
		_ = decoded.Close()
		_ = pf.Close()
		return nil
	}
	e.pendingCancel = nil
	e.pendingFile = nil
	e.cancelDL = cancel
	e.streamFile = pf
	e.streamer = decoded
	e.format = format
	e.vol = vol
	e.ctrl = ctrl
	e.playing.Store(true)
	if format.SampleRate > 0 && decoded.Len() > 0 {
		e.durationMs = format.SampleRate.D(decoded.Len()).Milliseconds()
	}
	cb := e.onEnded
	e.mu.Unlock()

	speaker.Play(beep.Seq(ctrl, beep.Callback(func() {
		if e.gen.Load() == myGen {
			e.playing.Store(false)
			if cb != nil {
				go cb()
			}
		}
	})))

	return nil
}

func (e *Engine) clearPendingIfGen(gen uint64) {
	e.mu.Lock()
	if e.gen.Load() == gen {
		e.pendingCancel = nil
		e.pendingFile = nil
	}
	e.mu.Unlock()
}

func (e *Engine) Pause() {
	e.mu.Lock()
	ctrl := e.ctrl
	curGen := e.gen.Load()
	if ctrl != nil {
		e.playing.Store(false)
	}
	e.mu.Unlock()
	if ctrl != nil {
		speaker.Lock()
		if e.gen.Load() == curGen {
			ctrl.Paused = true
		}
		speaker.Unlock()
	}
}

func (e *Engine) Resume() {
	e.mu.Lock()
	ctrl := e.ctrl
	curGen := e.gen.Load()
	if ctrl != nil {
		e.playing.Store(true)
	}
	e.mu.Unlock()
	if ctrl != nil {
		speaker.Lock()
		if e.gen.Load() == curGen {
			ctrl.Paused = false
		}
		speaker.Unlock()
	}
}

func (e *Engine) Toggle() bool {
	e.mu.Lock()
	playing := e.playing.Load()
	ctrl := e.ctrl
	e.mu.Unlock()
	if ctrl == nil {
		return false
	}
	if playing {
		e.Pause()
		return false
	}
	e.Resume()
	return true
}

func (e *Engine) SeekMs(ms int64) error {
	if ms < 0 {
		ms = 0
	}
	e.mu.Lock()
	st := e.streamer
	fmtInfo := e.format
	curGen := e.gen.Load()
	e.mu.Unlock()
	if st == nil || fmtInfo.SampleRate <= 0 {
		return nil
	}
	target := fmtInfo.SampleRate.N(time.Duration(ms) * time.Millisecond)
	speaker.Lock()
	if e.gen.Load() != curGen {
		speaker.Unlock()
		return nil
	}
	maxLen := st.Len()
	if maxLen > 0 && target >= maxLen {
		target = maxLen - 1
	}
	if target < 0 {
		target = 0
	}
	err := st.Seek(target)
	speaker.Unlock()
	return err
}

func (e *Engine) PositionMs() (posMs int64, durMs int64, playing bool) {
	e.mu.Lock()
	st := e.streamer
	fmtInfo := e.format
	playing = e.playing.Load()
	durMs = e.durationMs
	curGen := e.gen.Load()
	e.mu.Unlock()
	if st == nil || fmtInfo.SampleRate <= 0 {
		return 0, durMs, playing
	}
	speaker.Lock()
	if e.gen.Load() != curGen {
		speaker.Unlock()
		return 0, durMs, false
	}
	pos := st.Position()
	total := st.Len()
	speaker.Unlock()
	posMs = fmtInfo.SampleRate.D(pos).Milliseconds()
	if total > 0 {
		durMs = fmtInfo.SampleRate.D(total).Milliseconds()
	}
	return posMs, durMs, playing
}

func (e *Engine) Stop() {
	e.mu.Lock()
	e.gen.Add(1)
	d := e.detachLocked()
	e.mu.Unlock()
	e.cleanupDetached(d)
}

func (e *Engine) Close() {
	e.Stop()
	e.speakerOpMu.Lock()
	e.mu.Lock()
	spkInit := e.speakerInit
	e.speakerInit = false
	e.mu.Unlock()
	if spkInit {
		speaker.Close()
	}
	e.speakerOpMu.Unlock()
}

func (e *Engine) detachLocked() detachedState {
	e.playing.Store(false)
	d := detachedState{
		speakerInit:   e.speakerInit,
		cancelDL:      e.cancelDL,
		pendingCancel: e.pendingCancel,
		streamFile:    e.streamFile,
		pendingFile:   e.pendingFile,
		streamer:      e.streamer,
	}
	e.cancelDL = nil
	e.pendingCancel = nil
	e.streamFile = nil
	e.pendingFile = nil
	e.streamer = nil
	e.ctrl = nil
	e.vol = nil
	return d
}

func (e *Engine) cleanupDetached(d detachedState) {
	// Cancel downloads and close progressiveFiles BEFORE speaker.Clear() so any
	// audio/seek goroutine holding speaker.mu unblocks from p.cond.Wait() immediately.
	if d.cancelDL != nil {
		d.cancelDL()
	}
	if d.pendingCancel != nil {
		d.pendingCancel()
	}
	if d.streamFile != nil {
		_ = d.streamFile.Close()
	}
	if d.pendingFile != nil && d.pendingFile != d.streamFile {
		_ = d.pendingFile.Close()
	}
	if d.speakerInit {
		e.speakerOpMu.Lock()
		speaker.Clear()
		e.speakerOpMu.Unlock()
	}
	if d.streamer != nil {
		_ = d.streamer.Close()
	}
}

func detectFormat(hdr []byte, extHint, rawURL string) string {
	if len(hdr) >= 4 {
		if bytes.HasPrefix(hdr, []byte("fLaC")) {
			return "flac"
		}
		if bytes.HasPrefix(hdr, []byte("OggS")) {
			return "ogg"
		}
		if bytes.HasPrefix(hdr, []byte("RIFF")) {
			return "wav"
		}
		if bytes.HasPrefix(hdr, []byte("ID3")) {
			return "mp3"
		}
	}
	hint := strings.ToLower(extHint)
	if hint == "flac" || hint == "ogg" || hint == "wav" || hint == "mp3" {
		return hint
	}
	lowerURL := strings.ToLower(rawURL)
	switch {
	case strings.Contains(lowerURL, ".flac"):
		return "flac"
	case strings.Contains(lowerURL, ".ogg"):
		return "ogg"
	case strings.Contains(lowerURL, ".wav"):
		return "wav"
	default:
		return "mp3"
	}
}

// progressiveFile provides thread-safe io.ReadSeekCloser over an actively downloading temp file.
type progressiveFile struct {
	mu        sync.Mutex
	cond      *sync.Cond
	file      *os.File
	path      string
	pos       int64
	written   int64
	totalSize int64
	eof       bool
	dlErr     error
	closed    bool
}

func newProgressiveFile(contentLength int64) (*progressiveFile, error) {
	f, err := os.CreateTemp("", "musicfox-audio-*.tmp")
	if err != nil {
		return nil, err
	}
	pf := &progressiveFile{
		file:      f,
		path:      f.Name(),
		totalSize: contentLength,
	}
	pf.cond = sync.NewCond(&pf.mu)
	return pf, nil
}

func (p *progressiveFile) consume(ctx context.Context, r io.Reader) {
	buf := make([]byte, 32*1024)
	for {
		if ctx.Err() != nil {
			p.mu.Lock()
			p.dlErr = ctx.Err()
			p.eof = true
			p.cond.Broadcast()
			p.mu.Unlock()
			return
		}
		n, err := r.Read(buf)
		if n > 0 {
			p.mu.Lock()
			if !p.closed && p.file != nil {
				_, _ = p.file.Seek(p.written, io.SeekStart)
				wn, werr := p.file.Write(buf[:n])
				p.written += int64(wn)
				if werr != nil && p.dlErr == nil {
					p.dlErr = werr
				}
				p.cond.Broadcast()
			}
			p.mu.Unlock()
		}
		if err != nil {
			p.mu.Lock()
			if err != io.EOF {
				p.dlErr = err
			}
			if p.totalSize <= 0 {
				p.totalSize = p.written
			}
			p.eof = true
			p.cond.Broadcast()
			p.mu.Unlock()
			return
		}
	}
}

func (p *progressiveFile) waitForBytes(ctx context.Context, minBytes int64) error {
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			p.mu.Lock()
			p.cond.Broadcast()
			p.mu.Unlock()
		case <-done:
		}
	}()

	p.mu.Lock()
	defer p.mu.Unlock()
	for !p.closed && !p.eof && p.written < minBytes && ctx.Err() == nil {
		p.cond.Wait()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if p.dlErr != nil && p.written == 0 {
		return p.dlErr
	}
	return nil
}

func (p *progressiveFile) peekHeader() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.file == nil || p.written == 0 {
		return nil
	}
	n := int(min64(64, p.written))
	buf := make([]byte, n)
	_, _ = p.file.Seek(0, io.SeekStart)
	rn, _ := p.file.Read(buf)
	return buf[:rn]
}

func (p *progressiveFile) Read(dst []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for !p.closed && !p.eof && p.pos >= p.written {
		p.cond.Wait()
	}
	if p.closed {
		return 0, os.ErrClosed
	}
	if p.pos >= p.written {
		if p.dlErr != nil {
			return 0, p.dlErr
		}
		return 0, io.EOF
	}
	avail := p.written - p.pos
	toRead := len(dst)
	if int64(toRead) > avail {
		toRead = int(avail)
	}
	_, _ = p.file.Seek(p.pos, io.SeekStart)
	n, err := p.file.Read(dst[:toRead])
	p.pos += int64(n)
	if err == io.EOF && !p.eof {
		err = nil
	}
	return n, err
}

func (p *progressiveFile) Seek(offset int64, whence int) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0, os.ErrClosed
	}
	var target int64
	switch whence {
	case io.SeekStart:
		target = offset
	case io.SeekCurrent:
		target = p.pos + offset
	case io.SeekEnd:
		for !p.closed && p.totalSize <= 0 && !p.eof {
			p.cond.Wait()
		}
		if p.closed {
			return 0, os.ErrClosed
		}
		sz := p.totalSize
		if sz <= 0 {
			sz = p.written
		}
		target = sz + offset
	default:
		return 0, fmt.Errorf("invalid whence %d", whence)
	}
	if target < 0 {
		return 0, fmt.Errorf("negative seek position %d", target)
	}
	p.pos = target
	return target, nil
}

func (p *progressiveFile) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	p.cond.Broadcast()
	var err error
	if p.file != nil {
		err = p.file.Close()
		p.file = nil
	}
	if p.path != "" {
		_ = os.Remove(p.path)
	}
	return err
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
