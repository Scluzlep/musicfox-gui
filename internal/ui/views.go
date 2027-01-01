package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"strconv"
	"strings"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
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
	"github.com/Scluzlep/musicfox-gui/internal/updater"
)

var exploreCategories = []string{"全部", "推荐", "排行榜", "华语", "流行", "摇滚", "民谣", "电子", "ACG", "轻音乐"}

var qualityTiers = []struct {
	id    string
	name  string
	short string
}{
	{"standard", "标准", "标准"},
	{"higher", "较高", "较高"},
	{"exhigh", "极高", "极高"},
	{"lossless", "无损", "无损"},
	{"hires", "Hi-Res", "Hi-Res"},
	{"jyeffect", "高清臻音", "臻音"},
	{"sky", "沉浸环绕", "环绕"},
	{"jymaster", "超清母带", "母带"},
}

func isMobileLayout(gtx layout.Context) bool {
	px := gtx.Metric.PxPerDp
	if px <= 0 {
		px = 1
	}
	return gtx.Constraints.Max.X > 0 && float32(gtx.Constraints.Max.X)/px < 600
}

func centerConstrainedX(gtx layout.Context, maxDp unit.Dp, content layout.Widget) layout.Dimensions {
	fullW := gtx.Constraints.Max.X
	maxW := gtx.Dp(maxDp)
	if fullW <= maxW {
		gtx.Constraints.Min.X = fullW
		return content(gtx)
	}
	// Preserve outer fullW in Min.X so layout.Center actually centers inside fullW rather than left-aligning.
	gtx.Constraints.Min.X = fullW
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = maxW
		gtx.Constraints.Min.X = maxW
		return content(gtx)
	})
}

func (a *App) layoutMainWorkspace(gtx layout.Context, v frameView) layout.Dimensions {
	if isMobileLayout(gtx) {
		return a.layoutMobileWorkspace(gtx, v)
	}
	uiScale := float32(config.NormalizeUIFontSize(v.snap.UIFontSize)) / 14.0
	barScale := uiScale
	if barScale > 1.06 {
		barScale = 1.06
	}
	if barScale < 0.92 {
		barScale = 0.92
	}
	baseSp := gtx.Metric.PxPerSp
	barGtx := gtx
	barGtx.Metric.PxPerSp = baseSp * barScale
	bodyGtx := gtx
	bodyGtx.Metric.PxPerSp = baseSp * uiScale

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			g := barGtx
			g.Constraints = gtx.Constraints
			return a.layoutTopBar(g, v)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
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
			bg := bodyGtx
			bg.Constraints = gtx.Constraints
			return layout.Inset{Top: unit.Dp(12), Bottom: unit.Dp(8), Left: unit.Dp(28), Right: unit.Dp(28)}.Layout(bg, func(gtx layout.Context) layout.Dimensions {
				return a.layoutRouteContent(gtx, v)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			g := barGtx
			g.Constraints = gtx.Constraints
			return a.layoutBottomBar(g, v)
		}),
	)
}

func clampModalDim(gtx layout.Context, targetPx int, availPx int, minDp unit.Dp, marginDp unit.Dp) int {
	if availPx <= 0 {
		return targetPx
	}
	lim := max(gtx.Dp(minDp), availPx-gtx.Dp(marginDp))
	return min(targetPx, lim)
}

func (a *App) layoutTopBar(gtx layout.Context, v frameView) layout.Dimensions {
	for {
		ev, ok := a.searchEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isSub := ev.(widget.SubmitEvent); isSub {
			a.doSearch()
		}
	}

	h := gtx.Dp(unit.Dp(54))
	gtx.Constraints.Min.Y = h
	gtx.Constraints.Max.Y = h
	paint.FillShape(gtx.Ops, v.pal.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())

	winWidthDp := float32(gtx.Constraints.Max.X) / max(1, gtx.Metric.PxPerDp)
	compact := winWidthDp < 780
	searchBoxDp := unit.Dp(176)
	maxNameDp := unit.Dp(96)
	if compact {
		searchBoxDp = unit.Dp(88)
		maxNameDp = 0
	} else if winWidthDp < 960 {
		searchBoxDp = unit.Dp(112)
		maxNameDp = 0
	} else if winWidthDp < 1080 {
		searchBoxDp = unit.Dp(140)
		maxNameDp = unit.Dp(54)
	}
	leadInset := platformTopLeftInset(v.winMode)
	topInset := layout.Inset{Left: unit.Dp(18) + leadInset, Right: unit.Dp(10)}
	if compact {
		topInset = layout.Inset{Left: unit.Dp(10) + leadInset, Right: unit.Dp(6)}
	}
	canBack, canFwd := a.navCapabilities()

	tabs := [4]struct {
		title string
		kind  routeKind
	}{
		{"首页", routeHome},
		{"发现", routeExplore},
		{"音乐库", routeLibrary},
		{"云盘", routeCloud},
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Max
			defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
			system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
			return layout.Dimensions{Size: sz}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return topInset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								idleCol := v.pal.Text
								hoverCol := v.pal.Accent
								hoverBg := v.pal.CardHover
								if !canBack {
									idleCol = color.NRGBA{R: v.pal.Muted.R, G: v.pal.Muted.G, B: v.pal.Muted.B, A: 95}
									hoverCol = idleCol
									hoverBg = color.NRGBA{}
								}
								return a.iconComponentButton(gtx, &a.btnNavBack, a.icons.ChevronLeft, unit.Dp(22), idleCol, hoverCol, v.pal.Accent, hoverBg, false, false, func() {
									if canBack {
										a.goBack()
									}
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								idleCol := v.pal.Text
								hoverCol := v.pal.Accent
								hoverBg := v.pal.CardHover
								if !canFwd {
									idleCol = color.NRGBA{R: v.pal.Muted.R, G: v.pal.Muted.G, B: v.pal.Muted.B, A: 95}
									hoverCol = idleCol
									hoverBg = color.NRGBA{}
								}
								return a.iconComponentButton(gtx, &a.btnNavForward, a.icons.ChevronRight, unit.Dp(22), idleCol, hoverCol, v.pal.Accent, hoverBg, false, false, func() {
									if canFwd {
										a.goForward()
									}
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min = image.Point{}
								if a.btnBrandHome.Clicked(gtx) {
									a.navigateTo(navEntry{kind: routeHome})
								}
								return a.btnBrandHome.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min = image.Point{}
									return a.withSpringScale(gtx, &a.btnBrandHome, 0.02, 0.05, func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											if compact {
												return a.drawBrandBadge(gtx, unit.Dp(20))
											}
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													return a.drawBrandBadge(gtx, unit.Dp(20))
												}),
												layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													lbl := material.Label(a.th, unit.Sp(17), "MusicFox")
													lbl.Font.Weight = font.Bold
													lbl.Color = v.pal.Text
													lbl.MaxLines = 1
													return lbl.Layout(gtx)
												}),
											)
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
						return a.layoutTopNavTabs(gtx, v, tabs, compact)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return a.dragTitleSpacer(gtx, unit.Dp(54))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								w := gtx.Dp(searchBoxDp)
								gtx.Constraints.Min.X = w
								gtx.Constraints.Max.X = w
								return drawBox(gtx, gtx.Dp(unit.Dp(17)), v.pal.InputBg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(11), Right: unit.Dp(11)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												if a.btnSearchIcon.Clicked(gtx) {
													a.doSearch()
												}
												return a.btnSearchIcon.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													return drawIcon(gtx, a.icons.Search, unit.Dp(16), v.pal.Muted)
												})
											}),
											layout.Rigid(layout.Spacer{Width: unit.Dp(7)}.Layout),
											layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
												ed := material.Editor(a.th, &a.searchEditor, "搜索")
												ed.Color = v.pal.Text
												ed.HintColor = v.pal.Muted
												ed.TextSize = unit.Sp(13)
												return ed.Layout(gtx)
											}),
										)
									})
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if v.snap.User != nil && v.snap.User.UserID > 0 {
									u := v.snap.User
									if a.btnUserBadge.Clicked(gtx) {
										a.userMenuOpen = !a.userMenuOpen
									}
									return a.btnUserBadge.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										hover, _ := a.animState(&a.btnUserBadge)
										bg := scaleColorAlpha(v.pal.CardHover, hover*0.75)
										if v.userMenuOpen {
											bg = v.pal.CardHover
										}
										return drawBox(gtx, gtx.Dp(unit.Dp(16)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
											return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(5), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														avPx := gtx.Dp(unit.Dp(24))
														avSz := image.Pt(avPx, avPx)
														gtx.Constraints = layout.Exact(avSz)
														defer clip.Ellipse(image.Rectangle{Max: avSz}).Push(gtx.Ops).Pop()
														if imgOp, _, ok := a.covers.Get(u.AvatarURL, 56); ok {
															widget.Image{Src: imgOp, Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
														} else {
															paint.FillShape(gtx.Ops, v.pal.InputBg, clip.Rect{Max: avSz}.Op())
															layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
																return drawIcon(gtx, a.icons.Person, unit.Dp(15), v.pal.Muted)
															})
														}
														return layout.Dimensions{Size: avSz}
													}),
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														if maxNameDp <= 0 {
															return layout.Spacer{Width: unit.Dp(2)}.Layout(gtx)
														}
														return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
															layout.Rigid(layout.Spacer{Width: unit.Dp(7)}.Layout),
															layout.Rigid(func(gtx layout.Context) layout.Dimensions {
																maxNameW := gtx.Dp(maxNameDp)
																if gtx.Constraints.Max.X > maxNameW {
																	gtx.Constraints.Max.X = maxNameW
																}
																lbl := material.Label(a.th, unit.Sp(13), u.Nickname)
																lbl.Color = lerpNRGBA(v.pal.Text, v.pal.Accent, hover*0.35)
																lbl.Font.Weight = font.Medium
																lbl.MaxLines = 1
																return lbl.Layout(gtx)
															}),
															layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
														)
													}),
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														ic := a.icons.ExpandMore
														if v.userMenuOpen {
															ic = a.icons.ExpandLess
														}
														return drawIcon(gtx, ic, unit.Dp(16), v.pal.Muted)
													}),
												)
											})
										})
									})
								}
								if a.btnUserBadge.Clicked(gtx) {
									a.startQRModal()
								}
								return a.btnUserBadge.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									hover, _ := a.animState(&a.btnUserBadge)
									bg := scaleColorAlpha(v.pal.CardHover, hover*0.75)
									fg := lerpNRGBA(v.pal.Muted, v.pal.Accent, hover)
									return drawBox(gtx, gtx.Dp(unit.Dp(14)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
										if compact {
											return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return drawIcon(gtx, a.icons.Person, unit.Dp(16), fg)
											})
										}
										return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													return drawIcon(gtx, a.icons.Person, unit.Dp(16), fg)
												}),
												layout.Rigid(layout.Spacer{Width: unit.Dp(5)}.Layout),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													lbl := material.Label(a.th, unit.Sp(13), "登录")
													lbl.Color = fg
													lbl.Font.Weight = font.Medium
													lbl.MaxLines = 1
													return lbl.Layout(gtx)
												}),
											)
										})
									})
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.iconComponentButton(gtx, &a.btnTopSettings, a.icons.Settings, unit.Dp(20), v.pal.Muted, v.pal.Text, v.pal.Accent, v.pal.CardHover, v.route == routeSettings, true, func() {
									a.navigateTo(navEntry{kind: routeSettings})
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.layoutWindowControlsWithDivider(gtx, v.winMode, &a.btnTopMiniMode, &a.btnTopFullscreen, &a.btnWinMin, &a.btnWinMax, &a.btnWinClose, v.pal.Text, v.pal.CardHover, v.pal.Border)
							}),
						)
					}),
				)
			})
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.S.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				paint.FillShape(gtx.Ops, v.pal.Border, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, 1)}.Op())
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
			})
		}),
	)
}

func (a *App) layoutTopNavTabs(gtx layout.Context, v frameView, tabs [4]struct {
	title string
	kind  routeKind
}, compact bool) layout.Dimensions {
	gapPx := gtx.Dp(unit.Dp(8))
	if compact {
		gapPx = gtx.Dp(unit.Dp(2))
	}
	var calls [4]op.CallOp
	var dims [4]layout.Dimensions
	var xPos [4]int

	curX := 0
	maxH := 0
	activeIdx := -1
	for i, t := range tabs {
		idx := i
		tab := t
		active := v.route == tab.kind
		if active {
			activeIdx = idx
		}
		if idx > 0 {
			curX += gapPx
		}
		xPos[idx] = curX
		c := gtx
		c.Constraints.Min = image.Point{}
		macro := op.Record(c.Ops)
		d := a.topNavButton(c, v.pal, &a.topNavClicks[idx], tab.title, active, compact, func() {
			a.navigateTo(navEntry{kind: tab.kind})
		})
		calls[idx] = macro.Stop()
		dims[idx] = d
		curX += d.Size.X
		if d.Size.Y > maxH {
			maxH = d.Size.Y
		}
	}

	for i := range tabs {
		offY := (maxH - dims[i].Size.Y) / 2
		tStack := op.Offset(image.Pt(xPos[i], offY)).Push(gtx.Ops)
		calls[i].Add(gtx.Ops)
		tStack.Pop()
	}

	if activeIdx >= 0 {
		indW := float32(gtx.Dp(unit.Dp(20)))
		if indW < 14 {
			indW = 14
		}
		tabCenterX := float32(xPos[activeIdx]) + float32(dims[activeIdx].Size.X)/2
		targetX := tabCenterX - indW/2
		dt := a.frameDt
		if dt <= 0 {
			dt = 1.0 / 120.0
		}
		if !a.navIndReady {
			a.navIndX = targetX
			a.navIndW = indW
			a.navIndReady = true
		} else {
			if expApproach(&a.navIndX, targetX, dt, 20.0, 0.12) {
				a.widgetAnimating = true
			}
			a.navIndW = indW
		}
		indH := gtx.Dp(unit.Dp(3))
		if indH < 2 {
			indH = 2
		}
		indR := gtx.Dp(unit.Dp(2))
		indX := int(math.Round(float64(a.navIndX)))
		indY := maxH - indH - gtx.Dp(unit.Dp(1))
		tStack := op.Offset(image.Pt(indX, indY)).Push(gtx.Ops)
		fillRoundRect(gtx.Ops, image.Pt(int(math.Round(float64(indW))), indH), indR, v.pal.Accent)
		tStack.Pop()
	}

	return layout.Dimensions{Size: image.Pt(curX, maxH)}
}

func (a *App) topNavButton(gtx layout.Context, pal ThemePalette, clk *widget.Clickable, title string, active, compact bool, onClick func()) layout.Dimensions {
	if clk.Clicked(gtx) && onClick != nil {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hover, _ := a.animState(clk)
		return a.withSpringScale(gtx, clk, 0.03, 0.06, func(gtx layout.Context) layout.Dimensions {
			fg := lerpNRGBA(pal.Muted, pal.Text, hover)
			if active {
				fg = pal.Accent
			}
			padH := unit.Dp(10)
			textSize := unit.Sp(15)
			if compact {
				padH = unit.Dp(6)
				textSize = unit.Sp(14)
			}
			return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(9), Left: padH, Right: padH}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(a.th, textSize, title)
				lbl.Font.Weight = font.Bold
				lbl.Color = fg
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			})
		})
	})
}

func (a *App) layoutHomeView(gtx layout.Context, v frameView) layout.Dimensions {
	rec := v.recommendPlaylists
	if len(rec) > 10 {
		rec = rec[:10]
	}
	tops := v.toplists
	if len(tops) > 10 {
		tops = tops[:10]
	}
	cols := gridColumnCount(gtx)

	var sections []layout.Widget
	sections = append(sections, func(gtx layout.Context) layout.Dimensions {
		return a.sectionTitle(gtx, v.pal, "为你推荐", nil, "")
	})
	sections = append(sections, func(gtx layout.Context) layout.Dimensions {
		return a.layoutHomeForYou(gtx, v)
	})
	sections = append(sections, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(18)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return a.sectionTitle(gtx, v.pal, "推荐歌单", &a.btnHomeExploreMore, "发现更多")
		})
	})
	if a.btnHomeExploreMore.Clicked(gtx) {
		a.navigateTo(navEntry{kind: routeExplore})
	}
	if len(rec) == 0 && v.homeLoading {
		sections = append(sections, func(gtx layout.Context) layout.Dimensions {
			return a.inlineMsg(gtx, v.pal, "加载推荐歌单...")
		})
	} else {
		sections = append(sections, a.playlistGridRows(v, rec, &a.homeRecClicks, cols, false, nil, func(pl protocol.Playlist) {
			a.openPlaylistDetail(pl)
		})...)
	}

	sections = append(sections, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(18)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return a.sectionTitle(gtx, v.pal, "排行榜", nil, "")
		})
	})
	sections = append(sections, a.playlistGridRows(v, tops, &a.homeTopClicks, cols, false, nil, func(pl protocol.Playlist) {
		a.openPlaylistDetail(pl)
	})...)

	return a.layoutAutoHideList(gtx, v.pal, &a.homeList, len(sections), func(gtx layout.Context, i int) layout.Dimensions {
		return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, sections[i])
		})
	})
}

func (a *App) layoutHomeForYou(gtx layout.Context, v frameView) layout.Dimensions {
	mobile := isMobileLayout(gtx)
	cardH := gtx.Dp(unit.Dp(168))
	fmCovDp := 136
	if mobile {
		cardH = gtx.Dp(unit.Dp(122))
		fmCovDp = 88
	}

	dailyCard := func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = cardH
		gtx.Constraints.Max.Y = cardH
		radius := gtx.Dp(unit.Dp(14))
		heroOp := a.covers.DailyHeroGradientOp()

		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Max
				defer clip.UniformRRect(image.Rectangle{Max: sz}, radius).Push(gtx.Ops).Pop()
				widget.Image{Src: heroOp, Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
				paint.FillShape(gtx.Ops, color.NRGBA{R: 12, G: 16, B: 28, A: 54}, clip.Rect{Max: sz}.Op())
				return layout.Dimensions{Size: sz}
			}),
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				if a.btnHomeDaily.Clicked(gtx) {
					a.navigateTo(navEntry{kind: routeDaily})
				}
				if a.btnHomeDailyPlay.Clicked(gtx) {
					if len(v.dailySongs) > 0 {
						a.playQueue(v.dailySongs, -1)
					} else {
						a.loadDaily(true)
					}
				}
				return layout.Inset{Top: unit.Dp(14), Bottom: unit.Dp(14), Left: unit.Dp(18), Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.End}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return a.btnHomeDaily.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min = gtx.Constraints.Max
								return layout.Flex{Axis: layout.Vertical, Spacing: layout.SpaceBetween}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(12), "DAILY MIX")
										lbl.Font.Weight = font.Bold
										lbl.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 210}
										return lbl.Layout(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												lbl := material.Label(a.th, unit.Sp(22), "每日推荐")
												lbl.Font.Weight = font.Bold
												lbl.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
												return lbl.Layout(gtx)
											}),
											layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												sub := "每日 6:00 更新"
												if len(v.dailySongs) > 0 {
													sub = fmt.Sprintf("%d 首精选推荐", len(v.dailySongs))
												}
												lbl := material.Label(a.th, unit.Sp(12), sub)
												lbl.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 215}
												return lbl.Layout(gtx)
											}),
										)
									}),
								)
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.btnHomeDailyPlay.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								hover, _ := a.animState(&a.btnHomeDailyPlay)
								return a.withSpringScale(gtx, &a.btnHomeDailyPlay, 0.05, 0.08, func(gtx layout.Context) layout.Dimensions {
									sz := image.Pt(gtx.Dp(unit.Dp(44)), gtx.Dp(unit.Dp(44)))
									gtx.Constraints = layout.Exact(sz)
									bg := lerpNRGBA(color.NRGBA{R: 255, G: 255, B: 255, A: 235}, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, hover)
									fillRoundRect(gtx.Ops, sz, sz.X/2, bg)
									return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return drawIcon(gtx, a.icons.Play, unit.Dp(24), v.pal.Accent)
									})
								})
							})
						}),
					)
				})
			}),
		)
	}

	fmCard := func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = cardH
		gtx.Constraints.Max.Y = cardH
		var fmCur *protocol.Track
		if v.fmIndex >= 0 && v.fmIndex < len(v.fmTracks) {
			tr := v.fmTracks[v.fmIndex]
			fmCur = &tr
		}
		isPlayingFM := fmCur != nil && v.snap.Current != nil && v.snap.Current.ID == fmCur.ID && v.snap.Playing

		return drawBox(gtx, gtx.Dp(unit.Dp(14)), v.pal.Card, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = cardH
			gtx.Constraints.Max.Y = cardH
			return layout.Inset{Top: unit.Dp(14), Bottom: unit.Dp(14), Left: unit.Dp(14), Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						pic := ""
						if fmCur != nil {
							pic = fmCur.PicURL
						}
						return a.coverBox(gtx, v.pal, pic, fmCovDp, 10, 220)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(14)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical, Spacing: layout.SpaceBetween}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								title := "私人 FM"
								artist := "点击播放个性化电台"
								if fmCur != nil {
									title = fmCur.Name
									artist = fmCur.Artist
								}
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(11), "私人 FM")
										lbl.Font.Weight = font.Bold
										lbl.Color = v.pal.Accent
										return lbl.Layout(gtx)
									}),
									layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(16), title)
										lbl.Font.Weight = font.Bold
										lbl.Color = v.pal.Text
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
									layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(12), artist)
										lbl.Color = v.pal.Muted
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
								)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if a.btnHomeFMPlay.Clicked(gtx) {
											if fmCur != nil && v.snap.Current != nil && v.snap.Current.ID == fmCur.ID {
												a.sendControl(protocol.ControlRequest{Action: "toggle"})
											} else {
												a.playPersonalFM(false)
											}
										}
										return a.btnHomeFMPlay.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											hover, _ := a.animState(&a.btnHomeFMPlay)
											return a.withSpringScale(gtx, &a.btnHomeFMPlay, 0.05, 0.08, func(gtx layout.Context) layout.Dimensions {
												sz := image.Pt(gtx.Dp(unit.Dp(36)), gtx.Dp(unit.Dp(36)))
												gtx.Constraints = layout.Exact(sz)
												bright := lerpNRGBA(v.pal.Accent, color.NRGBA{R: 255, G: 255, B: 255, A: v.pal.Accent.A}, 0.14)
												bg := lerpNRGBA(v.pal.Accent, bright, hover)
												fillRoundRect(gtx.Ops, sz, sz.X/2, bg)
												ic := a.icons.Play
												if isPlayingFM {
													ic = a.icons.Pause
												}
												return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													return drawIcon(gtx, ic, unit.Dp(20), v.pal.AccentFg)
												})
											})
										})
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.iconButton(gtx, v.pal, &a.btnHomeFMNext, a.icons.Next, unit.Dp(22), v.pal.Text, false, func() {
											a.playPersonalFM(true)
										})
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if fmCur == nil {
											return layout.Dimensions{}
										}
										ic := a.icons.FavoriteBorder
										col := v.pal.Muted
										if fmCur.Liked {
											ic = a.icons.Favorite
											col = v.pal.Heart
										}
										return a.iconButton(gtx, v.pal, &a.btnHomeFMHeart, ic, unit.Dp(18), col, false, func() {
											a.toggleTrackLike(fmCur.ID, !fmCur.Liked)
										})
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if fmCur == nil {
											return layout.Dimensions{}
										}
										return a.iconButton(gtx, v.pal, &a.btnHomeFMTrash, a.icons.Delete, unit.Dp(18), v.pal.Muted, false, func() {
											a.trashFMTrack(fmCur.ID)
										})
									}),
								)
							}),
						)
					}),
				)
			})
		})
	}

	if mobile {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(dailyCard),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			layout.Rigid(fmCard),
		)
	}
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Flexed(1, dailyCard),
		layout.Rigid(layout.Spacer{Width: unit.Dp(18)}.Layout),
		layout.Flexed(1, fmCard),
	)
}

func (a *App) layoutExploreView(gtx layout.Context, v frameView) layout.Dimensions {
	if len(a.exploreCatClicks) != len(exploreCategories) {
		a.exploreCatClicks = make([]widget.Clickable, len(exploreCategories))
	}
	cols := gridColumnCount(gtx)

	var sections []layout.Widget
	sections = append(sections, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(a.th, unit.Sp(24), "发现")
		lbl.Font.Weight = font.Bold
		lbl.Color = v.pal.Text
		return lbl.Layout(gtx)
	})
	sections = append(sections, func(gtx layout.Context) layout.Dimensions {
		return a.layoutWrappedRow(gtx, unit.Dp(4), unit.Dp(6), len(exploreCategories), func(gtx layout.Context, i int) layout.Dimensions {
			cat := exploreCategories[i]
			return a.textTabButton(gtx, v.pal, &a.exploreCatClicks[i], cat, v.exploreCategory == cat, func() {
				a.loadExplore(cat)
			})
		})
	})
	if v.exploreLoading && len(v.explorePlaylists) == 0 {
		sections = append(sections, func(gtx layout.Context) layout.Dimensions {
			return a.inlineMsg(gtx, v.pal, "加载歌单中...")
		})
	} else {
		sections = append(sections, a.playlistGridRows(v, v.explorePlaylists, &a.exploreCardClicks, cols, false, nil, func(pl protocol.Playlist) {
			a.openPlaylistDetail(pl)
		})...)
	}

	return a.layoutAutoHideList(gtx, v.pal, &a.exploreList, len(sections), func(gtx layout.Context, i int) layout.Dimensions {
		return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(12)}.Layout(gtx, sections[i])
		})
	})
}

func (a *App) layoutLibraryView(gtx layout.Context, v frameView) layout.Dimensions {
	if v.snap.User == nil || v.snap.User.UserID == 0 {
		return a.centerLoginPrompt(gtx, v.pal, "登录后查看音乐库与收藏歌单")
	}

	cols := gridColumnCount(gtx)
	filtered, createdSet := filterPlaylists(v.playlists, v.snap.User.Nickname, a.libFilter)

	var sections []layout.Widget
	sections = append(sections, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(a.th, unit.Sp(24), v.snap.User.Nickname+"的音乐库")
				lbl.Font.Weight = font.Bold
				lbl.Color = v.pal.Text
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.pillIconButton(gtx, v.pal, &a.btnLibRefresh, a.icons.Refresh, "刷新", false, func() {
					switch a.libFilter {
					case 3:
						a.loadSubAlbums(true)
					case 4:
						a.loadSubArtists(true)
					case 5:
						a.loadRecentSongs(true)
					default:
						a.loadLikedTracks(true)
					}
				})
			}),
		)
	})

	// Liked Hero Card + 6 Quick-Play Tracks
	sections = append(sections, func(gtx layout.Context) layout.Dimensions {
		return a.layoutLibraryHero(gtx, v)
	})

	// Filter Tabs + Create Button
	sections = append(sections, func(gtx layout.Context) layout.Dimensions {
		filterTitles := [6]string{"全部歌单", "创建的歌单", "收藏的歌单", "收藏的专辑", "关注的歌手", "最近播放"}
		return layout.Inset{Top: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return a.layoutWrappedRow(gtx, unit.Dp(4), unit.Dp(4), len(filterTitles), func(gtx layout.Context, idx int) layout.Dimensions {
						return a.textTabButton(gtx, v.pal, &a.libFilterClicks[idx], filterTitles[idx], a.libFilter == idx, func() {
							a.libFilter = idx
							if idx == 3 {
								a.ensureSubAlbumsLoaded()
							} else if idx == 4 {
								a.ensureSubArtistsLoaded()
							} else if idx == 5 {
								a.ensureRecentSongsLoaded()
							}
						})
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.pillIconButton(gtx, v.pal, &a.btnLibCreatePl, a.icons.Add, "新建", false, func() {
						a.createPlVisible = true
						a.createPlPrivate = false
					})
				}),
			)
		})
	})

	switch a.libFilter {
	case 3:
		if !v.subAlbumsLoaded && !v.subAlbumsLoading {
			a.ensureSubAlbumsLoaded()
		}
		if v.subAlbumsLoading && len(v.subAlbums) == 0 {
			sections = append(sections, func(gtx layout.Context) layout.Dimensions {
				return a.inlineMsg(gtx, v.pal, "加载收藏专辑中...")
			})
		} else if len(v.subAlbums) == 0 {
			sections = append(sections, func(gtx layout.Context) layout.Dimensions {
				return a.inlineMsg(gtx, v.pal, "暂无收藏的专辑")
			})
		} else {
			sections = append(sections, a.albumGridRows(v, v.subAlbums, &a.libCardClicks, cols, func(al protocol.Album) {
				a.openAlbumDetail(al)
			})...)
		}
	case 4:
		if !v.subArtistsLoaded && !v.subArtistsLoading {
			a.ensureSubArtistsLoaded()
		}
		if v.subArtistsLoading && len(v.subArtists) == 0 {
			sections = append(sections, func(gtx layout.Context) layout.Dimensions {
				return a.inlineMsg(gtx, v.pal, "加载关注歌手中...")
			})
		} else if len(v.subArtists) == 0 {
			sections = append(sections, func(gtx layout.Context) layout.Dimensions {
				return a.inlineMsg(gtx, v.pal, "暂无关注的歌手")
			})
		} else {
			sections = append(sections, a.artistGridRows(v, v.subArtists, &a.libCardClicks, cols, func(ar protocol.Artist) {
				a.openArtistDetail(ar)
			})...)
		}
	case 5:
		if !v.recentSongsLoaded && !v.recentSongsLoading {
			a.ensureRecentSongsLoaded()
		}
		if v.recentSongsLoading && len(v.recentSongs) == 0 {
			sections = append(sections, func(gtx layout.Context) layout.Dimensions {
				return a.inlineMsg(gtx, v.pal, "加载最近播放中...")
			})
		} else if len(v.recentSongs) == 0 {
			sections = append(sections, func(gtx layout.Context) layout.Dimensions {
				return a.inlineMsg(gtx, v.pal, "暂无最近播放记录")
			})
		} else {
			recent := v.recentSongs
			if len(a.recentRowState) != len(recent) {
				a.recentRowState = make([]trackRowWidgets, len(recent))
			}
			sections = append(sections, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(12), fmt.Sprintf("最近播放 · 共 %d 首", len(recent)))
						lbl.Color = v.pal.Muted
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.pillIconButton(gtx, v.pal, &a.btnRecentPlayAll, a.icons.Play, "播放全部", false, func() {
							a.playQueueWithSource(recent, 0, &protocol.PlaySource{Kind: "recent", Name: "最近播放"})
						})
					}),
				)
			})
			var curID int64
			if v.snap.Current != nil {
				curID = v.snap.Current.ID
			}
			showAlbumCol := gtx.Constraints.Max.X >= gtx.Dp(unit.Dp(820))
			uiScale := float32(config.NormalizeUIFontSize(v.snap.UIFontSize)) / 14.0
			if uiScale < 1.0 {
				uiScale = 1.0
			}
			idxDp := float32(30)
			if len(recent) >= 100 {
				idxDp = 36
			}
			idxW := gtx.Dp(unit.Dp(idxDp * uiScale))
			durW := gtx.Dp(unit.Dp(50 * uiScale))
			mobile := isMobileLayout(gtx)
			touchFriendly := runtime.GOOS == "android" || mobile
			for i := range recent {
				idx := i
				sections = append(sections, func(gtx layout.Context) layout.Dimensions {
					return a.layoutTrackRowItem(gtx, v, recent, idx, idx, &a.recentRowState[idx], false, 0, curID, idxW, durW, showAlbumCol, mobile, touchFriendly)
				})
			}
		}
	default:
		if v.playlistsLoading && len(filtered) == 0 {
			sections = append(sections, func(gtx layout.Context) layout.Dimensions {
				return a.inlineMsg(gtx, v.pal, "加载歌单中...")
			})
		} else {
			sections = append(sections, a.playlistGridRows(v, filtered, &a.libCardClicks, cols, true, createdSet, func(pl protocol.Playlist) {
				a.openPlaylistDetail(pl)
			})...)
		}
	}

	return a.layoutAutoHideList(gtx, v.pal, &a.libList, len(sections), func(gtx layout.Context, i int) layout.Dimensions {
		return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(12)}.Layout(gtx, sections[i])
		})
	})
}

