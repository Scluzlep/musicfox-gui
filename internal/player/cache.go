package player

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

var cachedAudioExts = []string{".flac", ".mp3", ".ogg", ".wav", ".m4a", ".aac", ".wma", ".opus", ".ape"}

const (
	resolvedTierTTL        = 30 * time.Minute
	maxResolvedTierEntries = 4096
)

type resolvedTierEntry struct {
	actual string
	at     time.Time
}

// LoudnessInfo stores per-track loudness normalization metadata persisted in loudness.json.
type LoudnessInfo struct {
	GainDB float64 `json:"gain_db"`
	Peak   float64 `json:"peak"`
}

// CacheStats describes the configured audio disk cache directory and usage.
type CacheStats struct {
	Dir       string
	MaxMB     int64
	UsedBytes int64
	Files     int
}

// AudioCache manages persistent per-track audio files with LRU size eviction.
type AudioCache struct {
	mu              sync.Mutex
	loudnessWriteMu sync.Mutex
	dir             string
	maxMB           int64
	usedBytes       int64
	fileCount       int
	activeSet       map[string]int
	resolvedTiers   map[string]resolvedTierEntry
	loudness        map[int64]LoudnessInfo
	onChanged       func()
}

// NewAudioCache constructs an AudioCache and performs an initial directory scan.
func NewAudioCache(dir string, maxMB int64, onChanged func()) *AudioCache {
	c := &AudioCache{
		dir:           cleanCacheDir(dir),
		maxMB:         maxMB,
		activeSet:     make(map[string]int),
		resolvedTiers: make(map[string]resolvedTierEntry),
		loudness:      make(map[int64]LoudnessInfo),
		onChanged:     onChanged,
	}
	if c.maxMB < -1 {
		c.maxMB = 2048
	}
	if c.dir != "" && c.maxMB != 0 {
		c.loudness = loadLoudnessFile(c.dir)
	}
	c.Scan(true)
	return c
}

func loadLoudnessFile(dir string) map[int64]LoudnessInfo {
	m := make(map[int64]LoudnessInfo)
	if dir == "" {
		return m
	}
	var loaded map[int64]LoudnessInfo
	if err := config.ReadJSON(filepath.Join(dir, "loudness.json"), &loaded); err == nil && loaded != nil {
		for id, info := range loaded {
			if id > 0 &&
				!math.IsNaN(info.GainDB) && !math.IsInf(info.GainDB, 0) &&
				!math.IsNaN(info.Peak) && !math.IsInf(info.Peak, 0) {
				if info.Peak < 0 {
					info.Peak = 0
				}
				m[id] = info
			}
		}
	}
	return m
}

func cleanCacheDir(dir string) string {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return ""
	}
	return filepath.Clean(trimmed)
}

func sanitizeQuality(q string) string {
	q = strings.ToLower(strings.TrimSpace(q))
	var b strings.Builder
	for i := 0; i < len(q); i++ {
		ch := q[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			b.WriteByte(ch)
		}
	}
	if b.Len() == 0 {
		return "std"
	}
	return b.String()
}

func cacheStem(trackID int64, quality string) string {
	return fmt.Sprintf("mf_%d_%s", trackID, sanitizeQuality(quality))
}

func isManagedAudioFile(name string) bool {
	if !strings.HasPrefix(name, "mf_") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(name))
	for _, allowed := range cachedAudioExts {
		if ext == allowed {
			return true
		}
	}
	return false
}

// Configure validates dir writability, updates cache settings, and enforces maxMB.
func (c *AudioCache) Configure(dir string, maxMB int64) error {
	cleanDir := cleanCacheDir(dir)
	if maxMB < -1 {
		maxMB = 2048
	}
	if cleanDir != "" {
		if err := os.MkdirAll(cleanDir, 0o755); err != nil {
			return err
		}
		probe, err := os.CreateTemp(cleanDir, ".mf_probe_*.tmp")
		if err != nil {
			return err
		}
		probeName := probe.Name()
		_ = probe.Close()
		_ = os.Remove(probeName)
	}

	var diskLoudness map[int64]LoudnessInfo
	if cleanDir != "" && maxMB != 0 {
		diskLoudness = loadLoudnessFile(cleanDir)
	}

	c.loudnessWriteMu.Lock()
	c.mu.Lock()
	dirChanged := c.dir != cleanDir
	wasDisabled := c.maxMB == 0
	if dirChanged || maxMB == 0 {
		clear(c.resolvedTiers)
	}
	if dirChanged {
		if diskLoudness != nil {
			c.loudness = diskLoudness
		} else {
			c.loudness = make(map[int64]LoudnessInfo)
		}
	} else if maxMB == 0 {
		clear(c.loudness)
	} else if wasDisabled && diskLoudness != nil {
		for id, info := range diskLoudness {
			if _, exists := c.loudness[id]; !exists {
				c.loudness[id] = info
			}
		}
	}
	c.dir = cleanDir
	c.maxMB = maxMB
	c.scanAndEnforceLocked(true)
	cb := c.onChanged
	c.mu.Unlock()
	c.loudnessWriteMu.Unlock()

	if cb != nil {
		cb()
	}
	return nil
}

