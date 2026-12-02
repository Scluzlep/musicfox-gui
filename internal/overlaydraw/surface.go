package overlaydraw

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/vector"
)

type TextAlign int

const (
	AlignLeft TextAlign = iota
	AlignCenter
	AlignRight
)

func DpPx(dp, dpi float32) int {
	if dpi <= 0 {
		dpi = 1.0
	}
	v := int(math.Round(float64(dp * dpi)))
	if v < 1 && dp > 0 {
		return 1
	}
	return v
}

func DpF(dp, dpi float32) float32 {
	if dpi <= 0 {
		dpi = 1.0
	}
	return dp * dpi
}

func ClampByteU32(v uint32) uint8 {
	if v >= 255 {
		return 255
	}
	return uint8(v)
}

func ClampRectToBounds(x, y, w, h, left, top, right, bottom int) (int, int) {
	if right > left && w < right-left {
		if x < left {
			x = left
		}
		if x+w > right {
			x = right - w
		}
	} else if right > left {
		x = left
	}
	if bottom > top && h < bottom-top {
		if y < top {
			y = top
		}
		if y+h > bottom {
			y = bottom - h
		}
	} else if bottom > top {
		y = top
	}
	return x, y
}

// Surface is a pure-Go premultiplied RGBA software drawing surface with vector rasterization.
type Surface struct {
	W, H        int
	RGBA        *image.RGBA
	ras         vector.Rasterizer
	iconMaskPix []uint8
}

func (s *Surface) EnsureSize(w, h int) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	if s.RGBA != nil && s.W == w && s.H == h {
		return true
	}
	s.W = w
	s.H = h
	s.RGBA = image.NewRGBA(image.Rect(0, 0, w, h))
	return true
}

func (s *Surface) Clear() {
	if s.RGBA != nil {
		clear(s.RGBA.Pix)
	}
}

// CopyPremultipliedBGRA writes premultiplied BGRA (little-endian ARGB8888) pixels into dst.
func (s *Surface) CopyPremultipliedBGRA(dst []byte) {
	if s.RGBA == nil || len(dst) < s.W*s.H*4 {
		return
	}
	src := s.RGBA.Pix
	n := s.W * s.H * 4
	for i := 0; i < n; i += 4 {
		dst[i+0] = src[i+2]
		dst[i+1] = src[i+1]
		dst[i+2] = src[i+0]
		dst[i+3] = src[i+3]
	}
}

func (s *Surface) EnsureIconMask(w, h int) *image.Alpha {
	need := w * h
	if cap(s.iconMaskPix) < need {
		alloc := need
		if alloc < 64*64 {
			alloc = 64 * 64
		}
		s.iconMaskPix = make([]uint8, alloc)
	}
	pix := s.iconMaskPix[:need]
	clear(pix)
	return &image.Alpha{
		Pix:    pix,
		Stride: w,
		Rect:   image.Rect(0, 0, w, h),
	}
}

func (s *Surface) CompositeAlphaMask(dstRect image.Rectangle, mask *image.Alpha, col color.NRGBA) {
	if s.RGBA == nil || mask == nil || col.A == 0 {
		return
	}
	clipped := dstRect.Intersect(s.RGBA.Bounds())
	if clipped.Empty() {
		return
	}
	fgA := uint32(col.A)
	fgR := uint32(col.R)
	fgG := uint32(col.G)
	fgB := uint32(col.B)
	for y := clipped.Min.Y; y < clipped.Max.Y; y++ {
		my := y - dstRect.Min.Y
		if my < mask.Rect.Min.Y || my >= mask.Rect.Max.Y {
			continue
		}
		dstRow := y * s.RGBA.Stride
		mRow := (my - mask.Rect.Min.Y) * mask.Stride
		for x := clipped.Min.X; x < clipped.Max.X; x++ {
			mx := x - dstRect.Min.X
			if mx < mask.Rect.Min.X || mx >= mask.Rect.Max.X {
				continue
			}
			cov := uint32(mask.Pix[mRow+(mx-mask.Rect.Min.X)])
			if cov == 0 {
				continue
			}
			sa := (cov * fgA) / 255
			if sa == 0 {
				continue
			}
			sr := (fgR * sa) / 255
			sg := (fgG * sa) / 255
			sb := (fgB * sa) / 255
			inv := 255 - sa
			do := dstRow + x*4
			s.RGBA.Pix[do+0] = ClampByteU32(sr + (uint32(s.RGBA.Pix[do+0])*inv)/255)
			s.RGBA.Pix[do+1] = ClampByteU32(sg + (uint32(s.RGBA.Pix[do+1])*inv)/255)
			s.RGBA.Pix[do+2] = ClampByteU32(sb + (uint32(s.RGBA.Pix[do+2])*inv)/255)
			s.RGBA.Pix[do+3] = ClampByteU32(sa + (uint32(s.RGBA.Pix[do+3])*inv)/255)
		}
	}
}

