package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/player"
	"netease-music-mygo/internal/vcp"
)

const pagePad = 40

// columns returns how many cards of at least minWidth DIPs fit across the page.
// Standard desktop layouts follow the Tencent QQ Music 6-column specification (minWidth >= 160 capped at 6),
// ensuring generous 220-250px cover dimensions without over-stretching or shrinking.
func (a *app) columns(c *ui.Context, minWidth float32) int {
	w, _ := c.Size()
	inner := w - sidebarWidth - 2*pagePad
	cols := int((inner + 20) / (minWidth + 20))
	if minWidth >= 160 {
		return max(2, min(6, cols))
	}
	return max(2, min(8, cols))
}

func filterPlaylists(list []netease.Playlist, cat string) []netease.Playlist {
	if cat == "" || cat == "全部" || cat == "为你推荐" || cat == "官方精选" {
		return list
	}
	var out []netease.Playlist
	for _, pl := range list {
		if strings.Contains(pl.Name, cat) || strings.Contains(pl.Description, cat) {
			out = append(out, pl)
		}
	}
	if len(out) == 0 {
		return list
	}
	return out
}

func (a *app) heading(c *ui.Context, title, sub string) {
	ui.Column(c).Gap(4).Margin(0, 0, 18, 0).Children(func() {
		if sub != "" {
			ui.Text(c, sub).FontSize(12).FontWeight(600).TextColor(a.pal.muted).LetterSpacing(0.4)
		}
		ui.Text(c, title).FontSize(30).FontWeight(700).LetterSpacing(-0.6)
	})
}

func (a *app) section(c *ui.Context, title string) ui.Element {
	return ui.Text(c, title).FontSize(19).FontWeight(700).LetterSpacing(-0.3).Margin(34, 0, 14, 0)
}

// sectionHeader renders a Tencent QQ Music style section header with title, quick-filter category pills, and "更多 >" link.
func (a *app) sectionHeader(c *ui.Context, title string, pills []string, activePill string, onSelect func(string), onMore func()) {
	p := a.pal
	ui.Row(c.Key("sec-hdr-" + title)).Margin(34, 0, 16, 0).AlignItems(ui.Center).Children(func() {
		// Section Title
		ui.Text(c, title).FontSize(20).FontWeight(700).TextColor(p.text).LetterSpacing(-0.4)

		// Category Pills
		if len(pills) > 0 {
			ui.Row(c).Margin(0, 0, 0, 16).Gap(8).AlignItems(ui.Center).Children(func() {
				for _, pill := range pills {
					cat := pill
					selected := cat == activePill || (activePill == "" && (cat == "为你推荐" || cat == "全部"))
					btn := ui.ButtonBase(c.Key("pill-" + title + "-" + cat)).Height(28).PaddingX(12).Radius(999).
						AlignItems(ui.Center).FocusRing(false).Label(cat)
					if selected {
						btn.Background(p.accent).TextColor(p.onAccent)
					} else {
						btn.Background(p.hover).TextColor(p.muted)
						if btn.Hovered() {
							btn.Background(p.press).TextColor(p.text)
						}
					}
					btn.Children(func() {
						ui.Text(c, cat).FontSize(12).FontWeight(500)
					})
					if btn.Clicked() && onSelect != nil {
						onSelect(cat)
					}
				}
			})
		}

		ui.Box(c).Grow(1)

		// Right "更多 >" Link
		if onMore != nil {
			moreBtn := ui.ButtonBase(c.Key("more-" + title)).Height(26).PaddingX(8).Radius(6).
				AlignItems(ui.Center).FocusRing(false).Label("更多")
			if moreBtn.Hovered() {
				moreBtn.Background(p.hover)
			}
			moreBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
					ui.Text(c, "更多").FontSize(12).TextColor(p.muted)
					ui.Icon(c, iconForward).Size(12, 12).TextColor(p.muted)
				})
			})
			if moreBtn.Clicked() {
				onMore()
			}
		}
	})
}

// homeSubNav provides Tencent-style category tabs at the top of the music discovery page.
func (a *app) homeSubNav(c *ui.Context, now time.Time) {
	p := a.pal
	ui.Row(c.Key("home-sub-nav")).Height(40).Margin(0, 0, 16, 0).AlignItems(ui.Center).Children(func() {
		tabs := []struct {
			name  string
			route route
		}{
			{"精选", route{page: pageHome}},
			{"排行榜", route{page: pageCharts}},
			{"电台主播", route{page: pagePodcasts}},
			{"私人 FM", route{page: pageFM}},
			{"本地音乐", route{page: pageLocal}},
		}

		ui.Row(c).Gap(20).AlignItems(ui.Center).Children(func() {
			for _, t := range tabs {
				tab := t
				active := a.route.page == tab.route.page
				btn := ui.ButtonBase(c.Key("subnav-" + tab.name)).PaddingY(4).PaddingX(2).FocusRing(false).Label(tab.name)
				btn.Children(func() {
					ui.Column(c).AlignItems(ui.Center).Gap(4).Children(func() {
						col := p.muted
						weight := 500
						if active {
							col = p.text
							weight = 700
						} else if btn.Hovered() {
							col = p.text
						}
						ui.Text(c, tab.name).FontSize(16).FontWeight(weight).TextColor(col)
						if active {
							ui.Box(c).Height(3).Width(20).Radius(2).Background(p.accent)
						} else {
							ui.Box(c).Height(3).Width(20)
						}
					})
				})
				if btn.Clicked() && !active {
					a.open(tab.route)
				}
			}
		})

		ui.Box(c).Grow(1)

		// Right: Date & Account
		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, fmt.Sprintf("%d月%d日 %s", now.Month(), now.Day(), weekday(now))).
				FontSize(12).FontWeight(500).TextColor(p.muted)

			if a.profile == nil {
				loginBtn := pillButton(c.Key("home-login-btn"), iconUser, "登录网易云", p.hover, p.text).
					Border(0.5, p.hairline)
				if loginBtn.Clicked() {
					a.openLogin()
				}
			} else {
				prof := a.profile
				chip := ui.ButtonBase(c.Key("home-user-chip")).Height(30).PaddingX(8).Gap(6).Radius(999).
					Background(p.hover).Border(0.5, p.hairline).AlignItems(ui.Center).FocusRing(false).Label(prof.Nickname)
				if chip.Hovered() || a.accountOpen {
					chip.Background(p.press)
				}
				chip.Children(func() {
					a.avatar(c, prof.AvatarURL, 20, p.press)
					ui.Text(c, prof.Nickname).FontSize(12).FontWeight(600).TextColor(p.text)
					ui.Icon(c, iconDown).Size(10, 10).TextColor(p.muted)
				})
				if chip.Clicked() {
					a.accountOpen = !a.accountOpen
				}
				a.accountMenu(c, chip)
			}
		})
	})
}

func (a *app) homeHeading(c *ui.Context, now time.Time) {
	ui.Row(c).AlignItems(ui.End).Margin(0, 0, 16, 0).Children(func() {
		// Left: Greeting
		ui.Column(c).Grow(1).Gap(4).Children(func() {
			hello := greeting(now)
			if a.profile != nil {
				hello += "，" + a.profile.Nickname
			}
			ui.Text(c, hello).FontSize(26).FontWeight(700).LetterSpacing(-0.5)
		})
	})
}

func getChartUpdateCycle(title string) string {
	switch {
	case strings.Contains(title, "飙升") || strings.Contains(title, "新歌") || strings.Contains(title, "热歌"):
		return "每日更新"
	case strings.Contains(title, "原创"):
		return "每周四更新"
	case strings.Contains(title, "抖音") || strings.Contains(title, "网络"):
		return "每周五更新"
	case strings.Contains(title, "流行") || strings.Contains(title, "欧美") || strings.Contains(title, "韩语") || strings.Contains(title, "日语"):
		return "每周更新"
	default:
		return "官方实时"
	}
}

