package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Scluzlep/musicfox-gui/internal/config"
	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

type upcomingQueueInfo struct {
	showingOrig     bool
	displayList     []protocol.Track
	upcoming        []protocol.Track
	upcomingIndices []int
	curPos          int
	curID           int64
}

func computeUpcomingQueue(snap protocol.PlayerSnapshot, showOrig bool) upcomingQueueInfo {
	isShuffle := snap.PlayMode == "shuffle"
	showingOrig := isShuffle && showOrig && len(snap.OrigQueue) > 0
	displayList := snap.Queue
	activeIdx := snap.QueueIndex
	if showingOrig {
		displayList = snap.OrigQueue
		activeIdx = snap.OrigQueueIndex
	}

	curPos := -1
	if activeIdx >= 0 && activeIdx < len(displayList) {
		curPos = activeIdx
	} else if snap.Current != nil && len(displayList) > 0 {
		curPos = findTrackByID(displayList, snap.Current.ID)
	}

	var upcoming []protocol.Track
	var upcomingIndices []int
	if len(displayList) > 0 {
		if curPos < 0 {
			upcoming = make([]protocol.Track, len(displayList))
			upcomingIndices = make([]int, len(displayList))
			for i := range displayList {
				upcoming[i] = displayList[i]
				upcomingIndices[i] = i
			}
		} else {
			upcoming = make([]protocol.Track, 0, len(displayList)-1)
			upcomingIndices = make([]int, 0, len(displayList)-1)
			for i := curPos + 1; i < len(displayList); i++ {
				upcoming = append(upcoming, displayList[i])
				upcomingIndices = append(upcomingIndices, i)
			}
			if snap.PlayMode != "list" {
				for i := 0; i < curPos; i++ {
					upcoming = append(upcoming, displayList[i])
					upcomingIndices = append(upcomingIndices, i)
				}
			}
		}
	}

	var curID int64
	if snap.Current != nil {
		curID = snap.Current.ID
	}
	return upcomingQueueInfo{
		showingOrig:     showingOrig,
		displayList:     displayList,
		upcoming:        upcoming,
		upcomingIndices: upcomingIndices,
		curPos:          curPos,
		curID:           curID,
	}
}

func (a *App) layoutRouteContent(gtx layout.Context, v frameView) layout.Dimensions {
	switch v.route {
	case routeExplore:
		return a.layoutExploreView(gtx, v)
	case routeLibrary:
		return a.layoutLibraryView(gtx, v)
	case routeCloud:
		return a.layoutCloudView(gtx, v)
	case routeSearch:
		return a.layoutSearchView(gtx, v)
	case routePlaylist:
		return a.layoutPlaylistDetailView(gtx, v)
	case routeAlbum:
		return a.layoutAlbumDetailView(gtx, v)
	case routeArtist:
		return a.layoutArtistDetailView(gtx, v)
	case routeDaily:
		return a.layoutDailyView(gtx, v)
	case routeSettings:
		return a.layoutSettingsView(gtx, v)
	default:
		return a.layoutHomeView(gtx, v)
	}
}

func (a *App) layoutAnimatedRouteStage(gtx layout.Context, v frameView, body layout.Widget) layout.Dimensions {
	sz := gtx.Constraints.Max
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	if v.routeAnim < 0.999 {
		e := easeOutQuart(v.routeAnim)
		dx := int(math.Round(float64(gtx.Dp(unit.Dp(18))) * float64(1-e) * float64(v.routeAnimDir)))
		if v.routeAnimDir == 0 {
			dx = 0
		}
		if dx != 0 {
			defer op.Offset(image.Pt(dx, 0)).Push(gtx.Ops).Pop()
		}
	}
	uiScale := float32(config.NormalizeUIFontSize(v.snap.UIFontSize)) / 14.0
	bodyGtx := gtx
	bodyGtx.Metric.PxPerSp = gtx.Metric.PxPerSp * uiScale
	return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(6), Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(bodyGtx, body)
}

