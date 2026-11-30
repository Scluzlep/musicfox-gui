// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"image"
	"image/color"
	"image/draw"

	"gioui.org/internal/f32color"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"golang.org/x/exp/shiny/iconvg"
)

const iconCacheSlots = 32

type iconCacheEntry struct {
	op    paint.ImageOp
	size  int
	color color.NRGBA
}

type Icon struct {
	src []byte
	// Cached values.
	meta    iconvg.Metadata
	hasMeta bool
	rast    iconvg.Rasterizer
	entries [iconCacheSlots]iconCacheEntry
	count   int
}

const defaultIconSize = unit.Dp(24)

// NewIcon returns a new Icon from IconVG data.
func NewIcon(data []byte) (*Icon, error) {
	m, err := iconvg.DecodeMetadata(data)
	if err != nil {
		return nil, err
	}
	return &Icon{src: data, meta: m, hasMeta: true}, nil
}

// Layout displays the icon with its size set to the X minimum constraint.
func (ic *Icon) Layout(gtx layout.Context, color color.NRGBA) layout.Dimensions {
	sz := gtx.Constraints.Min.X
	if sz == 0 {
		sz = gtx.Dp(defaultIconSize)
	}
	size := gtx.Constraints.Constrain(image.Pt(sz, sz))
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()

	ico := ic.image(size.X, color)
	ico.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return layout.Dimensions{
		Size: ico.Size(),
	}
}

func (ic *Icon) image(sz int, color color.NRGBA) paint.ImageOp {
	if sz <= 0 {
		return paint.ImageOp{}
	}
	for i := 0; i < ic.count; i++ {
		if ic.entries[i].size == sz && ic.entries[i].color == color {
			op := ic.entries[i].op
			if i > 0 {
				hit := ic.entries[i]
				copy(ic.entries[1:i+1], ic.entries[0:i])
				ic.entries[0] = hit
			}
			return op
		}
	}
	if !ic.hasMeta {
		m, _ := iconvg.DecodeMetadata(ic.src)
		ic.meta = m
		ic.hasMeta = true
	}
	m := ic.meta
	dx, dy := m.ViewBox.AspectRatio()
	img := image.NewRGBA(image.Rectangle{Max: image.Point{X: sz, Y: int(float32(sz) * dy / dx)}})
	ic.rast.SetDstImage(img, img.Bounds(), draw.Src)
	m.Palette[0] = f32color.NRGBAToLinearRGBA(color)
	iconvg.Decode(&ic.rast, ic.src, &iconvg.DecodeOptions{
		Palette: &m.Palette,
	})
	op := paint.NewImageOp(img)
	limit := ic.count
	if limit >= iconCacheSlots {
		limit = iconCacheSlots - 1
	}
	if limit > 0 {
		copy(ic.entries[1:limit+1], ic.entries[0:limit])
	}
	ic.entries[0] = iconCacheEntry{
		op:    op,
		size:  sz,
		color: color,
	}
	if ic.count < iconCacheSlots {
		ic.count++
	}
	return op
}
