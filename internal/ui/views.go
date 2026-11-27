package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Scluzlep/musicfox-gui/internal/protocol"
)

func (a *App) layoutMainWorkspace(gtx layout.Context, v frameView) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.layoutSidebar(gtx, v)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(18), Bottom: unit.Dp(12), Left: unit.Dp(22), Right: unit.Dp(22)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						switch a.activeTab {
						case tabSearch:
							return a.layoutSearchView(gtx, v)
						case tabPlaylists:
							return a.layoutPlaylistsView(gtx, v)
						case tabCloud:
							return a.layoutCloudView(gtx, v)
						case tabSettings:
							return a.layoutSettingsView(gtx, v)
						default:
							return a.layoutLikedView(gtx, v)
						}
					})
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutBottomBar(gtx, v)
		}),
	)
}

func (a *App) layoutSidebar(gtx layout.Context, v frameView) layout.Dimensions {
	width := gtx.Dp(unit.Dp(210))
	gtx.Constraints.Min.X = width
	gtx.Constraints.Max.X = width
	paint.FillShape(gtx.Ops, colSidebar, clip.Rect{Max: gtx.Constraints.Max}.Op())

	return layout.Inset{Top: unit.Dp(18), Bottom: unit.Dp(14), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Spacing: layout.SpaceBetween}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(17), "Musicfox GUI")
						lbl.Font.Weight = font.Bold
						lbl.Color = colTextPrimary
						return layout.Inset{Left: unit.Dp(8), Bottom: unit.Dp(16)}.Layout(gtx, lbl.Layout)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.navButton(gtx, &a.navSearch, "🔍  搜索", a.activeTab == tabSearch, func() {
							a.activeTab = tabSearch
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.navButton(gtx, &a.navLiked, "♥  我喜欢的音乐", a.activeTab == tabLiked, func() {
							a.activeTab = tabLiked
							a.ensureLikedLoaded()
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.navButton(gtx, &a.navPlaylists, "☰  我的歌单", a.activeTab == tabPlaylists, func() {
							a.activeTab = tabPlaylists
							a.ensurePlaylistsLoaded()
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.navButton(gtx, &a.navCloud, "☁  音乐云盘", a.activeTab == tabCloud, func() {
							a.activeTab = tabCloud
							a.ensureCloudLoaded()
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.navButton(gtx, &a.navSettings, "⚙  歌词与热键", a.activeTab == tabSettings, func() {
							a.activeTab = tabSettings
						})
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.layoutUserBox(gtx, v)
			}),
		)
	})
}

func (a *App) navButton(gtx layout.Context, clk *widget.Clickable, title string, active bool, onClick func()) layout.Dimensions {
	return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if clk.Clicked(gtx) {
			onClick()
		}
		return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			bg := color.NRGBA{}
			fg := colTextMuted
			if active {
				bg = colAccentSoft
				fg = colAccent
			} else if clk.Hovered() {
				bg = colSurfaceHover
				fg = colTextPrimary
			}
			return layout.Stack{Alignment: layout.W}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					if bg.A > 0 {
						fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(8)), bg)
					}
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(9), Bottom: unit.Dp(9), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(14), title)
						lbl.Color = fg
						if active {
							lbl.Font.Weight = font.SemiBold
						}
						return lbl.Layout(gtx)
					})
				}),
			)
		})
	})
}

func (a *App) layoutUserBox(gtx layout.Context, v frameView) layout.Dimensions {
	if v.snap.User != nil && v.snap.User.UserID > 0 {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Stack{}.Layout(gtx,
					layout.Expanded(func(gtx layout.Context) layout.Dimensions {
						fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(10)), colSurface)
						return layout.Dimensions{Size: gtx.Constraints.Min}
					}),
					layout.Stacked(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(10), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(13), v.snap.User.Nickname)
									lbl.Font.Weight = font.SemiBold
									lbl.Color = colTextPrimary
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
								layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.pillButton(gtx, &a.btnLogout, "退出账号", false, func() {
										a.doLogout()
									})
								}),
							)
						})
					}),
				)
			}),
		)
	}
	return a.pillButton(gtx, &a.btnOpenQR, "📱 网易云扫码登录", true, func() {
		a.startQRModal()
	})
}

