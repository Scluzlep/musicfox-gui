package ui

import (
	"image"
	"image/color"
	"math"
	"strings"
	"time"
	"unicode"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func formatPlaySourceLabel(src *protocol.PlaySource) string {
	if src == nil || strings.TrimSpace(src.Kind) == "" {
		return ""
	}
	name := strings.TrimSpace(src.Name)
	switch strings.ToLower(strings.TrimSpace(src.Kind)) {
	case "playlist":
		if name != "" {
			return "歌单 · " + name
		}
		return "歌单"
	case "album":
		if name != "" {
			return "专辑 · " + name
		}
		return "专辑"
	case "artist":
		if name != "" {
			return "歌手 · " + name
		}
		return "歌手"
	case "search":
		if name != "" {
			return "搜索 · " + name
		}
		return "搜索结果"
	case "fm":
		return "私人 FM"
	case "recent":
		return "最近播放"
	case "intelligence":
		return "心动模式"
	case "cloud":
		return "音乐云盘"
	case "toplist":
		if name != "" {
			return "排行榜 · " + name
		}
		return "排行榜"
	case "daily":
		return "每日推荐"
	case "explore":
		if name != "" {
			return "发现 · " + name
		}
		return "发现歌单"
	default:
		return name
	}
}

func (a *App) layoutNowPlaying(gtx layout.Context, v frameView) layout.Dimensions {
	snap := v.snap
	now := gtx.Now
	if a.npStartTime.IsZero() {
		a.npStartTime = now
	}
	if a.npChromeLastMove.IsZero() {
		a.npChromeLastMove = now
		a.npChromeAlpha = 1
	}

	dt := a.frameDt
	if dt <= 0 {
		dt = now.Sub(a.lastAnimTime).Seconds()
		if dt <= 0 || dt > 0.1 {
			dt = 1.0 / 120.0
		}
	}
	a.lastAnimTime = now

	isFullscreen := v.winMode == app.Fullscreen
	chromeTarget := float32(1.0)
	if isFullscreen && !v.qualityMenuOpen && !a.npVolOpen && !a.volDragging && !a.npSeeking && now.Sub(a.npChromeLastMove) > 2200*time.Millisecond {
		chromeTarget = 0
	}
	if !isFullscreen {
		a.npChromeLastMove = now
		chromeTarget = 1.0
	}
	if expApproach(&a.npChromeAlpha, chromeTarget, dt, 10.0, 0.004) {
		a.widgetAnimating = true
		gtx.Execute(op.InvalidateCmd{})
	}
	if isFullscreen && chromeTarget > 0.5 && !v.qualityMenuOpen && !a.npVolOpen {
		hideAt := a.npChromeLastMove.Add(2250 * time.Millisecond)
		if hideAt.After(now) {
			gtx.Execute(op.InvalidateCmd{At: hideAt})
		}
	}

	if isFullscreen && snap.ShowClock {
		nextMin := now.Truncate(time.Minute).Add(time.Minute)
		if !nextMin.After(now) {
			nextMin = now.Add(time.Minute)
		}
		gtx.Execute(op.InvalidateCmd{At: nextMin})
	}

	var curURL string
	if snap.Current != nil {
		curURL = snap.Current.PicURL
	}
	hero := a.covers.GetHero(curURL)
	if hero.HasAccent {
		if !a.albumAccentOK {
			a.albumAccentCur = hero.Accent
		}
		a.albumAccent = hero.Accent
		a.albumAccentOK = true
	} else if curURL == "" {
		a.albumAccentOK = false
	}

	fgPrimary := color.NRGBA{R: 248, G: 250, B: 252, A: 255}
	fgMuted := color.NRGBA{R: 226, G: 232, B: 240, A: 185}

	pxPerDp := gtx.Metric.PxPerDp
	if pxPerDp <= 0 {
		pxPerDp = 1
	}
	imgScale := float32(1.0) / pxPerDp
	winWidthDp := float32(gtx.Constraints.Max.X) / pxPerDp
	padX := unit.Dp(32)
	padY := unit.Dp(18)
	if winWidthDp >= 1400 {
		padX = unit.Dp(48)
		padY = unit.Dp(22)
	}

	bgMode := config.NormalizeLyricsBackground(snap.LyricsBackground)

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Max
			bleed := a.fullBleedRect(sz)
			bsz := bleed.Size()
			if bsz.X <= 0 || bsz.Y <= 0 {
				bsz = sz
				bleed = image.Rectangle{Max: sz}
			}
			bleedOff := op.Offset(bleed.Min).Push(gtx.Ops)
			defer bleedOff.Pop()
			bgGtx := gtx
			bgGtx.Constraints = layout.Exact(bsz)
			switch bgMode {
			case "off":
				paint.FillShape(bgGtx.Ops, color.NRGBA{R: 28, G: 29, B: 34, A: 255}, clip.Rect{Max: bsz}.Op())
				return layout.Dimensions{Size: sz}
			case "gradient":
				bgOp := a.covers.RenderFluidBackground(hero.Palette, 0)
				widget.Image{Src: bgOp, Fit: widget.Fill, Scale: imgScale}.Layout(bgGtx)
				paint.FillShape(bgGtx.Ops, color.NRGBA{R: 12, G: 14, B: 18, A: 118}, clip.Rect{Max: bsz}.Op())
				return layout.Dimensions{Size: sz}
			case "dynamic":
				if hero.HasBlur {
					paint.FillShape(bgGtx.Ops, color.NRGBA{R: 20, G: 22, B: 26, A: 255}, clip.Rect{Max: bsz}.Op())
					defer clip.Rect{Max: bsz}.Push(bgGtx.Ops).Pop()
					elapsed := float64(now.Sub(a.npStartTime).Seconds())
					if v.snap.Playing {
						bgGtx.Execute(op.InvalidateCmd{})
					}
					w1, h1 := evenPx(float64(bsz.X)*1.48), evenPx(float64(bsz.Y)*1.48)
					dx1 := int(math.Round(float64(bsz.X) * (-0.20 + 0.07*math.Sin(elapsed*0.26))))
					dy1 := int(math.Round(float64(bsz.Y) * (-0.20 + 0.07*math.Cos(elapsed*0.21))))
					o1 := op.Offset(image.Pt(dx1, dy1)).Push(bgGtx.Ops)
					c1 := bgGtx
					c1.Constraints = layout.Exact(image.Pt(w1, h1))
					widget.Image{Src: hero.BgBlurOp, Fit: widget.Cover, Position: layout.Center, Scale: imgScale}.Layout(c1)
					o1.Pop()

					softSrc := hero.BgBlurSoftOp
					if softSrc.Size() == (image.Point{}) {
						softSrc = hero.BgBlurOp
					}
					w2, h2 := evenPx(float64(bsz.X)*1.38), evenPx(float64(bsz.Y)*1.38)
					dx2 := int(math.Round(float64(bsz.X) * (-0.16 + 0.08*math.Cos(elapsed*0.19))))
					dy2 := int(math.Round(float64(bsz.Y) * (-0.18 + 0.06*math.Sin(elapsed*0.29))))
					o2 := op.Offset(image.Pt(dx2, dy2)).Push(bgGtx.Ops)
					c2 := bgGtx
					c2.Constraints = layout.Exact(image.Pt(w2, h2))
					widget.Image{Src: softSrc, Fit: widget.Cover, Position: layout.Center, Scale: imgScale}.Layout(c2)
					o2.Pop()

					paint.FillShape(bgGtx.Ops, color.NRGBA{R: 10, G: 12, B: 16, A: 72}, clip.Rect{Max: bsz}.Op())
					return layout.Dimensions{Size: sz}
				}
				bgOp := a.covers.RenderFluidBackground(hero.Palette, 0)
				widget.Image{Src: bgOp, Fit: widget.Fill, Scale: imgScale}.Layout(bgGtx)
				paint.FillShape(bgGtx.Ops, color.NRGBA{R: 12, G: 14, B: 18, A: 118}, clip.Rect{Max: bsz}.Op())
				return layout.Dimensions{Size: sz}
			default: // "blur"
				paint.FillShape(bgGtx.Ops, color.NRGBA{R: 18, G: 20, B: 24, A: 255}, clip.Rect{Max: bsz}.Op())
				if hero.HasBlur {
					widget.Image{Src: hero.BgBlurOp, Fit: widget.Cover, Position: layout.Center, Scale: imgScale}.Layout(bgGtx)
					paint.FillShape(bgGtx.Ops, color.NRGBA{R: 10, G: 12, B: 16, A: 76}, clip.Rect{Max: bsz}.Op())
					return layout.Dimensions{Size: sz}
				}
				bgOp := a.covers.RenderFluidBackground(hero.Palette, 0)
				widget.Image{Src: bgOp, Fit: widget.Fill, Scale: imgScale}.Layout(bgGtx)
				paint.FillShape(bgGtx.Ops, color.NRGBA{R: 12, G: 14, B: 18, A: 118}, clip.Rect{Max: bsz}.Op())
				return layout.Dimensions{Size: sz}
			}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if isMobileLayout(gtx) {
				return a.layoutMobileNowPlayingStage(gtx, v, hero.Op, hero.Ready, fgPrimary, fgMuted, now, winWidthDp)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.layoutNowPlayingTopBar(gtx, v, fgPrimary)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(10), Bottom: padY, Left: padX, Right: padX}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = gtx.Constraints.Max
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							stageW := gtx.Constraints.Max.X
							maxStageW := gtx.Dp(unit.Dp(1460))
							if stageW > maxStageW {
								stageW = maxStageW
							}
							gtx.Constraints.Max.X = stageW
							gtx.Constraints.Min.X = stageW
							gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
							gapW := unit.Dp(36)
							if winWidthDp >= 1400 {
								gapW = unit.Dp(54)
							}
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(0.45, func(gtx layout.Context) layout.Dimensions {
									return a.layoutNowPlayingLeft(gtx, v, hero.Op, hero.Ready, fgPrimary, fgMuted)
								}),
								layout.Rigid(layout.Spacer{Width: gapW}.Layout),
								layout.Flexed(0.55, func(gtx layout.Context) layout.Dimensions {
									return a.layoutNowPlayingLyrics(gtx, snap, now, winWidthDp)
								}),
							)
						})
					})
				}),
			)
		}),
	)
}

