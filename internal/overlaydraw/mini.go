package overlaydraw

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
)

const (
	MiniTopBarWDP   = 336
	MiniTopBarHDP   = 54
	MiniVolCapWDP   = 168
	MiniVolCapHDP   = 34
	MiniQueueRowHDP = 34
	MiniQueueMaxVis = 9
)

type MiniHitKind int

const (
	MiniHitNone MiniHitKind = iota
	MiniHitDrag
	MiniHitPrev
	MiniHitPlayPause
	MiniHitNext
	MiniHitLike
	MiniHitVolume
	MiniHitQueue
	MiniHitCloseToTray
	MiniHitRestoreFull
)

type MiniLayout struct {
	DPI        float32
	WinW       int
	WinH       int
	TopRect    image.Rectangle
	CoverRect  image.Rectangle
	TitleRect  image.Rectangle
	ArtistRect image.Rectangle
	PrevBtn    image.Rectangle
	PlayBtn    image.Rectangle
	NextBtn    image.Rectangle
	LikeBtn    image.Rectangle
	VolBtn     image.Rectangle
	QueueBtn   image.Rectangle
	CloseBtn   image.Rectangle
	RestoreBtn image.Rectangle
	ColDivX    int
	RowDivY    int
}

type MiniQueueLayout struct {
	DPI        float32
	Width      int
	Height     int
	PadX       int
	PadY       int
	RowH       int
	VisCount   int
	ScrollArea image.Rectangle
}

type MiniTrackItem struct {
	ID     int64
	Name   string
	Artist string
}

type MiniBarState struct {
	TrackName string
	Artist    string
	LyricLine string
	Liked     bool
	Playing   bool
	Volume    float64
	QueueOpen bool
	VolOpen   bool
	Hovered   bool
	HoverHit  MiniHitKind
	Cover     *image.RGBA
}

type MiniQueueState struct {
	Queue      []MiniTrackItem
	QueueIndex int
	Playing    bool
	Scroll     int
	HoverRow   int
}

func ComputeMiniLayout(dpi float32) MiniLayout {
	if dpi <= 0 {
		dpi = 1.0
	}
	topW := DpPx(MiniTopBarWDP, dpi)
	topH := DpPx(MiniTopBarHDP, dpi)

	colW := DpPx(20, dpi)
	colX := topW - colW
	rowDivY := topH / 2

	closeBtn := image.Rect(colX, 0, topW, rowDivY)
	restoreBtn := image.Rect(colX, rowDivY, topW, topH)

	btnSz := DpPx(26, dpi)
	btnGap := DpPx(2, dpi)
	btnTop := (topH - btnSz) / 2
	queueRight := colX - DpPx(4, dpi)
	queueBtn := image.Rect(queueRight-btnSz, btnTop, queueRight, btnTop+btnSz)
	volBtn := image.Rect(queueBtn.Min.X-btnGap-btnSz, btnTop, queueBtn.Min.X-btnGap, btnTop+btnSz)
	likeBtn := image.Rect(volBtn.Min.X-btnGap-btnSz, btnTop, volBtn.Min.X-btnGap, btnTop+btnSz)

	coverRect := image.Rect(0, 0, topH, topH)
	textLeft := coverRect.Max.X + DpPx(10, dpi)
	textRight := likeBtn.Min.X - DpPx(6, dpi)
	titleRect := image.Rect(textLeft, DpPx(7, dpi), textRight, DpPx(28, dpi))
	artistRect := image.Rect(textLeft, DpPx(28, dpi), textRight, DpPx(46, dpi))

	centerX := (coverRect.Max.X + likeBtn.Min.X) / 2
	centerY := topH / 2
	playSz := DpPx(34, dpi)
	sideSz := DpPx(26, dpi)
	tGap := DpPx(12, dpi)

	playBtn := image.Rect(centerX-playSz/2, centerY-playSz/2, centerX-playSz/2+playSz, centerY-playSz/2+playSz)
	prevBtn := image.Rect(playBtn.Min.X-tGap-sideSz, centerY-sideSz/2, playBtn.Min.X-tGap, centerY-sideSz/2+sideSz)
	nextBtn := image.Rect(playBtn.Max.X+tGap, centerY-sideSz/2, playBtn.Max.X+tGap+sideSz, centerY-sideSz/2+sideSz)

	return MiniLayout{
		DPI:        dpi,
		WinW:       topW,
		WinH:       topH,
		TopRect:    image.Rect(0, 0, topW, topH),
		CoverRect:  coverRect,
		TitleRect:  titleRect,
		ArtistRect: artistRect,
		PrevBtn:    prevBtn,
		PlayBtn:    playBtn,
		NextBtn:    nextBtn,
		LikeBtn:    likeBtn,
		VolBtn:     volBtn,
		QueueBtn:   queueBtn,
		CloseBtn:   closeBtn,
		RestoreBtn: restoreBtn,
		ColDivX:    colX,
		RowDivY:    rowDivY,
	}
}