func (a *App) layoutLibraryHero(gtx layout.Context, v frameView) layout.Dimensions {
	quick := v.likedTracks
	if len(quick) > 6 {
		quick = quick[:6]
	}
	if len(a.libQuickClicks) != len(quick) {
		a.libQuickClicks = make([]widget.Clickable, len(quick))
	}

	mobile := isMobileLayout(gtx)
	heroH := gtx.Dp(unit.Dp(188))
	if mobile {
		heroH = gtx.Dp(unit.Dp(132))
	}

	likedCard := func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = heroH
		gtx.Constraints.Max.Y = heroH
		if a.btnLibLikedCard.Clicked(gtx) && len(v.playlists) > 0 {
			a.openPlaylistDetail(v.playlists[0])
		}
		if a.btnLibLikedPlay.Clicked(gtx) && len(v.likedTracks) > 0 {
			a.playQueue(v.likedTracks, -1)
		}
		return drawBox(gtx, gtx.Dp(unit.Dp(14)), v.pal.AccentSoft, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = heroH
			gtx.Constraints.Max.Y = heroH
			return layout.Inset{Top: unit.Dp(14), Bottom: unit.Dp(14), Left: unit.Dp(18), Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.End}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return a.btnLibLikedCard.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min = gtx.Constraints.Max
							return layout.Flex{Axis: layout.Vertical, Spacing: layout.SpaceBetween}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if len(v.likedTracks) == 0 {
										lbl := material.Label(a.th, unit.Sp(12), "点击查看全部喜欢的音乐")
										lbl.Color = v.pal.Muted
										return lbl.Layout(gtx)
									}
									maxLines := 3
									if mobile {
										maxLines = 2
									}
									var lines []string
									for i := 0; i < len(v.likedTracks) && i < maxLines; i++ {
										lines = append(lines, v.likedTracks[i].Name+" - "+v.likedTracks[i].Artist)
									}
									lbl := material.Label(a.th, unit.Sp(12), strings.Join(lines, "\n"))
									lbl.Color = v.pal.Accent
									lbl.MaxLines = maxLines
									return lbl.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(a.th, unit.Sp(20), "我喜欢的音乐")
											lbl.Font.Weight = font.Bold
											lbl.Color = v.pal.Accent
											return lbl.Layout(gtx)
										}),
										layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(a.th, unit.Sp(12), fmt.Sprintf("%d 首歌", len(v.likedTracks)))
											lbl.Color = v.pal.Muted
											return lbl.Layout(gtx)
										}),
									)
								}),
							)
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if len(v.playlists) == 0 || len(v.likedTracks) == 0 {
							return layout.Dimensions{}
						}
						label := "心动模式"
						if v.heartModeLoading {
							label = "开启中..."
						}
						return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return a.pillIconButton(gtx, v.pal, &a.btnLibHeartMode, a.icons.Favorite, label, false, func() {
								a.startIntelligenceMode(v.playlists[0].ID, v.likedTracks[0].ID)
							})
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.btnLibLikedPlay.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							hover, _ := a.animState(&a.btnLibLikedPlay)
							return a.withSpringScale(gtx, &a.btnLibLikedPlay, 0.05, 0.08, func(gtx layout.Context) layout.Dimensions {
								sz := image.Pt(gtx.Dp(unit.Dp(42)), gtx.Dp(unit.Dp(42)))
								gtx.Constraints = layout.Exact(sz)
								bright := lerpNRGBA(v.pal.Accent, color.NRGBA{R: 255, G: 255, B: 255, A: v.pal.Accent.A}, 0.14)
								bg := lerpNRGBA(v.pal.Accent, bright, hover)
								fillRoundRect(gtx.Ops, sz, sz.X/2, bg)
								return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return drawIcon(gtx, a.icons.Play, unit.Dp(22), v.pal.AccentFg)
								})
							})
						})
					}),
				)
			})
		})
	}

	quickGrid := func(gtx layout.Context) layout.Dimensions {
		if len(quick) == 0 {
			if mobile {
				return layout.Dimensions{}
			}
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, heroH)}
		}
		var rows []layout.FlexChild
		for r := 0; r < 3; r++ {
			rowIdx := r
			if rowIdx*2 >= len(quick) {
				break
			}
			if rowIdx > 0 {
				rows = append(rows, layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout))
			}
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						idx := rowIdx * 2
						return a.quickTrackTile(gtx, v, v.likedTracks, idx, &a.libQuickClicks[idx], &a.libQuickTags[idx], func() {
							a.playQueue(v.likedTracks, idx)
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						idx := rowIdx*2 + 1
						if idx >= len(quick) {
							return layout.Dimensions{}
						}
						return a.quickTrackTile(gtx, v, v.likedTracks, idx, &a.libQuickClicks[idx], &a.libQuickTags[idx], func() {
							a.playQueue(v.likedTracks, idx)
						})
					}),
				)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	}

	if mobile {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(likedCard),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			layout.Rigid(quickGrid),
		)
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(gtx,
		layout.Flexed(0.42, likedCard),
		layout.Rigid(layout.Spacer{Width: unit.Dp(18)}.Layout),
		layout.Flexed(0.58, quickGrid),
	)
}

func (a *App) quickTrackTile(gtx layout.Context, v frameView, list []protocol.Track, idx int, clk *widget.Clickable, tag *byte, onPlay func()) layout.Dimensions {
	tr := list[idx]
	if clk.Clicked(gtx) {
		onPlay()
	}
	isCur := v.snap.Current != nil && v.snap.Current.ID == tr.ID
	dims := clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hover, press := a.animState(clk)
		return a.withSpringScale(gtx, clk, 0.01, 0.03, func(gtx layout.Context) layout.Dimensions {
			bg := scaleColorAlpha(lerpNRGBA(v.pal.Card, v.pal.CardHover, press), hover)
			if isCur {
				bg = v.pal.AccentSoft
			}
			return drawBox(gtx, gtx.Dp(unit.Dp(8)), bg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.coverBox(gtx, v.pal, tr.PicURL, 42, 6, 96)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(13), tr.Name)
									lbl.Font.Weight = font.SemiBold
									lbl.Color = v.pal.Text
									if isCur {
										lbl.Color = v.pal.Accent
									}
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(11), tr.Artist)
									lbl.Color = v.pal.Muted
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
							)
						}),
					)
				})
			})
		})
	})
	a.handleTrackContextHit(gtx, tag, dims.Size, trackMenuTarget{
		track:  tr,
		tracks: list,
		index:  idx,
	})
	return dims
}

func filterPlaylists(all []protocol.Playlist, nickname string, mode int) ([]protocol.Playlist, map[int64]bool) {
	createdSet := make(map[int64]bool)
	for i, pl := range all {
		if i > 0 && (pl.Creator == "" || (nickname != "" && pl.Creator == nickname)) {
			createdSet[pl.ID] = true
		}
	}
	if mode == 0 {
		return all, createdSet
	}
	var out []protocol.Playlist
	for i, pl := range all {
		isCreated := i == 0 || createdSet[pl.ID]
		if mode == 1 && isCreated {
			out = append(out, pl)
		} else if mode == 2 && !isCreated {
			out = append(out, pl)
		}
	}
	return out, createdSet
}

func (a *App) layoutCloudSearchBox(gtx layout.Context, v frameView, hint string, maxW int) layout.Dimensions {
	if maxW > 0 {
		gtx.Constraints.Min.X = maxW
		gtx.Constraints.Max.X = maxW
	} else {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
	}
	return drawBox(gtx, gtx.Dp(unit.Dp(16)), v.pal.InputBg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
		h := gtx.Dp(unit.Dp(34))
		return layoutFixedHeightRow(gtx, h, layout.W, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				row := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return drawIcon(gtx, a.icons.Search, unit.Dp(15), v.pal.Muted)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						ed := material.Editor(a.th, &a.cloudSearchEditor, hint)
						ed.Color = v.pal.Text
						ed.HintColor = v.pal.Muted
						ed.TextSize = unit.Sp(12)
						return ed.Layout(gtx)
					}),
				}
				if a.cloudSearchEditor.Text() != "" {
					row = append(row, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if a.btnCloudSearchClear.Clicked(gtx) {
							a.cloudSearchEditor.SetText("")
							a.cloudSearchQuery = ""
							a.cloudTrackList.List.Position = layout.Position{First: 0, Offset: 0}
						}
						return a.btnCloudSearchClear.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return drawIcon(gtx, a.icons.Clear, unit.Dp(15), v.pal.Muted)
							})
						})
					}))
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, row...)
			})
		})
	})
}

func (a *App) layoutCloudView(gtx layout.Context, v frameView) layout.Dimensions {
	if v.snap.User == nil || v.snap.User.UserID == 0 {
		return a.centerLoginPrompt(gtx, v.pal, "登录后查看音乐云盘")
	}
	a.mu.Lock()
	clearPending := a.pendingCloudSearchClear
	a.pendingCloudSearchClear = false
	a.mu.Unlock()
	if clearPending {
		a.cloudSearchEditor.SetText("")
		a.cloudSearchQuery = ""
		a.cloudTrackList.List.Position = layout.Position{First: 0, Offset: 0}
	}

	if !v.cloudLoading {
		a.applyPendingSourceLocate(gtx, &v, &a.cloudTrackList, v.cloudTracks)
	}

	for {
		ev, ok := a.cloudSearchEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isChg := ev.(widget.ChangeEvent); isChg {
			txt := a.cloudSearchEditor.Text()
			if txt != a.cloudSearchQuery {
				a.cloudSearchQuery = txt
				a.cloudTrackList.List.Position = layout.Position{First: 0, Offset: 0}
			}
		}
	}
	if curTxt := a.cloudSearchEditor.Text(); curTxt != a.cloudSearchQuery {
		a.cloudSearchQuery = curTxt
		a.cloudTrackList.List.Position = layout.Position{First: 0, Offset: 0}
	}

	filtered, origIndices := filterPlaylistTracks(v.cloudTracks, v.cloudTrackIdx, a.cloudSearchQuery)
	queryBeforeToolbar := a.cloudSearchQuery
	hasQuery := strings.TrimSpace(a.cloudSearchQuery) != ""

	totalCount := v.cloudTotal
	if len(v.cloudTracks) > totalCount {
		totalCount = len(v.cloudTracks)
	}
	var sub string
	switch {
	case v.cloudLoading && len(v.cloudTracks) > 0:
		sub = fmt.Sprintf("同步中 %d / %d 首...", len(v.cloudTracks), totalCount)
	case v.cloudHasMore:
		sub = fmt.Sprintf("已加载 %d / %d 首", len(v.cloudTracks), totalCount)
	default:
		sub = fmt.Sprintf("共 %d 首", len(v.cloudTracks))
	}

	playTargets := v.cloudTracks
	if hasQuery && len(filtered) > 0 {
		playTargets = filtered
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
				if isMobileLayout(gtx) {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(20), "音乐云盘")
									lbl.Font.Weight = font.Bold
									lbl.Color = v.pal.Text
									return lbl.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(12), sub)
									lbl.Color = v.pal.Muted
									return lbl.Layout(gtx)
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if len(v.cloudTracks) == 0 {
										return layout.Dimensions{}
									}
									return a.pillIconButton(gtx, v.pal, &a.btnCloudPlayAll, a.icons.Play, "播放全部", true, func() {
										a.playQueue(playTargets, -1)
									})
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											if v.snap.Current == nil || findTrackByID(v.cloudTracks, v.snap.Current.ID) < 0 {
												return layout.Dimensions{}
											}
											return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return a.layoutLocateButton(gtx, v, &a.btnCloudLocate, &a.cloudTrackList, v.cloudTracks, true)
											})
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											if !v.cloudHasMore || v.cloudLoading {
												return layout.Dimensions{}
											}
											return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return a.pillButton(gtx, v.pal, &a.btnCloudMore, "加载更多", false, func() {
													a.loadCloud(false)
												})
											})
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return a.pillIconButton(gtx, v.pal, &a.btnRefreshCloud, a.icons.Refresh, "刷新", false, func() {
												a.loadCloud(true)
											})
										}),
									)
								}),
							)
						}),
					)
				}

				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(24), "音乐云盘")
								lbl.Font.Weight = font.Bold
								lbl.Color = v.pal.Text
								return lbl.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(13), sub)
								lbl.Color = v.pal.Muted
								return lbl.Layout(gtx)
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if len(v.cloudTracks) == 0 {
									return layout.Dimensions{}
								}
								return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return a.pillIconButton(gtx, v.pal, &a.btnCloudPlayAll, a.icons.Play, "播放全部", true, func() {
										a.playQueue(playTargets, -1)
									})
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if v.snap.Current == nil || findTrackByID(v.cloudTracks, v.snap.Current.ID) < 0 {
									return layout.Dimensions{}
								}
								return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return a.layoutLocateButton(gtx, v, &a.btnCloudLocate, &a.cloudTrackList, v.cloudTracks, true)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if !v.cloudHasMore || v.cloudLoading {
									return layout.Dimensions{}
								}
								return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return a.pillButton(gtx, v.pal, &a.btnCloudMore, "加载更多", false, func() {
										a.loadCloud(false)
									})
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillIconButton(gtx, v.pal, &a.btnRefreshCloud, a.icons.Refresh, "刷新", false, func() {
									a.loadCloud(true)
								})
							}),
						)
					}),
				)
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if len(v.cloudTracks) == 0 {
				return layout.Dimensions{}
			}
			return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
				countTxt := fmt.Sprintf("全部 %d 首", len(v.cloudTracks))
				if hasQuery {
					countTxt = fmt.Sprintf("匹配 %d / %d 首", len(filtered), len(v.cloudTracks))
				}
				if isMobileLayout(gtx) {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.layoutCloudSearchBox(gtx, v, "搜索云盘歌曲 / 歌手 / 拼音", 0)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !hasQuery {
								return layout.Dimensions{}
							}
							return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(12), countTxt)
								lbl.Color = v.pal.Muted
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							})
						}),
					)
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(12), countTxt)
						lbl.Color = v.pal.Muted
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.layoutCloudSearchBox(gtx, v, "搜索云盘歌曲 / 歌手 / 文件名 / 拼音", gtx.Dp(unit.Dp(260)))
					}),
				)
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if a.cloudSearchQuery != queryBeforeToolbar {
				filtered, origIndices = filterPlaylistTracks(v.cloudTracks, v.cloudTrackIdx, a.cloudSearchQuery)
			}
			if v.cloudLoading && len(v.cloudTracks) == 0 {
				return a.centerMsg(gtx, v.pal, "正在加载云盘曲目...")
			}
			if len(v.cloudTracks) == 0 {
				return a.centerMsg(gtx, v.pal, "云盘为空")
			}
			if len(filtered) == 0 {
				if v.cloudLoading {
					return a.centerMsg(gtx, v.pal, fmt.Sprintf("未找到匹配歌曲（仍在同步云盘 %d / %d 首...）", len(v.cloudTracks), totalCount))
				}
				return a.centerMsg(gtx, v.pal, "未找到匹配的云盘歌曲")
			}
			return a.layoutTrackTableWithContext(gtx, v, filtered, v.cloudTracks, origIndices, &a.cloudTrackList, &a.cloudRowState, false, 0)
		}),
	)
}

func (a *App) locateCurrentInList(list *widget.List, tracks []protocol.Track, cur *protocol.Track, clearFilter bool) {
	if cur == nil || list == nil {
		return
	}
	if clearFilter {
		if list == &a.detailList && (a.playlistSearchQuery != "" || a.playlistSearchEditor.Text() != "") {
			a.playlistSearchEditor.SetText("")
			a.playlistSearchQuery = ""
		}
		if list == &a.cloudTrackList && (a.cloudSearchQuery != "" || a.cloudSearchEditor.Text() != "") {
			a.cloudSearchEditor.SetText("")
			a.cloudSearchQuery = ""
		}
	}
	idx := findTrackByID(tracks, cur.ID)
	if idx < 0 {
		return
	}
	list.List.Position = layout.Position{First: maxInt(0, idx-4), Offset: 0}
	a.locateFlashID = cur.ID
	a.locateFlashAnim = 1.0
	a.widgetAnimating = true
}

func (a *App) layoutLocateButton(gtx layout.Context, v frameView, clk *widget.Clickable, list *widget.List, tracks []protocol.Track, clearFilter bool) layout.Dimensions {
	if v.snap.Current == nil || findTrackByID(tracks, v.snap.Current.ID) < 0 {
		return layout.Dimensions{}
	}
	return a.iconComponentButton(gtx, clk, a.icons.Locate, unit.Dp(18), v.pal.Muted, v.pal.Text, v.pal.Accent, v.pal.CardHover, false, false, func() {
		a.locateCurrentInList(list, tracks, v.snap.Current, clearFilter)
	})
}

func (a *App) layoutPlaylistDetailView(gtx layout.Context, v frameView) layout.Dimensions {
	if v.selectedPlaylist == nil {
		return a.centerMsg(gtx, v.pal, "未选择歌单")
	}
	pl := *v.selectedPlaylist
	isOwned := false
	isLikedPlaylist := pl.SpecialType == 5
	if v.snap.User != nil && v.snap.User.UserID > 0 {
		if pl.UserID > 0 {
			isOwned = pl.UserID == v.snap.User.UserID
		} else if pl.Creator == "" || pl.Creator == v.snap.User.Nickname {
			isOwned = true
		}
		for i, p := range v.playlists {
			if p.ID == pl.ID {
				if i == 0 {
					isLikedPlaylist = true
					isOwned = true
				} else if pl.UserID == 0 && (p.Creator == "" || p.Creator == v.snap.User.Nickname) {
					isOwned = true
				}
				break
			}
		}
	}
	canDelete := isOwned && !isLikedPlaylist
	canSub := !isOwned && v.snap.User != nil && v.snap.User.UserID > 0

	if !v.playlistTrackLoading {
		a.applyPendingSourceLocate(gtx, &v, &a.detailList, v.playlistTracks)
	}

	for {
		ev, ok := a.playlistSearchEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isChg := ev.(widget.ChangeEvent); isChg {
			txt := a.playlistSearchEditor.Text()
			if txt != a.playlistSearchQuery {
				a.playlistSearchQuery = txt
				a.detailList.List.Position = layout.Position{First: 0, Offset: 0}
			}
		}
	}
	if curTxt := a.playlistSearchEditor.Text(); curTxt != a.playlistSearchQuery {
		a.playlistSearchQuery = curTxt
		a.detailList.List.Position = layout.Position{First: 0, Offset: 0}
	}

	filtered, origIndices := filterPlaylistTracks(v.playlistTracks, v.playlistTrackIdx, a.playlistSearchQuery)
	queryBeforeToolbar := a.playlistSearchQuery
	hasQuery := strings.TrimSpace(a.playlistSearchQuery) != ""

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var extraAction layout.Widget
			if canSub || (isLikedPlaylist && len(v.playlistTracks) > 0) {
				extraAction = func(gtx layout.Context) layout.Dimensions {
					var actions []layout.FlexChild
					if canSub {
						label := "收藏歌单"
						ic := a.icons.FavoriteBorder
						if pl.Subscribed {
							label = "已收藏"
							ic = a.icons.Favorite
						}
						actions = append(actions, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillIconButton(gtx, v.pal, &a.btnPlaylistSub, ic, label, pl.Subscribed, func() {
								a.togglePlaylistSub(pl)
							})
						}))
					}
					if isLikedPlaylist && len(v.playlistTracks) > 0 {
						label := "心动模式"
						if v.heartModeLoading {
							label = "开启中..."
						}
						if len(actions) > 0 {
							actions = append(actions, layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout))
						}
						actions = append(actions, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillIconButton(gtx, v.pal, &a.btnDetailHeartMode, a.icons.Favorite, label, false, func() {
								a.startIntelligenceMode(pl.ID, v.playlistTracks[0].ID)
							})
						}))
					}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, actions...)
				}
			}
			return a.detailHeaderWithExtra(gtx, v.pal, pl.CoverURL, 10, pl.Name, pl.Creator, fmt.Sprintf("%d 首歌曲", len(v.playlistTracks)), len(v.playlistTracks) > 0, true, canDelete, false,
				func() { a.playQueue(v.playlistTracks, -1) },
				func() { a.loadPlaylistDetail(pl) },
				func() { a.deletePlaylist(pl.ID, true) },
				nil,
				extraAction,
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if v.playlistTrackLoading || len(v.playlistTracks) == 0 {
				return layout.Dimensions{}
			}
			return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						txt := fmt.Sprintf("全部 %d 首", len(v.playlistTracks))
						if hasQuery {
							txt = fmt.Sprintf("匹配 %d / %d 首", len(filtered), len(v.playlistTracks))
						}
						lbl := material.Label(a.th, unit.Sp(12), txt)
						lbl.Color = v.pal.Muted
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						hasLocate := v.snap.Current != nil && findTrackByID(v.playlistTracks, v.snap.Current.ID) >= 0
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if !hasLocate {
									return layout.Dimensions{}
								}
								return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return a.layoutLocateButton(gtx, v, &a.btnDetailLocate, &a.detailList, v.playlistTracks, true)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								w := gtx.Dp(unit.Dp(240))
								gtx.Constraints.Min.X = w
								gtx.Constraints.Max.X = w
								return drawBox(gtx, gtx.Dp(unit.Dp(16)), v.pal.InputBg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										row := []layout.FlexChild{
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												return drawIcon(gtx, a.icons.Search, unit.Dp(15), v.pal.Muted)
											}),
											layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
											layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
												ed := material.Editor(a.th, &a.playlistSearchEditor, "搜索歌单内歌曲 / 拼音 / 缩写")
												ed.Color = v.pal.Text
												ed.HintColor = v.pal.Muted
												ed.TextSize = unit.Sp(12)
												return ed.Layout(gtx)
											}),
										}
										if a.playlistSearchEditor.Text() != "" {
											row = append(row, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												if a.btnPlaylistSearchClear.Clicked(gtx) {
													a.playlistSearchEditor.SetText("")
													a.playlistSearchQuery = ""
													a.detailList.List.Position = layout.Position{First: 0, Offset: 0}
												}
												return a.btnPlaylistSearchClear.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
														return drawIcon(gtx, a.icons.Clear, unit.Dp(15), v.pal.Muted)
													})
												})
											}))
										}
										return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, row...)
									})
								})
							}),
						)
					}),
				)
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if a.playlistSearchQuery != queryBeforeToolbar {
				filtered, origIndices = filterPlaylistTracks(v.playlistTracks, v.playlistTrackIdx, a.playlistSearchQuery)
			}
			if v.playlistTrackLoading {
				return a.centerMsg(gtx, v.pal, "正在加载歌单曲目...")
			}
			if len(v.playlistTracks) == 0 {
				return a.centerMsg(gtx, v.pal, "歌单暂无曲目")
			}
			if len(filtered) == 0 {
				return a.centerMsg(gtx, v.pal, "未找到匹配的歌曲")
			}
			return a.layoutTrackTableWithContext(gtx, v, filtered, v.playlistTracks, origIndices, &a.detailList, &a.detailRowState, canDelete, pl.ID)
		}),
	)
}

func (a *App) layoutAlbumDetailView(gtx layout.Context, v frameView) layout.Dimensions {
	if v.selectedAlbum == nil {
		return a.centerMsg(gtx, v.pal, "未选择专辑")
	}
	if !v.albumLoading {
		a.applyPendingSourceLocate(gtx, &v, &a.detailList, v.albumTracks)
	}
	al := *v.selectedAlbum
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.detailHeaderWithExtra(gtx, v.pal, al.PicURL, 12, al.Name, al.Artist, fmt.Sprintf("%d 首歌曲", len(v.albumTracks)), len(v.albumTracks) > 0, false, false, true,
				func() { a.playQueue(v.albumTracks, -1) },
				nil,
				nil,
				func() {
					if al.ArtistID > 0 {
						a.openArtistDetail(protocol.Artist{ID: al.ArtistID, Name: al.Artist})
					} else {
						a.openArtistByName(al.Artist)
					}
				},
				func(gtx layout.Context) layout.Dimensions {
					label := "收藏专辑"
					ic := a.icons.FavoriteBorder
					if al.Subscribed {
						label = "已收藏"
						ic = a.icons.Favorite
					}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillIconButton(gtx, v.pal, &a.btnAlbumSub, ic, label, al.Subscribed, func() {
								a.toggleAlbumSub(al)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if v.snap.Current == nil || findTrackByID(v.albumTracks, v.snap.Current.ID) < 0 {
								return layout.Dimensions{}
							}
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return a.layoutLocateButton(gtx, v, &a.btnDetailLocate, &a.detailList, v.albumTracks, false)
							})
						}),
					)
				},
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if v.albumLoading {
				return a.centerMsg(gtx, v.pal, "正在加载专辑...")
			}
			return a.layoutTrackTable(gtx, v, v.albumTracks, &a.detailList, &a.detailRowState, false, 0)
		}),
	)
}

func (a *App) layoutArtistDetailView(gtx layout.Context, v frameView) layout.Dimensions {
	if v.selectedArtist == nil {
		return a.centerMsg(gtx, v.pal, "未选择歌手")
	}
	if !v.artistLoading && v.artistTab == 0 {
		a.applyPendingSourceLocate(gtx, &v, &a.detailList, v.artistTracks)
	}
	ar := *v.selectedArtist
	meta := fmt.Sprintf("热门 %d 首", len(v.artistTracks))
	if ar.AlbumSize > 0 {
		meta = fmt.Sprintf("%d 张专辑 · %d 首歌曲", ar.AlbumSize, ar.MusicSize)
	}
	cols := gridColumnCount(gtx)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.detailHeaderWithExtra(gtx, v.pal, ar.PicURL, 74, ar.Name, "歌手主页", meta, len(v.artistTracks) > 0, false, false, false,
				func() { a.playQueue(v.artistTracks, -1) },
				nil,
				nil,
				nil,
				func(gtx layout.Context) layout.Dimensions {
					label := "关注歌手"
					ic := a.icons.Add
					if ar.Followed {
						label = "已关注"
						ic = a.icons.Check
					}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillIconButton(gtx, v.pal, &a.btnArtistFollow, ic, label, ar.Followed, func() {
								a.toggleArtistFollow(ar)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if v.artistTab != 0 || v.snap.Current == nil || findTrackByID(v.artistTracks, v.snap.Current.ID) < 0 {
								return layout.Dimensions{}
							}
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return a.layoutLocateButton(gtx, v, &a.btnDetailLocate, &a.detailList, v.artistTracks, false)
							})
						}),
					)
				},
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.textTabButton(gtx, v.pal, &a.artistTabClicks[0], "热门歌曲", v.artistTab == 0, func() {
							a.artistTab = 0
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						albLabel := "专辑"
						if len(v.artistAlbums) > 0 {
							albLabel = fmt.Sprintf("专辑 (%d)", len(v.artistAlbums))
						}
						return a.textTabButton(gtx, v.pal, &a.artistTabClicks[1], albLabel, v.artistTab == 1, func() {
							a.artistTab = 1
						})
					}),
				)
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if v.artistLoading {
				return a.centerMsg(gtx, v.pal, "正在加载歌手数据...")
			}
			if v.artistTab == 1 {
				if len(v.artistAlbums) == 0 {
					return a.centerMsg(gtx, v.pal, "暂无专辑")
				}
				rows := a.albumGridRows(v, v.artistAlbums, &a.artistAlbumClicks, cols, func(al protocol.Album) {
					a.openAlbumDetail(al)
				})
				return a.layoutAutoHideList(gtx, v.pal, &a.detailList, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
					return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Bottom: unit.Dp(14)}.Layout(gtx, rows[i])
					})
				})
			}
			return a.layoutTrackTable(gtx, v, v.artistTracks, &a.detailList, &a.detailRowState, false, 0)
		}),
	)
}

