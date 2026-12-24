package netease

import (
	"context"
	"crypto/aes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func TestApplyProxyMode(t *testing.T) {
	t.Cleanup(func() {
		ApplyProxyMode("direct")
	})

	origDefaultTransport := http.DefaultTransport
	origHTTPProxy, hadHTTPProxy := os.LookupEnv("HTTP_PROXY")
	origHTTPSProxy, hadHTTPSProxy := os.LookupEnv("HTTPS_PROXY")

	ApplyProxyMode("direct")
	if useSystemProxy.Load() {
		t.Fatalf("expected useSystemProxy false in direct mode")
	}
	req, _ := http.NewRequest(http.MethodGet, "https://music.163.com", nil)
	if u, err := neteaseTransport.Proxy(req); err != nil || u != nil {
		t.Fatalf("expected nil proxy in direct mode, got (%v, %v)", u, err)
	}

	ApplyProxyMode("  SYSTEM ")
	if !useSystemProxy.Load() {
		t.Fatalf("expected useSystemProxy true in system mode")
	}

	if http.DefaultTransport != origDefaultTransport {
		t.Fatalf("ApplyProxyMode mutated http.DefaultTransport")
	}
	if cur, ok := os.LookupEnv("HTTP_PROXY"); ok != hadHTTPProxy || cur != origHTTPProxy {
		t.Fatalf("ApplyProxyMode mutated HTTP_PROXY")
	}
	if cur, ok := os.LookupEnv("HTTPS_PROXY"); ok != hadHTTPSProxy || cur != origHTTPSProxy {
		t.Fatalf("ApplyProxyMode mutated HTTPS_PROXY")
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				ApplyProxyMode("system")
			} else {
				ApplyProxyMode("direct")
			}
			_, _ = neteaseTransport.Proxy(req)
		}(i)
	}
	wg.Wait()
}

func TestCallWeapiJSONNonJSONError(t *testing.T) {
	ApplyProxyMode("direct")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("<html><body>502 Bad Gateway</body></html>"))
	}))
	defer srv.Close()

	code, _, err := callWeapiJSON(srv.URL, map[string]any{"id": 123})
	if err == nil {
		t.Fatalf("expected error on HTML 502 response")
	}
	if code != http.StatusBadGateway {
		t.Fatalf("expected status 502, got %d", code)
	}
	if strings.Contains(err.Error(), "invalid character '<'") {
		t.Fatalf("unexpected raw json.Unmarshal '<' error: %v", err)
	}
	if !strings.Contains(err.Error(), "non-JSON") {
		t.Fatalf("expected non-JSON error message, got %v", err)
	}
}

func TestCallWeapiJSONExplicitCodeZeroAndUTF8Preview(t *testing.T) {
	ApplyProxyMode("direct")
	var respBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("ParseForm failed: %v", err)
		}
		if k := r.FormValue("encSecKey"); len(k) != 256 {
			t.Fatalf("expected 256-char encSecKey, got %d", len(k))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(respBody))
	}))
	defer srv.Close()

	respBody = `{"code":0,"message":"explicit zero"}`
	code, _, err := callWeapiJSON(srv.URL, map[string]any{"id": 1})
	if err != nil {
		t.Fatalf("unexpected error on explicit code 0 JSON: %v", err)
	}
	if code != 0 {
		t.Fatalf("expected code 0, got %d", code)
	}

	respBody = `{"ok":true}`
	code, _, err = callWeapiJSON(srv.URL, map[string]any{"id": 2})
	if err != nil {
		t.Fatalf("unexpected error on omitted code JSON: %v", err)
	}
	if code != http.StatusOK {
		t.Fatalf("expected HTTP status 200 when code omitted, got %d", code)
	}

	respBody = strings.Repeat("网关错误", 50)
	_, _, err = callWeapiJSON(srv.URL, map[string]any{"id": 3})
	if err == nil {
		t.Fatalf("expected error on non-JSON UTF-8 response")
	}
	if !utf8.ValidString(err.Error()) {
		t.Fatalf("non-JSON preview produced invalid UTF-8: %q", err.Error())
	}
	if !strings.HasSuffix(err.Error(), "...") {
		t.Fatalf("expected truncated preview suffix '...', got %q", err.Error())
	}
}

func TestPadEncSecKey(t *testing.T) {
	m := map[string]string{"encSecKey": strings.Repeat("a", 254)}
	padEncSecKey(m)
	if len(m["encSecKey"]) != 256 || !strings.HasPrefix(m["encSecKey"], "00") {
		t.Fatalf("unexpected padded encSecKey: len=%d prefix=%q", len(m["encSecKey"]), m["encSecKey"][:4])
	}

	full := strings.Repeat("b", 256)
	m2 := map[string]string{"encSecKey": full}
	padEncSecKey(m2)
	if m2["encSecKey"] != full {
		t.Fatalf("256-char encSecKey should remain unchanged")
	}

	m3 := map[string]string{"encSecKey": ""}
	padEncSecKey(m3)
	if m3["encSecKey"] != "" {
		t.Fatalf("empty encSecKey should remain empty")
	}
}

func TestBuildSongDetailParamsNoTrailingComma(t *testing.T) {
	cParam, idsParam := buildSongDetailParams([]int64{101, 202, 303})
	if cParam != `[{"id":101},{"id":202},{"id":303}]` {
		t.Fatalf("unexpected c param: %s", cParam)
	}
	if idsParam != "[101,202,303]" {
		t.Fatalf("unexpected ids param: %s", idsParam)
	}
}

func TestQualityCascadeAndPlayableFormat(t *testing.T) {
	cascade := buildQualityCascade("jymaster")
	expected := []string{"jymaster", "sky", "jyeffect", "hires", "lossless", "exhigh", "higher", "standard"}
	if len(cascade) != len(expected) {
		t.Fatalf("cascade len = %d, want %d (%v)", len(cascade), len(expected), cascade)
	}
	for i := range expected {
		if cascade[i] != expected[i] {
			t.Fatalf("cascade[%d] = %s, want %s", i, cascade[i], expected[i])
		}
	}

	if ext, ok := isPlayableAudioType("m4a", "https://cdn.example.com/a.m4a"); !ok || ext != "m4a" {
		t.Fatalf("expected m4a to be playable, got (%q, %v)", ext, ok)
	}
	if ext, ok := isPlayableAudioType("mp4", "https://cdn.example.com/a.mp4"); !ok || ext != "m4a" {
		t.Fatalf("expected mp4 to normalize to playable m4a, got (%q, %v)", ext, ok)
	}
	if ext, ok := isPlayableAudioType("aac", "https://cdn.example.com/a.aac"); !ok || ext != "aac" {
		t.Fatalf("expected aac to be playable, got (%q, %v)", ext, ok)
	}
	if ext, ok := isPlayableAudioType("wma", "https://cdn.example.com/a.wma"); !ok || ext != "wma" {
		t.Fatalf("expected wma to be playable, got (%q, %v)", ext, ok)
	}
	if ext, ok := isPlayableAudioType("asf", "https://cdn.example.com/a.asf"); !ok || ext != "wma" {
		t.Fatalf("expected asf to normalize to playable wma, got (%q, %v)", ext, ok)
	}
	if ext, ok := isPlayableAudioType("ape", "https://cdn.example.com/a.ape"); !ok || ext != "ape" {
		t.Fatalf("expected ape to be playable, got (%q, %v)", ext, ok)
	}
	if ext, ok := isPlayableAudioType("opus", "https://cdn.example.com/a.opus"); !ok || ext != "opus" {
		t.Fatalf("expected opus to be playable, got (%q, %v)", ext, ok)
	}
	if _, ok := isPlayableAudioType("mid", "https://cdn.example.com/a.mid"); ok {
		t.Fatalf("expected mid to be skipped as non-playable")
	}
	if ext, ok := isPlayableAudioType("", "https://cdn.example.com/a.m4a?token=1"); !ok || ext != "m4a" {
		t.Fatalf("expected .m4a URL to be playable, got (%q, %v)", ext, ok)
	}
	if ext, ok := isPlayableAudioType("flac", "https://cdn.example.com/a.flac"); !ok || ext != "flac" {
		t.Fatalf("expected flac to be playable, got (%q, %v)", ext, ok)
	}
	if ext, ok := isPlayableAudioType("", "https://cdn.example.com/a.mp3?token=1"); !ok || ext != "mp3" {
		t.Fatalf("expected .mp3 URL to be playable, got (%q, %v)", ext, ok)
	}
}

