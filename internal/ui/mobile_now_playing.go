package ui

import (
	"image"
	"image/color"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func activeLyricPreviewLines(snap protocol.PlayerSnapshot) (line1, line2 string) {
	if len(snap.Lyrics) == 0 {
		return "点击封面切换歌词视图", ""
	}
	idx := snap.ActiveLine
	if idx < 0 || idx >= len(snap.Lyrics) {
		idx = 0
		for i, ln := range snap.Lyrics {
			if ln.StartMs <= snap.PositionMs {
				idx = i
			} else {
				break
			}
		}
	}
	cur := snap.Lyrics[idx]
	line1 = cur.Text
	if cur.Translation != "" {
		line2 = cur.Translation
	} else if idx+1 < len(snap.Lyrics) {
		line2 = snap.Lyrics[idx+1].Text
	}
	return line1, line2
}

func (a *App) layoutMobileNowPlayingStage(
	gtx layout.Context,
	v frameView,
	coverOp paint.ImageOp,
	coverReady bool,
	fgPrimary, fgMuted color.NRGBA,
	now time.Time,
	winWidthDp float32,
) layout.Dimensions {
	snap := v.snap
	hoverBg := color.NRGBA{R: 255, G: 255, B: 255, A: 28}
	fgIdle := color.NRGBA{R: 232, G: 236, B: 242, A: 205}
	neutralActiveBg := color.NRGBA{R: 255, G: 255, B: 255, A: 44}

	if a.btnMobNpToggleView.Clicked(gtx) || a.btnMobNpCoverToggle.Clicked(gtx) {
		a.mobNpShowLyrics = !a.mobNpShowLyrics
		a.invalidate()
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			h := gtx.Dp(unit.Dp(52))
			gtx.Constraints.Min.Y = h
			gtx.Constraints.Max.Y = h
			srcLabel := formatPlaySourceLabel(snap.Source)
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.iconComponentButton(gtx, &a.btnNpCollapse, a.icons.ExpandMore, unit.Dp(26), fgIdle, fgPrimary, fgPrimary, hoverBg, false, false, func() {
							a.setShowNowPlaying(false)
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							if srcLabel != "" {
								if a.btnNpSource.Clicked(gtx) {
									a.setShowNowPlaying(false)
									a.navigateToPlaySource(snap.Source)
								}
								return a.btnNpSource.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(12.5), srcLabel)
									lbl.Color = fgIdle
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								})
							}
							lbl := material.Label(a.th, unit.Sp(13), "正在播放")
							lbl.Color = fgIdle
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.lyricComponentButton(gtx, &a.btnNpShowLyric, fgIdle, fgPrimary, fgPrimary, neutralActiveBg, snap.LyricEnabled, func() {
									a.userToggleDesktopLyric()
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.qualityComponentButton(gtx, &a.btnNpQuality, qualityShort(snap.Quality), v.qualityMenuOpen, fgIdle, fgPrimary, fgPrimary, hoverBg, func() {
									a.toggleQualityMenu(true, gtx.Constraints.Max.X/2)
								})
							}),
						)
					}),
				)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(20), Top: unit.Dp(6), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if a.mobNpShowLyrics {
					return a.layoutNowPlayingLyrics(gtx, snap, now, winWidthDp)
				}
				availW := gtx.Constraints.Max.X
				availH := gtx.Constraints.Max.Y
				coverPx := min(availW-gtx.Dp(unit.Dp(12)), availH-gtx.Dp(unit.Dp(64)))
				if maxCap := gtx.Dp(unit.Dp(340)); coverPx > maxCap {
					coverPx = maxCap
				}
				if minCap := gtx.Dp(unit.Dp(156)); coverPx < minCap {
					coverPx = min(availW, minCap)
				}
				if coverPx < 64 {
					coverPx = max(32, availW)
				}
				l1, l2 := activeLyricPreviewLines(snap)
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return a.btnMobNpCoverToggle.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								sz := image.Pt(coverPx, coverPx)
								gtx.Constraints = layout.Exact(sz)
								radius := gtx.Dp(unit.Dp(16))
								drawCoverShadow(gtx.Ops, sz, radius)
								defer clip.UniformRRect(image.Rectangle{Max: sz}, radius).Push(gtx.Ops).Pop()
								if coverReady {
									widget.Image{Src: coverOp, Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
								} else {
									fillRoundRect(gtx.Ops, sz, radius, color.NRGBA{R: 38, G: 41, B: 48, A: 228})
									layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return drawIcon(gtx, a.icons.Audiotrack, unit.Dp(52), color.NRGBA{R: 255, G: 255, B: 255, A: 110})
									})
								}
								strokeRoundRect(gtx.Ops, sz, radius, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 30})
								return layout.Dimensions{Size: sz}
							}),
							layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(14), l1)
								lbl.Color = fgPrimary
								lbl.Alignment = text.Middle
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if l2 == "" {
									return layout.Dimensions{}
								}
								return layout.Inset{Top: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(12), l2)
									lbl.Color = fgMuted
									lbl.Alignment = text.Middle
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								})
							}),
						)
					})
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(22), Right: unit.Dp(22)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				title := "未在播放"
				artist := "选择歌曲开始播放"
				liked := false
				if snap.Current != nil {
					title = snap.Current.Name
					artist = snap.Current.Artist
					liked = snap.Current.Liked
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(19), title)
						lbl.Font.Weight = font.Bold
						lbl.Color = fgPrimary
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if a.btnNpArtist.Clicked(gtx) && snap.Current != nil {
							a.setShowNowPlaying(false)
							a.openArtistFromTrack(*snap.Current, 0)
						}
						return a.btnNpArtist.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(13), artist)
							lbl.Color = fgMuted
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						})
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						icHeart := a.icons.FavoriteBorder
						heartCol := fgIdle
						if liked {
							icHeart = a.icons.Favorite
							heartCol = v.pal.Heart
						}
						toggleText := "歌词"
						if a.mobNpShowLyrics {
							toggleText = "封面"
						}
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.iconComponentButton(gtx, &a.btnNpHeart, icHeart, unit.Dp(22), heartCol, fgPrimary, v.pal.Heart, hoverBg, liked, false, func() {
									if snap.Current != nil {
										a.sendControl(protocol.ControlRequest{Action: "like"})
									}
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.btnMobNpToggleView.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									bg := scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 26}, 1)
									return drawBox(gtx, gtx.Dp(unit.Dp(14)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(a.th, unit.Sp(12), toggleText)
											lbl.Color = fgPrimary
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										})
									})
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.iconComponentButton(gtx, &a.btnNpAddPl, a.icons.Add, unit.Dp(22), fgIdle, fgPrimary, fgPrimary, hoverBg, false, false, func() {
									if snap.Current != nil {
										a.openAddToPlaylist(*snap.Current)
									}
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.iconComponentButton(gtx, &a.btnMobNpMore, a.icons.MoreVert, unit.Dp(22), fgIdle, fgPrimary, fgPrimary, hoverBg, false, false, func() {
									if snap.Current != nil {
										a.openTrackMenu(trackMenuTarget{
											track:  *snap.Current,
											tracks: snap.Queue,
											index:  snap.QueueIndex,
										})
									}
								})
							}),
						)
					}),
				)
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(22), Right: unit.Dp(22)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return a.layoutNpSeekBar(gtx, v, fgMuted)
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18), Bottom: unit.Dp(18)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.iconComponentButton(gtx, &a.btnNpMode, a.modeIcon(snap.PlayMode), unit.Dp(22), fgIdle, fgPrimary, fgPrimary, hoverBg, false, false, func() {
							a.sendControl(protocol.ControlRequest{Action: "mode", Mode: nextMode(snap.PlayMode)})
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if a.btnNpPrev.Clicked(gtx) {
							a.sendControl(protocol.ControlRequest{Action: "prev"})
						}
						return a.btnNpPrev.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							sz := image.Pt(gtx.Dp(unit.Dp(44)), gtx.Dp(unit.Dp(44)))
							gtx.Constraints = layout.Exact(sz)
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return drawYPMPrevIcon(gtx, unit.Dp(24), fgPrimary)
							})
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if a.btnNpPlay.Clicked(gtx) {
							a.sendControl(protocol.ControlRequest{Action: "toggle"})
						}
						return a.btnNpPlay.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							sz := image.Pt(gtx.Dp(unit.Dp(58)), gtx.Dp(unit.Dp(58)))
							gtx.Constraints = layout.Exact(sz)
							fillRoundRect(gtx.Ops, sz, sz.X/2, color.NRGBA{R: 255, G: 255, B: 255, A: 36})
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								if snap.Playing {
									return drawYPMPauseIcon(gtx, unit.Dp(32), fgPrimary)
								}
								return drawYPMPlayIcon(gtx, unit.Dp(32), fgPrimary)
							})
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if a.btnNpNext.Clicked(gtx) {
							a.sendControl(protocol.ControlRequest{Action: "next"})
						}
						return a.btnNpNext.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							sz := image.Pt(gtx.Dp(unit.Dp(44)), gtx.Dp(unit.Dp(44)))
							gtx.Constraints = layout.Exact(sz)
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return drawYPMNextIcon(gtx, unit.Dp(24), fgPrimary)
							})
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.iconComponentButton(gtx, &a.btnMobNpQueue, a.icons.QueueMusic, unit.Dp(22), fgIdle, fgPrimary, v.pal.Accent, hoverBg, v.queueOpen, v.queueOpen, func() {
							a.queueOpen = !a.queueOpen
							if a.queueOpen {
								a.refreshState()
							}
							a.invalidate()
						})
					}),
				)
			})
		}),
	)
}