func ComputeMiniQueueLayout(totalItems int, dpi float32) MiniQueueLayout {
	if dpi <= 0 {
		dpi = 1.0
	}
	w := DpPx(MiniTopBarWDP, dpi)
	padX := DpPx(6, dpi)
	padY := DpPx(4, dpi)
	rowH := DpPx(MiniQueueRowHDP, dpi)
	vis := totalItems
	if vis > MiniQueueMaxVis {
		vis = MiniQueueMaxVis
	}
	var h int
	if vis <= 0 {
		h = DpPx(44, dpi)
	} else {
		h = vis*rowH + 2*padY
	}
	return MiniQueueLayout{
		DPI:        dpi,
		Width:      w,
		Height:     h,
		PadX:       padX,
		PadY:       padY,
		RowH:       rowH,
		VisCount:   vis,
		ScrollArea: image.Rect(padX, padY, w-padX, h-padY),
	}
}

func HitTestMiniTopBar(l MiniLayout, hovered bool, px, py int) MiniHitKind {
	pt := image.Pt(px, py)
	if !pt.In(l.TopRect) {
		return MiniHitNone
	}
	if pt.In(l.CloseBtn) {
		return MiniHitCloseToTray
	}
	if pt.In(l.RestoreBtn) {
		return MiniHitRestoreFull
	}
	if pt.In(l.LikeBtn) {
		return MiniHitLike
	}
	if pt.In(l.VolBtn) {
		return MiniHitVolume
	}
	if pt.In(l.QueueBtn) {
		return MiniHitQueue
	}
	if hovered {
		if pt.In(l.PrevBtn) {
			return MiniHitPrev
		}
		if pt.In(l.PlayBtn) {
			return MiniHitPlayPause
		}
		if pt.In(l.NextBtn) {
			return MiniHitNext
		}
	}
	return MiniHitDrag
}

func HitTestMiniQueueRow(ql MiniQueueLayout, scrollOffset, totalItems, px, py int) int {
	if totalItems <= 0 || ql.VisCount <= 0 || ql.RowH <= 0 {
		return -1
	}
	if px < ql.PadX || px >= ql.Width-ql.PadX || py < ql.PadY || py >= ql.PadY+ql.VisCount*ql.RowH {
		return -1
	}
	visIdx := (py - ql.PadY) / ql.RowH
	idx := scrollOffset + visIdx
	if idx < 0 || idx >= totalItems {
		return -1
	}
	return idx
}

func ClampQueueScroll(scrollOffset, totalItems int) int {
	maxOff := totalItems - MiniQueueMaxVis
	if maxOff < 0 {
		maxOff = 0
	}
	if scrollOffset < 0 {
		return 0
	}
	if scrollOffset > maxOff {
		return maxOff
	}
	return scrollOffset
}