func (a *App) layoutDailyView(gtx layout.Context, v frameView) layout.Dimensions {
	if v.snap.User == nil || v.snap.User.UserID == 0 {
		return a.centerLoginPrompt(gtx, v.pal, "登录后查看每日推荐歌曲")
	}
	if !v.dailyLoading {
		a.applyPendingSourceLocate(gtx, &v, &a.detailList, v.dailySongs)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.detailHeaderWithExtra(gtx, v.pal, "", 14, "每日歌曲推荐", "根据你的音乐口味生成", fmt.Sprintf("共 %d 首", len(v.dailySongs)), len(v.dailySongs) > 0, true, false, false,
				func() { a.playQueue(v.dailySongs, -1) },
				func() { a.loadDaily(false) },
				nil,
				nil,
				func(gtx layout.Context) layout.Dimensions {
					return a.layoutLocateButton(gtx, v, &a.btnDetailLocate, &a.detailList, v.dailySongs, false)
				},
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if v.dailyLoading && len(v.dailySongs) == 0 {
				return a.centerMsg(gtx, v.pal, "正在获取每日推荐...")
			}
			return a.layoutTrackTable(gtx, v, v.dailySongs, &a.detailList, &a.detailRowState, false, 0)
		}),
	)
}

func (a *App) detailHeader(gtx layout.Context, pal ThemePalette, coverURL string, radiusDp int, title, subtitle, meta string, canPlay, hasRefresh, hasDelete, artistClickable bool, onPlay, onRefresh, onDelete, onArtist func()) layout.Dimensions {
	return a.detailHeaderWithExtra(gtx, pal, coverURL, radiusDp, title, subtitle, meta, canPlay, hasRefresh, hasDelete, artistClickable, onPlay, onRefresh, onDelete, onArtist, nil)
}

func (a *App) detailHeaderWithExtra(gtx layout.Context, pal ThemePalette, coverURL string, radiusDp int, title, subtitle, meta string, canPlay, hasRefresh, hasDelete, artistClickable bool, onPlay, onRefresh, onDelete, onArtist func(), extraAction layout.Widget) layout.Dimensions {
	mobile := isMobileLayout(gtx)
	covDp := 148
	gapDp := unit.Dp(24)
	titleSp := unit.Sp(24)
	if mobile {
		covDp = 96
		gapDp = unit.Dp(14)
		titleSp = unit.Sp(19)
	}
	return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if coverURL == "" && title == "每日歌曲推荐" {
					px := gtx.Dp(unit.Dp(covDp))
					sz := image.Pt(px, px)
					gtx.Constraints = layout.Exact(sz)
					defer clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(unit.Dp(radiusDp))).Push(gtx.Ops).Pop()
					widget.Image{Src: a.covers.DailyHeroGradientOp(), Fit: widget.Cover}.Layout(gtx)
					layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(26), fmt.Sprintf("%02d", time.Now().Day()))
						lbl.Font.Weight = font.Bold
						lbl.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 245}
						return lbl.Layout(gtx)
					})
					return layout.Dimensions{Size: sz}
				}
				return a.coverBox(gtx, pal, coverURL, covDp, radiusDp, 360)
			}),
			layout.Rigid(layout.Spacer{Width: gapDp}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, titleSp, title)
						lbl.Font.Weight = font.Bold
						lbl.Color = pal.Text
						lbl.MaxLines = 2
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if subtitle == "" {
							return layout.Dimensions{}
						}
						if artistClickable && onArtist != nil {
							if a.btnDetailArtist.Clicked(gtx) {
								onArtist()
							}
							return a.btnDetailArtist.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(14), subtitle)
								lbl.Color = pal.Accent
								lbl.Font.Weight = font.Medium
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							})
						}
						lbl := material.Label(a.th, unit.Sp(14), subtitle)
						lbl.Color = pal.Text
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(12), meta)
						lbl.Color = pal.Muted
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						var actionWidgets []layout.Widget
						if canPlay && onPlay != nil {
							actionWidgets = append(actionWidgets, func(gtx layout.Context) layout.Dimensions {
								return a.pillIconButton(gtx, pal, &a.btnDetailPlayAll, a.icons.Play, "播放", true, onPlay)
							})
						}
						if hasRefresh && onRefresh != nil {
							actionWidgets = append(actionWidgets, func(gtx layout.Context) layout.Dimensions {
								return a.pillIconButton(gtx, pal, &a.btnDetailRefresh, a.icons.Refresh, "刷新", false, onRefresh)
							})
						}
						if hasDelete && onDelete != nil {
							actionWidgets = append(actionWidgets, func(gtx layout.Context) layout.Dimensions {
								return a.pillIconButton(gtx, pal, &a.btnDetailDeletePl, a.icons.Clear, "删除歌单", false, onDelete)
							})
						}
						if extraAction != nil {
							actionWidgets = append(actionWidgets, extraAction)
						}
						return a.layoutWrappedRow(gtx, unit.Dp(8), unit.Dp(6), len(actionWidgets), func(gtx layout.Context, i int) layout.Dimensions {
							return actionWidgets[i](gtx)
						})
					}),
				)
			}),
		)
	})
}

func (a *App) layoutSearchView(gtx layout.Context, v frameView) layout.Dimensions {
	tabs := [4]struct {
		label string
		typ   int
	}{
		{"单曲", 1},
		{"歌单", 1000},
		{"专辑", 10},
		{"歌手", 100},
	}
	cols := gridColumnCount(gtx)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
				hdr := "搜索结果"
				if v.searchQuery != "" {
					hdr = fmt.Sprintf("搜索 “%s”", v.searchQuery)
				}
				lbl := material.Label(a.th, unit.Sp(22), hdr)
				lbl.Font.Weight = font.Bold
				lbl.Color = v.pal.Text
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
				var items []layout.FlexChild
				for i, t := range tabs {
					idx := i
					tab := t
					items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if idx > 0 {
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return a.textTabButton(gtx, v.pal, &a.searchTabClicks[idx], tab.label, v.searchType == tab.typ, func() {
									q := v.searchQuery
									if q == "" {
										q = strings.TrimSpace(a.searchEditor.Text())
									}
									a.mu.Lock()
									a.searchType = tab.typ
									a.mu.Unlock()
									if q != "" {
										a.runSearchWithQuery(q, tab.typ)
									}
								})
							})
						}
						return a.textTabButton(gtx, v.pal, &a.searchTabClicks[idx], tab.label, v.searchType == tab.typ, func() {
							q := v.searchQuery
							if q == "" {
								q = strings.TrimSpace(a.searchEditor.Text())
							}
							a.mu.Lock()
							a.searchType = tab.typ
							a.mu.Unlock()
							if q != "" {
								a.runSearchWithQuery(q, tab.typ)
							}
						})
					}))
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, items...)
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if v.searchLoading {
				return a.centerMsg(gtx, v.pal, "正在搜索...")
			}
			switch v.searchType {
			case 1000:
				if len(v.searchPlaylists) == 0 {
					return a.centerMsg(gtx, v.pal, "无匹配歌单")
				}
				rows := a.playlistGridRows(v, v.searchPlaylists, &a.searchCardClicks, cols, false, nil, func(pl protocol.Playlist) {
					a.openPlaylistDetail(pl)
				})
				return a.layoutAutoHideList(gtx, v.pal, &a.searchGridList, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
					return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Bottom: unit.Dp(16)}.Layout(gtx, rows[i])
					})
				})
			case 10:
				if len(v.searchAlbums) == 0 {
					return a.centerMsg(gtx, v.pal, "无匹配专辑")
				}
				rows := a.albumGridRows(v, v.searchAlbums, &a.searchCardClicks, cols, func(al protocol.Album) {
					a.openAlbumDetail(al)
				})
				return a.layoutAutoHideList(gtx, v.pal, &a.searchGridList, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
					return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Bottom: unit.Dp(16)}.Layout(gtx, rows[i])
					})
				})
			case 100:
				if len(v.searchArtists) == 0 {
					return a.centerMsg(gtx, v.pal, "无匹配歌手")
				}
				rows := a.artistGridRows(v, v.searchArtists, &a.searchCardClicks, cols, func(ar protocol.Artist) {
					a.openArtistDetail(ar)
				})
				return a.layoutAutoHideList(gtx, v.pal, &a.searchGridList, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
					return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Bottom: unit.Dp(16)}.Layout(gtx, rows[i])
					})
				})
			default:
				if len(v.searchSongs) == 0 {
					return a.centerMsg(gtx, v.pal, "输入关键词回车搜索")
				}
				return a.layoutTrackTable(gtx, v, v.searchSongs, &a.searchTrackList, &a.searchRowState, false, 0)
			}
		}),
	)
}

func accentHexForDisplay(p AccentPreset, dark bool) string {
	c := p.Light
	if dark {
		c = p.Dark
	}
	return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
}

func (a *App) layoutSettingsView(gtx layout.Context, v frameView) layout.Dimensions {
	snap := v.snap
	if len(a.qualityClicks) != len(qualityTiers) {
		a.qualityClicks = make([]widget.Clickable, len(qualityTiers))
	}
	if accNorm := config.NormalizeAccentColor(snap.AccentColor); strings.HasPrefix(accNorm, "#") && accNorm != a.lastSyncedAccentHex {
		a.lastSyncedAccentHex = accNorm
		a.accentHexEditor.SetText(accNorm)
	}
	for {
		ev, ok := a.accentHexEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isSub := ev.(widget.SubmitEvent); isSub {
			if c := config.NormalizeAccentColor(a.accentHexEditor.Text()); strings.HasPrefix(c, "#") {
				a.sendControl(protocol.ControlRequest{Action: "set_accent_color", AccentColor: &c})
			} else {
				a.setError("强调色格式需为 #RRGGBB")
			}
		}
	}

	hotkeyRows := []struct {
		action string
		label  string
		bind   config.HotkeyBinding
	}{
		{"toggle_play", "播放 / 暂停", snap.Hotkeys.TogglePlay},
		{"next_track", "下一首", snap.Hotkeys.NextTrack},
		{"prev_track", "上一首", snap.Hotkeys.PrevTrack},
		{"like_track", "喜欢", snap.Hotkeys.LikeTrack},
		{"toggle_lyric_lock", "锁定歌词", snap.Hotkeys.ToggleLyricLock},
		{"toggle_lyric", "打开 / 关闭桌面歌词", snap.Hotkeys.ToggleLyric},
	}

	weightOpts := []struct {
		w     int
		label string
	}{
		{300, "细体"},
		{400, "常规"},
		{500, "中黑"},
		{600, "半粗"},
		{700, "粗体"},
	}
	uiSizeOpts := []int{12, 13, 14, 15, 16, 17, 18}
	npSizeOpts := []float32{16, 18, 20, 22, 24, 28}
	bgOpts := [4]struct {
		id    string
		label string
	}{
		{"off", "关闭"},
		{"gradient", "打开"},
		{"blur", "模糊封面"},
		{"dynamic", "动态 (GPU 占用较高)"},
	}

	type settingsAnchor struct {
		label string
		idx   int
	}
	anchors := []settingsAnchor{
		{"常规与主题", 0},
		{"界面字体", 1},
		{"播放页歌词", 2},
		{"音质与输出", 3},
		{"桌面歌词", 6},
	}

	items := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			return a.settingsCard(gtx, v.pal, "常规与主题", func(gtx layout.Context) layout.Dimensions {
				normTheme := config.NormalizeTheme(snap.Theme)
				normAccent := config.NormalizeAccentColor(snap.AccentColor)
				showRelaunch := snap.DisableHWAccel != v.bootDisableHWAccel || v.hwAccelToggled
				genRows := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.settingsRow(gtx, v.pal, "外观", func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.segOptionButton(gtx, v.pal, &a.btnThemeSystem, "跟随系统", normTheme == "system", func() {
										a.sendControl(protocol.ControlRequest{Action: "set_theme", Theme: "system"})
									})
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.segOptionButton(gtx, v.pal, &a.btnThemeLight, "浅色", normTheme == "light", func() {
										a.sendControl(protocol.ControlRequest{Action: "set_theme", Theme: "light"})
									})
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.segOptionButton(gtx, v.pal, &a.btnThemeDark, "深色", normTheme == "dark", func() {
										a.sendControl(protocol.ControlRequest{Action: "set_theme", Theme: "dark"})
									})
								}),
							)
						})
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(14), "主题强调色")
						lbl.Color = v.pal.Text
						return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, lbl.Layout)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						totalItems := 2 + len(accentPresets)
						return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), totalItems, func(gtx layout.Context, i int) layout.Dimensions {
							if i == 0 {
								if runtime.GOOS == "android" {
									return layout.Dimensions{}
								}
								return a.segOptionButton(gtx, v.pal, &a.accentPresetClicks[0], "跟随系统", normAccent == "system", func() {
									s := "system"
									a.sendControl(protocol.ControlRequest{Action: "set_accent_color", AccentColor: &s})
								})
							}
							if i == 1 {
								return a.segOptionButton(gtx, v.pal, &a.accentPresetClicks[1], "跟随专辑 (实验性)", normAccent == "album", func() {
									s := "album"
									a.sendControl(protocol.ControlRequest{Action: "set_accent_color", AccentColor: &s})
								})
							}
							p := accentPresets[i-2]
							hex := accentHexForDisplay(p, v.pal.Dark)
							return a.colorSwatchButton(gtx, v.pal, &a.accentPresetClicks[i], p.Label, hex, normAccent == p.ID, func() {
								id := p.ID
								a.sendControl(protocol.ControlRequest{Action: "set_accent_color", AccentColor: &id})
							})
						})
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								w := gtx.Dp(unit.Dp(140))
								gtx.Constraints.Min.X = w
								gtx.Constraints.Max.X = w
								return drawBox(gtx, gtx.Dp(unit.Dp(8)), v.pal.InputBg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(7), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										ed := material.Editor(a.th, &a.accentHexEditor, "自定义 #RRGGBB")
										ed.Color = v.pal.Text
										ed.HintColor = v.pal.Muted
										ed.TextSize = unit.Sp(12)
										return ed.Layout(gtx)
									})
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, v.pal, &a.btnAccentHexApply, "应用色值", false, func() {
									if c := config.NormalizeAccentColor(a.accentHexEditor.Text()); strings.HasPrefix(c, "#") {
										a.sendControl(protocol.ControlRequest{Action: "set_accent_color", AccentColor: &c})
									} else {
										a.setError("强调色格式需为 #RRGGBB")
									}
								})
							}),
						)
					}),
				}
				if runtime.GOOS != "android" {
					genRows = append(genRows,
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							label := "硬件加速"
								if runtime.GOOS == "darwin" {
									if v.bootDisableHWAccel {
										label += "（当前 CPU）"
									} else {
										label += "（当前 Metal）"
									}
								}
								return a.settingsRow(gtx, v.pal, label, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.segOptionButton(gtx, v.pal, &a.btnHWAccelOn, "开启", !snap.DisableHWAccel, func() {
											next := false
											a.mu.Lock()
											a.hwAccelToggled = true
											a.mu.Unlock()
											a.sendControl(protocol.ControlRequest{Action: "set_hw_accel", DisableHWAccel: &next})
										})
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.segOptionButton(gtx, v.pal, &a.btnHWAccelOff, "关闭", snap.DisableHWAccel, func() {
											next := true
											a.mu.Lock()
											a.hwAccelToggled = true
											a.mu.Unlock()
											a.sendControl(protocol.ControlRequest{Action: "set_hw_accel", DisableHWAccel: &next})
										})
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if !showRelaunch {
											return layout.Dimensions{}
										}
										return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return a.pillIconButton(gtx, v.pal, &a.btnRelaunchUI, a.icons.Refresh, "重启界面", true, func() {
												a.relaunchUI()
											})
										})
									}),
								)
							})
						}),
					)
				}
				genRows = append(genRows,
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						isSys := strings.EqualFold(snap.ProxyMode, "system")
						return a.settingsRow(gtx, v.pal, "网络", func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.segOptionButton(gtx, v.pal, &a.btnProxyDirect, "直连", !isSys, func() {
										a.sendControl(protocol.ControlRequest{Action: "set_proxy_mode", ProxyMode: "direct"})
									})
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.segOptionButton(gtx, v.pal, &a.btnProxySystem, "系统代理", isSys, func() {
										a.sendControl(protocol.ControlRequest{Action: "set_proxy_mode", ProxyMode: "system"})
									})
								}),
							)
						})
					}),
				)
				if runtime.GOOS != "android" {
					genRows = append(genRows,
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.settingsRow(gtx, v.pal, "开机自启", func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.segOptionButton(gtx, v.pal, &a.btnAutoStartOff, "关闭", !snap.AutoStart, func() {
											fa := false
											a.sendControl(protocol.ControlRequest{Action: "set_auto_start", AutoStart: &fa})
										})
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.segOptionButton(gtx, v.pal, &a.btnAutoStartOn, "开启", snap.AutoStart, func() {
											tr := true
											a.sendControl(protocol.ControlRequest{Action: "set_auto_start", AutoStart: &tr})
										})
									}),
								)
							})
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.settingsRow(gtx, v.pal, "自启行为", func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.segOptionButton(gtx, v.pal, &a.btnAutoStartSilent, "静默驻留托盘", !snap.AutoStartOpenUI, func() {
											fa := false
											a.sendControl(protocol.ControlRequest{Action: "set_auto_start_open_ui", AutoStartOpenUI: &fa})
										})
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.segOptionButton(gtx, v.pal, &a.btnAutoStartOpenUI, "打开主界面", snap.AutoStartOpenUI, func() {
											tr := true
											a.sendControl(protocol.ControlRequest{Action: "set_auto_start_open_ui", AutoStartOpenUI: &tr})
										})
									}),
								)
							})
						}),
					)
				}
				if runtime.GOOS == "windows" {
					genRows = append(genRows,
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.settingsRow(gtx, v.pal, "无感提权服务", func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.segOptionButton(gtx, v.pal, &a.btnSilentAdminOn, "开启 (免 UAC)", snap.SilentAdmin, func() {
											tr := true
											a.sendControl(protocol.ControlRequest{Action: "set_silent_admin", SilentAdmin: &tr})
										})
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.segOptionButton(gtx, v.pal, &a.btnSilentAdminOff, "关闭", !snap.SilentAdmin, func() {
											fa := false
											a.sendControl(protocol.ControlRequest{Action: "set_silent_admin", SilentAdmin: &fa})
										})
									}),
								)
							})
						}),
					)
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, genRows...)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return a.settingsCard(gtx, v.pal, "界面字体", func(gtx layout.Context) layout.Dimensions {
				uiFam := strings.TrimSpace(snap.UIFontFamily)
				hasCustom := uiFam != "" && !strings.EqualFold(uiFam, "Microsoft YaHei UI")
				dispFam := "默认 (Barlow + 微软雅黑)"
				if runtime.GOOS != "windows" {
					dispFam = "默认 (Barlow + 系统字体)"
				}
				if hasCustom {
					dispFam = uiFam
				}
				curW := config.NormalizeUIFontWeight(snap.UIFontWeight)
				curSz := config.NormalizeUIFontSize(snap.UIFontSize)
				var fontRows []layout.FlexChild
				if runtime.GOOS != "android" {
					fontRows = append(fontRows,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.settingsRow(gtx, v.pal, "字体族", func(gtx layout.Context) layout.Dimensions {
								children := []layout.FlexChild{
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(13), dispFam)
										lbl.Color = v.pal.Muted
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.pillButton(gtx, v.pal, &a.btnUIFontPicker, "选择字体", false, func() {
											cur := uiFam
											if cur == "" && runtime.GOOS == "windows" {
												cur = "Microsoft YaHei UI"
											}
											a.openFontPicker(cur, "ui")
										})
									}),
								}
								if hasCustom {
									children = append(children,
										layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return a.pillButton(gtx, v.pal, &a.btnUIFontDefault, "恢复默认", false, func() {
												empty := ""
												a.sendControl(protocol.ControlRequest{Action: "set_ui_typography", UIFontFamily: &empty})
											})
										}),
									)
								}
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
							})
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					)
				}
				fontRows = append(fontRows,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.settingsRow(gtx, v.pal, "字重", func(gtx layout.Context) layout.Dimensions {
							return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), len(weightOpts), func(gtx layout.Context, i int) layout.Dimensions {
								opt := weightOpts[i]
								return a.segOptionButton(gtx, v.pal, &a.uiWeightClicks[i], opt.label, curW == opt.w, func() {
									w := opt.w
									a.sendControl(protocol.ControlRequest{Action: "set_ui_typography", UIFontWeight: &w})
								})
							})
						})
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.settingsRow(gtx, v.pal, "字号", func(gtx layout.Context) layout.Dimensions {
							return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), len(uiSizeOpts), func(gtx layout.Context, i int) layout.Dimensions {
								sz := uiSizeOpts[i]
								return a.segOptionButton(gtx, v.pal, &a.uiSizeClicks[i], fmt.Sprintf("%d", sz), curSz == sz, func() {
									vSz := sz
									a.sendControl(protocol.ControlRequest{Action: "set_ui_typography", UIFontSize: &vSz})
								})
							})
						})
					}),
				)
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, fontRows...)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return a.settingsCard(gtx, v.pal, "播放页歌词", func(gtx layout.Context) layout.Dimensions {
				bgMode := config.NormalizeLyricsBackground(snap.LyricsBackground)
				bgLabel := "模糊封面"
				for _, bo := range bgOpts {
					if bo.id == bgMode {
						bgLabel = bo.label
						break
					}
				}
				npFam := strings.TrimSpace(snap.NPLyricFontFamily)
				hasCustomNP := npFam != "" && !strings.EqualFold(npFam, "Microsoft YaHei UI")
				dispNP := "默认 (Barlow + 微软雅黑)"
				if runtime.GOOS != "windows" {
					dispNP = "默认 (Barlow + 系统字体)"
				}
				if hasCustomNP {
					dispNP = npFam
				}
				npW := config.NormalizeNPLyricFontWeight(snap.NPLyricFontWeight)
				npSz := config.NormalizeNPLyricFontSize(snap.NPLyricFontSize)

				children := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.settingsRow(gtx, v.pal, "歌词背景", func(gtx layout.Context) layout.Dimensions {
							ic := a.icons.ExpandMore
							if a.npBgDropdownOpen {
								ic = a.icons.ExpandLess
							}
							return a.pillIconButton(gtx, v.pal, &a.btnNpBgToggle, ic, bgLabel, a.npBgDropdownOpen, func() {
								a.npBgDropdownOpen = !a.npBgDropdownOpen
							})
						})
					}),
				}
				if a.npBgDropdownOpen {
					children = append(children,
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return drawBox(gtx, gtx.Dp(unit.Dp(10)), v.pal.InputBg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									rows := make([]layout.FlexChild, 0, len(bgOpts))
									for i, bo := range bgOpts {
										idx := i
										opt := bo
										sel := opt.id == bgMode
										rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											clk := &a.npBgMenuClicks[idx]
											if clk.Clicked(gtx) {
												a.npBgDropdownOpen = false
												a.npBgDropdownAnim = 0
												modeVal := opt.id
												a.sendControl(protocol.ControlRequest{Action: "set_np_lyric_style", LyricsBackground: &modeVal})
											}
											return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												hover, _ := a.animState(clk)
												bg := scaleColorAlpha(v.pal.CardHover, hover)
												fg := v.pal.Text
												if sel {
													bg = v.pal.AccentSoft
													fg = v.pal.Accent
												}
												return drawBox(gtx, gtx.Dp(unit.Dp(7)), bg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
													return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
														lbl := material.Label(a.th, unit.Sp(13), opt.label)
														lbl.Color = fg
														if sel {
															lbl.Font.Weight = font.SemiBold
														}
														return lbl.Layout(gtx)
													})
												})
											})
										}))
									}
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
								})
							})
						}),
					)
				}
				if runtime.GOOS != "android" {
					children = append(children,
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.settingsRow(gtx, v.pal, "歌词字体", func(gtx layout.Context) layout.Dimensions {
								row := []layout.FlexChild{
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(13), dispNP)
										lbl.Color = v.pal.Muted
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.pillButton(gtx, v.pal, &a.btnNpLyricFontPicker, "选择字体", false, func() {
											cur := npFam
											if cur == "" && runtime.GOOS == "windows" {
												cur = "Microsoft YaHei UI"
											}
											a.openFontPicker(cur, "np_lyric")
										})
									}),
								}
								if hasCustomNP {
									row = append(row,
										layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return a.pillButton(gtx, v.pal, &a.btnNpLyricFontDefault, "恢复默认", false, func() {
												empty := ""
												a.sendControl(protocol.ControlRequest{Action: "set_np_lyric_style", NPLyricFontFamily: &empty})
											})
										}),
									)
								}
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, row...)
							})
						}),
					)
				}
				children = append(children,
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.settingsRow(gtx, v.pal, "歌词字重", func(gtx layout.Context) layout.Dimensions {
							return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), len(weightOpts), func(gtx layout.Context, i int) layout.Dimensions {
								opt := weightOpts[i]
								return a.segOptionButton(gtx, v.pal, &a.npLyricWeightClicks[i], opt.label, npW == opt.w, func() {
									w := opt.w
									a.sendControl(protocol.ControlRequest{Action: "set_np_lyric_style", NPLyricFontWeight: &w})
								})
							})
						})
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.settingsRow(gtx, v.pal, fmt.Sprintf("歌词字号 (%d sp)", int(npSz)), func(gtx layout.Context) layout.Dimensions {
							return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), len(npSizeOpts)+2, func(gtx layout.Context, i int) layout.Dimensions {
								if i == 0 {
									return a.segOptionButton(gtx, v.pal, &a.btnNpLyricSizeMinus, "-", false, func() {
										next := config.NormalizeNPLyricFontSize(npSz - 1)
										a.sendControl(protocol.ControlRequest{Action: "set_np_lyric_style", NPLyricFontSize: &next})
									})
								}
								if i <= len(npSizeOpts) {
									sz := npSizeOpts[i-1]
									return a.segOptionButton(gtx, v.pal, &a.npLyricSizeClicks[i-1], fmt.Sprintf("%d", int(sz)), math.Abs(float64(npSz-sz)) < 0.2, func() {
										vSz := sz
										a.sendControl(protocol.ControlRequest{Action: "set_np_lyric_style", NPLyricFontSize: &vSz})
									})
								}
								return a.segOptionButton(gtx, v.pal, &a.btnNpLyricSizePlus, "+", false, func() {
									next := config.NormalizeNPLyricFontSize(npSz + 1)
									a.sendControl(protocol.ControlRequest{Action: "set_np_lyric_style", NPLyricFontSize: &next})
								})
							})
						})
					}),
				)
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return a.settingsCard(gtx, v.pal, "音质", func(gtx layout.Context) layout.Dimensions {
				return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), len(qualityTiers), func(gtx layout.Context, i int) layout.Dimensions {
					q := qualityTiers[i]
					return a.segOptionButton(gtx, v.pal, &a.qualityClicks[i], q.name, strings.EqualFold(snap.Quality, q.id), func() {
						a.sendControl(protocol.ControlRequest{Action: "quality", Quality: q.id})
					})
				})
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return a.layoutAudioSettingsCard(gtx, v)
		},
		func(gtx layout.Context) layout.Dimensions {
			return a.layoutCacheSettingsCard(gtx, v)
		},
		func(gtx layout.Context) layout.Dimensions {
			return a.layoutDesktopLyricSettingsCard(gtx, v)
		},
	}
	if runtime.GOOS != "android" {
		anchors = append(anchors, settingsAnchor{"快捷键", len(items)})
		items = append(items, func(gtx layout.Context) layout.Dimensions {
			return a.settingsCardWithHeaderExtra(gtx, v.pal, "快捷键", func(gtx layout.Context) layout.Dimensions {
				if runtime.GOOS != "windows" {
					bg := color.NRGBA{R: v.pal.Accent.R, G: v.pal.Accent.G, B: v.pal.Accent.B, A: 28}
					return drawBox(gtx, gtx.Dp(unit.Dp(12)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(11), "X11 / Wayland Portal")
							lbl.Font.Weight = font.SemiBold
							lbl.Color = v.pal.Accent
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						})
					})
				}
				if snap.IsAdmin && snap.SilentAdmin {
					bg := color.NRGBA{R: v.pal.Success.R, G: v.pal.Success.G, B: v.pal.Success.B, A: 36}
					return drawBox(gtx, gtx.Dp(unit.Dp(12)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(11), "已提权 · 无感服务")
							lbl.Font.Weight = font.SemiBold
							lbl.Color = v.pal.Success
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						})
					})
				}
				if snap.IsAdmin {
					bg := color.NRGBA{R: v.pal.Success.R, G: v.pal.Success.G, B: v.pal.Success.B, A: 36}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return drawBox(gtx, gtx.Dp(unit.Dp(12)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(11), "已提权")
									lbl.Font.Weight = font.SemiBold
									lbl.Color = v.pal.Success
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillButton(gtx, v.pal, &a.btnHotkeyElevate, "保存为无感服务", false, func() {
								tr := true
								a.sendControl(protocol.ControlRequest{Action: "set_silent_admin", SilentAdmin: &tr})
							})
						}),
					)
				}
				return a.pillButton(gtx, v.pal, &a.btnHotkeyElevate, "未提权 · 点击开启无感提权", false, func() {
					tr := true
					a.sendControl(protocol.ControlRequest{Action: "set_silent_admin", SilentAdmin: &tr})
				})
			}, func(gtx layout.Context) layout.Dimensions {
				var rows []layout.FlexChild
				for i, row := range hotkeyRows {
					idx := i
					r := row
					if idx > 0 {
						rows = append(rows, layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout))
					}
					rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.settingsRow(gtx, v.pal, r.label, func(gtx layout.Context) layout.Dimensions {
							recording := v.recordingAction == r.action
							label := r.bind.Label
							if label == "" {
								label = "未设置"
							}
							if recording {
								label = "按下快捷键..."
							}
							return a.pillButton(gtx, v.pal, &a.hotkeyClicks[idx], label, recording, func() {
								if a.recordingAction == r.action {
									a.setRecordingAction("")
								} else {
									a.setRecordingAction(r.action)
									gtx.Execute(key.FocusCmd{Tag: nil})
								}
							})
						})
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		})
	}
	anchors = append(anchors, settingsAnchor{"版本与更新", len(items)})
	items = append(items, func(gtx layout.Context) layout.Dimensions {
		return a.layoutUpdateSettingsCard(gtx, v)
	})

	pos := a.settingsList.List.Position
	if a.settingsJumpFrames == 0 && (pos.First != a.settingsLastFirst || pos.Offset != a.settingsLastOffset) {
		resolved := 0
		for i, anc := range anchors {
			if anc.idx <= pos.First {
				resolved = i
			}
		}
		a.settingsActiveAnchor = resolved
		a.settingsLastFirst = pos.First
		a.settingsLastOffset = pos.Offset
	}
	if a.settingsActiveAnchor < 0 || a.settingsActiveAnchor >= len(anchors) {
		a.settingsActiveAnchor = 0
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centerConstrainedX(gtx, unit.Dp(780), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline, Spacing: layout.SpaceBetween}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(24), "设置")
								lbl.Font.Weight = font.Bold
								lbl.Color = v.pal.Text
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.drawBrandBadge(gtx, unit.Dp(18))
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(12), "MusicFox v"+config.AppVersion)
										lbl.Color = v.pal.Muted
										return lbl.Layout(gtx)
									}),
								)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.layoutWrappedRow(gtx, unit.Dp(4), unit.Dp(4), len(anchors), func(gtx layout.Context, i int) layout.Dimensions {
							anc := anchors[i]
							active := a.settingsActiveAnchor == i
							return a.textTabButton(gtx, v.pal, &a.settingsAnchorClicks[i], anc.label, active, func() {
								a.settingsList.List.Position = layout.Position{First: anc.idx, Offset: 0}
								a.settingsActiveAnchor = i
								a.settingsJumpFrames = 3
							})
						})
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						paint.FillShape(gtx.Ops, v.pal.Border, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, 1)}.Op())
						return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
				)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			dims := a.layoutAutoHideList(gtx, v.pal, &a.settingsList, len(items), func(gtx layout.Context, i int) layout.Dimensions {
				return centerConstrainedX(gtx, unit.Dp(780), func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Bottom: unit.Dp(14)}.Layout(gtx, items[i])
				})
			})
			if a.settingsJumpFrames > 0 {
				a.settingsJumpFrames--
				a.settingsLastFirst = a.settingsList.List.Position.First
				a.settingsLastOffset = a.settingsList.List.Position.Offset
			}
			return dims
		}),
	)
}

