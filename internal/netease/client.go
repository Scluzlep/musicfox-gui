package netease

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/buger/jsonparser"
	"github.com/go-musicfox/netease-music/util"
	qrcode "github.com/skip2/go-qrcode"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/lyric"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
	"github.com/Scluzlep/musicfox-gui/internal/win32"
)

const (
	songDetailChunkSize = 400
	defaultBrowserUA    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
)

var (
	proxyEnvKeys = []string{
		"HTTP_PROXY",
		"HTTPS_PROXY",
		"ALL_PROXY",
		"http_proxy",
		"https_proxy",
		"all_proxy",
	}

	proxyMu         sync.Mutex
	initialProxyEnv = make(map[string]envValue)

	allQualityTiers = []string{
		"jymaster",
		"sky",
		"jyeffect",
		"hires",
		"lossless",
		"exhigh",
		"higher",
		"standard",
	}
)

type envValue struct {
	val string
	set bool
}

func init() {
	hasAny := false
	for _, k := range proxyEnvKeys {
		v, ok := os.LookupEnv(k)
		initialProxyEnv[k] = envValue{val: v, set: ok}
		if ok && strings.TrimSpace(v) != "" {
			hasAny = true
		}
	}
	if hasAny {
		// Prime stdlib envProxyOnce with the original environment before direct mode unsets it.
		if u, err := url.Parse("https://music.163.com"); err == nil {
			_, _ = http.ProxyFromEnvironment(&http.Request{URL: u})
		}
	}
}

// InitialProxyURL returns the first non-empty proxy URL captured at process startup.
func InitialProxyURL() string {
	proxyMu.Lock()
	defer proxyMu.Unlock()
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		if snap, ok := initialProxyEnv[k]; ok && snap.set {
			if v := strings.TrimSpace(snap.val); v != "" {
				return v
			}
		}
	}
	return ""
}

// ApplyProxyMode toggles process proxy environment variables and http.DefaultTransport.Proxy.
func ApplyProxyMode(mode string) {
	proxyMu.Lock()
	defer proxyMu.Unlock()

	if mode == "system" {
		for _, k := range proxyEnvKeys {
			_ = os.Unsetenv(k)
		}
		hasEnv := false
		for _, k := range proxyEnvKeys {
			if snap, ok := initialProxyEnv[k]; ok && snap.set && strings.TrimSpace(snap.val) != "" {
				_ = os.Setenv(k, snap.val)
				hasEnv = true
			}
		}
		if t, ok := http.DefaultTransport.(*http.Transport); ok {
			t.Proxy = http.ProxyFromEnvironment
			if !hasEnv {
				if sysProxy := win32.ReadSystemProxy(); sysProxy != "" {
					if u, err := url.Parse(sysProxy); err == nil {
						t.Proxy = http.ProxyURL(u)
					}
				}
			}
			t.CloseIdleConnections()
		}
		return
	}

	for _, k := range proxyEnvKeys {
		_ = os.Unsetenv(k)
	}
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.Proxy = nil
		t.CloseIdleConnections()
	}
}

type Client struct {
	jar *config.PersistentCookieJar

	likeMu  sync.RWMutex
	likedID map[int64]bool
}

func NewClient(jar *config.PersistentCookieJar) *Client {
	if jar != nil {
		util.SetGlobalCookieJar(jar)
	}
	return &Client{
		jar:     jar,
		likedID: make(map[int64]bool),
	}
}

func (c *Client) cookieJar() http.CookieJar {
	if c != nil && c.jar != nil {
		return c.jar
	}
	return util.GetGlobalCookieJar()
}

func (c *Client) callWeapi(apiURL string, data map[string]any, cookies ...*http.Cookie) (int, []byte, error) {
	return callWeapiJSONWithJar(c.cookieJar(), apiURL, data, cookies)
}

func callWeapiJSON(apiURL string, data map[string]any) (int, []byte, error) {
	return callWeapiJSONWithJar(util.GetGlobalCookieJar(), apiURL, data, nil)
}

