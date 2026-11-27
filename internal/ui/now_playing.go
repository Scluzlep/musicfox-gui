package ui

import (
	"image"
	"image/color"
	"math"
	"strings"
	"time"
	"unicode"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func (a *App) layoutNowPlaying(gtx layout.Context, v frameView) layout.Dimensions {
	snap := v.snap
	now := gtx.Now
	dt := now.Sub(a.lastAnimTime).Seconds()
	if dt <= 0 || dt > 0.1 {
		dt = 0.016
	}
	a.lastAnimTime = now

	if snap.Playing {
		a.fluidPhase += dt * 0.75
		a.coverScale += (1.0 - a.coverScale) * float32(math.Min(1.0, dt*10.0))
		gtx.Execute(op.InvalidateCmd{At: now.Add(33 * time.Millisecond)})
	} else {
		a.coverScale += (0.90 - a.coverScale) * float32(math.Min(1.0, dt*10.0))
		if math.Abs(float64(a.coverScale-0.90)) > 0.004 {
			gtx.Execute(op.InvalidateCmd{At: now.Add(33 * time.Millisecond)})
		}
	}

	var coverOp paint.ImageOp
	var coverReady bool
	pal := defaultFluidPalette
	if snap.Current != nil && snap.Current.PicURL != "" {
		coverOp, pal, coverReady = a.covers.Get(snap.Current.PicURL, 500)
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			bgOp := a.covers.RenderFluidBackground(pal, a.fluidPhase)
			dims := widget.Image{Src: bgOp, Fit: widget.Fill}.Layout(gtx)
			paint.FillShape(gtx.Ops, color.NRGBA{R: 8, G: 11, B: 18, A: 118}, clip.Rect{Max: gtx.Constraints.Max}.Op())
			return dims
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(18), Bottom: unit.Dp(24), Left: unit.Dp(28), Right: unit.Dp(28)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.layoutNowPlayingTopBar(gtx, snap)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(0.43, func(gtx layout.Context) layout.Dimensions {
								return a.layoutNowPlayingLeft(gtx, v, coverOp, coverReady)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(28)}.Layout),
							layout.Flexed(0.57, func(gtx layout.Context) layout.Dimensions {
								return a.layoutNowPlayingLyrics(gtx, snap, now)
							}),
						)
					}),
				)
			})
		}),
	)
}

func (a *App) layoutNowPlayingTopBar(gtx layout.Context, snap protocol.PlayerSnapshot) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.pillButton(gtx, &a.btnBackLib, "← 返回曲库", false, func() {
				a.showNowPlaying = false
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lockTxt := "🔒 歌词已锁定"
					if !snap.LyricLocked {
						lockTxt = "🔓 歌词拖动中"
					}
					return a.pillButton(gtx, &a.btnNpLock, lockTxt, !snap.LyricLocked, func() {
						a.sendControl(protocol.ControlRequest{Action: "lyric_lock"})
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					qLabel := "音质: " + qualityLabel(snap.Quality)
					return a.pillButton(gtx, &a.btnNpQuality, qLabel, false, func() {
						next := nextQuality(snap.Quality)
						a.sendControl(protocol.ControlRequest{Action: "quality", Quality: next})
					})
				}),
			)
		}),
	)
}