func EnsureQueueIndexVisible(scrollOffset, activeIdx, totalItems int) int {
	scrollOffset = ClampQueueScroll(scrollOffset, totalItems)
	if activeIdx < 0 || activeIdx >= totalItems || totalItems <= MiniQueueMaxVis {
		return scrollOffset
	}
	if activeIdx < scrollOffset {
		return activeIdx
	}
	if activeIdx >= scrollOffset+MiniQueueMaxVis {
		return ClampQueueScroll(activeIdx-MiniQueueMaxVis+1, totalItems)
	}
	return scrollOffset
}

func UnhoveredMiniTexts(trackName, artist, lyricLine string) (title, sub string) {
	title = strings.TrimSpace(trackName)
	if title == "" {
		return "MusicFox", "暂无播放"
	}
	sub = strings.TrimSpace(lyricLine)
	if sub == "" || sub == title {
		sub = strings.TrimSpace(artist)
	}
	return title, sub
}

func RenderMiniBar(surf *Surface, fonts *FontSet, l MiniLayout, st MiniBarState) {
	if surf == nil || !surf.EnsureSize(l.WinW, l.WinH) {
		return
	}
	if fonts != nil {
		fonts.Ensure(l.DPI)
	}
	surf.Clear()

	bgCol := color.NRGBA{R: 0x25, G: 0x27, B: 0x2C, A: 248}
	borderCol := color.NRGBA{R: 0x38, G: 0x3B, B: 0x42, A: 255}
	hoverBtnBg := color.NRGBA{R: 0x35, G: 0x38, B: 0x41, A: 255}
	textCol := color.NRGBA{R: 0xF3, G: 0xF4, B: 0xF6, A: 255}
	mutedCol := color.NRGBA{R: 0x9C, G: 0xA3, B: 0xAF, A: 255}
	accentRed := color.NRGBA{R: 0xEC, G: 0x41, B: 0x41, A: 255}

	radius := DpF(8, l.DPI)
	surf.FillRoundedRect(l.TopRect, radius, bgCol)

	covInner := image.Rect(l.CoverRect.Min.X+1, l.CoverRect.Min.Y+1, l.CoverRect.Max.X, l.CoverRect.Max.Y-1)
	if st.Cover != nil && st.Cover.Bounds().Dx() == covInner.Dx() && st.Cover.Bounds().Dy() == covInner.Dy() {
		surf.DrawImageLeftRounded(covInner, radius-1, st.Cover)
	} else {
		ph := image.NewRGBA(image.Rect(0, 0, covInner.Dx(), covInner.Dy()))
		for i := 0; i < len(ph.Pix); i += 4 {
			ph.Pix[i+0] = 0x2E
			ph.Pix[i+1] = 0x31
			ph.Pix[i+2] = 0x38
			ph.Pix[i+3] = 255
		}
		surf.DrawImageLeftRounded(covInner, radius-1, ph)
		noteSz := DpPx(22, l.DPI)
		nBox := image.Rect(
			covInner.Min.X+(covInner.Dx()-noteSz)/2,
			covInner.Min.Y+(covInner.Dy()-noteSz)/2,
			covInner.Min.X+(covInner.Dx()+noteSz)/2,
			covInner.Min.Y+(covInner.Dy()+noteSz)/2,
		)
		surf.DrawIcon(fonts, IconNote, nBox, color.NRGBA{R: 0x7A, G: 0x7F, B: 0x8C, A: 255})
	}

	for y := 1; y < l.TopRect.Max.Y-1; y++ {
		off := y*surf.RGBA.Stride + l.CoverRect.Max.X*4
		surf.RGBA.Pix[off+0] = borderCol.R
		surf.RGBA.Pix[off+1] = borderCol.G
		surf.RGBA.Pix[off+2] = borderCol.B
		surf.RGBA.Pix[off+3] = borderCol.A
	}

	if !st.Hovered {
		title, sub := UnhoveredMiniTexts(st.TrackName, st.Artist, st.LyricLine)
		if fonts != nil {
			fonts.DrawText(surf, fonts.Title, title, l.TitleRect, textCol, AlignLeft)
			if sub != "" {
				fonts.DrawText(surf, fonts.Small, sub, l.ArtistRect, mutedCol, AlignLeft)
			}
		}
	} else {
		iconSz := DpPx(15, l.DPI)
		drawRoundBtn := func(r image.Rectangle, hit MiniHitKind, kind IconKind, icCol color.NRGBA) {
			cx := (r.Min.X + r.Max.X) / 2
			cy := (r.Min.Y + r.Max.Y) / 2
			if st.HoverHit == hit {
				surf.FillCircle(float32(cx), float32(cy), float32(r.Dx())*0.48, hoverBtnBg)
			}
			surf.DrawIcon(fonts, kind, image.Rect(cx-iconSz/2, cy-iconSz/2, cx-iconSz/2+iconSz, cy-iconSz/2+iconSz), icCol)
		}
		drawRoundBtn(l.PrevBtn, MiniHitPrev, IconPrev, textCol)

		pcx := float32(l.PlayBtn.Min.X+l.PlayBtn.Max.X) * 0.5
		pcy := float32(l.PlayBtn.Min.Y+l.PlayBtn.Max.Y) * 0.5
		playRad := float32(l.PlayBtn.Dx()) * 0.46
		playFill := color.NRGBA{R: 255, G: 255, B: 255, A: 10}
		playRing := color.NRGBA{R: 0xB8, G: 0xBE, B: 0xCA, A: 215}
		if st.HoverHit == MiniHitPlayPause {
			playFill = color.NRGBA{R: 255, G: 255, B: 255, A: 28}
			playRing = color.NRGBA{R: 0xF3, G: 0xF4, B: 0xF6, A: 255}
		}
		surf.FillCircle(pcx, pcy, playRad, playFill)
		surf.StrokeCircle(pcx, pcy, playRad, DpF(1.4, l.DPI), playRing)
		pIconSz := DpPx(16, l.DPI)
		pKind := IconPlay
		if st.Playing {
			pKind = IconPause
		}
		pBox := image.Rect(int(pcx)-pIconSz/2, int(pcy)-pIconSz/2, int(pcx)-pIconSz/2+pIconSz, int(pcy)-pIconSz/2+pIconSz)
		surf.DrawIcon(fonts, pKind, pBox, color.NRGBA{R: 255, G: 255, B: 255, A: 255})

		drawRoundBtn(l.NextBtn, MiniHitNext, IconNext, textCol)
	}

	rIconSz := DpPx(15, l.DPI)
	drawRightIcon := func(r image.Rectangle, hit MiniHitKind, active bool, kind IconKind, col color.NRGBA) {
		cx := (r.Min.X + r.Max.X) / 2
		cy := (r.Min.Y + r.Max.Y) / 2
		if st.HoverHit == hit || active {
			surf.FillCircle(float32(cx), float32(cy), float32(r.Dx())*0.46, hoverBtnBg)
		}
		surf.DrawIcon(fonts, kind, image.Rect(cx-rIconSz/2, cy-rIconSz/2, cx-rIconSz/2+rIconSz, cy-rIconSz/2+rIconSz), col)
	}
	likeKind := IconHeartOutline
	likeCol := color.NRGBA{R: 0xC4, G: 0xC8, B: 0xD2, A: 255}
	if st.Liked {
		likeKind = IconHeartFilled
		likeCol = accentRed
	}
	drawRightIcon(l.LikeBtn, MiniHitLike, false, likeKind, likeCol)

	volKind := IconVolumeUp
	if st.Volume <= 0.005 {
		volKind = IconVolumeOff
	} else if st.Volume < 0.5 {
		volKind = IconVolumeDown
	}
	volCol := color.NRGBA{R: 0xC4, G: 0xC8, B: 0xD2, A: 255}
	if st.VolOpen {
		volCol = textCol
	}
	drawRightIcon(l.VolBtn, MiniHitVolume, st.VolOpen, volKind, volCol)

	qCol := color.NRGBA{R: 0xC4, G: 0xC8, B: 0xD2, A: 255}
	if st.QueueOpen {
		qCol = accentRed
	}
	drawRightIcon(l.QueueBtn, MiniHitQueue, st.QueueOpen, IconPlaylistQueue, qCol)

	for y := 1; y < l.TopRect.Max.Y-1; y++ {
		off := y*surf.RGBA.Stride + l.ColDivX*4
		surf.RGBA.Pix[off+0] = borderCol.R
		surf.RGBA.Pix[off+1] = borderCol.G
		surf.RGBA.Pix[off+2] = borderCol.B
		surf.RGBA.Pix[off+3] = borderCol.A
	}
	surf.DrawHLine(l.ColDivX, l.TopRect.Max.X-1, l.RowDivY, borderCol)

	if st.HoverHit == MiniHitCloseToTray {
		hl := image.Rect(l.CloseBtn.Min.X+1, l.CloseBtn.Min.Y+1, l.CloseBtn.Max.X-1, l.CloseBtn.Max.Y)
		surf.FillRoundedRect(hl, DpF(3, l.DPI), color.NRGBA{R: 0xC8, G: 0x35, B: 0x3A, A: 220})
	}
	if st.HoverHit == MiniHitRestoreFull {
		hl := image.Rect(l.RestoreBtn.Min.X+1, l.RestoreBtn.Min.Y+1, l.RestoreBtn.Max.X-1, l.RestoreBtn.Max.Y-1)
		surf.FillRoundedRect(hl, DpF(3, l.DPI), hoverBtnBg)
	}
	colIconSz := DpPx(11, l.DPI)
	drawColIcon := func(r image.Rectangle, kind IconKind, col color.NRGBA) {
		cx := (r.Min.X + r.Max.X) / 2
		cy := (r.Min.Y + r.Max.Y) / 2
		surf.DrawIcon(fonts, kind, image.Rect(cx-colIconSz/2, cy-colIconSz/2, cx-colIconSz/2+colIconSz, cy-colIconSz/2+colIconSz), col)
	}
	closeCol := color.NRGBA{R: 0xB8, G: 0xBC, B: 0xC6, A: 255}
	if st.HoverHit == MiniHitCloseToTray {
		closeCol = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}
	drawColIcon(l.CloseBtn, IconCloseCross, closeCol)
	restoreCol := color.NRGBA{R: 0xB8, G: 0xBC, B: 0xC6, A: 255}
	if st.HoverHit == MiniHitRestoreFull {
		restoreCol = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}
	drawColIcon(l.RestoreBtn, IconRestoreBox, restoreCol)
	surf.StrokeRoundedRect(l.TopRect, radius, 1, borderCol)
}

