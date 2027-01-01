package coresvc

import (
	"crypto/subtle"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/netease"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func (s *coreService) routes() http.Handler {
	mux := http.NewServeMux()
	auth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			tok := r.Header.Get(protocol.TokenHeader)
			if subtle.ConstantTimeCompare([]byte(tok), []byte(s.token)) != 1 {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next(w, r)
		}
	}

	mux.HandleFunc("/api/ping", auth(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))

	mux.HandleFunc("/api/fonts", auth(func(w http.ResponseWriter, r *http.Request) {
		var fonts []string
		if s.drv != nil {
			fonts = s.drv.ListSystemFonts()
		}
		writeJSON(w, http.StatusOK, fonts)
	}))

	mux.HandleFunc("/api/audio/status", auth(func(w http.ResponseWriter, r *http.Request) {
		status, _ := s.refreshAudioEnv()
		writeJSON(w, http.StatusOK, status)
	}))

	mux.HandleFunc("/api/state", auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.buildSnapshot(false))
	}))

	mux.HandleFunc("/api/events", auth(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		ch := make(chan protocol.PlayerSnapshot, 4)
		s.subMu.Lock()
		s.subscribers[ch] = struct{}{}
		s.subMu.Unlock()
		defer func() {
			s.subMu.Lock()
			delete(s.subscribers, ch)
			s.subMu.Unlock()
		}()

		writeSSE(w, flusher, s.buildSnapshot(false))
		for {
			select {
			case <-r.Context().Done():
				return
			case <-s.quitCh:
				return
			case snap := <-ch:
				writeSSE(w, flusher, snap)
			}
		}
	}))

	mux.HandleFunc("/api/control", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.ControlRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.handleControl(req); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/likes", auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.ncm.LikedIDs())
	}))

	mux.HandleFunc("/api/login/qr/start", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		res, err := s.ncm.StartQRLogin()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/login/qr/check", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			UniKey string `json:"unikey"`
		}
		if err := decodeJSONBody(w, r, &body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res, err := s.ncm.CheckQRLogin(body.UniKey)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if res.Code == 803 {
			if res.Profile == nil {
				if prof, accErr := s.ncm.AccountInfo(); accErr == nil && prof != nil {
					res.Profile = prof
				} else if accErr != nil && res.Message == "" {
					res.Message = accErr.Error()
				}
			}
			if res.Profile != nil {
				s.applyLoggedInUser(res.Profile)
			}
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/login/captcha/send", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.CaptchaSendRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.ncm.SendCaptcha(r.Context(), req.Phone, req.CountryCode); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/login/cellphone", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.CellphoneLoginRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		prof, err := s.ncm.LoginCellphoneCaptcha(r.Context(), req.Phone, req.CountryCode, req.Captcha)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		s.applyLoggedInUser(prof)
		writeJSON(w, http.StatusOK, protocol.DirectLoginResponse{Profile: prof})
	}))

	mux.HandleFunc("/api/login/password", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.PasswordLoginRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		prof, err := s.ncm.LoginPassword(r.Context(), req.Account, req.Password, req.CountryCode)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		s.applyLoggedInUser(prof)
		writeJSON(w, http.StatusOK, protocol.DirectLoginResponse{Profile: prof})
	}))

	mux.HandleFunc("/api/logout", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.player.CancelPrefetch()
		s.ncm.Logout()
		s.mu.Lock()
		s.user = nil
		s.likeVer++
		s.mu.Unlock()
		s.refreshQueueLikeFlags()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/playlists", auth(func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		u := s.user
		s.mu.RUnlock()
		if u == nil || u.UserID == 0 {
			http.Error(w, "not logged in", http.StatusUnauthorized)
			return
		}
		if err := s.ncm.RefreshLikes(u.UserID); err == nil {
			s.mu.Lock()
			s.likeVer++
			s.mu.Unlock()
			s.refreshQueueLikeFlags()
		}
		pls, err := s.ncm.UserPlaylists(u.UserID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, pls)
	}))

	mux.HandleFunc("/api/playlist/tracks", auth(func(w http.ResponseWriter, r *http.Request) {
		pid, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil || pid <= 0 {
			http.Error(w, "invalid playlist id", http.StatusBadRequest)
			return
		}
		tracks, err := s.ncm.PlaylistTracks(pid)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, tracks)
	}))

	mux.HandleFunc("/api/playlist/detail", auth(func(w http.ResponseWriter, r *http.Request) {
		pid, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil || pid <= 0 {
			http.Error(w, "invalid playlist id", http.StatusBadRequest)
			return
		}
		detail, err := s.ncm.PlaylistDetail(pid)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, detail)
	}))

	mux.HandleFunc("/api/cloud", auth(func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if limit <= 0 {
			limit = 100
		}
		res, err := s.ncm.CloudTracks(limit, offset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/search", auth(func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		typ, _ := strconv.Atoi(r.URL.Query().Get("type"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if q == "" {
			writeJSON(w, http.StatusOK, protocol.SearchResponse{})
			return
		}
		res, err := s.ncm.Search(q, typ, limit, offset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/playlist/manipulate", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.ManipulatePlaylistRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.ncm.ManipulatePlaylist(req.Op, req.Pid, req.TrackID); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/recommend/songs", auth(func(w http.ResponseWriter, r *http.Request) {
		tracks, err := s.ncm.RecommendSongs()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, tracks)
	}))

	mux.HandleFunc("/api/recommend/playlists", auth(func(w http.ResponseWriter, r *http.Request) {
		pls, err := s.ncm.RecommendPlaylists()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, pls)
	}))

	mux.HandleFunc("/api/fm", auth(func(w http.ResponseWriter, r *http.Request) {
		tracks, err := s.ncm.PersonalFM()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, tracks)
	}))

	mux.HandleFunc("/api/toplists", auth(func(w http.ResponseWriter, r *http.Request) {
		pls, err := s.ncm.Toplists()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, pls)
	}))

	mux.HandleFunc("/api/explore/playlists", auth(func(w http.ResponseWriter, r *http.Request) {
		cat := strings.TrimSpace(r.URL.Query().Get("cat"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		pls, err := s.ncm.ExplorePlaylists(cat, limit, offset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, pls)
	}))

	mux.HandleFunc("/api/album", auth(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid album id", http.StatusBadRequest)
			return
		}
		res, err := s.ncm.AlbumDetail(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/artist", auth(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid artist id", http.StatusBadRequest)
			return
		}
		res, err := s.ncm.ArtistDetail(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/artist/albums", auth(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid artist id", http.StatusBadRequest)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if limit <= 0 || limit > 100 {
			limit = 50
		}
		if offset < 0 {
			offset = 0
		}
		res, err := s.ncm.ArtistAlbums(id, limit, offset)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/album/sublist", auth(func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		u := s.user
		s.mu.RUnlock()
		if (u == nil || u.UserID == 0) && !s.ncm.HasLoginCookie() {
			http.Error(w, "not logged in", http.StatusUnauthorized)
			return
		}
		res, err := s.ncm.SubscribedAlbums(100, 0)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/album/sub", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.SubRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.ncm.SubAlbum(req.ID, req.Subscribe); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/artist/sublist", auth(func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		u := s.user
		s.mu.RUnlock()
		if (u == nil || u.UserID == 0) && !s.ncm.HasLoginCookie() {
			http.Error(w, "not logged in", http.StatusUnauthorized)
			return
		}
		res, err := s.ncm.SubscribedArtists(100, 0)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/artist/sub", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.SubRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.ncm.SubArtist(req.ID, req.Subscribe); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/playlist/create", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.CreatePlaylistRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		pl, err := s.ncm.CreatePlaylist(req.Name, req.Privacy)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, pl)
	}))

	mux.HandleFunc("/api/playlist/delete", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.DeletePlaylistRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.ID <= 0 {
			if pid, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64); err == nil {
				req.ID = pid
			}
		}
		if req.ID <= 0 {
			http.Error(w, "invalid playlist id", http.StatusBadRequest)
			return
		}
		if err := s.ncm.DeletePlaylist(req.ID); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/playlist/sub", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.SubRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.ID <= 0 {
			http.Error(w, "invalid playlist id", http.StatusBadRequest)
			return
		}
		if err := s.ncm.SubPlaylist(req.ID, req.Subscribe); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/api/recent/songs", auth(func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		u := s.user
		s.mu.RUnlock()
		if (u == nil || u.UserID == 0) && !s.ncm.HasLoginCookie() {
			http.Error(w, "not logged in", http.StatusUnauthorized)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 100
		}
		res, err := s.ncm.RecentSongs(limit)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/intelligence", auth(func(w http.ResponseWriter, r *http.Request) {
		songID, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil || songID <= 0 {
			http.Error(w, "invalid song id", http.StatusBadRequest)
			return
		}
		pid, err := strconv.ParseInt(r.URL.Query().Get("pid"), 10, 64)
		if err != nil || pid <= 0 {
			http.Error(w, "invalid playlist id", http.StatusBadRequest)
			return
		}
		res, err := s.ncm.IntelligenceList(songID, pid)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}))

	mux.HandleFunc("/api/fm/trash", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req protocol.FMTrashRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.ID <= 0 {
			http.Error(w, "invalid song id", http.StatusBadRequest)
			return
		}
		if err := s.ncm.FMTrash(req.ID, req.TimeSec); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	return mux
}