func TestRawTrackAlbumArtistIDMapping(t *testing.T) {
	var rt rawTrack
	rt.ID = 1001
	rt.Name = "Track A"
	rt.Ar = []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}{{ID: 21, Name: "Artist One"}, {ID: 22, Name: "Artist Two"}}
	rt.Al.ID = 301
	rt.Al.Name = "Album One"
	rt.Al.PicURL = "http://p1.music.126.net/a.jpg"

	tr := rt.toDTO(func(id int64) bool { return id == 1001 })
	if tr.AlbumID != 301 || tr.Album != "Album One" || !tr.Liked {
		t.Fatalf("unexpected track mapping: %+v", tr)
	}
	if len(tr.Artists) != 2 || tr.Artists[0].ID != 21 || tr.Artists[1].Name != "Artist Two" {
		t.Fatalf("unexpected Artists slice: %+v", tr.Artists)
	}

	var ra rawAlbum
	ra.ID = 301
	ra.Name = "Album One"
	ra.Description = "  desc  "
	ra.Artist.ID = 21
	ra.Artist.Name = "Artist One"
	alb := ra.toDTO()
	if alb.ArtistID != 21 || alb.Description != "desc" {
		t.Fatalf("unexpected album mapping: %+v", alb)
	}

	var rar rawArtist
	rar.ID = 21
	rar.Name = "Artist One"
	rar.BriefDesc = "bio"
	rar.Followed = true
	art := rar.toDTO()
	if !art.Followed || art.BriefDesc != "bio" {
		t.Fatalf("unexpected artist mapping: %+v", art)
	}
}

func TestInitialProxyURLDelegatesToConfig(t *testing.T) {
	if got, want := InitialProxyURL(), config.InitialProxyURL(); got != want {
		t.Fatalf("InitialProxyURL() = %q, want %q", got, want)
	}
}

func TestNormalizeHTTPS(t *testing.T) {
	if got := normalizeHTTPS("http://p1.music.126.net/a.jpg"); got != "https://p1.music.126.net/a.jpg" {
		t.Fatalf("normalizeHTTPS http prefix = %q", got)
	}
	in := "https://cdn.example.com/proxy?next=http://inner.example.com"
	if got := normalizeHTTPS(in); got != in {
		t.Fatalf("normalizeHTTPS modified inner http://: got %q", got)
	}
}

func TestManipulatePlaylistValidation(t *testing.T) {
	c := NewClient(nil)
	c.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected HTTP request %s for invalid ManipulatePlaylist input", r.URL.Path)
		return nil, nil
	})}

	if err := c.ManipulatePlaylist("move", 10, 20); err == nil {
		t.Fatalf("expected error for invalid op")
	}
	if err := c.ManipulatePlaylist("", 10, 20); err == nil {
		t.Fatalf("expected error for empty op")
	}
	if err := c.ManipulatePlaylist("add", 0, 20); err == nil {
		t.Fatalf("expected error for pid <= 0")
	}
	if err := c.ManipulatePlaylist("del", 10, 0); err == nil {
		t.Fatalf("expected error for trackID <= 0")
	}
}

func TestRawTrackAliasDeduplication(t *testing.T) {
	var rt rawTrack
	rt.ID = 42
	rt.Name = "Track"
	rt.Alia = []string{"  First Alias ", "", "Shared"}
	rt.Alias = []string{"Shared", "Second Alias"}
	rt.Tns = []string{"First Alias", "Translated"}

	tr := rt.toDTO(nil)
	want := "First Alias / Shared / Second Alias / Translated"
	if tr.Alias != want {
		t.Fatalf("Track.Alias = %q, want %q", tr.Alias, want)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func jsonResponse(status int, body string, cookies ...*http.Cookie) *http.Response {
	hdr := make(http.Header)
	for _, ck := range cookies {
		if ck != nil {
			hdr.Add("Set-Cookie", ck.String())
		}
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     hdr,
	}
}

func TestPlaylistDetailMetadataAndChunkedTracks(t *testing.T) {
	c := NewClient(nil)
	var songDetailCalls int
	c.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var body string
			switch {
			case strings.Contains(r.URL.Path, "/weapi/v6/playlist/detail"):
				body = `{
					"code": 200,
					"playlist": {
						"id": 9901,
						"name": "Chill Mix",
						"coverImgUrl": "http://p1.music.126.net/cover.jpg",
						"trackCount": 2,
						"creator": {"nickname": "Alice"},
						"tracks": [
							{"id": 101, "name": "Song 1", "alia": ["A1"], "dt": 180000, "ar": [{"id": 1, "name": "Art 1"}], "al": {"id": 10, "name": "Alb 1", "picUrl": "http://p1.music.126.net/1.jpg"}}
						],
						"trackIds": [{"id": 101}, {"id": 202}]
					}
				}`
			case strings.Contains(r.URL.Path, "/weapi/v3/song/detail"):
				songDetailCalls++
				body = `{
					"code": 200,
					"songs": [
						{"id": 202, "name": "Song 2", "tns": ["Trans 2"], "dt": 210000, "ar": [{"id": 2, "name": "Art 2"}], "al": {"id": 20, "name": "Alb 2", "picUrl": "http://p1.music.126.net/2.jpg"}}
					]
				}`
			default:
				return jsonResponse(http.StatusNotFound, `{"code":404}`), nil
			}
			return jsonResponse(http.StatusOK, body), nil
		}),
	}

	detail, err := c.PlaylistDetail(9901)
	if err != nil {
		t.Fatalf("PlaylistDetail failed: %v", err)
	}
	if detail.Playlist.ID != 9901 ||
		detail.Playlist.Name != "Chill Mix" ||
		detail.Playlist.CoverURL != "https://p1.music.126.net/cover.jpg" ||
		detail.Playlist.TrackCount != 2 ||
		detail.Playlist.Creator != "Alice" {
		t.Fatalf("unexpected playlist metadata: %+v", detail.Playlist)
	}
	if len(detail.Tracks) != 2 {
		t.Fatalf("expected 2 tracks, got %d", len(detail.Tracks))
	}
	if detail.Tracks[0].Alias != "A1" || detail.Tracks[1].Alias != "Trans 2" {
		t.Fatalf("unexpected track aliases: %+v", detail.Tracks)
	}
	if songDetailCalls != 1 {
		t.Fatalf("expected 1 song/detail call, got %d", songDetailCalls)
	}

	tracks, err := c.PlaylistTracks(9901)
	if err != nil {
		t.Fatalf("PlaylistTracks failed: %v", err)
	}
	if len(tracks) != 2 || tracks[1].ID != 202 {
		t.Fatalf("unexpected PlaylistTracks result: %+v", tracks)
	}
}