func callWeapiJSONWithJar(jar http.CookieJar, apiURL string, data map[string]any, cookies []*http.Cookie) (int, []byte, error) {
	payload := make(map[string]any, len(data)+1)
	for k, v := range data {
		payload[k] = v
	}
	if _, ok := payload["csrf_token"]; !ok {
		payload["csrf_token"] = util.GetCsrfToken(jar)
	}

	encoded, err := util.ApiParamsEncode(payload)
	if err != nil {
		return 0, nil, fmt.Errorf("encode weapi params: %w", err)
	}
	form := url.Values{}
	for k, v := range encoded {
		form.Set(k, v)
	}

	req, err := http.NewRequest(http.MethodPost, apiURL, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", "https://music.163.com")
	req.Header.Set("Origin", "https://music.163.com")
	req.Header.Set("User-Agent", defaultBrowserUA)
	for _, ck := range cookies {
		if ck != nil {
			req.AddCookie(ck)
		}
	}

	httpClient := &http.Client{
		Timeout:   15 * time.Second,
		Transport: http.DefaultTransport,
		Jar:       jar,
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
	if err != nil {
		return resp.StatusCode, nil, err
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return resp.StatusCode, body, fmt.Errorf("netease returned non-JSON response (http %d): %s", resp.StatusCode, previewNonJSON(trimmed))
	}

	var env struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return resp.StatusCode, trimmed, fmt.Errorf("netease invalid JSON (http %d): %w", resp.StatusCode, err)
	}
	code := env.Code
	if code == 0 {
		code = resp.StatusCode
	}
	return code, trimmed, nil
}

func previewNonJSON(trimmed []byte) string {
	if len(trimmed) == 0 {
		return "empty body"
	}
	s := strings.Join(strings.Fields(string(trimmed)), " ")
	const maxLen = 120
	if len(s) > maxLen {
		return s[:maxLen] + "..."
	}
	return s
}

func apiError(op string, code int, body []byte) error {
	if msg, err := jsonparser.GetString(body, "message"); err == nil && msg != "" {
		return fmt.Errorf("%s (%d): %s", op, code, msg)
	}
	if msg, err := jsonparser.GetString(body, "msg"); err == nil && msg != "" {
		return fmt.Errorf("%s (%d): %s", op, code, msg)
	}
	return fmt.Errorf("%s (code=%d)", op, code)
}

func (c *Client) HasLoginCookie() bool {
	return c.jar != nil && c.jar.HasMusicU()
}

func (c *Client) Logout() {
	_, _, _ = c.callWeapi("https://music.163.com/weapi/logout", map[string]any{})
	if c.jar != nil {
		c.jar.Clear()
	}
	c.likeMu.Lock()
	c.likedID = make(map[int64]bool)
	c.likeMu.Unlock()
}

func (c *Client) StartQRLogin() (protocol.QRStartResponse, error) {
	code, body, err := c.callWeapi("https://music.163.com/weapi/login/qrcode/unikey", map[string]any{
		"type":         1,
		"noCheckToken": true,
	})
	if err != nil {
		return protocol.QRStartResponse{}, err
	}
	if code != 200 {
		return protocol.QRStartResponse{}, apiError("failed to get QR key", code, body)
	}
	var payload struct {
		UniKey string `json:"unikey"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return protocol.QRStartResponse{}, err
	}
	if payload.UniKey == "" {
		return protocol.QRStartResponse{}, fmt.Errorf("empty QR unikey")
	}
	chainID := util.GenerateChainID(c.cookieJar())
	qrURL := "http://music.163.com/login?codekey=" + payload.UniKey + "&chainId=" + chainID
	pngBytes, err := qrcode.Encode(qrURL, qrcode.Medium, 256)
	if err != nil {
		return protocol.QRStartResponse{}, err
	}
	return protocol.QRStartResponse{
		UniKey:      payload.UniKey,
		QRCodeURL:   qrURL,
		QRPNGBase64: base64.StdEncoding.EncodeToString(pngBytes),
	}, nil
}

func (c *Client) CheckQRLogin(unikey string) (protocol.QRCheckResponse, error) {
	if unikey == "" {
		return protocol.QRCheckResponse{}, fmt.Errorf("empty unikey")
	}
	jar := c.cookieJar()
	util.ApplyRequestStrategy(jar)
	code, body, err := c.callWeapi("https://music.163.com/weapi/login/qrcode/client/login", map[string]any{
		"type":         1,
		"noCheckToken": true,
		"key":          unikey,
	})
	if err != nil {
		return protocol.QRCheckResponse{}, err
	}
	msg, _ := jsonparser.GetString(body, "message")
	res := protocol.QRCheckResponse{
		Code:    code,
		Message: msg,
	}
	if code == 803 {
		if c.jar != nil {
			c.jar.SaveNow()
		}
		var accErr error
		for attempt := 0; attempt < 3; attempt++ {
			prof, err := c.AccountInfo()
			if err == nil && prof != nil {
				res.Profile = prof
				accErr = nil
				break
			}
			accErr = err
			if attempt < 2 {
				time.Sleep(250 * time.Millisecond)
			}
		}
		if res.Profile == nil && accErr != nil {
			res.Message = accErr.Error()
		}
	}
	return res, nil
}

func (c *Client) AccountInfo() (*protocol.UserProfile, error) {
	code, body, err := c.callWeapi("https://music.163.com/weapi/nuser/account/get", map[string]any{})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("account info failed", code, body)
	}
	var payload struct {
		Code    int `json:"code"`
		Profile *struct {
			UserID    int64  `json:"userId"`
			Nickname  string `json:"nickname"`
			AvatarURL string `json:"avatarUrl"`
		} `json:"profile"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if payload.Profile == nil || payload.Profile.UserID == 0 {
		return nil, fmt.Errorf("not logged in")
	}
	return &protocol.UserProfile{
		UserID:    payload.Profile.UserID,
		Nickname:  payload.Profile.Nickname,
		AvatarURL: normalizeHTTPS(payload.Profile.AvatarURL),
	}, nil
}

func (c *Client) RefreshLikes(uid int64) error {
	if uid == 0 {
		return nil
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/song/like/get", map[string]any{
		"uid": uid,
	})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("likelist failed", code, body)
	}
	var payload struct {
		IDs []int64 `json:"ids"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return err
	}
	next := make(map[int64]bool, len(payload.IDs))
	for _, id := range payload.IDs {
		next[id] = true
	}
	c.likeMu.Lock()
	c.likedID = next
	c.likeMu.Unlock()
	return nil
}

func (c *Client) IsLiked(id int64) bool {
	c.likeMu.RLock()
	defer c.likeMu.RUnlock()
	return c.likedID[id]
}

func (c *Client) LikedIDs() []int64 {
	c.likeMu.RLock()
	defer c.likeMu.RUnlock()
	ids := make([]int64, 0, len(c.likedID))
	for id, liked := range c.likedID {
		if liked {
			ids = append(ids, id)
		}
	}
	return ids
}

func (c *Client) SetLike(id int64, like bool) error {
	code, body, err := c.callWeapi("https://music.163.com/weapi/radio/like", map[string]any{
		"trackId": strconv.FormatInt(id, 10),
		"alg":     "itembased",
		"time":    "3",
		"like":    strconv.FormatBool(like),
	}, &http.Cookie{Name: "os", Value: "pc"}, &http.Cookie{Name: "appver", Value: "2.7.1.198277"})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("like failed", code, body)
	}
	c.likeMu.Lock()
	if like {
		c.likedID[id] = true
	} else {
		delete(c.likedID, id)
	}
	c.likeMu.Unlock()
	return nil
}

func (c *Client) UserPlaylists(uid int64) ([]protocol.Playlist, error) {
	if uid == 0 {
		return nil, fmt.Errorf("not logged in")
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/user/playlist", map[string]any{
		"uid":          uid,
		"limit":        200,
		"offset":       0,
		"includeVideo": true,
	})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("user playlist failed", code, body)
	}
	var payload struct {
		Playlist []rawPlaylist `json:"playlist"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	return convertPlaylists(payload.Playlist), nil
}

type songIDRef struct {
	ID int64 `json:"id"`
}

func buildSongDetailParams(ids []int64) (string, string) {
	refs := make([]songIDRef, len(ids))
	idStrs := make([]string, len(ids))
	for i, id := range ids {
		refs[i] = songIDRef{ID: id}
		idStrs[i] = strconv.FormatInt(id, 10)
	}
	cBytes, _ := json.Marshal(refs)
	return string(cBytes), "[" + strings.Join(idStrs, ",") + "]"
}

func (c *Client) PlaylistTracks(pid int64) ([]protocol.Track, error) {
	detail, err := c.PlaylistDetail(pid)
	if err != nil {
		return nil, err
	}
	return detail.Tracks, nil
}

func (c *Client) PlaylistDetail(pid int64) (protocol.PlaylistDetailResponse, error) {
	if pid <= 0 {
		return protocol.PlaylistDetailResponse{}, fmt.Errorf("invalid playlist id %d", pid)
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/v6/playlist/detail", map[string]any{
		"id": pid,
		"n":  100000,
		"s":  0,
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return protocol.PlaylistDetailResponse{}, err
	}
	if code != 200 {
		return protocol.PlaylistDetailResponse{}, apiError("playlist detail failed", code, body)
	}

	var detail struct {
		Playlist struct {
			rawPlaylist
			Tracks   []rawTrack `json:"tracks"`
			TrackIDs []struct {
				ID int64 `json:"id"`
			} `json:"trackIds"`
		} `json:"playlist"`
	}
	if err := json.Unmarshal(body, &detail); err != nil {
		return protocol.PlaylistDetailResponse{}, err
	}

	plMeta := detail.Playlist.rawPlaylist.toDTO()
	if plMeta.ID == 0 {
		plMeta.ID = pid
	}

	if len(detail.Playlist.TrackIDs) == 0 {
		return protocol.PlaylistDetailResponse{
			Playlist: plMeta,
			Tracks:   c.convertTracks(detail.Playlist.Tracks, false),
		}, nil
	}

	byID := make(map[int64]rawTrack, len(detail.Playlist.TrackIDs))
	for _, rt := range detail.Playlist.Tracks {
		if rt.ID != 0 {
			byID[rt.ID] = rt
		}
	}

	orderedIDs := make([]int64, 0, len(detail.Playlist.TrackIDs))
	uniqueIDs := make([]int64, 0, len(detail.Playlist.TrackIDs))
	seen := make(map[int64]bool, len(detail.Playlist.TrackIDs))
	for _, item := range detail.Playlist.TrackIDs {
		if item.ID == 0 {
			continue
		}
		orderedIDs = append(orderedIDs, item.ID)
		if !seen[item.ID] {
			seen[item.ID] = true
			uniqueIDs = append(uniqueIDs, item.ID)
		}
	}

	for start := 0; start < len(uniqueIDs); start += songDetailChunkSize {
		end := start + songDetailChunkSize
		if end > len(uniqueIDs) {
			end = len(uniqueIDs)
		}
		chunk := uniqueIDs[start:end]
		cParam, idsParam := buildSongDetailParams(chunk)
		dCode, dBody, dErr := c.callWeapi("https://music.163.com/weapi/v3/song/detail", map[string]any{
			"c":   cParam,
			"ids": idsParam,
		}, &http.Cookie{Name: "os", Value: "pc"})
		if dErr != nil {
			return protocol.PlaylistDetailResponse{}, dErr
		}
		if dCode != 200 {
			return protocol.PlaylistDetailResponse{}, apiError("song detail failed", dCode, dBody)
		}
		var songsResp struct {
			Songs []rawTrack `json:"songs"`
		}
		if err := json.Unmarshal(dBody, &songsResp); err != nil {
			return protocol.PlaylistDetailResponse{}, err
		}
		for _, rt := range songsResp.Songs {
			if rt.ID != 0 {
				byID[rt.ID] = rt
			}
		}
	}

	out := make([]protocol.Track, 0, len(orderedIDs))
	for _, id := range orderedIDs {
		if rt, ok := byID[id]; ok {
			out = append(out, rt.toDTO(c.IsLiked))
		}
	}
	return protocol.PlaylistDetailResponse{
		Playlist: plMeta,
		Tracks:   out,
	}, nil
}

func (c *Client) CloudTracks(limit, offset int) (protocol.CloudResponse, error) {
	if limit <= 0 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/v1/cloud/get", map[string]any{
		"limit":  limit,
		"offset": offset,
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return protocol.CloudResponse{}, err
	}
	if code != 200 {
		return protocol.CloudResponse{}, apiError("user cloud failed", code, body)
	}
	var payload struct {
		Count   int  `json:"count"`
		HasMore bool `json:"hasMore"`
		Data    []struct {
			SongID     int64     `json:"songId"`
			SongName   string    `json:"songName"`
			Artist     string    `json:"artist"`
			Album      string    `json:"album"`
			SimpleSong *rawTrack `json:"simpleSong"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return protocol.CloudResponse{}, err
	}
	tracks := make([]protocol.Track, 0, len(payload.Data))
	for _, item := range payload.Data {
		var t protocol.Track
		if item.SimpleSong != nil {
			t = item.SimpleSong.toDTO(c.IsLiked)
		}
		if t.ID == 0 {
			t.ID = item.SongID
		}
		if t.Name == "" {
			t.Name = item.SongName
		}
		if t.Artist == "" {
			t.Artist = item.Artist
		}
		if t.Album == "" {
			t.Album = item.Album
		}
		t.IsCloud = true
		t.Liked = c.IsLiked(t.ID)
		if t.ID != 0 {
			tracks = append(tracks, t)
		}
	}
	return protocol.CloudResponse{
		Total:   payload.Count,
		HasMore: payload.HasMore,
		Tracks:  tracks,
	}, nil
}

func (c *Client) Search(query string, searchType, limit, offset int) (protocol.SearchResponse, error) {
	if searchType == 0 {
		searchType = 1
	}
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/cloudsearch/pc", map[string]any{
		"s":      query,
		"type":   searchType,
		"limit":  limit,
		"offset": offset,
		"total":  true,
	})
	if err != nil {
		return protocol.SearchResponse{}, err
	}
	if code != 200 {
		return protocol.SearchResponse{}, apiError("search failed", code, body)
	}

	switch searchType {
	case 1000:
		var payload struct {
			Result struct {
				Playlists []rawPlaylist `json:"playlists"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return protocol.SearchResponse{}, err
		}
		return protocol.SearchResponse{
			Playlists: convertPlaylists(payload.Result.Playlists),
		}, nil
	case 10:
		var payload struct {
			Result struct {
				Albums []rawAlbum `json:"albums"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return protocol.SearchResponse{}, err
		}
		albums := make([]protocol.Album, 0, len(payload.Result.Albums))
		for _, a := range payload.Result.Albums {
			albums = append(albums, a.toDTO())
		}
		return protocol.SearchResponse{Albums: albums}, nil
	case 100:
		var payload struct {
			Result struct {
				Artists []rawArtist `json:"artists"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return protocol.SearchResponse{}, err
		}
		artists := make([]protocol.Artist, 0, len(payload.Result.Artists))
		for _, a := range payload.Result.Artists {
			artists = append(artists, a.toDTO())
		}
		return protocol.SearchResponse{Artists: artists}, nil
	default:
		var payload struct {
			Result struct {
				Songs []rawTrack `json:"songs"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return protocol.SearchResponse{}, err
		}
		return protocol.SearchResponse{
			Songs: c.convertTracks(payload.Result.Songs, false),
		}, nil
	}
}

func (c *Client) ManipulatePlaylist(op string, pid, trackID int64) error {
	trackIDsParam := fmt.Sprintf("[%d]", trackID)
	code, body, err := c.callWeapi("https://music.163.com/weapi/playlist/manipulate/tracks", map[string]any{
		"op":       op,
		"pid":      pid,
		"trackIds": trackIDsParam,
		"imme":     "true",
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return err
	}
	if code == 512 {
		// Some NetEase endpoints require duplicated single-track array on older accounts.
		code, body, err = c.callWeapi("https://music.163.com/weapi/playlist/manipulate/tracks", map[string]any{
			"op":       op,
			"pid":      pid,
			"trackIds": fmt.Sprintf("[%d,%d]", trackID, trackID),
			"imme":     "true",
		}, &http.Cookie{Name: "os", Value: "pc"})
		if err != nil {
			return err
		}
	}
	if code != 200 {
		return apiError("playlist op failed", code, body)
	}
	return nil
}

func (c *Client) CreatePlaylist(name string, privacy bool) (protocol.Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return protocol.Playlist{}, fmt.Errorf("playlist name cannot be empty")
	}
	priv := "0"
	if privacy {
		priv = "10"
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/playlist/create", map[string]any{
		"name":    name,
		"privacy": priv,
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return protocol.Playlist{}, err
	}
	if code != 200 {
		return protocol.Playlist{}, apiError("create playlist failed", code, body)
	}
	var payload struct {
		ID       int64       `json:"id"`
		Playlist rawPlaylist `json:"playlist"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return protocol.Playlist{}, err
	}
	pl := payload.Playlist.toDTO()
	if pl.ID == 0 {
		pl.ID = payload.ID
	}
	if pl.Name == "" {
		pl.Name = name
	}
	return pl, nil
}

func (c *Client) DeletePlaylist(pid int64) error {
	if pid <= 0 {
		return fmt.Errorf("invalid playlist id %d", pid)
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/playlist/remove", map[string]any{
		"ids": fmt.Sprintf("[%d]", pid),
	}, &http.Cookie{Name: "os", Value: "pc"})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("delete playlist failed", code, body)
	}
	return nil
}

func (c *Client) RecommendSongs() ([]protocol.Track, error) {
	code, body, err := c.callWeapi("https://music.163.com/weapi/v3/discovery/recommend/songs", map[string]any{},
		&http.Cookie{Name: "os", Value: "ios"},
	)
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("recommend songs failed", code, body)
	}
	var payload struct {
		Data struct {
			DailySongs []rawTrack `json:"dailySongs"`
		} `json:"data"`
		Recommend []rawTrack `json:"recommend"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	raw := payload.Data.DailySongs
	if len(raw) == 0 {
		raw = payload.Recommend
	}
	return c.convertTracks(raw, false), nil
}

func (c *Client) RecommendPlaylists() ([]protocol.Playlist, error) {
	var out []protocol.Playlist
	seen := make(map[int64]bool)
	appendUnique := func(items []rawPlaylist) {
		for _, p := range items {
			if p.ID == 0 || seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			out = append(out, p.toDTO())
		}
	}

	var firstErr error
	if c.HasLoginCookie() {
		code, body, err := c.callWeapi("https://music.163.com/weapi/v1/discovery/recommend/resource", map[string]any{})
		if err != nil {
			firstErr = err
		} else if code != 200 {
			firstErr = apiError("recommend resource failed", code, body)
		} else {
			var payload struct {
				Recommend []rawPlaylist `json:"recommend"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				firstErr = err
			} else {
				appendUnique(payload.Recommend)
			}
		}
	}

	if len(out) < 12 {
		code, body, err := c.callWeapi("https://music.163.com/weapi/personalized/playlist", map[string]any{
			"limit": 30,
			"order": "true",
			"n":     1000,
		}, &http.Cookie{Name: "os", Value: "pc"})
		if err != nil {
			if len(out) == 0 {
				if firstErr != nil {
					return nil, firstErr
				}
				return nil, err
			}
		} else if code != 200 {
			if len(out) == 0 {
				if firstErr != nil {
					return nil, firstErr
				}
				return nil, apiError("personalized playlists failed", code, body)
			}
		} else {
			var payload struct {
				Result []rawPlaylist `json:"result"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				if len(out) == 0 {
					return nil, err
				}
			} else {
				appendUnique(payload.Result)
			}
		}
	}

	return out, nil
}

func (c *Client) PersonalFM() ([]protocol.Track, error) {
	code, body, err := c.callWeapi("https://music.163.com/weapi/v1/radio/get", map[string]any{})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("personal fm failed", code, body)
	}
	var payload struct {
		Data []rawTrack `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	return c.convertTracks(payload.Data, false), nil
}

func (c *Client) Toplists() ([]protocol.Playlist, error) {
	code, body, err := c.callWeapi("https://music.163.com/weapi/toplist", map[string]any{})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("toplists failed", code, body)
	}
	var payload struct {
		List []rawPlaylist `json:"list"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	return convertPlaylists(payload.List), nil
}

func (c *Client) ExplorePlaylists(cat string, limit, offset int) ([]protocol.Playlist, error) {
	if strings.TrimSpace(cat) == "" {
		cat = "全部"
	}
	if limit <= 0 {
		limit = 30
	}
	if offset < 0 {
		offset = 0
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/playlist/list", map[string]any{
		"cat":    cat,
		"order":  "hot",
		"limit":  limit,
		"offset": offset,
		"total":  true,
	})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("explore playlists failed", code, body)
	}
	var payload struct {
		Playlists []rawPlaylist `json:"playlists"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	return convertPlaylists(payload.Playlists), nil
}

func (c *Client) AlbumDetail(albumID int64) (protocol.AlbumDetailResponse, error) {
	if albumID <= 0 {
		return protocol.AlbumDetailResponse{}, fmt.Errorf("invalid album id %d", albumID)
	}
	api := fmt.Sprintf("https://music.163.com/weapi/v1/album/%d", albumID)
	code, body, err := c.callWeapi(api, map[string]any{})
	if err != nil {
		return protocol.AlbumDetailResponse{}, err
	}
	if code != 200 {
		return protocol.AlbumDetailResponse{}, apiError("album detail failed", code, body)
	}
	var payload struct {
		Album rawAlbum   `json:"album"`
		Songs []rawTrack `json:"songs"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return protocol.AlbumDetailResponse{}, err
	}
	alb := payload.Album.toDTO()
	if c.HasLoginCookie() {
		if sub, err := c.AlbumDynamic(albumID); err == nil {
			alb.Subscribed = sub
		}
	}
	tracks := c.convertTracks(payload.Songs, false)
	for i := range tracks {
		if tracks[i].PicURL == "" {
			tracks[i].PicURL = alb.PicURL
		}
		if tracks[i].Album == "" {
			tracks[i].Album = alb.Name
		}
		if tracks[i].AlbumID == 0 {
			tracks[i].AlbumID = alb.ID
		}
	}
	return protocol.AlbumDetailResponse{
		Album:  alb,
		Tracks: tracks,
	}, nil
}

func (c *Client) AlbumDynamic(albumID int64) (bool, error) {
	if albumID <= 0 {
		return false, fmt.Errorf("invalid album id %d", albumID)
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/album/detail/dynamic", map[string]any{
		"id": albumID,
	})
	if err != nil {
		return false, err
	}
	if code != 200 {
		return false, apiError("album dynamic failed", code, body)
	}
	var payload struct {
		IsSub bool `json:"isSub"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return false, err
	}
	return payload.IsSub, nil
}

func (c *Client) SubscribedAlbums(limit, offset int) ([]protocol.Album, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/album/sublist", map[string]any{
		"limit":  limit,
		"offset": offset,
		"total":  true,
	})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("subscribed albums failed", code, body)
	}
	var payload struct {
		Data []rawAlbum `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]protocol.Album, 0, len(payload.Data))
	for _, a := range payload.Data {
		dto := a.toDTO()
		dto.Subscribed = true
		out = append(out, dto)
	}
	return out, nil
}

func (c *Client) SubAlbum(albumID int64, subscribe bool) error {
	if albumID <= 0 {
		return fmt.Errorf("invalid album id %d", albumID)
	}
	action := "unsub"
	if subscribe {
		action = "sub"
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/album/"+action, map[string]any{
		"id": albumID,
	})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("album sub failed", code, body)
	}
	return nil
}

func (c *Client) ArtistDetail(artistID int64) (protocol.ArtistDetailResponse, error) {
	if artistID <= 0 {
		return protocol.ArtistDetailResponse{}, fmt.Errorf("invalid artist id %d", artistID)
	}
	var albums []protocol.Album
	albDone := make(chan struct{})
	go func() {
		defer close(albDone)
		if res, err := c.ArtistAlbums(artistID, 50, 0); err == nil {
			albums = res
		}
	}()

	api := fmt.Sprintf("https://music.163.com/weapi/v1/artist/%d", artistID)
	code, body, err := c.callWeapi(api, map[string]any{
		"id": artistID,
	})
	<-albDone
	if err != nil {
		return protocol.ArtistDetailResponse{}, err
	}
	if code != 200 {
		return protocol.ArtistDetailResponse{}, apiError("artist detail failed", code, body)
	}
	var payload struct {
		Artist   rawArtist  `json:"artist"`
		HotSongs []rawTrack `json:"hotSongs"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return protocol.ArtistDetailResponse{}, err
	}
	return protocol.ArtistDetailResponse{
		Artist: payload.Artist.toDTO(),
		Tracks: c.convertTracks(payload.HotSongs, false),
		Albums: albums,
	}, nil
}