func (a *app) serverChartCard(c *ui.Context, ch *vcp.MusicChart) {
	p := a.pal
	active := a.activeServerChartID == ch.ID
	card := ui.ButtonBase(c.Key("svc-chart-" + ch.ID)).Width(140).Radius(10).FocusRing(false).Label(ch.Title)
	bg := p.card
	borderCol := p.hairline
	if active {
		bg = navColorHall.Alpha(0.12)
		borderCol = navColorHall
	} else if card.Hovered() {
		bg = p.hover
		borderCol = navColorHall.Alpha(0.5)
	}
	card.Background(bg).Border(1.5, borderCol).Padding(8, 8, 10, 8)

	card.Children(func() {
		ui.Column(c).AlignItems(ui.Center).Gap(8).Children(func() {
			// Square Cover with Cycle Badge
			ui.Box(c).Size(120, 120).Radius(8).Background(p.cardShade).Children(func() {
				if ch.CoverURL != "" {
					a.coverFill(c, ch.CoverURL, 240, 8)
				}
				// 周期标签微徽章 (右上角浮动)
				cycle := getChartUpdateCycle(ch.Title)
				ui.Box(c).Absolute().Top(6).Right(6).Padding(2, 6, 2, 6).Radius(4).
					Background(ui.RGB(0, 0, 0).Alpha(0.65)).Children(func() {
					ui.Text(c, cycle).FontSize(12).FontWeight(600).TextColor(ui.RGB(255, 255, 255))
				})
				if active {
					ui.Box(c).Absolute().Bottom(6).Right(6).Size(24, 24).Radius(12).
						Background(navColorHall).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						ui.Icon(c, iconPlay).Size(12, 12).TextColor(p.onAccent)
					})
				}
			})
			// Title & Tracks count
			titleCol := p.text
			if active {
				titleCol = navColorHall
			}
			ui.Text(c, ch.Title).FontSize(13).FontWeight(600).TextColor(titleCol).MaxLines(1).Center()
			subText := "专线精选"
			if ch.TrackCount > 0 {
				subText = fmt.Sprintf("%d 首音轨", ch.TrackCount)
			}
			ui.Text(c, subText).FontSize(12).TextColor(p.muted).SingleLine().Center()
		})
	})

	if card.Clicked() {
		a.selectServerChart(ch.ID)
	}
}

func (a *app) homePage(c *ui.Context) {
	loading := len(a.serverCharts) == 0 && len(a.featured) == 0
	if loading {
		if a.homeLoading {
			top, bottom := a.insets(c)
			ui.Scroll(c.Key("home-loading")).Grow(1).Padding(top+pageGap, pagePad, bottom+48, pagePad).Children(func() {
				ui.Column(c).Fill().Center().Padding(120, 0, 120, 0).Gap(14).Children(func() {
					ui.Text(c, "⚡ 正在同步 FlashVCP 统一曲库网关 & 精选歌单...").FontSize(15).FontWeight(600).TextColor(a.pal.muted)
				})
			})
			return
		}
		a.centered(c, a.homeErr, a.loadHome)
		return
	}
	top, bottom := a.insets(c)
	p := a.pal

	ui.Scroll(c.Key("home")).TrackScroll(&a.pageScroll).Grow(1).Padding(top+pageGap, pagePad, bottom+56, pagePad).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		// 1. Sleek Header
		ui.Row(c.Key("home-hdr")).AlignItems(ui.Center).Gap(14).Margin(0, 0, 20, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Icon(c, iconHome).Size(22, 22).TextColor(navColorHall)
				ui.Text(c, "音乐大馆").FontSize(22).FontWeight(700).TextColor(p.text)
			})
			ui.Box(c).Padding(3, 10, 3, 10).Radius(6).Background(navColorHall.Alpha(0.10)).Border(1, navColorHall.Alpha(0.22)).Children(func() {
				ui.Text(c, "FlashVCP 官方权威专线曲库 · 4000万冷库 & VIP母带直通").FontSize(12).FontWeight(500).TextColor(navColorHall)
			})
		})

		// 2. 板块一：个性推荐 · 随心听 (DID 画像活跃推荐流 + 31 首冷启动种子)
		a.homeRecommendCard(c)

		// 3. 板块二：听歌频道 (32 大场景模式卡片墙)
		if len(a.listeningModes) > 0 {
			modePills := []string{"全部", "精选场景", "探索发现"}
			a.sectionHeader(c, fmt.Sprintf("听歌频道 (%d大场景)", len(a.listeningModes)), modePills, a.listeningModeCategory, func(cat string) {
				a.listeningModeCategory = cat
			}, func() {
				if len(a.listeningModes) > 0 {
					a.playListeningMode(a.listeningModes[0])
				}
			})

			var filteredModes []vcp.ListeningMode
			for _, m := range a.listeningModes {
				switch a.listeningModeCategory {
				case "精选场景":
					if m.Kind == "regular" {
						filteredModes = append(filteredModes, m)
					}
				case "探索发现":
					if m.Kind != "regular" {
						filteredModes = append(filteredModes, m)
					}
				default:
					filteredModes = append(filteredModes, m)
				}
			}
			modeCols := a.columns(c, 210)
			ui.Grid(c.Key("modes-grid")).Columns(modeCols).GapX(20).GapY(26).Margin(0, 0, 28, 0).Children(func() {
				for i := range filteredModes {
					mode := filteredModes[i]
					sub := mode.Subtitle
					if sub == "" {
						sub = mode.Category
					}
					if a.coverCard(c.Key("mode-"+mode.ID), mode.Title, mode.CoverURL, float64(mode.TrackCount), sub, func() {
						a.playListeningMode(mode)
					}) {
						a.playListeningMode(mode)
					}
				}
			})
		}

		// 4. 板块三：16 大官方权威榜单横向滚动条
		if len(a.serverCharts) > 0 {
			ui.Column(c.Key("charts-section")).Margin(0, 0, 20, 0).Gap(10).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, "官方权威大榜 (16大专线大馆)").FontSize(15).FontWeight(600).TextColor(p.text)
					ui.Text(c, "每日更新 · VIP专线直通").FontSize(12).TextColor(p.muted)
				})
				ui.ScrollHorizontal(c.Key("charts-scroll")).Height(185).Children(func() {
					ui.Row(c).Gap(14).Children(func() {
						for i := range a.serverCharts {
							ch := &a.serverCharts[i]
							a.serverChartCard(c, ch)
						}
					})
				})
			})

			// 2.1 当前选中大榜的快速试听与播控
			var curTitle = "精选曲目"
			for _, ch := range a.serverCharts {
				if ch.ID == a.activeServerChartID {
					curTitle = ch.Title
					break
				}
			}

			ui.Box(c.Key("cur-chart-box")).Padding(18, 20, 18, 20).Radius(14).Background(p.card).Border(1, p.hairline).Margin(0, 0, 24, 0).Children(func() {
				ui.Column(c).Gap(14).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Gap(4).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
								ui.Text(c, curTitle).FontSize(16).FontWeight(600).TextColor(p.text)
								ui.Box(c).Padding(2, 8, 2, 8).Radius(999).Background(navColorHall.Alpha(0.10)).Children(func() {
									ui.Text(c, "专线音轨").FontSize(11.5).FontWeight(500).TextColor(navColorHall)
								})
							})
							sub := fmt.Sprintf("共 %d 首精选音轨 · 专线实时取流", len(a.serverChartTracks))
							if a.serverChartLoading {
								sub = "正在同步服务端专线音轨..."
							}
							ui.Text(c, sub).FontSize(12).TextColor(p.muted)
						})

						ui.Spacer(c)

						// 播放全部 & 随机播放按钮
						if len(a.serverChartTracks) > 0 {
							ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
								playAll := ui.ButtonBase(c.Key("btn-play-all")).Height(34).PaddingX(16).Gap(6).Radius(17).
									Background(navColorHall).AlignItems(ui.Center).FocusRing(false)
								playAll.Children(func() {
									ui.Icon(c, iconPlay).Size(12, 12).TextColor(p.onAccent)
									ui.Text(c, "播放全部").FontSize(12.5).FontWeight(600).TextColor(p.onAccent)
								})
								if playAll.Clicked() {
									a.pl.PlayQueue(a.serverChartTracks, 0)
								}

								shuffleBtn := ui.ButtonBase(c.Key("btn-shuffle")).Height(34).PaddingX(14).Gap(6).Radius(17).
									Background(p.bg).Border(1, p.hairline).AlignItems(ui.Center).FocusRing(false)
								if shuffleBtn.Hovered() {
									shuffleBtn.Background(p.hover)
								}
								shuffleBtn.Children(func() {
									ui.Icon(c, iconShuffle).Size(12, 12).TextColor(p.text)
									ui.Text(c, "随机播放").FontSize(12.5).FontWeight(500).TextColor(p.text)
								})
								if shuffleBtn.Clicked() {
									a.pl.PlayQueue(a.serverChartTracks, -1)
								}
							})
						}
					})

					// 当前榜单前 6 首精选迷你试听行 (两列排布)
					if len(a.serverChartTracks) > 0 {
						previewTracks := a.serverChartTracks
						if len(previewTracks) > 6 {
							previewTracks = previewTracks[:6]
						}
						ui.Grid(c).Columns(min(2, a.columns(c, 360))).GapX(14).GapY(8).Children(func() {
							for idx, tr := range previewTracks {
								songIdx := idx
								track := tr
								row := ui.ButtonBase(c.Key(fmt.Sprintf("mini-tr-%d-%d", songIdx, track.ID))).
									Height(48).Padding(0, 14, 0, 14).Radius(8).Background(p.bg).Border(1, p.hairline.Alpha(0.7)).
									AlignItems(ui.Center).Gap(10).FocusRing(false)
								if row.Hovered() {
									row.Background(p.hover)
								}
								row.Children(func() {
									ui.Textf(c, "%02d", songIdx+1).FontSize(12).TextColor(p.faint).Width(22)
									ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
										ui.Text(c, track.Name).FontSize(13).FontWeight(500).TextColor(p.text).MaxLines(1)
										ui.Text(c, track.ArtistNames()).FontSize(11.5).TextColor(p.muted).MaxLines(1)
									})
									sqBg, sqBorder, sqFg := qualityBadgeColors(p.dark, "sq")
									ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(sqBg).Border(0.8, sqBorder).Children(func() {
										ui.Text(c, "SQ 320K").FontSize(11).FontWeight(700).TextColor(sqFg)
									})
									ui.Icon(c, iconPlay).Size(12, 12).TextColor(navColorHall)
								})
								if row.Clicked() {
									a.pl.PlayQueue(a.serverChartTracks, songIdx)
								}
							}
						})
					}
				})
			})
		}
	})
}