func (a *App) layoutNowPlayingTopBar(gtx layout.Context, v frameView, fg color.NRGBA) layout.Dimensions {
	snap := v.snap
	isFullscreen := v.winMode == app.Fullscreen
	h := gtx.Dp(unit.Dp(54))
	gtx.Constraints.Min.Y = h
	gtx.Constraints.Max.Y = h
	barW := gtx.Constraints.Max.X
	chromeA := a.npChromeAlpha
	if !isFullscreen {
		chromeA = 1
	}

	fgScaled := scaleColorAlpha(fg, chromeA)
	fgIdle := scaleColorAlpha(color.NRGBA{R: 232, G: 236, B: 242, A: 200}, chromeA)
	hoverBg := scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 30}, chromeA)
	neutralActiveBg := scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 44}, chromeA)
	winHoverBg := scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 36}, chromeA)
	dividerCol := scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 48}, chromeA)
	npQualityAnchorX := barW - gtx.Dp(unit.Dp(242))
	if !platformShowDesktopWindowControls() {
		npQualityAnchorX = barW - gtx.Dp(unit.Dp(74))
	}

	srcLabel := formatPlaySourceLabel(snap.Source)

	leftInset := unit.Dp(18) + platformTopLeftInset(v.winMode)
	return layout.Inset{Left: leftInset, Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if chromeA <= 0.02 {
					return layout.Dimensions{Size: image.Pt(gtx.Dp(unit.Dp(34)), gtx.Dp(unit.Dp(32)))}
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.iconComponentButton(gtx, &a.btnNpCollapse, a.icons.ExpandMore, unit.Dp(24), fgIdle, fgScaled, fgScaled, hoverBg, false, false, func() {
							a.setShowNowPlaying(false)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if srcLabel == "" {
							return layout.Dimensions{}
						}
						if a.btnNpSource.Clicked(gtx) {
							a.setShowNowPlaying(false)
							a.navigateToPlaySource(snap.Source)
						}
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return a.btnNpSource.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								hover, _ := a.animState(&a.btnNpSource)
								txtCol := scaleColorAlpha(lerpNRGBA(color.NRGBA{R: 255, G: 255, B: 255, A: 145}, color.NRGBA{R: 255, G: 255, B: 255, A: 240}, hover), chromeA)
								bg := scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 22}, hover*chromeA)
								return drawBox(gtx, gtx.Dp(unit.Dp(7)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(12), "来自 "+srcLabel)
										lbl.Color = txtCol
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									})
								})
							})
						})
					}),
				)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return a.dragTitleSpacer(gtx, unit.Dp(54))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if chromeA <= 0.02 {
					return layout.Dimensions{Size: image.Pt(gtx.Dp(unit.Dp(32)), gtx.Dp(unit.Dp(32)))}
				}
				var controlsBuf [12]layout.FlexChild
				controls := controlsBuf[:0]
				if isFullscreen {
					controls = append(controls,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.iconComponentButton(gtx, &a.btnNpClock, a.icons.Schedule, unit.Dp(19), fgIdle, fgScaled, fgScaled, hoverBg, snap.ShowClock, false, func() {
								next := !snap.ShowClock
								a.sendControl(protocol.ControlRequest{Action: "set_show_clock", ShowClock: &next})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					)
				}
				// Lock appears to the LEFT of 词 so 词 and right controls never shift position!
				if snap.LyricEnabled {
					controls = append(controls,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							ic := a.icons.LockOpen
							if snap.LyricLocked {
								ic = a.icons.Lock
							}
							return a.iconComponentButton(gtx, &a.btnNpLock, ic, unit.Dp(18), fgIdle, fgScaled, fgScaled, neutralActiveBg, snap.LyricLocked, false, func() {
								a.sendControl(protocol.ControlRequest{Action: "lyric_lock"})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					)
				}
				controls = append(controls,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.lyricComponentButton(gtx, &a.btnNpShowLyric, fgIdle, fgScaled, fgScaled, neutralActiveBg, snap.LyricEnabled, func() {
							a.userToggleDesktopLyric()
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.qualityComponentButton(gtx, &a.btnNpQuality, qualityShort(snap.Quality), v.qualityMenuOpen && v.qualityMenuDown, fgIdle, fgScaled, fgScaled, hoverBg, func() {
							a.toggleQualityMenu(true, npQualityAnchorX)
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.iconComponentButton(gtx, &a.btnNpQueue, a.icons.QueueMusic, unit.Dp(19), fgIdle, fgScaled, fgScaled, neutralActiveBg, v.queueOpen, false, func() {
							a.queueOpen = !a.queueOpen
							if a.queueOpen {
								a.refreshState()
							}
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.layoutWindowControlsWithDivider(gtx, v.winMode, &a.btnNpMiniMode, &a.btnNpFullscreen, &a.btnNpWinMin, &a.btnNpWinMax, &a.btnNpWinClose, fgScaled, winHoverBg, dividerCol)
					}),
				)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, controls...)
			}),
		)
	})
}

func (a *App) layoutNowPlayingLeft(gtx layout.Context, v frameView, coverOp paint.ImageOp, coverReady bool, fgPrimary, fgMuted color.NRGBA) layout.Dimensions {
	snap := v.snap
	leftW := gtx.Constraints.Max.X
	stageH := gtx.Constraints.Max.Y
	isFullscreen := v.winMode == app.Fullscreen
	hoverBg := color.NRGBA{R: 255, G: 255, B: 255, A: 28}

	reserveH := gtx.Dp(unit.Dp(185))
	if isFullscreen && snap.ShowClock {
		reserveH += gtx.Dp(unit.Dp(52))
	}
	availH := stageH - reserveH
	if availH < gtx.Dp(unit.Dp(200)) {
		availH = gtx.Dp(unit.Dp(200))
	}
	maxCover := int(float32(stageH) * 0.52)
	if availH < maxCover {
		maxCover = availH
	}
	if wCap := leftW - gtx.Dp(unit.Dp(36)); wCap > 0 && wCap < maxCover {
		maxCover = wCap
	}
	dp540 := gtx.Dp(unit.Dp(540))
	if maxCover > dp540 {
		maxCover = dp540
	}
	dp210 := gtx.Dp(unit.Dp(210))
	if maxCover < dp210 {
		maxCover = dp210
	}
	if maxCover > leftW && leftW > 0 {
		maxCover = leftW
	}
	a.lastNpClockRendered = isFullscreen && snap.ShowClock
	a.lastNpCoverPx = maxCover

	ctrlW := maxCover
	dp300 := gtx.Dp(unit.Dp(300))
	if ctrlW < dp300 && leftW >= dp300+gtx.Dp(unit.Dp(12)) {
		ctrlW = dp300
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
		usedH := 0
		leftStackDims := layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !isFullscreen || !snap.ShowClock {
					return layout.Dimensions{}
				}
				timeStr := time.Now().Local().Format("15:04")
				dims := layout.Inset{Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(34), timeStr)
						lbl.Font.Typeface = a.uiTypeface
						lbl.Font.Weight = font.Medium
						lbl.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 238}
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					})
				})
				usedH += dims.Size.Y
				return dims
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				sz := image.Pt(maxCover, maxCover)
				dims := layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Exact(sz)
					radius := gtx.Dp(unit.Dp(14))
					drawCoverShadow(gtx.Ops, sz, radius)
					defer clip.UniformRRect(image.Rectangle{Max: sz}, radius).Push(gtx.Ops).Pop()
					if coverReady {
						widget.Image{Src: coverOp, Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
					} else {
						fillRoundRect(gtx.Ops, sz, radius, color.NRGBA{R: 38, G: 41, B: 48, A: 228})
						layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return drawIcon(gtx, a.icons.Audiotrack, unit.Dp(56), color.NRGBA{R: 255, G: 255, B: 255, A: 110})
						})
					}
					strokeRoundRect(gtx.Ops, sz, radius, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 30})
					return layout.Dimensions{Size: sz}
				})
				usedH += dims.Size.Y
				return dims
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims := layout.Spacer{Height: unit.Dp(18)}.Layout(gtx)
				usedH += dims.Size.Y
				return dims
			}),
			layout.Rigid(constrainCtrl(func(gtx layout.Context) layout.Dimensions {
				title := "未在播放"
				artist := "选择歌曲开始播放"
				album := ""
				liked := false
				isCloud := false
				var artists []protocol.ArtistBrief
				if snap.Current != nil {
					title = snap.Current.Name
					artist = snap.Current.Artist
					album = snap.Current.Album
					liked = snap.Current.Liked
					isCloud = snap.Current.IsCloud
					artists = snap.Current.Artists
				}
				dims := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(20), title)
								lbl.Font.Weight = font.Bold
								lbl.Color = fgPrimary
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								var children []layout.FlexChild
								if isCloud {
									children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Right: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return drawIcon(gtx, a.icons.CloudQueue, unit.Dp(14), fgMuted)
										})
									}))
								}
								if snap.Current != nil && len(artists) > 0 {
									limit := len(artists)
									if limit > len(a.btnNpArtistClicks) {
										limit = len(a.btnNpArtistClicks)
									}
									for i := 0; i < limit; i++ {
										idx := i
										ar := artists[idx]
										if idx > 0 {
											children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												lbl := material.Label(a.th, unit.Sp(13), " / ")
												lbl.Color = fgMuted
												lbl.MaxLines = 1
												return lbl.Layout(gtx)
											}))
										}
										children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											clk := &a.btnNpArtistClicks[idx]
											if clk.Clicked(gtx) {
												a.openArtistFromTrack(*snap.Current, idx)
											}
											return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												hover, _ := a.animState(clk)
												lbl := material.Label(a.th, unit.Sp(13), ar.Name)
												lbl.Color = lerpNRGBA(fgMuted, fgPrimary, hover)
												lbl.MaxLines = 1
												return lbl.Layout(gtx)
											})
										}))
									}
								} else if artist != "" {
									children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if a.btnNpArtist.Clicked(gtx) && snap.Current != nil {
											a.openArtistFromTrack(*snap.Current, 0)
										}
										return a.btnNpArtist.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											hover, _ := a.animState(&a.btnNpArtist)
											lbl := material.Label(a.th, unit.Sp(13), artist)
											lbl.Color = fgMuted
											if snap.Current != nil {
												lbl.Color = lerpNRGBA(fgMuted, fgPrimary, hover)
											}
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										})
									}))
								}
								if album != "" {
									children = append(children,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(a.th, unit.Sp(13), " - ")
											lbl.Color = fgMuted
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										}),
										layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											if a.btnNpAlbum.Clicked(gtx) && snap.Current != nil {
												a.openAlbumFromTrack(*snap.Current)
											}
											return a.btnNpAlbum.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												hover, _ := a.animState(&a.btnNpAlbum)
												lbl := material.Label(a.th, unit.Sp(13), album)
												lbl.Color = lerpNRGBA(fgMuted, fgPrimary, hover)
												lbl.MaxLines = 1
												return lbl.Layout(gtx)
											})
										}),
									)
								}
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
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
							return a.iconComponentButton(gtx, &a.btnNpHeart, ic, unit.Dp(20), idleCol, hoverCol, v.pal.Heart, hoverBg, liked, false, func() {
								if snap.Current != nil {
									a.sendControl(protocol.ControlRequest{Action: "like"})
								}
							})
						}
						heartRow := []layout.FlexChild{
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return renderHeart(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if a.btnNpAddPl.Clicked(gtx) && snap.Current != nil {
									a.openAddToPlaylist(*snap.Current)
								}
								return a.btnNpAddPl.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									hover, _ := a.animState(&a.btnNpAddPl)
									return a.withSpringScale(gtx, &a.btnNpAddPl, 0.05, 0.08, func(gtx layout.Context) layout.Dimensions {
										sz := image.Pt(gtx.Dp(unit.Dp(32)), gtx.Dp(unit.Dp(32)))
										gtx.Constraints = layout.Exact(sz)
										if hover > 0.01 {
											fillRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(8)), scaleColorAlpha(hoverBg, hover))
										}
										col := lerpNRGBA(fgMuted, fgPrimary, hover)
										return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return drawYPMPlusIcon(gtx, unit.Dp(18), col)
										})
									})
								})
							}),
						}
						if snap.Source != nil && snap.Source.Kind == "fm" && snap.Current != nil {
							curID := snap.Current.ID
							heartRow = append(heartRow,
								layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.iconComponentButton(gtx, &a.btnNpFMTrash, a.icons.Delete, unit.Dp(19), fgMuted, fgPrimary, fgPrimary, hoverBg, false, false, func() {
										a.trashFMTrack(curID)
									})
								}),
							)
						}
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, heartRow...)
					}),
				)
				usedH += dims.Size.Y
				return dims
			})),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims := layout.Spacer{Height: unit.Dp(12)}.Layout(gtx)
				usedH += dims.Size.Y
				return dims
			}),
			layout.Rigid(constrainCtrl(func(gtx layout.Context) layout.Dimensions {
				dims := a.layoutNpSeekBar(gtx, v, fgMuted)
				usedH += dims.Size.Y
				return dims
			})),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims := layout.Spacer{Height: unit.Dp(12)}.Layout(gtx)
				usedH += dims.Size.Y
				return dims
			}),
			layout.Rigid(constrainCtrl(func(gtx layout.Context) layout.Dimensions {
				estTotalH := usedH + gtx.Dp(unit.Dp(46))
				a.npBottomSpacePx = maxInt(0, (stageH-estTotalH)/2)
				return a.layoutNpTransport(gtx, v, fgPrimary, fgMuted, hoverBg, leftW)
			})),
		)
		a.npBottomSpacePx = maxInt(0, (stageH-leftStackDims.Size.Y)/2)
		return leftStackDims
	})
}