func (c *Client) ArtistAlbums(artistID int64, limit, offset int) ([]protocol.Album, error) {
	if artistID <= 0 {
		return nil, fmt.Errorf("invalid artist id %d", artistID)
	}
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	api := fmt.Sprintf("https://music.163.com/weapi/artist/albums/%d", artistID)
	code, body, err := c.callWeapi(api, map[string]any{
		"limit":  limit,
		"offset": offset,
		"total":  true,
	})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("artist albums failed", code, body)
	}
	var payload struct {
		HotAlbums []rawAlbum `json:"hotAlbums"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]protocol.Album, 0, len(payload.HotAlbums))
	for _, a := range payload.HotAlbums {
		out = append(out, a.toDTO())
	}
	return out, nil
}

func (c *Client) SubscribedArtists(limit, offset int) ([]protocol.Artist, error) {
	if limit <= 0 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/artist/sublist", map[string]any{
		"limit":  limit,
		"offset": offset,
		"total":  true,
	})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError("subscribed artists failed", code, body)
	}
	var payload struct {
		Data []rawArtist `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]protocol.Artist, 0, len(payload.Data))
	for _, a := range payload.Data {
		dto := a.toDTO()
		dto.Followed = true
		out = append(out, dto)
	}
	return out, nil
}

func (c *Client) SubArtist(artistID int64, follow bool) error {
	if artistID <= 0 {
		return fmt.Errorf("invalid artist id %d", artistID)
	}
	action := "unsub"
	if follow {
		action = "sub"
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/artist/"+action, map[string]any{
		"artistId":  artistID,
		"artistIds": fmt.Sprintf("[%d]", artistID),
	})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError("artist sub failed", code, body)
	}
	return nil
}