func TestPlaylistDetailDedupSkipsExistingTracks(t *testing.T) {
	c := NewClient(nil)
	var songDetailCalls int
	c.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.Contains(r.URL.Path, "/weapi/v6/playlist/detail") {
				return jsonResponse(http.StatusOK, `{
					"code": 200,
					"playlist": {
						"id": 55,
						"name": "All Inline",
						"tracks": [
							{"id": 101, "name": "One", "dt": 1000},
							{"id": 102, "name": "Two", "dt": 1000}
						],
						"trackIds": [{"id": 101}, {"id": 102}, {"id": 101}]
					}
				}`), nil
			}
			if strings.Contains(r.URL.Path, "/weapi/v3/song/detail") {
				songDetailCalls++
			}
			return jsonResponse(http.StatusNotFound, `{"code":404}`), nil
		}),
	}

	detail, err := c.PlaylistDetail(55)
	if err != nil {
		t.Fatalf("PlaylistDetail failed: %v", err)
	}
	if songDetailCalls != 0 {
		t.Fatalf("expected 0 song/detail calls when all trackIds exist in byID, got %d", songDetailCalls)
	}
	if len(detail.Tracks) != 3 || detail.Tracks[0].ID != 101 || detail.Tracks[1].ID != 102 || detail.Tracks[2].ID != 101 {
		t.Fatalf("unexpected track order: %+v", detail.Tracks)
	}
}

func TestResolveSongStreamAndCancel(t *testing.T) {
	c := NewClient(nil)
	var v1Calls int
	c.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case strings.Contains(r.URL.Path, "/weapi/song/enhance/player/url/v1"):
				v1Calls++
				if v1Calls == 1 {
					return jsonResponse(http.StatusOK, `{"code":200,"data":[{"url":"","type":""}]}`), nil
				}
				return jsonResponse(http.StatusOK, `{
					"code": 200,
					"data": [{
						"url": "https://cdn.example.com/trial.flac",
						"type": "flac",
						"level": "lossless",
						"freeTrialInfo": {"start": 0, "end": 30}
					}]
				}`), nil
			default:
				return jsonResponse(http.StatusNotFound, `{"code":404}`), nil
			}
		}),
	}

	res, err := c.ResolveSongStream(context.Background(), 1234, "hires")
	if err != nil {
		t.Fatalf("ResolveSongStream failed: %v", err)
	}
	if res.URL != "https://cdn.example.com/trial.flac" || res.Ext != "flac" || res.ActualQuality != "lossless" || !res.IsTrial {
		t.Fatalf("unexpected ResolvedStream: %+v", res)
	}

	// Null freeTrialInfo and empty level fallback to tier level.
	v1Calls = 0
	c.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			v1Calls++
			return jsonResponse(http.StatusOK, `{
				"code": 200,
				"data": [{
					"url": "https://cdn.example.com/full.mp3",
					"type": "mp3",
					"level": "",
					"freeTrialInfo": null
				}]
			}`), nil
		}),
	}

	res2, err := c.ResolveSongStream(context.Background(), 5678, "exhigh")
	if err != nil {
		t.Fatalf("ResolveSongStream failed: %v", err)
	}
	if res2.ActualQuality != "exhigh" || res2.IsTrial || res2.Ext != "mp3" {
		t.Fatalf("unexpected non-trial ResolvedStream: %+v", res2)
	}

	u, ext, err := c.SongURL(5678, "exhigh")
	if err != nil || u != res2.URL || ext != "mp3" {
		t.Fatalf("SongURL mismatch: (%q, %q, %v)", u, ext, err)
	}

	// Context cancellation prevents tier requests.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	v1Calls = 0
	if _, err := c.ResolveSongStream(canceledCtx, 9999, "jymaster"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if v1Calls != 0 {
		t.Fatalf("expected 0 requests on canceled ctx, got %d", v1Calls)
	}
}

func TestRefreshLikesEpochAndPendingTTL(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})

	c := NewClient(nil)
	c.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case strings.Contains(r.URL.Path, "/weapi/song/like/get"):
				select {
				case <-started:
				default:
					close(started)
				}
				<-release
				return jsonResponse(http.StatusOK, `{"code":200,"ids":[10,20]}`), nil
			case strings.Contains(r.URL.Path, "/weapi/logout"):
				return jsonResponse(http.StatusOK, `{"code":200}`), nil
			case strings.Contains(r.URL.Path, "/weapi/radio/like"):
				return jsonResponse(http.StatusOK, `{"code":200}`), nil
			default:
				return jsonResponse(http.StatusNotFound, `{"code":404}`), nil
			}
		}),
	}

	// 1. In-flight RefreshLikes interrupted by Logout must discard stale likes.
	errCh := make(chan error, 1)
	go func() {
		errCh <- c.RefreshLikes(100)
	}()
	<-started
	c.Logout()
	close(release)
	if err := <-errCh; err != nil {
		t.Fatalf("RefreshLikes failed: %v", err)
	}
	if c.IsLiked(10) || c.IsLiked(20) {
		t.Fatalf("expected RefreshLikes from old authEpoch to be discarded after Logout")
	}

	// 2. Unexpired pendingLikes from SetLike overlay stale RefreshLikes; expired entries do not.
	c2 := NewClient(nil)
	c2.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case strings.Contains(r.URL.Path, "/weapi/radio/like"):
				return jsonResponse(http.StatusOK, `{"code":200}`), nil
			case strings.Contains(r.URL.Path, "/weapi/song/like/get"):
				// Server returns stale [20, 30]: missing 10 (just liked), still containing 20 (just unliked).
				return jsonResponse(http.StatusOK, `{"code":200,"ids":[20,30]}`), nil
			default:
				return jsonResponse(http.StatusNotFound, `{"code":404}`), nil
			}
		}),
	}
	if err := c2.SetLike(10, true); err != nil {
		t.Fatalf("SetLike(10, true) failed: %v", err)
	}
	if err := c2.SetLike(20, false); err != nil {
		t.Fatalf("SetLike(20, false) failed: %v", err)
	}
	c2.likeMu.Lock()
	c2.pendingLikes[99] = pendingLike{liked: true, until: time.Now().Add(-time.Second)}
	c2.likeMu.Unlock()

	if err := c2.RefreshLikes(100); err != nil {
		t.Fatalf("RefreshLikes failed: %v", err)
	}
	if !c2.IsLiked(10) {
		t.Fatalf("expected pending like for 10 to survive stale RefreshLikes")
	}
	if c2.IsLiked(20) {
		t.Fatalf("expected pending unlike for 20 to suppress stale RefreshLikes")
	}
	if !c2.IsLiked(30) {
		t.Fatalf("expected server like 30 to be present")
	}
	if c2.IsLiked(99) {
		t.Fatalf("expected expired pendingLike 99 to be ignored")
	}
}

