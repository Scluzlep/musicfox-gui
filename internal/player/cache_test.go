package player

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAudioCacheLifecycleAndLRU(t *testing.T) {
	dir := t.TempDir()
	var changedCount atomic.Int32
	c := NewAudioCache(dir, 1, func() {
		changedCount.Add(1)
	})

	// Non-managed user file in the same directory must never be touched.
	userFile := filepath.Join(dir, "personal_song.mp3")
	if err := os.WriteFile(userFile, bytes.Repeat([]byte("u"), 1024*1024), 0o644); err != nil {
		t.Fatal(err)
	}

	// Commit track 1 (~700 KB) -> fits under 1 MB limit.
	payload700K := bytes.Repeat([]byte("a"), 700*1024)
	f1, d1, s1, err := c.PrepareTemp(101, "lossless")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f1.Write(payload700K); err != nil {
		t.Fatal(err)
	}
	_ = f1.Close()
	p1 := filepath.Join(d1, s1+".flac")
	c.CommitTemp(f1.Name(), d1, p1)

	// Make track 1 older so LRU reliably evicts it next.
	oldT := time.Now().Add(-10 * time.Minute)
	_ = os.Chtimes(p1, oldT, oldT)

	if got, ok := c.Lookup(101, "lossless"); !ok || got != p1 {
		t.Fatalf("Lookup(101) = (%q, %v), want (%q, true)", got, ok, p1)
	}
	if st := c.Stats(); st.Files != 1 || st.UsedBytes != int64(len(payload700K)) {
		t.Fatalf("Stats after track 1 = %+v", st)
	}

	// Re-set old mtime because Lookup touches mtime.
	_ = os.Chtimes(p1, oldT, oldT)

	// Commit track 2 (~700 KB) -> total 1.4 MB > 1 MB => track 1 evicted!
	f2, d2, s2, err := c.PrepareTemp(202, "jymaster")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f2.Write(payload700K); err != nil {
		t.Fatal(err)
	}
	_ = f2.Close()
	p2 := filepath.Join(d2, s2+".flac")
	c.CommitTemp(f2.Name(), d2, p2)

	if _, ok := c.Lookup(101, "lossless"); ok {
		t.Fatalf("expected track 101 to be evicted by LRU")
	}
	if _, ok := c.Lookup(202, "jymaster"); !ok {
		t.Fatalf("expected track 202 to stay in cache")
	}
	if _, err := os.Stat(userFile); err != nil {
		t.Fatalf("personal user file was touched: %v", err)
	}

	// Active handle protection during Clear.
	c.AcquireActive(p2)
	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p2); err != nil {
		t.Fatalf("active cache file should survive Clear: %v", err)
	}
	c.ReleaseActive(p2)

	// Clear now removes p2 while keeping userFile intact.
	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}
	if st := c.Stats(); st.Files != 0 || st.UsedBytes != 0 {
		t.Fatalf("expected empty cache stats after Clear, got %+v", st)
	}
	if _, err := os.Stat(userFile); err != nil {
		t.Fatalf("personal user file deleted by Clear: %v", err)
	}

	// Configure with invalid path (regular file) fails without overwriting dir.
	badPath := filepath.Join(dir, "not_a_dir.txt")
	if err := os.WriteFile(badPath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.Configure(badPath, 512); err == nil {
		t.Fatalf("expected error configuring cache dir on regular file")
	}
	if st := c.Stats(); st.Dir != filepath.Clean(dir) || st.MaxMB != 1 {
		t.Fatalf("failed Configure mutated state: %+v", st)
	}

	// Disabled cache (maxMB == 0) prevents hits and commits.
	if err := c.Configure(dir, 0); err != nil {
		t.Fatal(err)
	}
	if f3, d3, s3, err := c.PrepareTemp(303, "exhigh"); err != nil {
		t.Fatal(err)
	} else {
		_ = f3.Close()
		_ = os.Remove(f3.Name())
		if d3 != "" || s3 != "" {
			t.Fatalf("expected OS temp without cache target when maxMB==0, got dir=%q stem=%q", d3, s3)
		}
	}
	if changedCount.Load() == 0 {
		t.Fatalf("expected onChanged callback to fire")
	}
}

func TestAudioCacheActiveSetCaseNormalizationAndCommitTempProtection(t *testing.T) {
	dir := t.TempDir()
	c := NewAudioCache(dir, 10, nil)

	f1, d1, s1, err := c.PrepareTemp(777, "exhigh")
	if err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("m"), 8192)
	if _, err := f1.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = f1.Close()
	targetPath := filepath.Join(d1, s1+".mp3")
	c.CommitTemp(f1.Name(), d1, targetPath)

	// Acquire active using mixed case and dirty path separators.
	upperDirty := strings.ToUpper(targetPath) + string(filepath.Separator) + "."
	c.AcquireActive(upperDirty)

	// Clear and Invalidate must respect active hold regardless of case.
	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}
	c.Invalidate(strings.ToLower(targetPath))
	if _, err := os.Stat(targetPath); err != nil {
		t.Fatalf("expected active file to remain protected across case variants: %v", err)
	}

	// CommitTemp to an active target path must remove temp without touching open target.
	f2, d2, s2, err := c.PrepareTemp(777, "exhigh")
	if err != nil {
		t.Fatal(err)
	}
	tmp2 := f2.Name()
	newPayload := bytes.Repeat([]byte("n"), 16384)
	if _, err := f2.Write(newPayload); err != nil {
		t.Fatal(err)
	}
	_ = f2.Close()

	c.CommitTemp(tmp2, d2, strings.ToUpper(filepath.Join(d2, s2+".mp3")))
	if _, err := os.Stat(tmp2); !os.IsNotExist(err) {
		t.Fatalf("expected temp file %q to be removed when target is active, err=%v", tmp2, err)
	}
	gotData, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotData, payload) {
		t.Fatalf("active target file was modified during CommitTemp (len=%d, want=%d)", len(gotData), len(payload))
	}

	c.ReleaseActive(upperDirty)
	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(targetPath); !os.IsNotExist(err) {
		t.Fatalf("expected released target file to be cleared, err=%v", err)
	}
}

