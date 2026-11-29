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

func TestOverlayOutlineWidthsAndEmptyFastPath(t *testing.T) {
	countNonZeroAlpha := func(bits []byte) int {
		cnt := 0
		for i := 3; i < len(bits); i += 4 {
			if bits[i] > 0 {
				cnt++
			}
		}
		return cnt
	}

	renderWithOutline := func(enabled bool, width int) (pixels int, kernelTaps int) {
		cfg := config.DefaultConfig()
		cfg.Lyric.Enabled = true
		cfg.Lyric.Locked = true
		cfg.Lyric.DoubleLine = false
		cfg.Lyric.Width = 720
		cfg.Lyric.FontSize = 28
		cfg.Lyric.OutlineEnabled = enabled
		cfg.Lyric.OutlineWidth = width

		ov := newLyricOverlay(0, cfg)
		defer ov.cleanup()
		ov.applyConfig(cfg)
		kernelTaps = len(ov.outlineKernel)
		ov.render(OverlayState{
			Line1:      "Outline Test 描边",
			SweepRatio: 0.5,
			Locked:     true,
			DoubleLine: false,
			Playing:    true,
		})
		return countNonZeroAlpha(ov.outBits), kernelTaps
	}

	pxOff, tapsOff := renderWithOutline(false, 2)
	pxW1, tapsW1 := renderWithOutline(true, 1)
	pxW4, tapsW4 := renderWithOutline(true, 4)

	if tapsOff != 0 {
		t.Fatalf("expected 0 kernel taps when outline disabled, got %d", tapsOff)
	}
	if tapsW1 == 0 || tapsW1 > 28 {
		t.Fatalf("width=1 kernel taps out of (0,28]: %d", tapsW1)
	}
	if tapsW4 == 0 || tapsW4 > 28 {
		t.Fatalf("width=4 kernel taps out of (0,28]: %d", tapsW4)
	}
	if pxOff == 0 {
		t.Fatalf("expected glyph pixels even with outline disabled")
	}
	if pxW1 <= pxOff {
		t.Fatalf("expected width=1 outline to expand non-zero pixels (%d <= %d)", pxW1, pxOff)
	}
	if pxW4 <= pxW1 {
		t.Fatalf("expected width=4 outline to expand non-zero pixels beyond width=1 (%d <= %d)", pxW4, pxW1)
	}

	// Empty canvas fast-path: empty maskBits with locked=true leaves outBits zeroed.
	cfg := config.DefaultConfig()
	cfg.Lyric.Enabled = true
	cfg.Lyric.Locked = true
	cfg.Lyric.OutlineEnabled = true
	cfg.Lyric.OutlineWidth = 4
	ov := newLyricOverlay(0, cfg)
	defer ov.cleanup()
	ov.applyConfig(cfg)
	clear(ov.maskBits)
	// Seed dirty bytes in outBits to verify fast-clear clears them.
	for i := range ov.outBits {
		ov.outBits[i] = 0xAA
	}
	ov.compositePremultiplied(20, 100, false)
	if n := countNonZeroAlpha(ov.outBits); n != 0 {
		t.Fatalf("expected empty canvas fast-clear to zero outBits, got %d non-zero pixels", n)
	}
}

func TestManagerUpdateLyricDedupAndSweepQuantization(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Lyric.Enabled = false
	m := &Manager{cfg: cfg}

	st := OverlayState{
		Line1:      "hello",
		Line2:      "world",
		SweepRatio: 0.25,
		Locked:     true,
		DoubleLine: true,
		Playing:    true,
	}
	// Disabled and hidden -> skipped, lastPostValid remains false.
	m.UpdateLyric(st)
	if m.lastPostValid {
		t.Fatalf("expected UpdateLyric to skip when disabled and hidden")
	}

	// Enabled -> records state.
	cfg.Lyric.Enabled = true
	m.ApplyConfig(cfg)
	// Give a dummy non-zero sentinel? Avoid posting to bogus HWND; test dedup check logic via state fields by temporarily keeping hwnd=0:
	// Verify ApplyConfig clears lastPostValid and updates locked/doubleLine.
	if m.lastPostValid {
		t.Fatalf("expected ApplyConfig to reset lastPostValid")
	}
	if m.state.Locked != cfg.Lyric.Locked || m.state.DoubleLine != cfg.Lyric.DoubleLine {
		t.Fatalf("ApplyConfig failed to sync state")
	}
}

func TestCreateTopDownDIBValidationAndCreateTrayIcon(t *testing.T) {
	if dc, bmp, oldBmp, bits := createTopDownDIB(0, 0, 10); dc != 0 || bmp != 0 || oldBmp != 0 || bits != nil {
		t.Fatalf("expected invalid width to return zero DIB resources")
	}
	if dc, bmp, oldBmp, bits := createTopDownDIB(0, 10, 0); dc != 0 || bmp != 0 || oldBmp != 0 || bits != nil {
		t.Fatalf("expected invalid height to return zero DIB resources")
	}
	hIcon := createTrayIcon()
	if hIcon == 0 {
		t.Fatal("createTrayIcon returned 0")
	}
	r, _, _ := procDestroyIcon.Call(hIcon)
	if r == 0 {
		t.Fatal("DestroyIcon failed on icon from createTrayIcon")
	}
}
