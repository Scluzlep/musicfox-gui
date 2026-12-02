package overlaydraw

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/vector"
)

type IconKind int

const (
	IconNone IconKind = iota
	IconNote
	IconPrev
	IconPlay
	IconPause
	IconNext
	IconHeartFilled
	IconHeartOutline
	IconVolumeUp
	IconVolumeDown
	IconVolumeOff
	IconLoop
	IconSingle
	IconShuffle
	IconOrderList
	IconChevronRight
	IconCheck
	IconWindowMode
	IconLyricBadge
	IconLock
	IconUnlock
	IconSettingsGear
	IconPowerQuit
	IconPlaylistQueue
	IconCloseCross
	IconRestoreBox
)

func addStrokeCapsule(ras *vector.Rasterizer, x0, y0, x1, y1, width float32) {
	if width <= 0 {
		return
	}
	r := width * 0.5
	dx := x1 - x0
	dy := y1 - y0
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length < 0.001 {
		addCirclePath(ras, x0, y0, r, false)
		return
	}
	nx := -dy / length * r
	ny := dx / length * r
	ras.MoveTo(x0+nx, y0+ny)
	ras.LineTo(x1+nx, y1+ny)
	ras.LineTo(x1-nx, y1-ny)
	ras.LineTo(x0-nx, y0-ny)
	ras.ClosePath()
	addCirclePath(ras, x0, y0, r, false)
	addCirclePath(ras, x1, y1, r, false)
}

func addStrokePolyline(ras *vector.Rasterizer, pts [][2]float32, width float32, closed bool) {
	if len(pts) < 2 {
		return
	}
	for i := 0; i < len(pts)-1; i++ {
		addStrokeCapsule(ras, pts[i][0], pts[i][1], pts[i+1][0], pts[i+1][1], width)
	}
	if closed && len(pts) > 2 {
		last := pts[len(pts)-1]
		addStrokeCapsule(ras, last[0], last[1], pts[0][0], pts[0][1], width)
	}
}

func addStrokeArc(ras *vector.Rasterizer, cx, cy, rad, startRad, endRad, width float32, steps int) {
	if steps < 4 {
		steps = 4
	}
	pts := make([][2]float32, 0, steps+1)
	for i := 0; i <= steps; i++ {
		t := float32(i) / float32(steps)
		ang := float64(startRad + (endRad-startRad)*t)
		pts = append(pts, [2]float32{
			cx + rad*float32(math.Cos(ang)),
			cy + rad*float32(math.Sin(ang)),
		})
	}
	addStrokePolyline(ras, pts, width, false)
}

func addGearOuterPath(ras *vector.Rasterizer, cx, cy, innerR, outerR float32, teeth int) {
	total := teeth * 4
	for i := 0; i < total; i++ {
		phase := i % 4
		ang := (float64(i) / float64(total)) * 2 * math.Pi
		var r float32
		switch phase {
		case 0:
			r = innerR
			ang -= 0.04
		case 1:
			r = outerR
			ang += 0.04
		case 2:
			r = outerR
			ang -= 0.04
		case 3:
			r = innerR
			ang += 0.04
		}
		x := cx + r*float32(math.Cos(ang))
		y := cy + r*float32(math.Sin(ang))
		if i == 0 {
			ras.MoveTo(x, y)
		} else {
			ras.LineTo(x, y)
		}
	}
	ras.ClosePath()
}

