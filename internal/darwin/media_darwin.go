//go:build darwin && !ios

package darwin

/*
#include <stdlib.h>
#include "darwin_bridge.h"
*/
import "C"

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unsafe"
)

type playbackStamp struct {
	at       time.Time
	playing  bool
	pos, dur int64
}

func (p playbackStamp) needsUpdate(now time.Time, playing bool, pos, dur int64) bool {
	if p.at.IsZero() || p.playing != playing || p.dur != dur {
		return true
	}
	expected := p.pos
	if playing {
		expected += now.Sub(p.at).Milliseconds()
	}
	return pos-expected > 750 || expected-pos > 750
}

type MediaController struct {
	last    playbackStamp
	mu      sync.Mutex
	closed  bool
	trackID int64
	title   string
	artist  string
	album   string
	picURL  string
	artData []byte
	gen     uint64
	httpCli *http.Client
}

func NewMediaController() *MediaController {
	C.mf_media_init()
	return &MediaController{
		httpCli: &http.Client{Timeout: 8 * time.Second},
	}
}

func (m *MediaController) UpdateTrack(id int64, title, artist, album, picURL string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	sameMeta := m.trackID == id && m.title == title && m.artist == artist && m.album == album && m.picURL == picURL
	if sameMeta {
		m.mu.Unlock()
		return
	}
	samePic := m.picURL == picURL && picURL != ""
	var art []byte
	if samePic {
		art = m.artData
	} else {
		m.artData = nil
	}
	m.last = playbackStamp{}
	m.trackID = id
	m.title = title
	m.artist = artist
	m.album = album
	m.picURL = picURL
	m.gen++
	gen := m.gen
	m.mu.Unlock()

	pushMediaTrack(title, artist, album, art)

	if !samePic && (strings.HasPrefix(picURL, "https://") || strings.HasPrefix(picURL, "http://")) {
		go m.fetchArtwork(gen, title, artist, album, picURL)
	}
}

func (m *MediaController) fetchArtwork(gen uint64, title, artist, album, picURL string) {
	fetchURL := picURL
	if !strings.Contains(fetchURL, "param=") {
		if strings.Contains(fetchURL, "?") {
			fetchURL += "&param=300y300"
		} else {
			fetchURL += "?param=300y300"
		}
	}
	resp, err := m.httpCli.Get(fetchURL)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil || len(data) == 0 {
		return
	}
	m.mu.Lock()
	if m.closed || m.gen != gen || m.picURL != picURL {
		m.mu.Unlock()
		return
	}
	m.artData = data
	m.mu.Unlock()
	pushMediaTrack(title, artist, album, data)
}

func pushMediaTrack(title, artist, album string, art []byte) {
	ct := C.CString(title)
	ca := C.CString(artist)
	cal := C.CString(album)
	defer C.free(unsafe.Pointer(ct))
	defer C.free(unsafe.Pointer(ca))
	defer C.free(unsafe.Pointer(cal))
	var artPtr *C.uint8_t
	var artLen C.int
	if len(art) > 0 {
		artPtr = (*C.uint8_t)(unsafe.Pointer(&art[0]))
		artLen = C.int(len(art))
	}
	C.mf_media_update_track(ct, ca, cal, artPtr, artLen)
}

func (m *MediaController) UpdatePlayback(playing bool, posMs, durMs int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	now := time.Now()
	if m.closed || !m.last.needsUpdate(now, playing, posMs, durMs) {
		m.mu.Unlock()
		return
	}
	m.last = playbackStamp{now, playing, posMs, durMs}
	m.mu.Unlock()
	p := C.int(0)
	if playing {
		p = 1
	}
	posSec := float64(posMs) / 1000.0
	if posSec < 0 {
		posSec = 0
	}
	durSec := float64(durMs) / 1000.0
	if durSec < 0 {
		durSec = 0
	}
	C.mf_media_update_playback(p, C.double(posSec), C.double(durSec))
}

func (m *MediaController) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.mu.Unlock()
	C.mf_media_destroy()
}