func (a *app) homeRecommendCard(c *ui.Context) {
	if len(a.recommendTracks) == 0 {
		return
	}
	p := a.pal
	slotLabel := "个性推荐 · 随心听"
	switch a.recommendTimeSlot {
	case "late_night":
		slotLabel = "深夜个性推荐 · 随心听"
	case "morning":
		slotLabel = "早安活力推荐 · 随心听"
	case "evening":
		slotLabel = "晚间陪伴推荐 · 随心听"
	}
	didHint := "冷启动精选 31 首 · 即点即播"
	if addr := a.activeNodeAddress(); addr != "" {
		if len(addr) > 10 {
			didHint = fmt.Sprintf("DID 身份卡已同步 (%s…%s) · 越听越懂你", addr[:6], addr[len(addr)-4:])
		} else {
			didHint = "DID 身份卡已同步 · 越听越懂你"
		}
	}

	ui.Box(c.Key("home-recommend-card")).Padding(20, 22, 20, 22).Radius(16).Background(p.card).Border(1, p.hairline).Margin(0, 0, 26, 0).Children(func() {
		ui.Column(c).Gap(14).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Gap(4).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, slotLabel).FontSize(18).FontWeight(700).TextColor(p.text)
						ui.Box(c).Padding(2, 8, 2, 8).Radius(999).Background(p.accent.Alpha(0.14)).Children(func() {
							ui.Text(c, "活跃推荐库").FontSize(11).FontWeight(600).TextColor(p.accent)
						})
					})
					ui.Text(c, didHint).FontSize(12).TextColor(p.muted)
				})
				ui.Spacer(c)
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					playRec := ui.ButtonBase(c.Key("btn-play-recommend")).Height(34).PaddingX(16).Gap(6).Radius(17).
						Background(p.accent).AlignItems(ui.Center).FocusRing(false)
					playRec.Children(func() {
						ui.Icon(c, iconPlay).Size(12, 12).TextColor(p.onAccent)
						ui.Text(c, "立即连播").FontSize(12.5).FontWeight(600).TextColor(p.onAccent)
					})
					if playRec.Clicked() {
						a.pl.PlayQueue(a.recommendTracks, 0)
					}

					refreshLabel := "换一批"
					if a.recommendLoading {
						refreshLabel = "推荐中..."
					}
					refBtn := ui.ButtonBase(c.Key("btn-refresh-recommend")).Height(34).PaddingX(14).Gap(6).Radius(17).
						Background(p.bg).Border(1, p.hairline).AlignItems(ui.Center).FocusRing(false)
					if refBtn.Hovered() {
						refBtn.Background(p.hover)
					}
					refBtn.Children(func() {
						ui.Icon(c, iconShuffle).Size(12, 12).TextColor(p.text)
						ui.Text(c, refreshLabel).FontSize(12.5).FontWeight(500).TextColor(p.text)
					})
					if refBtn.Clicked() {
						a.refreshRecommendFeed(true)
					}
				})
			})

			preview := a.recommendTracks
			if len(preview) > 6 {
				preview = preview[:6]
			}
			ui.Grid(c).Columns(min(2, a.columns(c, 360))).GapX(14).GapY(8).Children(func() {
				for idx, tr := range preview {
					songIdx := idx
					track := tr
					row := ui.ButtonBase(c.Key(fmt.Sprintf("rec-tr-%d-%d", songIdx, track.ID))).
						Height(46).Padding(0, 14, 0, 14).Radius(8).Background(p.bg).Border(1, p.hairline.Alpha(0.7)).
						AlignItems(ui.Center).Gap(10).FocusRing(false)
					if row.Hovered() {
						row.Background(p.hover)
					}
					row.Children(func() {
						ui.Textf(c, "%02d", songIdx+1).FontSize(12).TextColor(p.faint).Width(22)
						ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, track.Name).FontSize(13).FontWeight(500).TextColor(p.text).MaxLines(1)
							ui.Text(c, track.ArtistNames()).FontSize(11.5).TextColor(p.muted).MaxLines(1)
						})
						ui.Icon(c, iconPlay).Size(12, 12).TextColor(p.accent)
					})
					if row.Clicked() {
						a.pl.PlayQueue(a.recommendTracks, songIdx)
					}
				}
			})
		})
	})
}

func weekday(t time.Time) string {
	return [...]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}[t.Weekday()]
}

func (a *app) chartsPage(c *ui.Context) {
	loading := len(a.charts) == 0
	if loading && !a.homeLoading {
		a.centered(c, a.homeErr, a.loadHome)
		return
	}
	top, bottom := a.insets(c)
	ui.Scroll(c.Key("charts")).TrackScroll(&a.pageScroll).Grow(1).Padding(top+pageGap, pagePad, bottom+48, pagePad).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)
		a.heading(c, "排行榜", "每日更新")
			if loading {
				s := a.pageShimmer(c)
				a.chartCardsSkeleton(c, s)
				a.section(c, "全部榜单")
				a.playlistCardsSkeleton(c, s, a.columns(c, 210)*2, 210, true)
				return
			}
			official := a.charts[:min(4, len(a.charts))]
			cols := min(4, max(2, a.columns(c, 260)))
			ui.Grid(c).Columns(cols).Gap(20).Children(func() {
				for i := range official {
					a.chartCard(c.Key(official[i].ID), &official[i])
				}
			})
			if len(a.charts) > 4 {
				a.section(c, "全部榜单")
				rest := a.charts[4:]
				ui.Grid(c).Columns(a.columns(c, 210)).GapX(20).GapY(28).Children(func() {
					for i := range rest {
						a.playlistCard(c.Key(rest[i].ID), &rest[i])
					}
				})
			}
	})
}