func (a *App) layoutNowPlayingLeft(gtx layout.Context, v frameView, coverOp paint.ImageOp, coverReady bool) layout.Dimensions {
	snap := v.snap
	return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			maxCover := gtx.Dp(unit.Dp(310))
			avail := gtx.Constraints.Max.X - gtx.Dp(unit.Dp(24))
			if avail < maxCover {
				maxCover = avail
			}
			if maxCover < gtx.Dp(unit.Dp(180)) {
				maxCover = gtx.Dp(unit.Dp(180))
			}
			sz := image.Pt(maxCover, maxCover)
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(sz)
				center := f32.Pt(float32(sz.X)/2, float32(sz.Y)/2)
				tr := f32.AffineId().
					Offset(center.Mul(-1)).
					Scale(f32.Point{}, f32.Pt(a.coverScale, a.coverScale)).
					Offset(center)
				defer op.Affine(tr).Push(gtx.Ops).Pop()
				defer clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(unit.Dp(18))).Push(gtx.Ops).Pop()
				if coverReady {
					widget.Image{Src: coverOp, Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
				} else {
					fillRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(18)), color.NRGBA{R: 30, G: 41, B: 59, A: 220})
				}
				strokeRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(18)), 1.2, color.NRGBA{R: 255, G: 255, B: 255, A: 42})
				return layout.Dimensions{Size: sz}
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(22)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			title := "未在播放"
			sub := "从歌单、云盘或搜索中点选一首歌"
			liked := false
			isCloud := false
			if snap.Current != nil {
				title = snap.Current.Name
				sub = snap.Current.Artist
				if snap.Current.Album != "" {
					sub += " · " + snap.Current.Album
				}
				liked = snap.Current.Liked
				isCloud = snap.Current.IsCloud
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(21), title)
							lbl.Font.Weight = font.Bold
							lbl.Color = colTextPrimary
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							txt := sub
							if isCloud {
								txt = "☁ 云盘 · " + txt
							}
							lbl := material.Label(a.th, unit.Sp(14), txt)
							lbl.Color = color.NRGBA{R: 226, G: 232, B: 240, A: 205}
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					heart := "♡"
					c := color.NRGBA{R: 226, G: 232, B: 240, A: 210}
					if liked {
						heart = "♥"
						c = colHeart
					}
					if a.btnNpHeart.Clicked(gtx) {
						a.sendControl(protocol.ControlRequest{Action: "like"})
					}
					return a.btnNpHeart.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(22), heart)
						lbl.Color = c
						return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, lbl.Layout)
					})
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutSeekSlider(gtx, snap, true)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceAround}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.pillButton(gtx, &a.btnNpMode, modeLabel(snap.PlayMode), false, func() {
						a.sendControl(protocol.ControlRequest{Action: "mode", Mode: nextMode(snap.PlayMode)})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.pillButton(gtx, &a.btnNpPrev, "⏮", false, func() {
						a.sendControl(protocol.ControlRequest{Action: "prev"})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					icon := "▶"
					if snap.Playing {
						icon = "⏸"
					}
					if a.btnNpPlay.Clicked(gtx) {
						a.sendControl(protocol.ControlRequest{Action: "toggle"})
					}
					return a.btnNpPlay.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						sz := image.Pt(gtx.Dp(unit.Dp(54)), gtx.Dp(unit.Dp(54)))
						gtx.Constraints = layout.Exact(sz)
						c := color.NRGBA{R: 255, G: 255, B: 255, A: 240}
						if a.btnNpPlay.Hovered() {
							c = colAccent
						}
						fillRoundRect(gtx.Ops, sz, sz.X/2, c)
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(20), icon)
							lbl.Color = color.NRGBA{R: 11, G: 15, B: 23, A: 255}
							lbl.Font.Weight = font.Bold
							return lbl.Layout(gtx)
						})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.pillButton(gtx, &a.btnNpNext, "⏭", false, func() {
						a.sendControl(protocol.ControlRequest{Action: "next"})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.layoutVolumeSlider(gtx, v, 95)
				}),
			)
		}),
	)
}

