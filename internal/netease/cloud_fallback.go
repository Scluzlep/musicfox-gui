package netease

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

const (
	cloudIndexTTL      = 10 * time.Minute
	cloudSyncPageLimit = 200
	cloudSyncMaxPages  = 50
)

var (
	trailingParenRe = regexp.MustCompile(`\s*[\(\[（【][^\)\]）】]*[\)\]）】]\s*$`)
	multiSpaceRe    = regexp.MustCompile(`\s+`)
)

type cloudDiskEntry struct {
	track          protocol.Track
	ids            []int64
	exactTitle     string
	baseTitle      string
	artists        []string
	normFileStem   string
	isInstrumental bool
}

type cloudDiskIndex struct {
	epoch    uint64
	full     bool
	syncedAt time.Time
	entries  map[int64]*cloudDiskEntry
	byID     map[int64][]*cloudDiskEntry
	byExact  map[string][]*cloudDiskEntry
	byBase   map[string][]*cloudDiskEntry
}

func newCloudDiskIndex(epoch uint64) *cloudDiskIndex {
	return &cloudDiskIndex{
		epoch:   epoch,
		entries: make(map[int64]*cloudDiskEntry),
		byID:    make(map[int64][]*cloudDiskEntry),
		byExact: make(map[string][]*cloudDiskEntry),
		byBase:  make(map[string][]*cloudDiskEntry),
	}
}

func (idx *cloudDiskIndex) addTrack(tr protocol.Track) {
	if idx == nil {
		return
	}
	primaryID := tr.ID
	if primaryID <= 0 {
		primaryID = tr.CloudSongID
	}
	if primaryID <= 0 {
		return
	}
	if _, exists := idx.entries[primaryID]; exists {
		return
	}
	entry := buildCloudDiskEntry(tr)
	idx.entries[primaryID] = entry
	for _, id := range entry.ids {
		idx.byID[id] = append(idx.byID[id], entry)
	}
	if entry.exactTitle != "" {
		idx.byExact[entry.exactTitle] = append(idx.byExact[entry.exactTitle], entry)
	}
	if entry.baseTitle != "" && entry.baseTitle != entry.exactTitle {
		idx.byBase[entry.baseTitle] = append(idx.byBase[entry.baseTitle], entry)
	}
}

func buildCloudDiskEntry(tr protocol.Track) *cloudDiskEntry {
	var ids []int64
	seenID := make(map[int64]bool, 2)
	addID := func(id int64) {
		if id > 0 && !seenID[id] {
			seenID[id] = true
			ids = append(ids, id)
		}
	}
	addID(tr.ID)
	addID(tr.CloudSongID)

	fnArtist, fnTitle := parseArtistTitleFromFileName(tr.FileName)
	title := strings.TrimSpace(tr.Name)
	if (title == "" || title == "未知") && fnTitle != "" {
		title = fnTitle
	}
	exactTitle := normalizeMatchText(title)
	baseTitle := stripTitleSuffixes(exactTitle)

	artists := splitNormalizedArtists(tr.Artist, tr.Artists)
	if len(artists) == 0 && fnArtist != "" {
		artists = splitNormalizedArtists(fnArtist, nil)
	}

	normFileStem := normalizeMatchText(stripAudioExt(tr.FileName))
	return &cloudDiskEntry{
		track:          tr,
		ids:            ids,
		exactTitle:     exactTitle,
		baseTitle:      baseTitle,
		artists:        artists,
		normFileStem:   normFileStem,
		isInstrumental: hasInstrumentalMarker(exactTitle) || hasInstrumentalMarker(normFileStem),
	}
}

func stripAudioExt(name string) string {
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	if name == "" || name == "." || name == "/" {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".flac", ".mp3", ".wav", ".ogg", ".m4a", ".aac", ".ape", ".alac", ".wma", ".dsf", ".dff":
		return strings.TrimSuffix(name, filepath.Ext(name))
	default:
		return name
	}
}

func parseArtistTitleFromFileName(fileName string) (artist, title string) {
	stem := strings.TrimSpace(stripAudioExt(fileName))
	if stem == "" {
		return "", ""
	}
	if left, right, ok := strings.Cut(stem, " - "); ok {
		l := strings.TrimSpace(left)
		r := strings.TrimSpace(right)
		if l != "" && r != "" {
			return l, r
		}
	}
	return "", stem
}