// playlistCard is a square cover with the playlist's name below: it lifts
// under the pointer, where a play button shows on it.
func (a *app) playlistCard(c *ui.Context, pl *netease.Playlist) {
	if a.coverCard(c, pl.Name, pl.Cover(), pl.PlayCount, pl.UpdateFreq, func() { a.loadPlaylist(pl.ID, true) }) {
		a.open(route{page: pagePlaylist, id: pl.ID})
	}
}

// coverCard is a playlist's card, or a podcast's: its cover, with how many
// times it was played on it, over its name and a line under that. The
// button on the cover calls play; it reports whether the rest was clicked.
func (a *app) coverCard(c *ui.Context, name, cover string, playCount float64, sub string, play func()) bool {
	p := a.pal
	// From the top: a grid stretches the cards of a row as tall as the
	// tallest, whose name or line under it takes two lines.
	card := ui.ButtonBase(c).Column().Gap(10).AlignItems(ui.Stretch).Justify(ui.Start).FocusRing(false).Label(name)
	hovered := card.Hovered()
	card.Children(func() {
		art := ui.Box(c).AspectRatio(1).Radius(10)
		lift := ui.Pose{}
		if hovered {
			lift = ui.Pose{Y: -3}
			art.Shadow(0, 12, 28, -6, p.cardShade)
		} else {
			art.Shadow(0, 2, 8, -2, p.cardShade)
		}
		art.AnimatePose(lift, ui.Snappy)
		art.Children(func() {
			a.coverFill(c, cover, 400, 10)
			if playCount > 0 {
				ui.Row(c).Absolute().Top(8).Right(8).Padding(2, 7).Radius(999).Gap(3).AlignItems(ui.Center).
					Background(ui.RGBA(0, 0, 0, 0.35)).TextColor(ui.RGB(255, 255, 255)).Children(func() {
					ui.Icon(c, iconHeadset).Size(10, 10)
					ui.Text(c, plays(playCount)).FontSize(12).FontWeight(600)
				})
			}
			a.coverPlayButton(c, hovered, play)
		})
			titleCol := p.text
			if hovered {
				titleCol = p.accent
			}
			ui.Text(c, name).FontSize(13.5).FontWeight(500).TextColor(titleCol).MaxLines(2).LineHeight(1.35)
			if sub != "" {
				ui.Text(c, sub).FontSize(12).TextColor(p.muted).SingleLine().Margin(-6, 0, 0, 0)
			}
	})
	return card.Clicked()
}

// coverFill fills its parent with a cover, its corners rounded by radius.
// The cover rounds itself rather than its parent clipping it: a clip moved
// by a transform, as a card lifting under the pointer, is drawn on the CPU.
func (a *app) coverFill(c *ui.Context, url string, px int, radius float32) {
	bmp := bitmap(a.art.get(netease.Sized(url, px), false))
	box := ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(radius)
	in := artIn(box, bmp)
	if in < 1 {
		box.Background(a.pal.hover)
	}
	box.Children(func() { artImage(c, bmp, radius, in) })
}

// coverPlayButton plays a playlist or a podcast from its card, without
// opening it.
func (a *app) coverPlayButton(c *ui.Context, shown bool, play func()) {
	b := ui.ButtonBase(c.Key("play")).Absolute().Bottom(10).Right(10).Size(38, 38).Radius(999).Center().
		Background(a.pal.accent).TextColor(ui.RGB(255, 255, 255)).Label("播放").FocusRing(false).
		Shadow(0, 4, 12, 0, ui.RGBA(0, 0, 0, 0.3))
	pose := ui.Pose{Fade: 1, Scale: 0.8, Y: 6}
	if shown || b.Hovered() {
		pose = ui.Pose{Scale: 1}
		if b.Hovered() {
			pose.Scale = 1.08
		}
	}
	b.AnimatePose(pose, ui.Snappy)
	b.Children(func() { ui.Icon(c, iconPlay).Size(15, 15).Margin(0, 0, 0, 2) })
	if b.Clicked() {
		play()
	}
}

// chartCard shows a chart with its top three songs beside its cover.
func (a *app) chartCard(c *ui.Context, pl *netease.Playlist) {
	p := a.pal
	card := ui.ButtonBase(c).Gap(14).Padding(12).Radius(14).AlignItems(ui.Center).FocusRing(false).Label(pl.Name)
	hovered := card.Hovered()
	bg := p.hover
	if hovered {
		bg = p.press
	}
	card.Background(card.AnimateColor("bg", bg, ui.Animation{Duration: 140 * time.Millisecond}))
	card.Children(func() {
		ui.Box(c).Size(84, 84).Radius(9).Shadow(0, 3, 10, -2, p.cardShade).Children(func() {
			a.coverFill(c, pl.Cover(), 200, 9)
		})
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(5).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, pl.Name).FontSize(14).FontWeight(700).SingleLine()
				ui.Text(c, pl.UpdateFreq).FontSize(12).TextColor(p.faint).SingleLine()
			})
			for i, line := range pl.Preview {
				ui.Row(c).Gap(7).Children(func() {
					ui.Textf(c, "%d", i+1).FontSize(12).FontWeight(700).Width(10).FontFeatures("tnum").TextColor(p.muted)
					ui.RichText(c,
						ui.Span{Text: line.First, Weight: 500},
						ui.Span{Text: "  " + line.Second, Color: p.muted},
					).FontSize(12).SingleLine().Shrink(1).MinWidth(0)
				})
			}
		})
	})
	if card.Clicked() {
		a.open(route{page: pagePlaylist, id: pl.ID})
	}
}

func trackArtistNames(tr *netease.Track) string {
	if len(tr.Artists) == 0 {
		return "群星"
	}
	var names []string
	for _, ar := range tr.Artists {
		if ar.Name != "" {
			names = append(names, ar.Name)
		}
	}
	if len(names) == 0 {
		return "群星"
	}
	return strings.Join(names, " / ")
}

func (a *app) isPlaylistSaved(id int64) bool {
	for _, p := range a.saved {
		if p.ID == id {
			return true
		}
	}
	return false
}

func (a *app) toggleSavePlaylist(pl *netease.Playlist) {
	if pl == nil {
		return
	}
	if a.isPlaylistSaved(pl.ID) {
		var next []netease.Playlist
		for _, p := range a.saved {
			if p.ID != pl.ID {
				next = append(next, p)
			}
		}
		a.saved = next
	} else {
		a.saved = append([]netease.Playlist{*pl}, a.saved...)
	}
}

func (a *app) playlistPage(c *ui.Context) {
	id := a.route.id
	pl := a.playlists[id]
	if pl == nil {
		if !a.loadingPl[id] {
			a.centered(c, a.plErr[id], func() { a.loadPlaylist(id, false) })
			return
		}
		s := a.pageShimmer(c)
		a.trackSkeleton(c, s, true, func(c *ui.Context) { a.playlistHeaderSkeleton(c, s) })
		return
	}
	a.algerPlaylistPage(c, pl)
}

