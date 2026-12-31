package ui

import (
	"testing"

	"gioui.org/app"
)

func TestFaceHasRenderableOutline(t *testing.T) {
	if faceHasRenderableOutline(nil) {
		t.Fatal("expected nil face to report no renderable outline")
	}
	faces, ok := ensureBarlowFaces()
	if !ok {
		t.Fatal("expected embedded Barlow faces to load")
	}
	sf, ok := faces[0].(singleFontFace)
	if !ok || sf.face == nil {
		t.Fatalf("expected singleFontFace wrapping Barlow, got %T", faces[0])
	}
	if !faceHasRenderableOutline(sf.face) {
		t.Fatal("expected embedded Barlow regular face to have renderable outlines")
	}
}

func TestPlatformTopLeftInsetFullscreen(t *testing.T) {
	if got := platformTopLeftInset(app.Fullscreen); got != 0 {
		t.Fatalf("platformTopLeftInset(Fullscreen) = %v, want 0", got)
	}
}
