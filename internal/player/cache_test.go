package player

import (
	"bytes"
	"os"
	"path/filepath"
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