func (a *App) layoutSearchView(gtx layout.Context, v frameView) layout.Dimensions {
	for {
		ev, ok := a.searchEditor.Update(gtx)
		if !ok {
			break
		}
		if _, isSub := ev.(widget.SubmitEvent); isSub {
			a.doSearch()
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Stack{}.Layout(gtx,
						layout.Expanded(func(gtx layout.Context) layout.Dimensions {
							fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(10)), colSurface)
							strokeRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(10)), 1, colBorder)
							return layout.Dimensions{Size: gtx.Constraints.Min}
						}),
						layout.Stacked(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(10), Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								ed := material.Editor(a.th, &a.searchEditor, "输入歌名、歌手或歌单关键词，回车搜索（支持中文输入法）")
								ed.Color = colTextPrimary
								ed.HintColor = colTextMuted
								ed.TextSize = unit.Sp(14)
								return ed.Layout(gtx)
							})
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.pillButton(gtx, &a.btnSearchGo, "搜索", true, func() {
						a.doSearch()
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.pillButton(gtx, &a.btnSearchTabSong, "单曲", a.searchType == 1, func() {
						a.searchType = 1
						a.doSearch()
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.pillButton(gtx, &a.btnSearchTabPl, "歌单", a.searchType == 1000, func() {
						a.searchType = 1000
						a.doSearch()
					})
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if v.searchLoading {
				return a.centerMsg(gtx, "正在检索网易云曲库...")
			}
			if a.searchType == 1000 {
				return a.layoutPlaylistList(gtx, v.searchPlaylists, &a.searchPlList, &a.searchPlClicks, func(p protocol.Playlist) {
					a.openPlaylistDetail(p)
					a.activeTab = tabPlaylists
				})
			}
			if len(v.searchSongs) == 0 {
				return a.centerMsg(gtx, "输入关键词回车搜索单曲或歌单")
			}
			return a.layoutTrackTable(gtx, v, v.searchSongs, &a.searchTrackList, &a.searchRowState, false, 0)
		}),
	)
}

func (a *App) layoutLikedView(gtx layout.Context, v frameView) layout.Dimensions {
	if v.snap.User == nil || v.snap.User.UserID == 0 {
		return a.centerLoginPrompt(gtx, "请先扫码登录网易云账号以查看「我喜欢的音乐」")
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.viewHeader(gtx, "我喜欢的音乐", fmt.Sprintf("共 %d 首", len(v.likedTracks)), &a.btnRefreshLiked, "刷新", func() {
				a.loadLikedTracks(true)
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if v.likedLoading {
				return a.centerMsg(gtx, "正在加载红心歌单...")
			}
			if len(v.likedTracks) == 0 {
				return a.centerMsg(gtx, "暂无红心曲目或点击右上角刷新")
			}
			return a.layoutTrackTable(gtx, v, v.likedTracks, &a.likedTrackList, &a.likedRowState, false, 0)
		}),
	)
}

func (a *App) layoutPlaylistsView(gtx layout.Context, v frameView) layout.Dimensions {
	if v.selectedPlaylist != nil {
		pid := v.selectedPlaylist.ID
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, &a.btnPlBack, "← 所有歌单", false, func() {
									a.clearSelectedPlaylist()
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(18), v.selectedPlaylist.Name)
								lbl.Font.Weight = font.Bold
								lbl.Color = colTextPrimary
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if len(v.playlistTracks) == 0 {
							return layout.Dimensions{}
						}
						return a.pillButton(gtx, &a.btnPlPlayAll, "▶ 播放全部", true, func() {
							a.playQueue(v.playlistTracks, 0)
						})
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if v.playlistTrackLoading {
					return a.centerMsg(gtx, "正在加载歌单曲目...")
				}
				return a.layoutTrackTable(gtx, v, v.playlistTracks, &a.plDetailList, &a.plDetailRowState, true, pid)
			}),
		)
	}

	if v.snap.User == nil || v.snap.User.UserID == 0 {
		return a.centerLoginPrompt(gtx, "请先扫码登录查看你的歌单")
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.viewHeader(gtx, "我的歌单", fmt.Sprintf("%d 个歌单", len(v.playlists)), &a.btnRefreshPl, "刷新", func() {
				a.loadPlaylists(true)
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if v.playlistsLoading {
				return a.centerMsg(gtx, "正在加载歌单...")
			}
			return a.layoutPlaylistList(gtx, v.playlists, &a.playlistsList, &a.playlistClicks, func(p protocol.Playlist) {
				a.openPlaylistDetail(p)
			})
		}),
	)
}