func (a *App) layoutUpdateSettingsCard(gtx layout.Context, v frameView) layout.Dimensions {
	isPortable := config.IsPortableMode()
	channelLabel := "安装版"
	applyLabel := "立即安装并重启"
	if isPortable {
		channelLabel = "便携版"
		applyLabel = "立即替换并重启"
	} else {
		dlLower := strings.ToLower(v.updateDownloadedPath)
		if strings.HasSuffix(dlLower, ".apk") || strings.HasSuffix(dlLower, ".deb") {
			applyLabel = "打开安装包"
		}
	}
	if v.updateApplying {
		applyLabel = "正在应用..."
	}

	return a.settingsCard(gtx, v.pal, "版本与更新", func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.settingsRow(gtx, v.pal, fmt.Sprintf("当前版本: v%s (%s)", config.AppVersion, channelLabel), func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							btnText := "检查更新"
							if v.updateChecking {
								btnText = "检查中..."
							}
							return a.pillIconButton(gtx, v.pal, &a.btnUpdateCheck, a.icons.Refresh, btnText, false, func() {
								if !v.updateChecking {
									a.checkForUpdates()
								}
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillButton(gtx, v.pal, &a.btnUpdateReleases, "打开 Release", false, func() {
								go func() {
									_ = platformOpenURL(updater.ReleasesPageURL)
								}()
							})
						}),
					)
				})
			}),
		}

		if v.updateStatus != "" {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(a.th, unit.Sp(12), v.updateStatus)
					lbl.Color = v.pal.Muted
					return lbl.Layout(gtx)
				}),
			)
		}
		if v.updateErr != "" {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(a.th, unit.Sp(12), v.updateErr)
					lbl.Color = v.pal.Danger
					return lbl.Layout(gtx)
				}),
			)
		}

		if v.updateAvailable && v.updateRelease != nil {
			rel := *v.updateRelease
			sizeTxt := ""
			if rel.AssetSize > 0 {
				sizeTxt = " · " + formatCacheBytes(rel.AssetSize)
			}
			headerTxt := fmt.Sprintf("发现新版本 %s", rel.TagName)
			if rel.AssetName != "" {
				headerTxt += fmt.Sprintf(" (%s%s)", rel.AssetName, sizeTxt)
			}
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return drawBox(gtx, gtx.Dp(unit.Dp(10)), v.pal.InputBg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(10), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							boxChildren := []layout.FlexChild{
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(13), headerTxt)
									lbl.Font.Weight = font.SemiBold
									lbl.Color = v.pal.Accent
									return lbl.Layout(gtx)
								}),
							}
							if body := truncateReleaseBody(rel.Body); body != "" {
								boxChildren = append(boxChildren,
									layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(12), body)
										lbl.Color = v.pal.Muted
										lbl.MaxLines = 6
										return lbl.Layout(gtx)
									}),
								)
							}
							boxChildren = append(boxChildren, layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout))
							switch {
							case v.updateDownloading:
								pct := v.updateProgress.Percent
								if pct < 0 {
									pct = 0
								} else if pct > 100 {
									pct = 100
								}
								via := v.updateProgress.ViaProxy
								if via == "" {
									via = "直连"
								}
								progTxt := fmt.Sprintf("%.1f%% (%s / %s · %s)", pct, formatCacheBytes(v.updateProgress.Downloaded), formatCacheBytes(v.updateProgress.Total), via)
								boxChildren = append(boxChildren,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										barH := gtx.Dp(unit.Dp(6))
										barW := gtx.Constraints.Max.X
										sz := image.Pt(barW, barH)
										fillRoundRect(gtx.Ops, sz, barH/2, v.pal.Border)
										fillW := int(float32(barW) * (pct / 100))
										if fillW > 0 {
											fillRoundRect(gtx.Ops, image.Pt(fillW, barH), barH/2, v.pal.Accent)
										}
										return layout.Dimensions{Size: sz}
									}),
									layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												lbl := material.Label(a.th, unit.Sp(12), progTxt)
												lbl.Color = v.pal.Muted
												return lbl.Layout(gtx)
											}),
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												return a.pillButton(gtx, v.pal, &a.btnUpdateCancel, "取消", false, func() {
													a.cancelUpdateDownload()
												})
											}),
										)
									}),
								)
							case v.updateDownloadedPath != "":
								boxChildren = append(boxChildren,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.pillButton(gtx, v.pal, &a.btnUpdateApply, applyLabel, true, func() {
											a.applyDownloadedUpdate()
										})
									}),
								)
							case rel.AssetURL != "":
								boxChildren = append(boxChildren,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.pillButton(gtx, v.pal, &a.btnUpdateDownload, "下载更新", true, func() {
											a.startUpdateDownload()
										})
									}),
								)
							}
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, boxChildren...)
						})
					})
				}),
			)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func truncateReleaseBody(body string) string {
	lines := strings.Split(strings.TrimSpace(body), "\n")
	var kept []string
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		kept = append(kept, ln)
		if len(kept) >= 6 {
			break
		}
	}
	out := strings.Join(kept, "\n")
	if len([]rune(out)) > 280 {
		r := []rune(out)
		out = string(r[:280]) + "..."
	}
	return out
}

func (a *App) settingsRow(gtx layout.Context, pal ThemePalette, label string, right layout.Widget) layout.Dimensions {
	if isMobileLayout(gtx) {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(a.th, unit.Sp(14), label)
				lbl.Color = pal.Text
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(right),
		)
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(14), label)
			lbl.Color = pal.Text
			return lbl.Layout(gtx)
		}),
		layout.Rigid(right),
	)
}

func (a *App) settingsCard(gtx layout.Context, pal ThemePalette, title string, content layout.Widget) layout.Dimensions {
	return a.settingsCardWithHeaderExtra(gtx, pal, title, nil, content)
}

func cleanAudioDeviceName(name string) string {
	s := strings.TrimSpace(name)
	if strings.HasPrefix(strings.ToUpper(s), "WASAPI:") {
		s = strings.TrimSpace(s[len("WASAPI:"):])
	}
	if s == "" {
		return "系统默认输出设备"
	}
	return s
}

func (a *App) layoutAudioSettingsCard(gtx layout.Context, v frameView) layout.Dimensions {
	snap := v.snap
	devs := v.audioDevices
	if len(devs) == 0 {
		devs = []protocol.AudioDevice{{ID: "default", Name: "系统默认输出设备", IsDefault: true}}
	}
	activeID := strings.TrimSpace(snap.AudioDeviceID)
	if activeID == "" {
		activeID = "default"
	}
	activeName := "系统默认输出设备"
	for _, d := range devs {
		if d.ID == activeID {
			activeName = cleanAudioDeviceName(d.Name)
			break
		}
	}
	if len(a.audioDeviceClicks) != len(devs) {
		a.audioDeviceClicks = make([]widget.Clickable, len(devs))
	}

	return a.settingsCardWithHeaderExtra(gtx, v.pal, "声音与输出", func(gtx layout.Context) layout.Dimensions {
		if runtime.GOOS == "android" {
			return layout.Dimensions{}
		}
		return a.iconComponentButton(gtx, &a.btnAudioRefresh, a.icons.Refresh, unit.Dp(17), v.pal.Muted, v.pal.Text, v.pal.Accent, v.pal.CardHover, false, false, func() {
			a.refreshAudioStatus()
		})
	}, func(gtx layout.Context) layout.Dimensions {
		var children []layout.FlexChild
		if runtime.GOOS != "android" {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.settingsRow(gtx, v.pal, "输出设备", func(gtx layout.Context) layout.Dimensions {
					ic := a.icons.ExpandMore
					if v.audioDeviceDropdownOpen {
						ic = a.icons.ExpandLess
					}
					maxW := gtx.Dp(unit.Dp(340))
					if gtx.Constraints.Max.X > maxW {
						gtx.Constraints.Max.X = maxW
					}
					return a.pillIconButton(gtx, v.pal, &a.btnAudioDeviceToggle, ic, activeName, v.audioDeviceDropdownOpen, func() {
						a.audioDeviceDropdownOpen = !a.audioDeviceDropdownOpen
						if a.audioDeviceDropdownOpen {
							a.refreshAudioStatus()
						}
					})
				})
			}))

			if v.audioDeviceDropdownOpen {
				children = append(children,
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return drawBox(gtx, gtx.Dp(unit.Dp(10)), v.pal.InputBg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								rows := make([]layout.FlexChild, 0, len(devs))
								for i, dev := range devs {
									idx := i
									d := dev
									sel := d.ID == activeID
									dispName := cleanAudioDeviceName(d.Name)
									rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										clk := &a.audioDeviceClicks[idx]
										if clk.Clicked(gtx) {
											a.audioDeviceDropdownOpen = false
											a.sendControl(protocol.ControlRequest{
												Action:        "set_audio_device",
												AudioDeviceID: d.ID,
											})
										}
										return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											hover, _ := a.animState(clk)
											return a.withSpringScale(gtx, clk, 0.01, 0.03, func(gtx layout.Context) layout.Dimensions {
												bg := scaleColorAlpha(v.pal.CardHover, hover)
												fg := v.pal.Text
												if sel {
													bg = v.pal.AccentSoft
													fg = v.pal.Accent
												}
												return drawBox(gtx, gtx.Dp(unit.Dp(7)), bg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
													return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
														lbl := material.Label(a.th, unit.Sp(13), dispName)
														lbl.Color = fg
														if sel {
															lbl.Font.Weight = font.SemiBold
														}
														lbl.MaxLines = 1
														return lbl.Layout(gtx)
													})
												})
											})
										})
									}))
								}
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
							})
						})
					}),
				)
			}

			sysPct := snap.SystemVolumePercent
			sysKnown := sysPct >= 0
			if sysPct > 100 {
				sysPct = 100
			}
			volText := "获取中..."
			volWarn := false
			if sysKnown {
				volText = fmt.Sprintf("%d%%", sysPct)
				if snap.SystemMuted {
					volText = fmt.Sprintf("%d%% · 已静音", sysPct)
				}
				volWarn = snap.SystemMuted || sysPct < 30
			}

			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.settingsRow(gtx, v.pal, "系统音量", func(gtx layout.Context) layout.Dimensions {
						volChildren := []layout.FlexChild{
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(13), volText)
								lbl.Font.Weight = font.SemiBold
								lbl.Color = v.pal.Text
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							}),
						}
						if sysKnown && volWarn {
							volChildren = append(volChildren,
								layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(12), "(低于30%可能影响收听体验)")
									lbl.Color = v.pal.Warning
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
							)
						}
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, volChildren...)
					})
				}),
			)
		}

		spatialStatus := "未开启"
		spatialCol := v.pal.Muted
		if snap.SpatialAudioActive {
			spatialStatus = "已开启"
			spatialCol = v.pal.Success
		}

		if runtime.GOOS == "windows" {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.settingsRow(gtx, v.pal, "系统空间音效", func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(13), spatialStatus)
								lbl.Color = spatialCol
								lbl.Font.Weight = font.Medium
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, v.pal, &a.btnSpatialAudioInfo, "空间音效设置", false, func() {
									a.sendControl(protocol.ControlRequest{Action: "open_sound_settings", Mode: "spatial"})
								})
							}),
						)
					})
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.settingsRow(gtx, v.pal, "系统音频增强", func(gtx layout.Context) layout.Dimensions {
						return a.layoutWrappedRow(gtx, unit.Dp(8), unit.Dp(6), 3, func(gtx layout.Context, idx int) layout.Dimensions {
							switch idx {
							case 0:
								return a.segOptionButton(gtx, v.pal, &a.btnAudioEnhOn, "开启", snap.AudioEnhancements, func() {
									next := true
									a.sendControl(protocol.ControlRequest{Action: "set_audio_enhancements", AudioEnhancements: &next})
								})
							case 1:
								return a.segOptionButton(gtx, v.pal, &a.btnAudioEnhOff, "关闭", !snap.AudioEnhancements, func() {
									next := false
									a.sendControl(protocol.ControlRequest{Action: "set_audio_enhancements", AudioEnhancements: &next})
								})
							default:
								return a.pillButton(gtx, v.pal, &a.btnAudioEnhInfo, "音频增强设置", false, func() {
									a.sendControl(protocol.ControlRequest{Action: "open_sound_settings", Mode: "properties"})
								})
							}
						})
					})
				}),
			)
		}

		if len(children) > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout))
		}
		engMode := config.NormalizeAudioEngine(snap.AudioEngine)
		autoLabel := "自动"
		if snap.ActiveAudioBackend == "bass" && engMode == "auto" {
			autoLabel = "自动 (BASS)"
		} else if snap.ActiveAudioBackend == "legacy" && engMode == "auto" {
			autoLabel = "自动 (传统)"
		}
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.settingsRow(gtx, v.pal, "音频引擎", func(gtx layout.Context) layout.Dimensions {
					return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), 3, func(gtx layout.Context, idx int) layout.Dimensions {
						switch idx {
						case 0:
							return a.segOptionButton(gtx, v.pal, &a.btnAudioEngineAuto, autoLabel, engMode == "auto", func() {
								a.sendControl(protocol.ControlRequest{Action: "set_audio_engine", AudioEngine: "auto"})
							})
						case 1:
							return a.segOptionButton(gtx, v.pal, &a.btnAudioEngineBass, "BASS", engMode == "bass", func() {
								a.sendControl(protocol.ControlRequest{Action: "set_audio_engine", AudioEngine: "bass"})
							})
						default:
							return a.segOptionButton(gtx, v.pal, &a.btnAudioEngineLegacy, "传统引擎", engMode == "legacy", func() {
								a.sendControl(protocol.ControlRequest{Action: "set_audio_engine", AudioEngine: "legacy"})
							})
						}
					})
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.settingsRow(gtx, v.pal, "响度均衡", func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.segOptionButton(gtx, v.pal, &a.btnLoudnessNormOn, "开启", snap.LoudnessNorm, func() {
								next := true
								a.sendControl(protocol.ControlRequest{Action: "set_loudness_norm", LoudnessNorm: &next})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.segOptionButton(gtx, v.pal, &a.btnLoudnessNormOff, "关闭", !snap.LoudnessNorm, func() {
								next := false
								a.sendControl(protocol.ControlRequest{Action: "set_loudness_norm", LoudnessNorm: &next})
							})
						}),
					)
				})
			}),
		)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (a *App) settingsCardWithHeaderExtra(gtx layout.Context, pal ThemePalette, title string, extra layout.Widget, content layout.Widget) layout.Dimensions {
	return drawBox(gtx, gtx.Dp(unit.Dp(12)), pal.Card, pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(16), Bottom: unit.Dp(16), Left: unit.Dp(20), Right: unit.Dp(20)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(15), title)
								lbl.Font.Weight = font.Bold
								lbl.Color = pal.Text
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if extra == nil {
									return layout.Dimensions{}
								}
								return extra(gtx)
							}),
						)
					})
				}),
				layout.Rigid(content),
			)
		})
	})
}

func (a *App) layoutQueueDrawer(gtx layout.Context, v frameView) layout.Dimensions {
	if isMobileLayout(gtx) {
		return a.layoutMobileQueueSheet(gtx, v)
	}
	e := easeOutQuart(v.queueAnim)
	if e <= 0.001 {
		a.lastQueueOpen = false
		return layout.Dimensions{}
	}
	inNP := v.npAnim > 0.5
	pal := v.pal
	panelBg := pal.Bg
	borderCol := pal.Border
	cardBg := pal.Card
	bottomInset := unit.Dp(68)
	if inNP {
		pal = darkPalette()
		bgMode := config.NormalizeLyricsBackground(v.snap.LyricsBackground)
		if bgMode == "off" {
			panelBg = color.NRGBA{R: 28, G: 29, B: 34, A: 244}
		} else {
			var curURL string
			if v.snap.Current != nil {
				curURL = v.snap.Current.PicURL
			}
			hero := a.covers.GetHero(curURL)
			tinted := lerpNRGBA(color.NRGBA{R: 22, G: 23, B: 28, A: 240}, hero.Palette[0], 0.24)
			tinted.A = 236
			panelBg = tinted
		}
		borderCol = color.NRGBA{R: 255, G: 255, B: 255, A: 24}
		cardBg = color.NRGBA{R: 255, G: 255, B: 255, A: 20}
		bottomInset = 0
	}

	isShuffle := v.snap.PlayMode == "shuffle"
	if !isShuffle {
		a.queueShowOrig = false
	}
	uq := computeUpcomingQueue(v.snap, v.queueShowOrig)
	showingOrig := uq.showingOrig
	displayList := uq.displayList
	upcoming := uq.upcoming
	upcomingIndices := uq.upcomingIndices
	curPos := uq.curPos
	curID := uq.curID
	justOpened := v.queueOpen && !a.lastQueueOpen
	a.lastQueueOpen = v.queueOpen

	return layout.Inset{Bottom: bottomInset}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if v.queueOpen && a.btnQueueScrim.Clicked(gtx) {
					a.queueOpen = false
				}
				return a.withPointerBlocker(gtx, &a.queueScrimBlockTag, func(gtx layout.Context) layout.Dimensions {
					return a.btnQueueScrim.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						sz := gtx.Constraints.Max
						baseScrim := 68.0
						if inNP {
							baseScrim = 92.0
						}
						scrimA := uint8(math.Round(baseScrim * float64(e)))
						paint.FillShape(gtx.Ops, color.NRGBA{R: 0, G: 0, B: 0, A: scrimA}, clip.Rect{Max: sz}.Op())
						return layout.Dimensions{Size: sz}
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				w := gtx.Dp(unit.Dp(360))
				xOff := int(math.Round(float64(1-e) * float64(w)))
				tStack := op.Offset(image.Pt(xOff, 0)).Push(gtx.Ops)
				defer tStack.Pop()

				gtx.Constraints.Min = image.Pt(w, gtx.Constraints.Max.Y)
				gtx.Constraints.Max = image.Pt(w, gtx.Constraints.Max.Y)
				paint.FillShape(gtx.Ops, panelBg, clip.Rect{Max: gtx.Constraints.Max}.Op())
				paint.FillShape(gtx.Ops, borderCol, clip.Rect{Max: image.Pt(1, gtx.Constraints.Max.Y)}.Op())
				a.blockPointerArea(gtx, gtx.Constraints.Max, &a.queueDrawerBlockTag)

				return layout.Inset{Top: unit.Dp(18), Bottom: unit.Dp(12), Left: unit.Dp(18), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(17), "正在播放")
									lbl.Font.Weight = font.Bold
									lbl.Color = pal.Text
									return lbl.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											if len(v.snap.Queue) == 0 && len(v.snap.OrigQueue) == 0 {
												return layout.Dimensions{}
											}
											return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												if a.btnQueueClear.Clicked(gtx) {
													a.sendControl(protocol.ControlRequest{Action: "clear_queue"})
												}
												return a.btnQueueClear.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													hover, _ := a.animState(&a.btnQueueClear)
													bg := scaleColorAlpha(pal.CardHover, hover)
													if inNP {
														bg = scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 26}, hover)
													}
													return drawBox(gtx, gtx.Dp(unit.Dp(6)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
														return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
															lbl := material.Label(a.th, unit.Sp(12), "清空")
															lbl.Color = lerpNRGBA(scaleColorAlpha(pal.Text, 0.65), pal.Text, hover)
															lbl.MaxLines = 1
															return lbl.Layout(gtx)
														})
													})
												})
											})
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return a.iconComponentButton(gtx, &a.btnQueueClose, a.icons.Clear, unit.Dp(20), pal.Muted, pal.Text, pal.Text, pal.CardHover, false, false, func() {
												a.queueOpen = false
											})
										}),
									)
								}),
							)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if v.snap.Current == nil {
								return layout.Dimensions{}
							}
							cur := *v.snap.Current
							return layout.Inset{Top: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return drawBox(gtx, gtx.Dp(unit.Dp(10)), cardBg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												return a.coverBox(gtx, pal, cur.PicURL, 44, 7, 96)
											}),
											layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
											layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
												return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														lbl := material.Label(a.th, unit.Sp(14), cur.Name)
														lbl.Font.Weight = font.SemiBold
														lbl.Color = pal.Text
														lbl.MaxLines = 1
														return lbl.Layout(gtx)
													}),
													layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														lbl := material.Label(a.th, unit.Sp(12), cur.Artist)
														lbl.Color = pal.Muted
														lbl.MaxLines = 1
														return lbl.Layout(gtx)
													}),
												)
											}),
										)
									})
								})
							})
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(a.th, unit.Sp(17), "即将播放")
											lbl.Font.Weight = font.Bold
											lbl.Color = pal.Text
											return lbl.Layout(gtx)
										}),
										layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(a.th, unit.Sp(12), fmt.Sprintf("%d首", len(upcoming)))
											lbl.Color = pal.Muted
											return lbl.Layout(gtx)
										}),
									)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if !isShuffle || len(v.snap.OrigQueue) == 0 {
										return layout.Dimensions{}
									}
									if a.btnQueueOrderMode.Clicked(gtx) {
										a.queueShowOrig = !a.queueShowOrig
									}
									modeLabel := "随机序"
									if showingOrig {
										modeLabel = "原始序"
									}
									return a.btnQueueOrderMode.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										hover, _ := a.animState(&a.btnQueueOrderMode)
										idleCol := scaleColorAlpha(pal.Text, 0.65)
										hoverCol := scaleColorAlpha(pal.Text, 0.95)
										col := lerpNRGBA(idleCol, hoverCol, hover)
										hoverBgCol := pal.CardHover
										if inNP {
											hoverBgCol = color.NRGBA{R: 255, G: 255, B: 255, A: 24}
										}
										bg := scaleColorAlpha(hoverBgCol, hover)
										return drawBox(gtx, gtx.Dp(unit.Dp(6)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
											return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(5), Left: unit.Dp(7), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														return drawIcon(gtx, a.icons.SwapVert, unit.Dp(14), col)
													}),
													layout.Rigid(layout.Spacer{Width: unit.Dp(3)}.Layout),
													layout.Rigid(func(gtx layout.Context) layout.Dimensions {
														lbl := material.Label(a.th, unit.Sp(12), modeLabel)
														lbl.Color = col
														lbl.MaxLines = 1
														return lbl.Layout(gtx)
													}),
												)
											})
										})
									})
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							if len(upcoming) == 0 {
								a.queueRowClicks = nil
								return a.centerMsg(gtx, pal, "后面没有待播歌曲")
							}
							if len(a.queueRowClicks) != len(upcoming) {
								a.queueRowClicks = make([]queueRowWidgets, len(upcoming))
							}

							centerKey := fmt.Sprintf("%d:%d:%s:%v:%d", curID, curPos, v.snap.PlayMode, showingOrig, len(upcoming))
							if justOpened || (v.queueOpen && centerKey != a.lastQueueCenterKey) {
								a.lastQueueCenterKey = centerKey
								a.queueList.List.Position = layout.Position{
									First:     0,
									Offset:    0,
									BeforeEnd: true,
								}
							}

							return a.layoutAutoHideList(gtx, pal, &a.queueList, len(upcoming), func(gtx layout.Context, relIdx int) layout.Dimensions {
								trueIdx := upcomingIndices[relIdx]
								tr := upcoming[relIdx]
								rw := &a.queueRowClicks[relIdx]
								if rw.playBtn.Clicked(gtx) {
									if showingOrig {
										a.sendControl(protocol.ControlRequest{Action: "play_orig_index", OrigIndex: trueIdx})
									} else {
										a.sendControl(protocol.ControlRequest{Action: "play_index", Index: trueIdx})
									}
								}
								removeIdx := trueIdx
								if showingOrig {
									removeIdx = findTrackByID(v.snap.Queue, tr.ID)
								}
								if removeIdx >= 0 && rw.removeBtn.Clicked(gtx) {
									a.sendControl(protocol.ControlRequest{Action: "remove_queue_index", Index: removeIdx})
								}
								playHover, _ := a.animState(&rw.playBtn)
								remHover, _ := a.animState(&rw.removeBtn)
								rowHover := playHover
								if remHover > rowHover {
									rowHover = remHover
								}
								hoverRowBg := pal.CardHover
								if inNP {
									hoverRowBg = color.NRGBA{R: 255, G: 255, B: 255, A: 18}
								}
								bg := scaleColorAlpha(hoverRowBg, rowHover)
								dims := layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return drawBox(gtx, gtx.Dp(unit.Dp(8)), bg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
												layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
													return rw.playBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
														return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
															layout.Rigid(func(gtx layout.Context) layout.Dimensions {
																return a.coverBox(gtx, pal, tr.PicURL, 40, 6, 96)
															}),
															layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
															layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
																return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
																	layout.Rigid(func(gtx layout.Context) layout.Dimensions {
																		lbl := material.Label(a.th, unit.Sp(13), tr.Name)
																		lbl.Font.Weight = font.SemiBold
																		lbl.Color = pal.Text
																		lbl.MaxLines = 1
																		return lbl.Layout(gtx)
																	}),
																	layout.Rigid(func(gtx layout.Context) layout.Dimensions {
																		lbl := material.Label(a.th, unit.Sp(11), tr.Artist)
																		lbl.Color = pal.Muted
																		lbl.MaxLines = 1
																		return lbl.Layout(gtx)
																	}),
																)
															}),
														)
													})
												}),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													showRemove := runtime.GOOS == "android" || isMobileLayout(gtx) || rowHover >= 0.15
													if removeIdx >= 0 && showRemove {
														return a.iconButton(gtx, pal, &rw.removeBtn, a.icons.Clear, unit.Dp(16), pal.Muted, false, func() {})
													}
													lbl := material.Label(a.th, unit.Sp(11), formatDurationMs(tr.DurationMs))
													lbl.Color = scaleColorAlpha(pal.Muted, 0.85)
													lbl.MaxLines = 1
													return lbl.Layout(gtx)
												}),
											)
										})
									})
								})
								a.handleTrackContextHit(gtx, &rw.ctxTag, dims.Size, trackMenuTarget{
									track:      tr,
									tracks:     displayList,
									index:      trueIdx,
									fromQueue:  true,
									queueIdx:   removeIdx,
									inOrigView: showingOrig,
								})
								return dims
							})
						}),
					)
				})
			}),
		)
	})
}

func (a *App) layoutTrackTable(gtx layout.Context, v frameView, tracks []protocol.Track, listState *widget.List, rowStates *[]trackRowWidgets, inPlaylist bool, pid int64) layout.Dimensions {
	return a.layoutTrackTableWithContext(gtx, v, tracks, tracks, nil, listState, rowStates, inPlaylist, pid)
}

func (a *App) layoutTrackTableWithContext(gtx layout.Context, v frameView, tracks []protocol.Track, fullQueue []protocol.Track, origIndices []int, listState *widget.List, rowStates *[]trackRowWidgets, inPlaylist bool, pid int64) layout.Dimensions {
	if len(*rowStates) != len(tracks) {
		*rowStates = make([]trackRowWidgets, len(tracks))
	}
	if len(fullQueue) == 0 {
		fullQueue = tracks
	}
	var curID int64
	if v.snap.Current != nil {
		curID = v.snap.Current.ID
	}
	showAlbumCol := v.route != routeAlbum && gtx.Constraints.Max.X >= gtx.Dp(unit.Dp(820))

	uiScale := float32(config.NormalizeUIFontSize(v.snap.UIFontSize)) / 14.0
	if uiScale < 1.0 {
		uiScale = 1.0
	}
	maxDisplayIdx := len(tracks)
	if len(fullQueue) > maxDisplayIdx {
		maxDisplayIdx = len(fullQueue)
	}
	for _, oi := range origIndices {
		if oi+1 > maxDisplayIdx {
			maxDisplayIdx = oi + 1
		}
	}
	idxDp := float32(30)
	switch {
	case maxDisplayIdx >= 10000:
		idxDp = 56
	case maxDisplayIdx >= 1000:
		idxDp = 46
	case maxDisplayIdx >= 100:
		idxDp = 36
	}
	idxW := gtx.Dp(unit.Dp(idxDp * uiScale))
	durW := gtx.Dp(unit.Dp(50 * uiScale))

	mobile := isMobileLayout(gtx)
	touchFriendly := runtime.GOOS == "android" || mobile
	return a.layoutAutoHideList(gtx, v.pal, listState, len(tracks), func(gtx layout.Context, idx int) layout.Dimensions {
		origIdx := idx
		if idx < len(origIndices) {
			origIdx = origIndices[idx]
		}
		return a.layoutTrackRowItem(gtx, v, tracks, idx, origIdx, &(*rowStates)[idx], inPlaylist, pid, curID, idxW, durW, showAlbumCol, mobile, touchFriendly)
	})
}

