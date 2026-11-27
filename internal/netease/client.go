package netease

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/buger/jsonparser"
	"github.com/go-musicfox/netease-music/service"
	"github.com/go-musicfox/netease-music/util"
	qrcode "github.com/skip2/go-qrcode"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/lyric"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

type Client struct {
	jar *config.PersistentCookieJar

	likeMu  sync.RWMutex
	likedID map[int64]bool
}

func NewClient(jar *config.PersistentCookieJar) *Client {
	util.SetGlobalCookieJar(jar)
	return &Client{
		jar:     jar,
		likedID: make(map[int64]bool),
	}
}

func (c *Client) HasLoginCookie() bool {
	return c.jar != nil && c.jar.HasMusicU()
}

func (c *Client) Logout() {
	svc := &service.LogoutService{}
	_, _, _ = svc.Logout()
	if c.jar != nil {
		c.jar.Clear()
	}
	c.likeMu.Lock()
	c.likedID = make(map[int64]bool)
	c.likeMu.Unlock()
}

func (c *Client) StartQRLogin() (protocol.QRStartResponse, error) {
	svc := &service.LoginQRService{}
	code, _, qrURL, err := svc.GetKey()
	if err != nil {
		return protocol.QRStartResponse{}, err
	}
	if code != 200 || svc.UniKey == "" || qrURL == "" {
		return protocol.QRStartResponse{}, fmt.Errorf("failed to get QR key (code=%v)", code)
	}
	pngBytes, err := qrcode.Encode(qrURL, qrcode.Medium, 256)
	if err != nil {
		return protocol.QRStartResponse{}, err
	}
	return protocol.QRStartResponse{
		UniKey:      svc.UniKey,
		QRCodeURL:   qrURL,
		QRPNGBase64: base64.StdEncoding.EncodeToString(pngBytes),
	}, nil
}