func (a *App) layoutCloudView(gtx layout.Context, v frameView) layout.Dimensions {
	if v.snap.User == nil || v.snap.User.UserID == 0 {
		return a.centerLoginPrompt(gtx, "请先扫码登录查看网易云音乐云盘")
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sub := fmt.Sprintf("已加载 %d / 共 %d 首", len(v.cloudTracks), v.cloudTotal)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(20), "音乐云盘")
							lbl.Font.Weight = font.Bold
							lbl.Color = colTextPrimary
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(13), sub)
							lbl.Color = colTextMuted
							return lbl.Layout(gtx)
						}),
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !v.cloudHasMore {
								return layout.Dimensions{}
							}
							return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, &a.btnCloudMore, "加载更多", false, func() {
									a.loadCloud(false)
								})
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillButton(gtx, &a.btnRefreshCloud, "刷新", false, func() {
								a.loadCloud(true)
							})
						}),
					)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if v.cloudLoading && len(v.cloudTracks) == 0 {
				return a.centerMsg(gtx, "正在加载音乐云盘...")
			}
			if len(v.cloudTracks) == 0 {
				return a.centerMsg(gtx, "云盘为空")
			}
			return a.layoutTrackTable(gtx, v, v.cloudTracks, &a.cloudTrackList, &a.cloudRowState, false, 0)
		}),
	)
}

func (a *App) layoutSettingsView(gtx layout.Context, v frameView) layout.Dimensions {
	snap := v.snap
	ls := material.List(a.th, &a.settingsList)
	items := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(20), "游戏桌面歌词与热键设置")
			lbl.Font.Weight = font.Bold
			lbl.Color = colTextPrimary
			return lbl.Layout(gtx)
		},
		func(gtx layout.Context) layout.Dimensions {
			return a.settingsCard(gtx, "桌面歌词（首行 Y=0 贴顶边 · 零工具栏）", func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lockLabel := "状态：已锁定穿透（鼠标滑过无反应）→ 点此手动解锁拖动"
						if !snap.LyricLocked {
							lockLabel = "状态：已解锁（可直接拖动歌词到屏幕顶部 Y=0、滚轮调字号）→ 点此重新锁定"
						}
						return a.pillButton(gtx, &a.btnSetLock, lockLabel, !snap.LyricLocked, func() {
							a.sendControl(protocol.ControlRequest{Action: "lyric_lock"})
						})
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, &a.btnSetResetTop, "重置首行贴齐屏幕顶边 (Y=0)", false, func() {
									a.sendControl(protocol.ControlRequest{Action: "lyric_reset_top"})
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								txt := "双行歌词模式"
								if !snap.DoubleLine {
									txt = "单行极窄模式"
								}
								return a.pillButton(gtx, &a.btnSetDouble, txt, snap.DoubleLine, func() {
									a.sendControl(protocol.ControlRequest{Action: "lyric_double_line"})
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, &a.btnSetTriple, "隐形三连击歌词控制 (RawInput)", snap.TripleClick, func() {
									a.sendControl(protocol.ControlRequest{Action: "lyric_triple_click"})
								})
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(13), fmt.Sprintf("歌词时间微调: %+d ms", snap.OffsetMs))
								lbl.Color = colTextMuted
								return lbl.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, &a.btnOffsetMinus, "-0.5s", false, func() {
									a.sendControl(protocol.ControlRequest{Action: "lyric_offset", DeltaMs: -500})
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, &a.btnOffsetPlus, "+0.5s", false, func() {
									a.sendControl(protocol.ControlRequest{Action: "lyric_offset", DeltaMs: 500})
								})
							}),
						)
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return a.settingsCard(gtx, "游戏内全局热键（管理员模式可突破 UIPI 隔离）", func(gtx layout.Context) layout.Dimensions {
				adminTxt := "当前后台权限：普通用户（若以管理员运行的游戏内快捷键无效，请右键托盘选「以管理员权限重启」）"
				adminCol := colGold
				if snap.IsAdmin {
					adminTxt = "当前后台权限：管理员（已突破 Windows UIPI 隔离，全屏/无边框游戏内可用）"
					adminCol = colGreen
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(13), adminTxt)
						lbl.Color = adminCol
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(13),
							"Ctrl+Alt+P : 播放 / 暂停\n"+
								"Ctrl+Alt+Left / Right : 上一曲 / 下一曲\n"+
								"Ctrl+Alt+L : 红心收藏或取消\n"+
								"Ctrl+Alt+Shift+L : 锁定 / 解锁桌面歌词\n"+
								"隐形三连击（需手动开启）: 450ms 内连点贴顶歌词左/中/右 3 次触发切歌/暂停")
						lbl.Color = colTextPrimary
						return lbl.Layout(gtx)
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return a.settingsCard(gtx, "音质偏好", func(gtx layout.Context) layout.Dimensions {
				levels := []struct{ id, name string }{
					{"standard", "标准"},
					{"higher", "较高"},
					{"exhigh", "极高 EX"},
					{"lossless", "无损 FLAC"},
					{"hires", "Hi-Res"},
				}
				if len(a.qualityClicks) != len(levels) {
					a.qualityClicks = make([]widget.Clickable, len(levels))
				}
				var children []layout.FlexChild
				for i, lvl := range levels {
					l := lvl
					idx := i
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return a.pillButton(gtx, &a.qualityClicks[idx], l.name, snap.Quality == l.id, func() {
								a.sendControl(protocol.ControlRequest{Action: "quality", Quality: l.id})
							})
						})
					}))
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
			})
		},
	}

	return ls.Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(14)}.Layout(gtx, items[i])
	})
}

