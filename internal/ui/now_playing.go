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

	targetScale := float32(0.92)
	if snap.Playing {
		targetScale = 1.0
	}
	diff := float64(targetScale - a.coverScale)
	if math.Abs(diff) > 0.002 {
		a.coverScale += float32(diff * math.Min(1.0, dt*12.0))
		gtx.Execute(op.InvalidateCmd{At: now.Add(33 * time.Millisecond)})
	} else {
		a.coverScale = targetScale
	}

	var coverOp paint.ImageOp
	var coverReady bool
	pal := defaultFluidPalette
	if snap.Current != nil && snap.Current.PicURL != "" {
		coverOp, pal, coverReady = a.covers.Get(snap.Current.PicURL, 360)
	}

	fgPrimary := color.NRGBA{R: 248, G: 250, B: 252, A: 255}
	fgMuted := color.NRGBA{R: 226, G: 232, B: 240, A: 195}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			bgOp := a.covers.RenderFluidBackground(pal, 0)
			dims := widget.Image{Src: bgOp, Fit: widget.Fill}.Layout(gtx)
			paint.FillShape(gtx.Ops, color.NRGBA{R: 12, G: 14, B: 18, A: 132}, clip.Rect{Max: gtx.Constraints.Max}.Op())
			return dims
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(18), Bottom: unit.Dp(24), Left: unit.Dp(32), Right: unit.Dp(32)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.layoutNowPlayingTopBar(gtx, v, fgPrimary)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(0.44, func(gtx layout.Context) layout.Dimensions {
								return a.layoutNowPlayingLeft(gtx, v, coverOp, coverReady, fgPrimary, fgMuted)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(32)}.Layout),
							layout.Flexed(0.56, func(gtx layout.Context) layout.Dimensions {
								return a.layoutNowPlayingLyrics(gtx, snap, now)
							}),
						)
					}),
				)
			})
		}),
	)
}

func (a *App) npPillButton(gtx layout.Context, clk *widget.Clickable, ic *widget.Icon, label string, active bool, fg color.NRGBA, onClick func()) layout.Dimensions {
	if clk.Clicked(gtx) {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := color.NRGBA{R: 255, G: 255, B: 255, A: 28}
		textCol := fg
		if active {
			bg = color.NRGBA{R: 51, G: 94, B: 234, A: 235}
			textCol = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
		} else if clk.Hovered() {
			bg = color.NRGBA{R: 255, G: 255, B: 255, A: 48}
		}
		return drawBox(gtx, gtx.Dp(unit.Dp(18)), bg, color.NRGBA{R: 255, G: 255, B: 255, A: 30}, 1, false, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				var children []layout.FlexChild
				if ic != nil {
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return drawIcon(gtx, ic, unit.Dp(16), textCol)
					}))
				}
				if ic != nil && label != "" {
					children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
				}
				if label != "" {
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(12), label)
						lbl.Color = textCol
						lbl.Font.Weight = font.Medium
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}))
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			})
		})
	})
}