func (a *App) layoutNpSeekBar(gtx layout.Context, v frameView, timeCol color.NRGBA) layout.Dimensions {
	snap := v.snap
	a.updateSeekFloat(gtx, snap)

	now := gtx.Now
	dt := a.frameDt
	if dt <= 0 {
		dt = 1.0 / 60.0
	}

	barW := gtx.Constraints.Max.X
	hitH := gtx.Dp(unit.Dp(18))

	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &a.npSeekHoverTag,
			Kinds:  pointer.Enter | pointer.Leave | pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
		})
		if !ok {
			break
		}
		pe, isPtr := ev.(pointer.Event)
		if !isPtr {
			continue
		}
		switch pe.Kind {
		case pointer.Enter:
			a.npSeekHover = true
		case pointer.Leave:
			a.npSeekHover = false
		case pointer.Press:
			a.npSeekHover = true
			if barW > 0 && snap.DurationMs > 0 {
				frac := pe.Position.X / float32(barW)
				if frac < 0 {
					frac = 0
				} else if frac > 1 {
					frac = 1
				}
				a.npSeeking = true
				a.seekPreview = frac
				a.seekFloat.Value = frac
			}
		case pointer.Drag:
			if a.npSeeking && barW > 0 && snap.DurationMs > 0 {
				frac := pe.Position.X / float32(barW)
				if frac < 0 {
					frac = 0
				} else if frac > 1 {
					frac = 1
				}
				a.seekPreview = frac
				a.seekFloat.Value = frac
			}
		case pointer.Release, pointer.Cancel:
			if a.npSeeking && snap.DurationMs > 0 {
				pos := int64(float64(a.seekPreview) * float64(snap.DurationMs))
				a.sendControl(protocol.ControlRequest{Action: "seek", Position: pos})
			}
			a.npSeeking = false
		}
	}

	targetDot := float32(0)
	if a.npSeekHover || a.npSeeking {
		targetDot = 1
	}
	if expApproach(&a.npSeekDotAnim, targetDot, dt, 16.0, 0.005) {
		a.widgetAnimating = true
		gtx.Execute(op.InvalidateCmd{})
	}

	curMs := snap.PositionMs
	if a.npSeeking && snap.DurationMs > 0 {
		curMs = int64(float64(a.seekPreview) * float64(snap.DurationMs))
	}
	frac := a.seekFloat.Value
	if a.npSeeking {
		frac = a.seekPreview
	}
	if frac < 0 {
		frac = 0
	} else if frac > 1 {
		frac = 1
	}

	_ = now
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sz := image.Pt(barW, hitH)
			defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, &a.npSeekHoverTag)

			trackH := float32(gtx.Dp(unit.Dp(3))) + float32(gtx.Dp(unit.Dp(1)))*a.npSeekDotAnim
			cy := float32(hitH) / 2
			y0 := cy - trackH/2
			y1 := cy + trackH/2
			r := trackH / 2
			strokeRoundedBar(gtx.Ops, 0, y0, float32(barW), y1, r, color.NRGBA{R: 255, G: 255, B: 255, A: 54})
			fillX := float32(barW) * frac
			if fillX > 0.5 {
				strokeRoundedBar(gtx.Ops, 0, y0, fillX, y1, r, color.NRGBA{R: 255, G: 255, B: 255, A: 235})
			}
			// Dot is hidden at rest; fades/grows in smoothly on hover or drag.
			if a.npSeekDotAnim > 0.02 {
				dotR := float32(gtx.Dp(unit.Dp(5))) * a.npSeekDotAnim
				dotCol := scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 255}, a.npSeekDotAnim)
				strokeRoundedBar(gtx.Ops, fillX-dotR, cy-dotR, fillX+dotR, cy+dotR, dotR, dotCol)
			}
			return layout.Dimensions{Size: sz}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceBetween}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(a.th, unit.Sp(11), formatDurationMs(curMs))
					lbl.Font.Typeface = a.uiTypeface
					lbl.Color = timeCol
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(a.th, unit.Sp(11), formatDurationMs(snap.DurationMs))
					lbl.Font.Typeface = a.uiTypeface
					lbl.Color = timeCol
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}),
			)
		}),
	)
}

