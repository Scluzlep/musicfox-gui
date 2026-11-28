package config

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestNormalizeLyricConfig(t *testing.T) {
	l := LyricConfig{
		Width:          100,
		FontSize:       5,
		FontFamily:     "  ",
		FontWeight:     610,
		HighlightColor: "#3af",
		NormalColor:    "nothex",
		SubColor:       "  abcdef ",
		OutlineColor:   "",
	}
	NormalizeLyricConfig(&l)

	if l.Width != 400 {
		t.Fatalf("Width = %d, want 400", l.Width)
	}
	if l.FontSize != 12 {
		t.Fatalf("FontSize = %v, want 12", l.FontSize)
	}
	if l.FontFamily != "Microsoft YaHei UI" {
		t.Fatalf("FontFamily = %q, want Microsoft YaHei UI", l.FontFamily)
	}
	if l.FontWeight != 600 {
		t.Fatalf("FontWeight = %d, want 600", l.FontWeight)
	}
	if l.HighlightColor != "#33AAFF" {
		t.Fatalf("HighlightColor = %q, want #33AAFF", l.HighlightColor)
	}
	if l.NormalColor != "#F8FAFC" {
		t.Fatalf("NormalColor = %q, want #F8FAFC", l.NormalColor)
	}
	if l.SubColor != "#ABCDEF" {
		t.Fatalf("SubColor = %q, want #ABCDEF", l.SubColor)
	}
	if l.OutlineColor != "#080C14" {
		t.Fatalf("OutlineColor = %q, want #080C14", l.OutlineColor)
	}

	upper := LyricConfig{
		Width:      9999,
		FontSize:   200,
		FontWeight: 950,
	}
	NormalizeLyricConfig(&upper)
	if upper.Width != 2400 || upper.FontSize != 72 || upper.FontWeight != 900 {
		t.Fatalf("unexpected upper clamp: %+v", upper)
	}

	r, g, b := ParseHexColor("#123456", 1, 2, 3)
	if r != 0x12 || g != 0x34 || b != 0x56 {
		t.Fatalf("ParseHexColor = (%d,%d,%d), want (18,52,86)", r, g, b)
	}
	r, g, b = ParseHexColor("nope", 9, 8, 7)
	if r != 9 || g != 8 || b != 7 {
		t.Fatalf("ParseHexColor fallback = (%d,%d,%d), want (9,8,7)", r, g, b)
	}
}

func TestNormalizeCacheConfig(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.CacheDir == "" || cfg.CacheMaxMB != 2048 {
		t.Fatalf("DefaultConfig cache mismatch: dir=%q max=%d", cfg.CacheDir, cfg.CacheMaxMB)
	}

	// Simulate legacy config JSON omitting cache fields and lyric style fields.
	legacy := `{"quality":"lossless"}`
	legacyCfg := DefaultConfig()
	if err := json.Unmarshal([]byte(legacy), &legacyCfg); err != nil {
		t.Fatal(err)
	}
	NormalizeCacheConfig(&legacyCfg)
	NormalizeLyricConfig(&legacyCfg.Lyric)
	if legacyCfg.CacheMaxMB != 2048 || legacyCfg.CacheDir == "" {
		t.Fatalf("legacy config lost default cache settings: %+v", legacyCfg)
	}

	// Zero (disabled) and -1 (unlimited) must be preserved, while <-1 resets.
	cZero := Config{CacheDir: "  D:\\MusicCache\\sub\\.. ", CacheMaxMB: 0}
	NormalizeCacheConfig(&cZero)
	if cZero.CacheMaxMB != 0 || cZero.CacheDir != filepath.Clean(`D:\MusicCache`) {
		t.Fatalf("zero/clean mismatch: %+v", cZero)
	}

	cUnlim := Config{CacheDir: "", CacheMaxMB: -1}
	NormalizeCacheConfig(&cUnlim)
	if cUnlim.CacheMaxMB != -1 || cUnlim.CacheDir != DefaultCacheDir() {
		t.Fatalf("unlimited/default dir mismatch: %+v", cUnlim)
	}

	cBad := Config{CacheMaxMB: -99}
	NormalizeCacheConfig(&cBad)
	if cBad.CacheMaxMB != 2048 {
		t.Fatalf("negative clamp mismatch: %d", cBad.CacheMaxMB)
	}
}