// Enabled reports whether persistent disk caching is active.
func (c *AudioCache) Enabled() bool {
	c.mu.Lock()
	enabled := c.dir != "" && c.maxMB != 0
	c.mu.Unlock()
	return enabled
}

// Stats returns a snapshot of the cache directory, configured limit, and current usage.
func (c *AudioCache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return CacheStats{
		Dir:       c.dir,
		MaxMB:     c.maxMB,
		UsedBytes: c.usedBytes,
		Files:     c.fileCount,
	}
}

// Scan refreshes cached file count/size and optionally removes stale temporary files.
func (c *AudioCache) Scan(cleanTemps bool) {
	c.mu.Lock()
	c.scanAndEnforceLocked(cleanTemps)
	c.mu.Unlock()
}

// Lookup returns an existing valid cache file for (trackID, quality) and updates its access mtime.
func (c *AudioCache) Lookup(trackID int64, quality string) (string, bool) {
	if trackID <= 0 {
		return "", false
	}
	c.mu.Lock()
	dir := c.dir
	maxMB := c.maxMB
	c.mu.Unlock()
	if dir == "" || maxMB == 0 {
		return "", false
	}

	stem := cacheStem(trackID, quality)
	for _, ext := range cachedAudioExts {
		candidate := filepath.Join(dir, stem+ext)
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() && info.Size() > 4096 {
			now := time.Now()
			_ = os.Chtimes(candidate, now, now)
			return candidate, true
		}
	}
	return "", false
}

// RememberTier records that requestedQuality resolved to actualQuality for trackID so
// subsequent lookups can skip redundant API resolution when NetEase falls back tiers.
func (c *AudioCache) RememberTier(trackID int64, requestedQuality, actualQuality string) {
	if trackID <= 0 || strings.TrimSpace(requestedQuality) == "" || strings.TrimSpace(actualQuality) == "" {
		return
	}
	req := sanitizeQuality(requestedQuality)
	act := sanitizeQuality(actualQuality)
	if req == act {
		return
	}
	key := fmt.Sprintf("%d|%s", trackID, req)
	c.mu.Lock()
	if c.resolvedTiers == nil {
		c.resolvedTiers = make(map[string]resolvedTierEntry)
	}
	if len(c.resolvedTiers) >= maxResolvedTierEntries {
		clear(c.resolvedTiers)
	}
	c.resolvedTiers[key] = resolvedTierEntry{actual: act, at: time.Now()}
	c.mu.Unlock()
}

// LookupResolved looks up cached audio via a previously remembered fallback tier mapping.
// Unlike Lookup, LookupResolved checks whether requestedQuality was previously downgraded.
func (c *AudioCache) LookupResolved(trackID int64, requestedQuality string) (string, bool) {
	if trackID <= 0 || strings.TrimSpace(requestedQuality) == "" {
		return "", false
	}
	key := fmt.Sprintf("%d|%s", trackID, sanitizeQuality(requestedQuality))
	c.mu.Lock()
	entry, ok := c.resolvedTiers[key]
	if !ok {
		c.mu.Unlock()
		return "", false
	}
	if time.Since(entry.at) > resolvedTierTTL {
		delete(c.resolvedTiers, key)
		c.mu.Unlock()
		return "", false
	}
	act := entry.actual
	c.mu.Unlock()
	return c.Lookup(trackID, act)
}