func (a *App) layoutNpTransport(gtx layout.Context, v frameView, fgPrimary, fgMuted, hoverBg color.NRGBA, leftW int) layout.Dimensions {
	snap := v.snap
	ctrlW := gtx.Constraints.Max.X
	gap := ctrlW / 12
	dp14 := gtx.Dp(unit.Dp(14))
	dp28 := gtx.Dp(unit.Dp(28))
	if gap < dp14 {
		gap = dp14
	}
	if gap > dp28 {
		gap = dp28
	}
	containerW := leftW
	if containerW <= 0 {
		containerW = ctrlW
	}
	btnSmall := gtx.Dp(unit.Dp(30))
	rowW := 4*gap + btnSmall + gtx.Dp(unit.Dp(38)) + gtx.Dp(unit.Dp(46)) + gtx.Dp(unit.Dp(38)) + btnSmall
	maxLeftShiftPx := maxInt(0, (containerW-rowW)/2+(rowW-btnSmall))

	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.iconComponentButton(gtx, &a.btnNpMode, a.modeIcon(snap.PlayMode), unit.Dp(19), fgMuted, fgPrimary, fgPrimary, hoverBg, false, false, func() {
					a.sendControl(protocol.ControlRequest{Action: "mode", Mode: nextMode(snap.PlayMode)})
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(float32(gap) / gtx.Metric.PxPerDp)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if a.btnNpPrev.Clicked(gtx) {
					a.sendControl(protocol.ControlRequest{Action: "prev"})
				}
				return a.btnNpPrev.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					hover, _ := a.animState(&a.btnNpPrev)
					return a.withSpringScale(gtx, &a.btnNpPrev, 0.05, 0.08, func(gtx layout.Context) layout.Dimensions {
						sz := image.Pt(gtx.Dp(unit.Dp(38)), gtx.Dp(unit.Dp(38)))
						gtx.Constraints = layout.Exact(sz)
						if hover > 0.01 {
							fillRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(9)), scaleColorAlpha(hoverBg, hover))
						}
						col := lerpNRGBA(color.NRGBA{R: 255, G: 255, B: 255, A: 225}, fgPrimary, hover)
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return drawYPMPrevIcon(gtx, unit.Dp(22), col)
						})
					})
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(float32(gap) / gtx.Metric.PxPerDp)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if a.btnNpPlay.Clicked(gtx) {
					a.sendControl(protocol.ControlRequest{Action: "toggle"})
				}
				return a.btnNpPlay.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					hover, _ := a.animState(&a.btnNpPlay)
					return a.withSpringScale(gtx, &a.btnNpPlay, 0.06, 0.09, func(gtx layout.Context) layout.Dimensions {
						sz := image.Pt(gtx.Dp(unit.Dp(46)), gtx.Dp(unit.Dp(46)))
						gtx.Constraints = layout.Exact(sz)
						if hover > 0.01 {
							fillRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(12)), scaleColorAlpha(hoverBg, hover*0.85))
						}
						col := lerpNRGBA(color.NRGBA{R: 255, G: 255, B: 255, A: 238}, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, hover)
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							if snap.Playing {
								return drawYPMPauseIcon(gtx, unit.Dp(30), col)
							}
							return drawYPMPlayIcon(gtx, unit.Dp(30), col)
						})
					})
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(float32(gap) / gtx.Metric.PxPerDp)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if a.btnNpNext.Clicked(gtx) {
					a.sendControl(protocol.ControlRequest{Action: "next"})
				}
				return a.btnNpNext.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					hover, _ := a.animState(&a.btnNpNext)
					return a.withSpringScale(gtx, &a.btnNpNext, 0.05, 0.08, func(gtx layout.Context) layout.Dimensions {
						sz := image.Pt(gtx.Dp(unit.Dp(38)), gtx.Dp(unit.Dp(38)))
						gtx.Constraints = layout.Exact(sz)
						if hover > 0.01 {
							fillRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(9)), scaleColorAlpha(hoverBg, hover))
						}
						col := lerpNRGBA(color.NRGBA{R: 255, G: 255, B: 255, A: 225}, fgPrimary, hover)
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return drawYPMNextIcon(gtx, unit.Dp(22), col)
						})
					})
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(float32(gap) / gtx.Metric.PxPerDp)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.layoutNpVolumeButtonWithPopover(gtx, v, fgMuted, fgPrimary, hoverBg, maxLeftShiftPx)
			}),
		)
	})
}