func (a *App) layoutNowPlayingTopBar(gtx layout.Context, v frameView, fg color.NRGBA) layout.Dimensions {
	snap := v.snap
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.npPillButton(gtx, &a.btnNpCollapse, a.icons.ExpandMore, "收起", false, fg, func() {
				a.showNowPlaying = false
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return a.dragTitleSpacer(gtx, unit.Dp(34))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := "桌面歌词"
					return a.npPillButton(gtx, &a.btnNpShowLyric, a.icons.Audiotrack, lbl, snap.LyricEnabled, fg, func() {
						next := !snap.LyricEnabled
						a.sendControl(protocol.ControlRequest{Action: "lyric_enabled", Enabled: &next})
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					ic := a.icons.Lock
					txt := "歌词已锁定"
					if !snap.LyricLocked {
						ic = a.icons.LockOpen
						txt = "歌词解锁中"
					}
					return a.npPillButton(gtx, &a.btnNpLock, ic, txt, !snap.LyricLocked, fg, func() {
						a.sendControl(protocol.ControlRequest{Action: "lyric_lock"})
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.npPillButton(gtx, &a.btnNpQuality, nil, qualityLabel(snap.Quality), false, fg, func() {
						next := nextQuality(snap.Quality)
						a.sendControl(protocol.ControlRequest{Action: "quality", Quality: next})
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.layoutWindowControls(gtx, v.winMode, &a.btnNpWinMin, &a.btnNpWinMax, &a.btnNpWinClose, fg, color.NRGBA{R: 255, G: 255, B: 255, A: 36})
				}),
			)
		}),
	)
}

func (a *App) layoutNowPlayingLeft(gtx layout.Context, v frameView, coverOp paint.ImageOp, coverReady bool, fgPrimary, fgMuted color.NRGBA) layout.Dimensions {
	snap := v.snap
	return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			maxCover := gtx.Dp(unit.Dp(320))
			avail := gtx.Constraints.Max.X - gtx.Dp(unit.Dp(24))
			if avail < maxCover {
				maxCover = avail
			}
			if maxCover < gtx.Dp(unit.Dp(190)) {
				maxCover = gtx.Dp(unit.Dp(190))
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
				radius := gtx.Dp(unit.Dp(16))
				defer clip.UniformRRect(image.Rectangle{Max: sz}, radius).Push(gtx.Ops).Pop()
				if coverReady {
					widget.Image{Src: coverOp, Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
				} else {
					fillRoundRect(gtx.Ops, sz, radius, color.NRGBA{R: 40, G: 44, B: 52, A: 220})
					layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return drawIcon(gtx, a.icons.Audiotrack, unit.Dp(56), color.NRGBA{R: 255, G: 255, B: 255, A: 110})
					})
				}
				strokeRoundRect(gtx.Ops, sz, radius, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 36})
				return layout.Dimensions{Size: sz}
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(22)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			title := "未在播放"
			artist := "选择歌曲开始播放"
			album := ""
			liked := false
			isCloud := false
			if snap.Current != nil {
				title = snap.Current.Name
				artist = snap.Current.Artist
				album = snap.Current.Album
				liked = snap.Current.Liked
				isCloud = snap.Current.IsCloud
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(21), title)
							lbl.Font.Weight = font.Bold
							lbl.Color = fgPrimary
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							sub := artist
							if album != "" {
								sub += " - " + album
							}
							if a.btnNpArtist.Clicked(gtx) && snap.Current != nil && artist != "" {
								a.openArtistByName(artist)
							}
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if !isCloud {
										return layout.Dimensions{}
									}
									return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return drawIcon(gtx, a.icons.CloudQueue, unit.Dp(15), fgMuted)
									})
								}),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return a.btnNpArtist.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(14), sub)
										lbl.Color = fgMuted
										if a.btnNpArtist.Hovered() && snap.Current != nil {
											lbl.Color = fgPrimary
										}
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									})
								}),
							)
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					ic := a.icons.FavoriteBorder
					c := fgMuted
					if liked {
						ic = a.icons.Favorite
						c = v.pal.Heart
					}
					if a.btnNpHeart.Clicked(gtx) {
						a.sendControl(protocol.ControlRequest{Action: "like"})
					}
					return a.btnNpHeart.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return drawIcon(gtx, ic, unit.Dp(22), c)
						})
					})
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutSeekSlider(gtx, v, true, fgMuted)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if a.btnNpMode.Clicked(gtx) {
							a.sendControl(protocol.ControlRequest{Action: "mode", Mode: nextMode(snap.PlayMode)})
						}
						return a.btnNpMode.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return drawIcon(gtx, a.modeIcon(snap.PlayMode), unit.Dp(20), fgMuted)
							})
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if a.btnNpPrev.Clicked(gtx) {
							a.sendControl(protocol.ControlRequest{Action: "prev"})
						}
						return a.btnNpPrev.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return drawIcon(gtx, a.icons.Prev, unit.Dp(26), fgPrimary)
							})
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(14)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						ic := a.icons.Play
						if snap.Playing {
							ic = a.icons.Pause
						}
						if a.btnNpPlay.Clicked(gtx) {
							a.sendControl(protocol.ControlRequest{Action: "toggle"})
						}
						return a.btnNpPlay.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							sz := image.Pt(gtx.Dp(unit.Dp(52)), gtx.Dp(unit.Dp(52)))
							gtx.Constraints = layout.Exact(sz)
							bg := color.NRGBA{R: 255, G: 255, B: 255, A: 245}
							iconCol := color.NRGBA{R: 24, G: 24, B: 28, A: 255}
							if a.btnNpPlay.Hovered() {
								bg = v.pal.Accent
								iconCol = v.pal.AccentFg
							}
							fillRoundRect(gtx.Ops, sz, sz.X/2, bg)
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return drawIcon(gtx, ic, unit.Dp(28), iconCol)
							})
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(14)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if a.btnNpNext.Clicked(gtx) {
							a.sendControl(protocol.ControlRequest{Action: "next"})
						}
						return a.btnNpNext.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return drawIcon(gtx, a.icons.Next, unit.Dp(26), fgPrimary)
							})
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(16)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.layoutVolumeSlider(gtx, v, 84, fgMuted, color.NRGBA{R: 255, G: 255, B: 255, A: 235})
					}),
				)
			})
		}),
	)
}

func (a *App) layoutNowPlayingLyrics(gtx layout.Context, snap protocol.PlayerSnapshot, now time.Time) layout.Dimensions {
	if len(snap.Lyrics) == 0 {
		a.lastLyricCount = 0
		a.lastLyricLine = -1
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(17), "暂无滚动歌词")
			lbl.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 145}
			return lbl.Layout(gtx)
		})
	}
	if len(a.lyricClicks) != len(snap.Lyrics) {
		a.lyricClicks = make([]widget.Clickable, len(snap.Lyrics))
	}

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
		var alpha float32 = 0.28
		switch dist {
		case 0:
			alpha = 1.0
		case 1:
			alpha = 0.68
		case 2:
			alpha = 0.45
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
				alpha = 0.88
			}
			return layout.Stack{Alignment: layout.W}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					if isActive {
						fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(10)), color.NRGBA{R: 255, G: 255, B: 255, A: 20})
					} else if clk.Hovered() {
						fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(10)), color.NRGBA{R: 255, G: 255, B: 255, A: 10})
					}
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Inset{Top: padV, Bottom: padV, Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						opStack := paint.PushOpacity(gtx.Ops, alpha)
						defer opStack.Pop()

						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if isActive && len(line.Words) > 0 {
									return a.layoutWrappedYRCWords(gtx, line.Words, snap.PositionMs+snap.OffsetMs, unit.Sp(24))
								}
								sz := unit.Sp(19)
								w := font.Medium
								c := color.NRGBA{R: 245, G: 245, B: 247, A: 255}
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
									lbl.Color = color.NRGBA{R: 226, G: 232, B: 240, A: 225}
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
					c := color.NRGBA{R: 255, G: 255, B: 255, A: 125}
					if posMs >= word.EndMs && word.EndMs > word.StartMs {
						c = color.NRGBA{R: 130, G: 168, B: 255, A: 255}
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
