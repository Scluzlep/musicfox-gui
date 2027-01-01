package protocol

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

const TokenHeader = "X-Musicfox-Token"

type ArtistBrief struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type PlaySource struct {
	Kind     string `json:"kind,omitempty"` // playlist, artist, album, search, fm, cloud, toplist, daily, explore, recent, intelligence
	ID       int64  `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	CoverURL string `json:"cover_url,omitempty"`
}

// PlaySourceEqual reports whether two optional PlaySource values match.
func PlaySourceEqual(a, b *PlaySource) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

type Track struct {
	ID          int64         `json:"id"`
	CloudSongID int64         `json:"cloud_song_id,omitempty"`
	Name        string        `json:"name"`
	Alias       string        `json:"alias,omitempty"`
	Artist      string        `json:"artist"`
	Artists     []ArtistBrief `json:"artists,omitempty"`
	Album       string        `json:"album"`
	AlbumID     int64         `json:"album_id,omitempty"`
	PicURL      string        `json:"pic_url"`
	FileName    string        `json:"file_name,omitempty"`
	DurationMs  int64         `json:"duration_ms"`
	IsCloud     bool          `json:"is_cloud"`
	Liked       bool          `json:"liked"`
}

type ResolvedStream struct {
	URL           string  `json:"url"`
	Ext           string  `json:"ext"`
	ActualQuality string  `json:"actual_quality,omitempty"`
	IsTrial       bool    `json:"is_trial,omitempty"`
	GainDB        float64 `json:"gain_db,omitempty"`
	Peak          float64 `json:"peak,omitempty"`
	HasLoudness   bool    `json:"has_loudness,omitempty"`
}

// TrackEqual compares two Tracks by value including their Artists slice.
func TrackEqual(a, b Track) bool {
	if a.ID != b.ID ||
		a.CloudSongID != b.CloudSongID ||
		a.Name != b.Name ||
		a.Alias != b.Alias ||
		a.Artist != b.Artist ||
		a.Album != b.Album ||
		a.AlbumID != b.AlbumID ||
		a.PicURL != b.PicURL ||
		a.FileName != b.FileName ||
		a.DurationMs != b.DurationMs ||
		a.IsCloud != b.IsCloud ||
		a.Liked != b.Liked ||
		len(a.Artists) != len(b.Artists) {
		return false
	}
	for i := range a.Artists {
		if a.Artists[i] != b.Artists[i] {
			return false
		}
	}
	return true
}

type Playlist struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	CoverURL    string `json:"cover_url"`
	TrackCount  int    `json:"track_count"`
	Creator     string `json:"creator"`
	UserID      int64  `json:"user_id,omitempty"`
	Subscribed  bool   `json:"subscribed,omitempty"`
	SpecialType int    `json:"special_type,omitempty"`
}

type PlaylistDetailResponse struct {
	Playlist Playlist `json:"playlist"`
	Tracks   []Track  `json:"tracks"`
}

type Album struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Artist      string `json:"artist"`
	ArtistID    int64  `json:"artist_id,omitempty"`
	PicURL      string `json:"pic_url"`
	Size        int    `json:"size"`
	PublishMs   int64  `json:"publish_ms"`
	Description string `json:"description,omitempty"`
	Subscribed  bool   `json:"subscribed,omitempty"`
}

type Artist struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	PicURL    string `json:"pic_url"`
	AlbumSize int    `json:"album_size"`
	MusicSize int    `json:"music_size"`
	BriefDesc string `json:"brief_desc,omitempty"`
	Followed  bool   `json:"followed,omitempty"`
}

type AlbumDetailResponse struct {
	Album  Album   `json:"album"`
	Tracks []Track `json:"tracks"`
}

type ArtistDetailResponse struct {
	Artist Artist  `json:"artist"`
	Tracks []Track `json:"tracks"`
	Albums []Album `json:"albums,omitempty"`
}

type LyricWord struct {
	Text    string `json:"text"`
	StartMs int64  `json:"start_ms"`
	EndMs   int64  `json:"end_ms"`
}

type LyricLine struct {
	StartMs     int64       `json:"start_ms"`
	EndMs       int64       `json:"end_ms"`
	Text        string      `json:"text"`
	Translation string      `json:"translation,omitempty"`
	Romaji      string      `json:"romaji,omitempty"`
	Words       []LyricWord `json:"words,omitempty"`
}

type UserProfile struct {
	UserID    int64  `json:"user_id"`
	Nickname  string `json:"nickname"`
	AvatarURL string `json:"avatar_url"`
}

type AudioDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsDefault bool   `json:"is_default"`
}

type AudioEnvStatus struct {
	Devices             []AudioDevice `json:"devices"`
	ActiveDeviceID      string        `json:"active_device_id"`
	SystemVolumePercent int           `json:"system_volume_percent"`
	SystemMuted         bool          `json:"system_muted"`
	SpatialAudioActive  bool          `json:"spatial_audio_active"`
}

type PlayerSnapshot struct {
	Playing             bool                 `json:"playing"`
	PositionMs          int64                `json:"position_ms"`
	DurationMs          int64                `json:"duration_ms"`
	Volume              float64              `json:"volume"`
	PlayMode            string               `json:"play_mode"`
	Quality             string               `json:"quality"`
	Current             *Track               `json:"current,omitempty"`
	Queue               []Track              `json:"queue,omitempty"`
	QueueIndex          int                  `json:"queue_index"`
	OrigQueue           []Track              `json:"orig_queue,omitempty"`
	OrigQueueIndex      int                  `json:"orig_queue_index"`
	QueueVer            uint64               `json:"queue_ver,omitempty"`
	Lyrics              []LyricLine          `json:"lyrics,omitempty"`
	LyricsVer           uint64               `json:"lyrics_ver,omitempty"`
	ActiveLine          int                  `json:"active_line"`
	WordProgress        float64              `json:"word_progress"`
	LyricEnabled        bool                 `json:"lyric_enabled"`
	MenuBarLyricEnabled bool                 `json:"menu_bar_lyric_enabled,omitempty"`
	MenuBarFixed        bool                 `json:"menu_bar_fixed,omitempty"`
	MenuBarWidth        int                  `json:"menu_bar_width,omitempty"`
	LyricLocked         bool                 `json:"lyric_locked"`
	LyricWidth          int                  `json:"lyric_width"`
	LyricFontSize       float32              `json:"lyric_font_size"`
	LyricFontFamily     string               `json:"lyric_font_family"`
	LyricFontWeight     int                  `json:"lyric_font_weight"`
	LyricHighlightColor string               `json:"lyric_highlight_color"`
	LyricNormalColor    string               `json:"lyric_normal_color"`
	LyricSubColor       string               `json:"lyric_sub_color"`
	LyricOutlineColor   string               `json:"lyric_outline_color"`
	LyricOutlineEnabled bool                 `json:"lyric_outline_enabled"`
	LyricOutlineWidth   int                  `json:"lyric_outline_width"`
	DoubleLine          bool                 `json:"double_line"`
	TripleClick         bool                 `json:"triple_click"`
	OffsetMs            int64                `json:"offset_ms"`
	Theme               string               `json:"theme"`
	AccentColor         string               `json:"accent_color,omitempty"`
	DisableHWAccel      bool                 `json:"disable_hw_accel"`
	ProxyMode           string               `json:"proxy_mode"`
	UIFontFamily        string               `json:"ui_font_family"`
	UIFontWeight        int                  `json:"ui_font_weight,omitempty"`
	UIFontSize          int                  `json:"ui_font_size,omitempty"`
	NPLyricFontFamily   string               `json:"np_lyric_font_family,omitempty"`
	NPLyricFontWeight   int                  `json:"np_lyric_font_weight,omitempty"`
	NPLyricFontSize     float32              `json:"np_lyric_font_size,omitempty"`
	LyricsBackground    string               `json:"lyrics_background,omitempty"`
	Source              *PlaySource          `json:"source,omitempty"`
	ShowClock           bool                 `json:"show_clock"`
	AudioEngine         string               `json:"audio_engine,omitempty"`
	ActiveAudioBackend  string               `json:"active_audio_backend,omitempty"`
	AudioDeviceID       string               `json:"audio_device_id"`
	AudioEnhancements   bool                 `json:"audio_enhancements"`
	LoudnessNorm        bool                 `json:"loudness_norm"`
	SystemVolumePercent int                  `json:"system_volume_percent"`
	SystemMuted         bool                 `json:"system_muted"`
	SpatialAudioActive  bool                 `json:"spatial_audio_active"`
	CacheDir            string               `json:"cache_dir"`
	CacheMaxMB          int64                `json:"cache_max_mb"`
	CacheUsedBytes      int64                `json:"cache_used_bytes"`
	CacheFiles          int                  `json:"cache_files"`
	Hotkeys             config.HotkeysConfig `json:"hotkeys"`
	IsAdmin             bool                 `json:"is_admin"`
	SilentAdmin         bool                 `json:"silent_admin"`
	AutoStart           bool                 `json:"auto_start"`
	AutoStartOpenUI     bool                 `json:"auto_start_open_ui"`
	MiniMode            bool                 `json:"mini_mode,omitempty"`
	OpenRoute           string               `json:"open_route,omitempty"`
	OpenRouteSeq        uint64               `json:"open_route_seq,omitempty"`
	StatusNote          string               `json:"status_note,omitempty"`
	User                *UserProfile         `json:"user,omitempty"`
	LikeVer             uint64               `json:"like_ver,omitempty"`
	Quitting            bool                 `json:"quitting,omitempty"`
}

type ControlRequest struct {
	Action              string                `json:"action"`
	Position            int64                 `json:"position_ms,omitempty"`
	Volume              float64               `json:"volume,omitempty"`
	Mode                string                `json:"mode,omitempty"`
	Quality             string                `json:"quality,omitempty"`
	Queue               []Track               `json:"queue,omitempty"`
	Index               int                   `json:"index,omitempty"`
	OrigIndex           int                   `json:"orig_index,omitempty"`
	RandomStart         bool                  `json:"random_start,omitempty"`
	Source              *PlaySource           `json:"source,omitempty"`
	Track               *Track                `json:"track,omitempty"`
	TrackID             int64                 `json:"track_id,omitempty"`
	Liked               *bool                 `json:"liked,omitempty"`
	DeltaMs             int64                 `json:"delta_ms,omitempty"`
	Locked              *bool                 `json:"locked,omitempty"`
	Enabled             *bool                 `json:"enabled,omitempty"`
	MenuBarFixed        *bool                 `json:"menu_bar_fixed,omitempty"`
	MenuBarWidth        int                   `json:"menu_bar_width,omitempty"`
	LyricWidth          int                   `json:"lyric_width,omitempty"`
	LyricFontSize       float32               `json:"lyric_font_size,omitempty"`
	LyricFontFamily     string                `json:"lyric_font_family,omitempty"`
	LyricFontWeight     int                   `json:"lyric_font_weight,omitempty"`
	LyricHighlightColor string                `json:"lyric_highlight_color,omitempty"`
	LyricNormalColor    string                `json:"lyric_normal_color,omitempty"`
	LyricSubColor       string                `json:"lyric_sub_color,omitempty"`
	LyricOutlineColor   string                `json:"lyric_outline_color,omitempty"`
	LyricOutlineEnabled *bool                 `json:"lyric_outline_enabled,omitempty"`
	LyricOutlineWidth   int                   `json:"lyric_outline_width,omitempty"`
	Theme               string                `json:"theme,omitempty"`
	AccentColor         *string               `json:"accent_color,omitempty"`
	DisableHWAccel      *bool                 `json:"disable_hw_accel,omitempty"`
	ProxyMode           string                `json:"proxy_mode,omitempty"`
	UIFontFamily        *string               `json:"ui_font_family,omitempty"`
	UIFontWeight        *int                  `json:"ui_font_weight,omitempty"`
	UIFontSize          *int                  `json:"ui_font_size,omitempty"`
	NPLyricFontFamily   *string               `json:"np_lyric_font_family,omitempty"`
	NPLyricFontWeight   *int                  `json:"np_lyric_font_weight,omitempty"`
	NPLyricFontSize     *float32              `json:"np_lyric_font_size,omitempty"`
	LyricsBackground    *string               `json:"lyrics_background,omitempty"`
	ShowClock           *bool                 `json:"show_clock,omitempty"`
	AudioEngine         string                `json:"audio_engine,omitempty"`
	AudioDeviceID       string                `json:"audio_device_id,omitempty"`
	AudioEnhancements   *bool                 `json:"audio_enhancements,omitempty"`
	LoudnessNorm        *bool                 `json:"loudness_norm,omitempty"`
	CacheDir            string                `json:"cache_dir,omitempty"`
	CacheMaxMB          *int64                `json:"cache_max_mb,omitempty"`
	HotkeyAction        string                `json:"hotkey_action,omitempty"`
	Hotkey              *config.HotkeyBinding `json:"hotkey,omitempty"`
	SilentAdmin         *bool                 `json:"silent_admin,omitempty"`
	AutoStart           *bool                 `json:"auto_start,omitempty"`
	AutoStartOpenUI     *bool                 `json:"auto_start_open_ui,omitempty"`
}

type QRStartResponse struct {
	UniKey      string `json:"unikey"`
	QRCodeURL   string `json:"qr_url"`
	QRPNGBase64 string `json:"qr_png_base64"`
}

type QRCheckResponse struct {
	Code    int          `json:"code"`
	Message string       `json:"message"`
	Profile *UserProfile `json:"profile,omitempty"`
}

type CaptchaSendRequest struct {
	Phone       string `json:"phone"`
	CountryCode string `json:"country_code,omitempty"`
}

type CellphoneLoginRequest struct {
	Phone       string `json:"phone"`
	CountryCode string `json:"country_code,omitempty"`
	Captcha     string `json:"captcha"`
}

type PasswordLoginRequest struct {
	Account     string `json:"account"`
	Password    string `json:"password"`
	CountryCode string `json:"country_code,omitempty"`
}

type DirectLoginResponse struct {
	Profile *UserProfile `json:"profile,omitempty"`
	Message string       `json:"message,omitempty"`
}

type CloudResponse struct {
	Total   int     `json:"total"`
	HasMore bool    `json:"has_more"`
	Tracks  []Track `json:"tracks"`
}

type SearchResponse struct {
	Songs     []Track    `json:"songs,omitempty"`
	Playlists []Playlist `json:"playlists,omitempty"`
	Albums    []Album    `json:"albums,omitempty"`
	Artists   []Artist   `json:"artists,omitempty"`
}

type ManipulatePlaylistRequest struct {
	Op      string `json:"op"` // add | del
	Pid     int64  `json:"pid"`
	TrackID int64  `json:"track_id"`
}

type CreatePlaylistRequest struct {
	Name    string `json:"name"`
	Privacy bool   `json:"privacy"`
}

type DeletePlaylistRequest struct {
	ID int64 `json:"id"`
}

type SubRequest struct {
	ID        int64 `json:"id"`
	Subscribe bool  `json:"subscribe"`
}

type FMTrashRequest struct {
	ID      int64 `json:"id"`
	TimeSec int64 `json:"time_sec,omitempty"`
}

type Client struct {
	baseURL           string
	token             string
	http              *http.Client
	initErr           error
	streamIdleTimeout time.Duration
}

func NewClient(addr, token string) *Client {
	cleanAddr := strings.TrimSpace(addr)
	var initErr error
	if cleanAddr != "" && !config.IsLoopbackAddr(cleanAddr) {
		initErr = fmt.Errorf("refusing non-loopback ipc address %q", cleanAddr)
	}
	return &Client{
		baseURL: "http://" + cleanAddr,
		token:   token,
		initErr: initErr,
		http: &http.Client{
			Transport: &http.Transport{
				Proxy: nil,
				DialContext: (&net.Dialer{
					Timeout:   3 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				ResponseHeaderTimeout: 60 * time.Second,
				IdleConnTimeout:       90 * time.Second,
			},
		},
	}
}

func NewClientFromDaemonFile() (*Client, error) {
	info, err := config.LoadDaemonInfo()
	if err != nil {
		return nil, err
	}
	c := NewClient(info.Addr, info.Token)
	if c.initErr != nil {
		return nil, c.initErr
	}
	return c, nil
}

func (c *Client) do(ctx context.Context, method, path string, body any, dst any) error {
	if c.initErr != nil {
		return c.initErr
	}
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, r)
	if err != nil {
		return err
	}
	req.Header.Set(TokenHeader, c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	if dst != nil {
		return json.NewDecoder(resp.Body).Decode(dst)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
	return nil
}

func (c *Client) Ping(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, "/api/ping", nil, nil)
}

func (c *Client) State(ctx context.Context) (PlayerSnapshot, error) {
	var s PlayerSnapshot
	err := c.do(ctx, http.MethodGet, "/api/state", nil, &s)
	return s, err
}

func (c *Client) Control(ctx context.Context, req ControlRequest) error {
	return c.do(ctx, http.MethodPost, "/api/control", req, nil)
}

func (c *Client) PlayQueueWithSource(ctx context.Context, tracks []Track, index int, randomStart bool, source *PlaySource) error {
	return c.Control(ctx, ControlRequest{
		Action:      "play_queue",
		Queue:       tracks,
		Index:       index,
		RandomStart: randomStart,
		Source:      source,
	})
}

func (c *Client) QRStart(ctx context.Context) (QRStartResponse, error) {
	var res QRStartResponse
	err := c.do(ctx, http.MethodPost, "/api/login/qr/start", nil, &res)
	return res, err
}

func (c *Client) QRCheck(ctx context.Context, unikey string) (QRCheckResponse, error) {
	var res QRCheckResponse
	err := c.do(ctx, http.MethodPost, "/api/login/qr/check", map[string]string{"unikey": unikey}, &res)
	return res, err
}

func (c *Client) SendCaptcha(ctx context.Context, req CaptchaSendRequest) error {
	return c.do(ctx, http.MethodPost, "/api/login/captcha/send", req, nil)
}

func (c *Client) LoginCellphone(ctx context.Context, req CellphoneLoginRequest) (DirectLoginResponse, error) {
	var res DirectLoginResponse
	err := c.do(ctx, http.MethodPost, "/api/login/cellphone", req, &res)
	return res, err
}

func (c *Client) LoginPassword(ctx context.Context, req PasswordLoginRequest) (DirectLoginResponse, error) {
	var res DirectLoginResponse
	err := c.do(ctx, http.MethodPost, "/api/login/password", req, &res)
	return res, err
}

func (c *Client) Logout(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/api/logout", nil, nil)
}

func (c *Client) Playlists(ctx context.Context) ([]Playlist, error) {
	var res []Playlist
	err := c.do(ctx, http.MethodGet, "/api/playlists", nil, &res)
	return res, err
}

func (c *Client) PlaylistTracks(ctx context.Context, pid int64) ([]Track, error) {
	var res []Track
	err := c.do(ctx, http.MethodGet, "/api/playlist/tracks?id="+strconv.FormatInt(pid, 10), nil, &res)
	return res, err
}

func (c *Client) PlaylistDetail(ctx context.Context, pid int64) (PlaylistDetailResponse, error) {
	var res PlaylistDetailResponse
	err := c.do(ctx, http.MethodGet, "/api/playlist/detail?id="+strconv.FormatInt(pid, 10), nil, &res)
	return res, err
}

func (c *Client) LikedIDs(ctx context.Context) ([]int64, error) {
	var res []int64
	err := c.do(ctx, http.MethodGet, "/api/likes", nil, &res)
	return res, err
}

func (c *Client) Cloud(ctx context.Context, limit, offset int) (CloudResponse, error) {
	var res CloudResponse
	path := fmt.Sprintf("/api/cloud?limit=%d&offset=%d", limit, offset)
	err := c.do(ctx, http.MethodGet, path, nil, &res)
	return res, err
}

func (c *Client) Search(ctx context.Context, query string, searchType, limit, offset int) (SearchResponse, error) {
	var res SearchResponse
	path := fmt.Sprintf("/api/search?q=%s&type=%d&limit=%d&offset=%d", url.QueryEscape(query), searchType, limit, offset)
	err := c.do(ctx, http.MethodGet, path, nil, &res)
	return res, err
}

func (c *Client) ManipulatePlaylist(ctx context.Context, op string, pid, trackID int64) error {
	return c.do(ctx, http.MethodPost, "/api/playlist/manipulate", ManipulatePlaylistRequest{
		Op:      op,
		Pid:     pid,
		TrackID: trackID,
	}, nil)
}

func (c *Client) RecommendSongs(ctx context.Context) ([]Track, error) {
	var res []Track
	err := c.do(ctx, http.MethodGet, "/api/recommend/songs", nil, &res)
	return res, err
}

func (c *Client) RecommendPlaylists(ctx context.Context) ([]Playlist, error) {
	var res []Playlist
	err := c.do(ctx, http.MethodGet, "/api/recommend/playlists", nil, &res)
	return res, err
}

func (c *Client) PersonalFM(ctx context.Context) ([]Track, error) {
	var res []Track
	err := c.do(ctx, http.MethodGet, "/api/fm", nil, &res)
	return res, err
}

func (c *Client) Toplists(ctx context.Context) ([]Playlist, error) {
	var res []Playlist
	err := c.do(ctx, http.MethodGet, "/api/toplists", nil, &res)
	return res, err
}

func (c *Client) ExplorePlaylists(ctx context.Context, cat string, limit, offset int) ([]Playlist, error) {
	var res []Playlist
	path := fmt.Sprintf("/api/explore/playlists?cat=%s&limit=%d&offset=%d", url.QueryEscape(cat), limit, offset)
	err := c.do(ctx, http.MethodGet, path, nil, &res)
	return res, err
}

func (c *Client) AlbumDetail(ctx context.Context, albumID int64) (AlbumDetailResponse, error) {
	var res AlbumDetailResponse
	path := "/api/album?id=" + strconv.FormatInt(albumID, 10)
	err := c.do(ctx, http.MethodGet, path, nil, &res)
	return res, err
}

func (c *Client) ArtistDetail(ctx context.Context, artistID int64) (ArtistDetailResponse, error) {
	var res ArtistDetailResponse
	path := "/api/artist?id=" + strconv.FormatInt(artistID, 10)
	err := c.do(ctx, http.MethodGet, path, nil, &res)
	return res, err
}

func (c *Client) ArtistAlbums(ctx context.Context, artistID int64, limit, offset int) ([]Album, error) {
	var res []Album
	path := fmt.Sprintf("/api/artist/albums?id=%d&limit=%d&offset=%d", artistID, limit, offset)
	err := c.do(ctx, http.MethodGet, path, nil, &res)
	return res, err
}

func (c *Client) SubscribedAlbums(ctx context.Context) ([]Album, error) {
	var res []Album
	err := c.do(ctx, http.MethodGet, "/api/album/sublist", nil, &res)
	return res, err
}

func (c *Client) SubAlbum(ctx context.Context, albumID int64, subscribe bool) error {
	return c.do(ctx, http.MethodPost, "/api/album/sub", SubRequest{
		ID:        albumID,
		Subscribe: subscribe,
	}, nil)
}

func (c *Client) SubscribedArtists(ctx context.Context) ([]Artist, error) {
	var res []Artist
	err := c.do(ctx, http.MethodGet, "/api/artist/sublist", nil, &res)
	return res, err
}

func (c *Client) SubArtist(ctx context.Context, artistID int64, follow bool) error {
	return c.do(ctx, http.MethodPost, "/api/artist/sub", SubRequest{
		ID:        artistID,
		Subscribe: follow,
	}, nil)
}

func (c *Client) CreatePlaylist(ctx context.Context, name string, privacy bool) (Playlist, error) {
	var res Playlist
	err := c.do(ctx, http.MethodPost, "/api/playlist/create", CreatePlaylistRequest{
		Name:    name,
		Privacy: privacy,
	}, &res)
	return res, err
}

func (c *Client) DeletePlaylist(ctx context.Context, pid int64) error {
	return c.do(ctx, http.MethodPost, "/api/playlist/delete", DeletePlaylistRequest{
		ID: pid,
	}, nil)
}

func (c *Client) SubPlaylist(ctx context.Context, pid int64, subscribe bool) error {
	return c.do(ctx, http.MethodPost, "/api/playlist/sub", SubRequest{
		ID:        pid,
		Subscribe: subscribe,
	}, nil)
}

func (c *Client) RecentSongs(ctx context.Context, limit int) ([]Track, error) {
	if limit <= 0 {
		limit = 100
	}
	var res []Track
	path := fmt.Sprintf("/api/recent/songs?limit=%d", limit)
	err := c.do(ctx, http.MethodGet, path, nil, &res)
	return res, err
}

func (c *Client) IntelligenceList(ctx context.Context, songID, playlistID int64) ([]Track, error) {
	var res []Track
	path := fmt.Sprintf("/api/intelligence?id=%d&pid=%d", songID, playlistID)
	err := c.do(ctx, http.MethodGet, path, nil, &res)
	return res, err
}

func (c *Client) FMTrash(ctx context.Context, songID, playedSec int64) error {
	return c.do(ctx, http.MethodPost, "/api/fm/trash", FMTrashRequest{
		ID:      songID,
		TimeSec: playedSec,
	}, nil)
}

func (c *Client) Fonts(ctx context.Context) ([]string, error) {
	var res []string
	err := c.do(ctx, http.MethodGet, "/api/fonts", nil, &res)
	return res, err
}

func (c *Client) AudioStatus(ctx context.Context) (AudioEnvStatus, error) {
	var res AudioEnvStatus
	err := c.do(ctx, http.MethodGet, "/api/audio/status", nil, &res)
	return res, err
}

type activityReader struct {
	r          io.Reader
	onActivity func()
}

func (a *activityReader) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 && a.onActivity != nil {
		a.onActivity()
	}
	return n, err
}

func readSSELine(r *bufio.Reader, buf *bytes.Buffer, maxBytes int) ([]byte, error) {
	buf.Reset()
	for {
		frag, err := r.ReadSlice('\n')
		if buf.Len()+len(frag) > maxBytes {
			return nil, fmt.Errorf("sse line exceeds %d bytes", maxBytes)
		}
		if err == nil {
			if buf.Len() == 0 {
				return frag, nil
			}
			buf.Write(frag)
			return buf.Bytes(), nil
		}
		if err == bufio.ErrBufferFull {
			buf.Write(frag)
			continue
		}
		if buf.Len() > 0 {
			buf.Write(frag)
			return buf.Bytes(), err
		}
		return frag, err
	}
}

func (c *Client) StreamEvents(ctx context.Context, onSnapshot func(PlayerSnapshot)) error {
	if c.initErr != nil {
		return c.initErr
	}
	const maxSSELineBytes = 64 << 20
	idleTimeout := c.streamIdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = 20 * time.Second
	}

	reqCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, c.baseURL+"/api/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set(TokenHeader, c.token)
	streamClient := &http.Client{
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   3 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ResponseHeaderTimeout: 5 * time.Second,
		},
	}
	defer streamClient.CloseIdleConnections()

	resp, err := streamClient.Do(req)
	if err != nil {
		if cause := context.Cause(reqCtx); cause != nil {
			return cause
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("sse http %d", resp.StatusCode)
	}

	watchdog := time.AfterFunc(idleTimeout, func() {
		cancel(fmt.Errorf("sse stream idle timeout after %s", idleTimeout))
	})
	defer watchdog.Stop()

	reader := bufio.NewReaderSize(&activityReader{
		r: resp.Body,
		onActivity: func() {
			watchdog.Reset(idleTimeout)
		},
	}, 64*1024)
	var lineBuf bytes.Buffer
	dataPrefix := []byte("data:")

	for {
		line, readErr := readSSELine(reader, &lineBuf, maxSSELineBytes)
		if len(line) > 0 {
			trimmed := bytes.TrimRight(line, "\r\n")
			if bytes.HasPrefix(trimmed, dataPrefix) {
				payload := bytes.TrimSpace(trimmed[len(dataPrefix):])
				if len(payload) > 0 {
					var snap PlayerSnapshot
					if err := json.Unmarshal(payload, &snap); err != nil {
						return fmt.Errorf("decode sse snapshot: %w", err)
					}
					onSnapshot(snap)
				}
			}
		}
		if readErr != nil {
			if cause := context.Cause(reqCtx); cause != nil {
				return cause
			}
			return readErr
		}
	}
}