func (a *App) layoutMobileWorkspace(gtx layout.Context, v frameView) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutMobileTopBar(gtx, v)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return a.layoutAnimatedRouteStage(gtx, v, func(gtx layout.Context) layout.Dimensions {
				return a.layoutRouteContent(gtx, v)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if v.snap.Current == nil && len(v.snap.Queue) == 0 {
				return layout.Dimensions{}
			}
			return a.layoutMobileMiniPlayer(gtx, v)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutMobileBottomNav(gtx, v)
		}),
	)
}

// layoutFixedHeightRow enforces a fixed row height h for hit-testing/containers while clearing
// Constraints.Min.Y inside child widgets so Gio horizontal Flex never stretches text labels to rowH.
func layoutFixedHeightRow(gtx layout.Context, h int, align layout.Direction, w layout.Widget) layout.Dimensions {
	rowGtx := gtx
	rowGtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, h)
	if rowGtx.Constraints.Max.Y < h {
		rowGtx.Constraints.Max.Y = h
	}
	return align.Layout(rowGtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
		return w(gtx)
	})
}

func (a *App) layoutMobileTopBar(gtx layout.Context, v frameView) layout.Dimensions {
	for {
		ev, ok := a.searchEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isSub := ev.(widget.SubmitEvent); isSub {
			a.doSearch()
		}
	}

	h := gtx.Dp(unit.Dp(52))
	barRect := image.Pt(gtx.Constraints.Max.X, h)
	paint.FillShape(gtx.Ops, v.pal.Bg, clip.Rect{Max: barRect}.Op())

	showBack := v.route == routePlaylist || v.route == routeAlbum ||
		v.route == routeArtist || v.route == routeSearch || v.route == routeDaily

	return layoutFixedHeightRow(gtx, h, layout.W, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if showBack {
						return a.iconComponentButton(gtx, &a.btnNavBack, a.icons.ChevronLeft, unit.Dp(24), v.pal.Text, v.pal.Accent, v.pal.Accent, v.pal.CardHover, false, false, func() {
							a.goBack()
						})
					}
					return layout.Inset{Left: unit.Dp(2), Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return a.drawBrandBadge(gtx, unit.Dp(26))
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					searchH := gtx.Dp(unit.Dp(38))
					a.lastMobTopSearchW = gtx.Constraints.Max.X
					borderCol := v.pal.Border
					if gtx.Focused(&a.searchEditor) {
						borderCol = v.pal.Accent
					}
					boxGtx := gtx
					boxGtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, searchH)
					boxGtx.Constraints.Max.Y = searchH
					return drawBox(boxGtx, searchH/2, v.pal.InputBg, borderCol, 1, true, func(gtx layout.Context) layout.Dimensions {
						return layoutFixedHeightRow(gtx, searchH, layout.W, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if a.btnSearchIcon.Clicked(gtx) {
											a.doSearch()
										}
										return a.btnSearchIcon.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return drawIcon(gtx, a.icons.Search, unit.Dp(17), v.pal.Muted)
										})
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										ed := material.Editor(a.th, &a.searchEditor, "搜索歌曲 / 歌手 / 歌单")
										ed.TextSize = unit.Sp(13.5)
										ed.Color = v.pal.Text
										ed.HintColor = v.pal.Muted
										dims := ed.Layout(gtx)
										a.lastMobTopLabelH = dims.Size.Y
										return dims
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if a.searchEditor.Text() == "" {
											return layout.Dimensions{}
										}
										if a.btnMobSearchClear.Clicked(gtx) {
											a.searchEditor.SetText("")
											gtx.Execute(key.FocusCmd{Tag: nil})
										}
										return a.btnMobSearchClear.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return drawIcon(gtx, a.icons.Clear, unit.Dp(16), v.pal.Muted)
											})
										})
									}),
								)
							})
						})
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					u := v.snap.User
					if u != nil && u.UserID != 0 {
						if a.btnUserBadge.Clicked(gtx) {
							a.userMenuOpen = !a.userMenuOpen
						}
						return a.btnUserBadge.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							sz := gtx.Dp(unit.Dp(32))
							gtx.Constraints = layout.Exact(image.Pt(sz, sz))
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return a.coverBox(gtx, v.pal, u.AvatarURL, 28, 14, 128)
							})
						})
					}
					if a.btnUserBadge.Clicked(gtx) {
						a.startQRModal()
					}
					return a.btnUserBadge.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return drawBox(gtx, gtx.Dp(unit.Dp(15)), v.pal.AccentSoft, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(11), Right: unit.Dp(11)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(12), "登录")
								lbl.Color = v.pal.Accent
								lbl.Font.Weight = font.Medium
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							})
						})
					})
				}),
			)
		})
	})
}

