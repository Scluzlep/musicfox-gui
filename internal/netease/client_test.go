package netease

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestApplyProxyMode(t *testing.T) {
	origEnv := make(map[string]envValue, len(proxyEnvKeys))
	for k, v := range initialProxyEnv {
		origEnv[k] = v
	}
	t.Cleanup(func() {
		proxyMu.Lock()
		initialProxyEnv = origEnv
		proxyMu.Unlock()
		ApplyProxyMode("direct")
	})

	proxyMu.Lock()
	initialProxyEnv = map[string]envValue{
		"HTTP_PROXY":  {val: "http://127.0.0.1:7897", set: true},
		"HTTPS_PROXY": {val: "http://127.0.0.1:7897", set: true},
	}
	proxyMu.Unlock()

	ApplyProxyMode("direct")
	if got := os.Getenv("HTTP_PROXY"); got != "" {
		t.Fatalf("expected HTTP_PROXY unset in direct mode, got %q", got)
	}
	if got := os.Getenv("HTTPS_PROXY"); got != "" {
		t.Fatalf("expected HTTPS_PROXY unset in direct mode, got %q", got)
	}
	if tr, ok := http.DefaultTransport.(*http.Transport); !ok || tr.Proxy != nil {
		t.Fatalf("expected DefaultTransport.Proxy == nil in direct mode")
	}

	ApplyProxyMode("system")
	if got := os.Getenv("HTTP_PROXY"); got != "http://127.0.0.1:7897" {
		t.Fatalf("expected HTTP_PROXY restored in system mode, got %q", got)
	}
	if tr, ok := http.DefaultTransport.(*http.Transport); !ok || tr.Proxy == nil {
		t.Fatalf("expected DefaultTransport.Proxy non-nil in system mode")
	}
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

	if _, ok := isPlayableAudioType("m4a", "https://cdn.example.com/a.m4a"); ok {
		t.Fatalf("expected m4a to be skipped as non-playable")
	}
	if _, ok := isPlayableAudioType("mp4", "https://cdn.example.com/a.mp4"); ok {
		t.Fatalf("expected mp4 to be skipped as non-playable")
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

func TestInitialProxyURLOrder(t *testing.T) {
	proxyMu.Lock()
	origEnv := make(map[string]envValue, len(initialProxyEnv))
	for k, v := range initialProxyEnv {
		origEnv[k] = v
	}
	t.Cleanup(func() {
		proxyMu.Lock()
		initialProxyEnv = origEnv
		proxyMu.Unlock()
	})

	initialProxyEnv = map[string]envValue{
		"ALL_PROXY":  {val: "socks5://127.0.0.1:1080", set: true},
		"HTTP_PROXY": {val: "http://127.0.0.1:7891", set: true},
		"https_proxy": {
			val: "http://127.0.0.1:7890",
			set: true,
		},
	}
	proxyMu.Unlock()

	if got := InitialProxyURL(); got != "http://127.0.0.1:7890" {
		t.Fatalf("InitialProxyURL() = %q, want http://127.0.0.1:7890", got)
	}

	proxyMu.Lock()
	initialProxyEnv = map[string]envValue{
		"HTTPS_PROXY": {val: "   ", set: true},
		"all_proxy":   {val: " socks5://127.0.0.1:1080 ", set: true},
	}
	proxyMu.Unlock()

	if got := InitialProxyURL(); got != "socks5://127.0.0.1:1080" {
		t.Fatalf("InitialProxyURL() = %q, want socks5://127.0.0.1:1080", got)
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

func TestPlaylistDetailMetadataAndChunkedTracks(t *testing.T) {
	origTransport := http.DefaultTransport
	t.Cleanup(func() {
		http.DefaultTransport = origTransport
	})

	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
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
			body = `{
				"code": 200,
				"songs": [
					{"id": 101, "name": "Song 1", "alia": ["A1"], "dt": 180000, "ar": [{"id": 1, "name": "Art 1"}], "al": {"id": 10, "name": "Alb 1", "picUrl": "http://p1.music.126.net/1.jpg"}},
					{"id": 202, "name": "Song 2", "tns": ["Trans 2"], "dt": 210000, "ar": [{"id": 2, "name": "Art 2"}], "al": {"id": 20, "name": "Alb 2", "picUrl": "http://p1.music.126.net/2.jpg"}}
				]
			}`
		default:
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Body:       io.NopCloser(strings.NewReader(`{"code":404}`)),
				Header:     make(http.Header),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})

	c := NewClient(nil)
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

	tracks, err := c.PlaylistTracks(9901)
	if err != nil {
		t.Fatalf("PlaylistTracks failed: %v", err)
	}
	if len(tracks) != 2 || tracks[1].ID != 202 {
		t.Fatalf("unexpected PlaylistTracks result: %+v", tracks)
	}
}