func (a *App) settingsCard(gtx layout.Context, title string, content layout.Widget) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(12)), colSurface)
			strokeRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(12)), 1, colBorder)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(16), Bottom: unit.Dp(16), Left: unit.Dp(18), Right: unit.Dp(18)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, unit.Sp(15), title)
						lbl.Font.Weight = font.SemiBold
						lbl.Color = colTextPrimary
						return layout.Inset{Bottom: unit.Dp(12)}.Layout(gtx, lbl.Layout)
					}),
					layout.Rigid(content),
				)
			})
		}),
	)
}

func (a *App) layoutPlaylistList(gtx layout.Context, listData []protocol.Playlist, listState *widget.List, clicks *[]widget.Clickable, onOpen func(protocol.Playlist)) layout.Dimensions {
	if len(*clicks) != len(listData) {
		*clicks = make([]widget.Clickable, len(listData))
	}
	ls := material.List(a.th, listState)
	return ls.Layout(gtx, len(listData), func(gtx layout.Context, idx int) layout.Dimensions {
		pl := listData[idx]
		clk := &(*clicks)[idx]
		return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if clk.Clicked(gtx) {
				onOpen(pl)
			}
			return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				bg := colSurface
				if clk.Hovered() {
					bg = colSurfaceHover
				}
				return layout.Stack{}.Layout(gtx,
					layout.Expanded(func(gtx layout.Context) layout.Dimensions {
						fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(10)), bg)
						return layout.Dimensions{Size: gtx.Constraints.Min}
					}),
					layout.Stacked(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(10), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.coverThumb(gtx, pl.CoverURL, 48, 8)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(a.th, unit.Sp(15), pl.Name)
											lbl.Font.Weight = font.SemiBold
											lbl.Color = colTextPrimary
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											meta := fmt.Sprintf("%d 首", pl.TrackCount)
											if pl.Creator != "" {
												meta += " · " + pl.Creator
											}
											lbl := material.Label(a.th, unit.Sp(12), meta)
											lbl.Color = colTextMuted
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										}),
									)
								}),
							)
						})
					}),
				)
			})
		})
	})
}

type trackRowWidgets struct {
	playBtn  widget.Clickable
	heartBtn widget.Clickable
	extraBtn widget.Clickable
}