func (a *App) layoutMobileMiniPlayer(gtx layout.Context, v frameView) layout.Dimensions {
	snap := v.snap
	title := "未在播放"
	artist := "点击进入播放页"
	picURL := ""
	if snap.Current != nil {
		title = snap.Current.Name
		artist = snap.Current.Artist
		picURL = snap.Current.PicURL
	}
	var frac float32
	if snap.DurationMs > 0 && snap.PositionMs > 0 {
		frac = float32(snap.PositionMs) / float32(snap.DurationMs)
		if frac > 1 {
			frac = 1
		}
	}

	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		barH := gtx.Dp(unit.Dp(56))
		radius := gtx.Dp(unit.Dp(14))
		gtx.Constraints.Min.Y = barH
		gtx.Constraints.Max.Y = barH
		return drawBox(gtx, radius, v.pal.Card, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
			return layout.Stack{}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					return layoutFixedHeightRow(gtx, barH, layout.W, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(6), Top: unit.Dp(6), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									if a.btnMobMiniBar.Clicked(gtx) {
										a.setShowNowPlaying(true)
									}
									return a.btnMobMiniBar.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												return a.coverBox(gtx, v.pal, picURL, 40, 9, 180)
											}),
											layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
											layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
												return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														lbl := material.Label(a.th, unit.Sp(13.5), title)
														lbl.Color = v.pal.Text
														lbl.Font.Weight = font.SemiBold
														lbl.MaxLines = 1
														return lbl.Layout(gtx)
													}),
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														lbl := material.Label(a.th, unit.Sp(11.5), artist)
														lbl.Color = v.pal.Muted
														lbl.MaxLines = 1
														return lbl.Layout(gtx)
													}),
												)
											}),
										)
									})
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									ic := a.icons.Play
									if snap.Playing {
										ic = a.icons.Pause
									}
									if a.btnMobMiniPlay.Clicked(gtx) {
										a.sendControl(protocol.ControlRequest{Action: "toggle"})
									}
									return a.btnMobMiniPlay.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										sz := image.Pt(gtx.Dp(unit.Dp(40)), gtx.Dp(unit.Dp(40)))
										gtx.Constraints = layout.Exact(sz)
										return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return drawIcon(gtx, ic, unit.Dp(24), v.pal.Text)
										})
									})
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if a.btnMobMiniQueue.Clicked(gtx) {
										a.queueOpen = !a.queueOpen
										if a.queueOpen {
											a.refreshState()
										}
										a.invalidate()
									}
									return a.btnMobMiniQueue.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										sz := image.Pt(gtx.Dp(unit.Dp(40)), gtx.Dp(unit.Dp(40)))
										gtx.Constraints = layout.Exact(sz)
										col := v.pal.Muted
										if v.queueOpen {
											col = v.pal.Accent
										}
										return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return drawIcon(gtx, a.icons.QueueMusic, unit.Dp(21), col)
										})
									})
								}),
							)
						})
					})
				}),
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					sz := gtx.Constraints.Max
					barPx := max(2, gtx.Dp(unit.Dp(2)))
					insetX := gtx.Dp(unit.Dp(12))
					trackW := sz.X - insetX*2
					if trackW <= 0 {
						return layout.Dimensions{Size: sz}
					}
					y0 := float32(sz.Y - barPx)
					y1 := float32(sz.Y)
					r := float32(barPx) / 2
					strokeRoundedBar(gtx.Ops, float32(insetX), y0, float32(insetX+trackW), y1, r, scaleColorAlpha(v.pal.Border, 0.7))
					if frac > 0.005 {
						fillEnd := float32(insetX) + float32(trackW)*frac
						strokeRoundedBar(gtx.Ops, float32(insetX), y0, fillEnd, y1, r, v.pal.Accent)
					}
					return layout.Dimensions{Size: sz}
				}),
			)
		})
	})
}

