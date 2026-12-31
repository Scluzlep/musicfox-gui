//go:build darwin && !ios

package ui

import (
	"os"
	"testing"

	"gioui.org/font"
)

func TestDarwinDefaultCJKFontHasRenderableGlyphs(t *testing.T) {
	cache := make(map[string]font.Face)
	reg, bold, light := ensureNeededDefaultFontsLocked(true, true, true, cache)
	if reg == nil || bold == nil || light == nil {
		t.Fatalf("expected non-nil darwin default fonts, got reg=%v bold=%v light=%v", reg != nil, bold != nil, light != nil)
	}

	sf, ok := reg.(singleFontFace)
	if !ok || sf.face == nil {
		t.Fatalf("expected singleFontFace for reg font, got %T", reg)
	}
	if !faceHasRenderableOutline(sf.face) {
		t.Fatal("expected darwin default CJK font to pass faceHasRenderableOutline")
	}
	gid, found := sf.face.NominalGlyph('中')
	if !found || sf.face.GlyphData(gid) == nil {
		t.Fatalf("expected darwin default CJK font to provide renderable GlyphData for '中' (found=%v)", found)
	}

	// Verify macOS 15+ hvgl-only PingFangUI.ttc is rejected cleanly when present.
	const pingFangUI = "/System/Library/PrivateFrameworks/FontServices.framework/Resources/Reserved/PingFangUI.ttc"
	if _, err := os.Stat(pingFangUI); err == nil {
		if _, loaded := loadSingleFontFace(pingFangUI, 20); loaded {
			t.Fatalf("expected hvgl-only %s (idx 20) to be rejected by loadSingleFontFace", pingFangUI)
		}
	}
}

func TestDarwinNativeTrafficLightsConfig(t *testing.T) {
	if platformShowDesktopWindowControls() {
		t.Fatal("expected platformShowDesktopWindowControls() == false on darwin when using native traffic lights")
	}
	if got := platformTopLeftInset(0); got <= 0 {
		t.Fatalf("expected positive platformTopLeftInset in windowed mode on darwin, got %v", got)
	}
}