func (a *App) layoutTrackTable(gtx layout.Context, v frameView, tracks []protocol.Track, listState *widget.List, rowStates *[]trackRowWidgets, inPlaylist bool, pid int64) layout.Dimensions {
	if len(*rowStates) != len(tracks) {
		*rowStates = make([]trackRowWidgets, len(tracks))
	}
	var curID int64
	if v.snap.Current != nil {
		curID = v.snap.Current.ID
	}

	ls := material.List(a.th, listState)
	return ls.Layout(gtx, len(tracks), func(gtx layout.Context, idx int) layout.Dimensions {
		tr := tracks[idx]
		rw := &(*rowStates)[idx]
		isCur := curID != 0 && curID == tr.ID

		return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if rw.playBtn.Clicked(gtx) {
				a.playQueue(tracks, idx)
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

			bg := color.NRGBA{}
			if isCur {
				bg = colAccentSoft
			} else if rw.playBtn.Hovered() || rw.heartBtn.Hovered() || rw.extraBtn.Hovered() {
				bg = colSurfaceHover
			}

			return layout.Stack{}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					if bg.A > 0 {
						fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(8)), bg)
					}
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return rw.playBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											w := gtx.Dp(unit.Dp(30))
											gtx.Constraints.Min.X = w
											gtx.Constraints.Max.X = w
											numTxt := fmt.Sprintf("%d", idx+1)
											c := colTextMuted
											if isCur {
												numTxt = "♫"
												c = colAccent
											}
											lbl := material.Label(a.th, unit.Sp(13), numTxt)
											lbl.Color = c
											return lbl.Layout(gtx)
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return a.coverThumb(gtx, tr.PicURL, 38, 6)
										}),
										layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
										layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													name := tr.Name
													if tr.IsCloud {
														name = name + "  [云盘]"
													}
													lbl := material.Label(a.th, unit.Sp(14), name)
													lbl.Font.Weight = font.Medium
													if isCur {
														lbl.Color = colAccent
													} else {
														lbl.Color = colTextPrimary
													}
													lbl.MaxLines = 1
													return lbl.Layout(gtx)
												}),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													sub := tr.Artist
													if tr.Album != "" {
														sub += " · " + tr.Album
													}
													lbl := material.Label(a.th, unit.Sp(12), sub)
													lbl.Color = colTextMuted
													lbl.MaxLines = 1
													return lbl.Layout(gtx)
												}),
											)
										}),
									)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return rw.heartBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									h := "♡"
									c := colTextMuted
									if tr.Liked {
										h = "♥"
										c = colHeart
									}
									lbl := material.Label(a.th, unit.Sp(16), h)
									lbl.Color = c
									return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, lbl.Layout)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if len(v.playlists) == 0 && !inPlaylist {
									return layout.Dimensions{}
								}
								lblTxt := "+"
								if inPlaylist {
									lblTxt = "✕"
								}
								return rw.extraBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(14), lblTxt)
									lbl.Color = colTextMuted
									return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, lbl.Layout)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(12), formatDurationMs(tr.DurationMs))
								lbl.Color = colTextMuted
								return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, lbl.Layout)
							}),
						)
					})
				}),
			)
		})
	})
}

func (a *App) layoutBottomBar(gtx layout.Context, v frameView) layout.Dimensions {
	snap := v.snap
	h := gtx.Dp(unit.Dp(74))
	gtx.Constraints.Min.Y = h
	gtx.Constraints.Max.Y = h
	paint.FillShape(gtx.Ops, colBottomBar, clip.Rect{Max: gtx.Constraints.Max}.Op())
	paint.FillShape(gtx.Ops, colBorder, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, 1)}.Op())

	return layout.Inset{Left: unit.Dp(18), Right: unit.Dp(18)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(0.32, func(gtx layout.Context) layout.Dimensions {
				if a.btnMiniExpand.Clicked(gtx) {
					a.showNowPlaying = true
				}
				return a.btnMiniExpand.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					var picURL string
					title := "未在播放"
					artist := "点击进入播放页"
					if snap.Current != nil {
						picURL = snap.Current.PicURL
						title = snap.Current.Name
						artist = snap.Current.Artist
					}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.coverThumb(gtx, picURL, 48, 8)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(14), title)
									lbl.Font.Weight = font.SemiBold
									lbl.Color = colTextPrimary
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(a.th, unit.Sp(12), artist)
									lbl.Color = colTextMuted
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
							)
						}),
					)
				})
			}),
			layout.Flexed(0.38, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, &a.btnMiniPrev, "⏮", false, func() {
									a.sendControl(protocol.ControlRequest{Action: "prev"})
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								icon := "▶"
								if snap.Playing {
									icon = "⏸"
								}
								return a.pillButton(gtx, &a.btnMiniPlay, icon, true, func() {
									a.sendControl(protocol.ControlRequest{Action: "toggle"})
								})
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return a.pillButton(gtx, &a.btnMiniNext, "⏭", false, func() {
									a.sendControl(protocol.ControlRequest{Action: "next"})
								})
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.layoutSeekSlider(gtx, snap, false)
					}),
				)
			}),
			layout.Flexed(0.30, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceStart}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.layoutVolumeSlider(gtx, v, 85)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						txt := "🔒"
						if !snap.LyricLocked {
							txt = "🔓"
						}
						return a.pillButton(gtx, &a.btnMiniLock, txt, !snap.LyricLocked, func() {
							a.sendControl(protocol.ControlRequest{Action: "lyric_lock"})
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return a.pillButton(gtx, &a.btnMiniExpand2, "歌词页 ↗", false, func() {
							a.showNowPlaying = true
						})
					}),
				)
			}),
		)
	})
}

