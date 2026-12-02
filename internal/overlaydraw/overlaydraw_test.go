package overlaydraw

import (
	"image"
	"image/color"
	"testing"
)

func TestEnsureIconMaskStrideAndAllIcons(t *testing.T) {
	var surf Surface
	if !surf.EnsureSize(64, 64) {
		t.Fatal("EnsureSize failed")
	}
	mask := surf.EnsureIconMask(18, 18)
	if mask.Stride != 18 || mask.Bounds().Dx() != 18 || mask.Bounds().Dy() != 18 {
		t.Fatalf("unexpected icon mask geometry: stride=%d bounds=%v", mask.Stride, mask.Bounds())
	}

	var fonts FontSet
	fonts.Ensure(1.0)
	defer fonts.Release()

	for k := IconNote; k <= IconRestoreBox; k++ {
		surf.Clear()
		box := image.Rect(4, 4, 22, 22)
		surf.DrawIcon(&fonts, k, box, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		var upper, lower int
		for y := box.Min.Y; y < box.Max.Y; y++ {
			for x := box.Min.X; x < box.Max.X; x++ {
				if surf.RGBA.Pix[y*surf.RGBA.Stride+x*4+3] > 0 {
					if y < (box.Min.Y+box.Max.Y)/2 {
						upper++
					} else {
						lower++
					}
				}
			}
		}
		if upper == 0 || lower == 0 {
			t.Fatalf("icon %d missing coverage: upper=%d lower=%d", k, upper, lower)
		}
	}
}

func TestMiniLayoutHitTestAndRender(t *testing.T) {
	l := ComputeMiniLayout(1.0)
	if l.WinW != 336 || l.WinH != 54 {
		t.Fatalf("mini layout = %dx%d, want 336x54", l.WinW, l.WinH)
	}
	if HitTestMiniTopBar(l, false, l.CloseBtn.Min.X+2, l.CloseBtn.Min.Y+2) != MiniHitCloseToTray {
		t.Fatal("close hit test failed")
	}
	if HitTestMiniTopBar(l, false, l.RestoreBtn.Min.X+2, l.RestoreBtn.Min.Y+2) != MiniHitRestoreFull {
		t.Fatal("restore hit test failed")
	}
	if HitTestMiniTopBar(l, true, (l.PlayBtn.Min.X+l.PlayBtn.Max.X)/2, (l.PlayBtn.Min.Y+l.PlayBtn.Max.Y)/2) != MiniHitPlayPause {
		t.Fatal("hovered play button hit test failed")
	}
	title, sub := UnhoveredMiniTexts("Song X", "Artist Y", "Live Lyric")
	if title != "Song X" || sub != "Live Lyric" {
		t.Fatalf("UnhoveredMiniTexts = (%q,%q)", title, sub)
	}

	var surf Surface
	var fonts FontSet
	RenderMiniBar(&surf, &fonts, l, MiniBarState{
		TrackName: "Track",
		Artist:    "Artist",
		LyricLine: "Lyric",
		Hovered:   true,
		Playing:   true,
		Volume:    0.6,
	})
	defer fonts.Release()

	bgra := make([]byte, l.WinW*l.WinH*4)
	surf.CopyPremultipliedBGRA(bgra)
	if bgra[l.WinW*l.WinH*2+3] == 0 {
		t.Fatal("expected opaque center pixel in MiniBar")
	}

	var volSurf Surface
	tr := RenderMiniVolume(&volSurf, &fonts, 1.0, 0.5)
	if tr.Empty() {
		t.Fatal("expected non-empty volume track rect")
	}

	ql := ComputeMiniQueueLayout(12, 1.0)
	var qSurf Surface
	RenderMiniQueue(&qSurf, &fonts, ql, MiniQueueState{
		Queue:      []MiniTrackItem{{ID: 1, Name: "A", Artist: "B"}, {ID: 2, Name: "C", Artist: "D"}},
		QueueIndex: 0,
		Playing:    true,
	})
	if HitTestMiniQueueRow(ql, 0, 2, ql.PadX+10, ql.PadY+2) != 0 {
		t.Fatal("queue row 0 hit test failed")
	}
}

func TestDesktopLyricRender(t *testing.T) {
	style := LyricStyle{
		Width:          640,
		FontSize:       24,
		FontWeight:     700,
		DPI:            1.0,
		DoubleLine:     true,
		OutlineEnabled: true,
		OutlineWidth:   2,
		Highlight:      color.NRGBA{R: 56, G: 189, B: 248, A: 255},
		Normal:         color.NRGBA{R: 248, G: 250, B: 252, A: 255},
		Sub:            color.NRGBA{R: 203, G: 213, B: 225, A: 255},
		Outline:        color.NRGBA{R: 8, G: 12, B: 20, A: 255},
	}
	ll := ComputeLyricLayout(style, 1920)
	defer ll.Close()

	var surf Surface
	mask := image.NewAlpha(image.Rect(0, 0, ll.Width, ll.Height))
	RenderDesktopLyric(&surf, mask, ll, style, LyricState{
		Line1:      "MusicFox Test Line",
		Line2:      "Subtitle Line",
		SweepRatio: 0.5,
		Locked:     false,
		DoubleLine: true,
		Playing:    true,
	})
	nonZero := 0
	for i := 3; i < len(surf.RGBA.Pix); i += 4 {
		if surf.RGBA.Pix[i] > 0 {
			nonZero++
		}
	}
	if nonZero < 500 {
		t.Fatalf("expected substantial rendered lyric coverage, got %d", nonZero)
	}
}
