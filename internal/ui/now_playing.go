package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"time"
	"unicode"

	"gioui.org/app"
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

var cnWeekdays = [7]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}

func (a *App) layoutNowPlaying(gtx layout.Context, v frameView) layout.Dimensions {
	snap := v.snap
	now := gtx.Now
	dt := a.frameDt
	if dt <= 0 {
		dt = now.Sub(a.lastAnimTime).Seconds()
		if dt <= 0 || dt > 0.1 {
			dt = 1.0 / 120.0
		}
	}
	a.lastAnimTime = now

	targetScale := float32(0.93)
	if snap.Playing {
		targetScale = 1.0
	}
	if a.coverScale < 0.80 {
		a.coverScale = targetScale
	}
	if expApproach(&a.coverScale, targetScale, dt, 9.0, 0.0015) {
		a.widgetAnimating = true
		gtx.Execute(op.InvalidateCmd{})
	}

	isFullscreen := v.winMode == app.Fullscreen
	if isFullscreen && snap.ShowClock {
		nextMin := now.Truncate(time.Minute).Add(time.Minute)
		if !nextMin.After(now) {
			nextMin = now.Add(time.Minute)
		}
		gtx.Execute(op.InvalidateCmd{At: nextMin})
	}

	var coverOp paint.ImageOp
	var coverReady bool
	pal := defaultFluidPalette
	if snap.Current != nil && snap.Current.PicURL != "" {
		coverOp, pal, coverReady = a.covers.Get(snap.Current.PicURL, 360)
	}

	fgPrimary := color.NRGBA{R: 248, G: 250, B: 252, A: 255}
	fgMuted := color.NRGBA{R: 226, G: 232, B: 240, A: 195}

	pxPerDp := gtx.Metric.PxPerDp
	if pxPerDp <= 0 {
		pxPerDp = 1
	}
	winWidthDp := float32(gtx.Constraints.Max.X) / pxPerDp
	padX := unit.Dp(32)
	padY := unit.Dp(18)
	if winWidthDp >= 1400 {
		padX = unit.Dp(48)
		padY = unit.Dp(24)
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			bgOp := a.covers.RenderFluidBackground(pal, 0)
			dims := widget.Image{Src: bgOp, Fit: widget.Fill}.Layout(gtx)
			paint.FillShape(gtx.Ops, color.NRGBA{R: 12, G: 14, B: 18, A: 132}, clip.Rect{Max: gtx.Constraints.Max}.Op())
			return dims
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: padY, Bottom: padY, Left: padX, Right: padX}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.layoutNowPlayingTopBar(gtx, v, padX, fgPrimary)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = gtx.Constraints.Max
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							stageW := gtx.Constraints.Max.X
							maxStageW := gtx.Dp(unit.Dp(1440))
							if stageW > maxStageW {
								stageW = maxStageW
							}
							gtx.Constraints.Max.X = stageW
							gtx.Constraints.Min.X = stageW
							gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
							gapW := unit.Dp(32)
							if winWidthDp >= 1400 {
								gapW = unit.Dp(48)
							}
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(0.45, func(gtx layout.Context) layout.Dimensions {
									return a.layoutNowPlayingLeft(gtx, v, coverOp, coverReady, fgPrimary, fgMuted)
								}),
								layout.Rigid(layout.Spacer{Width: gapW}.Layout),
								layout.Flexed(0.55, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											if !isFullscreen || !snap.ShowClock {
												return layout.Dimensions{}
											}
											return a.layoutNowPlayingClock(gtx, winWidthDp, fgPrimary, fgMuted)
										}),
										layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											return a.layoutNowPlayingLyrics(gtx, snap, now, winWidthDp)
										}),
									)
								}),
							)
						})
					}),
				)
			})
		}),
	)
}