func (a *App) layoutMobileBottomNav(gtx layout.Context, v frameView) layout.Dimensions {
	navH := gtx.Dp(unit.Dp(56))
	gtx.Constraints.Min.Y = navH
	gtx.Constraints.Max.Y = navH
	sz := image.Pt(gtx.Constraints.Max.X, navH)
	botBleed := a.bottomInsetExtensionPx()
	bleed := a.fullBleedRect(sz)
	leftX := min(0, bleed.Min.X)
	rightX := max(sz.X, bleed.Max.X)
	paint.FillShape(gtx.Ops, v.pal.BottomBar, clip.Rect{Min: image.Pt(leftX, 0), Max: image.Pt(rightX, navH+botBleed)}.Op())
	paint.FillShape(gtx.Ops, v.pal.Border, clip.Rect{Max: image.Pt(sz.X, 1)}.Op())

	tabs := [5]struct {
		label string
		icon  *widget.Icon
		kind  routeKind
	}{
		{"首页", a.icons.Home, routeHome},
		{"发现", a.icons.Explore, routeExplore},
		{"音乐库", a.icons.LibraryMusic, routeLibrary},
		{"云盘", a.icons.CloudQueue, routeCloud},
		{"设置", a.icons.Settings, routeSettings},
	}

	children := make([]layout.FlexChild, len(tabs))
	for i, tab := range tabs {
		idx := i
		t := tab
		children[idx] = layout.Flexed(0.2, func(gtx layout.Context) layout.Dimensions {
			clk := &a.mobileNavClicks[idx]
			if clk.Clicked(gtx) && v.route != t.kind {
				a.navigateTo(navEntry{kind: t.kind})
			}
			active := v.route == t.kind
			col := v.pal.Muted
			weight := font.Normal
			if active {
				col = v.pal.Accent
				weight = font.SemiBold
			}
			return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = navH
				gtx.Constraints.Max.Y = navH
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return drawIcon(gtx, t.icon, unit.Dp(21), col)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(11), t.label)
							lbl.Color = col
							lbl.Font.Weight = weight
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
					)
				})
			})
		})
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}