func (a *App) layoutNpVolumeButtonWithPopover(gtx layout.Context, v frameView, fgMuted, fgPrimary, hoverBg color.NRGBA, maxLeftShiftPx int) layout.Dimensions {
	snap := v.snap
	now := gtx.Now
	dt := a.frameDt
	if dt <= 0 {
		dt = 1.0 / 60.0
	}

	if !a.volDragging && now.After(a.volHoldUntil) {
		a.volFloat.Value = float32(snap.Volume)
	}

	wasOpen := a.npVolOpen
	if !wasOpen {
		a.npVolTouchOpening = false
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  &a.npVolHoverTag,
			Kinds:   pointer.Enter | pointer.Leave | pointer.Press | pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: -120, Max: 120},
		})
		if !ok {
			break
		}
		if pe, isPtr := ev.(pointer.Event); isPtr {
			switch pe.Kind {
			case pointer.Enter:
				a.npVolHovered = true
				if pe.Source == pointer.Touch {
					if !wasOpen {
						a.npVolTouchOpening = true
					}
					if until := now.Add(3500 * time.Millisecond); until.After(a.npVolHoverUntil) {
						a.npVolHoverUntil = until
					}
				} else {
					a.npVolHoverUntil = now.Add(280 * time.Millisecond)
				}
			case pointer.Press:
				if pe.Source == pointer.Touch {
					a.npVolTouchOpening = !wasOpen
					a.npVolHovered = true
					if until := now.Add(3500 * time.Millisecond); until.After(a.npVolHoverUntil) {
						a.npVolHoverUntil = until
					}
				}
			case pointer.Leave:
				a.npVolHovered = false
				if pe.Source != pointer.Touch {
					a.npVolHoverUntil = now.Add(260 * time.Millisecond)
				}
			case pointer.Scroll:
				a.adjustVolumeStep(-float64(pe.Scroll.Y) / 120.0 * 0.04)
				a.npVolHoverUntil = now.Add(1100 * time.Millisecond)
			}
		}
	}

	shouldOpen := a.npVolHovered || a.npVolPopupHovered || a.volDragging || now.Before(a.npVolHoverUntil)
	a.npVolOpen = shouldOpen
	targetPop := float32(0)
	if shouldOpen {
		targetPop = 1
	}
	if expApproach(&a.npVolPopoverAnim, targetPop, dt, 15.0, 0.004) {
		a.widgetAnimating = true
		gtx.Execute(op.InvalidateCmd{})
	}
	if shouldOpen && !a.npVolHovered && !a.npVolPopupHovered && !a.volDragging {
		gtx.Execute(op.InvalidateCmd{At: a.npVolHoverUntil})
	}

	vol := float64(a.volFloat.Value)
	volIc := a.icons.VolumeUp
	if vol <= 0.001 {
		volIc = a.icons.VolumeOff
	} else if vol < 0.45 {
		volIc = a.icons.VolumeDown
	}

	btnDims := a.iconComponentButton(gtx, &a.btnNpMute, volIc, unit.Dp(19), fgMuted, fgPrimary, fgPrimary, hoverBg, false, false, func() {
		if a.npVolTouchOpening || !wasOpen {
			a.npVolTouchOpening = false
			if until := now.Add(3500 * time.Millisecond); until.After(a.npVolHoverUntil) {
				a.npVolHoverUntil = until
			}
			a.npVolOpen = true
			gtx.Execute(op.InvalidateCmd{})
			return
		}
		a.toggleMute()
		if !a.npVolHovered {
			if until := now.Add(2500 * time.Millisecond); until.After(a.npVolHoverUntil) {
				a.npVolHoverUntil = until
			}
		}
	})
	if btnDims.Size.X > 0 && btnDims.Size.Y > 0 {
		clipBtn := clip.Rect{Max: btnDims.Size}.Push(gtx.Ops)
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &a.npVolHoverTag)
		pass.Pop()
		clipBtn.Pop()
	}

	if a.npVolPopoverAnim > 0.02 {
		anim := a.npVolPopoverAnim
		popW := gtx.Dp(unit.Dp(172))
		popH := gtx.Dp(unit.Dp(38))
		popX := btnDims.Size.X - popW
		if maxLeftShiftPx > 0 && popX < -maxLeftShiftPx {
			popX = -maxLeftShiftPx
		}
		openDown := a.npBottomSpacePx >= gtx.Dp(unit.Dp(46))
		var popY int
		if openDown {
			popY = btnDims.Size.Y + gtx.Dp(unit.Dp(8)) - int(float32(gtx.Dp(unit.Dp(5)))*(1-anim))
		} else {
			popY = -popH - gtx.Dp(unit.Dp(8)) + int(float32(gtx.Dp(unit.Dp(5)))*(1-anim))
		}
		a.lastVolPopX = popX
		a.lastVolPopY = popY
		a.lastVolPopDown = openDown
		a.lastVolPopWidth = popW
		a.lastVolPopHeight = popH

		macro := op.Record(gtx.Ops)
		tPop := op.Offset(image.Pt(popX, popY)).Push(gtx.Ops)
		pGtx := gtx
		pGtx.Constraints = layout.Exact(image.Pt(popW, popH))
		a.layoutHorizontalVolumePopover(pGtx, anim)
		tPop.Pop()
		op.Defer(gtx.Ops, macro.Stop())
	}

	return btnDims
}

