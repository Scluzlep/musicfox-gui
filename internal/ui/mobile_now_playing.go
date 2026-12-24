package ui

import (
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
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
		return "点击封面查看歌词", ""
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

	if a.btnMobNpCoverToggle.Clicked(gtx) {
		a.mobNpShowLyrics = true
		a.mobNpTapActive = false
		a.mobNpTapMoved = false
		a.invalidate()
	}
	if a.mobNpShowLyrics {
		slopPx := float32(gtx.Dp(unit.Dp(8)))
		for {
			ev, ok := gtx.Event(pointer.Filter{
				Target: &a.mobNpLyricTapTag,
				Kinds:  pointer.Press | pointer.Drag | pointer.Move | pointer.Release | pointer.Cancel,
			})
			if !ok {
				break
			}
			pe, ok := ev.(pointer.Event)
			if !ok {
				continue
			}
			switch pe.Kind {
			case pointer.Press:
				if pe.Source == pointer.Touch || pe.Buttons == pointer.ButtonPrimary {
					a.mobNpTapActive = true
					a.mobNpTapMoved = false
					a.mobNpTapPID = pe.PointerID
					a.mobNpTapStart = pe.Position
				}
			case pointer.Drag, pointer.Move:
				if a.mobNpTapActive && pe.PointerID == a.mobNpTapPID {
					dx := pe.Position.X - a.mobNpTapStart.X
					dy := pe.Position.Y - a.mobNpTapStart.Y
					if dx*dx+dy*dy > slopPx*slopPx {
						a.mobNpTapMoved = true
					}
				}
			case pointer.Cancel:
				a.mobNpTapActive = false
				a.mobNpTapMoved = false
			case pointer.Release:
				if a.mobNpTapActive && pe.PointerID == a.mobNpTapPID {
					dx := pe.Position.X - a.mobNpTapStart.X
					dy := pe.Position.Y - a.mobNpTapStart.Y
					moved := a.mobNpTapMoved || (dx*dx+dy*dy > slopPx*slopPx) || a.lyricList.List.Dragging()
					a.mobNpTapActive = false
					a.mobNpTapMoved = false
					if !moved {
						a.mobNpShowLyrics = false
						a.invalidate()
					}
				}
			}
		}
	} else {
		a.mobNpTapActive = false
		a.mobNpTapMoved = false
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			h := gtx.Dp(unit.Dp(52))
			srcLabel := formatPlaySourceLabel(snap.Source)
			return layoutFixedHeightRow(gtx, h, layout.W, func(gtx layout.Context) layout.Dimensions {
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
										dims := lbl.Layout(gtx)
										a.lastMobNpTopLabelH = dims.Size.Y
										return dims
									})
								}
								lbl := material.Label(a.th, unit.Sp(13), "正在播放")
								lbl.Color = fgIdle
								lbl.MaxLines = 1
								dims := lbl.Layout(gtx)
								a.lastMobNpTopLabelH = dims.Size.Y
								return dims
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.qualityComponentButton(gtx, &a.btnNpQuality, qualityShort(snap.Quality), v.qualityMenuOpen, fgIdle, fgPrimary, fgPrimary, hoverBg, func() {
								a.toggleQualityMenu(true, gtx.Constraints.Max.X/2)
							})
						}),
					)
				})
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(20), Top: unit.Dp(4), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if a.mobNpShowLyrics {
					return layout.Stack{}.Layout(gtx,
						layout.Expanded(func(gtx layout.Context) layout.Dimensions {
							return a.layoutNowPlayingLyrics(gtx, snap, now, winWidthDp)
						}),
						layout.Expanded(func(gtx layout.Context) layout.Dimensions {
							sz := gtx.Constraints.Max
							if sz.X > 0 && sz.Y > 0 {
								defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
								defer pointer.PassOp{}.Push(gtx.Ops).Pop()
								event.Op(gtx.Ops, &a.mobNpLyricTapTag)
							}
							return layout.Dimensions{Size: sz}
						}),
					)
				}
				availW := gtx.Constraints.Max.X
				availH := gtx.Constraints.Max.Y
				winWpx := gtx.Dp(unit.Dp(winWidthDp))
				if winWpx <= 0 {
					winWpx = availW
				}
				coverPx := int(math.Round(float64(winWpx) * 0.84))
				if maxByAvail := min(availW, availH-gtx.Dp(unit.Dp(74))); coverPx > maxByAvail {
					coverPx = maxByAvail
				}
				if maxCap := gtx.Dp(unit.Dp(360)); coverPx > maxCap {
					coverPx = maxCap
				}
				if minCap := gtx.Dp(unit.Dp(156)); coverPx < minCap {
					coverPx = min(availW, minCap)
				}
				if coverPx < 64 {
					coverPx = max(32, availW)
				}
				a.lastMobNpCoverPx = coverPx
				l1, l2 := activeLyricPreviewLines(snap)
				gtx.Constraints.Min = gtx.Constraints.Max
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
							layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(14.5), l1)
								lbl.Color = fgPrimary
								lbl.Alignment = text.Middle
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if l2 == "" {
									return layout.Dimensions{}
								}
								return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(12.5), l2)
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
			return layout.Inset{Left: unit.Dp(24), Right: unit.Dp(24)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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
						lbl := material.Label(a.th, unit.Sp(19.5), title)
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
							lbl := material.Label(a.th, unit.Sp(13.5), artist)
							lbl.Color = fgMuted
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						})
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						icHeart := a.icons.FavoriteBorder
						heartCol := fgIdle
						if liked {
							icHeart = a.icons.Favorite
							heartCol = v.pal.Heart
						}
						mobActions := []layout.FlexChild{
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.iconComponentButton(gtx, &a.btnNpHeart, icHeart, unit.Dp(22), heartCol, fgPrimary, v.pal.Heart, hoverBg, liked, false, func() {
									if snap.Current != nil {
										a.sendControl(protocol.ControlRequest{Action: "like"})
									}
								})
							}),
						}
						if snap.Source != nil && snap.Source.Kind == "fm" && snap.Current != nil {
							curID := snap.Current.ID
							mobActions = append(mobActions, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.iconComponentButton(gtx, &a.btnNpFMTrash, a.icons.Delete, unit.Dp(21), fgIdle, fgPrimary, fgPrimary, hoverBg, false, false, func() {
									a.trashFMTrack(curID)
								})
							}))
						}
						mobActions = append(mobActions,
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
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx, mobActions...)
					}),
				)
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(24), Right: unit.Dp(24)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return a.layoutNpSeekBar(gtx, v, fgMuted)
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			botPad := unit.Dp(22)
			a.lastMobNpBottomPad = gtx.Dp(botPad)
			return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(20), Bottom: botPad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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
