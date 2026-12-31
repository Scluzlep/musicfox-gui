package assets

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"testing"
)

func TestExtractAndDecodeIcon(t *testing.T) {
	if len(MusicFoxICO) < 6 {
		t.Fatalf("MusicFoxICO too small")
	}
	count := int(binary.LittleEndian.Uint16(MusicFoxICO[4:6]))
	if count != 7 {
		t.Fatalf("expected 7 ICO sizes (16..256), got %d", count)
	}

	pngBytes, err := ExtractPNG256()
	if err != nil {
		t.Fatalf("ExtractPNG256 failed: %v", err)
	}
	if len(pngBytes) < 100 {
		t.Fatalf("unexpectedly small PNG payload: %d", len(pngBytes))
	}
	cfg256, err := png.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil || cfg256.Width != 256 || cfg256.Height != 256 {
		t.Fatalf("ExtractPNG256 dims = %dx%d err=%v, want 256x256", cfg256.Width, cfg256.Height, err)
	}

	cfg512, err := png.DecodeConfig(bytes.NewReader(MusicFoxPNG))
	if err != nil || cfg512.Width != 512 || cfg512.Height != 512 {
		t.Fatalf("MusicFoxPNG dims = %dx%d err=%v, want 512x512", cfg512.Width, cfg512.Height, err)
	}

	rgba, err := DecodeIconRGBA(64)
	if err != nil {
		t.Fatalf("DecodeIconRGBA failed: %v", err)
	}
	if rgba.Bounds().Dx() != 64 || rgba.Bounds().Dy() != 64 {
		t.Fatalf("decoded bounds = %v, want 64x64", rgba.Bounds())
	}

	// Verify NetEase red background and opaque white Fox-Swirl foreground pixels exist.
	hasRedBg := false
	hasWhiteMark := false
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			c := rgba.RGBAAt(x, y)
			if c.A > 240 && c.R > 190 && c.G < 90 && c.B < 90 {
				hasRedBg = true
			}
			if c.A > 240 && c.R > 240 && c.G > 240 && c.B > 240 {
				hasWhiteMark = true
			}
		}
	}
	if !hasRedBg || !hasWhiteMark {
		t.Fatalf("brand icon pixel check failed: hasRedBg=%v hasWhiteMark=%v", hasRedBg, hasWhiteMark)
	}
}

func TestDecodeMenuBarTemplateIcon(t *testing.T) {
	cfg, err := png.DecodeConfig(bytes.NewReader(MusicFoxMenuBarPNG))
	if err != nil || cfg.Width != 64 || cfg.Height != 64 {
		t.Fatalf("MusicFoxMenuBarPNG dims = %dx%d err=%v, want 64x64", cfg.Width, cfg.Height, err)
	}
	rgba, err := DecodeMenuBarIconRGBA(36)
	if err != nil {
		t.Fatalf("DecodeMenuBarIconRGBA(36) failed: %v", err)
	}
	if rgba.Bounds().Dx() != 36 || rgba.Bounds().Dy() != 36 {
		t.Fatalf("decoded bounds = %v, want 36x36", rgba.Bounds())
	}
	for _, pt := range [][2]int{{0, 0}, {35, 0}, {0, 35}, {35, 35}} {
		if a := rgba.RGBAAt(pt[0], pt[1]).A; a != 0 {
			t.Fatalf("corner (%d,%d) alpha = %d, want 0 (transparent background)", pt[0], pt[1], a)
		}
	}
	hasOpaqueGlyph := false
	for y := 6; y < 30; y++ {
		for x := 6; x < 30; x++ {
			if rgba.RGBAAt(x, y).A > 200 {
				hasOpaqueGlyph = true
				break
			}
		}
		if hasOpaqueGlyph {
			break
		}
	}
	if !hasOpaqueGlyph {
		t.Fatal("expected non-zero opaque glyph pixels in center of menu bar template icon")
	}
}