func (a *App) layoutNowPlayingClock(gtx layout.Context, winWidthDp float32, fgPrimary, fgMuted color.NRGBA) layout.Dimensions {
	wallNow := time.Now().Local()
	timeStr := wallNow.Format("15:04")
	dateStr := fmt.Sprintf("%d月%d日 %s", wallNow.Month(), wallNow.Day(), cnWeekdays[wallNow.Weekday()])

	timeSp := unit.Sp(30)
	dateSp := unit.Sp(13)
	if winWidthDp >= 1400 {
		timeSp = unit.Sp(36)
		dateSp = unit.Sp(14)
	}

	return centerConstrainedX(gtx, unit.Dp(660), func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(14), Right: unit.Dp(14), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(a.th, timeSp, timeStr)
					lbl.Font.Weight = font.SemiBold
					lbl.Color = color.NRGBA{R: fgPrimary.R, G: fgPrimary.G, B: fgPrimary.B, A: 240}
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(a.th, dateSp, dateStr)
					lbl.Font.Weight = font.Medium
					lbl.Color = color.NRGBA{R: fgMuted.R, G: fgMuted.G, B: fgMuted.B, A: 190}
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}),
			)
		})
	})
}

func (a *App) layoutNowPlayingTopBar(gtx layout.Context, v frameView, padX unit.Dp, fg color.NRGBA) layout.Dimensions {
	snap := v.snap
	isFullscreen := v.winMode == app.Fullscreen
	barW := gtx.Constraints.Max.X
	fgIdle := color.NRGBA{R: 226, G: 232, B: 240, A: 205}
	hoverBg := color.NRGBA{R: 255, G: 255, B: 255, A: 34}
	activeCol := color.NRGBA{R: 112, G: 152, B: 255, A: 255}
	npQualityAnchorX := gtx.Dp(padX) + barW - gtx.Dp(unit.Dp(198))

	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.iconComponentButton(gtx, &a.btnNpCollapse, a.icons.ExpandMore, unit.Dp(24), fgIdle, fg, fg, hoverBg, false, false, func() {
				a.showNowPlaying = false
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return a.dragTitleSpacer(gtx, unit.Dp(36))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var controls []layout.FlexChild
			if isFullscreen {
				controls = append(controls,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.iconComponentButton(gtx, &a.btnNpClock, a.icons.Schedule, unit.Dp(20), fgIdle, fg, activeCol, hoverBg, snap.ShowClock, snap.ShowClock, func() {
							next := !snap.ShowClock
							a.sendControl(protocol.ControlRequest{Action: "set_show_clock", ShowClock: &next})
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				)
			}
			controls = append(controls,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.lyricComponentButton(gtx, &a.btnNpShowLyric, fgIdle, fg, activeCol, hoverBg, snap.LyricEnabled, func() {
						a.userToggleDesktopLyric()
					})
				}),
			)
			if snap.LyricEnabled {
				controls = append(controls,
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						ic := a.icons.Lock
						if !snap.LyricLocked {
							ic = a.icons.LockOpen
						}
						return a.iconComponentButton(gtx, &a.btnNpLock, ic, unit.Dp(18), fgIdle, fg, activeCol, hoverBg, !snap.LyricLocked, false, func() {
							a.sendControl(protocol.ControlRequest{Action: "lyric_lock"})
						})
					}),
				)
			}
			controls = append(controls,
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.qualityComponentButton(gtx, &a.btnNpQuality, qualityShort(snap.Quality), v.qualityMenuOpen && v.qualityMenuDown, fgIdle, fg, activeCol, hoverBg, func() {
						a.toggleQualityMenu(true, npQualityAnchorX)
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.iconComponentButton(gtx, &a.btnNpQueue, a.icons.QueueMusic, unit.Dp(20), fgIdle, fg, activeCol, hoverBg, v.queueOpen, v.queueOpen, func() {
						a.queueOpen = !a.queueOpen
						if a.queueOpen {
							a.refreshState()
						}
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.layoutWindowControls(gtx, v.winMode, &a.btnNpFullscreen, &a.btnNpWinMin, &a.btnNpWinMax, &a.btnNpWinClose, fg, color.NRGBA{R: 255, G: 255, B: 255, A: 36})
				}),
			)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, controls...)
		}),
	)
}