func TestPaginationUserPlaylistsAlbumsArtists(t *testing.T) {
	c := NewClient(nil)
	var plCalls, albCalls, artCalls int
	c.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case strings.Contains(r.URL.Path, "/weapi/user/playlist"):
				plCalls++
				if plCalls == 1 {
					return jsonResponse(http.StatusOK, `{"code":200,"more":true,"playlist":[{"id":1,"name":"P1"},{"id":2,"name":"P2"}]}`), nil
				}
				return jsonResponse(http.StatusOK, `{"code":200,"more":false,"playlist":[{"id":2,"name":"P2 dup"},{"id":3,"name":"P3"}]}`), nil
			case strings.Contains(r.URL.Path, "/weapi/album/sublist"):
				albCalls++
				if albCalls == 1 {
					return jsonResponse(http.StatusOK, `{"code":200,"hasMore":true,"data":[{"id":11,"name":"A1"}]}`), nil
				}
				return jsonResponse(http.StatusOK, `{"code":200,"hasMore":false,"data":[{"id":12,"name":"A2"}]}`), nil
			case strings.Contains(r.URL.Path, "/weapi/artist/sublist"):
				artCalls++
				if artCalls == 1 {
					return jsonResponse(http.StatusOK, `{"code":200,"more":true,"data":[{"id":21,"name":"Art1"}]}`), nil
				}
				return jsonResponse(http.StatusOK, `{"code":200,"hasMore":false,"data":[{"id":22,"name":"Art2"}]}`), nil
			default:
				return jsonResponse(http.StatusNotFound, `{"code":404}`), nil
			}
		}),
	}

	pls, err := c.UserPlaylists(7)
	if err != nil {
		t.Fatalf("UserPlaylists failed: %v", err)
	}
	if plCalls != 2 || len(pls) != 3 {
		t.Fatalf("UserPlaylists: calls=%d len=%d (%+v)", plCalls, len(pls), pls)
	}

	albs, err := c.SubscribedAlbums(100, 0)
	if err != nil {
		t.Fatalf("SubscribedAlbums(100, 0) failed: %v", err)
	}
	if albCalls != 2 || len(albs) != 2 {
		t.Fatalf("SubscribedAlbums(100, 0): calls=%d len=%d", albCalls, len(albs))
	}

	// Single-page explicit limit < 100 or offset > 0 should not paginate.
	albCalls = 0
	albsSmall, err := c.SubscribedAlbums(50, 0)
	if err != nil || albCalls != 1 || len(albsSmall) != 1 {
		t.Fatalf("SubscribedAlbums(50, 0): calls=%d len=%d err=%v", albCalls, len(albsSmall), err)
	}
	albCalls = 0
	albsOff, err := c.SubscribedAlbums(100, 100)
	if err != nil || albCalls != 1 || len(albsOff) != 1 {
		t.Fatalf("SubscribedAlbums(100, 100): calls=%d len=%d err=%v", albCalls, len(albsOff), err)
	}

	arts, err := c.SubscribedArtists(100, 0)
	if err != nil {
		t.Fatalf("SubscribedArtists(100, 0) failed: %v", err)
	}
	if artCalls != 2 || len(arts) != 2 {
		t.Fatalf("SubscribedArtists(100, 0): calls=%d len=%d", artCalls, len(arts))
	}
}

func TestCheckQRLoginNoCookiePollutionAndMerge(t *testing.T) {
	t.Setenv("MUSICFOX_DATA_DIR", t.TempDir())
	jar, err := config.NewPersistentCookieJar()
	if err != nil {
		t.Fatalf("NewPersistentCookieJar failed: %v", err)
	}
	musicURL, _ := url.Parse("https://music.163.com")
	jar.SetCookies(musicURL, []*http.Cookie{
		{Name: "MUSIC_U", Value: "user-token"},
		{Name: "os", Value: "ios"},
	})

	c := NewClient(jar)
	var seenQRCookies []string
	var seenAccountCookies []string
	c.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			cookieHdr := r.Header.Get("Cookie")
			switch {
			case strings.Contains(r.URL.Path, "/weapi/login/qrcode/client/login"):
				seenQRCookies = append(seenQRCookies, cookieHdr)
				return jsonResponse(http.StatusOK, `{"code":803,"message":"ok"}`,
					&http.Cookie{Name: "__csrf", Value: "csrf-val", Path: "/"},
				), nil
			case strings.Contains(r.URL.Path, "/weapi/nuser/account/get"):
				seenAccountCookies = append(seenAccountCookies, cookieHdr)
				return jsonResponse(http.StatusOK, `{"code":200,"profile":{"userId":42,"nickname":"Tester","avatarUrl":"http://p1.music.126.net/a.jpg"}}`), nil
			default:
				return jsonResponse(http.StatusNotFound, `{"code":404}`), nil
			}
		}),
	}

	res, err := c.CheckQRLogin("qr-key-1")
	if err != nil {
		t.Fatalf("CheckQRLogin failed: %v", err)
	}
	if res.Code != 803 || res.Profile == nil || res.Profile.UserID != 42 {
		t.Fatalf("unexpected CheckQRLogin result: %+v", res)
	}
	if len(seenQRCookies) != 1 {
		t.Fatalf("expected 1 QR check request, got %d", len(seenQRCookies))
	}
	qrHdr := seenQRCookies[0]
	if !strings.Contains(qrHdr, "os=pc") || strings.Contains(qrHdr, "os=ios") || strings.Count(qrHdr, "os=") != 1 {
		t.Fatalf("expected single overridden os=pc cookie, got %q", qrHdr)
	}
	if !strings.Contains(qrHdr, "MUSIC_U=user-token") {
		t.Fatalf("expected jar MUSIC_U cookie preserved on request, got %q", qrHdr)
	}
	if len(seenAccountCookies) != 1 || !strings.Contains(seenAccountCookies[0], "__csrf=csrf-val") {
		t.Fatalf("expected response Set-Cookie persisted for subsequent requests, got %v", seenAccountCookies)
	}

	persisted := make(map[string]string)
	for _, ck := range jar.Cookies(musicURL) {
		persisted[ck.Name] = ck.Value
	}
	if persisted["os"] != "ios" {
		t.Fatalf("persistent jar 'os' was polluted: got %q, want ios", persisted["os"])
	}
	if _, hasNMTID := persisted["NMTID"]; hasNMTID {
		t.Fatalf("persistent jar was polluted with synthetic NMTID")
	}
	if persisted["__csrf"] != "csrf-val" || persisted["MUSIC_U"] != "user-token" {
		t.Fatalf("unexpected persisted cookies: %v", persisted)
	}

	// Verify concurrent NewClient + cookieJar calls are race-free.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cl := NewClient(jar)
			_ = cl.cookieJar()
			_ = fmt.Sprintf("%p", cl)
		}(i)
	}
	wg.Wait()
}