func (s *Surface) FillRoundedRect(rectBounds image.Rectangle, radius float32, col color.NRGBA) {
	if s.RGBA == nil || col.A == 0 {
		return
	}
	clipped := rectBounds.Intersect(s.RGBA.Bounds())
	if clipped.Empty() {
		return
	}
	dx := float32(rectBounds.Min.X - clipped.Min.X)
	dy := float32(rectBounds.Min.Y - clipped.Min.Y)
	s.ras.Reset(clipped.Dx(), clipped.Dy())
	s.ras.DrawOp = draw.Over
	addRoundedRectPath(&s.ras, dx, dy, dx+float32(rectBounds.Dx()), dy+float32(rectBounds.Dy()), radius, false)
	s.ras.Draw(s.RGBA, clipped, image.NewUniform(col), image.Point{})
}

func (s *Surface) StrokeRoundedRect(rectBounds image.Rectangle, radius, strokeW float32, col color.NRGBA) {
	if s.RGBA == nil || col.A == 0 || strokeW <= 0 {
		return
	}
	clipped := rectBounds.Intersect(s.RGBA.Bounds())
	if clipped.Empty() {
		return
	}
	ox := float32(rectBounds.Min.X - clipped.Min.X)
	oy := float32(rectBounds.Min.Y - clipped.Min.Y)
	w := float32(rectBounds.Dx())
	h := float32(rectBounds.Dy())
	innerR := radius - strokeW
	if innerR < 0 {
		innerR = 0
	}
	s.ras.Reset(clipped.Dx(), clipped.Dy())
	s.ras.DrawOp = draw.Over
	addRoundedRectPath(&s.ras, ox, oy, ox+w, oy+h, radius, false)
	if w > 2*strokeW && h > 2*strokeW {
		addRoundedRectPath(&s.ras, ox+strokeW, oy+strokeW, ox+w-strokeW, oy+h-strokeW, innerR, true)
	}
	s.ras.Draw(s.RGBA, clipped, image.NewUniform(col), image.Point{})
}

func (s *Surface) FillCircle(cx, cy, rad float32, col color.NRGBA) {
	if s.RGBA == nil || col.A == 0 || rad <= 0 {
		return
	}
	bounds := image.Rect(int(math.Floor(float64(cx-rad-1))), int(math.Floor(float64(cy-rad-1))), int(math.Ceil(float64(cx+rad+1))), int(math.Ceil(float64(cy+rad+1))))
	clipped := bounds.Intersect(s.RGBA.Bounds())
	if clipped.Empty() {
		return
	}
	s.ras.Reset(clipped.Dx(), clipped.Dy())
	s.ras.DrawOp = draw.Over
	addCirclePath(&s.ras, cx-float32(clipped.Min.X), cy-float32(clipped.Min.Y), rad, false)
	s.ras.Draw(s.RGBA, clipped, image.NewUniform(col), image.Point{})
}