func (a *App) layoutNowPlayingLeft(gtx layout.Context, v frameView, coverOp paint.ImageOp, coverReady bool, fgPrimary, fgMuted color.NRGBA) layout.Dimensions {
	snap := v.snap
	leftW := gtx.Constraints.Max.X
	stageH := gtx.Constraints.Max.Y
	hoverBg := color.NRGBA{R: 255, G: 255, B: 255, A: 34}
	activeCol := color.NRGBA{R: 112, G: 152, B: 255, A: 255}

	maxCover := leftW - gtx.Dp(unit.Dp(40))
	if hCap := int(float32(stageH) * 0.50); hCap > 0 && hCap < maxCover {
		maxCover = hCap
	}
	dp440 := gtx.Dp(unit.Dp(440))
	if maxCover > dp440 {
		maxCover = dp440
	}
	dp180 := gtx.Dp(unit.Dp(180))
	if maxCover < dp180 {
		maxCover = dp180
	}
	if maxCover > leftW && leftW > 0 {
		maxCover = leftW
	}

	ctrlW := maxCover
	dp380 := gtx.Dp(unit.Dp(380))
	dp460 := gtx.Dp(unit.Dp(460))
	if ctrlW < dp380 {
		ctrlW = dp380
	}
	if ctrlW > dp460 {
		ctrlW = dp460
	}
	if maxAvail := leftW - gtx.Dp(unit.Dp(12)); maxAvail > 0 && ctrlW > maxAvail {
		ctrlW = maxAvail
	}

	constrainCtrl := func(w layout.Widget) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max.X = ctrlW
				gtx.Constraints.Min.X = ctrlW
				return w(gtx)
			})
		}
	}

	gtx.Constraints.Min = gtx.Constraints.Max
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = 0
		gtx.Constraints.Min.X = leftW
		gtx.Constraints.Max.X = leftW
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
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
			layout.Rigid(constrainCtrl(func(gtx layout.Context) layout.Dimensions {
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
											hover, _ := a.animState(&a.btnNpArtist)
											lbl := material.Label(a.th, unit.Sp(14), sub)
											lbl.Color = fgMuted
											if snap.Current != nil {
												lbl.Color = lerpNRGBA(fgMuted, fgPrimary, hover)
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
						idleCol := fgMuted
						hoverCol := fgPrimary
						if liked {
							ic = a.icons.Favorite
							idleCol = v.pal.Heart
							hoverCol = v.pal.Heart
						}
						renderHeart := func(gtx layout.Context) layout.Dimensions {
							return a.iconComponentButton(gtx, &a.btnNpHeart, ic, unit.Dp(22), idleCol, hoverCol, v.pal.Heart, hoverBg, liked, false, func() {
								if snap.Current != nil {
									a.sendControl(protocol.ControlRequest{Action: "like"})
								}
							})
						}
						if a.heartPop > 0.001 {
							popScale := float32(1.0 + 0.28*math.Sin(math.Pi*float64(a.heartPop)))
							macro := op.Record(gtx.Ops)
							dims := renderHeart(gtx)
							call := macro.Stop()
							center := f32.Pt(float32(dims.Size.X)/2, float32(dims.Size.Y)/2)
							tr := f32.AffineId().
								Offset(center.Mul(-1)).
								Scale(f32.Point{}, f32.Pt(popScale, popScale)).
								Offset(center)
							defer op.Affine(tr).Push(gtx.Ops).Pop()
							call.Add(gtx.Ops)
							return dims
						}
						return renderHeart(gtx)
					}),
				)
			})),
			layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
			layout.Rigid(constrainCtrl(func(gtx layout.Context) layout.Dimensions {
				return a.layoutSeekSlider(gtx, v, true, fgMuted)
			})),
			layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
			layout.Rigid(constrainCtrl(func(gtx layout.Context) layout.Dimensions {
				modeActive := snap.PlayMode != "" && snap.PlayMode != "list"
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.iconComponentButton(gtx, &a.btnNpMode, a.modeIcon(snap.PlayMode), unit.Dp(20), fgMuted, fgPrimary, activeCol, hoverBg, modeActive, modeActive, func() {
								a.sendControl(protocol.ControlRequest{Action: "mode", Mode: nextMode(snap.PlayMode)})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.iconComponentButton(gtx, &a.btnNpPrev, a.icons.Prev, unit.Dp(26), fgPrimary, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, fgPrimary, hoverBg, false, false, func() {
								a.sendControl(protocol.ControlRequest{Action: "prev"})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							ic := a.icons.Play
							if snap.Playing {
								ic = a.icons.Pause
							}
							if a.btnNpPlay.Clicked(gtx) {
								a.sendControl(protocol.ControlRequest{Action: "toggle"})
							}
							return a.btnNpPlay.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								hover, _ := a.animState(&a.btnNpPlay)
								return a.withSpringScale(gtx, &a.btnNpPlay, 0.05, 0.08, func(gtx layout.Context) layout.Dimensions {
									sz := image.Pt(gtx.Dp(unit.Dp(52)), gtx.Dp(unit.Dp(52)))
									gtx.Constraints = layout.Exact(sz)
									baseBg := color.NRGBA{R: 255, G: 255, B: 255, A: 245}
									baseIcon := color.NRGBA{R: 24, G: 24, B: 28, A: 255}
									bg := lerpNRGBA(baseBg, v.pal.Accent, hover)
									iconCol := lerpNRGBA(baseIcon, v.pal.AccentFg, hover)
									fillRoundRect(gtx.Ops, sz, sz.X/2, bg)
									return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return drawIcon(gtx, ic, unit.Dp(28), iconCol)
									})
								})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.iconComponentButton(gtx, &a.btnNpNext, a.icons.Next, unit.Dp(26), fgPrimary, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, fgPrimary, hoverBg, false, false, func() {
								a.sendControl(protocol.ControlRequest{Action: "next"})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.layoutVolumeSlider(gtx, v, 64, fgMuted, color.NRGBA{R: 255, G: 255, B: 255, A: 235}, &a.btnNpMute, &a.npVolScrollTag)
						}),
					)
				})
			})),
		)
	})
}