func TestDecodeResolvedStreamLoudness(t *testing.T) {
	cases := []struct {
		name            string
		body            string
		wantHasLoudness bool
		wantGainDB      float64
		wantPeak        float64
	}{
		{
			name:            "gain and peak present",
			body:            `{"code":200,"data":[{"url":"https://cdn.example.com/a.flac","type":"flac","gain":-7.25,"peak":0.94,"closedGain":-5.0,"closedPeak":0.8}]}`,
			wantHasLoudness: true,
			wantGainDB:      -7.25,
			wantPeak:        0.94,
		},
		{
			name:            "gain present with null peak falls back to closedPeak",
			body:            `{"code":200,"data":[{"url":"https://cdn.example.com/a.mp3","type":"mp3","gain":-3.5,"peak":null,"closedPeak":0.82}]}`,
			wantHasLoudness: true,
			wantGainDB:      -3.5,
			wantPeak:        0.82,
		},
		{
			name:            "gain present without any positive peak defaults peak to 1.0",
			body:            `{"code":200,"data":[{"url":"https://cdn.example.com/a.mp3","type":"mp3","gain":2.1,"peak":0,"closedPeak":0}]}`,
			wantHasLoudness: true,
			wantGainDB:      2.1,
			wantPeak:        1.0,
		},
		{
			name:            "closedGain and closedPeak fallback when gain zero",
			body:            `{"code":200,"data":[{"url":"https://cdn.example.com/a.flac","type":"flac","gain":0,"closedGain":-5.4,"closedPeak":0.76}]}`,
			wantHasLoudness: true,
			wantGainDB:      -5.4,
			wantPeak:        0.76,
		},
		{
			name:            "closedGain fallback uses peak when closedPeak zero",
			body:            `{"code":200,"data":[{"url":"https://cdn.example.com/a.flac","type":"flac","closedGain":-4.0,"peak":0.89}]}`,
			wantHasLoudness: true,
			wantGainDB:      -4.0,
			wantPeak:        0.89,
		},
		{
			name:            "closedGain fallback defaults peak to 1.0 when both peaks missing",
			body:            `{"code":200,"data":[{"url":"https://cdn.example.com/a.flac","type":"flac","closedGain":1.75}]}`,
			wantHasLoudness: true,
			wantGainDB:      1.75,
			wantPeak:        1.0,
		},
		{
			name:            "missing loudness fields",
			body:            `{"code":200,"data":[{"url":"https://cdn.example.com/a.mp3","type":"mp3"}]}`,
			wantHasLoudness: false,
		},
		{
			name:            "near-zero loudness fields ignored",
			body:            `{"code":200,"data":[{"url":"https://cdn.example.com/a.mp3","type":"mp3","gain":0.00005,"peak":0.9,"closedGain":-0.00005,"closedPeak":0.8}]}`,
			wantHasLoudness: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := decodeResolvedStream([]byte(tc.body), "exhigh")
			if !ok {
				t.Fatalf("decodeResolvedStream returned ok=false")
			}
			if got.HasLoudness != tc.wantHasLoudness {
				t.Fatalf("HasLoudness = %v, want %v (stream=%+v)", got.HasLoudness, tc.wantHasLoudness, got)
			}
			if math.Abs(got.GainDB-tc.wantGainDB) > 1e-9 || math.Abs(got.Peak-tc.wantPeak) > 1e-9 {
				t.Fatalf("GainDB/Peak = (%v, %v), want (%v, %v)", got.GainDB, got.Peak, tc.wantGainDB, tc.wantPeak)
			}
		})
	}
}

func TestDirectLoginMethodsAndErrorHandling(t *testing.T) {
	config.SetRuntimeDirs(t.TempDir(), t.TempDir())
	jar, err := config.NewPersistentCookieJar()
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(jar)

	var seenPaths []string
	var lastForm map[string]string
	client.SetHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			seenPaths = append(seenPaths, r.URL.Path)
			bodyBytes, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(bodyBytes))
			lastForm = map[string]string{
				"params":    vals.Get("params"),
				"encSecKey": vals.Get("encSecKey"),
			}

			switch r.URL.Path {
			case "/weapi/sms/captcha/sent":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":true}`)),
					Request:    r,
				}, nil
			case "/weapi/login/cellphone":
				h := make(http.Header)
				h.Add("Set-Cookie", "MUSIC_U=mock_token_phone; Path=/")
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     h,
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"profile":{"userId":12345,"nickname":"CellUser","avatarUrl":"http://p1.music.126.net/a.jpg"}}`)),
					Request:    r,
				}, nil
			case "/weapi/login":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"cookie":"MUSIC_U=mock_token_email; Path=/; __csrf=csrf1","profile":{"userId":67890,"nickname":"EmailUser","avatarUrl":"https://p1.music.126.net/b.jpg"}}`)),
					Request:    r,
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"code":404}`)),
					Request:    r,
				}, nil
			}
		}),
	})

	ctx := context.Background()
	if err := client.SendCaptcha(ctx, "13800138000", "+86"); err != nil {
		t.Fatalf("SendCaptcha failed: %v", err)
	}
	if lastForm["params"] == "" || len(lastForm["encSecKey"]) != 256 {
		t.Fatalf("expected encrypted weapi payload, got %+v", lastForm)
	}

	prof, err := client.LoginCellphoneCaptcha(ctx, "13800138000", "86", "123456")
	if err != nil {
		t.Fatalf("LoginCellphoneCaptcha failed: %v", err)
	}
	if prof.UserID != 12345 || prof.Nickname != "CellUser" || !strings.HasPrefix(prof.AvatarURL, "https://") {
		t.Fatalf("unexpected cellphone profile: %+v", prof)
	}
	if !client.HasLoginCookie() {
		t.Fatalf("expected MUSIC_U saved in PersistentCookieJar after cellphone login")
	}

	jar.Clear()
	profEmail, err := client.LoginPassword(ctx, "tester@example.com", "secret-pass", "")
	if err != nil {
		t.Fatalf("LoginPassword(email) failed: %v", err)
	}
	if profEmail.UserID != 67890 || profEmail.Nickname != "EmailUser" {
		t.Fatalf("unexpected email profile: %+v", profEmail)
	}
	if !client.HasLoginCookie() {
		t.Fatalf("expected MUSIC_U imported from cookie field on email login")
	}
	if len(seenPaths) != 3 || seenPaths[0] != "/weapi/sms/captcha/sent" || seenPaths[1] != "/weapi/login/cellphone" || seenPaths[2] != "/weapi/login" {
		t.Fatalf("unexpected Weapi endpoint sequence: %v", seenPaths)
	}

	// Verify risk-control error message stays actionable and never exposes secrets.
	client.SetHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"code":-460,"message":"Cheating"}`)),
				Request:    r,
			}, nil
		}),
	})
	if _, err := client.LoginPassword(ctx, "13800138000", "super-secret-password", "86"); err == nil ||
		!strings.Contains(err.Error(), "扫码登录") ||
		strings.Contains(err.Error(), "super-secret-password") {
		t.Fatalf("expected humanized risk-control error without password leak, got: %v", err)
	}
}

