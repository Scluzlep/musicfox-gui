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
	"path/filepath"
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

type audioSink interface {
	Lock()
	Unlock()
	Play(s beep.Streamer)
	Clear()
	Close() error
	SetOutputConfig(deviceID string, enhancements bool) error
	ActiveDeviceID() string
}

type speakerSink struct {
	deviceID string
}

func newSpeakerSink(deviceID string, enhancements bool) (audioSink, error) {
	if err := speaker.Init(outputSampleRate, outputSampleRate.N(120*time.Millisecond)); err != nil {
		return nil, err
	}
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = "default"
	}
	return &speakerSink{deviceID: dev}, nil
}

func (s *speakerSink) Lock()                  { speaker.Lock() }
func (s *speakerSink) Unlock()                { speaker.Unlock() }
func (s *speakerSink) Play(st beep.Streamer)  { speaker.Play(st) }
func (s *speakerSink) Clear()                 { speaker.Clear() }
func (s *speakerSink) Close() error           { speaker.Close(); return nil }
func (s *speakerSink) ActiveDeviceID() string { return "default" }
func (s *speakerSink) SetOutputConfig(deviceID string, enhancements bool) error {
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = "default"
	}
	s.deviceID = dev
	return nil
}

type Engine struct {
	mu                sync.Mutex
	speakerOpMu       sync.Mutex
	gen               atomic.Uint64
	playing           atomic.Bool
	sink              audioSink
	audioDeviceID     string
	audioEnhancements bool

	ctrl            *beep.Ctrl
	vol             *effects.Volume
	streamer        beep.StreamSeekCloser
	format          beep.Format
	streamCloser    io.Closer
	streamCachePath string
	cancelDL        context.CancelFunc

	pendingCancel context.CancelFunc
	pendingFile   *progressiveFile

	cache       *AudioCache
	volumeLevel float64
	durationMs  int64
	onEnded     func()
	systemProxy atomic.Bool
	httpTrans   *http.Transport
	httpClient  *http.Client
}