func (a *App) layoutHorizontalVolumePopover(gtx layout.Context, anim float32) {
	now := gtx.Now
	sz := gtx.Constraints.Max
	popR := sz.Y / 2

	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  &a.npVolPopupTag,
			Kinds:   pointer.Enter | pointer.Leave | pointer.Scroll | pointer.Press,
			ScrollY: pointer.ScrollRange{Min: -120, Max: 120},
		})
		if !ok {
			break
		}
		if pe, isPtr := ev.(pointer.Event); isPtr {
			switch pe.Kind {
			case pointer.Enter:
				a.npVolPopupHovered = true
				if pe.Source == pointer.Touch {
					if until := now.Add(3500 * time.Millisecond); until.After(a.npVolHoverUntil) {
						a.npVolHoverUntil = until
					}
				} else {
					a.npVolHoverUntil = now.Add(280 * time.Millisecond)
				}
			case pointer.Leave:
				a.npVolPopupHovered = false
				if pe.Source != pointer.Touch {
					a.npVolHoverUntil = now.Add(220 * time.Millisecond)
				}
			case pointer.Press:
				a.npVolTouchOpening = false
				if until := now.Add(3500 * time.Millisecond); until.After(a.npVolHoverUntil) {
					a.npVolHoverUntil = until
				}
			case pointer.Scroll:
				a.adjustVolumeStep(-float64(pe.Scroll.Y) / 120.0 * 0.04)
				a.npVolHoverUntil = now.Add(1100 * time.Millisecond)
			}
		}
	}

	defer clip.UniformRRect(image.Rectangle{Max: sz}, popR).Push(gtx.Ops).Pop()
	fillRoundRect(gtx.Ops, sz, popR, scaleColorAlpha(color.NRGBA{R: 26, G: 28, B: 34, A: 238}, anim))
	strokeRoundRect(gtx.Ops, sz, popR, 1, scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 36}, anim))

	event.Op(gtx.Ops, &a.npVolPopupTag)

	pct := int(math.Round(float64(a.volFloat.Value) * 100))
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}

	padLeft := unit.Dp(12)
	padRight := unit.Dp(10)
	gapW := unit.Dp(8)
	labelBoxW := gtx.Dp(unit.Dp(34))
	layout.Inset{Left: padLeft, Right: padRight}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		innerH := gtx.Constraints.Max.Y
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				trackW := gtx.Constraints.Max.X
				if trackW < gtx.Dp(unit.Dp(40)) {
					trackW = gtx.Dp(unit.Dp(40))
				}
				trackAreaH := innerH
				if trackAreaH < gtx.Dp(unit.Dp(24)) {
					trackAreaH = gtx.Dp(unit.Dp(24))
				}
				tSz := image.Pt(trackW, trackAreaH)
				pad := float32(gtx.Dp(unit.Dp(5)))
				usable := float32(trackW) - 2*pad
				if usable < 1 {
					usable = 1
				}
				for {
					ev, ok := gtx.Event(pointer.Filter{
						Target: &a.npVolSliderTag,
						Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
					})
					if !ok {
						break
					}
					pe, isPtr := ev.(pointer.Event)
					if !isPtr {
						continue
					}
					updateFromX := func(x float32) float64 {
						v := float64((x - pad) / usable)
						if v < 0 {
							v = 0
						} else if v > 1 {
							v = 1
						}
						return v
					}
					switch pe.Kind {
					case pointer.Press:
						a.volDragging = true
						a.npVolTouchOpening = false
						vNew := updateFromX(pe.Position.X)
						a.volFloat.Value = float32(vNew)
						a.volLastSentVal = float32(vNew)
						a.volLastSentAt = now
						a.volHoldUntil = now.Add(450 * time.Millisecond)
						if pe.Source == pointer.Touch {
							if until := now.Add(3500 * time.Millisecond); until.After(a.npVolHoverUntil) {
								a.npVolHoverUntil = until
							}
						}
						a.sendVolume(vNew)
					case pointer.Drag:
						if a.volDragging {
							vNew := updateFromX(pe.Position.X)
							a.volFloat.Value = float32(vNew)
							a.volHoldUntil = now.Add(450 * time.Millisecond)
							if pe.Source == pointer.Touch {
								if until := now.Add(3500 * time.Millisecond); until.After(a.npVolHoverUntil) {
									a.npVolHoverUntil = until
								}
							}
							if now.Sub(a.volLastSentAt) >= 60*time.Millisecond {
								a.volLastSentAt = now
								a.volLastSentVal = float32(vNew)
								a.sendVolume(vNew)
							}
						}
					case pointer.Release, pointer.Cancel:
						if a.volDragging {
							a.volDragging = false
							a.volHoldUntil = now.Add(450 * time.Millisecond)
							if pe.Source == pointer.Touch {
								if until := now.Add(2500 * time.Millisecond); until.After(a.npVolHoverUntil) {
									a.npVolHoverUntil = until
								}
							}
							a.sendVolume(float64(a.volFloat.Value))
						}
					}
				}

				clipSlider := clip.Rect{Max: tSz}.Push(gtx.Ops)
				pass := pointer.PassOp{}.Push(gtx.Ops)
				event.Op(gtx.Ops, &a.npVolSliderTag)
				pass.Pop()
				clipSlider.Pop()

				cy := float32(trackAreaH) / 2
				barH := float32(gtx.Dp(unit.Dp(4)))
				strokeRoundedBar(gtx.Ops, pad, cy-barH/2, float32(trackW)-pad, cy+barH/2, barH/2, scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 58}, anim))
				val := a.volFloat.Value
				if val < 0 {
					val = 0
				} else if val > 1 {
					val = 1
				}
				thumbX := pad + val*usable
				if thumbX > pad+0.5 {
					strokeRoundedBar(gtx.Ops, pad, cy-barH/2, thumbX, cy+barH/2, barH/2, scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 240}, anim))
				}
				dotR := float32(gtx.Dp(unit.Dp(5)))
				strokeRoundedBar(gtx.Ops, thumbX-dotR, cy-dotR, thumbX+dotR, cy+dotR, dotR, scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 255}, anim))
				return layout.Dimensions{Size: tSz}
			}),
			layout.Rigid(layout.Spacer{Width: gapW}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = labelBoxW
				gtx.Constraints.Max.X = labelBoxW
				var lblDims layout.Dimensions
				boxDims := layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					lbl := material.Label(a.th, unit.Sp(11), formatPercent(pct))
					lbl.Font.Typeface = a.uiTypeface
					lbl.Font.Weight = font.SemiBold
					lbl.Alignment = text.End
					lbl.Color = scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 235}, anim)
					lbl.MaxLines = 1
					lblDims = lbl.Layout(gtx)
					return lblDims
				})
				lblTopY := (boxDims.Size.Y - lblDims.Size.Y) / 2
				a.lastVolPopWidth = sz.X
				a.lastVolPopHeight = sz.Y
				a.lastVolPopLabelW = lblDims.Size.X
				a.lastVolPopLabelH = lblDims.Size.Y
				a.lastVolPopLabelBoxW = labelBoxW
				a.lastVolPopLabelCenterX = float32(sz.X-gtx.Dp(padRight)) - float32(lblDims.Size.X)*0.5
				a.lastVolPopLabelCenterY = float32(lblTopY) + float32(lblDims.Size.Y)*0.5
				return boxDims
			}),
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
	mobile := isMobileLayout(gtx)
	var curTrackID int64
	if snap.Current != nil {
		curTrackID = snap.Current.ID
	}
	if len(snap.Lyrics) == 0 || curTrackID != a.lastLyricTrackID || snap.LyricsVer != a.lastLyricVer {
		a.lastLyricTrackID = curTrackID
		a.lastLyricVer = snap.LyricsVer
		a.manualScrollAt = time.Time{}
		a.lyricScrollOffsetPx = 0
		a.lyricSpringActive = false
		clear(a.lyricRowHeights)
		initFirst := 0
		if len(snap.Lyrics) > 0 && snap.ActiveLine > 0 {
			initFirst = maxInt(1, snap.ActiveLine-1)
		}
		a.lyricList.List.Position = layout.Position{First: initFirst, Offset: 0}
		a.lastLyricLine = snap.ActiveLine
	}
	if len(snap.Lyrics) == 0 {
		a.lastLyricLine = -1
		a.lyricScrollOffsetPx = 0
		a.lyricSpringActive = false
		if mobile {
			gtx.Constraints.Min = gtx.Constraints.Max
		}
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(17), "暂无滚动歌词")
			lbl.Font.Typeface = a.lyricTypeface
			lbl.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 145}
			return lbl.Layout(gtx)
		})
	}
	if len(a.lyricClicks) != len(snap.Lyrics) {
		a.lyricClicks = make([]widget.Clickable, len(snap.Lyrics))
	}
	if len(a.lyricRowHeights) != len(snap.Lyrics)+2 {
		a.lyricRowHeights = make([]int, len(snap.Lyrics)+2)
	}

	viewH := gtx.Constraints.Max.Y
	topSpacerH := int(float32(viewH) * 0.34)
	botSpacerH := int(float32(viewH) * 0.44)
	if topSpacerH < gtx.Dp(unit.Dp(80)) {
		topSpacerH = gtx.Dp(unit.Dp(80))
	}
	if botSpacerH < gtx.Dp(unit.Dp(120)) {
		botSpacerH = gtx.Dp(unit.Dp(120))
	}
	a.lyricRowHeights[0] = topSpacerH
	a.lyricRowHeights[len(snap.Lyrics)+1] = botSpacerH

	didAutoScroll := false
	// Item 0 is topSpacerH, so lyric idx maps to list item idx+1; target idx+1 keeping ~2 lines visible above.
	targetItem := snap.ActiveLine
	if targetItem < 0 {
		targetItem = 0
	}
	if targetItem > 0 {
		targetItem = maxInt(1, targetItem-1)
	}
	if snap.ActiveLine >= 0 && snap.ActiveLine != a.lastLyricLine {
		prevFirst := a.lyricList.List.Position.First
		prevOff := a.lyricList.List.Position.Offset
		a.lastLyricLine = snap.ActiveLine
		a.lyricActiveFlash = 0
		a.widgetAnimating = true
		if now.Sub(a.manualScrollAt) > 3500*time.Millisecond {
			estRowPx := maxInt(40, gtx.Dp(unit.Dp(58)))
			deltaPx := (targetItem-prevFirst)*estRowPx - prevOff
			if deltaPx > 4*estRowPx {
				deltaPx = 4 * estRowPx
			} else if deltaPx < -4*estRowPx {
				deltaPx = -4 * estRowPx
			}
			a.lyricList.List.Position.First = targetItem
			a.lyricList.List.Position.Offset = -deltaPx
			a.lyricList.List.Position.BeforeEnd = false
			a.lyricScrollOffsetPx = float32(-deltaPx)
			a.lyricSpringActive = math.Abs(float64(deltaPx)) > 0.35
			didAutoScroll = true
		}
	}

	if !didAutoScroll && snap.ActiveLine >= 0 && now.Sub(a.manualScrollAt) > 3500*time.Millisecond {
		if math.Abs(float64(a.lyricScrollOffsetPx)) > 0.35 {
			springOff := int(math.Round(float64(a.lyricScrollOffsetPx)))
			a.lyricList.List.Position.First = targetItem
			a.lyricList.List.Position.Offset = springOff
			a.lyricList.List.Position.BeforeEnd = false
			a.lyricSpringActive = true
		} else if a.lyricSpringActive {
			a.lyricList.List.Position = layout.Position{First: targetItem, Offset: 0, BeforeEnd: false}
			a.lyricScrollOffsetPx = 0
			a.lyricSpringActive = false
		}
	}

	// Compact/restrained YPM sizes (default 20sp -> 23sp active), keeping user's chosen NP size exact.
	cfgBase := config.NormalizeNPLyricFontSize(snap.NPLyricFontSize)
	baseSp := unit.Sp(cfgBase)
	activeSp := unit.Sp(cfgBase * 1.15)
	subSp := unit.Sp(cfgBase * 0.72)
	activeSubSp := unit.Sp(cfgBase * 0.78)
	if winWidthDp >= 1750 {
		baseSp = unit.Sp(cfgBase * 1.12)
		activeSp = unit.Sp(cfgBase * 1.28)
		subSp = unit.Sp(cfgBase * 0.80)
		activeSubSp = unit.Sp(cfgBase * 0.86)
	}

	// Estimate current Y positions for smooth 12% top/bottom edge alpha fade.
	needEstY := len(snap.Lyrics) + 2
	if cap(a.lyricEstRowY) < needEstY {
		a.lyricEstRowY = make([]int, needEstY)
	} else {
		a.lyricEstRowY = a.lyricEstRowY[:needEstY]
		clear(a.lyricEstRowY)
	}
	estRowY := a.lyricEstRowY
	estPos := a.lyricList.List.Position
	if estPos.First >= 0 && estPos.First < len(estRowY) {
		curY := -estPos.Offset
		for i := estPos.First; i < len(estRowY); i++ {
			estRowY[i] = curY
			h := a.lyricRowHeights[i]
			if h <= 0 {
				h = gtx.Dp(unit.Dp(54))
			}
			curY += h
		}
		curY = -estPos.Offset
		for i := estPos.First - 1; i >= 0; i-- {
			h := a.lyricRowHeights[i]
			if h <= 0 {
				h = gtx.Dp(unit.Dp(54))
			}
			curY -= h
			estRowY[i] = curY
		}
	}

	edgeFadeForItem := func(listIdx int) float32 {
		if viewH <= 0 || listIdx < 0 || listIdx >= len(estRowY) {
			return 1
		}
		h := a.lyricRowHeights[listIdx]
		if h <= 0 {
			return 1
		}
		yc := float32(estRowY[listIdx]) + float32(h)*0.5
		topFadeEnd := float32(viewH) * 0.14
		botFadeStart := float32(viewH) * 0.86
		if yc < topFadeEnd {
			f := yc / topFadeEnd
			if f < 0 {
				return 0
			}
			return f
		}
		if yc > botFadeStart {
			span := float32(viewH) - botFadeStart
			if span <= 1 {
				return 1
			}
			f := (float32(viewH) - yc) / span
			if f < 0 {
				return 0
			}
			return f
		}
		return 1
	}

	dt := a.frameDt
	if dt <= 0 {
		dt = 1.0 / 60.0
	}

	// Force Left alignment (max reading width 660dp aligned to Left of right column).
	maxLyricW := gtx.Dp(unit.Dp(660))
	rowMaxW := gtx.Constraints.Max.X
	if rowMaxW > maxLyricW {
		rowMaxW = maxLyricW
	}

	ls := material.List(a.th, &a.lyricList)
	ls.AnchorStrategy = material.Overlay
	ls.Track.Color = color.NRGBA{}
	ls.Indicator.Color = color.NRGBA{}
	ls.Indicator.HoverColor = color.NRGBA{}

	totalItems := len(snap.Lyrics) + 2
	var listDims layout.Dimensions
	listDims = ls.Layout(gtx, totalItems, func(gtx layout.Context, itemIdx int) layout.Dimensions {
		if itemIdx == 0 {
			return layout.Dimensions{Size: image.Pt(rowMaxW, topSpacerH)}
		}
		if itemIdx == len(snap.Lyrics)+1 {
			return layout.Dimensions{Size: image.Pt(rowMaxW, botSpacerH)}
		}
		idx := itemIdx - 1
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
			alpha = 0.56
		case 2:
			alpha = 0.40
		}

		if !mobile && clk.Clicked(gtx) {
			a.manualScrollAt = time.Time{}
			a.sendControl(protocol.ControlRequest{Action: "seek", Position: line.StartMs})
		}

		rowGtx := gtx
		rowGtx.Constraints.Max.X = rowMaxW
		rowGtx.Constraints.Min.X = rowMaxW
		renderRow := func(gtx layout.Context) layout.Dimensions {
			hover := float32(0)
			if !mobile {
				hover, _ = a.animState(clk)
			}
			padV := unit.Dp(9)
			if isActive {
				padV = unit.Dp(12)
			} else if hover > 0.01 {
				alpha = alpha + (0.88-alpha)*hover
			}
			edgeF := edgeFadeForItem(itemIdx)
			if isActive && edgeF < 0.35 {
				edgeF = 0.35
			}
			effectiveAlpha := alpha * edgeF

			return layout.Stack{Alignment: layout.W}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					if !isActive && hover > 0.01 && gtx.Constraints.Min.X > 0 && gtx.Constraints.Min.Y > 0 {
						fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(10)), scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 12}, hover*edgeF))
					}
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Inset{Top: padV, Bottom: padV, Left: unit.Dp(8), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if isActive && len(line.Words) > 0 {
									return a.layoutWrappedYRCWords(gtx, line.Words, snap.PositionMs+snap.OffsetMs, activeSp, effectiveAlpha)
								}
								sz := baseSp
								w := font.Medium
								c := scaleColorAlpha(color.NRGBA{R: 245, G: 245, B: 247, A: 255}, effectiveAlpha)
								if isActive {
									sz = activeSp
									w = font.Bold
									c = scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 255}, effectiveAlpha)
								}
								lbl := material.Label(a.th, sz, line.Text)
								lbl.Font.Typeface = a.lyricTypeface
								lbl.Font.Weight = w
								lbl.Alignment = text.Start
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
									lbl.Font.Typeface = a.lyricTypeface
									lbl.Alignment = text.Start
									lbl.Color = scaleColorAlpha(color.NRGBA{R: 230, G: 235, B: 245, A: 218}, effectiveAlpha)
									return lbl.Layout(gtx)
								})
							}),
						)
					})
				}),
			)
		}
		var rowDims layout.Dimensions
		if mobile {
			rowDims = renderRow(rowGtx)
		} else {
			rowDims = clk.Layout(rowGtx, renderRow)
		}
		a.lyricRowHeights[itemIdx] = rowDims.Size.Y
		return rowDims
	})

	posAfter := a.lyricList.List.Position
	userScrolled := a.lyricList.List.ScrollDelta() != 0 ||
		a.lyricList.List.Dragging() ||
		a.lyricList.Scrollbar.Dragging() ||
		a.lyricList.Scrollbar.ScrollDistance() != 0
	if userScrolled {
		a.manualScrollAt = now
		a.lyricScrollShowAt = now
		a.lyricScrollOffsetPx = 0
		a.lyricSpringActive = false
		a.lastPtrActivity = now
	}

	// Auto-hidden thin 3dp scrollbar: appears only during scrolling, fades out after 1.2s.
	scrollTarget := float32(0)
	if !a.lyricScrollShowAt.IsZero() && now.Sub(a.lyricScrollShowAt) < 1200*time.Millisecond {
		scrollTarget = 1
		hideAt := a.lyricScrollShowAt.Add(1250 * time.Millisecond)
		gtx.Execute(op.InvalidateCmd{At: hideAt})
	}
	if expApproach(&a.lyricScrollAlpha, scrollTarget, dt, 10.0, 0.005) {
		a.widgetAnimating = true
		gtx.Execute(op.InvalidateCmd{})
	}
	if a.lyricScrollAlpha > 0.02 && totalItems > 0 && viewH > 0 {
		fracStart := float32(posAfter.First) / float32(totalItems)
		fracSpan := float32(posAfter.Count) / float32(totalItems)
		if fracSpan < 0.08 {
			fracSpan = 0.08
		}
		if fracStart+fracSpan > 1 {
			fracStart = 1 - fracSpan
		}
		if fracStart < 0 {
			fracStart = 0
		}
		barW := float32(gtx.Dp(unit.Dp(3)))
		barX1 := float32(listDims.Size.X) - float32(gtx.Dp(unit.Dp(4)))
		barX0 := barX1 - barW
		barY0 := fracStart * float32(viewH)
		barY1 := barY0 + fracSpan*float32(viewH)
		strokeRoundedBar(gtx.Ops, barX0, barY0, barX1, barY1, barW/2, scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 68}, a.lyricScrollAlpha))
	}

	return listDims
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