func newLoggedInTestClient(t *testing.T, musicU string) *Client {
	t.Helper()
	config.SetRuntimeDirs(t.TempDir(), t.TempDir())
	jar, err := config.NewPersistentCookieJar()
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://music.163.com")
	jar.SetCookies(u, []*http.Cookie{{Name: "MUSIC_U", Value: musicU, Path: "/"}})
	return NewClient(jar)
}

func TestResolveSongStreamOSCookieNonTrialPreferenceAndEAPIFallbacks(t *testing.T) {
	// 1. Verify os=pc cookie on player/url/v1 and non-trial stream preferred over earlier 30s trial.
	c := newLoggedInTestClient(t, "u_pref")
	var sawOSPC bool
	c.SetHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.Contains(r.URL.Path, "/weapi/song/enhance/player/url/v1") {
				if ck, err := r.Cookie("os"); err == nil && ck.Value == "pc" {
					sawOSPC = true
				}
				return jsonResponse(http.StatusOK, `{
					"code": 200,
					"data": [{
						"url": "https://cdn.example.com/trial.flac",
						"type": "flac",
						"level": "lossless",
						"freeTrialInfo": {"start": 0, "end": 30}
					}]
				}`), nil
			}
			if strings.Contains(r.URL.Path, "/weapi/song/enhance/player/url") {
				return jsonResponse(http.StatusOK, `{
					"code": 200,
					"data": [{
						"url": "https://cdn.example.com/full.mp3",
						"type": "mp3",
						"freeTrialInfo": null
					}]
				}`), nil
			}
			return jsonResponse(http.StatusNotFound, `{"code":404}`), nil
		}),
	})

	res, err := c.ResolveSongStream(context.Background(), 2222, "lossless")
	if err != nil {
		t.Fatalf("ResolveSongStream failed: %v", err)
	}
	if !sawOSPC {
		t.Fatalf("expected os=pc cookie on /weapi/song/enhance/player/url/v1")
	}
	if res.IsTrial || res.URL != "https://cdn.example.com/full.mp3" {
		t.Fatalf("expected non-trial fallback over trial stream, got %+v", res)
	}

	// 2. Verify EAPI download/url/v1 single-object {"data": {...}} fallback.
	c2 := newLoggedInTestClient(t, "u_dl")
	c2.SetHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/eapi/song/enhance/download/url/v1" {
				return jsonResponse(http.StatusOK, `{
					"code": 200,
					"data": {
						"url": "https://cdn.example.com/eapi-dl.flac",
						"type": "flac",
						"level": "lossless"
					}
				}`), nil
			}
			return jsonResponse(http.StatusOK, `{"code":200,"data":[]}`), nil
		}),
	})
	resDL, err := c2.ResolveSongStream(context.Background(), 3333, "lossless")
	if err != nil {
		t.Fatalf("ResolveSongStream EAPI download fallback failed: %v", err)
	}
	if resDL.URL != "https://cdn.example.com/eapi-dl.flac" || resDL.Ext != "flac" {
		t.Fatalf("unexpected EAPI download stream: %+v", resDL)
	}

	// 3. Verify /eapi/cloud/dowonload fallback & unsupported format error reporting.
	c3 := newLoggedInTestClient(t, "u_cloud_dl")
	c3.SetHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/eapi/cloud/dowonload" {
				return jsonResponse(http.StatusOK, `{
					"code": 200,
					"data": {
						"url": "https://cdn.example.com/cloud-file.flac",
						"type": "flac"
					}
				}`), nil
			}
			return jsonResponse(http.StatusOK, `{"code":200,"data":[{"url":"https://cdn.example.com/only.mid","type":"mid"}]}`), nil
		}),
	})
	resCloudDL, err := c3.ResolveSongStream(context.Background(), 4444, "exhigh")
	if err != nil {
		t.Fatalf("ResolveSongStream cloud download fallback failed: %v", err)
	}
	if resCloudDL.URL != "https://cdn.example.com/cloud-file.flac" {
		t.Fatalf("unexpected cloud download stream: %+v", resCloudDL)
	}

	c4 := NewClient(nil)
	c4.SetHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"code":200,"data":[{"url":"https://cdn.example.com/only.mid","type":"mid"}]}`), nil
		}),
	})
	if _, err := c4.ResolveSongStream(context.Background(), 5555, "exhigh"); err == nil || !strings.Contains(err.Error(), "mid") {
		t.Fatalf("expected unsupported mid error message, got: %v", err)
	}

	// 4. Verify .m4a stream resolves directly as playable Ext="m4a".
	c5 := NewClient(nil)
	c5.SetHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"code":200,"data":[{"url":"https://cdn.example.com/cloud.m4a","type":"m4a","level":"exhigh"}]}`), nil
		}),
	})
	resM4A, err := c5.ResolveSongStream(context.Background(), 6666, "exhigh")
	if err != nil {
		t.Fatalf("ResolveSongStream m4a failed: %v", err)
	}
	if resM4A.URL != "https://cdn.example.com/cloud.m4a" || resM4A.Ext != "m4a" {
		t.Fatalf("unexpected resolved m4a stream: %+v", resM4A)
	}
}