func buildQualityCascade(preferred string) []string {
	pref := strings.ToLower(strings.TrimSpace(preferred))
	startIdx := -1
	for i, tier := range allQualityTiers {
		if tier == pref {
			startIdx = i
			break
		}
	}
	if startIdx < 0 {
		// Default to exhigh if preferred is empty or unrecognized.
		startIdx = 5
	}
	out := make([]string, 0, len(allQualityTiers))
	seen := make(map[string]bool, len(allQualityTiers))
	for _, tier := range allQualityTiers[startIdx:] {
		if !seen[tier] {
			seen[tier] = true
			out = append(out, tier)
		}
	}
	for _, fallback := range []string{"lossless", "exhigh", "higher", "standard"} {
		if !seen[fallback] {
			seen[fallback] = true
			out = append(out, fallback)
		}
	}
	return out
}

func isPlayableAudioType(typ, rawURL string) (string, bool) {
	t := strings.ToLower(strings.TrimSpace(typ))
	switch t {
	case "mp3", "flac", "ogg", "wav":
		return t, true
	case "":
		u := strings.ToLower(rawURL)
		if idx := strings.IndexByte(u, '?'); idx >= 0 {
			u = u[:idx]
		}
		switch {
		case strings.HasSuffix(u, ".flac"):
			return "flac", true
		case strings.HasSuffix(u, ".mp3"):
			return "mp3", true
		case strings.HasSuffix(u, ".ogg"):
			return "ogg", true
		case strings.HasSuffix(u, ".wav"):
			return "wav", true
		default:
			return "", false
		}
	default:
		return t, false
	}
}