// PrepareTemp creates an in-progress temp file in the cache dir when caching is active,
// otherwise in the OS temp dir.
func (c *AudioCache) PrepareTemp(trackID int64, quality string) (f *os.File, targetDir string, stem string, err error) {
	c.mu.Lock()
	dir := c.dir
	maxMB := c.maxMB
	c.mu.Unlock()

	if dir != "" && maxMB != 0 && trackID > 0 {
		if mkErr := os.MkdirAll(dir, 0o755); mkErr == nil {
			f, err = os.CreateTemp(dir, ".mf_tmp_*.tmp")
			if err == nil {
				c.AcquireActive(f.Name())
				return f, dir, cacheStem(trackID, quality), nil
			}
		}
	}

	f, err = os.CreateTemp("", "musicfox-audio-*.tmp")
	return f, "", "", err
}

func normalizeActiveKey(p string) string {
	if p == "" {
		return ""
	}
	return strings.ToLower(filepath.Clean(p))
}

// AcquireActive prevents eviction/Clear from removing an open cache or temp file path.
func (c *AudioCache) AcquireActive(path string) {
	key := normalizeActiveKey(path)
	if key == "" {
		return
	}
	c.mu.Lock()
	c.activeSet[key]++
	c.mu.Unlock()
}

// ReleaseActive decrements the active hold count on a cache or temp file path.
func (c *AudioCache) ReleaseActive(path string) {
	key := normalizeActiveKey(path)
	if key == "" {
		return
	}
	c.mu.Lock()
	if n := c.activeSet[key]; n <= 1 {
		delete(c.activeSet, key)
	} else {
		c.activeSet[key] = n - 1
	}
	c.mu.Unlock()
}

// CommitTemp promotes a completed download temp file into the persistent cache and enforces maxMB.
func (c *AudioCache) CommitTemp(tmpPath, targetDir, targetPath string) {
	if tmpPath == "" {
		return
	}
	defer c.ReleaseActive(tmpPath)

	cleanTmp := filepath.Clean(tmpPath)
	cleanTarget := ""
	normTarget := ""
	if targetPath != "" {
		cleanTarget = filepath.Clean(targetPath)
		normTarget = normalizeActiveKey(cleanTarget)
	}

	c.mu.Lock()
	dir := c.dir
	maxMB := c.maxMB
	targetActive := normTarget != "" && c.activeSet[normTarget] > 0
	c.mu.Unlock()

	if dir == "" || maxMB == 0 || cleanTarget == "" || cleanCacheDir(targetDir) != cleanCacheDir(dir) || targetActive {
		_ = os.Remove(cleanTmp)
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		_ = os.Remove(cleanTmp)
		return
	}

	c.mu.Lock()
	if normTarget != "" && c.activeSet[normTarget] > 0 {
		c.mu.Unlock()
		_ = os.Remove(cleanTmp)
		return
	}
	_ = os.Remove(cleanTarget)
	if err := os.Rename(cleanTmp, cleanTarget); err != nil {
		c.mu.Unlock()
		_ = os.Remove(cleanTmp)
		return
	}
	now := time.Now()
	_ = os.Chtimes(cleanTarget, now, now)
	c.scanAndEnforceLocked(false)
	cb := c.onChanged
	c.mu.Unlock()

	if cb != nil {
		cb()
	}
}

// Clear removes all managed audio cache files in the cache directory except currently open handles.
func (c *AudioCache) Clear() error {
	c.loudnessWriteMu.Lock()
	c.mu.Lock()
	clear(c.resolvedTiers)
	clear(c.loudness)
	dir := c.dir
	if dir == "" {
		c.usedBytes = 0
		c.fileCount = 0
		cb := c.onChanged
		c.mu.Unlock()
		c.loudnessWriteMu.Unlock()
		if cb != nil {
			cb()
		}
		return nil
	}
	_ = os.Remove(filepath.Join(dir, "loudness.json"))
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		c.mu.Unlock()
		c.loudnessWriteMu.Unlock()
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !isManagedAudioFile(name) && !strings.HasPrefix(name, ".mf_tmp_") {
			continue
		}
		full := filepath.Join(dir, name)
		if c.activeSet[normalizeActiveKey(full)] > 0 {
			continue
		}
		_ = os.Remove(full)
	}
	c.scanAndEnforceLocked(false)
	cb := c.onChanged
	c.mu.Unlock()
	c.loudnessWriteMu.Unlock()

	if cb != nil {
		cb()
	}
	return nil
}