func (a *App) layoutSeekSlider(gtx layout.Context, snap protocol.PlayerSnapshot, large bool) layout.Dimensions {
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
	if !a.seeking {
		if snap.DurationMs > 0 {
			a.seekFloat.Value = float32(snap.PositionMs) / float32(snap.DurationMs)
		} else {
			a.seekFloat.Value = 0
		}
	}

	curMs := snap.PositionMs
	if a.seeking && snap.DurationMs > 0 {
		curMs = int64(float64(a.seekPreview) * float64(snap.DurationMs))
	}

	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(11), formatDurationMs(curMs))
			lbl.Color = colTextMuted
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			sl := material.Slider(a.th, &a.seekFloat)
			sl.Color = colAccent
			if !large {
				sl.FingerSize = unit.Dp(18)
			}
			return sl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(11), formatDurationMs(snap.DurationMs))
			lbl.Color = colTextMuted
			return lbl.Layout(gtx)
		}),
	)
}

func (a *App) layoutVolumeSlider(gtx layout.Context, v frameView, dpWidth int) layout.Dimensions {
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
	if !dragging && !now.Before(a.volHoldUntil) {
		a.volFloat.Value = float32(v.snap.Volume)
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(12), "🔊")
			lbl.Color = colTextMuted
			return lbl.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			w := gtx.Dp(unit.Dp(dpWidth))
			gtx.Constraints.Min.X = w
			gtx.Constraints.Max.X = w
			sl := material.Slider(a.th, &a.volFloat)
			sl.Color = colAccent
			sl.FingerSize = unit.Dp(18)
			return sl.Layout(gtx)
		}),
	)
}

func (a *App) coverThumb(gtx layout.Context, url string, dpSize int, radius int) layout.Dimensions {
	px := gtx.Dp(unit.Dp(dpSize))
	sz := image.Pt(px, px)
	gtx.Constraints = layout.Exact(sz)
	defer clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(unit.Dp(radius))).Push(gtx.Ops).Pop()
	if op, _, ok := a.covers.Get(url, 160); ok {
		widget.Image{Src: op, Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
	} else {
		fillRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(radius)), colSurfaceHi)
	}
	return layout.Dimensions{Size: sz}
}

func (a *App) pillButton(gtx layout.Context, clk *widget.Clickable, text string, active bool, onClick func()) layout.Dimensions {
	if clk.Clicked(gtx) {
		onClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := color.NRGBA{R: 255, G: 255, B: 255, A: 20}
		fg := colTextPrimary
		if active {
			bg = colAccent
			fg = color.NRGBA{R: 11, G: 15, B: 23, A: 255}
		} else if clk.Hovered() {
			bg = color.NRGBA{R: 255, G: 255, B: 255, A: 38}
		}
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(8)), bg)
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(a.th, unit.Sp(13), text)
					lbl.Color = fg
					if active {
						lbl.Font.Weight = font.SemiBold
					}
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				})
			}),
		)
	})
}

func (a *App) viewHeader(gtx layout.Context, title, sub string, btn *widget.Clickable, btnText string, onBtn func()) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(a.th, unit.Sp(20), title)
					lbl.Font.Weight = font.Bold
					lbl.Color = colTextPrimary
					return lbl.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(a.th, unit.Sp(13), sub)
					lbl.Color = colTextMuted
					return lbl.Layout(gtx)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.pillButton(gtx, btn, btnText, false, onBtn)
		}),
	)
}

func (a *App) centerMsg(gtx layout.Context, txt string) layout.Dimensions {
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(a.th, unit.Sp(15), txt)
		lbl.Color = colTextMuted
		return lbl.Layout(gtx)
	})
}

func (a *App) centerLoginPrompt(gtx layout.Context, txt string) layout.Dimensions {
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(a.th, unit.Sp(15), txt)
				lbl.Color = colTextMuted
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.pillButton(gtx, &a.btnCenterLogin, "📱 立即扫码登录", true, func() {
					a.startQRModal()
				})
			}),
		)
	})
}