func (a *App) layoutMobileBottomSheet(
	gtx layout.Context,
	pal ThemePalette,
	scrimClk *widget.Clickable,
	blockTag *byte,
	open bool,
	anim float32,
	maxHeightFrac float32,
	onDismiss func(),
	content layout.Widget,
) layout.Dimensions {
	if open && scrimClk != nil && scrimClk.Clicked(gtx) {
		onDismiss()
	}
	if anim < 0 {
		anim = 0
	} else if anim > 1 {
		anim = 1
	}
	posFrac := anim * anim
	scrimFrac := anim
	if open {
		posFrac = easeOutQuart(anim)
		scrimFrac = posFrac
	}
	if scrimFrac <= 0.01 {
		scrimFrac = 0.01
	}
	if maxHeightFrac <= 0 || maxHeightFrac > 0.9 {
		maxHeightFrac = 0.72
	}

	scrimCol := color.NRGBA{R: 0, G: 0, B: 0, A: uint8(136 * scrimFrac)}
	winSz := gtx.Constraints.Max
	bleed := a.fullBleedRect(winSz)
	botBleed := max(0, bleed.Max.Y-winSz.Y)
	maxSheetH := int(float32(winSz.Y) * maxHeightFrac)
	if maxSheetH < gtx.Dp(unit.Dp(180)) {
		maxSheetH = winSz.Y
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, scrimCol, clip.Rect(bleed).Op())
			if open && scrimClk != nil {
				return scrimClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: winSz}
				})
			}
			return layout.Dimensions{Size: winSz}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.S.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				sheetGtx := gtx
				sheetGtx.Constraints.Min = image.Pt(winSz.X, 0)
				sheetGtx.Constraints.Max = image.Pt(winSz.X, maxSheetH)

				macro := op.Record(sheetGtx.Ops)
				innerDims := layout.Flex{Axis: layout.Vertical}.Layout(sheetGtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								handleSz := image.Pt(gtx.Dp(unit.Dp(36)), gtx.Dp(unit.Dp(4)))
								fillRoundRect(gtx.Ops, handleSz, handleSz.Y/2, scaleColorAlpha(pal.Muted, 0.45))
								return layout.Dimensions{Size: handleSz}
							})
						})
					}),
					layout.Rigid(content),
				)
				call := macro.Stop()

				sheetSz := image.Pt(winSz.X, innerDims.Size.Y)
				leftBleed := max(0, -bleed.Min.X)
				rightBleed := max(0, bleed.Max.X-winSz.X)
				fullBgSz := image.Pt(winSz.X+leftBleed+rightBleed, innerDims.Size.Y+botBleed)
				travelH := max(1, fullBgSz.Y)
				slideY := int(math.Round(float64(1-posFrac) * float64(travelH)))
				tStack := op.Offset(image.Pt(0, slideY)).Push(gtx.Ops)
				defer tStack.Pop()

				radius := gtx.Dp(unit.Dp(18))
				bgRect := image.Rectangle{
					Min: image.Pt(-leftBleed, 0),
					Max: image.Pt(winSz.X+rightBleed, innerDims.Size.Y+botBleed),
				}
				rr := clip.RRect{
					Rect: bgRect,
					NW:   radius,
					NE:   radius,
				}.Push(gtx.Ops)
				paint.FillShape(gtx.Ops, pal.Bg, clip.Rect(bgRect).Op())
				if open {
					a.blockPointerArea(gtx, sheetSz, blockTag)
				}
				call.Add(gtx.Ops)
				paint.FillShape(gtx.Ops, pal.Border, clip.Rect{Min: image.Pt(-leftBleed, 0), Max: image.Pt(winSz.X+rightBleed, 1)}.Op())
				rr.Pop()
				return layout.Dimensions{Size: sheetSz}
			})
		}),
	)
}

