package ui

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

type Icons struct {
	Search         *widget.Icon
	ChevronLeft    *widget.Icon
	ChevronRight   *widget.Icon
	Play           *widget.Icon
	Pause          *widget.Icon
	Prev           *widget.Icon
	Next           *widget.Icon
	PlaylistPlay   *widget.Icon
	Shuffle        *widget.Icon
	Repeat         *widget.Icon
	RepeatOne      *widget.Icon
	VolumeUp       *widget.Icon
	QueueMusic     *widget.Icon
	Favorite       *widget.Icon
	FavoriteBorder *widget.Icon
	Settings       *widget.Icon
	Lock           *widget.Icon
	LockOpen       *widget.Icon
	CloudQueue     *widget.Icon
	Add            *widget.Icon
	Clear          *widget.Icon
	ExpandLess     *widget.Icon
	ExpandMore     *widget.Icon
	ExitToApp      *widget.Icon
	Refresh        *widget.Icon
	Audiotrack     *widget.Icon
	Fullscreen     *widget.Icon
	FullscreenExit *widget.Icon
	VolumeOff      *widget.Icon
	VolumeDown     *widget.Icon
	Schedule       *widget.Icon
	SwapVert       *widget.Icon
	Album          *widget.Icon
	Person         *widget.Icon
	Check          *widget.Icon
	Locate         *widget.Icon
	MoreVert       *widget.Icon
	Home           *widget.Icon
	Explore        *widget.Icon
	LibraryMusic   *widget.Icon
	Delete         *widget.Icon
}

func mustNewIcon(data []byte) *widget.Icon {
	ic, err := widget.NewIcon(data)
	if err != nil {
		panic(err)
	}
	return ic
}

func NewIcons() *Icons {
	return &Icons{
		Search:         mustNewIcon(icons.ActionSearch),
		ChevronLeft:    mustNewIcon(icons.NavigationChevronLeft),
		ChevronRight:   mustNewIcon(icons.NavigationChevronRight),
		Play:           mustNewIcon(icons.AVPlayArrow),
		Pause:          mustNewIcon(icons.AVPause),
		Prev:           mustNewIcon(icons.AVSkipPrevious),
		Next:           mustNewIcon(icons.AVSkipNext),
		PlaylistPlay:   mustNewIcon(icons.AVPlaylistPlay),
		Shuffle:        mustNewIcon(icons.AVShuffle),
		Repeat:         mustNewIcon(icons.AVRepeat),
		RepeatOne:      mustNewIcon(icons.AVRepeatOne),
		VolumeUp:       mustNewIcon(icons.AVVolumeUp),
		QueueMusic:     mustNewIcon(icons.AVQueueMusic),
		Favorite:       mustNewIcon(icons.ActionFavorite),
		FavoriteBorder: mustNewIcon(icons.ActionFavoriteBorder),
		Settings:       mustNewIcon(icons.ActionSettings),
		Lock:           mustNewIcon(icons.ActionLock),
		LockOpen:       mustNewIcon(icons.ActionLockOpen),
		CloudQueue:     mustNewIcon(icons.FileCloudQueue),
		Add:            mustNewIcon(icons.ContentAdd),
		Clear:          mustNewIcon(icons.ContentClear),
		ExpandLess:     mustNewIcon(icons.NavigationExpandLess),
		ExpandMore:     mustNewIcon(icons.NavigationExpandMore),
		ExitToApp:      mustNewIcon(icons.ActionExitToApp),
		Refresh:        mustNewIcon(icons.NavigationRefresh),
		Audiotrack:     mustNewIcon(icons.ImageAudiotrack),
		Fullscreen:     mustNewIcon(icons.NavigationFullscreen),
		FullscreenExit: mustNewIcon(icons.NavigationFullscreenExit),
		VolumeOff:      mustNewIcon(icons.AVVolumeOff),
		VolumeDown:     mustNewIcon(icons.AVVolumeDown),
		Schedule:       mustNewIcon(icons.ActionSchedule),
		SwapVert:       mustNewIcon(icons.ActionSwapVert),
		Album:          mustNewIcon(icons.AVAlbum),
		Person:         mustNewIcon(icons.SocialPerson),
		Check:          mustNewIcon(icons.NavigationCheck),
		Locate:         mustNewIcon(icons.MapsMyLocation),
		MoreVert:       mustNewIcon(icons.NavigationMoreVert),
		Home:           mustNewIcon(icons.ActionHome),
		Explore:        mustNewIcon(icons.ActionExplore),
		LibraryMusic:   mustNewIcon(icons.AVLibraryMusic),
		Delete:         mustNewIcon(icons.ActionDelete),
	}
}

func drawIcon(gtx layout.Context, ic *widget.Icon, dp unit.Dp, col color.NRGBA) layout.Dimensions {
	if ic == nil {
		px := gtx.Dp(dp)
		return layout.Dimensions{Size: image.Pt(px, px)}
	}
	px := gtx.Dp(dp)
	if px < 1 {
		px = 1
	}
	gtx.Constraints = layout.Exact(image.Pt(px, px))
	return ic.Layout(gtx, col)
}