func decodeTestEapiData(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	vals, err := url.ParseQuery(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	hexParams := vals.Get("params")
	cipherBytes, err := hex.DecodeString(hexParams)
	if err != nil {
		t.Fatalf("invalid eapi params hex: %v", err)
	}
	block, err := aes.NewCipher([]byte("e82ckenh8dichen8"))
	if err != nil {
		t.Fatal(err)
	}
	plain := make([]byte, len(cipherBytes))
	for i := 0; i < len(cipherBytes); i += block.BlockSize() {
		block.Decrypt(plain[i:i+block.BlockSize()], cipherBytes[i:i+block.BlockSize()])
	}
	if len(plain) > 0 {
		pad := int(plain[len(plain)-1])
		if pad > 0 && pad <= block.BlockSize() && pad <= len(plain) {
			plain = plain[:len(plain)-pad]
		}
	}
	parts := strings.Split(string(plain), "-36cd479b6b5-")
	if len(parts) < 2 {
		t.Fatalf("unexpected eapi plaintext format: %q", string(plain))
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(parts[1]), &out); err != nil {
		t.Fatalf("unmarshal eapi data %q: %v", parts[1], err)
	}
	return out
}

func TestCloudTracksMetadataAndResolveTrackStreamFallback(t *testing.T) {
	c := newLoggedInTestClient(t, "u_cloud_fallback")
	cloudGetCalls := 0
	c.SetHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/weapi/v1/cloud/get":
				cloudGetCalls++
				return jsonResponse(http.StatusOK, `{
					"code": 200,
					"count": 3,
					"hasMore": false,
					"data": [
						{
							"songId": 9001,
							"songName": "晴天",
							"artist": "周杰伦",
							"album": "叶惠美",
							"fileName": "周杰伦 - 晴天 (Live).flac",
							"simpleSong": {"id": 186016, "name": "晴天", "dt": 269000, "ar": [{"id": 6452, "name": "周杰伦"}], "al": {"id": 18905, "name": "叶惠美"}}
						},
						{
							"songId": 9002,
							"songName": "",
							"artist": "未知",
							"album": "未知",
							"fileName": "陈奕迅 - 富士山下.mp3",
							"simpleSong": null
						},
						{
							"songId": 9003,
							"songName": "夜曲 (伴奏)",
							"artist": "周杰伦",
							"album": "十一月的萧邦",
							"fileName": "周杰伦 - 夜曲 (伴奏).mp3",
							"simpleSong": {"id": 9003, "name": "夜曲 (伴奏)", "dt": 220000, "ar": [{"id": 6452, "name": "周杰伦"}]}
						}
					]
				}`), nil
			case "/weapi/song/enhance/player/url/v1":
				return jsonResponse(http.StatusOK, `{"code":200,"data":[]}`), nil
			case "/weapi/song/enhance/player/url":
				return jsonResponse(http.StatusOK, `{"code":200,"data":[]}`), nil
			case "/eapi/song/enhance/player/url/v1":
				data := decodeTestEapiData(t, r)
				// Official track ID 888888 only returns a 30s trial stream.
				if data["ids"] == "[888888]" {
					return jsonResponse(http.StatusOK, `{
						"code": 200,
						"data": [{"url":"https://cdn.example.com/888888-trial.mp3","type":"mp3","freeTrialInfo":{"start":0,"end":30}}]
					}`), nil
				}
				return jsonResponse(http.StatusOK, `{"code":200,"data":[]}`), nil
			case "/eapi/song/enhance/download/url/v1":
				return jsonResponse(http.StatusOK, `{"code":200,"data":[]}`), nil
			case "/eapi/cloud/dowonload":
				data := decodeTestEapiData(t, r)
				sid, _ := data["songId"].(string)
				switch sid {
				case "9001":
					return jsonResponse(http.StatusOK, `{"code":200,"data":{"url":"https://cdn.example.com/cloud-9001.flac","type":"flac"}}`), nil
				case "9002":
					return jsonResponse(http.StatusOK, `{"code":200,"data":{"url":"https://cdn.example.com/cloud-9002.mp3","type":"mp3"}}`), nil
				case "9003":
					return jsonResponse(http.StatusOK, `{"code":200,"data":{"url":"https://cdn.example.com/cloud-9003-inst.mp3","type":"mp3"}}`), nil
				default:
					return jsonResponse(http.StatusOK, `{"code":200,"data":{}}`), nil
				}
			case "/weapi/logout":
				return jsonResponse(http.StatusOK, `{"code":200}`), nil
			default:
				return jsonResponse(http.StatusNotFound, `{"code":404}`), nil
			}
		}),
	})

	// 1. Verify CloudTracks preserves CloudSongID + FileName + filename title/artist fallback.
	cloudRes, err := c.CloudTracks(100, 0)
	if err != nil {
		t.Fatalf("CloudTracks failed: %v", err)
	}
	if len(cloudRes.Tracks) != 3 {
		t.Fatalf("expected 3 cloud tracks, got %d", len(cloudRes.Tracks))
	}
	if cloudRes.Tracks[0].ID != 186016 || cloudRes.Tracks[0].CloudSongID != 9001 || cloudRes.Tracks[0].FileName != "周杰伦 - 晴天 (Live).flac" {
		t.Fatalf("unexpected track[0] metadata: %+v", cloudRes.Tracks[0])
	}
	if cloudRes.Tracks[1].ID != 9002 || cloudRes.Tracks[1].Name != "富士山下" || cloudRes.Tracks[1].Artist != "陈奕迅" {
		t.Fatalf("expected filename fallback for track[1], got %+v", cloudRes.Tracks[1])
	}

	// 2. Direct Cloud track whose SimpleSong ID (186016) fails resolves cleanly via alternate CloudSongID (9001).
	resDirectAlt, err := c.ResolveTrackStream(context.Background(), cloudRes.Tracks[0], "lossless")
	if err != nil {
		t.Fatalf("ResolveTrackStream alt CloudSongID failed: %v", err)
	}
	if resDirectAlt.URL != "https://cdn.example.com/cloud-9001.flac" || resDirectAlt.IsTrial {
		t.Fatalf("unexpected resolved alt cloud stream: %+v", resDirectAlt)
	}

	// 3. Reset cloud cache and verify lazy cloud sync rescues a copyright-blocked playlist track (ID=777777) by normalized title+artist.
	c.invalidateCloudCache()
	cloudGetCalls = 0
	playlistTrackNoCopyright := protocol.Track{
		ID:     777777,
		Name:   "　富士山下　", // full-width spaces around title
		Artist: "陈奕迅",
	}
	resRescued, err := c.ResolveTrackStream(context.Background(), playlistTrackNoCopyright, "exhigh")
	if err != nil {
		t.Fatalf("ResolveTrackStream fallback by title+artist failed: %v", err)
	}
	if resRescued.URL != "https://cdn.example.com/cloud-9002.mp3" {
		t.Fatalf("expected cloud track 9002 URL, got %+v", resRescued)
	}
	if cloudGetCalls != 1 {
		t.Fatalf("expected 1 lazy cloud/get sync call, got %d", cloudGetCalls)
	}

	// 4. Trial-only playlist track (ID=888888) upgrades to full non-trial Cloud Disk track (cached index -> 0 extra cloud/get calls).
	trialTrack := protocol.Track{
		ID:     888888,
		Name:   "晴天",
		Artist: "周杰伦",
	}
	resUpgraded, err := c.ResolveTrackStream(context.Background(), trialTrack, "lossless")
	if err != nil {
		t.Fatalf("ResolveTrackStream upgrade trial failed: %v", err)
	}
	if resUpgraded.IsTrial || resUpgraded.URL != "https://cdn.example.com/cloud-9001.flac" {
		t.Fatalf("expected non-trial cloud stream 9001, got %+v", resUpgraded)
	}
	if cloudGetCalls != 1 {
		t.Fatalf("expected cached cloud index reuse (cloudGetCalls=1), got %d", cloudGetCalls)
	}

	// 5. Instrumental guard: regular song "夜曲" MUST NOT falsely match "夜曲 (伴奏)" in Cloud Disk.
	if _, err := c.ResolveTrackStream(context.Background(), protocol.Track{
		ID:     666666,
		Name:   "夜曲",
		Artist: "周杰伦",
	}, "exhigh"); err == nil {
		t.Fatalf("expected no match for vocal track against instrumental-only cloud track")
	}

	// 6. Logout invalidates cloudCache cleanly.
	c.Logout()
	c.cloudMu.RLock()
	cacheAfterLogout := c.cloudCache
	c.cloudMu.RUnlock()
	if cacheAfterLogout != nil {
		t.Fatalf("expected cloudCache cleared on Logout")
	}
}

