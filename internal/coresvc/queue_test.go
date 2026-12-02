package coresvc

import (
	"testing"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func makeTracks(names ...string) []protocol.Track {
	out := make([]protocol.Track, len(names))
	for i, n := range names {
		out[i] = protocol.Track{ID: int64(i + 1), Name: n}
	}
	return out
}

func trackNames(list []protocol.Track) string {
	var b []byte
	for _, tr := range list {
		b = append(b, tr.Name...)
	}
	return string(b)
}

func TestQueueRandomPlaylistStartAndPrevNextConsistency(t *testing.T) {
	orig := makeTracks("a", "b", "c", "d", "e", "f")
	var q playbackQueue

	firstPicked := make(map[int64]bool)
	for run := 0; run < 24; run++ {
		idx := q.Set(orig, -1, true, "shuffle")
		if idx != 0 {
			t.Fatalf("random start must start at index 0 of shuffle queue, got %d", idx)
		}
		cur, _ := q.Current("shuffle")
		firstPicked[cur.ID] = true
	}
	if len(firstPicked) < 2 {
		t.Fatalf("expected multiple distinct random first tracks across 24 shuffles, got %v", firstPicked)
	}

	// Verify next/prev walks cleanly in exact reversible order within the active shuffled list.
	seq := cloneTracks(q.Active("shuffle"))
	if len(seq) != len(orig) {
		t.Fatalf("shuffled len = %d, want %d", len(seq), len(orig))
	}
	for i := 0; i < len(seq); i++ {
		if q.activeIdx != i {
			t.Fatalf("step %d: activeIdx=%d", i, q.activeIdx)
		}
		if cur, _ := q.Current("shuffle"); cur.ID != seq[i].ID {
			t.Fatalf("step %d: cur=%s, want %s", i, cur.Name, seq[i].Name)
		}
		q.Step(1, false, "shuffle")
	}
	// After full wrap back to 0, step backwards and verify reverse exactness.
	if q.activeIdx != 0 {
		t.Fatalf("expected wrap back to 0, got %d", q.activeIdx)
	}
	for i := len(seq) - 1; i >= 0; i-- {
		nextIdx, ok := q.Step(-1, false, "shuffle")
		if !ok || nextIdx != i {
			t.Fatalf("prev step want %d, got %d", i, nextIdx)
		}
		if cur, _ := q.Current("shuffle"); cur.ID != seq[i].ID {
			t.Fatalf("prev cur = %s, want %s", cur.Name, seq[i].Name)
		}
	}
}

func TestQueueSpecificRowClickAnchoredFirstInShuffle(t *testing.T) {
	orig := makeTracks("a", "b", "c", "d", "e", "f")
	var q playbackQueue
	idx := q.Set(orig, 2, false, "shuffle") // click "c"
	if idx != 0 {
		t.Fatalf("expected clicked track anchored at index 0, got %d", idx)
	}
	cur, _ := q.Current("shuffle")
	if cur.Name != "c" {
		t.Fatalf("expected current = c, got %s", cur.Name)
	}
	if origIdx := q.OrigIndexFor(cur, "shuffle"); origIdx != 2 {
		t.Fatalf("OrigIndexFor(c) = %d, want 2", origIdx)
	}
}

func TestQueuePlayNextShuffleOrderExactCEFBAD(t *testing.T) {
	orig := makeTracks("a", "b", "c", "d", "e", "f")
	// Construct exact cbadef order as specified by user.
	shuffled := []protocol.Track{orig[2], orig[1], orig[0], orig[3], orig[4], orig[5]}

	var q playbackQueue
	q.LoadPersisted(orig, shuffled, 0, "shuffle")

	// Playing c (index 0); click f then e for "下一首播放".
	if needPlay, idx := q.PlayNext(orig[5], "shuffle"); needPlay || idx != 1 {
		t.Fatalf("first PlayNext(f) = (%v, %d), want (false, 1)", needPlay, idx)
	}
	if needPlay, idx := q.PlayNext(orig[4], "shuffle"); needPlay || idx != 1 {
		t.Fatalf("second PlayNext(e) = (%v, %d), want (false, 1)", needPlay, idx)
	}

	gotShuffle := trackNames(q.Active("shuffle"))
	if gotShuffle != "cefbad" {
		t.Fatalf("shuffled queue = %q, want %q", gotShuffle, "cefbad")
	}
	gotOrig := trackNames(q.Orig())
	if gotOrig != "abcdef" {
		t.Fatalf("orig queue mutated: got %q, want %q", gotOrig, "abcdef")
	}

	// Next -> e -> f -> b -> a -> d cleanly!
	var played []byte
	cur, _ := q.Current("shuffle")
	played = append(played, cur.Name...)
	for i := 0; i < 5; i++ {
		q.Step(1, false, "shuffle")
		c, _ := q.Current("shuffle")
		played = append(played, c.Name...)
	}
	if string(played) != "cefbad" {
		t.Fatalf("playback sequence = %q, want %q", string(played), "cefbad")
	}
}

func TestQueuePlayNextExternalAndEmpty(t *testing.T) {
	var q playbackQueue
	ext := protocol.Track{ID: 99, Name: "x"}

	if needPlay, idx := q.PlayNext(ext, "shuffle"); !needPlay || idx != 0 {
		t.Fatalf("empty queue PlayNext = (%v, %d), want (true, 0)", needPlay, idx)
	}
	if got := trackNames(q.Active("shuffle")); got != "x" {
		t.Fatalf("active after empty PlayNext = %q, want x", got)
	}

	orig := makeTracks("a", "b", "c")
	q.Set(orig, 1, false, "list") // playing b
	if needPlay, idx := q.PlayNext(ext, "list"); needPlay || idx != 2 {
		t.Fatalf("list PlayNext(x) = (%v, %d), want (false, 2)", needPlay, idx)
	}
	if got := trackNames(q.Active("list")); got != "abxc" {
		t.Fatalf("list after PlayNext(x) = %q, want abxc", got)
	}
}

func TestQueueModeSwitchingAndResolveOrigIndex(t *testing.T) {
	orig := makeTracks("a", "b", "c", "d")
	var q playbackQueue
	q.Set(orig, 2, false, "list") // c at index 2

	q.SwitchMode("list", "shuffle")
	cur, idx := q.Current("shuffle")
	if idx != 0 || cur == nil || cur.Name != "c" {
		t.Fatalf("SwitchMode to shuffle should anchor c at 0, got idx=%d cur=%v", idx, cur)
	}

	// Single repeat keeps same track on autoEnded, advances on manual step.
	if ni, ok := q.Step(1, true, "single"); !ok || ni != 0 {
		t.Fatalf("single autoEnded step = (%d, %v), want (0, true)", ni, ok)
	}
	if ni, ok := q.Step(1, false, "single"); !ok || ni != 1 {
		t.Fatalf("single manual step = (%d, %v), want (1, true)", ni, ok)
	}

	// Switching back to list anchors back in origQueue.
	curBefore, _ := q.Current("shuffle")
	q.SwitchMode("shuffle", "list")
	curAfter, listIdx := q.Current("list")
	if curAfter == nil || curAfter.ID != curBefore.ID {
		t.Fatalf("SwitchMode back to list changed current track: %v vs %v", curAfter, curBefore)
	}
	if listIdx < 0 || listIdx >= len(orig) {
		t.Fatalf("invalid listIdx %d", listIdx)
	}

	// Switch back to shuffle and test ResolveOrigIndex.
	q.SwitchMode("list", "shuffle")
	resolved, ok := q.ResolveOrigIndex(0, "shuffle")
	if !ok || q.Active("shuffle")[resolved].Name != "a" {
		t.Fatalf("ResolveOrigIndex(0) resolved to %d (%v), want 'a'", resolved, ok)
	}
}

func TestQueueRemoveActiveIndexInShuffleUpdatesOrigAndPersistedOrder(t *testing.T) {
	orig := makeTracks("a", "b", "c", "d")
	shuffled := []protocol.Track{orig[2], orig[0], orig[3], orig[1]} // c, a, d, b

	var q playbackQueue
	q.LoadPersisted(orig, shuffled, 0, "list")
	if got := trackNames(q.Active("list")); got != "abcd" {
		t.Fatalf("list mode Active = %q, want abcd", got)
	}
	if got := trackNames(q.Shuffled()); got != "cadb" {
		t.Fatalf("list mode Shuffled = %q, want cadb", got)
	}

	// Switch to shuffle, remove 'a' at active index 1 (currently playing 'c' at 0).
	q.LoadPersisted(orig, shuffled, 0, "shuffle")
	wasCur, nextIdx, empty := q.RemoveActiveIndex(1, "shuffle")
	if wasCur || nextIdx != 0 || empty {
		t.Fatalf("RemoveActiveIndex(1) = (%v, %d, %v), want (false, 0, false)", wasCur, nextIdx, empty)
	}
	if got := trackNames(q.Active("shuffle")); got != "cdb" {
		t.Fatalf("shuffled after remove = %q, want cdb", got)
	}
	if got := trackNames(q.Orig()); got != "bcd" {
		t.Fatalf("orig after remove in shuffle = %q, want bcd", got)
	}
	cur, _ := q.Current("shuffle")
	if origIdx := q.OrigIndexFor(cur, "shuffle"); origIdx != 1 {
		t.Fatalf("OrigIndexFor(c) after removing 'a' = %d, want 1", origIdx)
	}

	// Remove active index 0 ('c') -> advances to 'd' (now index 0 in shuffle, index 1 in orig 'bd').
	wasCur, nextIdx, empty = q.RemoveActiveIndex(0, "shuffle")
	if !wasCur || nextIdx != 0 || empty {
		t.Fatalf("RemoveActiveIndex(0) = (%v, %d, %v), want (true, 0, false)", wasCur, nextIdx, empty)
	}
	if got := trackNames(q.Orig()); got != "bd" {
		t.Fatalf("orig after removing c = %q, want bd", got)
	}
	cur, _ = q.Current("shuffle")
	if cur.Name != "d" || q.OrigIndexFor(cur, "shuffle") != 1 {
		t.Fatalf("current=%v origIdx=%d, want d at origIdx 1", cur, q.OrigIndexFor(cur, "shuffle"))
	}
}

func TestQueueListStopsAtTailWhileLoopWrapsAndPlayNextDedupsWrapped(t *testing.T) {
	tracks := makeTracks("a", "b", "c", "d")
	var q playbackQueue

	// Sequential "list" mode stops on autoEnded at last track, wraps only on manual step.
	q.Set(tracks, len(tracks)-1, false, "list")
	if ni, ok := q.Step(1, true, "list"); ok || ni != -1 {
		t.Fatalf("list autoEnded at last = (%d, %v), want (-1, false)", ni, ok)
	}
	if ni, ok := q.Step(-1, true, "list"); !ok || ni != 2 {
		t.Fatalf("list reverse step = (%d, %v), want (2, true)", ni, ok)
	}
	q.Set(tracks, len(tracks)-1, false, "list")
	if ni, ok := q.Step(1, false, "list"); !ok || ni != 0 {
		t.Fatalf("list manual step at last = (%d, %v), want (0, true)", ni, ok)
	}

	// Circular "loop" mode wraps smoothly to index 0 on autoEnded.
	q.Set(tracks, len(tracks)-1, false, "loop")
	if ni, ok := q.Step(1, true, "loop"); !ok || ni != 0 {
		t.Fatalf("loop autoEnded at last = (%d, %v), want (0, true)", ni, ok)
	}

	// PlayNext on an already-played wrapped track (index < activeIdx) moves it right after current without duplicating.
	q.Set(tracks, 2, false, "loop") // activeIdx=2 ("c")
	needPlay, idx := q.PlayNext(tracks[0], "loop")
	if needPlay || idx != 2 {
		t.Fatalf("PlayNext(wrapped 'a') = (%v, %d), want (false, 2)", needPlay, idx)
	}
	if got := trackNames(q.Active("loop")); got != "bcad" {
		t.Fatalf("loop queue after moving wrapped 'a' = %q, want bcad", got)
	}
	cur, active := q.Current("loop")
	if cur == nil || cur.Name != "c" || active != 1 {
		t.Fatalf("active track shifted unexpectedly: cur=%v active=%d", cur, active)
	}
}

func TestQueuePeekNextModes(t *testing.T) {
	tracks := makeTracks("a", "b", "c", "d")
	var q playbackQueue

	// Empty queue returns false.
	if _, ok := q.PeekNext("loop"); ok {
		t.Fatal("expected PeekNext on empty queue to be false")
	}

	// Single track queue returns false in all modes.
	q.Set(tracks[:1], 0, false, "loop")
	for _, m := range []string{"loop", "list", "single", "shuffle"} {
		if _, ok := q.PeekNext(m); ok {
			t.Fatalf("expected PeekNext on single-track queue (%s) to be false", m)
		}
	}

	// "loop": wraps around cleanly without mutating activeIdx.
	q.Set(tracks, 3, false, "loop")
	if next, ok := q.PeekNext("loop"); !ok || next.ID != tracks[0].ID {
		t.Fatalf("PeekNext(loop at tail) = (%+v, %v), want %q", next, ok, tracks[0].Name)
	}
	if q.ActiveIndex("loop") != 3 {
		t.Fatalf("PeekNext must not mutate activeIdx: got %d, want 3", q.ActiveIndex("loop"))
	}

	// "list": returns next before tail, false at tail.
	q.Set(tracks, 2, false, "list")
	if next, ok := q.PeekNext("list"); !ok || next.ID != tracks[3].ID {
		t.Fatalf("PeekNext(list at 2) = (%+v, %v), want %q", next, ok, tracks[3].Name)
	}
	q.Set(tracks, 3, false, "list")
	if _, ok := q.PeekNext("list"); ok {
		t.Fatal("expected PeekNext(list at tail) to be false")
	}

	// "single": always false (replays current track, already cached/playing).
	q.Set(tracks, 1, false, "single")
	if _, ok := q.PeekNext("single"); ok {
		t.Fatal("expected PeekNext(single) to be false")
	}

	// "shuffle": returns next entry in shuffled slice.
	q.Set(tracks, 0, false, "shuffle")
	shuf := q.Active("shuffle")
	if next, ok := q.PeekNext("shuffle"); !ok || next.ID != shuf[1].ID {
		t.Fatalf("PeekNext(shuffle at 0) = (%+v, %v), want %+v", next, ok, shuf[1])
	}
}