func (a *App) layoutMobileQueueSheet(gtx layout.Context, v frameView) layout.Dimensions {
	if !v.queueOpen && v.queueAnim <= 0.001 {
		a.lastQueueOpen = false
		return layout.Dimensions{}
	}
	if v.snap.PlayMode != "shuffle" {
		a.queueShowOrig = false
	}
	info := computeUpcomingQueue(v.snap, v.queueShowOrig)
	justOpened := v.queueOpen && !a.lastQueueOpen
	a.lastQueueOpen = v.queueOpen
	if justOpened {
		a.queueList.List.Position = layout.Position{First: 0, Offset: 0}
	}

	return a.layoutMobileBottomSheet(
		gtx,
		v.pal,
		&a.btnQueueScrim,
		&a.mobSheetBlockTags[0],
		v.queueOpen,
		v.queueAnim,
		0.72,
		func() { a.queueOpen = false },
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(16), fmt.Sprintf("播放列表 (%d)", len(info.displayList)))
								lbl.Color = v.pal.Text
								lbl.Font.Weight = font.Bold
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if v.snap.PlayMode != "shuffle" || len(v.snap.OrigQueue) == 0 {
											return layout.Dimensions{}
										}
										if a.btnQueueOrderMode.Clicked(gtx) {
											a.queueShowOrig = !a.queueShowOrig
											a.queueList.List.Position = layout.Position{First: 0, Offset: 0}
										}
										label := "查看原序"
										if info.showingOrig {
											label = "查看随机"
										}
										return a.btnQueueOrderMode.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												lbl := material.Label(a.th, unit.Sp(12), label)
												lbl.Color = v.pal.Accent
												return lbl.Layout(gtx)
											})
										})
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if a.btnQueueClear.Clicked(gtx) {
											a.sendControl(protocol.ControlRequest{Action: "clear_queue"})
										}
										return a.btnQueueClear.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												lbl := material.Label(a.th, unit.Sp(12), "清空")
												lbl.Color = v.pal.Muted
												return lbl.Layout(gtx)
											})
										})
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.iconComponentButton(gtx, &a.btnQueueClose, a.icons.Clear, unit.Dp(20), v.pal.Muted, v.pal.Text, v.pal.Text, v.pal.CardHover, false, false, func() {
											a.queueOpen = false
										})
									}),
								)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if len(info.upcoming) == 0 {
							a.queueRowClicks = nil
							return layout.Inset{Top: unit.Dp(20), Bottom: unit.Dp(28)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									msg := "待播列表为空"
									if v.snap.Current != nil {
										msg = "当前已是最后一首待播歌曲"
									}
									lbl := material.Label(a.th, unit.Sp(13), msg)
									lbl.Color = v.pal.Muted
									return lbl.Layout(gtx)
								})
							})
						}
						if len(a.queueRowClicks) != len(info.upcoming) {
							a.queueRowClicks = make([]queueRowWidgets, len(info.upcoming))
						}
						return a.layoutAutoHideList(gtx, v.pal, &a.queueList, len(info.upcoming), func(gtx layout.Context, relIdx int) layout.Dimensions {
							trueIdx := info.upcomingIndices[relIdx]
							tr := info.upcoming[relIdx]
							rw := &a.queueRowClicks[relIdx]
							if rw.playBtn.Clicked(gtx) {
								if info.showingOrig {
									a.sendControl(protocol.ControlRequest{Action: "play_orig_index", OrigIndex: trueIdx})
								} else {
									a.sendControl(protocol.ControlRequest{Action: "play_index", Index: trueIdx})
								}
							}
							removeIdx := trueIdx
							if info.showingOrig {
								removeIdx = findTrackByID(v.snap.Queue, tr.ID)
							}
							if removeIdx >= 0 && rw.removeBtn.Clicked(gtx) {
								a.sendControl(protocol.ControlRequest{Action: "remove_queue_index", Index: removeIdx})
							}
							isCur := tr.ID != 0 && tr.ID == info.curID
							rowH := gtx.Dp(unit.Dp(50))
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return rw.playBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return layoutFixedHeightRow(gtx, rowH, layout.W, func(gtx layout.Context) layout.Dimensions {
											return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														lbl := material.Label(a.th, unit.Sp(14), tr.Name)
														lbl.Color = v.pal.Text
														if isCur {
															lbl.Color = v.pal.Accent
															lbl.Font.Weight = font.SemiBold
														}
														lbl.MaxLines = 1
														return lbl.Layout(gtx)
													}),
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														lbl := material.Label(a.th, unit.Sp(11.5), tr.Artist)
														lbl.Color = v.pal.Muted
														lbl.MaxLines = 1
														return lbl.Layout(gtx)
													}),
												)
											})
										})
									})
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.iconButton(gtx, v.pal, &rw.removeBtn, a.icons.Clear, unit.Dp(18), v.pal.Muted, false, nil)
								}),
							)
						})
					}),
				)
			})
		},
	)
}