// algerPlaylistPage renders the modern Alger Music master-detail split layout.
func (a *app) algerPlaylistPage(c *ui.Context, pl *netease.Playlist) {
	top, bottom := a.insets(c)
	p := a.pal

	// 过滤歌曲
	filtered := pl.Tracks
	kw := strings.TrimSpace(strings.ToLower(a.plFilterKeyword))
	if kw != "" {
		var list []netease.Track
		for _, tr := range pl.Tracks {
			nameMatch := strings.Contains(strings.ToLower(tr.Name), kw)
			artistMatch := strings.Contains(strings.ToLower(trackArtistNames(&tr)), kw)
			if nameMatch || artistMatch {
				list = append(list, tr)
			}
		}
		filtered = list
	}

	ui.Column(c.Key("alger-pl-container")).Fill().AlignItems(ui.Stretch).Padding(top+14, pagePad, bottom+24, pagePad).Children(func() {
		a.startMark(c)

		// 1. 顶部 Header 条：歌单大标题 + 歌曲数 + 右侧操作图标组 (100% 满宽弹性排布)
		ui.Row(c.Key("alger-pl-topbar")).FillWidth().Shrink(0).AlignItems(ui.Center).Justify(ui.SpaceBetween).Margin(0, 0, 16, 0).Children(func() {
			// 左侧大标题 (带返回键与最大宽度，避免挤占功能按钮)
			ui.Row(c).AlignItems(ui.Center).Gap(10).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				backBtn := iconButton(c.Key("pl-back"), iconBack, 18, p.muted, "返回")
				if backBtn.Clicked() {
					a.back()
				}
				ui.Text(c, pl.Name).FontSize(19).FontWeight(800).TextColor(p.text).SingleLine().Shrink(1).MinWidth(0)
				ui.Box(c).Padding(1, 6, 1, 6).Radius(4).Background(p.hover).Border(0.8, p.hairline).Children(func() {
					ui.Textf(c, "%d 首", len(pl.Tracks)).FontSize(12).FontWeight(600).TextColor(p.muted)
				})
			})

			// 右侧功能图标条 (▶, ♡, +, ⤓, ⊞, 🔍)
			ui.Row(c).AlignItems(ui.Center).Gap(12).Shrink(0).Children(func() {
				// 播放全部
				playAll := iconButton(c.Key("pl-play-all"), iconPlay, 17, p.muted, "播放全部")
				if playAll.Clicked() {
					if len(filtered) > 0 {
						if a.pl.Shuffle() {
							a.pl.ToggleShuffle()
						}
						a.pl.PlayQueue(filtered, 0)
					}
				}

				// 收藏歌单 (♡ / ♥)
				isSaved := a.isPlaylistSaved(pl.ID)
				favIcon := iconHeart
				favColor := p.muted
				favTip := "收藏歌单"
				if isSaved {
					favIcon = iconHeartFill
					favColor = ui.RGB(235, 75, 75)
					favTip = "已收藏歌单"
				}
				favBtn := iconButton(c.Key("pl-save-btn"), favIcon, 17, favColor, favTip)
				if favBtn.Clicked() {
					a.toggleSavePlaylist(pl)
				}

				// 添加到当前播放队列 (+)
				addQueue := iconButton(c.Key("pl-add-queue"), iconPlus, 17, p.muted, "添加到播放列表")
				if addQueue.Clicked() {
					for _, tr := range filtered {
						a.pl.AppendQueue(tr)
					}
					a.toast = "已添加到当前播放列表"
				}

				// 下载全部 (⤓)
				dlBtn := iconButton(c.Key("pl-download"), iconDownload, 17, p.muted, "下载全部")
				if dlBtn.Clicked() {
					a.toast = "已加入离线缓存队列"
				}

				// 更多操作 (⊞)
				gridBtn := iconButton(c.Key("pl-grid-more"), iconGrid, 17, p.muted, "更多操作")
				gridBtn.Menu(func(m *ui.Menu) {
					if m.Item("随机播放全部").Chosen() {
						if !a.pl.Shuffle() {
							a.pl.ToggleShuffle()
						}
						a.pl.PlayQueue(filtered, 0)
					}
					if m.Item("复制歌单链接").Chosen() {
						copyText(fmt.Sprintf("https://music.163.com/#/playlist?id=%d", pl.ID))
						a.toast = "已复制歌单链接"
					}
					if mine := a.editable(pl.ID); mine != nil {
						m.Separator()
						if m.Item("重命名歌单…").Chosen() {
							a.startRename(mine)
						}
						if m.Item("删除歌单…").Chosen() {
							a.confirmDelete(mine)
						}
					}
				})

				// 搜索过滤 (🔍)
				searchBtn := iconButton(c.Key("pl-search-toggle"), iconSearch, 17, p.muted, "搜索歌单内歌曲")
				if searchBtn.Clicked() {
					a.plFilterOpen = !a.plFilterOpen
					if !a.plFilterOpen {
						a.plFilterKeyword = ""
					}
				}
			})
		})

		// 2. 主体左右分栏布局 (Split Columns: Left 240px Fixed, Right Tracks Scroll 铺满右侧)
		ui.Row(c.Key("alger-pl-body")).FillWidth().AlignItems(ui.Stretch).Gap(28).Grow(1).Shrink(1).MinHeight(0).Children(func() {
			// 左侧固定元数据栏 (封面 + 专区 + 歌曲数 + 简介 + 快捷播放大按钮)
			ui.Column(c.Key("alger-pl-left")).Width(240).Shrink(0).AlignSelf(ui.Start).Gap(14).Children(func() {
				// 240x240 大正方形圆角大封面 (1:1 比例)
				ui.Box(c).Width(240).Height(240).Radius(12).Shadow(0, 10, 24, 0, p.cardShade).Clip().Children(func() {
					a.coverFill(c, pl.Cover(), 600, 12)
				})

				// 专区 / 创建者标识 (小图标 + 专区名)
				creatorName := "云音乐经典专区"
				if pl.Creator.Nickname != "" {
					creatorName = pl.Creator.Nickname
				}
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Box(c).Size(16, 16).Radius(8).Background(ui.RGB(245, 166, 35)).Center().Children(func() {
						ui.Text(c, "★").FontSize(12).FontWeight(700).TextColor(ui.RGB(255, 255, 255))
					})
					ui.Text(c, creatorName).FontSize(12.5).FontWeight(600).TextColor(p.text).SingleLine()
				})

				// 歌曲总数与更新信息
				meta := fmt.Sprintf("歌曲总数: %d 首", len(pl.Tracks))
				if pl.PlayCount > 0 {
					meta += " · " + plays(pl.PlayCount) + " 次播放"
				}
				ui.Text(c, meta).FontSize(12).TextColor(p.muted)

				// 歌单简介
				if d := strings.TrimSpace(pl.Description); d != "" {
					cleanDesc := strings.ReplaceAll(d, "\n", " ")
					ui.Text(c, cleanDesc).FontSize(12).LineHeight(1.45).TextColor(p.muted).MaxLines(4)
				}

				// 快捷播控胶囊大按钮组 (播放全部 + 随机播放)
				ui.Row(c).FillWidth().Gap(10).Margin(6, 0, 0, 0).Children(func() {
					btnPlay := pillButton(c.Key("left-play-all"), iconPlay, "播放全部", p.accent, p.onAccent).Grow(1).FocusRing(false)
					if btnPlay.Clicked() {
						if len(filtered) > 0 {
							if a.pl.Shuffle() {
								a.pl.ToggleShuffle()
							}
							a.pl.PlayQueue(filtered, 0)
						}
					}
					btnShuffle := pillButton(c.Key("left-shuffle"), iconShuffle, "随机播放", p.card, p.text).Grow(1).Border(1, p.hairline).FocusRing(false)
					if btnShuffle.Clicked() {
						if len(filtered) > 0 {
							if !a.pl.Shuffle() {
								a.pl.ToggleShuffle()
							}
							a.pl.PlayQueue(filtered, 0)
						}
					}
				})
			})

			// 右侧歌曲列表区 (自适应撑满剩余全部宽度)
			ui.Column(c.Key("alger-pl-right")).Grow(1).Shrink(1).MinWidth(0).MinHeight(0).AlignItems(ui.Stretch).Gap(8).Children(func() {
				// 搜索过滤条 (若点击 🔍 展开)
				if a.plFilterOpen {
					ui.Row(c.Key("pl-filter-bar")).FillWidth().AlignItems(ui.Center).Gap(10).Margin(0, 0, 6, 0).Children(func() {
						ui.Box(c).Height(32).Width(260).Radius(16).Background(p.hover).Border(1, p.hairline).Padding(0, 10, 0, 10).AlignItems(ui.Center).Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Icon(c, iconSearch).Size(13, 13).TextColor(p.muted)
								ui.TextInput(c.Key("pl-kw-input"), &a.plFilterKeyword).Placeholder("搜索歌单内歌曲或歌手…").FontSize(12).Grow(1)
								if a.plFilterKeyword != "" {
									clearBtn := iconButton(c.Key("clear-kw"), iconX, 12, p.muted, "清除")
									if clearBtn.Clicked() {
										a.plFilterKeyword = ""
									}
								}
							})
						})
						ui.Textf(c, "共找到 %d 首匹配歌曲", len(filtered)).FontSize(12).TextColor(p.muted)
					})
				}

				// 列表滚动容器 (铺满横向所有可用宽度，并严格裁剪防止滚动溢出遮挡顶栏)
				ui.Scroll(c.Key("alger-pl-tracks-scroll")).TrackScroll(&a.plScroll).Grow(1).FillWidth().MinHeight(0).Clip().AlignItems(ui.Stretch).Children(func() {
					ui.Column(c).FillWidth().AlignItems(ui.Stretch).Gap(4).Children(func() {
						for i := range filtered {
							tr := &filtered[i]
							a.algerTrackRow(c, pl, tr, i, filtered)
						}
					})
				})
			})
		})
	})
}

