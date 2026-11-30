// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"

	"golang.org/x/exp/shiny/materialdesign/icons"
)

func TestIcon_Alpha(t *testing.T) {
	icon, err := NewIcon(icons.ToggleCheckBox)
	if err != nil {
		t.Fatal(err)
	}

	col := color.NRGBA{B: 0xff, A: 0x40}

	gtx := layout.Context{
		Ops:         new(op.Ops),
		Constraints: layout.Exact(image.Pt(100, 100)),
	}

	_ = icon.Layout(gtx, col)
}

// TestWidgetConstraints tests that widgets returns dimensions within their constraints.
func TestWidgetConstraints(t *testing.T) {
	_cs := func(v ...layout.Constraints) []layout.Constraints { return v }
	for _, tc := range []struct {
		label       string
		widget      layout.Widget
		constraints []layout.Constraints
	}{
		{
			label: "Icon",
			widget: func(gtx layout.Context) layout.Dimensions {
				ic, _ := NewIcon(icons.ToggleCheckBox)
				return ic.Layout(gtx, color.NRGBA{A: 0xff})
			},
			constraints: _cs(
				layout.Constraints{
					Min: image.Pt(20, 0),
					Max: image.Pt(100, 100),
				},
				layout.Constraints{
					Max: image.Pt(100, 100),
				},
			),
		},
	} {
		t.Run(tc.label, func(t *testing.T) {
			for _, cs := range tc.constraints {
				gtx := layout.Context{
					Constraints: cs,
					Ops:         new(op.Ops),
				}
				dims := tc.widget(gtx)
				csr := image.Rectangle{
					Min: cs.Min,
					Max: cs.Max,
				}
				if !dims.Size.In(csr) {
					t.Errorf("dims size %v not within constraints %v", dims.Size, csr)
				}
			}
		})
	}
}

func TestIconMRUCacheZeroAlloc(t *testing.T) {
	icon, err := NewIcon(icons.ToggleCheckBox)
	if err != nil {
		t.Fatal(err)
	}
	variants := []struct {
		sz  int
		col color.NRGBA
	}{
		{18, color.NRGBA{R: 255, G: 255, B: 255, A: 255}},
		{20, color.NRGBA{R: 255, G: 255, B: 255, A: 255}},
		{24, color.NRGBA{R: 255, G: 255, B: 255, A: 255}},
		{18, color.NRGBA{R: 220, G: 40, B: 60, A: 255}},
		{20, color.NRGBA{R: 220, G: 40, B: 60, A: 255}},
		{24, color.NRGBA{R: 120, G: 120, B: 130, A: 255}},
		{28, color.NRGBA{R: 255, G: 255, B: 255, A: 200}},
		{32, color.NRGBA{R: 90, G: 190, B: 255, A: 255}},
	}

	var ops op.Ops
	renderAll := func() {
		ops.Reset()
		for _, v := range variants {
			gtx := layout.Context{
				Ops:         &ops,
				Constraints: layout.Exact(image.Pt(v.sz, v.sz)),
			}
			_ = icon.Layout(gtx, v.col)
		}
	}

	// Warm all 8 variants into the 32-slot MRU cache and grow ops buffer.
	renderAll()
	renderAll()

	allocs := testing.AllocsPerRun(50, renderAll)
	if allocs != 0 {
		t.Fatalf("expected 0 allocs across 8 cached icon (size, color) variants, got %.1f", allocs)
	}
}