func normalizeMatchText(s string) string {
	s = strings.TrimSpace(norm.NFKC.String(s))
	if s == "" {
		return ""
	}
	s = strings.ToLower(s)
	replacer := strings.NewReplacer(
		"\u00a0", " ",
		"’", "'",
		"‘", "'",
		"“", "\"",
		"”", "\"",
		"—", "-",
		"–", "-",
		"－", "-",
		"／", "/",
		"（", "(",
		"）", ")",
		"【", "[",
		"】", "]",
		"·", " ",
	)
	s = replacer.Replace(s)
	s = multiSpaceRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func stripTitleSuffixes(normTitle string) string {
	cur := strings.TrimSpace(normTitle)
	for cur != "" {
		next := strings.TrimSpace(trailingParenRe.ReplaceAllString(cur, ""))
		if next == "" || next == cur {
			break
		}
		cur = next
	}
	return cur
}

func hasInstrumentalMarker(normText string) bool {
	if normText == "" {
		return false
	}
	for _, kw := range []string{
		"伴奏",
		"instrumental",
		"off vocal",
		"offvocal",
		"karaoke",
		"纯音乐",
		"消音",
		"(inst)",
		"[inst]",
		"inst.",
	} {
		if strings.Contains(normText, kw) {
			return true
		}
	}
	return false
}

func isUnknownArtistText(normArtist string) bool {
	switch normArtist {
	case "", "未知", "未知歌手", "unknown", "unknown artist", "various artists", "群星":
		return true
	default:
		return false
	}
}

func splitNormalizedArtists(artistStr string, artistList []protocol.ArtistBrief) []string {
	var out []string
	seen := make(map[string]bool)
	addRaw := func(raw string) {
		normed := normalizeMatchText(raw)
		if isUnknownArtistText(normed) || seen[normed] {
			return
		}
		seen[normed] = true
		out = append(out, normed)
	}

	splitChunk := func(raw string) {
		normed := normalizeMatchText(raw)
		if normed == "" {
			return
		}
		for _, sep := range []string{" / ", "/", "、", ",", "&", ";", " feat. ", " ft. ", " feat ", " ft ", " with "} {
			normed = strings.ReplaceAll(normed, sep, "\n")
		}
		for _, part := range strings.Split(normed, "\n") {
			part = strings.TrimSpace(part)
			if !isUnknownArtistText(part) && !seen[part] {
				seen[part] = true
				out = append(out, part)
			}
		}
	}

	for _, ab := range artistList {
		if strings.TrimSpace(ab.Name) != "" {
			splitChunk(ab.Name)
		}
	}
	if strings.TrimSpace(artistStr) != "" {
		splitChunk(artistStr)
	}
	_ = addRaw
	return out
}

func artistSlicesOverlap(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	for _, xa := range a {
		for _, xb := range b {
			if xa == xb {
				return true
			}
			if utf8.RuneCountInString(xa) >= 2 && utf8.RuneCountInString(xb) >= 2 {
				if strings.Contains(xa, xb) || strings.Contains(xb, xa) {
					return true
				}
			}
		}
	}
	return false
}

func (c *Client) currentAuthEpoch() uint64 {
	if c == nil {
		return 0
	}
	c.likeMu.RLock()
	epoch := c.authEpoch
	c.likeMu.RUnlock()
	return epoch
}

func (c *Client) invalidateCloudCache() {
	if c == nil {
		return
	}
	c.cloudMu.Lock()
	c.cloudCache = nil
	c.cloudMu.Unlock()
}

func (c *Client) hasCachedCloudID(songID int64) bool {
	if c == nil || songID <= 0 {
		return false
	}
	epoch := c.currentAuthEpoch()
	c.cloudMu.RLock()
	idx := c.cloudCache
	found := idx != nil && idx.epoch == epoch && len(idx.byID[songID]) > 0
	c.cloudMu.RUnlock()
	return found
}

func (c *Client) ingestCloudTracks(epoch uint64, tracks []protocol.Track) {
	if c == nil || len(tracks) == 0 {
		return
	}
	if epoch != c.currentAuthEpoch() {
		return
	}
	c.cloudMu.Lock()
	defer c.cloudMu.Unlock()
	if epoch != c.currentAuthEpoch() {
		return
	}
	if c.cloudCache == nil || c.cloudCache.epoch != epoch {
		c.cloudCache = newCloudDiskIndex(epoch)
	}
	for _, tr := range tracks {
		c.cloudCache.addTrack(tr)
	}
}

func (c *Client) ensureCloudIndex(ctx context.Context) *cloudDiskIndex {
	if c == nil || !c.HasLoginCookie() {
		return nil
	}
	if ctx != nil && ctx.Err() != nil {
		return nil
	}
	epoch := c.currentAuthEpoch()
	c.cloudMu.RLock()
	cached := c.cloudCache
	if cached != nil && cached.epoch == epoch && cached.full && time.Since(cached.syncedAt) < cloudIndexTTL {
		c.cloudMu.RUnlock()
		return cached
	}
	c.cloudMu.RUnlock()

	type syncRes struct {
		idx *cloudDiskIndex
	}
	ch := make(chan syncRes, 1)
	go func(startEpoch uint64) {
		c.cloudSyncMu.Lock()
		defer c.cloudSyncMu.Unlock()

		curEpoch := c.currentAuthEpoch()
		if curEpoch != startEpoch || !c.HasLoginCookie() {
			ch <- syncRes{nil}
			return
		}
		c.cloudMu.RLock()
		existing := c.cloudCache
		if existing != nil && existing.epoch == curEpoch && existing.full && time.Since(existing.syncedAt) < cloudIndexTTL {
			c.cloudMu.RUnlock()
			ch <- syncRes{existing}
			return
		}
		c.cloudMu.RUnlock()

		syncCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		idx := newCloudDiskIndex(curEpoch)
		offset := 0
		for page := 0; page < cloudSyncMaxPages; page++ {
			if c.currentAuthEpoch() != curEpoch {
				ch <- syncRes{nil}
				return
			}
			res, err := c.CloudTracksCtx(syncCtx, cloudSyncPageLimit, offset)
			if err != nil {
				break
			}
			for _, tr := range res.Tracks {
				idx.addTrack(tr)
			}
			if !res.HasMore || len(res.Tracks) == 0 {
				idx.full = true
				break
			}
			offset += len(res.Tracks)
		}
		idx.syncedAt = time.Now()
		if c.currentAuthEpoch() == curEpoch && len(idx.entries) > 0 {
			c.cloudMu.Lock()
			// Preserve full=true only if full pagination succeeded; otherwise merge cleanly.
			if idx.full || c.cloudCache == nil || c.cloudCache.epoch != curEpoch || len(idx.entries) >= len(c.cloudCache.entries) {
				c.cloudCache = idx
			}
			c.cloudMu.Unlock()
		}
		ch <- syncRes{idx}
	}(epoch)

	if ctx == nil {
		res := <-ch
		return res.idx
	}
	select {
	case res := <-ch:
		return res.idx
	case <-ctx.Done():
		return nil
	}
}

func findCloudCandidates(idx *cloudDiskIndex, track protocol.Track) []int64 {
	if idx == nil {
		return nil
	}
	const maxCandidates = 3
	out := make([]int64, 0, maxCandidates)
	seenID := map[int64]bool{track.ID: true}
	addID := func(id int64) bool {
		if id <= 0 || seenID[id] {
			return false
		}
		seenID[id] = true
		out = append(out, id)
		return len(out) >= maxCandidates
	}

	// Priority 1: ID match in index -> alternate CloudSongID or ID.
	if track.ID > 0 {
		for _, entry := range idx.byID[track.ID] {
			for _, eid := range entry.ids {
				if addID(eid) {
					return out
				}
			}
		}
	}
	if track.CloudSongID > 0 {
		if addID(track.CloudSongID) {
			return out
		}
	}

	qExact := normalizeMatchText(track.Name)
	if qExact == "" {
		return out
	}
	qBase := stripTitleSuffixes(qExact)
	qArtists := splitNormalizedArtists(track.Artist, track.Artists)
	qInst := hasInstrumentalMarker(qExact)

	// Priority 2: Exact normalized title + artist overlap (or unknown artist + filename match).
	for _, entry := range idx.byExact[qExact] {
		if entry.isInstrumental != qInst {
			continue
		}
		matched := artistSlicesOverlap(entry.artists, qArtists)
		if !matched && (len(entry.artists) == 0 || len(qArtists) == 0) {
			for _, qa := range qArtists {
				if utf8.RuneCountInString(qa) >= 2 && strings.Contains(entry.normFileStem, qa) {
					matched = true
					break
				}
			}
		}
		if matched {
			for _, eid := range entry.ids {
				if addID(eid) {
					return out
				}
			}
		}
	}

	// Priority 3: Base title (suffixes stripped) + strict artist overlap + instrumental guard.
	if qBase != "" {
		checkBucket := idx.byBase[qBase]
		if qBase != qExact {
			checkBucket = append(checkBucket, idx.byExact[qBase]...)
		} else {
			// Query itself has no suffix, but cloud entry might have "(Live)" etc.
			checkBucket = idx.byBase[qBase]
		}
		for _, entry := range checkBucket {
			if entry.isInstrumental != qInst {
				continue
			}
			if !artistSlicesOverlap(entry.artists, qArtists) {
				continue
			}
			for _, eid := range entry.ids {
				if addID(eid) {
					return out
				}
			}
		}
	}

	return out
}

// ResolveTrackStream resolves a playable audio stream for track.
// If the primary track ID fails or only returns a 30s trial stream while the user is logged in,
// it checks alternate Cloud Disk IDs and matches against the user's Music Cloud Disk catalog.
func (c *Client) ResolveTrackStream(ctx context.Context, track protocol.Track, preferred string) (protocol.ResolvedStream, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	isCloudHint := track.IsCloud || track.CloudSongID > 0 || c.hasCachedCloudID(track.ID)
	primaryStream, primaryErr := c.resolveSongStream(ctx, track.ID, preferred, isCloudHint)
	if primaryErr == nil && !primaryStream.IsTrial {
		return primaryStream, nil
	}
	if ctx.Err() != nil {
		return protocol.ResolvedStream{}, ctx.Err()
	}
	if !c.HasLoginCookie() {
		return primaryStream, primaryErr
	}

	bestTrial := primaryStream
	hasTrial := primaryErr == nil && primaryStream.IsTrial
	var cloudErr error

	// Try direct alternate CloudSongID before paginating full Cloud Disk index.
	if track.CloudSongID > 0 && track.CloudSongID != track.ID {
		s, err := c.resolveSongStream(ctx, track.CloudSongID, preferred, true)
		if err == nil && !s.IsTrial {
			return s, nil
		}
		if ctx.Err() != nil {
			return protocol.ResolvedStream{}, ctx.Err()
		}
		if err == nil && s.IsTrial && !hasTrial {
			bestTrial = s
			hasTrial = true
		} else if err != nil {
			cloudErr = err
		}
	}

	idx := c.ensureCloudIndex(ctx)
	if ctx.Err() != nil {
		return protocol.ResolvedStream{}, ctx.Err()
	}
	if idx != nil {
		if !isCloudHint && len(idx.byID[track.ID]) > 0 {
			s, err := c.resolveSongStream(ctx, track.ID, preferred, true)
			if err == nil && !s.IsTrial {
				return s, nil
			}
			if ctx.Err() != nil {
				return protocol.ResolvedStream{}, ctx.Err()
			}
			if err == nil && s.IsTrial && !hasTrial {
				bestTrial = s
				hasTrial = true
			} else if err != nil && cloudErr == nil {
				cloudErr = err
			}
		}

		for _, cid := range findCloudCandidates(idx, track) {
			if cid == track.CloudSongID {
				continue
			}
			s, err := c.resolveSongStream(ctx, cid, preferred, true)
			if err == nil && !s.IsTrial {
				return s, nil
			}
			if ctx.Err() != nil {
				return protocol.ResolvedStream{}, ctx.Err()
			}
			if err == nil && s.IsTrial && !hasTrial {
				bestTrial = s
				hasTrial = true
			} else if err != nil && cloudErr == nil {
				cloudErr = err
			}
		}
	}

	if hasTrial {
		return bestTrial, nil
	}
	if primaryErr != nil {
		if cloudErr != nil && strings.Contains(cloudErr.Error(), "unsupported audio format") {
			return protocol.ResolvedStream{}, cloudErr
		}
		return protocol.ResolvedStream{}, primaryErr
	}
	if cloudErr != nil {
		return protocol.ResolvedStream{}, cloudErr
	}
	return protocol.ResolvedStream{}, primaryErr
}