func scaleColorAlpha(c color.NRGBA, alpha float32) color.NRGBA {
	if alpha >= 0.999 {
		return c
	}
	if alpha <= 0 {
		c.A = 0
		return c
	}
	c.A = uint8(math.Round(float64(c.A) * float64(alpha)))
	return c
}

func (a *App) layoutNowPlayingLyrics(gtx layout.Context, snap protocol.PlayerSnapshot, now time.Time, winWidthDp float32) layout.Dimensions {
	if len(snap.Lyrics) == 0 {
		a.lastLyricCount = 0
		a.lastLyricLine = -1
		a.lyricScrollOffsetPx = 0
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
	springTarget := maxInt(0, snap.ActiveLine-2)
	if snap.ActiveLine >= 0 && snap.ActiveLine != a.lastLyricLine {
		prevFirst := a.lyricList.List.Position.First
		prevOff := a.lyricList.List.Position.Offset
		a.lastLyricLine = snap.ActiveLine
		a.lyricActiveFlash = 0
		a.widgetAnimating = true
		if now.Sub(a.manualScrollAt) > 3500*time.Millisecond {
			target := maxInt(0, snap.ActiveLine-2)
			estRowPx := maxInt(40, gtx.Dp(unit.Dp(58)))
			deltaPx := (target-prevFirst)*estRowPx - prevOff
			if deltaPx > 4*estRowPx {
				deltaPx = 4 * estRowPx
			} else if deltaPx < -4*estRowPx {
				deltaPx = -4 * estRowPx
			}
			a.lyricList.List.Position.First = target
			a.lyricList.List.Position.Offset = -deltaPx
			a.lyricList.List.Position.BeforeEnd = false
			a.lyricScrollOffsetPx = float32(-deltaPx)
			springTarget = target
			didAutoScroll = true
		}
	}

	appliedSpringOffset := false
	springOff := 0
	if !didAutoScroll && snap.ActiveLine >= 0 && now.Sub(a.manualScrollAt) > 3500*time.Millisecond && math.Abs(float64(a.lyricScrollOffsetPx)) > 0.35 {
		springOff = int(math.Round(float64(a.lyricScrollOffsetPx)))
		a.lyricList.List.Position.First = springTarget
		a.lyricList.List.Position.Offset = springOff
		a.lyricList.List.Position.BeforeEnd = false
		appliedSpringOffset = true
	}

	baseSp := unit.Sp(19)
	activeSp := unit.Sp(24)
	subSp := unit.Sp(14)
	activeSubSp := unit.Sp(16)
	if winWidthDp >= 1750 {
		baseSp = unit.Sp(23)
		activeSp = unit.Sp(28)
		subSp = unit.Sp(16)
		activeSubSp = unit.Sp(18)
	} else if winWidthDp >= 1400 {
		baseSp = unit.Sp(21)
		activeSp = unit.Sp(26)
		subSp = unit.Sp(15)
		activeSubSp = unit.Sp(17)
	}

	sameCount := a.lastLyricCount == len(snap.Lyrics)
	a.lastLyricCount = len(snap.Lyrics)
	posBefore := a.lyricList.List.Position
	prependedH := 0

	ls := material.List(a.th, &a.lyricList)
	ls.AnchorStrategy = material.Overlay
	ls.Track.Color = color.NRGBA{}
	ls.Indicator.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 48}
	ls.Indicator.HoverColor = color.NRGBA{R: 255, G: 255, B: 255, A: 96}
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

		rowDims := centerConstrainedX(gtx, unit.Dp(660), func(gtx layout.Context) layout.Dimensions {
			return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				hover, _ := a.animState(clk)
				padV := unit.Dp(10)
				if isActive {
					padV = unit.Dp(14)
				} else if hover > 0.01 {
					alpha = alpha + (0.88-alpha)*hover
				}

				renderLine := func(gtx layout.Context) layout.Dimensions {
					return layout.Stack{Alignment: layout.W}.Layout(gtx,
						layout.Expanded(func(gtx layout.Context) layout.Dimensions {
							if !isActive && hover > 0.01 {
								insetL := gtx.Dp(unit.Dp(8))
								insetR := gtx.Dp(unit.Dp(12))
								boxW := gtx.Constraints.Min.X - insetL - insetR
								if boxW > 0 && gtx.Constraints.Min.Y > 0 {
									tStack := op.Offset(image.Pt(insetL, 0)).Push(gtx.Ops)
									fillRoundRect(gtx.Ops, image.Pt(boxW, gtx.Constraints.Min.Y), gtx.Dp(unit.Dp(10)), scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 10}, hover))
									tStack.Pop()
								}
							}
							return layout.Dimensions{Size: gtx.Constraints.Min}
						}),
						layout.Stacked(func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return layout.Inset{Top: padV, Bottom: padV, Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if isActive && len(line.Words) > 0 {
											return a.layoutWrappedYRCWords(gtx, line.Words, snap.PositionMs+snap.OffsetMs, activeSp, alpha)
										}
										sz := baseSp
										w := font.Medium
										c := scaleColorAlpha(color.NRGBA{R: 245, G: 245, B: 247, A: 255}, alpha)
										if isActive {
											sz = activeSp
											w = font.Bold
											c = scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 255}, alpha)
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
											subSize := subSp
											if isActive {
												subSize = activeSubSp
											}
											lbl := material.Label(a.th, subSize, line.Translation)
											lbl.Color = scaleColorAlpha(color.NRGBA{R: 226, G: 232, B: 240, A: 225}, alpha)
											return lbl.Layout(gtx)
										})
									}),
								)
							})
						}),
					)
				}

				if isActive && a.lyricActiveFlash > 0.001 && a.lyricActiveFlash < 0.999 {
					bloom := float32(1.0 + 0.022*math.Sin(math.Pi*float64(a.lyricActiveFlash)))
					macro := op.Record(gtx.Ops)
					d := renderLine(gtx)
					call := macro.Stop()
					if d.Size.X > 0 && d.Size.Y > 0 {
						center := f32.Pt(float32(d.Size.X)/2, float32(d.Size.Y)/2)
						tr := f32.AffineId().
							Offset(center.Mul(-1)).
							Scale(f32.Point{}, f32.Pt(bloom, bloom)).
							Offset(center)
						defer op.Affine(tr).Push(gtx.Ops).Pop()
					}
					call.Add(gtx.Ops)
					return d
				}
				return renderLine(gtx)
			})
		})
		if appliedSpringOffset && idx < springTarget {
			prependedH += rowDims.Size.Y
		}
		return rowDims
	})

	posAfter := a.lyricList.List.Position
	manualWheelMidSpring := false
	if appliedSpringOffset && springOff < 0 && posAfter.First+posAfter.Count < len(snap.Lyrics) {
		expectedOff := springOff + prependedH
		if expectedOff >= 0 && math.Abs(float64(posAfter.Offset-expectedOff)) > 4 {
			manualWheelMidSpring = true
		}
	}
	if a.lyricList.List.Dragging() ||
		a.lyricList.Scrollbar.Dragging() ||
		a.lyricList.Scrollbar.ScrollDistance() != 0 ||
		manualWheelMidSpring ||
		(!didAutoScroll && !appliedSpringOffset && sameCount && (posAfter.First != posBefore.First || posAfter.Offset != posBefore.Offset)) {
		a.manualScrollAt = now
		a.lyricScrollOffsetPx = 0
	}
	return dims
}