func TestAudioCacheRememberAndLookupResolvedTier(t *testing.T) {
	dir := t.TempDir()
	c := NewAudioCache(dir, 32, nil)
	if !c.Enabled() {
		t.Fatal("expected Enabled() == true for non-zero cache")
	}

	f, d, stem, err := c.PrepareTemp(5003, "exhigh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(bytes.Repeat([]byte("a"), 8192)); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	target := filepath.Join(d, stem+".flac")
	c.CommitTemp(f.Name(), d, target)

	c.RememberTier(5003, "jymaster", "exhigh")

	// Exact Lookup must remain strict for requested quality.
	if _, ok := c.Lookup(5003, "jymaster"); ok {
		t.Fatal("expected exact Lookup(5003, jymaster) to remain false")
	}
	// LookupResolved resolves the downgraded tier to cached file without API round-trip.
	got, ok := c.LookupResolved(5003, "jymaster")
	if !ok || got != target {
		t.Fatalf("LookupResolved(5003, jymaster) = (%q, %v), want (%q, true)", got, ok, target)
	}

	// Invalidating target must clear matching fallback tier entry.
	c.Invalidate(target)
	if _, ok := c.LookupResolved(5003, "jymaster"); ok {
		t.Fatal("expected LookupResolved to return false after Invalidate")
	}

	// Re-add and verify Clear clears resolvedTiers too.
	c.RememberTier(5003, "jymaster", "exhigh")
	f2, d2, stem2, err := c.PrepareTemp(5003, "exhigh")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f2.Write(bytes.Repeat([]byte("b"), 8192))
	_ = f2.Close()
	target2 := filepath.Join(d2, stem2+".flac")
	c.CommitTemp(f2.Name(), d2, target2)
	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.LookupResolved(5003, "jymaster"); ok {
		t.Fatal("expected Clear to reset resolvedTiers")
	}
}

func TestAudioCacheLoudnessPersistenceAndConcurrency(t *testing.T) {
	dir := t.TempDir()
	c := NewAudioCache(dir, 64, nil)

	if _, ok := c.GetLoudness(1001); ok {
		t.Fatal("expected GetLoudness miss on empty cache")
	}
	c.SaveLoudness(0, -5.0, 0.9) // invalid trackID ignored
	c.SaveLoudness(1001, math.NaN(), 0.9)
	if _, ok := c.GetLoudness(1001); ok {
		t.Fatal("expected NaN SaveLoudness to be ignored")
	}

	c.SaveLoudness(1001, -6.25, 0.93)
	c.SaveLoudness(2002, 2.5, 0.61)

	info, ok := c.GetLoudness(1001)
	if !ok || math.Abs(info.GainDB-(-6.25)) > 1e-9 || math.Abs(info.Peak-0.93) > 1e-9 {
		t.Fatalf("GetLoudness(1001) = (%+v, %v)", info, ok)
	}

	// loudness.json must persist across AudioCache instances without affecting audio Stats().
	loudPath := filepath.Join(dir, "loudness.json")
	if _, err := os.Stat(loudPath); err != nil {
		t.Fatalf("expected loudness.json on disk: %v", err)
	}
	if st := c.Stats(); st.Files != 0 || st.UsedBytes != 0 {
		t.Fatalf("loudness.json should not be counted in audio cache stats: %+v", st)
	}

	cReload := NewAudioCache(dir, 64, nil)
	got1, ok1 := cReload.GetLoudness(1001)
	got2, ok2 := cReload.GetLoudness(2002)
	if !ok1 || !ok2 || got1.GainDB != -6.25 || got1.Peak != 0.93 || got2.GainDB != 2.5 || got2.Peak != 0.61 {
		t.Fatalf("reloaded loudness mismatch: (%+v, %v) (%+v, %v)", got1, ok1, got2, ok2)
	}

	// Concurrent SaveLoudness + GetLoudness must be race-free and retain all keys.
	var wg sync.WaitGroup
	for i := int64(1); i <= 20; i++ {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			cReload.SaveLoudness(3000+id, -float64(id)*0.25, 0.85)
			_, _ = cReload.GetLoudness(3000 + id)
		}(i)
	}
	wg.Wait()

	cReload2 := NewAudioCache(dir, 64, nil)
	for i := int64(1); i <= 20; i++ {
		g, ok := cReload2.GetLoudness(3000 + i)
		if !ok || math.Abs(g.GainDB-(-float64(i)*0.25)) > 1e-9 {
			t.Fatalf("concurrent persisted key %d mismatch: (%+v, %v)", 3000+i, g, ok)
		}
	}

	// Clear removes loudness.json and clears in-memory loudness map.
	if err := cReload2.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, ok := cReload2.GetLoudness(1001); ok {
		t.Fatal("expected Clear to remove in-memory loudness")
	}
	if _, err := os.Stat(loudPath); !os.IsNotExist(err) {
		t.Fatalf("expected Clear to remove loudness.json, err=%v", err)
	}
}