func (s *Surface) DrawIcon(fonts *FontSet, kind IconKind, box image.Rectangle, col color.NRGBA) {
	if s.RGBA == nil || col.A == 0 || box.Empty() || kind == IconNone {
		return
	}
	if kind == IconLyricBadge {
		r := float32(box.Dx()) * 0.22
		sw := float32(box.Dx()) * 0.095
		if sw < 1.2 {
			sw = 1.2
		}
		inset := int(math.Round(float64(box.Dx()) * 0.08))
		badgeRect := image.Rect(box.Min.X+inset, box.Min.Y+inset, box.Max.X-inset, box.Max.Y-inset)
		s.StrokeRoundedRect(badgeRect, r, sw, col)
		if fonts != nil && fonts.Badge != nil {
			fonts.DrawText(s, fonts.Badge, "词", badgeRect, col, AlignCenter)
		}
		return
	}

	w, h := box.Dx(), box.Dy()
	sz := float32(w)
	if float32(h) < sz {
		sz = float32(h)
	}
	if sz < 6 {
		return
	}
	ox := (float32(w) - sz) * 0.5
	oy := (float32(h) - sz) * 0.5

	ras := &s.ras
	ras.Reset(w, h)
	ras.DrawOp = draw.Src
	sw := sz * 0.105
	if sw < 1.35 {
		sw = 1.35
	}

	pt := func(nx, ny float32) (float32, float32) {
		return ox + nx*sz, oy + ny*sz
	}
	seg := func(x0, y0, x1, y1, width float32) {
		ax, ay := pt(x0, y0)
		bx, by := pt(x1, y1)
		addStrokeCapsule(ras, ax, ay, bx, by, width)
	}

	switch kind {
	case IconNote:
		addCirclePath(ras, ox+sz*0.30, oy+sz*0.74, sz*0.135, false)
		addCirclePath(ras, ox+sz*0.72, oy+sz*0.66, sz*0.135, false)
		seg(0.40, 0.72, 0.40, 0.24, sw)
		seg(0.82, 0.64, 0.82, 0.16, sw)
		x0, y0 := pt(0.38, 0.23)
		x1, y1 := pt(0.84, 0.15)
		x2, y2 := pt(0.84, 0.28)
		x3, y3 := pt(0.38, 0.36)
		ras.MoveTo(x0, y0)
		ras.LineTo(x1, y1)
		ras.LineTo(x2, y2)
		ras.LineTo(x3, y3)
		ras.ClosePath()

	case IconPrev:
		x0, y0 := pt(0.20, 0.22)
		x1, y1 := pt(0.31, 0.78)
		addRoundedRectPath(ras, x0, y0, x1, y1, sz*0.04, false)
		tx0, ty0 := pt(0.80, 0.21)
		tx1, ty1 := pt(0.80, 0.79)
		tx2, ty2 := pt(0.35, 0.50)
		ras.MoveTo(tx0, ty0)
		ras.LineTo(tx1, ty1)
		ras.LineTo(tx2, ty2)
		ras.ClosePath()

	case IconPlay:
		tx0, ty0 := pt(0.28, 0.17)
		tx1, ty1 := pt(0.84, 0.50)
		tx2, ty2 := pt(0.28, 0.83)
		ras.MoveTo(tx0, ty0)
		ras.LineTo(tx1, ty1)
		ras.LineTo(tx2, ty2)
		ras.ClosePath()

	case IconPause:
		r := sz * 0.05
		addRoundedRectPath(ras, ox+sz*0.24, oy+sz*0.19, ox+sz*0.42, oy+sz*0.81, r, false)
		addRoundedRectPath(ras, ox+sz*0.58, oy+sz*0.19, ox+sz*0.76, oy+sz*0.81, r, false)

	case IconNext:
		tx0, ty0 := pt(0.20, 0.21)
		tx1, ty1 := pt(0.65, 0.50)
		tx2, ty2 := pt(0.20, 0.79)
		ras.MoveTo(tx0, ty0)
		ras.LineTo(tx1, ty1)
		ras.LineTo(tx2, ty2)
		ras.ClosePath()
		x0, y0 := pt(0.69, 0.22)
		x1, y1 := pt(0.80, 0.78)
		addRoundedRectPath(ras, x0, y0, x1, y1, sz*0.04, false)

	case IconHeartFilled:
		ras.MoveTo(ox+sz*0.50, oy+sz*0.84)
		ras.CubeTo(ox+sz*0.14, oy+sz*0.62, ox+sz*0.10, oy+sz*0.35, ox+sz*0.24, oy+sz*0.23)
		ras.CubeTo(ox+sz*0.36, oy+sz*0.14, ox+sz*0.50, oy+sz*0.21, ox+sz*0.50, oy+sz*0.31)
		ras.CubeTo(ox+sz*0.50, oy+sz*0.21, ox+sz*0.64, oy+sz*0.14, ox+sz*0.76, oy+sz*0.23)
		ras.CubeTo(ox+sz*0.90, oy+sz*0.35, ox+sz*0.86, oy+sz*0.62, ox+sz*0.50, oy+sz*0.84)
		ras.ClosePath()

	case IconHeartOutline:
		pts := [][2]float32{
			{ox + sz*0.50, oy + sz*0.81},
			{ox + sz*0.25, oy + sz*0.60},
			{ox + sz*0.17, oy + sz*0.42},
			{ox + sz*0.22, oy + sz*0.26},
			{ox + sz*0.35, oy + sz*0.21},
			{ox + sz*0.50, oy + sz*0.31},
			{ox + sz*0.65, oy + sz*0.21},
			{ox + sz*0.78, oy + sz*0.26},
			{ox + sz*0.83, oy + sz*0.42},
			{ox + sz*0.75, oy + sz*0.60},
		}
		addStrokePolyline(ras, pts, sw*0.92, true)

	case IconVolumeUp, IconVolumeDown, IconVolumeOff:
		ras.MoveTo(ox+sz*0.15, oy+sz*0.39)
		ras.LineTo(ox+sz*0.32, oy+sz*0.39)
		ras.LineTo(ox+sz*0.53, oy+sz*0.21)
		ras.LineTo(ox+sz*0.53, oy+sz*0.79)
		ras.LineTo(ox+sz*0.32, oy+sz*0.61)
		ras.LineTo(ox+sz*0.15, oy+sz*0.61)
		ras.ClosePath()
		if kind == IconVolumeDown || kind == IconVolumeUp {
			addStrokeArc(ras, ox+sz*0.55, oy+sz*0.50, sz*0.18, -0.78, 0.78, sw*0.9, 10)
		}
		if kind == IconVolumeUp {
			addStrokeArc(ras, ox+sz*0.55, oy+sz*0.50, sz*0.32, -0.82, 0.82, sw*0.9, 12)
		}
		if kind == IconVolumeOff {
			seg(0.65, 0.36, 0.86, 0.64, sw*0.95)
			seg(0.86, 0.36, 0.65, 0.64, sw*0.95)
		}

	case IconLoop, IconSingle:
		seg(0.22, 0.52, 0.22, 0.44, sw*0.90)
		addStrokeArc(ras, ox+sz*0.34, oy+sz*0.44, sz*0.12, math.Pi, math.Pi*1.5, sw*0.90, 8)
		seg(0.34, 0.32, 0.78, 0.32, sw*0.90)
		seg(0.68, 0.22, 0.80, 0.32, sw*0.85)
		seg(0.68, 0.42, 0.80, 0.32, sw*0.85)

		seg(0.78, 0.48, 0.78, 0.56, sw*0.90)
		addStrokeArc(ras, ox+sz*0.66, oy+sz*0.56, sz*0.12, 0, math.Pi*0.5, sw*0.90, 8)
		seg(0.66, 0.68, 0.22, 0.68, sw*0.90)
		seg(0.32, 0.58, 0.20, 0.68, sw*0.85)
		seg(0.32, 0.78, 0.20, 0.68, sw*0.85)

		if kind == IconSingle {
			seg(0.51, 0.40, 0.51, 0.60, sw*0.88)
			seg(0.45, 0.45, 0.51, 0.40, sw*0.82)
		}

	case IconShuffle:
		addStrokePolyline(ras, [][2]float32{
			{ox + sz*0.16, oy + sz*0.31},
			{ox + sz*0.36, oy + sz*0.31},
			{ox + sz*0.64, oy + sz*0.69},
			{ox + sz*0.83, oy + sz*0.69},
		}, sw*0.9, false)
		addStrokePolyline(ras, [][2]float32{
			{ox + sz*0.16, oy + sz*0.69},
			{ox + sz*0.36, oy + sz*0.69},
			{ox + sz*0.64, oy + sz*0.31},
			{ox + sz*0.83, oy + sz*0.31},
		}, sw*0.9, false)
		seg(0.73, 0.21, 0.85, 0.31, sw*0.85)
		seg(0.73, 0.41, 0.85, 0.31, sw*0.85)
		seg(0.73, 0.59, 0.85, 0.69, sw*0.85)
		seg(0.73, 0.79, 0.85, 0.69, sw*0.85)

	case IconOrderList:
		seg(0.20, 0.28, 0.80, 0.28, sw*0.95)
		seg(0.20, 0.50, 0.80, 0.50, sw*0.95)
		seg(0.20, 0.72, 0.62, 0.72, sw*0.95)
		seg(0.72, 0.63, 0.82, 0.72, sw*0.85)
		seg(0.72, 0.81, 0.82, 0.72, sw*0.85)

	case IconChevronRight:
		seg(0.36, 0.24, 0.64, 0.50, sw*0.95)
		seg(0.64, 0.50, 0.36, 0.76, sw*0.95)

	case IconCheck:
		seg(0.20, 0.52, 0.41, 0.74, sw*1.05)
		seg(0.41, 0.74, 0.82, 0.28, sw*1.05)

	case IconWindowMode:
		addRoundedRectPath(ras, ox+sz*0.14, oy+sz*0.18, ox+sz*0.86, oy+sz*0.82, sz*0.12, false)
		innerInset := sw * 0.95
		addRoundedRectPath(ras, ox+sz*0.14+innerInset, oy+sz*0.18+innerInset, ox+sz*0.86-innerInset, oy+sz*0.82-innerInset, sz*0.06, true)
		addRoundedRectPath(ras, ox+sz*0.25, oy+sz*0.50, ox+sz*0.54, oy+sz*0.72, sz*0.04, false)

	case IconLock, IconUnlock:
		addRoundedRectPath(ras, ox+sz*0.22, oy+sz*0.44, ox+sz*0.78, oy+sz*0.86, sz*0.09, false)
		addCirclePath(ras, ox+sz*0.50, oy+sz*0.64, sz*0.075, true)
		if kind == IconLock {
			addStrokeArc(ras, ox+sz*0.50, oy+sz*0.36, sz*0.17, math.Pi, math.Pi*2, sw*0.95, 12)
			seg(0.33, 0.36, 0.33, 0.46, sw*0.95)
			seg(0.67, 0.36, 0.67, 0.46, sw*0.95)
		} else {
			addStrokeArc(ras, ox+sz*0.58, oy+sz*0.32, sz*0.17, math.Pi, math.Pi*1.95, sw*0.95, 12)
			seg(0.41, 0.32, 0.41, 0.46, sw*0.95)
		}

	case IconSettingsGear:
		cx, cy := ox+sz*0.50, oy+sz*0.50
		addGearOuterPath(ras, cx, cy, sz*0.30, sz*0.41, 8)
		addCirclePath(ras, cx, cy, sz*0.15, true)

	case IconPowerQuit:
		addStrokeArc(ras, ox+sz*0.50, oy+sz*0.53, sz*0.30, -math.Pi/2+0.52, math.Pi*1.5-0.52, sw, 20)
		seg(0.50, 0.16, 0.50, 0.48, sw)

	case IconPlaylistQueue:
		seg(0.18, 0.27, 0.82, 0.27, sw*0.95)
		seg(0.18, 0.50, 0.82, 0.50, sw*0.95)
		seg(0.18, 0.73, 0.82, 0.73, sw*0.95)

	case IconCloseCross:
		seg(0.24, 0.24, 0.76, 0.76, sw)
		seg(0.76, 0.24, 0.24, 0.76, sw)

	case IconRestoreBox:
		addRoundedRectPath(ras, ox+sz*0.21, oy+sz*0.21, ox+sz*0.79, oy+sz*0.79, sz*0.09, false)
		ins := sw * 0.92
		addRoundedRectPath(ras, ox+sz*0.21+ins, oy+sz*0.21+ins, ox+sz*0.79-ins, oy+sz*0.79-ins, sz*0.04, true)
	}

	mask := s.EnsureIconMask(w, h)
	ras.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	ras.DrawOp = draw.Over
	s.CompositeAlphaMask(box, mask, col)
}
