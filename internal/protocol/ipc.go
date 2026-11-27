package protocol

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

const TokenHeader = "X-Musicfox-Token"

type Track struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Artist     string `json:"artist"`
	Album      string `json:"album"`
	PicURL     string `json:"pic_url"`
	DurationMs int64  `json:"duration_ms"`
	IsCloud    bool   `json:"is_cloud"`
	Liked      bool   `json:"liked"`
}

type Playlist struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	CoverURL   string `json:"cover_url"`
	TrackCount int    `json:"track_count"`
	Creator    string `json:"creator"`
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

type PlayerSnapshot struct {
	Playing      bool         `json:"playing"`
	PositionMs   int64        `json:"position_ms"`
	DurationMs   int64        `json:"duration_ms"`
	Volume       float64      `json:"volume"`
	PlayMode     string       `json:"play_mode"`
	Quality      string       `json:"quality"`
	Current      *Track       `json:"current,omitempty"`
	Queue        []Track      `json:"queue,omitempty"`
	QueueIndex   int          `json:"queue_index"`
	Lyrics       []LyricLine  `json:"lyrics,omitempty"`
	ActiveLine   int          `json:"active_line"`
	WordProgress float64      `json:"word_progress"`
	LyricLocked  bool         `json:"lyric_locked"`
	DoubleLine   bool         `json:"double_line"`
	TripleClick  bool         `json:"triple_click"`
	OffsetMs     int64        `json:"offset_ms"`
	IsAdmin      bool         `json:"is_admin"`
	StatusNote   string       `json:"status_note,omitempty"`
	User         *UserProfile `json:"user,omitempty"`
	LikeVer      uint64       `json:"like_ver,omitempty"`
}

type ControlRequest struct {
	Action   string  `json:"action"`
	Position int64   `json:"position_ms,omitempty"`
	Volume   float64 `json:"volume,omitempty"`
	Mode     string  `json:"mode,omitempty"`
	Quality  string  `json:"quality,omitempty"`
	Queue    []Track `json:"queue,omitempty"`
	Index    int     `json:"index,omitempty"`
	TrackID  int64   `json:"track_id,omitempty"`
	Liked    *bool   `json:"liked,omitempty"`
	DeltaMs  int64   `json:"delta_ms,omitempty"`
	Locked   *bool   `json:"locked,omitempty"`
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

type CloudResponse struct {
	Total   int     `json:"total"`
	HasMore bool    `json:"has_more"`
	Tracks  []Track `json:"tracks"`
}

type SearchResponse struct {
	Songs     []Track    `json:"songs,omitempty"`
	Playlists []Playlist `json:"playlists,omitempty"`
}

type ManipulatePlaylistRequest struct {
	Op      string `json:"op"` // add | del
	Pid     int64  `json:"pid"`
	TrackID int64  `json:"track_id"`
}

type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

func NewClient(addr, token string) *Client {
	return &Client{
		baseURL: "http://" + addr,
		token:   token,
		http: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

func NewClientFromDaemonFile() (*Client, error) {
	info, err := config.LoadDaemonInfo()
	if err != nil {
		return nil, err
	}
	return NewClient(info.Addr, info.Token), nil
}

func (c *Client) do(ctx context.Context, method, path string, body any, dst any) error {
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

func (c *Client) StreamEvents(ctx context.Context, onSnapshot func(PlayerSnapshot)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set(TokenHeader, c.token)
	streamClient := &http.Client{}
	resp, err := streamClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("sse http %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		var snap PlayerSnapshot
		if err := json.Unmarshal([]byte(payload), &snap); err == nil {
			onSnapshot(snap)
		}
	}
	return scanner.Err()
}
