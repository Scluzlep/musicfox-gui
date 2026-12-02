package overlaydraw

import (
	"image"
	"image/color"
	"math"

	"golang.org/x/image/font/sfnt"
)

type OutlineOffset struct {
	DX, DY int
	Weight uint16
}

type LyricStyle struct {
	Width          int
	FontSize       float32
	FontWeight     int
	DPI            float32
	DoubleLine     bool
	OutlineEnabled bool
	OutlineWidth   int
	Highlight      color.NRGBA
	Normal         color.NRGBA
	Sub            color.NRGBA
	Outline        color.NRGBA
	RegFont        *sfnt.Font
	BoldFont       *sfnt.Font
}

type LyricState struct {
	Line1      string
	Line2      string
	SweepRatio float64
	Locked     bool
	DoubleLine bool
	Playing    bool
}

type LyricLayout struct {
	Width         int
	Height        int
	Line1H        int
	SubH          int
	LineGap       int
	OutlinePad    int
	OutlineKernel []OutlineOffset
	MainSlot      *FontSlot
	SubSlot       *FontSlot
}

func BuildOutlineKernel(width int, dpiScale float32) ([]OutlineOffset, int) {
	if width <= 0 {
		return nil, 0
	}
	if width > 5 {
		width = 5
	}
	if dpiScale <= 0 {
		dpiScale = 1.0
	}
	r := float64(width) * float64(dpiScale)
	rInt := int(math.Ceil(r))
	if rInt < 1 {
		rInt = 1
	}
	var out []OutlineOffset
	for dy := -rInt; dy <= rInt; dy++ {
		for dx := -rInt; dx <= rInt; dx++ {
			if dx == 0 && dy == 0 {
				continue
			}
			d := math.Hypot(float64(dx), float64(dy))
			if d > r+0.45 {
				continue
			}
			w := 1.0
			if d > r-0.55 {
				w = (r + 0.45 - d)
				if w < 0 {
					w = 0
				}
				if w > 1 {
					w = 1
				}
			}
			wt := uint16(math.Round(w * 255.0))
			if wt > 0 {
				out = append(out, OutlineOffset{DX: dx, DY: dy, Weight: wt})
			}
		}
	}
	return out, rInt + 1
}

func ComputeLyricLayout(st LyricStyle, maxScreenW int) LyricLayout {
	dpi := st.DPI
	if dpi <= 0 {
		dpi = 1.0
	}
	fontSize := st.FontSize
	if fontSize <= 0 {
		fontSize = 24
	}
	w := int(float32(st.Width) * dpi)
	if w <= 0 {
		if maxScreenW > 40 {
			w = maxScreenW - 40
		} else {
			w = 1100
		}
	}
	if maxScreenW > 0 && w > maxScreenW {
		w = maxScreenW
	}
	if minW := DpPx(360, dpi); w < minW {
		w = minW
	}

	pxMain := int(fontSize * dpi * 1.42)
	pxSub := int(fontSize * dpi * 0.80 * 1.42)
	if pxMain < 12 {
		pxMain = 12
	}
	if pxSub < 10 {
		pxSub = 10
	}

	b := loadBarlowSFNT()
	primary := st.RegFont
	if st.FontWeight >= 600 && st.BoldFont != nil {
		primary = st.BoldFont
	}
	subPrimary := st.RegFont
	if subPrimary == nil {
		subPrimary = st.BoldFont
	}
	mainSlot := newFontSlot(primary, b[1], pxMain)
	subSlot := newFontSlot(subPrimary, b[0], pxSub)

	var kernel []OutlineOffset
	pad := 0
	if st.OutlineEnabled && st.OutlineWidth > 0 {
		kernel, pad = BuildOutlineKernel(st.OutlineWidth, dpi)
	}
	padBottom := DpPx(5, dpi)
	if pad+2 > padBottom {
		padBottom = pad + 2
	}
	gap := DpPx(2, dpi)
	if gap < 2 {
		gap = 2
	}

	h := 1 + mainSlot.height + padBottom + 2
	if st.DoubleLine {
		h = 1 + mainSlot.height + gap + subSlot.height + padBottom + 2
	}

	return LyricLayout{
		Width:         w,
		Height:        h,
		Line1H:        mainSlot.height,
		SubH:          subSlot.height,
		LineGap:       gap,
		OutlinePad:    pad,
		OutlineKernel: kernel,
		MainSlot:      mainSlot,
		SubSlot:       subSlot,
	}
}

func (l *LyricLayout) Close() {
	if l == nil {
		return
	}
	l.MainSlot.Close()
	l.SubSlot.Close()
	l.MainSlot, l.SubSlot = nil, nil
}