func TestScrobbleRecentSubPlaylistIntelligenceFMTrashAndRefresh(t *testing.T) {
	c := newLoggedInTestClient(t, "u_features")
	var (
		gotPaths     []string
		weblogCalls  int
		gotRefreshCk bool
	)
	c.SetHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotPaths = append(gotPaths, r.URL.Path+"?"+r.URL.RawQuery)
			switch r.URL.Path {
			case "/weapi/feedback/weblog":
				if err := r.ParseForm(); err != nil {
					t.Fatalf("parse weblog form: %v", err)
				}
				if r.FormValue("params") == "" || r.FormValue("encSecKey") == "" {
					t.Fatalf("missing weapi params/encSecKey in weblog request")
				}
				weblogCalls++
				return jsonResponse(http.StatusOK, `{"code":200}`), nil
			case "/weapi/play-record/song/list":
				return jsonResponse(http.StatusOK, `{
					"code": 200,
					"data": {
						"total": 3,
						"list": [
							{"resourceId":"101","playTime":1000,"data":{"id":101,"name":"Song A","dt":180000,"ar":[{"id":1,"name":"Art A"}],"al":{"id":10,"name":"Alb A"}}},
							{"resourceId":"101","playTime":900,"data":{"id":101,"name":"Song A dup","dt":180000,"ar":[{"id":1,"name":"Art A"}],"al":{"id":10,"name":"Alb A"}}},
							{"resourceId":"102","playTime":800,"data":null},
							{"resourceId":"103","playTime":700,"data":{"id":103,"name":"Song C","dt":200000,"ar":[{"id":2,"name":"Art C"}],"al":{"id":11,"name":"Alb C"}}}
						]
					}
				}`), nil
			case "/weapi/playlist/subscribe", "/weapi/playlist/unsubscribe":
				return jsonResponse(http.StatusOK, `{"code":200}`), nil
			case "/weapi/playmode/intelligence/list":
				return jsonResponse(http.StatusOK, `{
					"code": 200,
					"data": [
						{"id": 201, "songInfo": {"id": 201, "name": "Heart 1", "dt": 210000, "ar": [{"id": 5, "name": "Singer"}], "al": {"id": 50, "name": "Album"}}},
						{"id": 202, "songInfo": null},
						{"id": 201, "songInfo": {"id": 201, "name": "Heart 1 dup", "dt": 210000}}
					]
				}`), nil
			case "/weapi/radio/trash/add":
				return jsonResponse(http.StatusOK, `{"code":200}`), nil
			case "/weapi/login/token/refresh":
				resp := jsonResponse(http.StatusOK, `{"code":200}`)
				resp.Header.Add("Set-Cookie", "MUSIC_U=u_refreshed; Path=/; Domain=.music.163.com")
				gotRefreshCk = true
				return resp, nil
			default:
				t.Fatalf("unexpected request: %s", r.URL.String())
				return nil, nil
			}
		}),
	})

	// MapPlaySourceToWeblog
	if st, sid := MapPlaySourceToWeblog(&protocol.PlaySource{Kind: "playlist", ID: 99}); st != "list" || sid != 99 {
		t.Fatalf("playlist map = (%q, %d)", st, sid)
	}
	if st, sid := MapPlaySourceToWeblog(&protocol.PlaySource{Kind: "daily", ID: 5}); st != "dailySongRecommend" || sid != 0 {
		t.Fatalf("daily map = (%q, %d)", st, sid)
	}
	if st, sid := MapPlaySourceToWeblog(&protocol.PlaySource{Kind: "fm"}); st != "userfm" || sid != 0 {
		t.Fatalf("fm map = (%q, %d)", st, sid)
	}

	// ReportPlayStart / ReportPlayEnd & payload shapes
	if err := c.ReportPlayStart(context.Background(), 101, "list", 99); err != nil {
		t.Fatalf("ReportPlayStart failed: %v", err)
	}
	if err := c.ReportPlayEnd(context.Background(), PlayReport{SongID: 101, SourceType: "list", SourceID: 99, PlayedSec: 175, EndType: "playend"}); err != nil {
		t.Fatalf("ReportPlayEnd failed: %v", err)
	}
	if weblogCalls != 2 {
		t.Fatalf("expected 2 weblog requests, got %d", weblogCalls)
	}
	startLogs := buildPlayStartLogs(101, 99)
	endLogs := buildPlayEndLogs(PlayReport{SongID: 101, SourceType: "list", SourceID: 99, PlayedSec: 175, EndType: "playend"})
	if startLogs[0]["action"] != "startplay" || endLogs[0]["action"] != "play" {
		t.Fatalf("unexpected weblog actions: start=%+v end=%+v", startLogs, endLogs)
	}
	endJSON, _ := endLogs[0]["json"].(map[string]any)
	if endJSON["end"] != "playend" || endJSON["source"] != "list" || endJSON["sourceId"] != "99" || endJSON["content"] != "id=99" || endJSON["time"] != int64(175) {
		t.Fatalf("unexpected playend json: %+v", endJSON)
	}

	// RecentSongs
	recent, err := c.RecentSongs(50)
	if err != nil {
		t.Fatalf("RecentSongs failed: %v", err)
	}
	if len(recent) != 2 || recent[0].ID != 101 || recent[1].ID != 103 {
		t.Fatalf("unexpected recent songs: %+v", recent)
	}

	// SubPlaylist
	if err := c.SubPlaylist(888, true); err != nil {
		t.Fatalf("SubPlaylist(true) failed: %v", err)
	}
	if err := c.SubPlaylist(888, false); err != nil {
		t.Fatalf("SubPlaylist(false) failed: %v", err)
	}

	// IntelligenceList
	intel, err := c.IntelligenceList(201, 888)
	if err != nil {
		t.Fatalf("IntelligenceList failed: %v", err)
	}
	if len(intel) != 1 || intel[0].ID != 201 {
		t.Fatalf("unexpected intelligence list: %+v", intel)
	}

	// FMTrash
	if err := c.FMTrash(301, 18); err != nil {
		t.Fatalf("FMTrash failed: %v", err)
	}

	// RefreshLogin persists refreshed cookie into jar
	if err := c.RefreshLogin(context.Background()); err != nil {
		t.Fatalf("RefreshLogin failed: %v", err)
	}
	if !gotRefreshCk {
		t.Fatalf("expected refresh endpoint to be called")
	}
	musicURL, _ := url.Parse("https://music.163.com")
	if got := cookieValueFromJar(c.cookieJar(), musicURL, "MUSIC_U"); got != "u_refreshed" {
		t.Fatalf("expected refreshed MUSIC_U cookie, got %q", got)
	}

	// rawPlaylist fields mapping
	var rp rawPlaylist
	if err := json.Unmarshal([]byte(`{"id":7,"name":"PL","userId":42,"subscribed":true,"specialType":5,"creator":{"userId":42,"nickname":"Alice"}}`), &rp); err != nil {
		t.Fatalf("unmarshal rawPlaylist: %v", err)
	}
	dto := rp.toDTO()
	if dto.UserID != 42 || !dto.Subscribed || dto.SpecialType != 5 || dto.Creator != "Alice" {
		t.Fatalf("unexpected Playlist DTO: %+v", dto)
	}

	foundTrashQuery := false
	for _, p := range gotPaths {
		if strings.Contains(p, "/weapi/radio/trash/add?alg=RT&songId=301&time=18") {
			foundTrashQuery = true
		}
	}
	if !foundTrashQuery {
		t.Fatalf("expected fm trash query params in requests, got %v", gotPaths)
	}
}