func (s *coreService) handleControl(req protocol.ControlRequest) error {
	switch req.Action {
	case "play":
		s.playOrResume()
	case "pause":
		s.pausePlayback()
	case "toggle":
		s.togglePlay()
	case "next":
		s.stepTrack(1)
	case "prev":
		s.stepTrack(-1)
	case "seek":
		if s.player.HasLoadedTrack() {
			_ = s.player.SeekMs(req.Position)
			s.mu.Lock()
			s.resumePosMs = 0
			s.mu.Unlock()
		} else {
			pos := req.Position
			if pos < 0 {
				pos = 0
			}
			s.mu.Lock()
			if s.current != nil {
				if s.current.DurationMs > 0 && pos > s.current.DurationMs {
					pos = s.current.DurationMs
				}
				s.resumePosMs = pos
			}
			s.mu.Unlock()
		}
		s.saveQueueAsync()
		s.broadcastSnapshot()
	case "volume":
		s.setVolume(req.Volume)
	case "mode":
		reqMode := strings.ToLower(strings.TrimSpace(req.Mode))
		if reqMode == "loop" || reqMode == "list" || reqMode == "single" || reqMode == "shuffle" {
			s.setPlayMode(reqMode)
		}
	case "quality":
		if req.Quality != "" {
			s.mu.Lock()
			s.cfg.Quality = req.Quality
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
			if s.hasLoadedTrackForPrefetch() {
				s.triggerPrefetchNext()
			}
		}
	case "play_queue":
		if len(req.Queue) > 0 {
			s.mu.Lock()
			s.playSource = clonePlaySource(req.Source)
			s.endedAtQueueTail = false
			s.resetAutoSkipFailuresLocked()
			s.autoSkipSeq++
			startIdx := s.qm.Set(req.Queue, req.Index, req.RandomStart || req.Index < 0, s.cfg.PlayMode)
			s.queueVer++
			s.mu.Unlock()
			if startIdx >= 0 {
				s.playAtIndex(startIdx)
			}
		}
	case "play_index":
		s.resetAutoSkipFailures()
		s.playAtIndex(req.Index)
	case "play_orig_index":
		s.mu.Lock()
		s.resetAutoSkipFailuresLocked()
		s.autoSkipSeq++
		resolved, ok := s.qm.ResolveOrigIndex(req.OrigIndex, s.cfg.PlayMode)
		s.mu.Unlock()
		if ok {
			s.playAtIndex(resolved)
		}
	case "play_next":
		if req.Track != nil && req.Track.ID > 0 {
			tr := *req.Track
			tr.Liked = s.ncm.IsLiked(tr.ID)
			s.mu.Lock()
			needPlay, idx := s.qm.PlayNext(tr, s.cfg.PlayMode)
			s.queueVer++
			if needPlay {
				s.resetAutoSkipFailuresLocked()
				s.autoSkipSeq++
			}
			s.mu.Unlock()
			if needPlay {
				s.playAtIndex(idx)
			} else {
				s.saveQueueAsync()
				s.broadcastFullSnapshot()
				if s.hasLoadedTrackForPrefetch() {
					s.triggerPrefetchNext()
				}
			}
		}
	case "remove_queue_index":
		s.removeQueueIndex(req.Index)
	case "clear_queue":
		s.clearQueue()
	case "like":
		if req.TrackID > 0 {
			like := !s.ncm.IsLiked(req.TrackID)
			if req.Liked != nil {
				like = *req.Liked
			}
			if err := s.ncm.SetLike(req.TrackID, like); err != nil {
				return err
			}
			s.mu.Lock()
			s.likeVer++
			s.mu.Unlock()
			s.refreshQueueLikeFlags()
			return nil
		}
		return s.toggleLikeCurrent()
	case "lyric_enabled":
		if req.Enabled != nil {
			s.mu.Lock()
			wasEnabled := s.cfg.Lyric.Enabled
			s.cfg.Lyric.Enabled = *req.Enabled
			if req.Locked != nil {
				s.cfg.Lyric.Locked = *req.Locked
			} else if *req.Enabled && !wasEnabled {
				s.cfg.Lyric.Locked = false
			}
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.applyConfigToDriver(cfg)
			s.broadcastSnapshot()
		} else {
			s.toggleLyricEnabled()
		}
	case "lyric_menu_bar":
		if req.Enabled != nil {
			s.mu.Lock()
			s.cfg.Lyric.MenuBarEnabled = *req.Enabled
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.applyConfigToDriver(cfg)
			s.broadcastSnapshot()
		} else {
			s.toggleLyricMenuBar()
		}
	case "lyric_lock":
		if req.Locked != nil {
			s.mu.Lock()
			s.cfg.Lyric.Locked = *req.Locked
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.applyConfigToDriver(cfg)
			s.broadcastSnapshot()
		} else {
			s.toggleLyricLock()
		}
	case "lyric_double_line":
		s.toggleDoubleLine()
	case "lyric_triple_click":
		s.toggleTripleClick()
	case "lyric_reset_top":
		s.resetTopEdge()
	case "lyric_offset":
		s.mu.Lock()
		if req.DeltaMs == 0 {
			s.cfg.Lyric.OffsetMs = 0
		} else {
			s.cfg.Lyric.OffsetMs += req.DeltaMs
		}
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		s.broadcastSnapshot()
	case "set_lyric_style":
		s.mu.Lock()
		if req.MenuBarFixed != nil {
			s.cfg.Lyric.MenuBarFixed = *req.MenuBarFixed
		}
		if req.MenuBarWidth > 0 {
			s.cfg.Lyric.MenuBarWidth = req.MenuBarWidth
		}
		if req.LyricWidth > 0 {
			s.cfg.Lyric.Width = req.LyricWidth
		}
		if req.LyricFontSize > 0 {
			s.cfg.Lyric.FontSize = req.LyricFontSize
		}
		if f := strings.TrimSpace(req.LyricFontFamily); f != "" {
			s.cfg.Lyric.FontFamily = f
		}
		if req.LyricFontWeight > 0 {
			s.cfg.Lyric.FontWeight = req.LyricFontWeight
		}
		if c := strings.TrimSpace(req.LyricHighlightColor); c != "" {
			s.cfg.Lyric.HighlightColor = c
		}
		if c := strings.TrimSpace(req.LyricNormalColor); c != "" {
			s.cfg.Lyric.NormalColor = c
		}
		if c := strings.TrimSpace(req.LyricSubColor); c != "" {
			s.cfg.Lyric.SubColor = c
		}
		if c := strings.TrimSpace(req.LyricOutlineColor); c != "" {
			s.cfg.Lyric.OutlineColor = c
		}
		if req.LyricOutlineEnabled != nil {
			s.cfg.Lyric.OutlineEnabled = *req.LyricOutlineEnabled
		}
		if req.LyricOutlineWidth > 0 {
			s.cfg.Lyric.OutlineWidth = req.LyricOutlineWidth
		}
		config.NormalizeLyricConfig(&s.cfg.Lyric)
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		s.applyConfigToDriver(cfg)
		s.broadcastSnapshot()
	case "set_theme":
		theme := strings.ToLower(strings.TrimSpace(req.Theme))
		if theme == "system" || theme == "light" || theme == "dark" {
			s.mu.Lock()
			s.cfg.Theme = theme
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_hw_accel":
		if req.DisableHWAccel != nil {
			s.mu.Lock()
			s.cfg.DisableHWAccel = *req.DisableHWAccel
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_proxy_mode":
		mode := "direct"
		if strings.ToLower(strings.TrimSpace(req.ProxyMode)) == "system" {
			mode = "system"
		}
		s.mu.Lock()
		s.cfg.ProxyMode = mode
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		netease.ApplyProxyMode(mode)
		s.player.SetProxyMode(mode)
		s.broadcastSnapshot()
	case "set_accent_color":
		if req.AccentColor != nil {
			s.mu.Lock()
			s.cfg.AccentColor = config.NormalizeAccentColor(*req.AccentColor)
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_ui_font":
		if req.UIFontFamily != nil {
			s.mu.Lock()
			s.cfg.UIFontFamily = strings.TrimSpace(*req.UIFontFamily)
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_ui_typography":
		changed := false
		s.mu.Lock()
		if req.UIFontFamily != nil {
			s.cfg.UIFontFamily = strings.TrimSpace(*req.UIFontFamily)
			changed = true
		}
		if req.UIFontWeight != nil {
			s.cfg.UIFontWeight = config.NormalizeUIFontWeight(*req.UIFontWeight)
			changed = true
		}
		if req.UIFontSize != nil {
			s.cfg.UIFontSize = config.NormalizeUIFontSize(*req.UIFontSize)
			changed = true
		}
		cfg := s.cfg
		s.mu.Unlock()
		if changed {
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_np_lyric_style":
		changed := false
		s.mu.Lock()
		if req.NPLyricFontFamily != nil {
			s.cfg.NPLyricFontFamily = strings.TrimSpace(*req.NPLyricFontFamily)
			changed = true
		}
		if req.NPLyricFontWeight != nil {
			s.cfg.NPLyricFontWeight = config.NormalizeNPLyricFontWeight(*req.NPLyricFontWeight)
			changed = true
		}
		if req.NPLyricFontSize != nil {
			s.cfg.NPLyricFontSize = config.NormalizeNPLyricFontSize(*req.NPLyricFontSize)
			changed = true
		}
		if req.LyricsBackground != nil {
			s.cfg.LyricsBackground = config.NormalizeLyricsBackground(*req.LyricsBackground)
			changed = true
		}
		cfg := s.cfg
		s.mu.Unlock()
		if changed {
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_show_clock":
		if req.ShowClock != nil {
			s.mu.Lock()
			s.cfg.ShowClock = *req.ShowClock
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			s.broadcastSnapshot()
		}
	case "set_audio_engine":
		mode := config.NormalizeAudioEngine(req.AudioEngine)
		s.mu.Lock()
		s.cfg.AudioEngine = mode
		cfg := s.cfg
		s.mu.Unlock()
		if s.player != nil {
			s.player.SetAudioEngineMode(mode)
		}
		_ = config.SaveConfig(cfg)
		s.broadcastSnapshot()
	case "set_audio_device":
		devID := strings.TrimSpace(req.AudioDeviceID)
		if devID == "" {
			devID = "default"
		}
		s.mu.RLock()
		enh := s.cfg.AudioEnhancements
		s.mu.RUnlock()
		if err := s.player.SetOutputConfig(devID, enh); err != nil {
			return err
		}
		s.mu.Lock()
		s.cfg.AudioDeviceID = devID
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		_, _ = s.refreshAudioEnv()
		s.broadcastSnapshot()
	case "set_audio_enhancements":
		if req.AudioEnhancements != nil {
			enh := *req.AudioEnhancements
			s.mu.RLock()
			devID := s.cfg.AudioDeviceID
			s.mu.RUnlock()
			if err := s.player.SetOutputConfig(devID, enh); err != nil {
				return err
			}
			s.mu.Lock()
			s.cfg.AudioEnhancements = enh
			cfg := s.cfg
			s.mu.Unlock()
			_ = config.SaveConfig(cfg)
			_, _ = s.refreshAudioEnv()
			s.broadcastSnapshot()
		}
	case "set_loudness_norm":
		if req.LoudnessNorm == nil {
			return fmt.Errorf("missing loudness_norm")
		}
		enabled := *req.LoudnessNorm
		s.mu.Lock()
		s.cfg.LoudnessNorm = enabled
		cfg := s.cfg
		s.mu.Unlock()
		s.player.SetLoudnessNormalization(enabled)
		_ = config.SaveConfig(cfg)
		s.broadcastSnapshot()
	case "enter_mini_mode":
		s.mu.Lock()
		s.miniMode = true
		s.mu.Unlock()
		s.broadcastSnapshot()
	case "exit_mini_mode":
		s.exitMiniAndOpenUI("")
	case "open_sound_settings":
		mode := req.Mode
		if s.drv != nil {
			go func() {
				_ = s.drv.OpenSoundSettings(mode)
			}()
		}
	case "set_cache_config":
		s.mu.Lock()
		nextCfg := s.cfg
		s.mu.Unlock()
		if trimmedDir := strings.TrimSpace(req.CacheDir); trimmedDir != "" {
			nextCfg.CacheDir = trimmedDir
		} else if req.CacheMaxMB == nil {
			nextCfg.CacheDir = ""
		}
		if req.CacheMaxMB != nil {
			nextCfg.CacheMaxMB = *req.CacheMaxMB
		}
		config.NormalizeCacheConfig(&nextCfg)
		if err := os.MkdirAll(nextCfg.CacheDir, 0o755); err != nil {
			return err
		}
		if err := s.player.ConfigureCache(nextCfg.CacheDir, nextCfg.CacheMaxMB, func() { go s.broadcastSnapshot() }); err != nil {
			return err
		}
		s.mu.Lock()
		s.cfg.CacheDir = nextCfg.CacheDir
		s.cfg.CacheMaxMB = nextCfg.CacheMaxMB
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		s.broadcastSnapshot()
	case "clear_cache":
		if err := s.player.ClearCache(); err != nil {
			return err
		}
		s.broadcastSnapshot()
	case "open_cache_dir":
		s.mu.RLock()
		dir := s.cfg.CacheDir
		s.mu.RUnlock()
		if s.drv != nil {
			if err := s.drv.OpenFolder(dir); err != nil {
				return err
			}
		}
	case "suspend_hotkeys":
		susp := req.Enabled != nil && *req.Enabled
		s.mu.Lock()
		s.hotkeySuspendGen++
		gen := s.hotkeySuspendGen
		drv := s.drv
		started := s.shellStarted
		s.mu.Unlock()
		if drv != nil && started {
			drv.SetHotkeysSuspended(susp)
		}
		if susp {
			time.AfterFunc(60*time.Second, func() {
				s.mu.RLock()
				curGen := s.hotkeySuspendGen
				curDrv := s.drv
				curStarted := s.shellStarted
				s.mu.RUnlock()
				if curGen == gen && curDrv != nil && curStarted {
					curDrv.SetHotkeysSuspended(false)
				}
			})
		}
	case "set_hotkey":
		if req.Hotkey == nil || req.HotkeyAction == "" {
			return fmt.Errorf("missing hotkey_action or hotkey")
		}
		s.mu.Lock()
		switch req.HotkeyAction {
		case "toggle_play":
			s.cfg.Hotkeys.TogglePlay = *req.Hotkey
		case "next_track":
			s.cfg.Hotkeys.NextTrack = *req.Hotkey
		case "prev_track":
			s.cfg.Hotkeys.PrevTrack = *req.Hotkey
		case "like_track":
			s.cfg.Hotkeys.LikeTrack = *req.Hotkey
		case "toggle_lyric_lock":
			s.cfg.Hotkeys.ToggleLyricLock = *req.Hotkey
		case "toggle_lyric":
			s.cfg.Hotkeys.ToggleLyric = *req.Hotkey
		default:
			s.mu.Unlock()
			return fmt.Errorf("unknown hotkey_action %q", req.HotkeyAction)
		}
		clearConflictingHotkey(&s.cfg.Hotkeys, req.HotkeyAction, *req.Hotkey)
		s.hotkeySuspendGen++
		cfg := s.cfg
		drv := s.drv
		started := s.shellStarted
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		if drv != nil && started {
			drv.SetHotkeysSuspended(false)
			drv.ApplyConfig(cfg)
		}
		s.broadcastSnapshot()
	case "set_auto_start":
		if req.AutoStart == nil {
			return fmt.Errorf("missing auto_start")
		}
		want := *req.AutoStart
		coreExe, err := os.Executable()
		if err != nil {
			return err
		}
		if s.drv != nil {
			if err := s.drv.SetAutoStart(coreExe, want); err != nil {
				return err
			}
		}
		s.mu.Lock()
		s.cfg.AutoStart = want
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		s.syncStartupStatus()
		s.broadcastSnapshot()
	case "set_auto_start_open_ui":
		if req.AutoStartOpenUI == nil {
			return fmt.Errorf("missing auto_start_open_ui")
		}
		s.mu.Lock()
		s.cfg.AutoStartOpenUI = *req.AutoStartOpenUI
		cfg := s.cfg
		s.mu.Unlock()
		_ = config.SaveConfig(cfg)
		s.broadcastSnapshot()
	case "set_silent_admin":
		if req.SilentAdmin == nil {
			return fmt.Errorf("missing silent_admin")
		}
		want := *req.SilentAdmin
		coreExe, err := os.Executable()
		if err != nil {
			return err
		}
		s.mu.RLock()
		wantAutoStart := s.autoStartActual || s.cfg.AutoStart
		s.mu.RUnlock()
		if s.drv != nil {
			if err := s.drv.SetSilentAdmin(coreExe, want, wantAutoStart); err != nil {
				return err
			}
			s.syncStartupStatus()
			s.broadcastSnapshot()
		}
	case "restart_admin":
		if s.drv != nil {
			if err := s.drv.RestartAsAdmin(); err != nil {
				return err
			}
		}
	case "open_ui":
		s.exitMiniAndOpenUI("")
	case "quit":
		s.shutdown()
	}
	return nil
}

func (s *coreService) applyLoggedInUser(prof *protocol.UserProfile) {
	if prof == nil || prof.UserID == 0 {
		return
	}
	s.mu.Lock()
	s.user = prof
	s.mu.Unlock()
	if err := s.ncm.RefreshLikes(prof.UserID); err == nil {
		s.mu.Lock()
		s.likeVer++
		s.mu.Unlock()
	}
	s.refreshQueueLikeFlags()
	s.broadcastFullSnapshot()
}