func (a *App) layoutTrackRowItem(gtx layout.Context, v frameView, tracks []protocol.Track, idx, origIdx int, rw *trackRowWidgets, inPlaylist bool, pid, curID int64, idxW, durW int, showAlbumCol, mobile, touchFriendly bool) layout.Dimensions {
	tr := tracks[idx]
	isCur := curID != 0 && curID == tr.ID
	isFlashing := v.locateFlashAnim > 0.01 && v.locateFlashID == tr.ID

	wantPlay := false
	for {
		ev, ok := rw.coverBtn.Update(gtx)
		if !ok {
			break
		}
		if ev.NumClicks <= 1 {
			wantPlay = true
		}
	}
	for {
		ev, ok := rw.playBtn.Update(gtx)
		if !ok {
			break
		}
		if ev.NumClicks <= 1 {
			wantPlay = true
		}
	}
	for {
		ev, ok := rw.rowBtn.Update(gtx)
		if !ok {
			break
		}
		if (!touchFriendly && ev.NumClicks >= 2) || (touchFriendly && ev.NumClicks >= 1) {
			wantPlay = true
		}
	}
	if wantPlay {
		a.playQueue(tracks, idx)
	}
	if rw.artistBtn.Clicked(gtx) && tr.Artist != "" {
		a.openArtistFromTrack(tr, 0)
	}
	if rw.albumBtn.Clicked(gtx) && tr.Album != "" {
		a.openAlbumFromTrack(tr)
	}
	if rw.heartBtn.Clicked(gtx) {
		a.toggleTrackLike(tr.ID, !tr.Liked)
	}
	if rw.extraBtn.Clicked(gtx) {
		if inPlaylist {
			a.manipulatePlaylist("del", pid, tr.ID)
		} else {
			a.openAddToPlaylist(tr)
		}
	}
	if rw.moreBtn.Clicked(gtx) {
		a.openTrackMenu(trackMenuTarget{
			track:      tr,
			tracks:     tracks,
			index:      idx,
			inPlaylist: inPlaylist,
			playlistID: pid,
		})
	}

	bg := color.NRGBA{}
	borderCol := color.NRGBA{}
	borderW := float32(0)
	if isCur {
		bg = v.pal.AccentSoft
	} else if rw.rowBtn.Hovered() || rw.playBtn.Hovered() || rw.artistBtn.Hovered() || rw.albumBtn.Hovered() || rw.heartBtn.Hovered() || rw.extraBtn.Hovered() {
		bg = v.pal.Card
	}
	if isFlashing {
		pulse := float32(math.Sin(math.Pi * float64(v.locateFlashAnim)))
		if pulse < 0.25 {
			pulse = v.locateFlashAnim
		}
		bg = lerpNRGBA(bg, v.pal.AccentSoft, 0.7*pulse)
		borderCol = scaleColorAlpha(v.pal.Accent, 0.75*pulse)
		borderW = 1.5
	}

	return centerConstrainedX(gtx, unit.Dp(1520), func(gtx layout.Context) layout.Dimensions {
		dims := layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return rw.rowBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return drawBox(gtx, gtx.Dp(unit.Dp(8)), bg, borderCol, borderW, true, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if mobile {
									return layout.Dimensions{}
								}
								gtx.Constraints.Min.X = idxW
								gtx.Constraints.Max.X = idxW
								gtx.Constraints.Min.Y = 0
								if isCur {
									return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return drawIcon(gtx, a.icons.Audiotrack, unit.Dp(16), v.pal.Accent)
									})
								}
								return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min.X = 0
									gtx.Constraints.Min.Y = 0
									lbl := material.Label(a.th, unit.Sp(13), formatTrackIndex(origIdx+1))
									lbl.Color = v.pal.Muted
									lbl.Alignment = text.Middle
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if mobile {
									return layout.Dimensions{}
								}
								return layout.Spacer{Width: unit.Dp(8)}.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return rw.coverBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return a.coverBox(gtx, v.pal, tr.PicURL, 40, 6, 96)
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return rw.playBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.X = gtx.Constraints.Max.X
											name := tr.Name
											if tr.IsCloud {
												name += "  [云盘]"
											}
											if tr.Alias == "" {
												lbl := material.Label(a.th, unit.Sp(14), name)
												lbl.Font.Weight = font.SemiBold
												lbl.Color = v.pal.Text
												if isCur {
													lbl.Color = v.pal.Accent
												}
												lbl.MaxLines = 1
												return lbl.Layout(gtx)
											}
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													lbl := material.Label(a.th, unit.Sp(14), name)
													lbl.Font.Weight = font.SemiBold
													lbl.Color = v.pal.Text
													if isCur {
														lbl.Color = v.pal.Accent
													}
													lbl.MaxLines = 1
													return lbl.Layout(gtx)
												}),
												layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
												layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
													al := material.Label(a.th, unit.Sp(12), tr.Alias)
													al.Color = v.pal.Muted
													al.MaxLines = 1
													return al.Layout(gtx)
												}),
											)
										})
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return rw.artistBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(a.th, unit.Sp(12), tr.Artist)
											lbl.Color = v.pal.Muted
											if rw.artistBtn.Hovered() && tr.Artist != "" {
												lbl.Color = v.pal.Accent
											}
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										})
									}),
								)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if !showAlbumCol || tr.Album == "" {
									return layout.Dimensions{}
								}
								w := gtx.Dp(unit.Dp(180))
								gtx.Constraints.Min.X = w
								gtx.Constraints.Max.X = w
								return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return rw.albumBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(a.th, unit.Sp(12), tr.Album)
										lbl.Color = v.pal.Muted
										if rw.albumBtn.Hovered() {
											lbl.Color = v.pal.Accent
										}
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									})
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								ic := a.icons.FavoriteBorder
								col := v.pal.Muted
								if tr.Liked {
									ic = a.icons.Favorite
									col = v.pal.Heart
								}
								return a.iconButton(gtx, v.pal, &rw.heartBtn, ic, unit.Dp(18), col, false, nil)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if mobile {
									return layout.Dimensions{}
								}
								if len(v.playlists) == 0 && !inPlaylist {
									return layout.Dimensions{}
								}
								ic := a.icons.Add
								if inPlaylist {
									ic = a.icons.Clear
								}
								return a.iconButton(gtx, v.pal, &rw.extraBtn, ic, unit.Dp(18), v.pal.Muted, false, nil)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if !touchFriendly {
									return layout.Dimensions{}
								}
								return a.iconButton(gtx, v.pal, &rw.moreBtn, a.icons.MoreVert, unit.Dp(18), v.pal.Muted, false, nil)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if mobile {
									return layout.Dimensions{}
								}
								gtx.Constraints.Min.X = durW
								gtx.Constraints.Max.X = durW
								lbl := material.Label(a.th, unit.Sp(12), formatDurationMs(tr.DurationMs))
								lbl.Color = v.pal.Muted
								lbl.MaxLines = 1
								return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min = image.Point{}
									return lbl.Layout(gtx)
								})
							}),
						)
					})
				})
			})
		})
		a.handleTrackContextHit(gtx, &rw.ctxTag, dims.Size, trackMenuTarget{
			track:      tr,
			tracks:     tracks,
			index:      idx,
			inPlaylist: inPlaylist,
			playlistID: pid,
		})
		return dims
	})
}

func (a *App) layoutBottomBar(gtx layout.Context, v frameView) layout.Dimensions {
	snap := v.snap
	winW := gtx.Constraints.Max.X
	winWidthDp := float32(winW) / max(1, gtx.Metric.PxPerDp)
	compact := winWidthDp < 780
	h := gtx.Dp(unit.Dp(68))
	gtx.Constraints.Min.Y = h
	gtx.Constraints.Max.Y = h
	botBleed := a.bottomInsetExtensionPx()
	bleed := a.fullBleedRect(image.Pt(winW, h))
	leftX := min(0, bleed.Min.X)
	rightX := max(winW, bleed.Max.X)
	paint.FillShape(gtx.Ops, v.pal.BottomBar, clip.Rect{Min: image.Pt(leftX, 0), Max: image.Pt(rightX, h+botBleed)}.Op())

	outerInset := layout.Inset{Top: unit.Dp(12), Bottom: unit.Dp(4), Left: unit.Dp(18), Right: unit.Dp(18)}
	coverDp := 44
	coverGapDp := unit.Dp(10)
	textReserveDp := 44 + 10 + 6 + 32 + 8
	heartGapDp := unit.Dp(6)
	sideGapDp := unit.Dp(6)
	playGapDp := unit.Dp(10)
	playBtnDp := unit.Dp(40)
	rightGapDp := unit.Dp(4)
	volWidthDp := 76
	anchorOffDp := unit.Dp(248)
	if compact {
		outerInset = layout.Inset{Top: unit.Dp(12), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}
		coverDp = 38
		coverGapDp = unit.Dp(8)
		textReserveDp = 38 + 8 + 4 + 30 + 4
		heartGapDp = unit.Dp(4)
		sideGapDp = unit.Dp(2)
		playGapDp = unit.Dp(4)
		playBtnDp = unit.Dp(36)
		rightGapDp = unit.Dp(2)
		volWidthDp = 48
		anchorOffDp = unit.Dp(196)
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return outerInset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(0.33, func(gtx layout.Context) layout.Dimensions {
						leftW := gtx.Constraints.Max.X
						var picURL string
						title := "未在播放"
						artist := "MusicFox"
						liked := false
						if snap.Current != nil {
							picURL = snap.Current.PicURL
							title = snap.Current.Name
							artist = snap.Current.Artist
							liked = snap.Current.Liked
						}
						if a.btnMiniCover.Clicked(gtx) || a.btnMiniTitle.Clicked(gtx) {
							a.setShowNowPlaying(true)
						}
						if a.btnMiniArtist.Clicked(gtx) && snap.Current != nil && artist != "" {
							a.openArtistFromTrack(*snap.Current, 0)
						}
						leftDims := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.btnMiniCover.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									hover, _ := a.animState(&a.btnMiniCover)
									return a.withSpringScale(gtx, &a.btnMiniCover, 0.02, 0.06, func(gtx layout.Context) layout.Dimensions {
										dims := a.coverBox(gtx, v.pal, picURL, coverDp, 6, 96)
										if hover > 0.01 {
											sz := dims.Size
											r := gtx.Dp(unit.Dp(6))
											fillRoundRect(gtx.Ops, sz, r, color.NRGBA{R: 0, G: 0, B: 0, A: uint8(math.Round(135 * float64(hover)))})
											offY := int(math.Round(float64((1 - hover) * float32(gtx.Dp(unit.Dp(4))))))
											cStack := clip.UniformRRect(image.Rectangle{Max: sz}, r).Push(gtx.Ops)
											tStack := op.Offset(image.Pt(0, offY)).Push(gtx.Ops)
											icGtx := gtx
											icGtx.Constraints = layout.Exact(sz)
											qh := quantizeHover16(hover)
											layout.Center.Layout(icGtx, func(gtx layout.Context) layout.Dimensions {
												return drawIcon(gtx, a.icons.ExpandLess, unit.Dp(20), color.NRGBA{R: 255, G: 255, B: 255, A: uint8(math.Round(255 * float64(qh)))})
											})
											tStack.Pop()
											cStack.Pop()
										}
										return dims
									})
								})
							}),
							layout.Rigid(layout.Spacer{Width: coverGapDp}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								maxTextW := leftW - gtx.Dp(unit.Dp(float32(textReserveDp)))
								if maxTextW < 40 {
									maxTextW = 40
								}
								gtx.Constraints.Max.X = maxTextW
								gtx.Constraints.Min = image.Point{}
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.btnMiniTitle.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.X = 0
											hover, _ := a.animState(&a.btnMiniTitle)
											lbl := material.Label(a.th, unit.Sp(14), title)
											lbl.Font.Weight = font.SemiBold
											lbl.Color = lerpNRGBA(v.pal.Text, v.pal.Accent, hover*0.35)
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										})
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.btnMiniArtist.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.X = 0
											hover, _ := a.animState(&a.btnMiniArtist)
											lbl := material.Label(a.th, unit.Sp(12), artist)
											lbl.Color = v.pal.Muted
											if snap.Current != nil {
												lbl.Color = lerpNRGBA(v.pal.Muted, v.pal.Text, hover)
											}
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										})
									}),
								)
							}),
							layout.Rigid(layout.Spacer{Width: heartGapDp}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								ic := a.icons.FavoriteBorder
								idleCol := v.pal.Muted
								hoverCol := v.pal.Text
								if liked {
									ic = a.icons.Favorite
									idleCol = v.pal.Heart
									hoverCol = v.pal.Heart
								}
								renderHeart := func(gtx layout.Context) layout.Dimensions {
									return a.iconComponentButton(gtx, &a.btnMiniHeart, ic, unit.Dp(19), idleCol, hoverCol, v.pal.Heart, v.pal.CardHover, liked, false, func() {
										if snap.Current != nil {
											a.sendControl(protocol.ControlRequest{Action: "like"})
										}
									})
								}
								return renderHeart(gtx)
							}),
						)
						if snap.Current != nil {
							a.handleTrackContextHit(gtx, &a.miniTrackCtxTag, leftDims.Size, trackMenuTarget{
								track:  *snap.Current,
								tracks: snap.Queue,
								index:  snap.QueueIndex,
							})
						}
						return leftDims
					}),
					layout.Flexed(0.34, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min = image.Point{}
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return a.iconComponentButton(gtx, &a.btnMiniMode, a.modeIcon(snap.PlayMode), unit.Dp(19), v.pal.Muted, v.pal.Text, v.pal.Text, v.pal.CardHover, false, false, func() {
												a.sendControl(protocol.ControlRequest{Action: "mode", Mode: nextMode(snap.PlayMode)})
											})
										}),
										layout.Rigid(layout.Spacer{Width: sideGapDp}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return a.iconComponentButton(gtx, &a.btnMiniPrev, a.icons.Prev, unit.Dp(24), v.pal.Text, v.pal.Accent, v.pal.Accent, v.pal.CardHover, false, false, func() {
												a.sendControl(protocol.ControlRequest{Action: "prev"})
											})
										}),
										layout.Rigid(layout.Spacer{Width: playGapDp}.Layout),
									)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if a.btnMiniPlay.Clicked(gtx) {
									a.sendControl(protocol.ControlRequest{Action: "toggle"})
								}
								return a.btnMiniPlay.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									hover, _ := a.animState(&a.btnMiniPlay)
									return a.withSpringScale(gtx, &a.btnMiniPlay, 0.05, 0.08, func(gtx layout.Context) layout.Dimensions {
										sz := image.Pt(gtx.Dp(playBtnDp), gtx.Dp(playBtnDp))
										gtx.Constraints = layout.Exact(sz)
										bright := lerpNRGBA(v.pal.Accent, color.NRGBA{R: 255, G: 255, B: 255, A: v.pal.Accent.A}, 0.14)
										bg := lerpNRGBA(v.pal.Accent, bright, hover)
										fillRoundRect(gtx.Ops, sz, sz.X/2, bg)
										ic := a.icons.Play
										if snap.Playing {
											ic = a.icons.Pause
										}
										return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return drawIcon(gtx, ic, unit.Dp(22), v.pal.AccentFg)
										})
									})
								})
							}),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min = image.Point{}
									var childrenBuf [12]layout.FlexChild
									children := childrenBuf[:0]
									children = append(children,
										layout.Rigid(layout.Spacer{Width: playGapDp}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return a.iconComponentButton(gtx, &a.btnMiniNext, a.icons.Next, unit.Dp(24), v.pal.Text, v.pal.Accent, v.pal.Accent, v.pal.CardHover, false, false, func() {
												a.sendControl(protocol.ControlRequest{Action: "next"})
											})
										}),
										layout.Rigid(layout.Spacer{Width: sideGapDp}.Layout),
									)
									if snap.LyricEnabled {
										children = append(children,
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												ic := a.icons.LockOpen
												if snap.LyricLocked {
													ic = a.icons.Lock
												}
												return a.iconComponentButton(gtx, &a.btnMiniLock, ic, unit.Dp(17), v.pal.Muted, v.pal.Text, v.pal.Text, v.pal.CardHover, snap.LyricLocked, false, func() {
													a.sendControl(protocol.ControlRequest{Action: "lyric_lock"})
												})
											}),
											layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
										)
									}
									children = append(children,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return a.lyricComponentButton(gtx, &a.btnMiniLyric, v.pal.Muted, v.pal.Text, v.pal.Text, v.pal.CardHover, snap.LyricEnabled, func() {
												a.userToggleDesktopLyric()
											})
										}),
									)
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
								})
							}),
						)
					}),
					layout.Flexed(0.33, func(gtx layout.Context) layout.Dimensions {
						anchorX := winW - gtx.Dp(anchorOffDp)
						return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min = image.Point{}
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.qualityComponentButton(gtx, &a.btnMiniQuality, qualityShort(snap.Quality), v.qualityMenuOpen && !v.qualityMenuDown, v.pal.Muted, v.pal.Text, v.pal.Accent, v.pal.CardHover, func() {
										a.toggleQualityMenu(false, anchorX)
									})
								}),
								layout.Rigid(layout.Spacer{Width: rightGapDp}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.iconComponentButton(gtx, &a.btnMiniQueue, a.icons.QueueMusic, unit.Dp(20), v.pal.Muted, v.pal.Text, v.pal.Accent, v.pal.CardHover, v.queueOpen, v.queueOpen, func() {
										a.queueOpen = !a.queueOpen
										if a.queueOpen {
											a.refreshState()
										}
									})
								}),
								layout.Rigid(layout.Spacer{Width: rightGapDp}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.layoutVolumeSlider(gtx, v, volWidthDp, v.pal.Muted, v.pal.Accent, &a.btnMiniMute, &a.miniVolScrollTag)
								}),
								layout.Rigid(layout.Spacer{Width: rightGapDp}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.iconComponentButton(gtx, &a.btnMiniExpand, a.icons.ExpandLess, unit.Dp(22), v.pal.Muted, v.pal.Text, v.pal.Accent, v.pal.CardHover, false, false, func() {
										a.setShowNowPlaying(true)
									})
								}),
							)
						})
					}),
				)
			})
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return a.layoutBottomEdgeProgress(gtx, v)
			})
		}),
	)
}

func (a *App) layoutBottomEdgeProgress(gtx layout.Context, v frameView) layout.Dimensions {
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &a.seekHoverTag,
			Kinds:  pointer.Enter | pointer.Leave,
		})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok {
			switch pe.Kind {
			case pointer.Enter:
				a.seekHover = true
			case pointer.Leave:
				a.seekHover = false
			}
		}
	}

	snap := v.snap
	a.updateSeekFloat(gtx, snap)

	dt := a.frameDt
	if dt <= 0 {
		dt = 1.0 / 120.0
	}
	var barTarget float32
	if a.seekHover || a.seekFloat.Dragging() {
		barTarget = 1
	}
	if expApproach(&a.seekBarAnim, barTarget, dt, 18.0, 0.004) {
		a.widgetAnimating = true
	}

	w := gtx.Constraints.Max.X
	hitH := gtx.Dp(unit.Dp(12))
	minBar := float32(gtx.Dp(unit.Dp(3)))
	maxBar := float32(gtx.Dp(unit.Dp(5)))
	barH := int(math.Round(float64(minBar + (maxBar-minBar)*a.seekBarAnim)))
	if barH < 1 {
		barH = 1
	}

	paint.FillShape(gtx.Ops, v.pal.Border, clip.Rect{Max: image.Pt(w, barH)}.Op())
	fillW := int(math.Round(float64(a.seekFloat.Value * float32(w))))
	if fillW < 0 {
		fillW = 0
	}
	if fillW > w {
		fillW = w
	}
	if fillW > 0 {
		paint.FillShape(gtx.Ops, v.pal.Accent, clip.Rect{Max: image.Pt(fillW, barH)}.Op())
	}
	if a.seekBarAnim > 0.02 && fillW >= 0 {
		r := int(math.Round(float64(float32(gtx.Dp(unit.Dp(5.5))) * a.seekBarAnim)))
		if r >= 1 {
			cx := fillW
			if cx < r {
				cx = r
			}
			if w > r && cx > w-r {
				cx = w - r
			}
			cy := barH / 2
			thumb := image.Rect(cx-r, cy-r, cx+r, cy+r)
			paint.FillShape(gtx.Ops, v.pal.Accent, clip.Ellipse(thumb).Op(gtx.Ops))
		}
	}

	gtx.Constraints.Min = image.Pt(w, hitH)
	gtx.Constraints.Max = image.Pt(w, hitH)
	dims := a.seekFloat.Layout(gtx, layout.Horizontal, 0)
	if w > 0 && hitH > 0 {
		defer clip.Rect{Max: image.Pt(w, hitH)}.Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &a.seekHoverTag)
	}
	return dims
}

func (a *App) updateSeekFloat(gtx layout.Context, snap protocol.PlayerSnapshot) {
	if a.seekFloat.Update(gtx) {
		a.seeking = true
		a.seekPreview = a.seekFloat.Value
		if !a.seekFloat.Dragging() && snap.DurationMs > 0 {
			a.seeking = false
			target := int64(float64(a.seekFloat.Value) * float64(snap.DurationMs))
			a.sendControl(protocol.ControlRequest{Action: "seek", Position: target})
		}
	} else if a.seeking && !a.seekFloat.Dragging() {
		a.seeking = false
		if snap.DurationMs > 0 {
			target := int64(float64(a.seekPreview) * float64(snap.DurationMs))
			a.sendControl(protocol.ControlRequest{Action: "seek", Position: target})
		}
	}
	if !a.seeking && !a.npSeeking {
		if snap.DurationMs > 0 {
			val := float32(snap.PositionMs) / float32(snap.DurationMs)
			if val < 0 {
				val = 0
			}
			if val > 1 {
				val = 1
			}
			a.seekFloat.Value = val
		} else {
			a.seekFloat.Value = 0
		}
	}
}

func (a *App) layoutSeekSlider(gtx layout.Context, v frameView, large bool, timeCol color.NRGBA) layout.Dimensions {
	snap := v.snap
	a.updateSeekFloat(gtx, snap)

	curMs := snap.PositionMs
	if a.seeking && snap.DurationMs > 0 {
		curMs = int64(float64(a.seekPreview) * float64(snap.DurationMs))
	}

	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(11), formatDurationMs(curMs))
			lbl.Color = timeCol
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			sl := material.Slider(a.th, &a.seekFloat)
			sl.Color = color.NRGBA{R: 255, G: 255, B: 255, A: 235}
			if !large {
				sl.FingerSize = unit.Dp(18)
			}
			return sl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(11), formatDurationMs(snap.DurationMs))
			lbl.Color = timeCol
			return lbl.Layout(gtx)
		}),
	)
}

func (a *App) layoutVolumeSlider(gtx layout.Context, v frameView, dpWidth int, iconCol, sliderCol color.NRGBA, muteClk *widget.Clickable, scrollTag *byte) layout.Dimensions {
	now := gtx.Now
	changed := a.volFloat.Update(gtx)
	dragging := a.volFloat.Dragging()
	if changed {
		a.volHoldUntil = now.Add(450 * time.Millisecond)
		if !dragging || now.Sub(a.volLastSentAt) >= 80*time.Millisecond {
			if !dragging || math.Abs(float64(a.volFloat.Value-a.volLastSentVal)) >= 0.005 {
				a.volLastSentAt = now
				a.volLastSentVal = a.volFloat.Value
				a.sendVolume(float64(a.volFloat.Value))
			}
		}
	} else if a.volDragging && !dragging {
		a.volHoldUntil = now.Add(450 * time.Millisecond)
		if math.Abs(float64(a.volFloat.Value-a.volLastSentVal)) >= 0.001 {
			a.volLastSentAt = now
			a.volLastSentVal = a.volFloat.Value
			a.sendVolume(float64(a.volFloat.Value))
		}
	}
	a.volDragging = dragging

	for scrollTag != nil {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  scrollTag,
			Kinds:   pointer.Scroll | pointer.Enter | pointer.Leave,
			ScrollY: pointer.ScrollRange{Min: -120, Max: 120},
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		if pe.Kind == pointer.Enter {
			a.miniVolHovered = true
			continue
		}
		if pe.Kind == pointer.Leave {
			a.miniVolHovered = false
			continue
		}
		if pe.Kind != pointer.Scroll {
			continue
		}
		a.miniVolHoverUntil = now.Add(900 * time.Millisecond)
		// Gio Windows maps WM_MOUSEWHEEL up to negative Scroll.Y (-120) and down to positive (+120).
		delta := 0.0
		if pe.Scroll.Y < 0 {
			delta = 0.05
		} else if pe.Scroll.Y > 0 {
			delta = -0.05
		} else if pe.Scroll.X > 0 {
			delta = 0.05
		} else if pe.Scroll.X < 0 {
			delta = -0.05
		}
		if delta != 0 {
			base := v.snap.Volume
			if dragging || now.Before(a.volHoldUntil) {
				base = float64(a.volFloat.Value)
			}
			next := math.Round((base+delta)*100) / 100
			if next < 0 {
				next = 0
			} else if next > 1 {
				next = 1
			}
			a.volFloat.Value = float32(next)
			a.volHoldUntil = now.Add(450 * time.Millisecond)
			a.volLastSentAt = now
			a.volLastSentVal = float32(next)
			a.sendVolume(next)
		}
	}

	if muteClk != nil && muteClk.Clicked(gtx) {
		cur := v.snap.Volume
		if dragging || now.Before(a.volHoldUntil) {
			cur = float64(a.volFloat.Value)
		}
		var next float64
		if cur > 0.005 {
			a.preMuteVol = cur
			next = 0
		} else {
			next = a.preMuteVol
			if next <= 0.01 {
				next = 0.5
			}
		}
		a.volFloat.Value = float32(next)
		a.volHoldUntil = now.Add(450 * time.Millisecond)
		a.volLastSentAt = now
		a.volLastSentVal = float32(next)
		a.sendVolume(next)
	}

	if !dragging && !now.Before(a.volHoldUntil) {
		a.volFloat.Value = float32(v.snap.Volume)
	}

	pct := int(math.Round(float64(a.volFloat.Value) * 100))
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	volIc := a.icons.VolumeUp
	if pct == 0 {
		volIc = a.icons.VolumeOff
	} else if pct < 50 {
		volIc = a.icons.VolumeDown
	}

	macro := op.Record(gtx.Ops)
	dims := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if muteClk == nil {
				return drawIcon(gtx, volIc, unit.Dp(18), iconCol)
			}
			return muteClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				hover, _ := a.animState(muteClk)
				return a.withSpringScale(gtx, muteClk, 0.04, 0.08, func(gtx layout.Context) layout.Dimensions {
					bg := scaleColorAlpha(color.NRGBA{R: iconCol.R, G: iconCol.G, B: iconCol.B, A: 34}, hover)
					return drawBox(gtx, gtx.Dp(unit.Dp(7)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(3), Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return drawIcon(gtx, volIc, unit.Dp(18), iconCol)
						})
					})
				})
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			w := gtx.Dp(unit.Dp(dpWidth))
			gtx.Constraints.Min.X = w
			gtx.Constraints.Max.X = w
			sl := material.Slider(a.th, &a.volFloat)
			sl.Color = sliderCol
			sl.FingerSize = unit.Dp(18)
			return sl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			w := gtx.Dp(unit.Dp(34))
			if gtx.Constraints.Max.X >= w {
				gtx.Constraints.Min.X = w
			}
			showPct := dragging || a.miniVolHovered || now.Before(a.volHoldUntil) || now.Before(a.miniVolHoverUntil)
			if showPct && !dragging && !a.miniVolHovered && now.Before(a.miniVolHoverUntil) {
				gtx.Execute(op.InvalidateCmd{At: a.miniVolHoverUntil})
			}
			lbl := material.Label(a.th, unit.Sp(11), formatPercent(pct))
			if showPct {
				lbl.Color = iconCol
			} else {
				lbl.Color = color.NRGBA{}
			}
			lbl.MaxLines = 1
			return lbl.Layout(gtx)
		}),
	)
	call := macro.Stop()
	call.Add(gtx.Ops)
	if scrollTag != nil && dims.Size.X > 0 && dims.Size.Y > 0 {
		defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, scrollTag)
	}
	return dims
}

func (a *App) playlistGridRows(v frameView, items []protocol.Playlist, clicks *[]widget.Clickable, cols int, allowDelete bool, createdSet map[int64]bool, onOpen func(protocol.Playlist)) []layout.Widget {
	if len(*clicks) != len(items) {
		*clicks = make([]widget.Clickable, len(items))
	}
	if allowDelete && len(a.libDelClicks) != len(items) {
		a.libDelClicks = make([]widget.Clickable, len(items))
	}
	var rows []layout.Widget
	for start := 0; start < len(items); start += cols {
		s := start
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			var cells []layout.FlexChild
			for c := 0; c < cols; c++ {
				colIdx := c
				idx := s + colIdx
				if colIdx > 0 {
					cells = append(cells, layout.Rigid(layout.Spacer{Width: unit.Dp(18)}.Layout))
				}
				cells = append(cells, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if idx >= len(items) {
						return layout.Dimensions{}
					}
					pl := items[idx]
					clk := &(*clicks)[idx]
					var delClk *widget.Clickable
					if allowDelete && createdSet[pl.ID] {
						delClk = &a.libDelClicks[idx]
					}
					sub := fmt.Sprintf("%d 首", pl.TrackCount)
					if pl.Creator != "" {
						sub = pl.Creator
					}
					return a.squareCard(gtx, v.pal, clk, delClk, pl.CoverURL, 10, pl.Name, sub,
						func() { onOpen(pl) },
						func() { a.deletePlaylist(pl.ID, false) },
					)
				}))
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(gtx, cells...)
		})
	}
	return rows
}

