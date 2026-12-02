package assets

import "testing"

func TestExtractAndDecodeIcon(t *testing.T) {
	pngBytes, err := ExtractPNG256()
	if err != nil {
		t.Fatalf("ExtractPNG256 failed: %v", err)
	}
	if len(pngBytes) < 100 {
		t.Fatalf("unexpectedly small PNG payload: %d", len(pngBytes))
	}
	rgba, err := DecodeIconRGBA(64)
	if err != nil {
		t.Fatalf("DecodeIconRGBA failed: %v", err)
	}
	if rgba.Bounds().Dx() != 64 || rgba.Bounds().Dy() != 64 {
		t.Fatalf("decoded bounds = %v, want 64x64", rgba.Bounds())
	}
}