// algerTrackRow renders a single modern Alger-style track row, stretched to 100% width.
func (a *app) algerTrackRow(c *ui.Context, pl *netease.Playlist, tr *netease.Track, i int, tracks []netease.Track) {
	p := a.pal
	cur := a.pl.Current()
	playing := cur != nil && cur.ID == tr.ID

	row := ui.ButtonBase(c.Key(fmt.Sprintf("pl-tr-%d-%d", pl.ID, tr.ID))).
		FillWidth().Height(56).Padding(0, 12, 0, 14).Radius(8).AlignItems(ui.Center).FocusRing(false).Label(tr.Name)
	hovered := row.Hovered()

	bg := ui.Transparent
	switch {
	case playing:
		bg = p.accent.Alpha(0.08)
	case hovered:
		bg = p.hover
	}
	row.Background(row.AnimateColor("bg", bg, ui.Animation{Duration: 100 * time.Millisecond}))

	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
			// 1. 左侧序号 / 正在播放波形 / 悬浮播放图标 (固定宽 28)
			ui.Box(c).Width(28).Center().Children(func() {
				switch {
				case playing:
					a.nowPlayingBars(c)
				case hovered && tr.Playable():
					ui.Icon(c, iconPlay).Size(14, 14).TextColor(p.accent)
				default:
					ui.Textf(c, "%02d", i+1).FontSize(12.5).FontFeatures("tnum").TextColor(p.faint)
				}
			})

			// 2. 40x40 圆角小专辑封面
			ui.Box(c).Size(40, 40).Radius(6).Background(p.cardShade).Clip().Children(func() {
				coverURL := tr.Album.PicURL
				if coverURL != "" {
					a.coverFill(c, coverURL, 120, 6)
				}
			})

			// 3. 歌名与歌手两行垂直居中排布 (占据中间全部剩余弹性宽度)
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
				titleCol := p.text
				if playing {
					titleCol = p.accent
				}
				spans := []ui.Span{{Text: tr.Name, Weight: 600, Color: titleCol}}
				if len(tr.Alias) > 0 {
					spans = append(spans, ui.Span{Text: "（" + tr.Alias[0] + "）", Color: p.faint})
				}
				ui.RichText(c, spans...).FontSize(13.5).SingleLine()

				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					trackQualityBadge(c, p.dark, tr)

					if !tr.Playable() {
						ui.Text(c, "VIP").FontSize(12).FontWeight(800).TextColor(p.accent).Padding(0, 4).Radius(3).Border(1, p.accent.Alpha(0.6))
					}
					a.artistLinks(c, tr, p.muted, p.text).FontSize(12).SingleLine().Shrink(1).MinWidth(0)
					if tr.Album.Name != "" {
						ui.Text(c, "· "+tr.Album.Name).FontSize(12).TextColor(p.faint).SingleLine().Shrink(1).MinWidth(0)
					}
				})
			})

			// 4. 歌曲时长展示 (固定宽 50px，右对齐)
			if tr.Duration > 0 {
				durMin := tr.Duration / 60000
				durSec := (tr.Duration % 60000) / 1000
				ui.Text(c, fmt.Sprintf("%02d:%02d", durMin, durSec)).FontSize(12).TextColor(p.faint).Width(50)
			}

			// 5. 右侧两个操作按钮：爱心 (♡/♥) + 圆底播放键 (▶)
			ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
				// 爱心按钮 (宽 32 高 32，浅圆底)
				isLiked := a.isLiked(tr)
				heartIcon := iconHeart
				heartColor := p.muted
				if isLiked {
					heartIcon = iconHeartFill
					heartColor = ui.RGB(235, 75, 75) // 鲜明红心
				}
				heartBtn := ui.ButtonBase(c.Key(fmt.Sprintf("row-fav-%d", tr.ID))).Size(32, 32).Radius(16).
					Background(p.hover.Alpha(0.6)).Center().FocusRing(false).Role(ui.RoleButton).Label("喜欢")
				heartBtn.Children(func() {
					ui.Icon(c, heartIcon).Size(15, 15).TextColor(heartColor)
				})
				if heartBtn.Clicked() {
					a.toggleLike(tr)
				}

				// 播放按钮 (宽 32 高 32 圆形，当前播放高亮翡翠绿，未播放浅灰底)
				playBg := p.hover
				playIconColor := p.text
				playIcon := iconPlay
				if playing {
					playBg = p.accent
					playIconColor = p.onAccent
					if a.pl.Playing() {
						playIcon = iconPause
					}
				}
				playCircle := ui.ButtonBase(c.Key(fmt.Sprintf("row-play-%d", tr.ID))).Size(32, 32).Radius(16).
					Background(playBg).Center().FocusRing(false).Role(ui.RoleButton).Label("播放")
				playCircle.Children(func() {
					ui.Icon(c, playIcon).Size(14, 14).TextColor(playIconColor)
				})
				if playCircle.Clicked() {
					if playing {
						a.pl.TogglePlay()
					} else {
						a.pl.PlayQueue(tracks, i)
					}
				}
			})
		})
	})

	if row.Clicked() {
		a.pl.PlayQueue(tracks, i)
	}
	if row.RightClicked() {
		a.songMenuTrack = tr
		a.songMenuOpen = true
	}
}

