// SPDX-License-Identifier: Unlicense OR MIT

package gpu

import (
	"image"
	"testing"

	"gioui.org/internal/f32"
)

func TestBoundsForTransformedRectFastPathZeroAlloc(t *testing.T) {
	var ops drawOps

	cases := []struct {
		name string
		rect f32.Rectangle
		tr   f32.Affine2D
		want f32.Rectangle
	}{
		{
			name: "blur64_at_1920x1080_100pct",
			rect: f32.Rect(0, 0, 64, 64),
			tr:   f32.AffineId().Scale(f32.Point{}, f32.Pt(1920.0/64.0, 1920.0/64.0)).Offset(f32.Pt(0, -420)),
			want: f32.Rect(0, -420, 1920, 1500),
		},
		{
			name: "blur64_scaled_dynamic_148pct_dpi125",
			rect: f32.Rect(0, 0, 64, 64),
			tr:   f32.AffineId().Scale(f32.Point{}, f32.Pt(float32(2842)/64.0, float32(2842)/64.0)).Offset(f32.Pt(-240, -610)),
			want: f32.Rect(-240, -610, 2602, 2232),
		},
		{
			name: "ambient64x32_fill_150pct",
			rect: f32.Rect(0, 0, 64, 32),
			tr:   f32.AffineId().Scale(f32.Point{}, f32.Pt(1901.0/64.0, 1081.0/32.0)),
			want: f32.Rect(0, 0, 1901, 1081),
		},
		{
			name: "cover480_dpi125_rounding_eps",
			rect: f32.Rect(0, 0, 480, 480),
			tr:   f32.AffineId().Scale(f32.Point{}, f32.Pt(float32(64)/480.0, float32(64)/480.0)),
			want: f32.Rect(0, 0, 64, 64),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			aux, bnd, ptr := ops.boundsForTransformedRect(tc.rect, tc.tr)
			if aux != nil {
				t.Fatalf("expected nil aux fast path, got %d bytes", len(aux))
			}
			if ptr != f32.AffineId() {
				t.Fatalf("expected identity ptr, got %v", ptr)
			}
			if bnd != tc.want {
				t.Fatalf("bnd = %v, want %v", bnd, tc.want)
			}
			allocs := testing.AllocsPerRun(100, func() {
				a, _, _ := ops.boundsForTransformedRect(tc.rect, tc.tr)
				if a != nil {
					t.Fatal("unexpected non-nil aux")
				}
			})
			if allocs != 0 {
				t.Fatalf("expected 0 allocations on fast path, got %v", allocs)
			}
		})
	}

	// Non-integer subpixel bounds, shears, rotations, and negative flips must still take slow path.
	slowCases := []struct {
		name string
		tr   f32.Affine2D
	}{
		{
			name: "subpixel_half",
			tr:   f32.AffineId().Scale(f32.Point{}, f32.Pt(1.5, 1.5)).Offset(f32.Pt(0.5, 0.25)),
		},
		{
			name: "sheared",
			tr:   f32.NewAffine2D(1, 0.2, 0, 0, 1, 0),
		},
		{
			name: "rotated",
			tr:   f32.AffineId().Rotate(f32.Point{}, 0.25),
		},
		{
			name: "flipped_negative_x",
			tr:   f32.AffineId().Scale(f32.Point{}, f32.Pt(-1, 1)),
		},
	}

	r := f32.Rect(0, 0, 100, 100)
	for _, sc := range slowCases {
		t.Run("slow_"+sc.name, func(t *testing.T) {
			ops.reset(image.Point{})
			aux, _, _ := ops.boundsForTransformedRect(r, sc.tr)
			if aux == nil {
				t.Fatalf("expected slow path (aux != nil) for %s transform", sc.name)
			}
		})
	}
}