func (a *App) layoutMobileTrackMenuSheet(gtx layout.Context, v frameView) layout.Dimensions {
	open := a.ctxMenu != nil
	var target trackMenuTarget
	if a.ctxMenu != nil {
		target = *a.ctxMenu
		cp := target
		a.mobLastCtxMenu = &cp
	} else if a.mobLastCtxMenu != nil && v.ctxMenuAnim > 0.001 {
		target = *a.mobLastCtxMenu
	} else {
		return layout.Dimensions{}
	}
	type sheetItem struct {
		label  string
		ic     *widget.Icon
		danger bool
		action func()
	}
	var itemsBuf [8]sheetItem
	items := itemsBuf[:0]
	items = append(items,
		sheetItem{
			label: "立即播放",
			ic:    a.icons.Play,
			action: func() {
				a.ctxMenu = nil
				if target.fromQueue {
					if target.inOrigView {
						a.sendControl(protocol.ControlRequest{Action: "play_orig_index", OrigIndex: target.queueIdx})
					} else {
						a.sendControl(protocol.ControlRequest{Action: "play_index", Index: target.queueIdx})
					}
				} else {
					a.playQueue(target.tracks, target.index)
				}
			},
		},
		sheetItem{
			label: "下一首播放",
			ic:    a.icons.QueueMusic,
			action: func() {
				a.ctxMenu = nil
				tr := target.track
				a.sendControl(protocol.ControlRequest{Action: "play_next", Track: &tr})
			},
		},
	)
	likeLabel := "喜欢"
	likeIcon := a.icons.FavoriteBorder
	if target.track.Liked {
		likeLabel = "取消喜欢"
		likeIcon = a.icons.Favorite
	}
	items = append(items, sheetItem{
		label: likeLabel,
		ic:    likeIcon,
		action: func() {
			a.ctxMenu = nil
			a.toggleTrackLike(target.track.ID, !target.track.Liked)
		},
	})
	items = append(items, sheetItem{
		label: "添加到歌单",
		ic:    a.icons.Add,
		action: func() {
			a.ctxMenu = nil
			a.openAddToPlaylist(target.track)
		},
	})
	if target.track.Artist != "" || len(target.track.Artists) > 0 {
		items = append(items, sheetItem{
			label: "查看歌手",
			ic:    a.icons.Person,
			action: func() {
				a.ctxMenu = nil
				a.setShowNowPlaying(false)
				a.openArtistFromTrack(target.track, 0)
			},
		})
	}
	if target.track.Album != "" {
		items = append(items, sheetItem{
			label: "查看专辑",
			ic:    a.icons.Album,
			action: func() {
				a.ctxMenu = nil
				a.setShowNowPlaying(false)
				a.openAlbumFromTrack(target.track)
			},
		})
	}
	if target.inPlaylist {
		items = append(items, sheetItem{
			label:  "从歌单中移除",
			ic:     a.icons.Clear,
			danger: true,
			action: func() {
				a.ctxMenu = nil
				a.manipulatePlaylist("del", target.playlistID, target.track.ID)
			},
		})
	} else if target.fromQueue && target.queueIdx >= 0 {
		items = append(items, sheetItem{
			label:  "从队列移除",
			ic:     a.icons.Clear,
			danger: true,
			action: func() {
				a.ctxMenu = nil
				a.sendControl(protocol.ControlRequest{Action: "remove_queue_index", Index: target.queueIdx})
			},
		})
	}

	return a.layoutMobileBottomSheet(
		gtx,
		v.pal,
		&a.btnCtxMenuBg,
		&a.mobSheetBlockTags[1],
		open,
		v.ctxMenuAnim,
		0.76,
		func() { a.ctxMenu = nil },
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				rows := make([]layout.FlexChild, 0, len(items)+2)
				rows = append(rows,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.coverBox(gtx, v.pal, target.track.PicURL, 42, 8, 180)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(a.th, unit.Sp(15), target.track.Name)
											lbl.Color = v.pal.Text
											lbl.Font.Weight = font.SemiBold
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(a.th, unit.Sp(12), target.track.Artist)
											lbl.Color = v.pal.Muted
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										}),
									)
								}),
							)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						paint.FillShape(gtx.Ops, v.pal.Border, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, 1)}.Op())
						return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(6)))}
					}),
				)
				rowH := gtx.Dp(unit.Dp(48))
				a.lastMobSheetRowH = rowH
				for i, item := range items {
					idx := i
					it := item
					rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						clk := &a.mobCtxClicks[idx]
						if open && clk.Clicked(gtx) {
							a.ctxMenuAnim = 0
							a.mobLastCtxMenu = nil
							it.action()
						}
						return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							fg := v.pal.Text
							if it.danger {
								fg = v.pal.Danger
							}
							return layoutFixedHeightRow(gtx, rowH, layout.W, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return drawIcon(gtx, it.ic, unit.Dp(20), fg)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(14.5), it.label)
										lbl.Color = fg
										lbl.MaxLines = 1
										dims := lbl.Layout(gtx)
										a.lastMobSheetLabelH = dims.Size.Y
										return dims
									}),
								)
							})
						})
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		},
	)
}