func splitEdgeSpaces(s string) (lead int, core string, trail int) {
	i := 0
	for i < len(s) && s[i] == ' ' {
		lead++
		i++
	}
	if i == len(s) {
		return lead, "", 0
	}
	j := len(s)
	for j > i && s[j-1] == ' ' {
		trail++
		j--
	}
	return lead, s[i:j], trail
}

func (a *App) layoutWrappedYRCWords(gtx layout.Context, words []protocol.LyricWord, posMs int64, size unit.Sp, alpha float32) layout.Dimensions {
	unitPx := maxInt(1, gtx.Dp(unit.Dp(float32(size)*0.54)))
	maxUnits := (gtx.Constraints.Max.X - gtx.Dp(unit.Dp(32))) / unitPx
	if maxUnits < 14 {
		maxUnits = 14
	}

	spacePx := gtx.Dp(unit.Dp(float32(size) * 0.28))
	if spacePx < 3 {
		spacePx = 3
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
			wordChildren := make([]layout.FlexChild, 0, len(r)*2)
			for _, w := range r {
				word := w
				lead, core, trail := splitEdgeSpaces(word.Text)
				if lead > 0 {
					wPx := lead * spacePx
					wordChildren = append(wordChildren, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Dimensions{Size: image.Pt(wPx, 0)}
					}))
				}
				if core != "" {
					wordChildren = append(wordChildren, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						c := color.NRGBA{R: 255, G: 255, B: 255, A: 125}
						if posMs >= word.EndMs && word.EndMs > word.StartMs {
							c = color.NRGBA{R: 130, G: 168, B: 255, A: 255}
						} else if posMs >= word.StartMs {
							c = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
						}
						lbl := material.Label(a.th, size, core)
						lbl.Font.Weight = font.Bold
						lbl.Color = scaleColorAlpha(c, alpha)
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}))
				}
				if trail > 0 {
					wPx := trail * spacePx
					wordChildren = append(wordChildren, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Dimensions{Size: image.Pt(wPx, 0)}
					}))
				}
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