func (a *App) layoutQRModal(gtx layout.Context, v frameView) layout.Dimensions {
	paint.FillShape(gtx.Ops, color.NRGBA{R: 5, G: 8, B: 14, A: 195}, clip.Rect{Max: gtx.Constraints.Max}.Op())
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(16)), colSurface)
				strokeRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(16)), 1.2, colBorder)
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(24), Bottom: unit.Dp(24), Left: unit.Dp(32), Right: unit.Dp(32)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(18), "使用网易云音乐 App 扫码登录")
							lbl.Font.Weight = font.Bold
							lbl.Color = colTextPrimary
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							sz := image.Pt(gtx.Dp(unit.Dp(220)), gtx.Dp(unit.Dp(220)))
							gtx.Constraints = layout.Exact(sz)
							if v.qrReady {
								defer clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(unit.Dp(10))).Push(gtx.Ops).Pop()
								return widget.Image{Src: v.qrOp, Fit: widget.Contain, Position: layout.Center}.Layout(gtx)
							}
							fillRoundRect(gtx.Ops, sz, gtx.Dp(unit.Dp(10)), colSurfaceHi)
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(a.th, unit.Sp(13), "生成二维码中...")
								lbl.Color = colTextMuted
								return lbl.Layout(gtx)
							})
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(13), v.qrStatus)
							lbl.Color = colAccent
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillButton(gtx, &a.btnCloseQR, "关闭", false, func() {
								a.closeQRModal()
							})
						}),
					)
				})
			}),
		)
	})
}

func (a *App) layoutAddPlaylistModal(gtx layout.Context, v frameView) layout.Dimensions {
	if a.addTargetTrack == nil {
		return layout.Dimensions{}
	}
	paint.FillShape(gtx.Ops, color.NRGBA{R: 5, G: 8, B: 14, A: 195}, clip.Rect{Max: gtx.Constraints.Max}.Op())
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		w := gtx.Dp(unit.Dp(380))
		h := gtx.Dp(unit.Dp(420))
		gtx.Constraints.Max = image.Pt(w, h)
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				fillRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(14)), colSurface)
				strokeRoundRect(gtx.Ops, gtx.Constraints.Min, gtx.Dp(unit.Dp(14)), 1, colBorder)
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(18), Bottom: unit.Dp(16), Left: unit.Dp(20), Right: unit.Dp(20)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if len(a.addPlClicks) != len(v.playlists) {
						a.addPlClicks = make([]widget.Clickable, len(v.playlists))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(a.th, unit.Sp(16), "添加到歌单 · "+a.addTargetTrack.Name)
							lbl.Font.Weight = font.Bold
							lbl.Color = colTextPrimary
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							ls := material.List(a.th, &a.addPlList)
							return ls.Layout(gtx, len(v.playlists), func(gtx layout.Context, i int) layout.Dimensions {
								pl := v.playlists[i]
								clk := &a.addPlClicks[i]
								return a.navButton(gtx, clk, pl.Name, false, func() {
									if a.addTargetTrack != nil {
										tid := a.addTargetTrack.ID
										a.addTargetTrack = nil
										a.manipulatePlaylist("add", pl.ID, tid)
									}
								})
							})
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.pillButton(gtx, &a.btnCloseAddPl, "取消", false, func() {
								a.addTargetTrack = nil
							})
						}),
					)
				})
			}),
		)
	})
}

func qualityLabel(q string) string {
	switch strings.ToLower(q) {
	case "standard":
		return "标准"
	case "higher":
		return "较高"
	case "lossless":
		return "无损 FLAC"
	case "hires":
		return "Hi-Res"
	default:
		return "极高 EX"
	}
}

func nextQuality(q string) string {
	order := []string{"standard", "higher", "exhigh", "lossless", "hires"}
	cur := strings.ToLower(q)
	for i, v := range order {
		if v == cur {
			return order[(i+1)%len(order)]
		}
	}
	return "lossless"
}

func modeLabel(m string) string {
	switch m {
	case "single":
		return "🔂 单曲"
	case "shuffle":
		return "🔀 随机"
	default:
		return "🔁 列表"
	}
}

func nextMode(m string) string {
	switch m {
	case "list":
		return "single"
	case "single":
		return "shuffle"
	default:
		return "list"
	}
}