func (c *Client) SongURL(songID int64, preferred string) (string, string, error) {
	levels := buildQualityCascade(preferred)
	idsJSON := fmt.Sprintf("[%d]", songID)

	for _, lvl := range levels {
		data := map[string]any{
			"ids":        idsJSON,
			"level":      lvl,
			"encodeType": "flac",
		}
		if lvl == "sky" {
			data["immerseType"] = "c51"
		}
		code, body, err := c.callWeapi("https://music.163.com/weapi/song/enhance/player/url/v1", data)
		if err != nil || code != 200 {
			continue
		}
		var payload struct {
			Data []struct {
				URL  string `json:"url"`
				Type string `json:"type"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &payload); err == nil && len(payload.Data) > 0 && payload.Data[0].URL != "" {
			if ext, ok := isPlayableAudioType(payload.Data[0].Type, payload.Data[0].URL); ok {
				return payload.Data[0].URL, ext, nil
			}
		}
	}

	// Legacy endpoint fallback (often helpful for special cloud tracks).
	for _, br := range []int{999000, 320000} {
		code, body, err := c.callWeapi("https://music.163.com/weapi/song/enhance/player/url", map[string]any{
			"ids": idsJSON,
			"br":  br,
		}, &http.Cookie{Name: "os", Value: "pc"})
		if err != nil || code != 200 {
			continue
		}
		var payload struct {
			Data []struct {
				URL  string `json:"url"`
				Type string `json:"type"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &payload); err == nil && len(payload.Data) > 0 && payload.Data[0].URL != "" {
			if ext, ok := isPlayableAudioType(payload.Data[0].Type, payload.Data[0].URL); ok {
				return payload.Data[0].URL, ext, nil
			}
		}
	}
	return "", "", fmt.Errorf("no playable URL returned for song %d", songID)
}

func (c *Client) Lyrics(songID int64) ([]protocol.LyricLine, error) {
	data := map[string]any{
		"id":  songID,
		"cp":  false,
		"tv":  0,
		"lv":  0,
		"rv":  0,
		"kv":  0,
		"yv":  0,
		"ytv": 0,
		"yrv": 0,
	}
	code, body, err := c.callWeapi("https://music.163.com/weapi/song/lyric/v1", data)
	if err != nil || code != 200 {
		code, body, err = c.callWeapi("https://music.163.com/weapi/song/lyric", map[string]any{
			"id": songID,
			"lv": -1,
			"kv": -1,
			"tv": -1,
		})
		if err != nil {
			return nil, err
		}
		if code != 200 {
			return nil, apiError("lyric request failed", code, body)
		}
	}
	var payload struct {
		LRC     struct{ Lyric string } `json:"lrc"`
		TLRC    struct{ Lyric string } `json:"tlyric"`
		Romaji  struct{ Lyric string } `json:"romalrc"`
		YRC     struct{ Lyric string } `json:"yrc"`
		YTLRC   struct{ Lyric string } `json:"ytlrc"`
		YRomaji struct{ Lyric string } `json:"yromalrc"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	lines := lyric.ParseAll(lyric.RawLyricPayload{
		YRC:        payload.YRC.Lyric,
		YTLRC:      payload.YTLRC.Lyric,
		YRomajiLRC: payload.YRomaji.Lyric,
		LRC:        payload.LRC.Lyric,
		TLRC:       payload.TLRC.Lyric,
		RomajiLRC:  payload.Romaji.Lyric,
	})
	return lines, nil
}

func (c *Client) convertTracks(raw []rawTrack, isCloud bool) []protocol.Track {
	out := make([]protocol.Track, 0, len(raw))
	for _, r := range raw {
		t := r.toDTO(c.IsLiked)
		t.IsCloud = isCloud
		if t.ID != 0 {
			out = append(out, t)
		}
	}
	return out
}

func convertPlaylists(raw []rawPlaylist) []protocol.Playlist {
	out := make([]protocol.Playlist, 0, len(raw))
	for _, p := range raw {
		if p.ID != 0 {
			out = append(out, p.toDTO())
		}
	}
	return out
}

func normalizeHTTPS(u string) string {
	return strings.Replace(u, "http://", "https://", 1)
}

type rawPlaylist struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	CoverImgURL string `json:"coverImgUrl"`
	PicURL      string `json:"picUrl"`
	TrackCount  int    `json:"trackCount"`
	Creator     struct {
		Nickname string `json:"nickname"`
	} `json:"creator"`
}

func (p rawPlaylist) toDTO() protocol.Playlist {
	cover := p.CoverImgURL
	if cover == "" {
		cover = p.PicURL
	}
	return protocol.Playlist{
		ID:         p.ID,
		Name:       p.Name,
		CoverURL:   normalizeHTTPS(cover),
		TrackCount: p.TrackCount,
		Creator:    p.Creator.Nickname,
	}
}

type rawAlbum struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	PicURL      string `json:"picUrl"`
	Size        int    `json:"size"`
	PublishTime int64  `json:"publishTime"`
	Description string `json:"description"`
	Artist      struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"artist"`
	Artists []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"artists"`
}

func (a rawAlbum) toDTO() protocol.Album {
	names := make([]string, 0, len(a.Artists))
	var artistID int64
	for _, ar := range a.Artists {
		if ar.Name != "" {
			names = append(names, ar.Name)
		}
		if artistID == 0 && ar.ID > 0 {
			artistID = ar.ID
		}
	}
	if len(names) == 0 && a.Artist.Name != "" {
		names = append(names, a.Artist.Name)
	}
	if artistID == 0 && a.Artist.ID > 0 {
		artistID = a.Artist.ID
	}
	return protocol.Album{
		ID:          a.ID,
		Name:        a.Name,
		Artist:      strings.Join(names, " / "),
		ArtistID:    artistID,
		PicURL:      normalizeHTTPS(a.PicURL),
		Size:        a.Size,
		PublishMs:   a.PublishTime,
		Description: strings.TrimSpace(a.Description),
	}
}

type rawArtist struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	PicURL    string `json:"picUrl"`
	Img1v1URL string `json:"img1v1Url"`
	AlbumSize int    `json:"albumSize"`
	MusicSize int    `json:"musicSize"`
	BriefDesc string `json:"briefDesc"`
	Followed  bool   `json:"followed"`
}

func (a rawArtist) toDTO() protocol.Artist {
	pic := a.PicURL
	if pic == "" {
		pic = a.Img1v1URL
	}
	return protocol.Artist{
		ID:        a.ID,
		Name:      a.Name,
		PicURL:    normalizeHTTPS(pic),
		AlbumSize: a.AlbumSize,
		MusicSize: a.MusicSize,
		BriefDesc: strings.TrimSpace(a.BriefDesc),
		Followed:  a.Followed,
	}
}

type rawTrack struct {
	ID    int64    `json:"id"`
	Name  string   `json:"name"`
	Alia  []string `json:"alia"`
	Alias []string `json:"alias"`
	Tns   []string `json:"tns"`
	Dt    int64    `json:"dt"`
	Ar    []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"ar"`
	Al struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"al"`
	// Alternate search/FM field names if API returns older shape
	Duration int64 `json:"duration"`
	Artists  []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"artists"`
	Album struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"album"`
}

func joinUniqueNonEmpty(lists ...[]string) string {
	var out []string
	seen := make(map[string]struct{})
	for _, list := range lists {
		for _, raw := range list {
			s := strings.TrimSpace(raw)
			if s == "" {
				continue
			}
			if _, ok := seen[s]; ok {
				continue
			}
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return strings.Join(out, " / ")
}

func (t rawTrack) toDTO(isLiked func(int64) bool) protocol.Track {
	artists := make([]string, 0, len(t.Ar)+len(t.Artists))
	briefs := make([]protocol.ArtistBrief, 0, len(t.Ar)+len(t.Artists))
	for _, a := range t.Ar {
		if a.Name != "" {
			artists = append(artists, a.Name)
			briefs = append(briefs, protocol.ArtistBrief{ID: a.ID, Name: a.Name})
		}
	}
	if len(artists) == 0 {
		for _, a := range t.Artists {
			if a.Name != "" {
				artists = append(artists, a.Name)
				briefs = append(briefs, protocol.ArtistBrief{ID: a.ID, Name: a.Name})
			}
		}
	}
	dur := t.Dt
	if dur == 0 {
		dur = t.Duration
	}
	alb := t.Al.Name
	if alb == "" {
		alb = t.Album.Name
	}
	albID := t.Al.ID
	if albID == 0 {
		albID = t.Album.ID
	}
	pic := t.Al.PicURL
	if pic == "" {
		pic = t.Album.PicURL
	}
	liked := false
	if isLiked != nil {
		liked = isLiked(t.ID)
	}
	return protocol.Track{
		ID:         t.ID,
		Name:       t.Name,
		Alias:      joinUniqueNonEmpty(t.Alia, t.Alias, t.Tns),
		Artist:     strings.Join(artists, " / "),
		Artists:    briefs,
		Album:      alb,
		AlbumID:    albID,
		PicURL:     normalizeHTTPS(pic),
		DurationMs: dur,
		Liked:      liked,
	}
}