func (s *Surface) StrokeCircle(cx, cy, rad, strokeW float32, col color.NRGBA) {
	if s.RGBA == nil || col.A == 0 || rad <= 0 || strokeW <= 0 {
		return
	}
	outer := rad + strokeW*0.5
	inner := rad - strokeW*0.5
	bounds := image.Rect(int(math.Floor(float64(cx-outer-1))), int(math.Floor(float64(cy-outer-1))), int(math.Ceil(float64(cx+outer+1))), int(math.Ceil(float64(cy+outer+1))))
	clipped := bounds.Intersect(s.RGBA.Bounds())
	if clipped.Empty() {
		return
	}
	lx := cx - float32(clipped.Min.X)
	ly := cy - float32(clipped.Min.Y)
	s.ras.Reset(clipped.Dx(), clipped.Dy())
	s.ras.DrawOp = draw.Over
	addCirclePath(&s.ras, lx, ly, outer, false)
	if inner > 0.25 {
		addCirclePath(&s.ras, lx, ly, inner, true)
	}
	s.ras.Draw(s.RGBA, clipped, image.NewUniform(col), image.Point{})
}

func (s *Surface) DrawHLine(x0, x1, y int, col color.NRGBA) {
	if s.RGBA == nil || y < 0 || y >= s.H || col.A == 0 {
		return
	}
	if x0 < 0 {
		x0 = 0
	}
	if x1 > s.W {
		x1 = s.W
	}
	sa := uint32(col.A)
	sr := (uint32(col.R) * sa) / 255
	sg := (uint32(col.G) * sa) / 255
	sb := (uint32(col.B) * sa) / 255
	inv := 255 - sa
	row := y * s.RGBA.Stride
	for x := x0; x < x1; x++ {
		off := row + x*4
		s.RGBA.Pix[off+0] = ClampByteU32(sr + (uint32(s.RGBA.Pix[off+0])*inv)/255)
		s.RGBA.Pix[off+1] = ClampByteU32(sg + (uint32(s.RGBA.Pix[off+1])*inv)/255)
		s.RGBA.Pix[off+2] = ClampByteU32(sb + (uint32(s.RGBA.Pix[off+2])*inv)/255)
		s.RGBA.Pix[off+3] = ClampByteU32(sa + (uint32(s.RGBA.Pix[off+3])*inv)/255)
	}
}

func (s *Surface) DrawImageLeftRounded(dstRect image.Rectangle, radius float32, src *image.RGBA) {
	if s.RGBA == nil || src == nil || dstRect.Empty() {
		return
	}
	clipped := dstRect.Intersect(s.RGBA.Bounds())
	if clipped.Empty() {
		return
	}
	w, h := dstRect.Dx(), dstRect.Dy()
	mask := s.EnsureIconMask(w, h)
	s.ras.Reset(w, h)
	s.ras.DrawOp = draw.Src
	if radius > float32(w)*0.5 {
		radius = float32(w) * 0.5
	}
	if radius > float32(h)*0.5 {
		radius = float32(h) * 0.5
	}
	const k = float32(0.55228475)
	kr := radius * k
	ras := &s.ras
	ras.MoveTo(radius, 0)
	ras.LineTo(float32(w), 0)
	ras.LineTo(float32(w), float32(h))
	ras.LineTo(radius, float32(h))
	ras.CubeTo(radius-kr, float32(h), 0, float32(h)-radius+kr, 0, float32(h)-radius)
	ras.LineTo(0, radius)
	ras.CubeTo(0, radius-kr, radius-kr, 0, radius, 0)
	ras.ClosePath()
	ras.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	ras.DrawOp = draw.Over

	srcW, srcH := src.Bounds().Dx(), src.Bounds().Dy()
	for y := clipped.Min.Y; y < clipped.Max.Y; y++ {
		sy := y - dstRect.Min.Y
		if sy < 0 || sy >= srcH {
			continue
		}
		dstRow := y * s.RGBA.Stride
		srcRow := sy * src.Stride
		mRow := sy * mask.Stride
		for x := clipped.Min.X; x < clipped.Max.X; x++ {
			sx := x - dstRect.Min.X
			if sx < 0 || sx >= srcW {
				continue
			}
			cov := uint32(mask.Pix[mRow+sx])
			if cov == 0 {
				continue
			}
			so := srcRow + sx*4
			sa := (uint32(src.Pix[so+3]) * cov) / 255
			if sa == 0 {
				continue
			}
			sr := (uint32(src.Pix[so+0]) * sa) / 255
			sg := (uint32(src.Pix[so+1]) * sa) / 255
			sb := (uint32(src.Pix[so+2]) * sa) / 255
			inv := 255 - sa
			do := dstRow + x*4
			s.RGBA.Pix[do+0] = ClampByteU32(sr + (uint32(s.RGBA.Pix[do+0])*inv)/255)
			s.RGBA.Pix[do+1] = ClampByteU32(sg + (uint32(s.RGBA.Pix[do+1])*inv)/255)
			s.RGBA.Pix[do+2] = ClampByteU32(sb + (uint32(s.RGBA.Pix[do+2])*inv)/255)
			s.RGBA.Pix[do+3] = ClampByteU32(sa + (uint32(s.RGBA.Pix[do+3])*inv)/255)
		}
	}
}