func (a *app) playlistHeader(c *ui.Context, pl *netease.Playlist) {
	p := a.pal
	ui.Row(c).Gap(28).AlignItems(ui.End).Padding(0, 0, 26, 0).Children(func() {
		ui.Box(c).Size(212, 212).Radius(14).Shadow(0, 18, 40, -10, p.cardShade).Children(func() {
			a.coverFill(c, pl.Cover(), 600, 14)
		})
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(8).Children(func() {
			kind := "歌单"
			if pl.UpdateFreq != "" {
				kind = "榜单 · " + pl.UpdateFreq
			}
			ui.Text(c, kind).FontSize(12).FontWeight(600).TextColor(p.accent)
			ui.Text(c, pl.Name).FontSize(30).FontWeight(800).LetterSpacing(-0.6).MaxLines(2).LineHeight(1.2)
			var meta []string
			if pl.Creator.Nickname != "" {
				meta = append(meta, pl.Creator.Nickname)
			}
			meta = append(meta, fmt.Sprintf("%d 首", len(pl.Tracks)))
			if pl.PlayCount > 0 {
				meta = append(meta, plays(pl.PlayCount)+" 次播放")
			}
			ui.Text(c, strings.Join(meta, " · ")).FontSize(13).TextColor(p.muted)
			if d := strings.TrimSpace(pl.Description); d != "" {
				ui.Text(c, strings.ReplaceAll(d, "\n", " ")).FontSize(12.5).TextColor(p.muted).MaxLines(2).LineHeight(1.45).Margin(2, 0, 0, 0)
			}
			ui.Row(c).Gap(10).Margin(10, 0, 0, 0).Children(func() {
				if pillButton(c.Key("play"), iconPlay, "播放全部", p.accent, p.onAccent).Clicked() {
					if a.pl.Shuffle() {
						a.pl.ToggleShuffle()
					}
					a.pl.PlayQueue(pl.Tracks, firstPlayable(pl.Tracks))
				}
				if pillButton(c.Key("shuffle"), iconShuffle, "随机播放", p.hover.Over(p.bg), p.text).Clicked() {
					if !a.pl.Shuffle() {
						a.pl.ToggleShuffle()
					}
					a.pl.PlayQueue(pl.Tracks, firstPlayable(pl.Tracks))
				}
				// 收藏歌单
				isSaved := a.isPlaylistSaved(pl.ID)
				favIcon := iconHeart
				favText := "收藏歌单"
				favBg := p.hover.Over(p.bg)
				favCol := p.text
				if isSaved {
					favIcon = iconHeartFill
					favText = "已收藏"
					favBg = ui.RGB(235, 75, 75).Alpha(0.15)
					favCol = ui.RGB(235, 75, 75)
				}
				if pillButton(c.Key("save-pl"), favIcon, favText, favBg, favCol).Clicked() {
					a.toggleSavePlaylist(pl)
				}
				// 加入队列
				if pillButton(c.Key("add-queue"), iconPlus, "加入队列", p.hover.Over(p.bg), p.text).Clicked() {
					for _, tr := range pl.Tracks {
						a.pl.AppendQueue(tr)
					}
					a.toast = "已添加到当前播放列表"
				}
				// 离线缓存
				if pillButton(c.Key("dl-all"), iconDownload, "离线缓存", p.hover.Over(p.bg), p.text).Clicked() {
					a.toast = "已加入离线缓存队列"
				}
				more := iconButton(c.Key("more"), iconMore, 18, p.muted, "更多")
				more.Menu(func(m *ui.Menu) {
					if m.Item("复制歌单链接").Chosen() {
						copyText(fmt.Sprintf("https://music.163.com/#/playlist?id=%d", pl.ID))
						a.toast = "已复制歌单链接"
					}
					if mine := a.editable(pl.ID); mine != nil {
						m.Separator()
						if m.Item("重命名…").Chosen() {
							a.startRename(mine)
						}
						if m.Item("删除歌单…").Chosen() {
							a.confirmDelete(mine)
						}
					}
				})
				switch {
				case pl.SpecialType != 5:
				case a.pl.Radio() == heartRadio:
					if pillButton(c.Key("heart"), iconX, "退出心动模式", p.hover.Over(p.bg), p.text).Clicked() {
						a.exitRadio()
					}
				default:
					label := "心动模式"
					if a.radioStarting == heartRadio {
						label = "正在开启…"
					}
					if pillButton(c.Key("heart"), iconHeartFill, label, p.hover.Over(p.bg), p.text).Clicked() {
						a.startHeartMode()
					}
				}
			})
		})
	})
}

// trackRows lists tracks under a header, which scrolls with them; a click
// plays the list from the track clicked.
func (a *app) trackRows(c *ui.Context, tracks []netease.Track, covers bool, header func(c *ui.Context), footer ...func(c *ui.Context)) {
	p := a.pal
	cur := a.pl.Current()
	// A song's menu can take it out of the playlist it is listed in.
	var pid int64
	if a.route.page == pagePlaylist {
		pid = a.route.id
	}
	w, _ := c.Size()
	// An album's page has no column of the album its songs are on.
	wide := w-sidebarWidth > 820 && a.route.page != pageAlbum
	top, bottom := a.insets(c)
	// Rows out of view are not built, their marks with them: a list
	// scrolled away from its start or end has content under the bars.
	a.underTop, a.underBottom = true, true
	rows := len(tracks) + 1 + len(footer)
	ui.List(c.Key(a.route), &a.trackList, rows, func(i int) {
		if i == 0 {
			ui.Column(c).Children(func() {
				a.startMark(c)
				header(c)
			})
			return
		}
		if i == rows-1 {
			defer a.endMark(c)
		}
		if i > len(tracks) {
			footer[i-len(tracks)-1](c)
			return
		}
			i--
			tr := &tracks[i]
			playing := cur != nil && cur.ID == tr.ID
			row := ui.ButtonBase(c.Key(tr.ID)).Height(56).Padding(0, 12, 0, 12).Gap(14).Radius(12).AlignItems(ui.Center).FocusRing(false).Label(tr.Name)
			if row.RightClicked() {
				a.songMenuTrack = tr
				a.songMenuOpen = true
			}
			hovered := row.Hovered()
			bg := ui.Transparent
			switch {
			case playing:
				bg = p.accent.Alpha(0.09)
			case hovered:
				bg = p.hover
			}
			row.Background(row.AnimateColor("bg", bg, ui.Animation{Duration: 100 * time.Millisecond}))
			if !tr.Playable() {
				row.Opacity(0.42)
			}
			row.Children(func() {
				ui.Box(c).Width(26).Center().Children(func() {
					switch {
					case playing:
						a.nowPlayingBars(c)
					case hovered && tr.Playable():
						ui.Icon(c, iconPlay).Size(14, 14).TextColor(p.accent)
					default:
						ui.Textf(c, "%d", i+1).FontSize(13).FontFeatures("tnum").TextColor(p.faint)
					}
				})
				if covers {
					a.cover(c, tr.Album.PicURL, 120, 44, 10)
				}
				ui.Column(c).Grow(3).Basis(0).MinWidth(0).Gap(3).Children(func() {
					name := p.text
					if playing {
						name = p.accent
					}
					spans := []ui.Span{{Text: tr.Name, Weight: 600, Color: name}}
					if len(tr.Alias) > 0 {
						spans = append(spans, ui.Span{Text: "（" + tr.Alias[0] + "）", Color: p.faint})
					}
					ui.RichText(c, spans...).FontSize(14.5).SingleLine()
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						trackQualityBadge(c, p.dark, tr)
						if !tr.Playable() {
							ui.Text(c, "VIP").FontSize(12).FontWeight(800).TextColor(p.accent).Padding(0, 4).Radius(3).Border(1, p.accent.Alpha(0.6))
						}
						a.artistLinks(c, tr, p.muted, p.text).FontSize(12.5).SingleLine().Shrink(1).MinWidth(0)
						if !wide && tr.Album.Name != "" {
							ui.Text(c, "· "+tr.Album.Name).FontSize(12).TextColor(p.faint).SingleLine().Shrink(1).MinWidth(0)
						}
						if tr.Reason != "" {
							ui.Text(c, tr.Reason).FontSize(12).FontWeight(600).TextColor(p.accent).Padding(1, 6).Radius(999).Background(p.accent.Alpha(0.1)).SingleLine()
						}
					})
				})
				if wide {
					album := ui.RichText(c).Grow(2).Basis(0).MinWidth(0).FontSize(12.5).TextColor(p.muted).SingleLine()
					album.Children(func() {
						if tr.Album.ID == 0 {
							ui.Text(c, tr.Album.Name)
						} else {
							a.link(c.Key("album"), tr.Album.Name, p.muted, p.text, route{page: pageAlbum, id: tr.Album.ID})
						}
					})
				}
				// A liked song's heart shows; the others' as the pointer is on them.
				ui.Box(c).Size(32, 32).Center().Children(func() {
					if a.liked[tr.ID] || hovered {
						a.likeButton(c.Key("like"), tr, 15, p.muted)
					}
				})
				// Three dots "···" more button
				ui.Box(c).Size(32, 32).Center().Children(func() {
					if hovered || (a.songMenuOpen && a.songMenuTrack != nil && a.songMenuTrack.ID == tr.ID) {
						moreBtn := iconButton(c.Key("row-more"), iconMore, 16, p.muted, "更多")
						if moreBtn.Clicked() {
							a.songMenuTrack = tr
							a.songMenuOpen = !a.songMenuOpen
						}
					}
				})
				ui.Text(c, clock(tr.Length())).FontSize(12.5).FontFeatures("tnum").TextColor(p.faint).Width(44).TextAlign(ui.End)
			})
			if a.songMenuOpen && a.songMenuTrack != nil && a.songMenuTrack.ID == tr.ID {
				a.songApplePopover(c, row, tr, pid)
			}
			if row.Clicked() && tr.Playable() {
				a.pl.PlayQueue(tracks, i)
			}
	}).Grow(1).Padding(top+pageGap, pagePad-12, bottom+32, pagePad-12).ScrollbarInsets(top, 0, bottom, 0)
}