func strokeRoundedBar(ops *op.Ops, x0, y0, x1, y1, r float32, col color.NRGBA) {
	if col.A == 0 {
		return
	}
	ix0 := int(math.Round(float64(x0)))
	iy0 := int(math.Round(float64(y0)))
	ix1 := int(math.Round(float64(x1)))
	iy1 := int(math.Round(float64(y1)))
	if ix1 <= ix0 {
		ix1 = ix0 + 1
	}
	if iy1 <= iy0 {
		iy1 = iy0 + 1
	}
	ir := int(math.Round(float64(r)))
	if ir < 1 {
		ir = 1
	}
	rr := clip.UniformRRect(image.Rect(ix0, iy0, ix1, iy1), ir)
	paint.FillShape(ops, col, rr.Op(ops))
}

func drawYPMPlayIcon(gtx layout.Context, dp unit.Dp, col color.NRGBA) layout.Dimensions {
	px := gtx.Dp(dp)
	if px < 8 {
		px = 8
	}
	sz := float32(px)
	var p clip.Path
	p.Begin(gtx.Ops)
	// Slightly rounded equilateral play triangle optically centered (+5% X).
	xL := sz * 0.28
	xR := sz * 0.84
	yT := sz * 0.16
	yB := sz * 0.84
	yM := sz * 0.50
	p.MoveTo(f32.Pt(xL, yT))
	p.LineTo(f32.Pt(xR, yM))
	p.LineTo(f32.Pt(xL, yB))
	p.Close()
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: p.End()}.Op())
	return layout.Dimensions{Size: image.Pt(px, px)}
}

func drawYPMPauseIcon(gtx layout.Context, dp unit.Dp, col color.NRGBA) layout.Dimensions {
	px := gtx.Dp(dp)
	if px < 8 {
		px = 8
	}
	sz := float32(px)
	barW := sz * 0.22
	if barW < 2 {
		barW = 2
	}
	r := barW * 0.38
	yT := sz * 0.17
	yB := sz * 0.83
	strokeRoundedBar(gtx.Ops, sz*0.24, yT, sz*0.24+barW, yB, r, col)
	strokeRoundedBar(gtx.Ops, sz*0.76-barW, yT, sz*0.76, yB, r, col)
	return layout.Dimensions{Size: image.Pt(px, px)}
}

func drawYPMNextIcon(gtx layout.Context, dp unit.Dp, col color.NRGBA) layout.Dimensions {
	px := gtx.Dp(dp)
	if px < 8 {
		px = 8
	}
	sz := float32(px)
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(sz*0.18, sz*0.20))
	p.LineTo(f32.Pt(sz*0.66, sz*0.50))
	p.LineTo(f32.Pt(sz*0.18, sz*0.80))
	p.Close()
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: p.End()}.Op())

	barW := sz * 0.11
	if barW < 2 {
		barW = 2
	}
	strokeRoundedBar(gtx.Ops, sz*0.71, sz*0.21, sz*0.71+barW, sz*0.79, barW*0.45, col)
	return layout.Dimensions{Size: image.Pt(px, px)}
}

func drawYPMPrevIcon(gtx layout.Context, dp unit.Dp, col color.NRGBA) layout.Dimensions {
	px := gtx.Dp(dp)
	if px < 8 {
		px = 8
	}
	sz := float32(px)
	barW := sz * 0.11
	if barW < 2 {
		barW = 2
	}
	strokeRoundedBar(gtx.Ops, sz*0.18, sz*0.21, sz*0.18+barW, sz*0.79, barW*0.45, col)

	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(sz*0.82, sz*0.20))
	p.LineTo(f32.Pt(sz*0.34, sz*0.50))
	p.LineTo(f32.Pt(sz*0.82, sz*0.80))
	p.Close()
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: p.End()}.Op())
	return layout.Dimensions{Size: image.Pt(px, px)}
}

func drawYPMPlusIcon(gtx layout.Context, dp unit.Dp, col color.NRGBA) layout.Dimensions {
	px := gtx.Dp(dp)
	if px < 8 {
		px = 8
	}
	sz := float32(px)
	thick := sz * 0.11
	if thick < 1.6 {
		thick = 1.6
	}
	r := thick * 0.5
	mid := sz * 0.5
	inset := sz * 0.18
	strokeRoundedBar(gtx.Ops, inset, mid-thick/2, sz-inset, mid+thick/2, r, col)
	strokeRoundedBar(gtx.Ops, mid-thick/2, inset, mid+thick/2, sz-inset, r, col)
	return layout.Dimensions{Size: image.Pt(px, px)}
}

func drawMiniModeIcon(ops *op.Ops, cx, cy, s, strokeW float32, col color.NRGBA) {
	if col.A == 0 {
		return
	}
	w := int(math.Round(float64(s * 2.2)))
	h := int(math.Round(float64(s * 1.9)))
	if w < 8 {
		w = 8
	}
	if h < 7 {
		h = 7
	}
	ox := int(math.Round(float64(cx))) - w/2
	oy := int(math.Round(float64(cy))) - h/2
	r := int(math.Round(float64(s * 0.35)))
	if r < 2 {
		r = 2
	}
	outer := clip.UniformRRect(image.Rect(ox, oy, ox+w, oy+h), r)
	paint.FillShape(ops, col, clip.Stroke{Path: outer.Path(ops), Width: strokeW}.Op())

	pad := int(math.Round(float64(strokeW * 1.6)))
	if pad < 2 {
		pad = 2
	}
	iw := w/2 - 1
	if iw < 3 {
		iw = 3
	}
	ih := h/2 - 1
	if ih < 3 {
		ih = 3
	}
	inner := clip.UniformRRect(image.Rect(ox+pad, oy+h-pad-ih, ox+pad+iw, oy+h-pad), 1)
	paint.FillShape(ops, col, inner.Op(ops))
}