type yrcRecordedWord struct {
	xOff int
	call op.CallOp
	dims layout.Dimensions
}

func (a *App) layoutWrappedYRCWords(gtx layout.Context, words []protocol.LyricWord, posMs int64, size unit.Sp, alpha float32) layout.Dimensions {
	if len(words) == 0 {
		return layout.Dimensions{Size: gtx.Constraints.Min}
	}
	unitPx := maxInt(1, gtx.Dp(unit.Dp(float32(size)*0.54)))
	maxUnits := (gtx.Constraints.Max.X - gtx.Dp(unit.Dp(24))) / unitPx
	if maxUnits < 14 {
		maxUnits = 14
	}

	spacePx := gtx.Dp(unit.Dp(float32(size) * 0.28))
	if spacePx < 3 {
		spacePx = 3
	}

	var rowSpansBuf [32][2]int
	rowSpans := rowSpansBuf[:0]
	rowStart := 0
	curUnits := 0
	for i, w := range words {
		u := visualRuneUnits(w.Text)
		if i > rowStart && curUnits+u > maxUnits {
			rowSpans = append(rowSpans, [2]int{rowStart, i})
			rowStart = i
			curUnits = 0
		}
		curUnits += u
	}
	if rowStart < len(words) {
		rowSpans = append(rowSpans, [2]int{rowStart, len(words)})
	}

	var rowItemsBuf [64]yrcRecordedWord
	totalY := 0
	maxRowW := 0
	for _, span := range rowSpans {
		rowItems := rowItemsBuf[:0]
		curX := 0
		maxCross := 0
		maxAscent := 0
		remaining := gtx.Constraints.Max.X

		for idx := span[0]; idx < span[1]; idx++ {
			word := words[idx]
			lead, core, trail := splitEdgeSpaces(word.Text)
			if lead > 0 {
				wPx := lead * spacePx
				curX += wPx
				remaining = maxInt(0, remaining-wPx)
			}
			if core != "" {
				// Pure white progressive highlight (semi-transparent white -> solid white; never blue).
				var lit float32
				if posMs >= word.EndMs && word.EndMs > word.StartMs {
					lit = 1.0
				} else if posMs >= word.StartMs {
					if word.EndMs > word.StartMs {
						lit = float32(posMs-word.StartMs) / float32(word.EndMs-word.StartMs)
						if lit < 0.25 {
							lit = 0.25
						} else if lit > 1 {
							lit = 1
						}
					} else {
						lit = 1.0
					}
				}
				wordA := uint8(112 + math.Round(143*float64(lit)))
				c := color.NRGBA{R: 255, G: 255, B: 255, A: wordA}

				cgtx := gtx
				cgtx.Constraints = layout.Constraints{Max: image.Pt(remaining, gtx.Constraints.Max.Y)}
				macro := op.Record(cgtx.Ops)
				lbl := material.Label(a.th, size, core)
				lbl.Font.Typeface = a.lyricTypeface
				lbl.Font.Weight = font.Bold
				lbl.Color = scaleColorAlpha(c, alpha)
				lbl.MaxLines = 1
				dims := lbl.Layout(cgtx)
				call := macro.Stop()

				rowItems = append(rowItems, yrcRecordedWord{
					xOff: curX,
					call: call,
					dims: dims,
				})
				curX += dims.Size.X
				remaining = maxInt(0, remaining-dims.Size.X)
				if dims.Size.Y > maxCross {
					maxCross = dims.Size.Y
				}
				if asc := dims.Size.Y - dims.Baseline; asc > maxAscent {
					maxAscent = asc
				}
			}
			if trail > 0 {
				wPx := trail * spacePx
				curX += wPx
				remaining = maxInt(0, remaining-wPx)
			}
		}

		for _, it := range rowItems {
			yOff := totalY + (maxAscent - (it.dims.Size.Y - it.dims.Baseline))
			t := op.Offset(image.Pt(it.xOff, yOff)).Push(gtx.Ops)
			it.call.Add(gtx.Ops)
			t.Pop()
		}
		if curX > maxRowW {
			maxRowW = curX
		}
		totalY += maxCross
	}
	return layout.Dimensions{Size: gtx.Constraints.Constrain(image.Pt(maxRowW, totalY))}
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

func evenPx(v float64) int {
	n := int(math.Round(v))
	if n < 2 {
		return 2
	}
	return (n + 1) &^ 1
}