type detachedState struct {
	sink            audioSink
	cancelDL        context.CancelFunc
	pendingCancel   context.CancelFunc
	streamCloser    io.Closer
	streamCachePath string
	pendingFile     *progressiveFile
	streamer        beep.StreamSeekCloser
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
		audioDeviceID: "default",
		volumeLevel:   initialVolume,
		onEnded:       onEnded,
		httpTrans:     tr,
		cache:         NewAudioCache("", 0, nil),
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

// ConfigureCache updates the audio disk cache directory, size limit, and change hook.
func (e *Engine) ConfigureCache(dir string, maxMB int64, onChanged func()) error {
	e.mu.Lock()
	c := e.cache
	if onChanged != nil {
		c.mu.Lock()
		c.onChanged = onChanged
		c.mu.Unlock()
	}
	e.mu.Unlock()
	return c.Configure(dir, maxMB)
}

// ClearCache removes persisted audio cache files except active open handles.
func (e *Engine) ClearCache() error {
	return e.cache.Clear()
}

// CacheStats returns the current audio cache directory, limit, byte usage, and file count.
func (e *Engine) CacheStats() CacheStats {
	return e.cache.Stats()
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
	alreadyInit := e.sink != nil
	devID := e.audioDeviceID
	enh := e.audioEnhancements
	e.mu.Unlock()
	if alreadyInit {
		return nil
	}
	sink, err := newAudioSink(devID, enh)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.sink = sink
	e.mu.Unlock()
	return nil
}

// SetOutputConfig updates the preferred WASAPI output device and audio enhancements mode,
// hot-switching live playback mid-song without resetting the active decoder/timeline.
func (e *Engine) SetOutputConfig(deviceID string, enhancements bool) error {
	dev := strings.TrimSpace(deviceID)
	if dev == "" {
		dev = "default"
	}
	e.speakerOpMu.Lock()
	defer e.speakerOpMu.Unlock()

	e.mu.Lock()
	e.audioDeviceID = dev
	e.audioEnhancements = enhancements
	sink := e.sink
	e.mu.Unlock()

	if sink != nil {
		return sink.SetOutputConfig(dev, enhancements)
	}
	return nil
}

// ActiveDeviceID returns the currently active WASAPI endpoint ID (or configured preference).
func (e *Engine) ActiveDeviceID() string {
	e.mu.Lock()
	sink := e.sink
	pref := e.audioDeviceID
	e.mu.Unlock()
	if sink != nil {
		return sink.ActiveDeviceID()
	}
	if pref != "" {
		return pref
	}
	return "default"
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
	sink := e.sink
	curGen := e.gen.Load()
	e.mu.Unlock()

	if vol != nil && sink != nil {
		gain, silent := volumeToGain(v)
		sink.Lock()
		if e.gen.Load() == curGen {
			vol.Volume = gain
			vol.Silent = silent
		}
		sink.Unlock()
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
	return e.PlayTrack(0, "", fallbackDurationMs, func() (string, string, error) {
		return rawURL, extHint, nil
	})
}

// PlayTrack plays an audio track, hitting the persistent disk cache when available or
// resolving and progressively caching the stream via resolveURL on miss.
func (e *Engine) PlayTrack(trackID int64, quality string, fallbackDurationMs int64, resolveURL func() (rawURL, extHint string, err error)) error {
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

	if cachedPath, ok := e.cache.Lookup(trackID, quality); ok {
		if e.gen.Load() != myGen {
			cancel()
			e.clearPendingIfGen(myGen)
			return nil
		}
		if f, err := os.Open(cachedPath); err == nil {
			e.cache.AcquireActive(cachedPath)
			hdr := make([]byte, 64)
			n, _ := f.Read(hdr)
			_, _ = f.Seek(0, io.SeekStart)
			formatKind := detectFormat(hdr[:n], strings.TrimPrefix(filepath.Ext(cachedPath), "."), cachedPath)
			decoded, format, decErr := decodeAudioReader(formatKind, f)
			if decErr == nil {
				cancel()
				return e.startDecoded(nil, myGen, f, cachedPath, decoded, format, volLevel)
			}
			_ = f.Close()
			e.cache.ReleaseActive(cachedPath)
			e.cache.Invalidate(cachedPath)
		}
	}

	if e.gen.Load() != myGen {
		cancel()
		e.clearPendingIfGen(myGen)
		return nil
	}

	rawURL, extHint, err := resolveURL()
	if err != nil {
		cancel()
		e.clearPendingIfGen(myGen)
		if e.gen.Load() != myGen {
			return nil
		}
		return err
	}
	if e.gen.Load() != myGen {
		cancel()
		e.clearPendingIfGen(myGen)
		return nil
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

	tmpFile, cacheDir, stem, err := e.cache.PrepareTemp(trackID, quality)
	if err != nil {
		resp.Body.Close()
		cancel()
		e.clearPendingIfGen(myGen)
		return err
	}
	pf := newProgressiveFileFromFile(tmpFile, resp.ContentLength)
	if stem != "" {
		pf.onAbort = e.cache.ReleaseActive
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
	if stem != "" && cacheDir != "" {
		pf.cacheDir = cacheDir
		pf.cacheTarget = filepath.Join(cacheDir, stem+"."+formatKind)
		pf.onCommit = e.cache.CommitTemp
	}
	_, _ = pf.Seek(0, io.SeekStart)

	decoded, format, err := decodeAudioReader(formatKind, pf)
	if err != nil {
		cancel()
		_ = pf.Close()
		e.clearPendingIfGen(myGen)
		if e.gen.Load() != myGen {
			return nil
		}
		return fmt.Errorf("decode %s failed: %w", formatKind, err)
	}

	return e.startDecoded(cancel, myGen, pf, "", decoded, format, volLevel)
}

func decodeAudioReader(formatKind string, r io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error) {
	switch formatKind {
	case "flac":
		return flac.Decode(r)
	case "ogg":
		return vorbis.Decode(r)
	case "wav":
		return wav.Decode(r)
	default:
		return mp3.Decode(r)
	}
}

func (e *Engine) startDecoded(cancel context.CancelFunc, myGen uint64, closer io.Closer, cachePath string, decoded beep.StreamSeekCloser, format beep.Format, volLevel float64) error {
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
	if e.gen.Load() != myGen || e.sink == nil {
		e.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		_ = decoded.Close()
		if closer != nil {
			_ = closer.Close()
		}
		if cachePath != "" {
			e.cache.ReleaseActive(cachePath)
		}
		return nil
	}
	sink := e.sink
	e.pendingCancel = nil
	e.pendingFile = nil
	e.cancelDL = cancel
	e.streamCloser = closer
	e.streamCachePath = cachePath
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

	sink.Play(beep.Seq(ctrl, beep.Callback(func() {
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
	sink := e.sink
	curGen := e.gen.Load()
	if ctrl != nil {
		e.playing.Store(false)
	}
	e.mu.Unlock()
	if ctrl != nil && sink != nil {
		sink.Lock()
		if e.gen.Load() == curGen {
			ctrl.Paused = true
		}
		sink.Unlock()
	}
}

func (e *Engine) Resume() {
	e.mu.Lock()
	ctrl := e.ctrl
	sink := e.sink
	curGen := e.gen.Load()
	if ctrl != nil {
		e.playing.Store(true)
	}
	e.mu.Unlock()
	if ctrl != nil && sink != nil {
		sink.Lock()
		if e.gen.Load() == curGen {
			ctrl.Paused = false
		}
		sink.Unlock()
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
	sink := e.sink
	fmtInfo := e.format
	curGen := e.gen.Load()
	e.mu.Unlock()
	if st == nil || sink == nil || fmtInfo.SampleRate <= 0 {
		return nil
	}
	target := fmtInfo.SampleRate.N(time.Duration(ms) * time.Millisecond)
	sink.Lock()
	if e.gen.Load() != curGen {
		sink.Unlock()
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
	sink.Unlock()
	return err
}

func (e *Engine) PositionMs() (posMs int64, durMs int64, playing bool) {
	e.mu.Lock()
	st := e.streamer
	sink := e.sink
	fmtInfo := e.format
	playing = e.playing.Load()
	durMs = e.durationMs
	curGen := e.gen.Load()
	e.mu.Unlock()
	if st == nil || sink == nil || fmtInfo.SampleRate <= 0 {
		return 0, durMs, playing
	}
	sink.Lock()
	if e.gen.Load() != curGen {
		sink.Unlock()
		return 0, durMs, false
	}
	pos := st.Position()
	total := st.Len()
	sink.Unlock()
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
	sink := e.sink
	e.sink = nil
	e.mu.Unlock()
	if sink != nil {
		_ = sink.Close()
	}
	e.speakerOpMu.Unlock()
}

func (e *Engine) detachLocked() detachedState {
	e.playing.Store(false)
	d := detachedState{
		sink:            e.sink,
		cancelDL:        e.cancelDL,
		pendingCancel:   e.pendingCancel,
		streamCloser:    e.streamCloser,
		streamCachePath: e.streamCachePath,
		pendingFile:     e.pendingFile,
		streamer:        e.streamer,
	}
	e.cancelDL = nil
	e.pendingCancel = nil
	e.streamCloser = nil
	e.streamCachePath = ""
	e.pendingFile = nil
	e.streamer = nil
	e.ctrl = nil
	e.vol = nil
	return d
}

func (e *Engine) cleanupDetached(d detachedState) {
	// Cancel downloads and close stream resources BEFORE sink.Clear() so any
	// audio/seek goroutine holding sink lock unblocks from p.cond.Wait() immediately.
	if d.cancelDL != nil {
		d.cancelDL()
	}
	if d.pendingCancel != nil {
		d.pendingCancel()
	}
	if d.streamCloser != nil {
		_ = d.streamCloser.Close()
	}
	if d.streamCachePath != "" {
		e.cache.ReleaseActive(d.streamCachePath)
	}
	if d.pendingFile != nil && io.Closer(d.pendingFile) != d.streamCloser {
		_ = d.pendingFile.Close()
	}
	if d.sink != nil {
		e.speakerOpMu.Lock()
		d.sink.Clear()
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
	mu          sync.Mutex
	cond        *sync.Cond
	file        *os.File
	path        string
	pos         int64
	written     int64
	totalSize   int64
	eof         bool
	dlErr       error
	closed      bool
	cacheDir    string
	cacheTarget string
	onCommit    func(tmpPath, targetDir, targetPath string)
	onAbort     func(tmpPath string)
}

func newProgressiveFileFromFile(f *os.File, contentLength int64) *progressiveFile {
	pf := &progressiveFile{
		file:      f,
		path:      f.Name(),
		totalSize: contentLength,
	}
	pf.cond = sync.NewCond(&pf.mu)
	return pf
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
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.cond.Broadcast()
	var err error
	if p.file != nil {
		err = p.file.Close()
		p.file = nil
	}
	complete := p.eof && p.dlErr == nil && p.written > 4096 && (p.totalSize <= 0 || p.written >= p.totalSize)
	tmpPath := p.path
	cacheDir := p.cacheDir
	cacheTarget := p.cacheTarget
	onCommit := p.onCommit
	onAbort := p.onAbort
	p.mu.Unlock()

	if tmpPath != "" {
		if complete && cacheTarget != "" && onCommit != nil {
			onCommit(tmpPath, cacheDir, cacheTarget)
		} else {
			if onAbort != nil {
				onAbort(tmpPath)
			}
			_ = os.Remove(tmpPath)
		}
	}
	return err
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
