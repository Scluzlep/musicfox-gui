package coresvc

import (
	"math/rand/v2"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

// playbackQueue manages the dual original/shuffled playback queues and active cursor.
type playbackQueue struct {
	orig      []protocol.Track
	shuffled  []protocol.Track
	activeIdx int
}

func cloneTracks(src []protocol.Track) []protocol.Track {
	if len(src) == 0 {
		return nil
	}
	cp := make([]protocol.Track, len(src))
	copy(cp, src)
	return cp
}

// shuffleTracks returns a shuffled copy of src. If anchorIdx is valid, src[anchorIdx]
// is placed first and the remaining items are Fisher-Yates shuffled.
func shuffleTracks(src []protocol.Track, anchorIdx int) []protocol.Track {
	n := len(src)
	if n == 0 {
		return nil
	}
	out := make([]protocol.Track, 0, n)
	if anchorIdx >= 0 && anchorIdx < n {
		out = append(out, src[anchorIdx])
		rest := make([]protocol.Track, 0, n-1)
		rest = append(rest, src[:anchorIdx]...)
		rest = append(rest, src[anchorIdx+1:]...)
		rand.Shuffle(len(rest), func(i, j int) {
			rest[i], rest[j] = rest[j], rest[i]
		})
		out = append(out, rest...)
		return out
	}
	out = append(out, src...)
	rand.Shuffle(len(out), func(i, j int) {
		out[i], out[j] = out[j], out[i]
	})
	return out
}

func findTrackIndex(list []protocol.Track, id int64) int {
	if id == 0 {
		return -1
	}
	for i, tr := range list {
		if tr.ID == id {
			return i
		}
	}
	return -1
}

// Set replaces the queue with tracks and selects the starting active index.
func (q *playbackQueue) Set(tracks []protocol.Track, startIdx int, randomStart bool, mode string) int {
	q.orig = cloneTracks(tracks)
	q.shuffled = nil
	if len(q.orig) == 0 {
		q.activeIdx = -1
		return -1
	}
	if mode == "shuffle" {
		anchor := startIdx
		if randomStart || anchor < 0 || anchor >= len(q.orig) {
			anchor = -1
		}
		q.shuffled = shuffleTracks(q.orig, anchor)
		q.activeIdx = 0
		return 0
	}
	if startIdx < 0 || startIdx >= len(q.orig) {
		startIdx = 0
	}
	q.activeIdx = startIdx
	return startIdx
}

// LoadPersisted restores original and shuffled queues from disk state.
func (q *playbackQueue) LoadPersisted(orig, shuffled []protocol.Track, idx int, mode string) {
	q.orig = cloneTracks(orig)
	q.shuffled = cloneTracks(shuffled)
	if len(q.orig) == 0 && len(q.shuffled) > 0 {
		q.orig = cloneTracks(q.shuffled)
		if mode != "shuffle" {
			q.shuffled = nil
		}
	}
	if mode == "shuffle" && len(q.orig) > 0 && len(q.shuffled) == 0 {
		anchor := idx
		if anchor < 0 || anchor >= len(q.orig) {
			anchor = -1
		}
		q.shuffled = shuffleTracks(q.orig, anchor)
		if anchor >= 0 {
			idx = 0
		}
	}
	act := q.Active(mode)
	if idx < 0 || idx >= len(act) {
		if len(act) > 0 {
			idx = 0
		} else {
			idx = -1
		}
	}
	q.activeIdx = idx
}

// Active returns the live queue matching the current play mode.
func (q *playbackQueue) Active(mode string) []protocol.Track {
	if mode == "shuffle" {
		if len(q.shuffled) > 0 || len(q.orig) == 0 {
			return q.shuffled
		}
	}
	return q.orig
}

func (q *playbackQueue) Orig() []protocol.Track {
	return q.orig
}

func (q *playbackQueue) Shuffled() []protocol.Track {
	return q.shuffled
}

func (q *playbackQueue) ActiveIndex(mode string) int {
	act := q.Active(mode)
	if q.activeIdx < 0 || q.activeIdx >= len(act) {
		return -1
	}
	return q.activeIdx
}

// Current returns the track at activeIdx (or nil if empty).
func (q *playbackQueue) Current(mode string) (*protocol.Track, int) {
	act := q.Active(mode)
	if q.activeIdx < 0 || q.activeIdx >= len(act) {
		return nil, -1
	}
	tr := act[q.activeIdx]
	return &tr, q.activeIdx
}

// OrigIndexFor returns the index of cur inside the original order list.
func (q *playbackQueue) OrigIndexFor(cur *protocol.Track, mode string) int {
	if len(q.orig) == 0 {
		return -1
	}
	if mode != "shuffle" {
		if q.activeIdx >= 0 && q.activeIdx < len(q.orig) {
			return q.activeIdx
		}
		return -1
	}
	if cur == nil {
		return -1
	}
	return findTrackIndex(q.orig, cur.ID)
}

// SwitchMode updates queue pointers when switching between loop, list, single, and shuffle.
func (q *playbackQueue) SwitchMode(oldMode, newMode string) {
	if oldMode == newMode {
		return
	}
	cur, _ := q.Current(oldMode)
	if newMode == "shuffle" {
		if len(q.orig) == 0 {
			q.shuffled = nil
			q.activeIdx = -1
			return
		}
		anchor := -1
		if cur != nil {
			if oldMode != "shuffle" && q.activeIdx >= 0 && q.activeIdx < len(q.orig) && q.orig[q.activeIdx].ID == cur.ID {
				anchor = q.activeIdx
			} else {
				anchor = findTrackIndex(q.orig, cur.ID)
			}
		}
		q.shuffled = shuffleTracks(q.orig, anchor)
		if anchor >= 0 {
			q.activeIdx = 0
		} else {
			q.activeIdx = -1
		}
		return
	}
	if oldMode == "shuffle" {
		if cur == nil {
			if len(q.orig) > 0 {
				q.activeIdx = -1
			}
			return
		}
		if idx := findTrackIndex(q.orig, cur.ID); idx >= 0 {
			q.activeIdx = idx
			return
		}
		if len(q.orig) > 0 {
			q.activeIdx = 0
		} else {
			q.activeIdx = -1
		}
	}
}

// Step advances or rewinds along the active sequence cleanly.
// On natural track completion (autoEnded):
//   - "single" stays on activeIdx;
//   - "list" (顺序播放) stops at queue boundaries and returns (-1, false);
//   - "loop" (列表循环) and "shuffle" (随机播放) wrap around cleanly.
func (q *playbackQueue) Step(delta int, autoEnded bool, mode string) (int, bool) {
	act := q.Active(mode)
	n := len(act)
	if n == 0 {
		return -1, false
	}
	if autoEnded && mode == "single" {
		if q.activeIdx < 0 || q.activeIdx >= n {
			q.activeIdx = 0
		}
		return q.activeIdx, true
	}
	cur := q.activeIdx
	if autoEnded && mode == "list" {
		if cur < 0 || cur >= n {
			return -1, false
		}
		next := cur + delta
		if next < 0 || next >= n {
			return -1, false
		}
		q.activeIdx = next
		return next, true
	}
	if cur < 0 || cur >= n {
		cur = 0
		if delta > 0 {
			cur = -1
		}
	}
	next := (cur + delta) % n
	if next < 0 {
		next += n
	}
	q.activeIdx = next
	return next, true
}

// PlayNext inserts tr immediately after the currently playing track without altering
// the relative order of the remaining queued (including shuffled) tracks.
func (q *playbackQueue) PlayNext(tr protocol.Track, mode string) (needPlay bool, idx int) {
	act := q.Active(mode)
	if len(act) == 0 {
		q.orig = []protocol.Track{tr}
		if mode == "shuffle" {
			q.shuffled = []protocol.Track{tr}
		} else {
			q.shuffled = nil
		}
		q.activeIdx = 0
		return true, 0
	}

	cur := q.activeIdx
	if cur < 0 || cur >= len(act) {
		cur = -1
	}

	nextAct := make([]protocol.Track, 0, len(act)+1)
	newCur := -1
	if cur >= 0 {
		if act[cur].ID == tr.ID {
			nextAct = append(nextAct, act[:cur+1]...)
			newCur = cur
		} else {
			for i := 0; i < cur; i++ {
				if act[i].ID == tr.ID {
					continue
				}
				nextAct = append(nextAct, act[i])
			}
			newCur = len(nextAct)
			nextAct = append(nextAct, act[cur])
		}
	}
	insertAt := len(nextAct)
	nextAct = append(nextAct, tr)
	for i := cur + 1; i < len(act); i++ {
		if act[i].ID == tr.ID {
			continue
		}
		nextAct = append(nextAct, act[i])
	}

	if newCur >= 0 {
		q.activeIdx = newCur
	}
	if mode == "shuffle" {
		q.shuffled = nextAct
		if findTrackIndex(q.orig, tr.ID) < 0 {
			q.orig = append(q.orig, tr)
		}
	} else {
		q.orig = nextAct
		q.shuffled = nil
	}
	return false, insertAt
}

// ResolveOrigIndex returns the active queue index corresponding to origIdx in the original list.
func (q *playbackQueue) ResolveOrigIndex(origIdx int, mode string) (int, bool) {
	if origIdx < 0 || origIdx >= len(q.orig) {
		return -1, false
	}
	if mode != "shuffle" {
		return origIdx, true
	}
	target := q.orig[origIdx]
	if idx := findTrackIndex(q.shuffled, target.ID); idx >= 0 {
		return idx, true
	}
	// If missing from shuffled slice (e.g. manually removed), insert next cleanly.
	insertAt := q.activeIdx + 1
	if insertAt < 0 || insertAt > len(q.shuffled) {
		insertAt = len(q.shuffled)
	}
	next := make([]protocol.Track, 0, len(q.shuffled)+1)
	next = append(next, q.shuffled[:insertAt]...)
	next = append(next, target)
	next = append(next, q.shuffled[insertAt:]...)
	q.shuffled = next
	return insertAt, true
}

func (q *playbackQueue) removeFromOrig(target protocol.Track) {
	rmIdx := -1
	for i := range q.orig {
		if protocol.TrackEqual(q.orig[i], target) {
			rmIdx = i
			break
		}
	}
	if rmIdx < 0 {
		rmIdx = findTrackIndex(q.orig, target.ID)
	}
	if rmIdx < 0 {
		return
	}
	nextOrig := make([]protocol.Track, 0, len(q.orig)-1)
	nextOrig = append(nextOrig, q.orig[:rmIdx]...)
	nextOrig = append(nextOrig, q.orig[rmIdx+1:]...)
	q.orig = nextOrig
}

// RemoveActiveIndex removes an entry from the active queue and adjusts activeIdx.
func (q *playbackQueue) RemoveActiveIndex(idx int, mode string) (wasCurrent bool, nextIdx int, empty bool) {
	act := q.Active(mode)
	if idx < 0 || idx >= len(act) {
		return false, q.activeIdx, len(act) == 0
	}
	removed := act[idx]
	nextAct := make([]protocol.Track, 0, len(act)-1)
	nextAct = append(nextAct, act[:idx]...)
	nextAct = append(nextAct, act[idx+1:]...)

	if mode == "shuffle" {
		q.shuffled = nextAct
		q.removeFromOrig(removed)
	} else {
		q.orig = nextAct
		q.shuffled = nil
	}

	if len(nextAct) == 0 {
		q.orig = nil
		q.shuffled = nil
		q.activeIdx = -1
		return true, -1, true
	}
	if idx == q.activeIdx {
		ni := idx
		if ni >= len(nextAct) {
			ni = 0
		}
		q.activeIdx = ni
		return true, ni, false
	}
	if idx < q.activeIdx {
		q.activeIdx--
	}
	return false, q.activeIdx, false
}

// Clear empties both queues and resets activeIdx.
func (q *playbackQueue) Clear() {
	q.orig = nil
	q.shuffled = nil
	q.activeIdx = -1
}

// PeekNext returns the next track in playback order without advancing activeIdx.
func (q *playbackQueue) PeekNext(mode string) (protocol.Track, bool) {
	act := q.Active(mode)
	n := len(act)
	cur := q.activeIdx
	if n == 0 || cur < 0 || cur >= n || mode == "single" {
		return protocol.Track{}, false
	}
	var next int
	if mode == "list" {
		if cur+1 >= n {
			return protocol.Track{}, false
		}
		next = cur + 1
	} else {
		if n <= 1 {
			return protocol.Track{}, false
		}
		next = (cur + 1) % n
	}
	if act[next].ID <= 0 || act[next].ID == act[cur].ID {
		return protocol.Track{}, false
	}
	return act[next], true
}

// UpdateLikes updates Liked flags across both original and shuffled slices.
func (q *playbackQueue) UpdateLikes(isLiked func(int64) bool) {
	for i := range q.orig {
		q.orig[i].Liked = isLiked(q.orig[i].ID)
	}
	for i := range q.shuffled {
		q.shuffled[i].Liked = isLiked(q.shuffled[i].ID)
	}
}
