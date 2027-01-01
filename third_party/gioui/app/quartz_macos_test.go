//go:build darwin && !ios

package app

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/f32"
	"gioui.org/font/gofont"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
)

func TestQuartzFrameWithoutGPU(t *testing.T) {
	var frame op.Ops
	red := color.NRGBA{R: 255, A: 255}
	blue := color.NRGBA{B: 255, A: 255}
	shift := op.Offset(image.Pt(4, 2)).Push(&frame)
	macro := op.Record(&frame)
	paint.FillShape(&frame, red, clip.UniformRRect(image.Rect(0, 0, 16, 16), 8).Op(&frame))
	macro.Stop().Add(&frame)
	shift.Pop()
	group := paint.PushOpacity(&frame, 0.5)
	paint.FillShape(&frame, blue, clip.Rect(image.Rect(10, 0, 16, 20)).Op())
	paint.FillShape(&frame, blue, clip.Rect(image.Rect(10, 0, 16, 20)).Op())
	group.Pop()
	src := image.NewRGBA(image.Rect(0, 0, 2, 2))
	src.Set(0, 0, red)
	src.Set(0, 1, blue)
	paint.NewImageOp(src).Add(&frame)
	paint.PaintOp{}.Add(&frame)
	var w Window // No driver. A GPU context request would panic.
	called := false
	w.softwareFrame = func(o *op.Ops, size image.Point) error {
		return renderBitmap(o, size, func(b bitmap) error {
			called = true
			img := b.pixels()
			for p, want := range map[image.Point]color.RGBA{
				image.Pt(0, 0): {R: 255, A: 255}, image.Pt(0, 1): {B: 255, A: 255},
				image.Pt(4, 2): {255, 255, 255, 255}, image.Pt(8, 10): {R: 255, A: 255},
			} {
				if got := img.RGBAAt(p.X, p.Y); got != want {
					t.Errorf("at %v got %v want %v", p, got, want)
				}
			}
			c := img.RGBAAt(12, 10)
			if c.R < 125 || c.R > 130 || c.B < 125 || c.B > 130 || c.A != 255 {
				t.Errorf("group opacity: %v", c)
			}
			return nil
		})
	}
	ack := make(chan struct{}, 1)
	if err := w.validateAndProcess(image.Pt(24, 24), true, &frame, ack); err != nil {
		t.Fatal(err)
	}
	if !called || len(ack) != 1 || w.ctx != nil || w.gpu != nil {
		t.Fatal("software frame failed or used GPU")
	}
}

func TestQuartzStrokeAndGradient(t *testing.T) {
	var frame op.Ops
	var path clip.Path
	path.Begin(&frame)
	path.MoveTo(f32.Pt(0, 5))
	path.LineTo(f32.Pt(20, 5))
	stroke := clip.Stroke{Path: path.End(), Width: 4}.Op().Push(&frame)
	paint.LinearGradientOp{Stop2: f32.Pt(20, 0), Color1: color.NRGBA{R: 255, A: 255}, Color2: color.NRGBA{B: 255, A: 255}}.Add(&frame)
	paint.PaintOp{}.Add(&frame)
	stroke.Pop()
	if err := renderBitmap(&frame, image.Pt(20, 10), func(b bitmap) error {
		img := b.pixels()
		if img.RGBAAt(1, 5).B > 60 || img.RGBAAt(18, 5).R > 60 || img.RGBAAt(10, 0).G != 255 {
			t.Error("unexpected stroke or gradient")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestQuartzGlyphOutline(t *testing.T) {
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	shaper.LayoutString(text.Parameters{PxPerEm: 32 << 6, MaxWidth: 120}, "Music")
	var glyphs []text.Glyph
	for g, ok := shaper.NextGlyph(); ok; g, ok = shaper.NextGlyph() {
		glyphs = append(glyphs, g)
	}
	var frame op.Ops
	op.Offset(image.Pt(5, 36)).Add(&frame)
	paint.FillShape(&frame, color.NRGBA{A: 255}, clip.Outline{Path: shaper.Shape(glyphs)}.Op())
	if err := renderBitmap(&frame, image.Pt(120, 48), func(b bitmap) error {
		img := b.pixels()
		ink := 0
		for y := range 48 {
			for x := range 120 {
				if img.RGBAAt(x, y).R < 128 {
					ink++
				}
			}
		}
		if ink < 150 || ink > 1800 {
			t.Errorf("unexpected glyph coverage: %d", ink)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