// nowPlayingBars dance in the row of the track playing.
func (a *app) nowPlayingBars(c *ui.Context) {
	color := a.pal.accent
	ui.Box(c).Size(16, 14).Draw(func(p *ui.Painter, r ui.Rect) {
		lv, live := a.pl.Levels()
		a.rowBars.step(p.Now(), lv, live)
		drawBars(p, r, &a.rowBars, 4, color, 2.5)
		if live || a.rowBars.group(0, player.Bands) > 0.01 {
			p.AnimationFrame()
		}
	})
}

// favoritesPage renders the standalone "我喜欢的音乐" asset view (100% sync with mobile).
func (a *app) favoritesPage(c *ui.Context) {
	p := a.pal
	top, bottom := a.insets(c)

	ui.Scroll(c.Key("fav-scroll")).Grow(1).Padding(top+pageGap, pagePad, bottom+48, pagePad).Children(func() {
		// Hero 区域
		ui.Row(c.Key("fav-hero")).AlignItems(ui.Center).Gap(24).Margin(0, 0, 28, 0).Children(func() {
			// 红金爱心大封面 (120x120)
			ui.Box(c).Size(120, 120).Radius(16).Background(ui.RGB(239, 68, 68)).
				Border(1, ui.RGB(255, 255, 255).Alpha(0.2)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Icon(c, iconHeartFill).Size(56, 56).TextColor(ui.RGB(255, 255, 255))
			})

			// 右侧信息栏
			ui.Column(c).Gap(10).Grow(1).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(ui.RGB(239, 68, 68).Alpha(0.12)).Border(0.8, ui.RGB(239, 68, 68).Alpha(0.3)).Children(func() {
						ui.Text(c, "MY ASSET · 我的资产").FontSize(12).FontWeight(700).TextColor(ui.RGB(239, 68, 68))
					})
					ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(ui.RGB(16, 185, 129).Alpha(0.12)).Border(0.8, ui.RGB(16, 185, 129).Alpha(0.3)).Children(func() {
						ui.Text(c, "⚡ 与手机端实时同步").FontSize(12).FontWeight(600).TextColor(ui.RGB(16, 185, 129))
					})
				})

				ui.Text(c, "我喜欢的音乐").FontSize(26).FontWeight(800).TextColor(p.text)

				ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Text(c, fmt.Sprintf("共收藏 %d 首歌曲", len(a.favoriteTracks))).FontSize(13).FontWeight(500).TextColor(p.muted)
					ui.Text(c, "•  去中心化专线 FLAC / SQ 直通").FontSize(12).TextColor(p.faint)
				})

				// 播控动作按钮
				if len(a.favoriteTracks) > 0 {
					ui.Row(c).Gap(10).Margin(4, 0, 0, 0).Children(func() {
						btnPlay := pillButton(c.Key("fav-play-all"), iconPlay, "播放全部", p.accent, p.onAccent).FocusRing(false)
						if btnPlay.Clicked() {
							a.pl.PlayQueue(a.favoriteTracks, 0)
						}
						btnShuffle := pillButton(c.Key("fav-shuffle"), iconShuffle, "随机播放", p.card, p.text).Border(1, p.hairline).FocusRing(false)
						if btnShuffle.Clicked() {
							a.pl.PlayQueue(a.favoriteTracks, -1)
						}
					})
				}
			})
		})

		// 歌曲列表区域
		if len(a.favoriteTracks) == 0 {
			ui.Column(c).Fill().Center().Padding(60, 0, 60, 0).Gap(12).Children(func() {
				ui.Icon(c, iconHeart).Size(48, 48).TextColor(p.faint)
				ui.Text(c, "还没有喜欢的音乐").FontSize(16).FontWeight(600).TextColor(p.muted)
				ui.Text(c, "在「音乐大馆」或「沉浸刷歌」中点击红心即可在此收藏，手机端与电脑端实时同步").FontSize(13).TextColor(p.faint)
			})
			return
		}

		// 表头
		ui.Row(c).Padding(0, 12, 8, 12).Border(1, p.hairline).Children(func() {
			ui.Text(c, "#").FontSize(12).FontWeight(600).TextColor(p.faint).Width(32)
			ui.Text(c, "歌曲标题").FontSize(12).FontWeight(600).TextColor(p.faint).Grow(2)
			ui.Text(c, "歌手").FontSize(12).FontWeight(600).TextColor(p.faint).Grow(1)
			ui.Text(c, "时长").FontSize(12).FontWeight(600).TextColor(p.faint).Width(60)
			ui.Text(c, "操作").FontSize(12).FontWeight(600).TextColor(p.faint).Width(50)
		})

		// 歌曲逐行
		for i, tr := range a.favoriteTracks {
			idx := i
			track := tr
			playing := a.pl.Current() != nil && a.pl.Current().ID == track.ID

			row := ui.ButtonBase(c.Key(fmt.Sprintf("fav-tr-%d-%d", idx, track.ID))).Height(48).Padding(0, 12, 0, 12).
				Radius(8).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false)

			bg := ui.Transparent
			if playing {
				bg = p.accent.Alpha(0.1)
			} else if row.Hovered() {
				bg = p.hover
			}
			row.Background(bg)

			row.Children(func() {
				// 序号或播放中动态柱
				if playing {
					a.nowPlayingBars(c)
					ui.Box(c).Width(16)
				} else {
					ui.Text(c, fmt.Sprintf("%02d", idx+1)).FontSize(12).FontWeight(500).TextColor(p.faint).Width(32)
				}

				// 封面与标题
				ui.Row(c).AlignItems(ui.Center).Gap(10).Grow(2).Children(func() {
					if track.Album.PicURL != "" {
						ui.Box(c).Size(34, 34).Radius(5).Background(p.cardShade).Children(func() {
							art := a.art.get(track.Album.PicURL, false)
							if art != nil && art.bmp != nil {
								artImage(c, art.bmp, 5, 1)
							}
						})
					}
					ui.Column(c).Justify(ui.Center).Gap(2).Children(func() {
						titleColor := p.text
						if playing {
							titleColor = p.accent
						}
						ui.Text(c, track.Name).FontSize(13.5).FontWeight(500).TextColor(titleColor).MaxLines(1)
						ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
							sqBg, sqBorder, sqFg := qualityBadgeColors(p.dark, "sq")
							ui.Box(c).Padding(1, 4, 1, 4).Radius(3).Background(sqBg).Border(0.8, sqBorder).Children(func() {
								ui.Text(c, "SQ 320K").FontSize(11).FontWeight(700).TextColor(sqFg)
							})
						})
					})
				})

				// 歌手
				ui.Text(c, track.ArtistNames()).FontSize(12.5).TextColor(p.muted).Grow(1).MaxLines(1)

				// 时长
				durMin := track.Duration / 60000
				durSec := (track.Duration % 60000) / 1000
				ui.Text(c, fmt.Sprintf("%02d:%02d", durMin, durSec)).FontSize(12).TextColor(p.faint).Width(60)

				// 取消喜欢爱心
				heartBtn := ui.ButtonBase(c.Key(fmt.Sprintf("fav-del-%d", track.ID))).Size(28, 28).Radius(6).
					AlignItems(ui.Center).Justify(ui.Center).FocusRing(false)
				if heartBtn.Hovered() {
					heartBtn.Background(p.hover)
				}
				heartBtn.Children(func() {
					ui.Icon(c, iconHeartFill).Size(16, 16).TextColor(ui.RGB(239, 68, 68))
				})
				if heartBtn.Clicked() {
					a.toggleLike(&track)
				}
			})

			if row.Clicked() {
				a.pl.PlayQueue(a.favoriteTracks, idx)
			}
		}
	})
}