func (a *App) layoutNowPlayingLyrics(gtx layout.Context, snap protocol.PlayerSnapshot, now time.Time) layout.Dimensions {
	if len(snap.Lyrics) == 0 {
		a.lastLyricCount = 0
		a.lastLyricLine = -1
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(18), "暂无滚动歌词")
			lbl.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 140}
			return lbl.Layout(gtx)
		})
	}
	if len(a.lyricClicks) != len(snap.Lyrics) {
		a.lyricClicks = make([]widget.Clickable, len(snap.Lyrics))
	}

	// Auto-follow active lyric line unless user manually scrolled within last 4 seconds.
	didAutoScroll := false
	if snap.ActiveLine >= 0 && snap.ActiveLine != a.lastLyricLine {
		a.lastLyricLine = snap.ActiveLine
		if now.Sub(a.manualScrollAt) > 4*time.Second {
			target := snap.ActiveLine - 2
			if target < 0 {
				target = 0
			}
			a.lyricList.List.ScrollTo(target)
			didAutoScroll = true
		}
	}

	sameCount := a.lastLyricCount == len(snap.Lyrics)
	a.lastLyricCount = len(snap.Lyrics)
	posBefore := a.lyricList.List.Position

	ls := material.List(a.th, &a.lyricList)
	dims := ls.Layout(gtx, len(snap.Lyrics), func(gtx layout.Context, idx int) layout.Dimensions {
		line := snap.Lyrics[idx]
		isActive := idx == snap.ActiveLine
		clk := &a.lyricClicks[idx]

		dist := idx - snap.ActiveLine
		if dist < 0 {
			dist = -dist
		}
		var alpha float32 = 0.24
		switch dist {
		case 0:
			alpha = 1.0
		case 1:
			alpha = 0.65
		case 2:
			alpha = 0.42
		}

		if clk.Clicked(gtx) {
			a.manualScrollAt = time.Time{}
			a.sendControl(protocol.ControlRequest{Action: "seek", Position: line.StartMs})
		}

		return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			padV := unit.Dp(10)
			if isActive {
				padV = unit.Dp(14)
			}
			if !isActive && clk.Hovered() {
				alpha = 0.85
			}
			return layout.Stack{Alignment: layout.W}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					if isActive {
						fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(10)), color.NRGBA{R: 255, G: 255, B: 255, A: 18})
					} else if clk.Hovered() {
						fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(10)), color.NRGBA{R: 255, G: 255, B: 255, A: 8})
					}
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Inset{Top: padV, Bottom: padV, Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						opStack := paint.PushOpacity(gtx.Ops, alpha)
						defer opStack.Pop()

						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if isActive && len(line.Words) > 0 {
									return a.layoutWrappedYRCWords(gtx, line.Words, snap.PositionMs+snap.OffsetMs, unit.Sp(24))
								}
								sz := unit.Sp(19)
								w := font.Medium
								c := color.NRGBA{R: 241, G: 245, B: 249, A: 255}
								if isActive {
									sz = unit.Sp(24)
									w = font.Bold
									c = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
								}
								lbl := material.Label(a.th, sz, line.Text)
								lbl.Font.Weight = w
								lbl.Color = c
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if line.Translation == "" {
									return layout.Dimensions{}
								}
								return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									subSize := unit.Sp(14)
									if isActive {
										subSize = unit.Sp(16)
									}
									lbl := material.Label(a.th, subSize, line.Translation)
									lbl.Color = color.NRGBA{R: 203, G: 213, B: 225, A: 230}
									return lbl.Layout(gtx)
								})
							}),
						)
					})
				}),
			)
		})
	})

	posAfter := a.lyricList.List.Position
	if a.lyricList.List.Dragging() ||
		a.lyricList.Scrollbar.Dragging() ||
		a.lyricList.Scrollbar.ScrollDistance() != 0 ||
		(!didAutoScroll && sameCount && (posAfter.First != posBefore.First || posAfter.Offset != posBefore.Offset)) {
		a.manualScrollAt = now
	}
	return dims
}

// layoutWrappedYRCWords renders word-level highlighted karaoke lines with clean multi-row wrapping.
func (a *App) layoutWrappedYRCWords(gtx layout.Context, words []protocol.LyricWord, posMs int64, size unit.Sp) layout.Dimensions {
	maxUnits := (gtx.Constraints.Max.X - gtx.Dp(unit.Dp(32))) / maxInt(1, gtx.Dp(unit.Dp(13)))
	if maxUnits < 14 {
		maxUnits = 14
	}

	var rows [][]protocol.LyricWord
	var curRow []protocol.LyricWord
	curUnits := 0

	for _, w := range words {
		u := visualRuneUnits(w.Text)
		if len(curRow) > 0 && curUnits+u > maxUnits {
			rows = append(rows, curRow)
			curRow = nil
			curUnits = 0
		}
		curRow = append(curRow, w)
		curUnits += u
	}
	if len(curRow) > 0 {
		rows = append(rows, curRow)
	}

	children := make([]layout.FlexChild, 0, len(rows))
	for _, row := range rows {
		r := row
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			wordChildren := make([]layout.FlexChild, 0, len(r))
			for _, w := range r {
				word := w
				wordChildren = append(wordChildren, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					c := color.NRGBA{R: 255, G: 255, B: 255, A: 120}
					if posMs >= word.EndMs && word.EndMs > word.StartMs {
						c = color.NRGBA{R: 125, G: 211, B: 252, A: 255}
					} else if posMs >= word.StartMs {
						c = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
					}
					lbl := material.Label(a.th, size, word.Text)
					lbl.Font.Weight = font.Bold
					lbl.Color = c
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}))
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline}.Layout(gtx, wordChildren...)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func visualRuneUnits(s string) int {
	units := 0
	for _, r := range s {
		if r <= unicode.MaxASCII && !strings.ContainsRune("—…·", r) {
			units++
		} else {
			units += 2
		}
	}
	if units == 0 {
		return 1
	}
	return units
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