func (a *App) albumGridRows(v frameView, items []protocol.Album, clicks *[]widget.Clickable, cols int, onOpen func(protocol.Album)) []layout.Widget {
	if len(*clicks) != len(items) {
		*clicks = make([]widget.Clickable, len(items))
	}
	var rows []layout.Widget
	for start := 0; start < len(items); start += cols {
		s := start
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			var cells []layout.FlexChild
			for c := 0; c < cols; c++ {
				colIdx := c
				idx := s + colIdx
				if colIdx > 0 {
					cells = append(cells, layout.Rigid(layout.Spacer{Width: unit.Dp(18)}.Layout))
				}
				cells = append(cells, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if idx >= len(items) {
						return layout.Dimensions{}
					}
					al := items[idx]
					return a.squareCard(gtx, v.pal, &(*clicks)[idx], nil, al.PicURL, 10, al.Name, al.Artist,
						func() { onOpen(al) }, nil)
				}))
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(gtx, cells...)
		})
	}
	return rows
}

func (a *App) artistGridRows(v frameView, items []protocol.Artist, clicks *[]widget.Clickable, cols int, onOpen func(protocol.Artist)) []layout.Widget {
	if len(*clicks) != len(items) {
		*clicks = make([]widget.Clickable, len(items))
	}
	var rows []layout.Widget
	for start := 0; start < len(items); start += cols {
		s := start
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			var cells []layout.FlexChild
			for c := 0; c < cols; c++ {
				colIdx := c
				idx := s + colIdx
				if colIdx > 0 {
					cells = append(cells, layout.Rigid(layout.Spacer{Width: unit.Dp(18)}.Layout))
				}
				cells = append(cells, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if idx >= len(items) {
						return layout.Dimensions{}
					}
					ar := items[idx]
					sub := "歌手"
					if ar.MusicSize > 0 {
						sub = fmt.Sprintf("%d 首歌曲", ar.MusicSize)
					}
					return a.squareCard(gtx, v.pal, &(*clicks)[idx], nil, ar.PicURL, 999, ar.Name, sub,
						func() { onOpen(ar) }, nil)
				}))
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(gtx, cells...)
		})
	}
	return rows
}

func (a *App) squareCard(gtx layout.Context, pal ThemePalette, clk, delClk *widget.Clickable, coverURL string, radiusDp int, title, subtitle string, onOpen, onDel func()) layout.Dimensions {
	if clk.Clicked(gtx) && onOpen != nil {
		onOpen()
	}
	if delClk != nil && delClk.Clicked(gtx) && onDel != nil {
		onDel()
	}
	w := gtx.Constraints.Max.X
	if w < 80 {
		w = 80
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				hover, press := a.animState(clk)
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						sz := image.Pt(w, w)
						gtx.Constraints = layout.Exact(sz)
						r := gtx.Dp(unit.Dp(radiusDp))
						if r > sz.X/2 {
							r = sz.X / 2
						}

						clipStack := clip.UniformRRect(image.Rectangle{Max: sz}, r).Push(gtx.Ops)
						if imgOp, _, ok := a.covers.Get(coverURL, 220); ok {
							widget.Image{Src: imgOp, Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
						} else {
							fillRoundRect(gtx.Ops, sz, r, pal.Placeholder)
							layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return drawIcon(gtx, a.icons.Audiotrack, unit.Dp(32), pal.Muted)
							})
						}
						if hover > 0.01 || press > 0.01 {
							veilA := uint8(math.Round(float64(18*hover + 26*press)))
							paint.FillShape(gtx.Ops, color.NRGBA{R: 0, G: 0, B: 0, A: veilA}, clip.Rect{Max: sz}.Op())
						}
						clipStack.Pop()

						if hover > 0.01 {
							btnPx := gtx.Dp(unit.Dp(34))
							margin := gtx.Dp(unit.Dp(10))
							slideY := int(math.Round(float64((1 - hover) * float32(gtx.Dp(unit.Dp(4))))))
							bx := sz.X - btnPx - margin
							by := sz.Y - btnPx - margin + slideY
							tStack := op.Offset(image.Pt(bx, by)).Push(gtx.Ops)
							btnSz := image.Pt(btnPx, btnPx)
							btnBg := scaleColorAlpha(color.NRGBA{R: pal.Accent.R, G: pal.Accent.G, B: pal.Accent.B, A: 232}, hover)
							fillRoundRect(gtx.Ops, btnSz, btnPx/2, btnBg)
							icGtx := gtx
							icGtx.Constraints = layout.Exact(btnSz)
							qh := quantizeHover16(hover)
							layout.Center.Layout(icGtx, func(gtx layout.Context) layout.Dimensions {
								return drawIcon(gtx, a.icons.Play, unit.Dp(20), scaleColorAlpha(color.NRGBA{R: 255, G: 255, B: 255, A: 255}, qh))
							})
							tStack.Pop()
						}
						return layout.Dimensions{Size: sz}
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(14), title)
						lbl.Font.Weight = font.SemiBold
						lbl.Color = lerpNRGBA(pal.Text, pal.Accent, hover)
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(a.th, unit.Sp(12), subtitle)
					lbl.Color = pal.Muted
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if delClk == nil {
						return layout.Dimensions{}
					}
					return a.iconButton(gtx, pal, delClk, a.icons.Clear, unit.Dp(14), pal.Muted, false, func() {})
				}),
			)
		}),
	)
}

func (a *App) coverBox(gtx layout.Context, pal ThemePalette, url string, dpSize, radiusDp, sizeParam int) layout.Dimensions {
	px := gtx.Dp(unit.Dp(dpSize))
	sz := image.Pt(px, px)
	gtx.Constraints = layout.Exact(sz)
	r := gtx.Dp(unit.Dp(radiusDp))
	if r > sz.X/2 {
		r = sz.X / 2
	}
	defer clip.UniformRRect(image.Rectangle{Max: sz}, r).Push(gtx.Ops).Pop()
	if op, _, ok := a.covers.Get(url, sizeParam); ok {
		widget.Image{Src: op, Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
	} else {
		fillRoundRect(gtx.Ops, sz, r, pal.Placeholder)
		iconDp := unit.Dp(float32(dpSize) * 0.44)
		if iconDp < 14 {
			iconDp = 14
		}
		layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return drawIcon(gtx, a.icons.Audiotrack, iconDp, pal.Muted)
		})
	}
	return layout.Dimensions{Size: sz}
}

func (a *App) animState(clk *widget.Clickable) (hover, press float32) {
	if clk == nil {
		return 0, 0
	}
	if a.widgetAnims == nil {
		a.widgetAnims = make(map[*widget.Clickable]*widgetAnim)
	}
	st := a.widgetAnims[clk]
	if st == nil {
		st = &widgetAnim{}
		a.widgetAnims[clk] = st
	}
	dt := a.frameDt
	if dt <= 0 {
		dt = 1.0 / 120.0
	}
	var hTarget, pTarget float32
	if clk.Hovered() {
		hTarget = 1
	}
	if clk.Pressed() {
		pTarget = 1
	}
	hStep := expApproach(&st.hover, hTarget, dt, 18.0, 0.004)
	pStep := expApproach(&st.press, pTarget, dt, 28.0, 0.004)
	if hStep || pStep {
		a.widgetAnimating = true
	}
	return st.hover, st.press
}

func (a *App) withSpringScale(gtx layout.Context, clk *widget.Clickable, hoverUp, pressDown float32, content layout.Widget) layout.Dimensions {
	if clk != nil {
		_, _ = a.animState(clk)
	}
	return content(gtx)
}

func (a *App) textTabButton(gtx layout.Context, pal ThemePalette, clk *widget.Clickable, label string, active bool, onClick func()) layout.Dimensions {
	if clk.Clicked(gtx) && onClick != nil {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hover, _ := a.animState(clk)
		fg := lerpNRGBA(pal.Muted, pal.Text, hover)
		if active {
			fg = pal.Accent
		}
		bg := scaleColorAlpha(pal.CardHover, hover*0.55)
		return drawBox(gtx, gtx.Dp(unit.Dp(7)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
			c := gtx
			c.Constraints.Min = image.Point{}
			macro := op.Record(c.Ops)
			dims := layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(c, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(a.th, unit.Sp(13), label)
				lbl.Color = fg
				if active {
					lbl.Font.Weight = font.SemiBold
				}
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			})
			call := macro.Stop()
			call.Add(gtx.Ops)
			if active && dims.Size.X > 0 {
				indW := dims.Size.X - gtx.Dp(unit.Dp(16))
				minW := gtx.Dp(unit.Dp(14))
				if minW > dims.Size.X {
					minW = dims.Size.X
				}
				if indW < minW {
					indW = minW
				}
				indH := gtx.Dp(unit.Dp(2.5))
				if indH < 2 {
					indH = 2
				}
				indR := gtx.Dp(unit.Dp(1.5))
				if indR < 1 {
					indR = 1
				}
				xOff := (dims.Size.X - indW) / 2
				yOff := dims.Size.Y - indH
				if yOff < 0 {
					yOff = 0
				}
				tStack := op.Offset(image.Pt(xOff, yOff)).Push(gtx.Ops)
				fillRoundRect(gtx.Ops, image.Pt(indW, indH), indR, pal.Accent)
				tStack.Pop()
			}
			return dims
		})
	})
}

func (a *App) segOptionButton(gtx layout.Context, pal ThemePalette, clk *widget.Clickable, label string, active bool, onClick func()) layout.Dimensions {
	if clk.Clicked(gtx) && onClick != nil {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hover, _ := a.animState(clk)
		bg := scaleColorAlpha(pal.CardHover, hover*0.85)
		fg := pal.Text
		if active {
			bg = pal.AccentSoft
			fg = pal.Accent
		}
		return drawBox(gtx, gtx.Dp(unit.Dp(8)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(7), Left: unit.Dp(11), Right: unit.Dp(11)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(a.th, unit.Sp(13), label)
				lbl.Color = fg
				if active {
					lbl.Font.Weight = font.SemiBold
				}
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			})
		})
	})
}

func (a *App) layoutAutoHideList(gtx layout.Context, pal ThemePalette, listState *widget.List, count int, elem layout.ListElement) layout.Dimensions {
	if a.listScrollAnims == nil {
		a.listScrollAnims = make(map[*widget.List]*listScrollState)
	}
	st := a.listScrollAnims[listState]
	if st == nil {
		st = &listScrollState{}
		a.listScrollAnims[listState] = st
	}
	now := gtx.Now
	dt := a.frameDt
	if dt <= 0 {
		dt = 1.0 / 60.0
	}
	activeScroll := listState.List.Dragging() || listState.Scrollbar.Dragging() || listState.Scrollbar.IndicatorHovered()
	if activeScroll {
		st.showUntil = now.Add(1100 * time.Millisecond)
	}
	targetAlpha := float32(0)
	if now.Before(st.showUntil) {
		targetAlpha = 1
	}
	if expApproach(&st.alpha, targetAlpha, dt, 14.0, 0.005) {
		a.widgetAnimating = true
		gtx.Execute(op.InvalidateCmd{})
	}
	if now.Before(st.showUntil) && !activeScroll {
		gtx.Execute(op.InvalidateCmd{At: st.showUntil})
	}

	ls := material.List(a.th, listState)
	ls.AnchorStrategy = material.Overlay
	ls.Track.Color = color.NRGBA{}
	ls.Indicator.MinorWidth = unit.Dp(4)
	ls.Indicator.CornerRadius = unit.Dp(2)
	ls.Track.MinorPadding = unit.Dp(2)
	if st.alpha <= 0.01 {
		ls.Indicator.Color = color.NRGBA{}
		ls.Indicator.HoverColor = color.NRGBA{}
	} else {
		ls.Indicator.Color = scaleColorAlpha(pal.Muted, 0.36*st.alpha)
		ls.Indicator.HoverColor = scaleColorAlpha(pal.Muted, 0.58*st.alpha)
	}

	dims := ls.Layout(gtx, count, elem)

	userScrolled := listState.List.ScrollDelta() != 0 ||
		listState.List.Dragging() ||
		listState.Scrollbar.Dragging() ||
		listState.Scrollbar.ScrollDistance() != 0
	if userScrolled || listState.Scrollbar.IndicatorHovered() {
		st.showUntil = now.Add(1100 * time.Millisecond)
		if userScrolled {
			a.lastPtrActivity = now
		}
		if st.alpha < 0.99 {
			a.widgetAnimating = true
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	return dims
}

func (a *App) iconComponentButton(gtx layout.Context, clk *widget.Clickable, ic *widget.Icon, dp unit.Dp, idleCol, hoverCol, activeCol, hoverBg color.NRGBA, active, showDot bool, onClick func()) layout.Dimensions {
	if clk.Clicked(gtx) && onClick != nil {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hover, _ := a.animState(clk)
		return a.withSpringScale(gtx, clk, 0.04, 0.08, func(gtx layout.Context) layout.Dimensions {
			boxDp := unit.Dp(30)
			if dp > 24 {
				boxDp = dp + 8
			}
			px := gtx.Dp(boxDp)
			sz := image.Pt(px, px)
			gtx.Constraints = layout.Exact(sz)
			if hover > 0.01 && hoverBg.A > 0 {
				fillRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(7)), scaleColorAlpha(hoverBg, hover))
			}
			qh := quantizeHover16(hover)
			col := lerpNRGBA(idleCol, hoverCol, qh)
			if active {
				bright := lerpNRGBA(activeCol, color.NRGBA{R: 255, G: 255, B: 255, A: activeCol.A}, 0.18)
				col = lerpNRGBA(activeCol, bright, qh)
			}
			layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return drawIcon(gtx, ic, dp, col)
			})
			if showDot && active {
				dotD := gtx.Dp(unit.Dp(4))
				if dotD < 3 {
					dotD = 3
				}
				dotX := (sz.X - dotD) / 2
				dotY := sz.Y - gtx.Dp(unit.Dp(4))
				if dotY+dotD > sz.Y {
					dotY = sz.Y - dotD
				}
				dotRect := image.Rect(dotX, dotY, dotX+dotD, dotY+dotD)
				paint.FillShape(gtx.Ops, activeCol, clip.Ellipse(dotRect).Op(gtx.Ops))
			}
			return layout.Dimensions{Size: sz}
		})
	})
}

func (a *App) lyricComponentButton(gtx layout.Context, clk *widget.Clickable, idleCol, hoverCol, activeCol, hoverBg color.NRGBA, active bool, onClick func()) layout.Dimensions {
	if clk.Clicked(gtx) && onClick != nil {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hover, _ := a.animState(clk)
		return a.withSpringScale(gtx, clk, 0.04, 0.08, func(gtx layout.Context) layout.Dimensions {
			px := gtx.Dp(unit.Dp(28))
			sz := image.Pt(px, px)
			gtx.Constraints = layout.Exact(sz)
			bgAlpha := hover
			if active {
				bgAlpha = 0.85
				if hover > bgAlpha {
					bgAlpha = hover
				}
			}
			if bgAlpha > 0.01 && hoverBg.A > 0 {
				fillRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(7)), scaleColorAlpha(hoverBg, bgAlpha))
			}
			col := lerpNRGBA(idleCol, hoverCol, hover)
			if active {
				col = activeCol
			}
			layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(a.th, unit.Sp(14), "词")
				lbl.Font.Weight = font.Bold
				lbl.Color = col
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			})
			return layout.Dimensions{Size: sz}
		})
	})
}

func (a *App) qualityComponentButton(gtx layout.Context, clk *widget.Clickable, text string, open bool, idleCol, hoverCol, activeCol, hoverBg color.NRGBA, onClick func()) layout.Dimensions {
	if clk.Clicked(gtx) && onClick != nil {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hover, _ := a.animState(clk)
		return a.withSpringScale(gtx, clk, 0.03, 0.07, func(gtx layout.Context) layout.Dimensions {
			h := gtx.Dp(unit.Dp(28))
			padX := gtx.Dp(unit.Dp(6))
			col := lerpNRGBA(idleCol, hoverCol, hover)
			if open {
				col = activeCol
			}
			c := gtx
			c.Constraints.Min = image.Point{}
			macro := op.Record(c.Ops)
			lbl := material.Label(a.th, unit.Sp(11), text)
			lbl.Font.Weight = font.Bold
			lbl.Color = col
			lbl.MaxLines = 1
			lblDims := lbl.Layout(c)
			call := macro.Stop()

			sz := image.Pt(lblDims.Size.X+padX*2, h)
			bgAlpha := hover
			if open {
				bgAlpha = 1
			}
			if bgAlpha > 0.01 && hoverBg.A > 0 {
				fillRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(7)), scaleColorAlpha(hoverBg, bgAlpha))
			}
			offY := (h - lblDims.Size.Y) / 2
			tStack := op.Offset(image.Pt(padX, offY)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			tStack.Pop()
			return layout.Dimensions{Size: sz}
		})
	})
}

func (a *App) pillButton(gtx layout.Context, pal ThemePalette, clk *widget.Clickable, text string, active bool, onClick func()) layout.Dimensions {
	if clk.Clicked(gtx) && onClick != nil {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hover, _ := a.animState(clk)
		return a.withSpringScale(gtx, clk, 0.02, 0.06, func(gtx layout.Context) layout.Dimensions {
			bg := lerpNRGBA(pal.InputBg, pal.CardHover, hover)
			fg := pal.Text
			border := pal.Border
			borderW := float32(1)
			if active {
				activeHover := lerpNRGBA(pal.Accent, color.NRGBA{R: 255, G: 255, B: 255, A: pal.Accent.A}, 0.14)
				bg = lerpNRGBA(pal.Accent, activeHover, hover)
				fg = pal.AccentFg
				border = color.NRGBA{}
				borderW = 0
			}
			return drawBox(gtx, gtx.Dp(unit.Dp(16)), bg, border, borderW, false, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(7), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(a.th, unit.Sp(13), text)
					lbl.Color = fg
					if active {
						lbl.Font.Weight = font.SemiBold
					}
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				})
			})
		})
	})
}

func (a *App) pillIconButton(gtx layout.Context, pal ThemePalette, clk *widget.Clickable, ic *widget.Icon, text string, active bool, onClick func()) layout.Dimensions {
	if clk.Clicked(gtx) && onClick != nil {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hover, _ := a.animState(clk)
		return a.withSpringScale(gtx, clk, 0.02, 0.06, func(gtx layout.Context) layout.Dimensions {
			bg := lerpNRGBA(pal.InputBg, pal.CardHover, hover)
			fg := pal.Text
			border := pal.Border
			borderW := float32(1)
			if active {
				activeHover := lerpNRGBA(pal.Accent, color.NRGBA{R: 255, G: 255, B: 255, A: pal.Accent.A}, 0.14)
				bg = lerpNRGBA(pal.Accent, activeHover, hover)
				fg = pal.AccentFg
				border = color.NRGBA{}
				borderW = 0
			}
			return drawBox(gtx, gtx.Dp(unit.Dp(16)), bg, border, borderW, false, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(7), Left: unit.Dp(12), Right: unit.Dp(13)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return drawIcon(gtx, ic, unit.Dp(16), fg)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(5)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(13), text)
							lbl.Color = fg
							if active {
								lbl.Font.Weight = font.SemiBold
							}
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
					)
				})
			})
		})
	})
}

func (a *App) iconButton(gtx layout.Context, pal ThemePalette, clk *widget.Clickable, ic *widget.Icon, dp unit.Dp, col color.NRGBA, active bool, onClick func()) layout.Dimensions {
	if clk.Clicked(gtx) && onClick != nil {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hover, _ := a.animState(clk)
		return a.withSpringScale(gtx, clk, 0.04, 0.08, func(gtx layout.Context) layout.Dimensions {
			bg := scaleColorAlpha(pal.CardHover, hover)
			if active {
				bg = lerpNRGBA(pal.AccentSoft, pal.CardHover, hover)
			}
			return drawBox(gtx, gtx.Dp(unit.Dp(7)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return drawIcon(gtx, ic, dp, col)
				})
			})
		})
	})
}

func (a *App) sectionTitle(gtx layout.Context, pal ThemePalette, title string, actionClk *widget.Clickable, actionTxt string) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(20), title)
			lbl.Font.Weight = font.Bold
			lbl.Color = pal.Text
			return lbl.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if actionClk == nil || actionTxt == "" {
				return layout.Dimensions{}
			}
			return actionClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(a.th, unit.Sp(13), actionTxt)
				lbl.Font.Weight = font.SemiBold
				lbl.Color = pal.Muted
				if actionClk.Hovered() {
					lbl.Color = pal.Accent
				}
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(2)}.Layout(gtx, lbl.Layout)
			})
		}),
	)
}

func quantizeHover16(h float32) float32 {
	if h <= 0.005 {
		return 0
	}
	if h >= 0.995 {
		return 1
	}
	return float32(math.Round(float64(h)*16)) / 16
}

type wrappedRowItem struct {
	x    int
	row  int
	call op.CallOp
	dims layout.Dimensions
}

func (a *App) layoutWrappedRow(gtx layout.Context, gapX, gapY unit.Dp, count int, item func(gtx layout.Context, i int) layout.Dimensions) layout.Dimensions {
	if count <= 0 {
		return layout.Dimensions{Size: gtx.Constraints.Min}
	}
	maxW := gtx.Constraints.Max.X
	gx := gtx.Dp(gapX)
	gy := gtx.Dp(gapY)

	var itemsBuf [32]wrappedRowItem
	items := itemsBuf[:0]
	var rowHeightsBuf [16]int
	rowHeights := rowHeightsBuf[:0]

	rowW := 0
	rowH := 0
	rowCount := 0
	maxRowW := 0
	for i := 0; i < count; i++ {
		c := gtx
		c.Constraints.Min = image.Point{}
		macro := op.Record(c.Ops)
		dims := item(c, i)
		call := macro.Stop()
		if rowCount > 0 && rowW+gx+dims.Size.X > maxW {
			rowHeights = append(rowHeights, rowH)
			if rowW > maxRowW {
				maxRowW = rowW
			}
			rowW = 0
			rowH = 0
			rowCount = 0
		}
		if rowCount > 0 {
			rowW += gx
		}
		rowIdx := len(rowHeights)
		items = append(items, wrappedRowItem{
			x:    rowW,
			row:  rowIdx,
			call: call,
			dims: dims,
		})
		rowW += dims.Size.X
		if dims.Size.Y > rowH {
			rowH = dims.Size.Y
		}
		if rowW > maxRowW {
			maxRowW = rowW
		}
		rowCount++
	}
	rowHeights = append(rowHeights, rowH)

	var rowYBuf [16]int
	rowY := rowYBuf[:0]
	y := 0
	for r, h := range rowHeights {
		if r > 0 {
			y += gy
		}
		rowY = append(rowY, y)
		y += h
	}

	for _, it := range items {
		pt := image.Pt(it.x, rowY[it.row]+(rowHeights[it.row]-it.dims.Size.Y)/2)
		t := op.Offset(pt).Push(gtx.Ops)
		it.call.Add(gtx.Ops)
		t.Pop()
	}
	return layout.Dimensions{Size: gtx.Constraints.Constrain(image.Pt(maxRowW, y))}
}

func gridColumnCount(gtx layout.Context) int {
	if isMobileLayout(gtx) || gtx.Constraints.Max.X < gtx.Dp(unit.Dp(540)) {
		return 2
	}
	if gtx.Constraints.Max.X >= gtx.Dp(unit.Dp(1260)) {
		return 6
	}
	if gtx.Constraints.Max.X >= gtx.Dp(unit.Dp(980)) {
		return 5
	}
	if gtx.Constraints.Max.X >= gtx.Dp(unit.Dp(720)) {
		return 4
	}
	return 3
}

func (a *App) inlineMsg(gtx layout.Context, pal ThemePalette, txt string) layout.Dimensions {
	lbl := material.Label(a.th, unit.Sp(13), txt)
	lbl.Color = pal.Muted
	return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(10)}.Layout(gtx, lbl.Layout)
}

func (a *App) centerMsg(gtx layout.Context, pal ThemePalette, txt string) layout.Dimensions {
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(a.th, unit.Sp(15), txt)
		lbl.Color = pal.Muted
		return lbl.Layout(gtx)
	})
}

func (a *App) centerLoginPrompt(gtx layout.Context, pal ThemePalette, txt string) layout.Dimensions {
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(a.th, unit.Sp(15), txt)
				lbl.Color = pal.Muted
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.pillButton(gtx, pal, &a.btnCenterLogin, "立即登录", true, func() {
					a.startQRModal()
				})
			}),
		)
	})
}

func (a *App) layoutLoginTextField(gtx layout.Context, pal ThemePalette, ed *widget.Editor, hint string, prefix string) layout.Dimensions {
	fieldH := gtx.Dp(unit.Dp(40))
	borderCol := pal.Border
	if gtx.Focused(ed) {
		borderCol = pal.Accent
	}
	boxGtx := gtx
	boxGtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, fieldH)
	boxGtx.Constraints.Max.Y = fieldH
	return drawBox(boxGtx, gtx.Dp(unit.Dp(10)), pal.InputBg, borderCol, 1, true, func(gtx layout.Context) layout.Dimensions {
		return layoutFixedHeightRow(gtx, fieldH, layout.W, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if prefix == "" {
							return layout.Dimensions{}
						}
						lbl := material.Label(a.th, unit.Sp(13.5), prefix)
						lbl.Color = pal.Muted
						lbl.Font.Weight = font.Medium
						return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, lbl.Layout)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						e := material.Editor(a.th, ed, hint)
						e.TextSize = unit.Sp(13.5)
						e.Color = pal.Text
						e.HintColor = pal.Muted
						return e.Layout(gtx)
					}),
				)
			})
		})
	})
}

func (a *App) layoutQRModal(gtx layout.Context, v frameView) layout.Dimensions {
	a.initLoginModalWidgets()
	for {
		ev, ok := a.loginCaptchaEd.Update(gtx)
		if !ok {
			break
		}
		if _, isSub := ev.(widget.SubmitEvent); isSub && v.loginTab == loginTabCaptcha {
			a.submitDirectLogin()
		}
	}
	for {
		ev, ok := a.loginPasswordEd.Update(gtx)
		if !ok {
			break
		}
		if _, isSub := ev.(widget.SubmitEvent); isSub && v.loginTab == loginTabPassword {
			a.submitDirectLogin()
		}
	}

	now := gtx.Now
	if now.IsZero() {
		now = time.Now()
	}
	cooldownSec := 0
	if v.captchaCooldownUntil.After(now) {
		cooldownSec = int(math.Ceil(v.captchaCooldownUntil.Sub(now).Seconds()))
		if cooldownSec < 1 {
			cooldownSec = 1
		}
		gtx.Execute(op.InvalidateCmd{At: now.Add(time.Second)})
	}

	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		modalW := clampModalDim(gtx, gtx.Dp(unit.Dp(380)), gtx.Constraints.Max.X, unit.Dp(260), unit.Dp(32))
		maxH := gtx.Constraints.Max.Y - gtx.Dp(unit.Dp(24))
		if maxH < gtx.Dp(unit.Dp(200)) {
			maxH = gtx.Constraints.Max.Y
		}
		gtx.Constraints.Max.X = modalW
		gtx.Constraints.Max.Y = maxH
		padH := unit.Dp(22)
		if modalW < gtx.Dp(unit.Dp(330)) {
			padH = unit.Dp(16)
		}
		return a.withPointerBlocker(gtx, &a.modalCardBlockTag, func(gtx layout.Context) layout.Dimensions {
			return drawBox(gtx, gtx.Dp(unit.Dp(16)), v.pal.Bg, v.pal.Border, 1, false, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(20), Bottom: unit.Dp(20), Left: padH, Right: padH}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					ls := material.List(a.th, &a.loginModalList)
					ls.AnchorStrategy = material.Overlay
					ls.Track.Color = color.NRGBA{}
					ls.Indicator.Color = color.NRGBA{}
					ls.Indicator.HoverColor = color.NRGBA{}
					return ls.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						tabTitles := [3]string{"验证码登录", "密码登录", "扫码登录"}
						tabH := gtx.Dp(unit.Dp(36))
						return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(17), "登录网易云音乐")
								lbl.Font.Weight = font.Bold
								lbl.Color = v.pal.Text
								return lbl.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								barGtx := gtx
								barGtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, tabH)
								barGtx.Constraints.Max.Y = tabH
								return drawBox(barGtx, gtx.Dp(unit.Dp(10)), v.pal.Card, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(3), Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										innerH := max(1, tabH-gtx.Dp(unit.Dp(6)))
										var tabChildren [3]layout.FlexChild
										for i := 0; i < 3; i++ {
											idx := i
											active := v.loginTab == idx
											clk := &a.btnLoginTabs[idx]
											tabChildren[idx] = layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
												if clk.Clicked(gtx) {
													a.switchLoginTab(idx)
												}
												return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													bg := color.NRGBA{}
													fg := v.pal.Muted
													weight := font.Medium
													if active {
														bg = v.pal.Accent
														fg = v.pal.AccentFg
														weight = font.SemiBold
													}
													pillGtx := gtx
													pillGtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, innerH)
													pillGtx.Constraints.Max.Y = innerH
													return drawBox(pillGtx, gtx.Dp(unit.Dp(7)), bg, color.NRGBA{}, 0, false, func(gtx layout.Context) layout.Dimensions {
														return layoutFixedHeightRow(gtx, innerH, layout.Center, func(gtx layout.Context) layout.Dimensions {
															lbl := material.Label(a.th, unit.Sp(12.5), tabTitles[idx])
															lbl.Color = fg
															lbl.Font.Weight = weight
															lbl.MaxLines = 1
															return lbl.Layout(gtx)
														})
													})
												})
											})
										}
										return layoutFixedHeightRow(gtx, innerH, layout.Center, func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, tabChildren[:]...)
										})
									})
								})
							}),
							layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								switch v.loginTab {
								case loginTabCaptcha:
									sendText := "获取验证码"
									sendEnabled := !v.captchaSending && cooldownSec == 0
									if v.captchaSending {
										sendText = "发送中..."
									} else if cooldownSec > 0 {
										sendText = fmt.Sprintf("%ds 后重试", cooldownSec)
									}
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													ccGtx := gtx
													ccW := gtx.Dp(unit.Dp(68))
													ccGtx.Constraints.Min.X = ccW
													ccGtx.Constraints.Max.X = ccW
													return a.layoutLoginTextField(ccGtx, v.pal, &a.loginCountryEd, "86", "+")
												}),
												layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
												layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
													return a.layoutLoginTextField(gtx, v.pal, &a.loginPhoneEd, "输入手机号", "")
												}),
											)
										}),
										layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											btnH := gtx.Dp(unit.Dp(40))
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
												layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
													dims := a.layoutLoginTextField(gtx, v.pal, &a.loginCaptchaEd, "短信验证码", "")
													a.lastLoginCaptchaFieldW = dims.Size.X
													return dims
												}),
												layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													if sendEnabled && a.btnSendCaptcha.Clicked(gtx) {
														a.sendLoginCaptcha()
													}
													return a.btnSendCaptcha.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
														bg := v.pal.AccentSoft
														fg := v.pal.Accent
														if !sendEnabled {
															bg = v.pal.Card
															fg = v.pal.Muted
														}
														btnGtx := gtx
														btnGtx.Constraints.Min = image.Pt(0, btnH)
														btnGtx.Constraints.Max.Y = btnH
														return drawBox(btnGtx, gtx.Dp(unit.Dp(10)), bg, v.pal.Border, 1, false, func(gtx layout.Context) layout.Dimensions {
															gtx.Constraints.Min = image.Pt(0, btnH)
															return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
																return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
																	lbl := material.Label(a.th, unit.Sp(12.5), sendText)
																	lbl.Color = fg
																	lbl.Font.Weight = font.Medium
																	lbl.MaxLines = 1
																	return lbl.Layout(gtx)
																})
															})
														})
													})
												}),
											)
										}),
									)
								case loginTabPassword:
									showCountry := !strings.Contains(a.loginAccountEd.Text(), "@")
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											if !showCountry {
												return a.layoutLoginTextField(gtx, v.pal, &a.loginAccountEd, "输入手机号或邮箱", "")
											}
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													ccGtx := gtx
													ccW := gtx.Dp(unit.Dp(68))
													ccGtx.Constraints.Min.X = ccW
													ccGtx.Constraints.Max.X = ccW
													return a.layoutLoginTextField(ccGtx, v.pal, &a.loginCountryEd, "86", "+")
												}),
												layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
												layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
													return a.layoutLoginTextField(gtx, v.pal, &a.loginAccountEd, "输入手机号或邮箱", "")
												}),
											)
										}),
										layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return a.layoutLoginTextField(gtx, v.pal, &a.loginPasswordEd, "输入登录密码", "")
										}),
									)
								default: // loginTabQR
									return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											qrSide := gtx.Dp(unit.Dp(196))
											sz := image.Pt(qrSide, qrSide)
											gtx.Constraints = layout.Exact(sz)
											if v.qrReady {
												defer clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(unit.Dp(10))).Push(gtx.Ops).Pop()
												return widget.Image{Src: v.qrOp, Fit: widget.Contain, Position: layout.Center}.Layout(gtx)
											}
											fillRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(10)), v.pal.Card)
											return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												lbl := material.Label(a.th, unit.Sp(13), "生成二维码中...")
												lbl.Color = v.pal.Muted
												return lbl.Layout(gtx)
											})
										}),
										layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(a.th, unit.Sp(12.5), v.qrStatus)
											lbl.Color = v.pal.Accent
											lbl.Alignment = text.Middle
											return lbl.Layout(gtx)
										}),
									)
								}
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if v.loginTab == loginTabQR {
									return layout.Dimensions{}
								}
								msg := v.loginErrMsg
								col := v.pal.Danger
								if msg == "" && v.loginInfoMsg != "" {
									msg = v.loginInfoMsg
									col = v.pal.Accent
								}
								if msg == "" {
									return layout.Spacer{Height: unit.Dp(14)}.Layout(gtx)
								}
								return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(12), msg)
									lbl.Color = col
									return lbl.Layout(gtx)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if v.loginTab == loginTabQR {
									showRefresh := strings.Contains(v.qrStatus, "过期") || strings.Contains(v.qrStatus, "失败")
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return a.pillButton(gtx, v.pal, &a.btnCloseQR, "关闭", false, func() {
												a.closeQRModal()
											})
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											if !showRefresh {
												return layout.Dimensions{}
											}
											return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return a.pillButton(gtx, v.pal, &a.btnQRRefresh, "刷新二维码", true, func() {
													a.startQRPolling()
												})
											})
										}),
									)
								}
								submitLabel := "登录"
								if v.loginSubmitting {
									submitLabel = "登录中..."
								}
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceStart}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.pillButton(gtx, v.pal, &a.btnCloseQR, "关闭", false, func() {
											a.closeQRModal()
										})
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return a.pillButton(gtx, v.pal, &a.btnLoginSubmit, submitLabel, !v.loginSubmitting, func() {
											if !v.loginSubmitting {
												a.submitDirectLogin()
											}
										})
									}),
								)
							}),
						)
					})
				})
			})
		})
	})
}