// GetLoudness returns persisted or in-session loudness metadata for trackID.
func (c *AudioCache) GetLoudness(trackID int64) (LoudnessInfo, bool) {
	if trackID <= 0 {
		return LoudnessInfo{}, false
	}
	c.mu.Lock()
	info, ok := c.loudness[trackID]
	c.mu.Unlock()
	return info, ok
}

// SaveLoudness records loudness metadata for trackID and atomically persists loudness.json.
func (c *AudioCache) SaveLoudness(trackID int64, gainDB, peak float64) {
	if trackID <= 0 || math.IsNaN(gainDB) || math.IsInf(gainDB, 0) || math.IsNaN(peak) || math.IsInf(peak, 0) {
		return
	}
	if peak < 0 {
		peak = 0
	}
	info := LoudnessInfo{GainDB: gainDB, Peak: peak}

	c.loudnessWriteMu.Lock()
	defer c.loudnessWriteMu.Unlock()

	c.mu.Lock()
	if c.loudness == nil {
		c.loudness = make(map[int64]LoudnessInfo)
	}
	if prev, exists := c.loudness[trackID]; exists && prev == info {
		c.mu.Unlock()
		return
	}
	c.loudness[trackID] = info
	dir := c.dir
	persist := dir != "" && c.maxMB != 0
	var data []byte
	var err error
	if persist {
		data, err = json.MarshalIndent(c.loudness, "", "  ")
	}
	c.mu.Unlock()

	if persist && err == nil {
		_ = config.WriteBytesAtomic(filepath.Join(dir, "loudness.json"), data)
	}
}

// Invalidate removes a corrupted cache file and recalculates cache usage.
func (c *AudioCache) Invalidate(path string) {
	if path == "" {
		return
	}
	clean := filepath.Clean(path)
	key := normalizeActiveKey(clean)
	base := filepath.Base(clean)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	var matchPrefix, matchQual string
	if strings.HasPrefix(stem, "mf_") {
		rest := strings.TrimPrefix(stem, "mf_")
		if sep := strings.IndexByte(rest, '_'); sep > 0 {
			matchPrefix = rest[:sep] + "|"
			matchQual = rest[sep+1:]
		}
	}
	c.mu.Lock()
	if c.activeSet[key] == 0 {
		_ = os.Remove(clean)
	}
	if matchPrefix != "" {
		for k, v := range c.resolvedTiers {
			if strings.HasPrefix(k, matchPrefix) && v.actual == matchQual {
				delete(c.resolvedTiers, k)
			}
		}
	}
	c.scanAndEnforceLocked(false)
	cb := c.onChanged
	c.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (c *AudioCache) scanAndEnforceLocked(cleanTemps bool) {
	if c.dir == "" {
		c.usedBytes = 0
		c.fileCount = 0
		return
	}
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		c.usedBytes = 0
		c.fileCount = 0
		return
	}

	type item struct {
		path    string
		name    string
		size    int64
		modTime time.Time
	}
	var items []item
	var totalBytes int64

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		full := filepath.Join(c.dir, name)
		if strings.HasPrefix(name, ".mf_tmp_") {
			if cleanTemps && c.activeSet[normalizeActiveKey(full)] == 0 {
				_ = os.Remove(full)
			}
			continue
		}
		if !isManagedAudioFile(name) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		sz := info.Size()
		items = append(items, item{
			path:    full,
			name:    name,
			size:    sz,
			modTime: info.ModTime(),
		})
		totalBytes += sz
	}

	if c.maxMB > 0 {
		maxBytes := c.maxMB * 1024 * 1024
		if totalBytes > maxBytes {
			sort.Slice(items, func(i, j int) bool {
				if !items[i].modTime.Equal(items[j].modTime) {
					return items[i].modTime.Before(items[j].modTime)
				}
				return items[i].name < items[j].name
			})
			kept := items[:0]
			for _, it := range items {
				if totalBytes > maxBytes && c.activeSet[normalizeActiveKey(it.path)] == 0 {
					if os.Remove(it.path) == nil {
						totalBytes -= it.size
						continue
					}
				}
				kept = append(kept, it)
			}
			items = kept
		}
	}

	c.usedBytes = totalBytes
	c.fileCount = len(items)
}