func RenderMiniVolume(surf *Surface, fonts *FontSet, dpi float32, vol float64) (trackRect image.Rectangle) {
	if dpi <= 0 {
		dpi = 1.0
	}
	w := DpPx(MiniVolCapWDP, dpi)
	h := DpPx(MiniVolCapHDP, dpi)
	trackL := DpPx(14, dpi)
	pctW := DpPx(36, dpi)
	trackR := w - pctW - DpPx(10, dpi)
	trackH := DpPx(4, dpi)
	midY := h / 2
	trackRect = image.Rect(trackL, midY-trackH/2, trackR, midY+(trackH+1)/2)
	pctRect := image.Rect(w-pctW-DpPx(8, dpi), 0, w-DpPx(8, dpi), h)

	if surf == nil || !surf.EnsureSize(w, h) {
		return trackRect
	}
	if fonts != nil {
		fonts.Ensure(dpi)
	}
	surf.Clear()

	bg := color.NRGBA{R: 0x1E, G: 0x20, B: 0x25, A: 235}
	border := color.NRGBA{R: 0x38, G: 0x3B, B: 0x42, A: 255}
	accentRed := color.NRGBA{R: 0xEC, G: 0x41, B: 0x41, A: 255}
	textCol := color.NRGBA{R: 0xE5, G: 0xE7, B: 0xEB, A: 255}

	panel := image.Rect(0, 0, w, h)
	rad := float32(h) * 0.5
	surf.FillRoundedRect(panel, rad, bg)
	surf.StrokeRoundedRect(panel, rad, 1, border)

	tRad := float32(trackRect.Dy()) * 0.5
	surf.FillRoundedRect(trackRect, tRad, color.NRGBA{R: 0x4B, G: 0x55, B: 0x63, A: 255})
	if vol < 0 {
		vol = 0
	} else if vol > 1 {
		vol = 1
	}
	fillW := int(math.Round(float64(trackRect.Dx()) * vol))
	if fillW > 0 {
		surf.FillRoundedRect(image.Rect(trackRect.Min.X, trackRect.Min.Y, trackRect.Min.X+fillW, trackRect.Max.Y), tRad, accentRed)
	}
	kx := float32(trackRect.Min.X) + float32(trackRect.Dx())*float32(vol)
	ky := float32(trackRect.Min.Y+trackRect.Max.Y) * 0.5
	surf.FillCircle(kx, ky, DpF(5.5, dpi), color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	surf.FillCircle(kx, ky, DpF(2.2, dpi), accentRed)

	if fonts != nil {
		pct := int(math.Round(vol * 100))
		fonts.DrawText(surf, fonts.Small, fmt.Sprintf("%d%%", pct), pctRect, textCol, AlignRight)
	}
	return trackRect
}

func RenderMiniQueue(surf *Surface, fonts *FontSet, ql MiniQueueLayout, st MiniQueueState) {
	if surf == nil || ql.Width <= 0 || ql.Height <= 0 || !surf.EnsureSize(ql.Width, ql.Height) {
		return
	}
	if fonts != nil {
		fonts.Ensure(ql.DPI)
	}
	surf.Clear()

	bg := color.NRGBA{R: 0x20, G: 0x22, B: 0x26, A: 224}
	border := color.NRGBA{R: 0x38, G: 0x3B, B: 0x42, A: 255}
	activeRowBg := color.NRGBA{R: 0x2B, G: 0x2E, B: 0x36, A: 245}
	hoverRowBg := color.NRGBA{R: 0x27, G: 0x29, B: 0x31, A: 230}
	divCol := color.NRGBA{R: 255, G: 255, B: 255, A: 14}
	textCol := color.NRGBA{R: 0xF3, G: 0xF4, B: 0xF6, A: 255}
	mutedCol := color.NRGBA{R: 0x9C, G: 0xA3, B: 0xAF, A: 255}
	idxCol := color.NRGBA{R: 0x6B, G: 0x72, B: 0x80, A: 255}
	accentRed := color.NRGBA{R: 0xEC, G: 0x41, B: 0x41, A: 255}

	panel := image.Rect(0, 0, ql.Width, ql.Height)
	rad := DpF(8, ql.DPI)
	surf.FillRoundedRect(panel, rad, bg)
	surf.StrokeRoundedRect(panel, rad, 1, border)

	total := len(st.Queue)
	if total == 0 {
		if fonts != nil {
			fonts.DrawText(surf, fonts.Body, "播放队列为空", panel, mutedCol, AlignCenter)
		}
		return
	}

	scroll := ClampQueueScroll(st.Scroll, total)
	hasScroll := total > MiniQueueMaxVis
	scrollW := 0
	if hasScroll {
		scrollW = DpPx(7, ql.DPI)
	}
	rowRad := DpF(5, ql.DPI)
	indSz := DpPx(12, ql.DPI)
	numW := DpPx(26, ql.DPI)

	for vis := 0; vis < ql.VisCount; vis++ {
		idx := scroll + vis
		if idx >= total {
			break
		}
		item := st.Queue[idx]
		y0 := ql.PadY + vis*ql.RowH
		y1 := y0 + ql.RowH
		rowRect := image.Rect(ql.PadX, y0, ql.Width-ql.PadX-scrollW, y1)

		isActive := idx == st.QueueIndex
		if isActive {
			surf.FillRoundedRect(rowRect, rowRad, activeRowBg)
		} else if idx == st.HoverRow {
			surf.FillRoundedRect(rowRect, rowRad, hoverRowBg)
		}

		leftRect := image.Rect(rowRect.Min.X+DpPx(6, ql.DPI), y0, rowRect.Min.X+DpPx(6, ql.DPI)+numW, y1)
		titleColor := textCol
		if isActive {
			titleColor = accentRed
			ic := IconPlay
			if st.Playing {
				ic = IconPause
			}
			cx := (leftRect.Min.X + leftRect.Max.X) / 2
			cy := (leftRect.Min.Y + leftRect.Max.Y) / 2
			surf.DrawIcon(fonts, ic, image.Rect(cx-indSz/2, cy-indSz/2, cx-indSz/2+indSz, cy-indSz/2+indSz), accentRed)
		} else if fonts != nil {
			fonts.DrawText(surf, fonts.Small, strconv.Itoa(idx+1), leftRect, idxCol, AlignCenter)
		}

		contentLeft := leftRect.Max.X + DpPx(4, ql.DPI)
		contentRight := rowRect.Max.X - DpPx(8, ql.DPI)
		availW := contentRight - contentLeft
		artistW := availW * 34 / 100
		if artistW < DpPx(64, ql.DPI) {
			artistW = DpPx(64, ql.DPI)
		}
		artistRect := image.Rect(contentRight-artistW, y0, contentRight, y1)
		nameRect := image.Rect(contentLeft, y0, artistRect.Min.X-DpPx(8, ql.DPI), y1)

		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = "未知曲目"
		}
		if fonts != nil {
			fonts.DrawText(surf, fonts.Body, name, nameRect, titleColor, AlignLeft)
			if artist := strings.TrimSpace(item.Artist); artist != "" {
				fonts.DrawText(surf, fonts.Small, artist, artistRect, mutedCol, AlignRight)
			}
		}

		if vis < ql.VisCount-1 {
			surf.DrawHLine(rowRect.Min.X+DpPx(8, ql.DPI), rowRect.Max.X-DpPx(8, ql.DPI), y1-1, divCol)
		}
	}

	if hasScroll {
		trackX0 := ql.Width - ql.PadX - DpPx(4, ql.DPI)
		trackRect := image.Rect(trackX0, ql.PadY+DpPx(4, ql.DPI), trackX0+DpPx(3, ql.DPI), ql.Height-ql.PadY-DpPx(4, ql.DPI))
		surf.FillRoundedRect(trackRect, float32(trackRect.Dx())*0.5, color.NRGBA{R: 255, G: 255, B: 255, A: 24})
		thumbH := trackRect.Dy() * MiniQueueMaxVis / total
		if thumbH < DpPx(18, ql.DPI) {
			thumbH = DpPx(18, ql.DPI)
		}
		maxScroll := total - MiniQueueMaxVis
		thumbY := trackRect.Min.Y
		if maxScroll > 0 && trackRect.Dy() > thumbH {
			thumbY += (trackRect.Dy() - thumbH) * scroll / maxScroll
		}
		thumbRect := image.Rect(trackRect.Min.X, thumbY, trackRect.Max.X, thumbY+thumbH)
		surf.FillRoundedRect(thumbRect, float32(thumbRect.Dx())*0.5, color.NRGBA{R: 255, G: 255, B: 255, A: 110})
	}
}
