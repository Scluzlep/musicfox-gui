//go:build windows

package win32

import (
	"strings"
	"testing"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

func TestListSystemFontsNonEmpty(t *testing.T) {
	fonts := ListSystemFonts()
	if len(fonts) == 0 {
		t.Fatalf("ListSystemFonts returned empty list")
	}
	for _, f := range fonts {
		if strings.HasPrefix(f, "@") {
			t.Fatalf("vertical @ font should be filtered out: %q", f)
		}
	}
}

func TestLoadStandardCursors(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   uintptr
	}{
		{"IDC_ARROW", idcArrow},
		{"IDC_SIZEWE", idcSizeWE},
		{"IDC_SIZEALL", idcSizeAll},
	} {
		h, _, _ := procLoadCursorW.Call(0, tc.id)
		if h == 0 {
			t.Fatalf("LoadCursorW(%s) returned 0", tc.name)
		}
	}
}

func TestOverlayCustomStyleHeadless(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Lyric.Enabled = true
	cfg.Lyric.Locked = false
	cfg.Lyric.DoubleLine = true
	cfg.Lyric.Width = 960
	cfg.Lyric.FontSize = 32
	cfg.Lyric.FontFamily = "Microsoft YaHei"
	cfg.Lyric.FontWeight = 900
	cfg.Lyric.HighlightColor = "#FF5500"
	cfg.Lyric.NormalColor = "#E2E8F0"
	cfg.Lyric.SubColor = "#94A3B8"
	cfg.Lyric.OutlineColor = "#020617"

	ov := newLyricOverlay(0, cfg)
	defer ov.cleanup()

	ov.applyConfig(cfg)
	if ov.winW <= 0 || ov.winH <= 0 || ov.fontMain == 0 || ov.fontSub == 0 {
		t.Fatalf("overlay initialization failed: w=%d h=%d fontMain=%x fontSub=%x", ov.winW, ov.winH, ov.fontMain, ov.fontSub)
	}
	if ov.fgHighlight != [3]uint8{0xFF, 0x55, 0x00} || ov.fgOutline != [3]uint8{0x02, 0x06, 0x17} {
		t.Fatalf("custom colors not applied: hl=%v out=%v", ov.fgHighlight, ov.fgOutline)
	}

	ov.render(OverlayState{
		Line1:      "自定义桌面歌词 Font & Color",
		Line2:      "Custom Subtitle 行高字号粗细",
		SweepRatio: 0.45,
		Locked:     false,
		DoubleLine: true,
		Playing:    true,
	})

	nonZeroAlpha := false
	for i := 3; i < len(ov.outBits); i += 4 {
		if ov.outBits[i] > 0 {
			nonZeroAlpha = true
			break
		}
	}
	if !nonZeroAlpha {
		t.Fatalf("expected headless DIB output to contain rendered non-zero alpha pixels")
	}

	// Re-apply a second style update and confirm buffers cleanly resize/update.
	cfg.Lyric.Width = 1320
	cfg.Lyric.FontSize = 40
	cfg.Lyric.FontWeight = 300
	cfg.Lyric.DoubleLine = false
	ov.applyConfig(cfg)
	ov.render(OverlayState{
		Line1:      "Single Line Style",
		SweepRatio: 1.0,
		Locked:     true,
		DoubleLine: false,
		Playing:    true,
	})

	ov.cleanup()
	if ov.outDC != 0 || ov.maskDC != 0 || ov.fontMain != 0 || ov.fontSub != 0 {
		t.Fatalf("cleanup left non-zero GDI resources")
	}
}