func addRoundedRectPath(ras *vector.Rasterizer, x0, y0, x1, y1, r float32, ccw bool) {
	w := x1 - x0
	h := y1 - y0
	if w <= 0 || h <= 0 {
		return
	}
	if r < 0 {
		r = 0
	}
	if r > w*0.5 {
		r = w * 0.5
	}
	if r > h*0.5 {
		r = h * 0.5
	}
	if r <= 0.01 {
		if !ccw {
			ras.MoveTo(x0, y0)
			ras.LineTo(x1, y0)
			ras.LineTo(x1, y1)
			ras.LineTo(x0, y1)
			ras.ClosePath()
		} else {
			ras.MoveTo(x0, y0)
			ras.LineTo(x0, y1)
			ras.LineTo(x1, y1)
			ras.LineTo(x1, y0)
			ras.ClosePath()
		}
		return
	}
	const k = float32(0.55228475)
	kr := r * k
	if !ccw {
		ras.MoveTo(x0+r, y0)
		ras.LineTo(x1-r, y0)
		ras.CubeTo(x1-r+kr, y0, x1, y0+r-kr, x1, y0+r)
		ras.LineTo(x1, y1-r)
		ras.CubeTo(x1, y1-r+kr, x1-r+kr, y1, x1-r, y1)
		ras.LineTo(x0+r, y1)
		ras.CubeTo(x0+r-kr, y1, x0, y1-r+kr, x0, y1-r)
		ras.LineTo(x0, y0+r)
		ras.CubeTo(x0, y0+r-kr, x0+r-kr, y0, x0+r, y0)
		ras.ClosePath()
	} else {
		ras.MoveTo(x0+r, y0)
		ras.CubeTo(x0+r-kr, y0, x0, y0+r-kr, x0, y0+r)
		ras.LineTo(x0, y1-r)
		ras.CubeTo(x0, y1-r+kr, x0+r-kr, y1, x0+r, y1)
		ras.LineTo(x1-r, y1)
		ras.CubeTo(x1-r+kr, y1, x1, y1-r+kr, x1, y1-r)
		ras.LineTo(x1, y0+r)
		ras.CubeTo(x1, y0+r-kr, x1-r+kr, y0, x1-r, y0)
		ras.ClosePath()
	}
}

func addCirclePath(ras *vector.Rasterizer, cx, cy, r float32, ccw bool) {
	if r <= 0 {
		return
	}
	const k = float32(0.55228475)
	kr := r * k
	if !ccw {
		ras.MoveTo(cx+r, cy)
		ras.CubeTo(cx+r, cy+kr, cx+kr, cy+r, cx, cy+r)
		ras.CubeTo(cx-kr, cy+r, cx-r, cy+kr, cx-r, cy)
		ras.CubeTo(cx-r, cy-kr, cx-kr, cy-r, cx, cy-r)
		ras.CubeTo(cx+kr, cy-r, cx+r, cy-kr, cx+r, cy)
		ras.ClosePath()
	} else {
		ras.MoveTo(cx+r, cy)
		ras.CubeTo(cx+r, cy-kr, cx+kr, cy-r, cx, cy-r)
		ras.CubeTo(cx-kr, cy-r, cx-r, cy-kr, cx-r, cy)
		ras.CubeTo(cx-r, cy+kr, cx-kr, cy+r, cx, cy+r)
		ras.CubeTo(cx+kr, cy+r, cx+r, cy+kr, cx+r, cy)
		ras.ClosePath()
	}
}