// RenderDesktopLyric renders the desktop lyric frame onto surf (premultiplied RGBA).
func RenderDesktopLyric(surf *Surface, mask *image.Alpha, layout LyricLayout, style LyricStyle, st LyricState) {
	if surf == nil || !surf.EnsureSize(layout.Width, layout.Height) {
		return
	}
	surf.Clear()

	line1 := st.Line1
	line2 := st.Line2
	if !st.DoubleLine {
		line2 = ""
	}
	if line1 == "" && line2 == "" && !st.Locked {
		line1 = "拖动移动 · 滚轮调字号 · 右键/托盘/热键锁定"
	}

	w, h := layout.Width, layout.Height
	if mask == nil || mask.Bounds().Dx() != w || mask.Bounds().Dy() != h {
		mask = image.NewAlpha(image.Rect(0, 0, w, h))
	} else {
		clear(mask.Pix)
	}

	clipRect := image.Rect(4, 0, w-4, h)
	textX1, textW1 := 8, 0
	if line1 != "" && layout.MainSlot != nil {
		tw, _ := MeasureString(layout.MainSlot, line1)
		textW1 = tw
		textX1 = (w - tw) / 2
		if textX1 < 8 {
			textX1 = 8
		}
		DrawTextAlpha(mask, layout.MainSlot, line1, textX1, 1, clipRect)
	}
	splitY := 1 + layout.Line1H + 1
	if line2 != "" && layout.SubSlot != nil {
		tw2, _ := MeasureString(layout.SubSlot, line2)
		tx2 := (w - tw2) / 2
		if tx2 < 8 {
			tx2 = 8
		}
		DrawTextAlpha(mask, layout.SubSlot, line2, tx2, 1+layout.Line1H+layout.LineGap, clipRect)
	}

	hr, hg, hb := uint32(style.Highlight.R), uint32(style.Highlight.G), uint32(style.Highlight.B)
	nr, ng, nb := uint32(style.Normal.R), uint32(style.Normal.G), uint32(style.Normal.B)
	sr, sg, sb := uint32(style.Sub.R), uint32(style.Sub.G), uint32(style.Sub.B)
	or, og, ob := uint32(style.Outline.R), uint32(style.Outline.G), uint32(style.Outline.B)

	pix := surf.RGBA.Pix
	if !st.Locked {
		br := (hr * 220) / 255
		bg := (hg * 220) / 255
		bb := (hb * 220) / 255
		for y := 0; y < h; y++ {
			isBorder := y < 2 || y >= h-2
			row := y * w
			for x := 0; x < w; x++ {
				off := (row + x) * 4
				isResizeGrip := (x < 4 || x >= w-4) && (y >= h/4 && y <= (h*3)/4)
				if isBorder || x < 2 || x >= w-2 || isResizeGrip {
					pix[off+0] = uint8(br)
					pix[off+1] = uint8(bg)
					pix[off+2] = uint8(bb)
					pix[off+3] = 220
				} else {
					pix[off+0] = 16
					pix[off+1] = 16
					pix[off+2] = 19
					pix[off+3] = 175
				}
			}
		}
	}

	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		row := y * mask.Stride
		for x := 0; x < w; x++ {
			if mask.Pix[row+x] > 0 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < minX || maxY < minY {
		return
	}

	sweepX := textX1 + int(float64(textW1)*st.SweepRatio)
	useOutline := style.OutlineEnabled && style.OutlineWidth > 0 && len(layout.OutlineKernel) > 0
	if useOutline {
		pad := layout.OutlinePad
		if pad < 2 {
			pad = 2
		}
		if minX -= pad; minX < 0 {
			minX = 0
		}
		if minY -= pad; minY < 0 {
			minY = 0
		}
		if maxX += pad + 2; maxX >= w {
			maxX = w - 1
		}
		if maxY += pad + 2; maxY >= h {
			maxY = h - 1
		}
	}

	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			ga := mask.Pix[y*mask.Stride+x]
			var outAlpha, shadAlpha uint32
			if useOutline {
				for _, k := range layout.OutlineKernel {
					nx, ny := x+k.DX, y+k.DY
					if nx >= 0 && nx < w && ny >= 0 && ny < h {
						v := (uint32(mask.Pix[ny*mask.Stride+nx]) * uint32(k.Weight)) / 255
						if v > outAlpha {
							outAlpha = v
						}
					}
				}
				if x >= 2 && y >= 2 {
					shadAlpha = (uint32(mask.Pix[(y-2)*mask.Stride+(x-2)]) * 170) / 255
				}
			}
			if ga == 0 && outAlpha == 0 && shadAlpha == 0 {
				continue
			}

			off := y*surf.RGBA.Stride + x*4
			dstR := uint32(pix[off+0])
			dstG := uint32(pix[off+1])
			dstB := uint32(pix[off+2])
			dstA := uint32(pix[off+3])

			if shadAlpha > 0 {
				inv := 255 - shadAlpha
				dstR = (dstR * inv) / 255
				dstG = (dstG * inv) / 255
				dstB = (dstB * inv) / 255
				dstA = shadAlpha + (dstA*inv)/255
			}
			if outAlpha > 0 {
				oa := (outAlpha * 238) / 255
				inv := 255 - oa
				dstR = (or*oa)/255 + (dstR*inv)/255
				dstG = (og*oa)/255 + (dstG*inv)/255
				dstB = (ob*oa)/255 + (dstB*inv)/255
				dstA = oa + (dstA*inv)/255
			}
			if ga > 0 {
				var fgR, fgG, fgB uint32
				if y < splitY {
					if x <= sweepX-2 {
						fgR, fgG, fgB = hr, hg, hb
					} else if x >= sweepX+2 {
						fgR, fgG, fgB = nr, ng, nb
					} else {
						t := uint32(x - (sweepX - 2))
						fgR = (hr*(4-t) + nr*t) / 4
						fgG = (hg*(4-t) + ng*t) / 4
						fgB = (hb*(4-t) + nb*t) / 4
					}
				} else {
					fgR, fgG, fgB = sr, sg, sb
				}
				g32 := uint32(ga)
				inv := 255 - g32
				dstR = (fgR*g32)/255 + (dstR*inv)/255
				dstG = (fgG*g32)/255 + (dstG*inv)/255
				dstB = (fgB*g32)/255 + (dstB*inv)/255
				dstA = g32 + (dstA*inv)/255
			}

			if dstA > 255 {
				dstA = 255
			}
			if dstR > dstA {
				dstR = dstA
			}
			if dstG > dstA {
				dstG = dstA
			}
			if dstB > dstA {
				dstB = dstA
			}
			pix[off+0] = uint8(dstR)
			pix[off+1] = uint8(dstG)
			pix[off+2] = uint8(dstB)
			pix[off+3] = uint8(dstA)
		}
	}
}