func (a *App) layoutCreatePlaylistModal(gtx layout.Context, v frameView) layout.Dimensions {
	for {
		ev, ok := a.createPlEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isSub := ev.(widget.SubmitEvent); isSub {
			a.createPlaylist(a.createPlEditor.Text(), a.createPlPrivate)
		}
	}
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		w := clampModalDim(gtx, gtx.Dp(unit.Dp(360)), gtx.Constraints.Max.X, unit.Dp(240), unit.Dp(24))
		gtx.Constraints.Max.X = w
		return a.withPointerBlocker(gtx, &a.modalCardBlockTag, func(gtx layout.Context) layout.Dimensions {
			return drawBox(gtx, gtx.Dp(unit.Dp(14)), v.pal.Bg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(20), Bottom: unit.Dp(20), Left: unit.Dp(22), Right: unit.Dp(22)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(17), "新建歌单")
							lbl.Font.Weight = font.Bold
							lbl.Color = v.pal.Text
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return drawBox(gtx, gtx.Dp(unit.Dp(8)), v.pal.InputBg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(9), Bottom: unit.Dp(9), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									ed := material.Editor(a.th, &a.createPlEditor, "输入歌单名称")
									ed.Color = v.pal.Text
									ed.HintColor = v.pal.Muted
									ed.TextSize = unit.Sp(14)
									return ed.Layout(gtx)
								})
							})
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillButton(gtx, v.pal, &a.btnCreatePlPrivate, "设为隐私歌单", a.createPlPrivate, func() {
								a.createPlPrivate = !a.createPlPrivate
							})
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceStart}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.pillButton(gtx, v.pal, &a.btnCreatePlCancel, "取消", false, func() {
										a.createPlVisible = false
									})
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := "创建"
									if v.createPlSubmitting {
										lbl = "创建中..."
									}
									return a.pillButton(gtx, v.pal, &a.btnCreatePlSubmit, lbl, true, func() {
										a.createPlaylist(a.createPlEditor.Text(), a.createPlPrivate)
									})
								}),
							)
						}),
					)
				})
			})
		})
	})
}

func (a *App) layoutAddPlaylistModal(gtx layout.Context, v frameView) layout.Dimensions {
	if a.addTargetTrack == nil {
		return layout.Dimensions{}
	}
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		w := clampModalDim(gtx, gtx.Dp(unit.Dp(360)), gtx.Constraints.Max.X, unit.Dp(240), unit.Dp(24))
		h := clampModalDim(gtx, gtx.Dp(unit.Dp(400)), gtx.Constraints.Max.Y, unit.Dp(220), unit.Dp(24))
		gtx.Constraints.Max = image.Pt(w, h)
		return a.withPointerBlocker(gtx, &a.modalCardBlockTag, func(gtx layout.Context) layout.Dimensions {
			return drawBox(gtx, gtx.Dp(unit.Dp(14)), v.pal.Bg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(18), Bottom: unit.Dp(16), Left: unit.Dp(20), Right: unit.Dp(20)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if len(a.addPlClicks) != len(v.playlists) {
						a.addPlClicks = make([]widget.Clickable, len(v.playlists))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(16), "添加到歌单 · "+a.addTargetTrack.Name)
							lbl.Font.Weight = font.Bold
							lbl.Color = v.pal.Text
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							ls := material.List(a.th, &a.addPlList)
							return ls.Layout(gtx, len(v.playlists), func(gtx layout.Context, i int) layout.Dimensions {
								pl := v.playlists[i]
								clk := &a.addPlClicks[i]
								if clk.Clicked(gtx) && a.addTargetTrack != nil {
									tid := a.addTargetTrack.ID
									a.addTargetTrack = nil
									a.manipulatePlaylist("add", pl.ID, tid)
								}
								return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										bg := color.NRGBA{}
										if clk.Hovered() {
											bg = v.pal.Card
										}
										return drawBox(gtx, gtx.Dp(unit.Dp(8)), bg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
											return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												lbl := material.Label(a.th, unit.Sp(14), pl.Name)
												lbl.Color = v.pal.Text
												lbl.MaxLines = 1
												return lbl.Layout(gtx)
											})
										})
									})
								})
							})
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillButton(gtx, v.pal, &a.btnCloseAddPl, "取消", false, func() {
								a.addTargetTrack = nil
							})
						}),
					)
				})
			})
		})
	})
}

func (a *App) modeIcon(m string) *widget.Icon {
	switch m {
	case "list":
		return a.icons.PlaylistPlay
	case "single":
		return a.icons.RepeatOne
	case "shuffle":
		return a.icons.Shuffle
	default: // "loop"
		return a.icons.Repeat
	}
}

var cacheMaxPresets = []struct {
	label string
	mb    int64
}{
	{"不限制", -1},
	{"关闭", 0},
	{"512 MB", 512},
	{"1 GB", 1024},
	{"2 GB", 2048},
	{"4 GB", 4096},
	{"8 GB", 8192},
}

func formatCacheBytes(b int64) string {
	switch {
	case b >= 1024*1024*1024:
		return fmt.Sprintf("%.2f GB", float64(b)/(1024*1024*1024))
	case b >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(b)/(1024*1024))
	case b >= 1024:
		return fmt.Sprintf("%.0f KB", float64(b)/1024)
	default:
		return "0 MB"
	}
}

func (a *App) layoutCacheSettingsCard(gtx layout.Context, v frameView) layout.Dimensions {
	snap := v.snap
	if snap.CacheDir != "" && snap.CacheDir != a.lastSyncedCacheDir {
		a.cacheDirEditor.SetText(snap.CacheDir)
		a.lastSyncedCacheDir = snap.CacheDir
	}
	if !a.hasSyncedCacheMax || snap.CacheMaxMB != a.lastSyncedCacheMax {
		a.cacheMaxEditor.SetText(strconv.FormatInt(snap.CacheMaxMB, 10))
		a.lastSyncedCacheMax = snap.CacheMaxMB
		a.hasSyncedCacheMax = true
	}
	for {
		ev, ok := a.cacheDirEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isSub := ev.(widget.SubmitEvent); isSub {
			a.applyCacheDirText(a.cacheDirEditor.Text())
		}
	}
	for {
		ev, ok := a.cacheMaxEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isSub := ev.(widget.SubmitEvent); isSub {
			a.applyCacheMaxText(a.cacheMaxEditor.Text())
		}
	}

	return a.settingsCard(gtx, v.pal, "缓存", func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.settingsRow(gtx, v.pal, "已占用", func(gtx layout.Context) layout.Dimensions {
					usedChildren := []layout.FlexChild{
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(13), fmt.Sprintf("%s · %d 首", formatCacheBytes(snap.CacheUsedBytes), snap.CacheFiles))
							lbl.Color = v.pal.Muted
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillButton(gtx, v.pal, &a.btnCacheClear, "清空", false, func() {
								a.sendControl(protocol.ControlRequest{Action: "clear_cache"})
							})
						}),
					}
					if runtime.GOOS != "android" {
						usedChildren = append(usedChildren,
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, v.pal, &a.btnCacheDirOpen, "打开", false, func() {
									dir := snap.CacheDir
									go func() {
										if err := platformOpenFolder(dir); err != nil {
											a.setError("打开目录失败: " + err.Error())
										}
									}()
								})
							}),
						)
					}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, usedChildren...)
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.settingsRow(gtx, v.pal, "目录", func(gtx layout.Context) layout.Dimensions {
					var dirChildren []layout.FlexChild
					if runtime.GOOS != "android" {
						dirChildren = append(dirChildren,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, v.pal, &a.btnCacheDirBrowse, "浏览", false, func() {
									a.browseCacheFolder(snap.CacheDir)
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						)
					}
					dirChildren = append(dirChildren,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillButton(gtx, v.pal, &a.btnCacheDirApply, "应用", false, func() {
								a.applyCacheDirText(a.cacheDirEditor.Text())
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillButton(gtx, v.pal, &a.btnCacheDirDefault, "默认", false, func() {
								a.sendControl(protocol.ControlRequest{
									Action:   "set_cache_config",
									CacheDir: config.DefaultCacheDir(),
								})
							})
						}),
					)
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, dirChildren...)
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return drawBox(gtx, gtx.Dp(unit.Dp(8)), v.pal.InputBg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						ed := material.Editor(a.th, &a.cacheDirEditor, "缓存目录路径")
						ed.Color = v.pal.Text
						ed.HintColor = v.pal.Muted
						ed.TextSize = unit.Sp(13)
						return ed.Layout(gtx)
					})
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.settingsRow(gtx, v.pal, "上限", func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							w := gtx.Dp(unit.Dp(84))
							gtx.Constraints.Min.X = w
							gtx.Constraints.Max.X = w
							return drawBox(gtx, gtx.Dp(unit.Dp(8)), v.pal.InputBg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									ed := material.Editor(a.th, &a.cacheMaxEditor, "MB")
									ed.Color = v.pal.Text
									ed.HintColor = v.pal.Muted
									ed.TextSize = unit.Sp(13)
									return ed.Layout(gtx)
								})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(12), "MB")
							lbl.Color = v.pal.Muted
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillButton(gtx, v.pal, &a.btnCacheMaxApply, "应用", false, func() {
								a.applyCacheMaxText(a.cacheMaxEditor.Text())
							})
						}),
					)
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), len(cacheMaxPresets), func(gtx layout.Context, i int) layout.Dimensions {
					p := cacheMaxPresets[i]
					return a.segOptionButton(gtx, v.pal, &a.cacheMaxClicks[i], p.label, snap.CacheMaxMB == p.mb, func() {
						mb := p.mb
						a.sendControl(protocol.ControlRequest{
							Action:     "set_cache_config",
							CacheMaxMB: &mb,
						})
					})
				})
			}),
		)
	})
}

var (
	lyricSizePresetVals  = [4]float32{18, 24, 32, 40}
	lyricWidthPresetVals = [3]int{800, 1100, 1400}
	lyricWeightOptions   = [6]struct {
		weight int
		label  string
	}{
		{300, "细体"},
		{400, "常规"},
		{500, "中等"},
		{600, "半粗"},
		{700, "粗体"},
		{900, "特粗"},
	}
	lyricQuickFonts = [5]struct {
		label  string
		family string
	}{
		{"微软雅黑", "Microsoft YaHei UI"},
		{"等线", "DengXian"},
		{"黑体", "SimHei"},
		{"楷体", "KaiTi"},
		{"Segoe UI", "Segoe UI"},
	}
	lyricQuickFontsLinux = [5]struct {
		label  string
		family string
	}{
		{"思源黑体", "Noto Sans CJK SC"},
		{"Source Han", "Source Han Sans SC"},
		{"文泉驿微米黑", "WenQuanYi Micro Hei"},
		{"Noto Sans", "Noto Sans SC"},
		{"DejaVu", "DejaVu Sans"},
	}
	lyricQuickFontsDarwin = [5]struct {
		label  string
		family string
	}{
		{"苹方", "PingFang SC"},
		{"冬青黑体", "Hiragino Sans GB"},
		{"华文黑体", "STHeiti"},
		{"宋体", "Songti SC"},
		{"SF Pro", "SF Pro"},
	}
	lyricColorTargetLabels = [4]string{"已唱", "文字", "副行", "描边"}
	lyricColorSwatches     = [10]struct {
		hex   string
		label string
	}{
		{"#38BDF8", "天蓝"},
		{"#335EEA", "海蓝"},
		{"#EC4899", "绯粉"},
		{"#EF4444", "朱红"},
		{"#F59E0B", "琥珀"},
		{"#10B981", "翠绿"},
		{"#A855F7", "紫罗兰"},
		{"#F8FAFC", "纯白"},
		{"#CBD5E1", "浅灰"},
		{"#080C14", "墨黑"},
	}
)

func (a *App) menuBarWidthRow(gtx layout.Context, pal ThemePalette, snap protocol.PlayerSnapshot) layout.Dimensions {
	width := snap.MenuBarWidth
	if width == 0 {
		width = config.DefaultMenuBarWidth
	}
	if a.lastMenuWidth != width {
		a.menuWidthEditor.SetText(strconv.Itoa(width))
		a.lastMenuWidth = width
	}
	apply := func() {
		n, err := strconv.Atoi(a.menuWidthEditor.Text())
		if err != nil || n < config.MinMenuBarWidth || n > config.MaxMenuBarWidth {
			a.setError(fmt.Sprintf("菜单栏歌词宽度请输入 %d–%d 之间的整数（pt）", config.MinMenuBarWidth, config.MaxMenuBarWidth))
			return
		}
		fixed := true
		a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", MenuBarFixed: &fixed, MenuBarWidth: n})
	}
	for {
		ev, ok := a.menuWidthEditor.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			apply()
		}
	}
	return a.settingsRow(gtx, pal, "菜单栏歌词宽度", func(gtx layout.Context) layout.Dimensions {
		return a.layoutWrappedRow(gtx, 6, 6, 5, func(gtx layout.Context, i int) layout.Dimensions {
			switch i {
			case 0:
				return a.segOptionButton(gtx, pal, &a.btnMenuAuto, "自适应", !snap.MenuBarFixed, func() {
					fixed := false
					a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", MenuBarFixed: &fixed})
				})
			case 1:
				return a.segOptionButton(gtx, pal, &a.btnMenuFixed, "固定", snap.MenuBarFixed, apply)
			case 2:
				w := min(gtx.Dp(72), gtx.Constraints.Max.X)
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
				return drawBox(gtx, gtx.Dp(8), pal.InputBg, pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 6, Bottom: 6, Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						ed := material.Editor(a.th, &a.menuWidthEditor, strconv.Itoa(config.DefaultMenuBarWidth))
						ed.TextSize, ed.Color, ed.HintColor = 13, pal.Text, pal.Muted
						return ed.Layout(gtx)
					})
				})
			case 3:
				lbl := material.Label(a.th, 13, "pt")
				lbl.Color = pal.Muted
				return lbl.Layout(gtx)
			default:
				return a.pillButton(gtx, pal, &a.btnMenuApply, "应用", false, apply)
			}
		})
	})
}

func (a *App) layoutDesktopLyricSettingsCard(gtx layout.Context, v frameView) layout.Dimensions {
	snap := v.snap
	curSize := snap.LyricFontSize
	if curSize <= 0 {
		curSize = 24
	}
	curWidth := snap.LyricWidth
	if curWidth <= 0 {
		curWidth = 1100
	}
	curFamily := strings.TrimSpace(snap.LyricFontFamily)
	if curFamily == "" {
		switch runtime.GOOS {
		case "windows":
			curFamily = "Microsoft YaHei UI"
		case "darwin":
			curFamily = "PingFang SC"
		default:
			curFamily = "Noto Sans CJK SC"
		}
	}
	quickFonts := lyricQuickFonts
	if runtime.GOOS == "linux" {
		quickFonts = lyricQuickFontsLinux
	} else if runtime.GOOS == "darwin" {
		quickFonts = lyricQuickFontsDarwin
		if strings.EqualFold(curFamily, "Microsoft YaHei UI") {
			curFamily = "PingFang SC"
		}
	}
	curWeight := config.NormalizeFontWeight(snap.LyricFontWeight)
	if snap.LyricFontWeight <= 0 {
		curWeight = 700
	}
	target := v.lyricColorTarget
	if target < 0 || target >= 4 {
		target = 0
	}
	targetColors := [4]string{
		config.NormalizeHexColor(snap.LyricHighlightColor, "#38BDF8"),
		config.NormalizeHexColor(snap.LyricNormalColor, "#F8FAFC"),
		config.NormalizeHexColor(snap.LyricSubColor, "#CBD5E1"),
		config.NormalizeHexColor(snap.LyricOutlineColor, "#080C14"),
	}
	curHex := targetColors[target]
	if target != a.lastSyncedHexTarget || curHex != a.lastSyncedHexVal {
		a.lyricColorEditor.SetText(curHex)
		a.lastSyncedHexTarget = target
		a.lastSyncedHexVal = curHex
	}
	for {
		ev, ok := a.lyricColorEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isSub := ev.(widget.SubmitEvent); isSub {
			norm := config.NormalizeHexColor(a.lyricColorEditor.Text(), "")
			if norm == "" {
				a.setError("颜色格式需为 #RRGGBB")
			} else {
				a.sendLyricColor(target, norm)
			}
		}
	}

	return a.settingsCard(gtx, v.pal, "桌面歌词", func(gtx layout.Context) layout.Dimensions {
		needPerm := runtime.GOOS == "android" && !platformHasOverlayPermission()
		isDarwin := runtime.GOOS == "darwin"
		nTopBtns := 5
		if needPerm || isDarwin {
			nTopBtns = 6
		}
		rows := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), nTopBtns, func(gtx layout.Context, i int) layout.Dimensions {
					if isDarwin && i == 1 {
						return a.segOptionButton(gtx, v.pal, &a.btnSetMenuBar, "菜单栏", snap.MenuBarLyricEnabled, func() {
							next := !snap.MenuBarLyricEnabled
							a.sendControl(protocol.ControlRequest{Action: "lyric_menu_bar", Enabled: &next})
						})
					}
					idx := i
					if isDarwin && i > 1 {
						idx = i - 1
					}
					switch idx {
					case 0:
						return a.segOptionButton(gtx, v.pal, &a.btnSetEnabled, "显示", snap.LyricEnabled, func() {
							next := !snap.LyricEnabled
							a.sendControl(protocol.ControlRequest{Action: "lyric_enabled", Enabled: &next})
						})
					case 1:
						return a.segOptionButton(gtx, v.pal, &a.btnSetLock, "锁定", snap.LyricLocked, func() {
							a.sendControl(protocol.ControlRequest{Action: "lyric_lock"})
						})
					case 2:
						return a.segOptionButton(gtx, v.pal, &a.btnSetDouble, "双行", snap.DoubleLine, func() {
							a.sendControl(protocol.ControlRequest{Action: "lyric_double_line"})
						})
					case 3:
						return a.segOptionButton(gtx, v.pal, &a.btnSetTriple, "三击", snap.TripleClick, func() {
							a.sendControl(protocol.ControlRequest{Action: "lyric_triple_click"})
						})
					case 4:
						return a.pillButton(gtx, v.pal, &a.btnSetResetTop, "归位", false, func() {
							a.sendControl(protocol.ControlRequest{Action: "lyric_reset_top"})
						})
					default:
						return a.pillButton(gtx, v.pal, &a.btnSetOverlayPerm, "授予悬浮窗权限", true, func() {
							platformRequestOverlayPermission()
						})
					}
				})
			}),
		}
		if isDarwin {
			rows = append(rows, layout.Rigid(layout.Spacer{Height: 12}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.menuBarWidthRow(gtx, v.pal, snap)
				}))
		}
		rows = append(rows,
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.settingsRow(gtx, v.pal, "偏移", func(gtx layout.Context) layout.Dimensions {
					return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), 4, func(gtx layout.Context, i int) layout.Dimensions {
						switch i {
						case 0:
							lbl := material.Label(a.th, unit.Sp(13), fmt.Sprintf("%+.1fs", float64(snap.OffsetMs)/1000.0))
							lbl.Color = v.pal.Muted
							return lbl.Layout(gtx)
						case 1:
							return a.segOptionButton(gtx, v.pal, &a.btnOffsetMinus, "-0.5s", false, func() {
								a.sendControl(protocol.ControlRequest{Action: "lyric_offset", DeltaMs: -500})
							})
						case 2:
							return a.segOptionButton(gtx, v.pal, &a.btnOffsetPlus, "+0.5s", false, func() {
								a.sendControl(protocol.ControlRequest{Action: "lyric_offset", DeltaMs: 500})
							})
						default:
							return a.segOptionButton(gtx, v.pal, &a.btnOffsetReset, "归零", false, func() {
								if snap.OffsetMs != 0 {
									a.sendControl(protocol.ControlRequest{Action: "lyric_offset", DeltaMs: -snap.OffsetMs})
								}
							})
						}
					})
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.settingsRow(gtx, v.pal, "字号", func(gtx layout.Context) layout.Dimensions {
					return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), 3+len(lyricSizePresetVals), func(gtx layout.Context, i int) layout.Dimensions {
						switch i {
						case 0:
							return a.segOptionButton(gtx, v.pal, &a.btnLyricSizeMinus, "-", false, func() {
								next := curSize - 2
								if next < 12 {
									next = 12
								}
								a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", LyricFontSize: next})
							})
						case 1:
							lbl := material.Label(a.th, unit.Sp(13), fmt.Sprintf("%.0f px", curSize))
							lbl.Color = v.pal.Muted
							return lbl.Layout(gtx)
						case 2:
							return a.segOptionButton(gtx, v.pal, &a.btnLyricSizePlus, "+", false, func() {
								next := curSize + 2
								if next > 72 {
									next = 72
								}
								a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", LyricFontSize: next})
							})
						default:
							idx := i - 3
							val := lyricSizePresetVals[idx]
							return a.segOptionButton(gtx, v.pal, &a.lyricSizePresets[idx], fmt.Sprintf("%.0f", val), math.Abs(float64(curSize-val)) < 0.5, func() {
								a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", LyricFontSize: val})
							})
						}
					})
				})
			}),
		)
		if runtime.GOOS != "android" {
			rows = append(rows,
				layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.settingsRow(gtx, v.pal, "宽度", func(gtx layout.Context) layout.Dimensions {
						return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), 3+len(lyricWidthPresetVals), func(gtx layout.Context, i int) layout.Dimensions {
							switch i {
							case 0:
								return a.segOptionButton(gtx, v.pal, &a.btnLyricWidthMinus, "-100", false, func() {
									next := curWidth - 100
									if next < 400 {
										next = 400
									}
									a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", LyricWidth: next})
								})
							case 1:
								lbl := material.Label(a.th, unit.Sp(13), fmt.Sprintf("%d px", curWidth))
								lbl.Color = v.pal.Muted
								return lbl.Layout(gtx)
							case 2:
								return a.segOptionButton(gtx, v.pal, &a.btnLyricWidthPlus, "+100", false, func() {
									next := curWidth + 100
									if next > 2400 {
										next = 2400
									}
									a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", LyricWidth: next})
								})
							default:
								idx := i - 3
								val := lyricWidthPresetVals[idx]
								return a.segOptionButton(gtx, v.pal, &a.lyricWidthPresets[idx], strconv.Itoa(val), curWidth == val, func() {
									a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", LyricWidth: val})
								})
							}
						})
					})
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.settingsRow(gtx, v.pal, "粗细", func(gtx layout.Context) layout.Dimensions {
						return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), len(lyricWeightOptions), func(gtx layout.Context, i int) layout.Dimensions {
							o := lyricWeightOptions[i]
							return a.segOptionButton(gtx, v.pal, &a.lyricWeightClicks[i], o.label, curWeight == o.weight, func() {
								a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", LyricFontWeight: o.weight})
							})
						})
					})
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.settingsRow(gtx, v.pal, "字体", func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(13), curFamily)
								lbl.Color = v.pal.Muted
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, v.pal, &a.btnLyricFontPicker, "选择字体", false, func() {
									a.openFontPicker(curFamily, "lyric")
								})
							}),
						)
					})
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), len(quickFonts), func(gtx layout.Context, i int) layout.Dimensions {
						qf := quickFonts[i]
						return a.segOptionButton(gtx, v.pal, &a.lyricFontQuick[i], qf.label, strings.EqualFold(curFamily, qf.family), func() {
							a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", LyricFontFamily: qf.family})
						})
					})
				}),
			)
		}
		curOutlineW := snap.LyricOutlineWidth
		if curOutlineW < 1 || curOutlineW > 5 {
			curOutlineW = 2
		}
		outlineCount := 2
		if runtime.GOOS != "android" {
			outlineCount = 7
		}
		rows = append(rows,
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.settingsRow(gtx, v.pal, "描边", func(gtx layout.Context) layout.Dimensions {
					return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), outlineCount, func(gtx layout.Context, i int) layout.Dimensions {
						switch i {
						case 0:
							return a.segOptionButton(gtx, v.pal, &a.btnLyricOutlineOn, "开启", snap.LyricOutlineEnabled, func() {
								enabled := true
								a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", LyricOutlineEnabled: &enabled})
							})
						case 1:
							return a.segOptionButton(gtx, v.pal, &a.btnLyricOutlineOff, "关闭", !snap.LyricOutlineEnabled, func() {
								enabled := false
								a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", LyricOutlineEnabled: &enabled})
							})
						default:
							idx := i - 2
							widthPx := idx + 1
							return a.segOptionButton(gtx, v.pal, &a.lyricOutlineWidthClicks[idx], fmt.Sprintf("%dpx", widthPx), curOutlineW == widthPx, func() {
								a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", LyricOutlineWidth: widthPx})
							})
						}
					})
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.settingsRow(gtx, v.pal, "颜色", func(gtx layout.Context) layout.Dimensions {
					return a.layoutWrappedRow(gtx, unit.Dp(6), unit.Dp(6), 4, func(gtx layout.Context, i int) layout.Dimensions {
						idx := i
						return a.segOptionButton(gtx, v.pal, &a.lyricColorTargets[idx], lyricColorTargetLabels[idx], target == idx, func() {
							a.lyricColorTarget = idx
						})
					})
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.layoutWrappedRow(gtx, unit.Dp(8), unit.Dp(8), len(lyricColorSwatches), func(gtx layout.Context, i int) layout.Dimensions {
					sw := lyricColorSwatches[i]
					return a.colorSwatchButton(gtx, v.pal, &a.lyricColorSwatches[i], sw.label, sw.hex, strings.EqualFold(curHex, sw.hex), func() {
						a.sendLyricColor(target, sw.hex)
					})
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						r, g, b := config.ParseHexColor(curHex, 56, 189, 248)
						dotCol := color.NRGBA{R: r, G: g, B: b, A: 255}
						sz := gtx.Dp(unit.Dp(20))
						return drawBox(gtx, sz/2, dotCol, v.pal.Border, 1, false, func(gtx layout.Context) layout.Dimensions {
							return layout.Dimensions{Size: image.Pt(sz, sz)}
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						w := gtx.Dp(unit.Dp(110))
						gtx.Constraints.Min.X = w
						gtx.Constraints.Max.X = w
						return drawBox(gtx, gtx.Dp(unit.Dp(8)), v.pal.InputBg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								ed := material.Editor(a.th, &a.lyricColorEditor, "#RRGGBB")
								ed.Color = v.pal.Text
								ed.HintColor = v.pal.Muted
								ed.TextSize = unit.Sp(13)
								return ed.Layout(gtx)
							})
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.pillButton(gtx, v.pal, &a.btnLyricColorApply, "应用", false, func() {
							norm := config.NormalizeHexColor(a.lyricColorEditor.Text(), "")
							if norm == "" {
								a.setError("颜色格式需为 #RRGGBB")
							} else {
								a.sendLyricColor(target, norm)
							}
						})
					}),
				)
			}),
		)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