func (a *App) layoutMobileQualitySheet(gtx layout.Context, v frameView) layout.Dimensions {
	if !v.qualityMenuOpen && v.qualityMenuAnim <= 0.001 {
		return layout.Dimensions{}
	}
	return a.layoutMobileBottomSheet(
		gtx,
		v.pal,
		&a.btnQualityMenuBg,
		&a.mobSheetBlockTags[2],
		v.qualityMenuOpen,
		v.qualityMenuAnim,
		0.70,
		func() { a.qualityMenuOpen = false },
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				rows := make([]layout.FlexChild, 0, len(qualityTiers)+1)
				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(16), "音质选择")
						lbl.Color = v.pal.Text
						lbl.Font.Weight = font.Bold
						return lbl.Layout(gtx)
					})
				}))
				rowH := gtx.Dp(unit.Dp(48))
				for i, t := range qualityTiers {
					idx := i
					tier := t
					selected := strings.EqualFold(v.snap.Quality, tier.id)
					rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						clk := &a.qualityMenuClicks[idx]
						if v.qualityMenuOpen && clk.Clicked(gtx) {
							a.qualityMenuOpen = false
							a.qualityMenuAnim = 0
							a.sendControl(protocol.ControlRequest{Action: "quality", Quality: tier.id})
						}
						return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							fg := v.pal.Text
							if selected {
								fg = v.pal.Accent
							}
							return layoutFixedHeightRow(gtx, rowH, layout.W, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(14.5), tier.name)
										lbl.Color = fg
										if selected {
											lbl.Font.Weight = font.SemiBold
										}
										return lbl.Layout(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if !selected {
											return layout.Dimensions{}
										}
										return drawIcon(gtx, a.icons.Check, unit.Dp(19), v.pal.Accent)
									}),
								)
							})
						})
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		},
	)
}

func (a *App) layoutMobileUserSheet(gtx layout.Context, v frameView) layout.Dimensions {
	if !v.userMenuOpen && v.userMenuAnim <= 0.001 {
		return layout.Dimensions{}
	}
	u := v.snap.User
	if u == nil || u.UserID == 0 {
		a.userMenuOpen = false
		return layout.Dimensions{}
	}
	return a.layoutMobileBottomSheet(
		gtx,
		v.pal,
		&a.btnUserMenuBg,
		&a.mobSheetBlockTags[3],
		v.userMenuOpen,
		v.userMenuAnim,
		0.45,
		func() { a.userMenuOpen = false },
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				items := [2]struct {
					label  string
					ic     *widget.Icon
					danger bool
					action func()
				}{
					{
						label: "我的音乐库",
						ic:    a.icons.Person,
						action: func() {
							a.userMenuOpen = false
							a.navigateTo(navEntry{kind: routeLibrary})
						},
					},
					{
						label:  "退出登录",
						ic:     a.icons.ExitToApp,
						danger: true,
						action: func() {
							a.userMenuOpen = false
							a.doLogout()
						},
					},
				}
				rowH := gtx.Dp(unit.Dp(48))
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.coverBox(gtx, v.pal, u.AvatarURL, 38, 19, 128)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(15.5), u.Nickname)
									lbl.Color = v.pal.Text
									lbl.Font.Weight = font.Bold
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
							)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						clk := &a.userMenuClicks[0]
						if v.userMenuOpen && clk.Clicked(gtx) {
							a.userMenuAnim = 0
							items[0].action()
						}
						return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layoutFixedHeightRow(gtx, rowH, layout.W, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return drawIcon(gtx, items[0].ic, unit.Dp(20), v.pal.Text)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(14.5), items[0].label)
										lbl.Color = v.pal.Text
										return lbl.Layout(gtx)
									}),
								)
							})
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						clk := &a.userMenuClicks[1]
						if v.userMenuOpen && clk.Clicked(gtx) {
							a.userMenuAnim = 0
							items[1].action()
						}
						return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layoutFixedHeightRow(gtx, rowH, layout.W, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return drawIcon(gtx, items[1].ic, unit.Dp(20), v.pal.Danger)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(14.5), items[1].label)
										lbl.Color = v.pal.Danger
										return lbl.Layout(gtx)
									}),
								)
							})
						})
					}),
				)
			})
		},
	)
}