func (c *Client) CheckQRLogin(unikey string) (protocol.QRCheckResponse, error) {
	svc := &service.LoginQRService{UniKey: unikey}
	code, body, err := svc.CheckQR()
	if err != nil {
		return protocol.QRCheckResponse{}, err
	}
	msg, _ := jsonparser.GetString(body, "message")
	res := protocol.QRCheckResponse{
		Code:    int(code),
		Message: msg,
	}
	if int(code) == 803 {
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
	svc := &service.UserAccountService{}
	code, body := svc.AccountInfo()
	if code != 200 {
		return nil, fmt.Errorf("account info status %v", code)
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
		AvatarURL: payload.Profile.AvatarURL,
	}, nil
}

func (c *Client) RefreshLikes(uid int64) error {
	if uid == 0 {
		return nil
	}
	svc := &service.LikeListService{UID: strconv.FormatInt(uid, 10)}
	code, body := svc.LikeList()
	if code != 200 {
		return fmt.Errorf("likelist status %v", code)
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
	svc := &service.LikeService{
		ID: strconv.FormatInt(id, 10),
		L:  strconv.FormatBool(like),
	}
	code, body := svc.Like()
	if code != 200 {
		msg, _ := jsonparser.GetString(body, "message")
		return fmt.Errorf("like failed (%v): %s", code, msg)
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
	svc := &service.UserPlaylistService{
		Uid:    strconv.FormatInt(uid, 10),
		Limit:  "200",
		Offset: "0",
	}
	code, body := svc.UserPlaylist()
	if code != 200 {
		return nil, fmt.Errorf("user playlist status %v", code)
	}
	var payload struct {
		Playlist []rawPlaylist `json:"playlist"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]protocol.Playlist, 0, len(payload.Playlist))
	for _, p := range payload.Playlist {
		out = append(out, p.toDTO())
	}
	return out, nil
}

func (c *Client) PlaylistTracks(pid int64) ([]protocol.Track, error) {
	svc := &service.PlaylistTrackAllService{
		Id: strconv.FormatInt(pid, 10),
		S:  "0",
	}
	code, body := svc.AllTracks()
	if code != 200 {
		return nil, fmt.Errorf("playlist tracks status %v", code)
	}
	var payload struct {
		Playlist struct {
			Tracks []rawTrack `json:"tracks"`
		} `json:"playlist"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	return c.convertTracks(payload.Playlist.Tracks, false), nil
}

func (c *Client) CloudTracks(limit, offset int) (protocol.CloudResponse, error) {
	if limit <= 0 {
		limit = 100
	}
	svc := &service.UserCloudService{
		Limit:  strconv.Itoa(limit),
		Offset: strconv.Itoa(offset),
	}
	code, body := svc.UserCloud()
	if code != 200 {
		return protocol.CloudResponse{}, fmt.Errorf("user cloud status %v", code)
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
	svc := &service.SearchService{
		S:      query,
		Type:   strconv.Itoa(searchType),
		Limit:  strconv.Itoa(limit),
		Offset: strconv.Itoa(offset),
	}
	code, body := svc.Search()
	if code != 200 {
		return protocol.SearchResponse{}, fmt.Errorf("search status %v", code)
	}
	if searchType == 1000 {
		var payload struct {
			Result struct {
				Playlists []rawPlaylist `json:"playlists"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return protocol.SearchResponse{}, err
		}
		pls := make([]protocol.Playlist, 0, len(payload.Result.Playlists))
		for _, p := range payload.Result.Playlists {
			pls = append(pls, p.toDTO())
		}
		return protocol.SearchResponse{Playlists: pls}, nil
	}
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

func (c *Client) ManipulatePlaylist(op string, pid, trackID int64) error {
	svc := &service.PlaylistTracksService{
		Op:       op,
		Pid:      strconv.FormatInt(pid, 10),
		TrackIds: []string{strconv.FormatInt(trackID, 10)},
	}
	code, body := svc.PlaylistTracks()
	if code != 200 {
		msg, _ := jsonparser.GetString(body, "message")
		return fmt.Errorf("playlist op failed (%v): %s", code, msg)
	}
	return nil
}

func (c *Client) SongURL(songID int64, preferred string) (string, string, error) {
	levels := []service.SongQualityLevel{
		service.SongQualityLevel(preferred),
		service.Lossless,
		service.Exhigh,
		service.Standard,
	}
	seen := make(map[service.SongQualityLevel]bool)
	idStr := strconv.FormatInt(songID, 10)

	for _, lvl := range levels {
		if !lvl.IsValid() || seen[lvl] {
			continue
		}
		seen[lvl] = true
		svc := &service.SongUrlV1Service{
			ID:         idStr,
			Level:      lvl,
			EncodeType: "flac",
		}
		code, body, err := svc.SongUrl()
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
			return payload.Data[0].URL, strings.ToLower(payload.Data[0].Type), nil
		}
	}

	// Legacy endpoint fallback (often helpful for special cloud tracks).
	legacy := &service.SongUrlService{
		ID: idStr,
		Br: "999000",
	}
	code, body := legacy.SongUrl()
	if code == 200 {
		var payload struct {
			Data []struct {
				URL  string `json:"url"`
				Type string `json:"type"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &payload); err == nil && len(payload.Data) > 0 && payload.Data[0].URL != "" {
			return payload.Data[0].URL, strings.ToLower(payload.Data[0].Type), nil
		}
	}
	return "", "", fmt.Errorf("no playable URL returned for song %d", songID)
}

func (c *Client) Lyrics(songID int64) ([]protocol.LyricLine, error) {
	data := map[string]interface{}{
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
	code, body, err := util.CallWeapi("https://music.163.com/weapi/song/lyric/v1", data)
	if err != nil || code != 200 {
		svc := &service.LyricService{ID: strconv.FormatInt(songID, 10)}
		code, body = svc.Lyric()
		if code != 200 {
			return nil, fmt.Errorf("lyric request failed (%v)", code)
		}
	}
	var payload struct {
		LRC      struct{ Lyric string } `json:"lrc"`
		TLRC     struct{ Lyric string } `json:"tlyric"`
		Romaji   struct{ Lyric string } `json:"romalrc"`
		YRC      struct{ Lyric string } `json:"yrc"`
		YTLRC    struct{ Lyric string } `json:"ytlrc"`
		YRomaji  struct{ Lyric string } `json:"yromalrc"`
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

type rawPlaylist struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	CoverImgURL string `json:"coverImgUrl"`
	TrackCount  int    `json:"trackCount"`
	Creator     struct {
		Nickname string `json:"nickname"`
	} `json:"creator"`
}

func (p rawPlaylist) toDTO() protocol.Playlist {
	return protocol.Playlist{
		ID:         p.ID,
		Name:       p.Name,
		CoverURL:   p.CoverImgURL,
		TrackCount: p.TrackCount,
		Creator:    p.Creator.Nickname,
	}
}

type rawTrack struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Dt   int64  `json:"dt"`
	Ar   []struct {
		Name string `json:"name"`
	} `json:"ar"`
	Al struct {
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"al"`
	// Alternate search field names if API returns older shape
	Duration int64 `json:"duration"`
	Artists  []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Album struct {
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"album"`
}

func (t rawTrack) toDTO(isLiked func(int64) bool) protocol.Track {
	artists := make([]string, 0, len(t.Ar)+len(t.Artists))
	for _, a := range t.Ar {
		if a.Name != "" {
			artists = append(artists, a.Name)
		}
	}
	if len(artists) == 0 {
		for _, a := range t.Artists {
			if a.Name != "" {
				artists = append(artists, a.Name)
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
	pic := t.Al.PicURL
	if pic == "" {
		pic = t.Album.PicURL
	}
	pic = strings.Replace(pic, "http://", "https://", 1)
	return protocol.Track{
		ID:         t.ID,
		Name:       t.Name,
		Artist:     strings.Join(artists, " / "),
		Album:      alb,
		PicURL:     pic,
		DurationMs: dur,
		Liked:      isLiked(t.ID),
	}
}

// Unused import guard for net/http when cookie types change
var _ = http.StatusOK