func (a *App) colorSwatchButton(gtx layout.Context, pal ThemePalette, clk *widget.Clickable, label, hex string, active bool, onClick func()) layout.Dimensions {
	if clk.Clicked(gtx) && onClick != nil {
		onClick()
	}
	r, g, b := config.ParseHexColor(hex, 56, 189, 248)
	dotCol := color.NRGBA{R: r, G: g, B: b, A: 255}
	return material.Clickable(gtx, clk, func(gtx layout.Context) layout.Dimensions {
		hover, _ := a.animState(clk)
		return a.withSpringScale(gtx, clk, 0.02, 0.06, func(gtx layout.Context) layout.Dimensions {
			bg := lerpNRGBA(pal.InputBg, pal.CardHover, hover)
			fg := pal.Text
			border := pal.Border
			if active {
				bg = pal.AccentSoft
				fg = pal.Accent
				border = pal.Accent
			}
			return drawBox(gtx, gtx.Dp(unit.Dp(15)), bg, border, 1, false, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(9), Right: unit.Dp(11)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							sz := gtx.Dp(unit.Dp(11))
							return drawBox(gtx, sz/2, dotCol, pal.Border, 1, false, func(gtx layout.Context) layout.Dimensions {
								return layout.Dimensions{Size: image.Pt(sz, sz)}
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(12), label)
							lbl.Color = fg
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
					)
				})
			})
		})
	})
}

func (a *App) layoutFontPickerModal(gtx layout.Context, v frameView) layout.Dimensions {
	if !v.fontPickerVisible {
		return layout.Dimensions{}
	}
	isUITarget := v.fontPickerTarget == "ui"
	isNPLyricTarget := v.fontPickerTarget == "np_lyric"
	modalTitle := "选择歌词字体"
	curFamily := strings.TrimSpace(v.snap.LyricFontFamily)
	if isUITarget {
		modalTitle = "选择界面字体"
		curFamily = strings.TrimSpace(v.snap.UIFontFamily)
	} else if isNPLyricTarget {
		modalTitle = "选择播放页歌词字体"
		curFamily = strings.TrimSpace(v.snap.NPLyricFontFamily)
	}
	if curFamily == "" {
		curFamily = "Microsoft YaHei UI"
	}
	applySelectedFont := func(fam string) {
		trimmed := strings.TrimSpace(fam)
		if trimmed == "" {
			return
		}
		if isUITarget {
			a.sendControl(protocol.ControlRequest{Action: "set_ui_typography", UIFontFamily: &trimmed})
		} else if isNPLyricTarget {
			a.sendControl(protocol.ControlRequest{Action: "set_np_lyric_style", NPLyricFontFamily: &trimmed})
		} else {
			a.sendControl(protocol.ControlRequest{Action: "set_lyric_style", LyricFontFamily: trimmed})
		}
		a.fontPickerVisible = false
	}

	for {
		ev, ok := a.fontSearchEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isCh := ev.(widget.ChangeEvent); isCh {
			a.updateFontFilter(a.fontSearchEditor.Text())
		}
	}
	if a.fontSearchEditor.Text() != a.fontSearchQuery {
		a.updateFontFilter(a.fontSearchEditor.Text())
	}
	for {
		ev, ok := a.fontCustomEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isSub := ev.(widget.SubmitEvent); isSub {
			applySelectedFont(a.fontCustomEditor.Text())
		}
	}

	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		w := clampModalDim(gtx, gtx.Dp(unit.Dp(420)), gtx.Constraints.Max.X, unit.Dp(240), unit.Dp(24))
		h := clampModalDim(gtx, gtx.Dp(unit.Dp(500)), gtx.Constraints.Max.Y, unit.Dp(240), unit.Dp(24))
		gtx.Constraints.Max = image.Pt(w, h)
		return a.withPointerBlocker(gtx, &a.modalCardBlockTag, func(gtx layout.Context) layout.Dimensions {
			return drawBox(gtx, gtx.Dp(unit.Dp(14)), v.pal.Bg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(18), Bottom: unit.Dp(18), Left: unit.Dp(20), Right: unit.Dp(20)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(17), modalTitle)
									lbl.Font.Weight = font.Bold
									lbl.Color = v.pal.Text
									return lbl.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.pillButton(gtx, v.pal, &a.btnFontPickerClose, "关闭", false, func() {
										a.fontPickerVisible = false
									})
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return drawBox(gtx, gtx.Dp(unit.Dp(8)), v.pal.InputBg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											ed := material.Editor(a.th, &a.fontCustomEditor, "输入任意系统字体名")
											ed.Color = v.pal.Text
											ed.HintColor = v.pal.Muted
											ed.TextSize = unit.Sp(13)
											return ed.Layout(gtx)
										})
									})
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.pillButton(gtx, v.pal, &a.btnFontCustomApply, "应用", true, func() {
										applySelectedFont(a.fontCustomEditor.Text())
									})
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return drawBox(gtx, gtx.Dp(unit.Dp(8)), v.pal.InputBg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									ed := material.Editor(a.th, &a.fontSearchEditor, "搜索系统字体...")
									ed.Color = v.pal.Text
									ed.HintColor = v.pal.Muted
									ed.TextSize = unit.Sp(13)
									return ed.Layout(gtx)
								})
							})
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							if v.fontPickerLoading && len(v.filteredFonts) == 0 {
								return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(13), "加载系统字体...")
									lbl.Color = v.pal.Muted
									return lbl.Layout(gtx)
								})
							}
							if len(v.filteredFonts) == 0 {
								return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(13), "无匹配字体")
									lbl.Color = v.pal.Muted
									return lbl.Layout(gtx)
								})
							}
							if len(a.fontPickerClicks) < len(v.filteredFonts) {
								a.fontPickerClicks = make([]widget.Clickable, len(v.filteredFonts))
							}
							ls := material.List(a.th, &a.fontPickerList)
							return ls.Layout(gtx, len(v.filteredFonts), func(gtx layout.Context, i int) layout.Dimensions {
								fam := v.filteredFonts[i]
								active := strings.EqualFold(fam, curFamily)
								clk := &a.fontPickerClicks[i]
								if clk.Clicked(gtx) {
									applySelectedFont(fam)
								}
								return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return material.Clickable(gtx, clk, func(gtx layout.Context) layout.Dimensions {
										hover, _ := a.animState(clk)
										return a.withSpringScale(gtx, clk, 0.01, 0.03, func(gtx layout.Context) layout.Dimensions {
											bg := scaleColorAlpha(v.pal.CardHover, hover)
											fg := v.pal.Text
											if active {
												bg = v.pal.AccentSoft
												fg = v.pal.Accent
											}
											return drawBox(gtx, gtx.Dp(unit.Dp(8)), bg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
												return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													lbl := material.Label(a.th, unit.Sp(14), fam)
													lbl.Color = fg
													lbl.MaxLines = 1
													return lbl.Layout(gtx)
												})
											})
										})
									})
								})
							})
						}),
					)
				})
			})
		})
	})
}

func qualityLabel(q string) string {
	cur := strings.ToLower(q)
	for _, t := range qualityTiers {
		if t.id == cur {
			return t.name
		}
	}
	return "极高"
}

func qualityShort(q string) string {
	cur := strings.ToLower(q)
	for _, t := range qualityTiers {
		if t.id == cur {
			return t.short
		}
	}
	return "极高"
}

func nextQuality(q string) string {
	cur := strings.ToLower(q)
	for i, t := range qualityTiers {
		if t.id == cur {
			return qualityTiers[(i+1)%len(qualityTiers)].id
		}
	}
	return "lossless"
}

func nextMode(m string) string {
	switch m {
	case "loop":
		return "single"
	case "single":
		return "shuffle"
	case "shuffle":
		return "list"
	default: // "list"
		return "loop"
	}
}

func findTrackByID(list []protocol.Track, id int64) int {
	for i, tr := range list {
		if tr.ID == id {
			return i
		}
	}
	return -1
}

// dragTitleSpacer reserves an empty titlebar gap that acts as HTCAPTION for window dragging.
func (a *App) dragTitleSpacer(gtx layout.Context, minH unit.Dp) layout.Dimensions {
	w := gtx.Constraints.Max.X
	if w < 1 {
		w = 1
	}
	h := gtx.Constraints.Min.Y
	if h < gtx.Dp(minH) {
		h = gtx.Dp(minH)
	}
	sz := image.Pt(w, h)
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

func (a *App) layoutWindowControlsWithDivider(gtx layout.Context, mode app.WindowMode, miniClk, fullClk, minClk, maxClk, closeClk *widget.Clickable, fg, hoverBg, dividerCol color.NRGBA) layout.Dimensions {
	if !platformShowDesktopWindowControls() {
		return layout.Dimensions{}
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			divH := gtx.Dp(unit.Dp(14))
			if divH < 10 {
				divH = 10
			}
			divW := 1
			paint.FillShape(gtx.Ops, dividerCol, clip.Rect{Max: image.Pt(divW, divH)}.Op())
			return layout.Dimensions{Size: image.Pt(divW, divH)}
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutWindowControls(gtx, mode, miniClk, fullClk, minClk, maxClk, closeClk, fg, hoverBg)
		}),
	)
}

func (a *App) layoutWindowControls(gtx layout.Context, mode app.WindowMode, miniClk, fullClk, minClk, maxClk, closeClk *widget.Clickable, fg, hoverBg color.NRGBA) layout.Dimensions {
	if !platformShowDesktopWindowControls() {
		return layout.Dimensions{}
	}
	var buf [9]layout.FlexChild
	children := buf[:0]
	if miniClk != nil {
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.drawWinControlButton(gtx, miniClk, 6, fg, hoverBg, func() {
					a.enterMiniMode()
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
		)
	}
	children = append(children,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			fullKind := 4
			if mode == app.Fullscreen {
				fullKind = 5
			}
			return a.drawWinControlButton(gtx, fullClk, fullKind, fg, hoverBg, func() {
				a.toggleFullscreen()
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.drawWinControlButton(gtx, minClk, 0, fg, hoverBg, func() {
				a.minimizeWindow()
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			kind := 1
			if mode == app.Maximized {
				kind = 2
			}
			return a.drawWinControlButton(gtx, maxClk, kind, fg, hoverBg, func() {
				a.toggleMaximizeWindow()
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.drawWinControlButton(gtx, closeClk, 3, fg, color.NRGBA{R: 225, G: 29, B: 72, A: 245}, func() {
				a.closeWindow()
			})
		}),
	)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}

func (a *App) drawWinControlButton(gtx layout.Context, clk *widget.Clickable, kind int, fg, hoverBg color.NRGBA, onClick func()) layout.Dimensions {
	if clk == nil {
		return layout.Dimensions{}
	}
	if clk.Clicked(gtx) && onClick != nil {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hover, press := a.animState(clk)
		return a.withSpringScale(gtx, clk, 0.02, 0.06, func(gtx layout.Context) layout.Dimensions {
			sz := image.Pt(gtx.Dp(unit.Dp(32)), gtx.Dp(unit.Dp(28)))
			gtx.Constraints = layout.Exact(sz)
			alpha := hover
			if press > alpha {
				alpha = press
			}
			bg := scaleColorAlpha(hoverBg, alpha)
			glyphCol := fg
			if kind == 3 && alpha > 0.01 {
				closeBg := lerpNRGBA(color.NRGBA{R: 225, G: 29, B: 72, A: 245}, color.NRGBA{R: 190, G: 18, B: 60, A: 255}, press)
				bg = scaleColorAlpha(closeBg, alpha)
				glyphCol = lerpNRGBA(fg, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, alpha)
			}
			if bg.A > 0 {
				fillRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(7)), bg)
			}
			cx := float32(sz.X) / 2
			cy := float32(sz.Y) / 2
			s := float32(gtx.Dp(unit.Dp(5)))
			strokeW := float32(gtx.Dp(unit.Dp(1)))
			if strokeW < 1.25 {
				strokeW = 1.25
			}
			switch kind {
			case 0: // Minimize
				var p clip.Path
				p.Begin(gtx.Ops)
				p.MoveTo(f32.Pt(cx-s, cy))
				p.LineTo(f32.Pt(cx+s, cy))
				paint.FillShape(gtx.Ops, glyphCol, clip.Stroke{Path: p.End(), Width: strokeW}.Op())
			case 1: // Maximize square
				var p clip.Path
				p.Begin(gtx.Ops)
				p.MoveTo(f32.Pt(cx-s, cy-s))
				p.LineTo(f32.Pt(cx+s, cy-s))
				p.LineTo(f32.Pt(cx+s, cy+s))
				p.LineTo(f32.Pt(cx-s, cy+s))
				p.Close()
				paint.FillShape(gtx.Ops, glyphCol, clip.Stroke{Path: p.End(), Width: strokeW}.Op())
			case 2: // Restore overlapping squares
				off := float32(gtx.Dp(unit.Dp(2)))
				var p clip.Path
				p.Begin(gtx.Ops)
				p.MoveTo(f32.Pt(cx-s, cy-s+off))
				p.LineTo(f32.Pt(cx+s-off, cy-s+off))
				p.LineTo(f32.Pt(cx+s-off, cy+s))
				p.LineTo(f32.Pt(cx-s, cy+s))
				p.Close()
				p.MoveTo(f32.Pt(cx-s+off, cy-s+off))
				p.LineTo(f32.Pt(cx-s+off, cy-s))
				p.LineTo(f32.Pt(cx+s, cy-s))
				p.LineTo(f32.Pt(cx+s, cy+s-off))
				p.LineTo(f32.Pt(cx+s-off, cy+s-off))
				paint.FillShape(gtx.Ops, glyphCol, clip.Stroke{Path: p.End(), Width: strokeW}.Op())
			case 3: // Close cross
				var p clip.Path
				p.Begin(gtx.Ops)
				p.MoveTo(f32.Pt(cx-s, cy-s))
				p.LineTo(f32.Pt(cx+s, cy+s))
				p.MoveTo(f32.Pt(cx+s, cy-s))
				p.LineTo(f32.Pt(cx-s, cy+s))
				paint.FillShape(gtx.Ops, glyphCol, clip.Stroke{Path: p.End(), Width: strokeW}.Op())
			case 4: // Fullscreen outward L-corners
				arm := float32(gtx.Dp(unit.Dp(3.2)))
				if arm < 3 {
					arm = 3
				}
				var p clip.Path
				p.Begin(gtx.Ops)
				p.MoveTo(f32.Pt(cx-s, cy-s+arm))
				p.LineTo(f32.Pt(cx-s, cy-s))
				p.LineTo(f32.Pt(cx-s+arm, cy-s))
				p.MoveTo(f32.Pt(cx+s-arm, cy-s))
				p.LineTo(f32.Pt(cx+s, cy-s))
				p.LineTo(f32.Pt(cx+s, cy-s+arm))
				p.MoveTo(f32.Pt(cx+s, cy+s-arm))
				p.LineTo(f32.Pt(cx+s, cy+s))
				p.LineTo(f32.Pt(cx+s-arm, cy+s))
				p.MoveTo(f32.Pt(cx-s+arm, cy+s))
				p.LineTo(f32.Pt(cx-s, cy+s))
				p.LineTo(f32.Pt(cx-s, cy+s-arm))
				paint.FillShape(gtx.Ops, glyphCol, clip.Stroke{Path: p.End(), Width: strokeW}.Op())
			case 5: // Exit Fullscreen inward L-corners
				g := float32(gtx.Dp(unit.Dp(1.6)))
				if g < 1.5 {
					g = 1.5
				}
				var p clip.Path
				p.Begin(gtx.Ops)
				p.MoveTo(f32.Pt(cx-s, cy-g))
				p.LineTo(f32.Pt(cx-g, cy-g))
				p.LineTo(f32.Pt(cx-g, cy-s))
				p.MoveTo(f32.Pt(cx+g, cy-s))
				p.LineTo(f32.Pt(cx+g, cy-g))
				p.LineTo(f32.Pt(cx+s, cy-g))
				p.MoveTo(f32.Pt(cx+s, cy+g))
				p.LineTo(f32.Pt(cx+g, cy+g))
				p.LineTo(f32.Pt(cx+g, cy+s))
				p.MoveTo(f32.Pt(cx-g, cy+s))
				p.LineTo(f32.Pt(cx-g, cy+g))
				p.LineTo(f32.Pt(cx-s, cy+g))
				paint.FillShape(gtx.Ops, glyphCol, clip.Stroke{Path: p.End(), Width: strokeW}.Op())
			case 6: // Mini mode vector icon
				drawMiniModeIcon(gtx.Ops, cx, cy, s, strokeW, glyphCol)
			}
			return layout.Dimensions{Size: sz}
		})
	})
}

func (a *App) handleTrackContextHit(gtx layout.Context, tag *byte, sz image.Point, target trackMenuTarget) {
	if sz.X <= 0 || sz.Y <= 0 {
		return
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: tag,
			Kinds:  pointer.Press,
		})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Buttons.Contain(pointer.ButtonSecondary) {
			t := target
			a.openTrackMenu(t)
		}
	}
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, tag)
}

func (a *App) layoutTrackContextMenu(gtx layout.Context, v frameView) layout.Dimensions {
	if isMobileLayout(gtx) {
		return a.layoutMobileTrackMenuSheet(gtx, v)
	}
	if a.ctxMenu == nil {
		return layout.Dimensions{}
	}
	target := *a.ctxMenu

	type menuItem struct {
		label  string
		ic     *widget.Icon
		danger bool
		action func()
	}
	items := []menuItem{
		{
			label: "播放",
			ic:    a.icons.Play,
			action: func() {
				a.ctxMenu = nil
				if target.fromQueue {
					if target.inOrigView {
						a.sendControl(protocol.ControlRequest{Action: "play_orig_index", OrigIndex: target.index})
					} else {
						a.sendControl(protocol.ControlRequest{Action: "play_index", Index: target.index})
					}
				} else {
					a.playQueue(target.tracks, target.index)
				}
			},
		},
		{
			label: "下一首播放",
			ic:    a.icons.QueueMusic,
			action: func() {
				a.ctxMenu = nil
				tr := target.track
				a.sendControl(protocol.ControlRequest{Action: "play_next", Track: &tr})
			},
		},
		{
			label: "添加到歌单",
			ic:    a.icons.Add,
			action: func() {
				a.ctxMenu = nil
				a.openAddToPlaylist(target.track)
			},
		},
	}
	if target.inPlaylist && target.playlistID > 0 {
		items = append(items, menuItem{
			label:  "从歌单中删除",
			ic:     a.icons.Clear,
			danger: true,
			action: func() {
				a.ctxMenu = nil
				a.manipulatePlaylist("del", target.playlistID, target.track.ID)
			},
		})
	} else if target.fromQueue && target.queueIdx >= 0 {
		items = append(items, menuItem{
			label:  "从队列移除",
			ic:     a.icons.Clear,
			danger: true,
			action: func() {
				a.ctxMenu = nil
				a.sendControl(protocol.ControlRequest{Action: "remove_queue_index", Index: target.queueIdx})
			},
		})
	}

	e := easeOutQuart(v.ctxMenuAnim)
	if e <= 0.01 {
		e = 0.01
	}

	menuW := gtx.Dp(unit.Dp(172))
	menuH := gtx.Dp(unit.Dp(12)) + len(items)*gtx.Dp(unit.Dp(34))
	maxX := gtx.Constraints.Max.X - menuW - gtx.Dp(unit.Dp(8))
	maxY := gtx.Constraints.Max.Y - menuH - gtx.Dp(unit.Dp(8))
	minPad := gtx.Dp(unit.Dp(8))
	posX := a.ctxMenuPos.X
	posY := a.ctxMenuPos.Y
	if posX > maxX {
		posX = maxX
	}
	if posX < minPad {
		posX = minPad
	}
	if posY > maxY {
		posY = maxY
	}
	if posY < minPad {
		posY = minPad
	}
	popOffY := int(math.Round(float64(1-e) * float64(gtx.Dp(unit.Dp(6)))))

	if a.btnCtxMenuBg.Clicked(gtx) {
		a.ctxMenu = nil
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &a.ctxMenuBgTag,
			Kinds:  pointer.Press,
		})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Buttons.Contain(pointer.ButtonSecondary) {
			a.ctxMenu = nil
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			dims := a.btnCtxMenuBg.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
			defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
			defer pointer.PassOp{}.Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, &a.ctxMenuBgTag)
			return dims
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			tStack := op.Offset(image.Pt(posX, posY+popOffY)).Push(gtx.Ops)
			defer tStack.Pop()
			gtx.Constraints.Min = image.Pt(menuW, 0)
			gtx.Constraints.Max = image.Pt(menuW, gtx.Constraints.Max.Y)
			return a.withPointerBlocker(gtx, &a.ctxMenuCardBlockTag, func(gtx layout.Context) layout.Dimensions {
				return drawBox(gtx, gtx.Dp(unit.Dp(10)), v.pal.Bg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						children := make([]layout.FlexChild, 0, len(items))
						for i, item := range items {
							idx := i
							it := item
							children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								clk := &a.ctxMenuClicks[idx]
								if clk.Clicked(gtx) {
									a.ctxMenuAnim = 0
									it.action()
								}
								return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									hover, _ := a.animState(clk)
									bg := scaleColorAlpha(v.pal.CardHover, hover)
									fg := v.pal.Text
									if it.danger {
										fg = v.pal.Danger
									}
									return drawBox(gtx, gtx.Dp(unit.Dp(7)), bg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													return drawIcon(gtx, it.ic, unit.Dp(16), fg)
												}),
												layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
												layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
													lbl := material.Label(a.th, unit.Sp(13), it.label)
													lbl.Color = fg
													lbl.MaxLines = 1
													return lbl.Layout(gtx)
												}),
											)
										})
									})
								})
							}))
						}
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
					})
				})
			})
		}),
	)
}

func (a *App) layoutQualityMenu(gtx layout.Context, v frameView) layout.Dimensions {
	if isMobileLayout(gtx) {
		return a.layoutMobileQualitySheet(gtx, v)
	}
	if v.qualityMenuAnim <= 0.001 {
		return layout.Dimensions{}
	}
	if v.qualityMenuOpen && a.btnQualityMenuBg.Clicked(gtx) {
		a.qualityMenuOpen = false
	}

	inNP := v.npAnim > 0.5
	cardBg := v.pal.Bg
	cardBorder := v.pal.Border
	textCol := v.pal.Text
	hoverRowBg := v.pal.CardHover
	activeRowBg := v.pal.AccentSoft
	activeCol := v.pal.Accent
	if inNP {
		cardBg = color.NRGBA{R: 26, G: 28, B: 34, A: 246}
		cardBorder = color.NRGBA{R: 255, G: 255, B: 255, A: 30}
		textCol = color.NRGBA{R: 247, G: 247, B: 248, A: 255}
		hoverRowBg = color.NRGBA{R: 255, G: 255, B: 255, A: 24}
		activeRowBg = color.NRGBA{R: 255, G: 255, B: 255, A: 36}
		activeCol = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}

	menuW := gtx.Dp(unit.Dp(148))
	maxX := gtx.Constraints.Max.X
	maxY := gtx.Constraints.Max.Y
	minPad := gtx.Dp(unit.Dp(8))

	c := gtx
	c.Constraints.Min = image.Pt(menuW, 0)
	c.Constraints.Max = image.Pt(menuW, maxY)
	macro := op.Record(c.Ops)
	menuDims := drawBox(c, c.Dp(unit.Dp(10)), cardBg, cardBorder, 1, true, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			rows := make([]layout.FlexChild, 0, len(qualityTiers))
			for i := len(qualityTiers) - 1; i >= 0; i-- {
				idx := i
				tier := qualityTiers[idx]
				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					clk := &a.qualityMenuClicks[idx]
					if v.qualityMenuOpen && clk.Clicked(gtx) {
						a.qualityMenuOpen = false
						a.qualityMenuAnim = 0
						a.sendControl(protocol.ControlRequest{Action: "quality", Quality: tier.id})
					}
					return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						hover, _ := a.animState(clk)
						return a.withSpringScale(gtx, clk, 0.015, 0.04, func(gtx layout.Context) layout.Dimensions {
							isActive := strings.EqualFold(v.snap.Quality, tier.id)
							bg := scaleColorAlpha(hoverRowBg, hover)
							fg := textCol
							weight := font.Medium
							if isActive {
								bg = activeRowBg
								fg = activeCol
								weight = font.SemiBold
							}
							return drawBox(gtx, gtx.Dp(unit.Dp(7)), bg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
										layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(a.th, unit.Sp(13), tier.name)
											lbl.Font.Weight = weight
											lbl.Color = fg
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											if !isActive {
												return layout.Dimensions{}
											}
											dotD := gtx.Dp(unit.Dp(5))
											if dotD < 4 {
												dotD = 4
											}
											sz := image.Pt(dotD, dotD)
											paint.FillShape(gtx.Ops, activeCol, clip.Ellipse(image.Rectangle{Max: sz}).Op(gtx.Ops))
											return layout.Dimensions{Size: sz}
										}),
									)
								})
							})
						})
					})
				}))
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
		})
	})
	menuCall := macro.Stop()
	menuSz := menuDims.Size

	menuH := menuDims.Size.Y
	posX := a.qualityMenuCenterX - menuW/2
	if posX > maxX-menuW-minPad {
		posX = maxX - menuW - minPad
	}
	if posX < minPad {
		posX = minPad
	}

	e := easeOutQuart(v.qualityMenuAnim)
	if e < 0.01 {
		e = 0.01
	}
	slidePx := int(math.Round(float64((1 - e) * float32(gtx.Dp(unit.Dp(12))))))

	var posY int
	if !v.qualityMenuDown {
		posY = maxY - gtx.Dp(unit.Dp(68)) - menuH + slidePx
	} else {
		posY = gtx.Dp(unit.Dp(54)) - slidePx
	}
	if posY > maxY-menuH-minPad {
		posY = maxY - menuH - minPad
	}
	if posY < minPad {
		posY = minPad
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if !v.qualityMenuOpen {
				return layout.Dimensions{}
			}
			return a.btnQualityMenuBg.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			tStack := op.Offset(image.Pt(posX, posY)).Push(gtx.Ops)
			defer tStack.Pop()
			a.blockPointerArea(gtx, menuSz, &a.qualityMenuCardBlockTag)
			menuCall.Add(gtx.Ops)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
	)
}

func (a *App) layoutUserMenu(gtx layout.Context, v frameView) layout.Dimensions {
	if isMobileLayout(gtx) {
		return a.layoutMobileUserSheet(gtx, v)
	}
	if v.userMenuAnim <= 0.001 {
		return layout.Dimensions{}
	}
	if v.userMenuOpen && a.btnUserMenuBg.Clicked(gtx) {
		a.userMenuOpen = false
	}
	if v.snap.User == nil || v.snap.User.UserID == 0 {
		a.userMenuOpen = false
		return layout.Dimensions{}
	}

	menuW := gtx.Dp(unit.Dp(154))
	maxX := gtx.Constraints.Max.X
	minPad := gtx.Dp(unit.Dp(8))
	posX := maxX - gtx.Dp(unit.Dp(226)) - menuW/2
	if posX > maxX-menuW-minPad {
		posX = maxX - menuW - minPad
	}
	if posX < minPad {
		posX = minPad
	}
	e := easeOutQuart(v.userMenuAnim)
	if e < 0.01 {
		e = 0.01
	}
	slidePx := int(math.Round(float64(1-e) * float64(gtx.Dp(unit.Dp(8)))))
	posY := gtx.Dp(unit.Dp(54)) - slidePx

	type uItem struct {
		label  string
		ic     *widget.Icon
		danger bool
		action func()
	}
	items := [2]uItem{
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

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if !v.userMenuOpen {
				return layout.Dimensions{}
			}
			return a.btnUserMenuBg.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			tStack := op.Offset(image.Pt(posX, posY)).Push(gtx.Ops)
			defer tStack.Pop()
			gtx.Constraints.Min = image.Pt(menuW, 0)
			gtx.Constraints.Max = image.Pt(menuW, gtx.Constraints.Max.Y)
			return a.withPointerBlocker(gtx, &a.userMenuCardBlockTag, func(gtx layout.Context) layout.Dimensions {
				return drawBox(gtx, gtx.Dp(unit.Dp(10)), v.pal.Bg, v.pal.Border, 1, true, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						var rows []layout.FlexChild
						for i, item := range items {
							idx := i
							it := item
							rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								clk := &a.userMenuClicks[idx]
								if v.userMenuOpen && clk.Clicked(gtx) {
									a.userMenuAnim = 0
									it.action()
								}
								return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									hover, _ := a.animState(clk)
									bg := scaleColorAlpha(v.pal.CardHover, hover)
									fg := v.pal.Text
									if it.danger {
										fg = v.pal.Danger
									}
									return drawBox(gtx, gtx.Dp(unit.Dp(7)), bg, color.NRGBA{}, 0, true, func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													return drawIcon(gtx, it.ic, unit.Dp(16), fg)
												}),
												layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
												layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
													lbl := material.Label(a.th, unit.Sp(13), it.label)
													lbl.Color = fg
													lbl.MaxLines = 1
													return lbl.Layout(gtx)
												}),
											)
										})
									})
								})
							}))
						}
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
					})
				})
			})
		}),
	)
}
