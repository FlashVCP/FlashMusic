package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/vcp"
)

var cinemaCategories = []string{"全部", "电影", "电视剧", "动漫", "纪录片", "电视直播"}

func (a *app) cinemaPage(c *ui.Context) {
	a.ensureCinema()
	if a.cinema.selected != nil {
		a.cinemaPlayerPage(c)
		return
	}
	s := &a.cinema
	p := a.pal
	top, bottom := a.insets(c)

	ui.Scroll(c.Key("cinema-library")).TrackScroll(&a.pageScroll).Grow(1).FillWidth().
		Padding(top+pageGap, pagePad, bottom+32, pagePad).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		// 1. 顶栏标题区 + 体验表达徽标 + 快速搜索
		ui.Row(c.Key("cinema-header")).FillWidth().Gap(14).AlignItems(ui.Center).Margin(0, 0, 16, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Icon(c, iconTv).Size(24, 24).TextColor(p.accent)
				ui.Text(c, "影视大厅").FontSize(23).FontWeight(800).TextColor(p.text)

				// 体验品质标识胶囊
				ui.Box(c.Key("cinema-quality-badge")).Padding(3, 8, 3, 8).Radius(6).
					Background(p.accent.Alpha(0.12)).Border(0.8, p.accent.Alpha(0.3)).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "🎬 4K蓝光原画 · 全网热播专线").FontSize(12).FontWeight(650).TextColor(p.accent)
				})
			})

			ui.Spacer(c)

			// 搜索框
			ui.Row(c.Key("cinema-search-bar")).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.TextInputBase(c.Key("cinema-query"), &s.query).
					Placeholder("搜索片名、演员或简介").Label("搜索影视").
					Width(260).Height(34).PaddingX(12).Radius(8).Background(p.card).Border(1, p.hairline).
					OnChange(func() {
						a.filterCinema(true)
					}).
					OnSubmit(func() {
						a.filterCinema(false)
					})
				if s.query != "" {
					a.cinemaButton(c.Key("cinema-clear"), "清除", false).OnClick(func() {
						s.query = ""
						a.filterCinema(false)
					})
				}
			})
		})

		// 2. 一级分类大标签胶囊栏 (全部 / 电影 / 电视剧 / 动漫 / 纪录片 / 电视直播)
		ui.Row(c.Key("cinema-categories")).Gap(8).AlignItems(ui.Center).Margin(0, 0, 12, 0).Children(func() {
			for _, category := range cinemaCategories {
				cat := category
				isSelected := s.category == cat || (s.category == "" && cat == "全部")
				btn := ui.ButtonBase(c.Key("cat-"+cat)).Label(cat).Height(34).PaddingX(14).Radius(8).Center().FocusRing(false)
				bg, fg := p.card, p.muted
				if isSelected {
					bg, fg = p.accent, p.onAccent
				} else if btn.Hovered() {
					bg, fg = p.hover, p.text
				}
				btn.Background(bg).TextColor(fg).Children(func() {
					ui.Text(c, cat).FontSize(13).FontWeight(650)
				})
				if btn.Clicked() {
					if s.category != cat {
						s.category = cat
						if cat == "纪录片" {
							s.rankBoard = "top_rated"
						} else {
							s.rankBoard = "hot"
						}
						s.subTag = "全部"
						if cat == "电视直播" {
							if len(s.liveChannels) == 0 {
								a.loadCinema(1, false)
							} else {
								s.applyFilterAndSort()
							}
						} else {
							s.applyFilterAndSort()
						}
						a.redraw()
					}
				}
			}

			ui.Spacer(c)
			if s.category == "电视直播" {
				if len(s.filteredLive) > 0 {
					ui.Textf(c, "共 %d 个电视频道", len(s.filteredLive)).FontSize(12).TextColor(p.muted)
				}
			} else if len(s.list) > 0 {
				ui.Textf(c, "共 %d 部影视", len(s.list)).FontSize(12).TextColor(p.muted)
			}
		})

		// 3. 二级精选榜单栏 (专属 RankBoards 体验胶囊)
		rankBoards := rankBoardsForCategory(s.category)
		if len(rankBoards) > 0 {
			ui.Row(c.Key("cinema-rank-boards")).Gap(8).AlignItems(ui.Center).Margin(0, 0, 10, 0).Children(func() {
				for _, board := range rankBoards {
					b := board
					isSel := s.rankBoard == b.ID
					btn := ui.ButtonBase(c.Key("board-"+b.ID)).Label(b.Label).Height(28).PaddingX(10).Radius(6).Center().FocusRing(false)
					bg, fg := ui.Transparent, p.muted
					borderCol := p.hairline
					if isSel {
						bg = p.accent.Alpha(0.14)
						fg = p.accent
						borderCol = p.accent.Alpha(0.4)
					} else if btn.Hovered() {
						bg = p.hover
						fg = p.text
					}
					btn.Background(bg).Border(0.8, borderCol).TextColor(fg).Children(func() {
						ui.Text(c, b.Label).FontSize(12).FontWeight(600)
					})
					if btn.Clicked() {
						if s.rankBoard != b.ID {
							s.rankBoard = b.ID
							s.applyFilterAndSort()
							a.redraw()
						}
					}
				}
			})
		}

		// 4. 三级题材细分筛选标签栏 (SubTags)
		subTags := subTagsForCategory(s.category)
		if len(subTags) > 0 {
			ui.Row(c.Key("cinema-sub-tags")).Gap(6).AlignItems(ui.Center).Margin(0, 0, 16, 0).Children(func() {
				ui.Text(c, "题材分类:").FontSize(12).TextColor(p.faint).Margin(0, 4, 0, 0)
				for _, tag := range subTags {
					tg := tag
					isSel := s.subTag == tg || (s.subTag == "" && tg == "全部")
					pill := ui.ButtonBase(c.Key("sub-"+tg)).Label(tg).Height(26).PaddingX(9).Radius(5).Center().FocusRing(false)
					bg, fg := p.cardShade, p.muted
					if isSel {
						bg = p.accent
						fg = p.onAccent
					} else if pill.Hovered() {
						bg = p.hover
						fg = p.text
					}
					pill.Background(bg).TextColor(fg).Children(func() {
						ui.Text(c, tg).FontSize(12)
					})
					if pill.Clicked() {
						if s.subTag != tg {
							s.subTag = tg
							s.applyFilterAndSort()
							a.redraw()
						}
					}
				}
			})
		}

		// 4.5 继续观看 (本地+云端同步断点续播条)
		if s.query == "" && s.category != "电视直播" {
			a.renderCinemaContinueWatchingBar(c)
		}

		// 5. 错误提示或加载中 (只有在没有任何可用数据/缓存时才显示阻断式全屏报错)
		if s.catalogErrorPage != 0 && len(s.list) == 0 && len(s.rawPool) == 0 && len(s.liveChannels) == 0 {
			a.cinemaMessage(c.Key("cinema-catalog-error"), "连接站点片库遇到波动", "立即重试", func() {
				a.loadCinema(s.catalogErrorPage, false)
			})
			return
		} else if s.catalogBusy && len(s.list) == 0 && len(s.liveChannels) == 0 {
			ui.Column(c.Key("cinema-loading")).FillWidth().Center().Padding(60, 20, 60, 20).Children(func() {
				ui.Text(c, "正在载入海量超清影视片库…").FontSize(14).TextColor(p.muted)
			})
			return
		}

		// 6. 内容呈现：电视直播 vs 影视卡片网格
		if s.category == "电视直播" {
			if len(s.filteredLive) == 0 {
				ui.Column(c.Key("cinema-live-empty")).FillWidth().Center().Padding(60, 20, 60, 20).Children(func() {
					ui.Text(c, "暂无符合条件的电视频道").FontSize(14).TextColor(p.muted)
				})
			} else {
				ui.Grid(c.Key("cinema-live-grid")).FillWidth().Columns(max(2, a.columns(c, 240))).GapX(16).GapY(16).Children(func() {
					for _, ch := range s.filteredLive {
						a.cinemaLiveCard(c.Key(ch.ChannelID), ch)
					}
				})
			}
			return
		}

		if len(s.list) == 0 {
			ui.Column(c.Key("cinema-empty")).FillWidth().Center().Padding(60, 20, 60, 20).Children(func() {
				ui.Text(c, "没有找到符合条件的影视，尝试更换题材或清除搜索词").FontSize(14).TextColor(p.muted)
			})
			return
		}

		// 影视海报卡片网格 (采用现代视效比例)
		ui.Grid(c.Key("cinema-grid")).FillWidth().Columns(max(3, a.columns(c, 168))).GapX(16).GapY(22).Children(func() {
			for i, item := range s.list {
				rankNum := 0
				if s.rankBoard != "" && s.rankBoard != "hot" {
					rankNum = i + 1
				}
				a.cinemaCard(c.Key(item.ID), item, rankNum)
			}
		})

		// 加载更多按钮
		if s.page > 0 && s.page*cinemaPageSize < s.total && s.catalogErrorPage == 0 && s.category != "电视直播" {
			ui.Row(c).FillWidth().Center().Margin(24, 0, 0, 0).Children(func() {
				a.cinemaButton(c.Key("cinema-more"), "加载更多影视内容", false).Disabled(s.catalogBusy).
					Height(36).PaddingX(24).Radius(8).OnClick(func() { a.loadCinema(s.page+1, false) })
			})
		}
	})
}

func (a *app) filterCinema(debounce bool) {
	a.cinema.list, a.cinema.page, a.cinema.total = nil, 0, 0
	a.loadCinema(1, debounce)
}

func (a *app) cinemaButton(c *ui.Context, label string, active bool) ui.Element {
	p := a.pal
	btn := ui.ButtonBase(c).Label(label).Height(32).PaddingX(12).Radius(7).Center()
	bg, fg := p.card, p.text
	if active {
		bg, fg = p.accent, p.onAccent
	} else if btn.Hovered() {
		bg = p.hover
	}
	return btn.Background(bg).TextColor(fg).Children(func() {
		ui.Text(c, label).FontSize(12.5)
	})
}

func (a *app) cinemaMessage(c *ui.Context, message, label string, retry func()) {
	ui.Row(c).AlignItems(ui.Center).Gap(10).Margin(0, 0, 10, 0).Children(func() {
		ui.Text(c, message).TextColor(a.pal.muted)
		if retry != nil {
			a.cinemaButton(c.Key("retry"), label, false).OnClick(retry)
		}
	})
}

// cinemaCard renders modern movie/TV poster cards with badges, scores and ranking.
func (a *app) renderCinemaContinueWatchingBar(c *ui.Context) {
	records := a.cinema.historyList()
	if len(records) == 0 {
		return
	}
	if len(records) > 5 {
		records = records[:5]
	}
	p := a.pal
	ui.Column(c.Key("cinema-continue-bar")).FillWidth().Gap(8).Margin(0, 0, 18, 0).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Icon(c, iconPlay).Size(15, 15).TextColor(p.accent)
			ui.Text(c, "继续观看").FontSize(14).FontWeight(700).TextColor(p.text)
			ui.Text(c, "跨端云同步").FontSize(11).TextColor(p.faint)
		})
		ui.Row(c.Key("cinema-continue-cards")).Gap(12).Wrap().Children(func() {
			for _, rec := range records {
				item := rec
				card := ui.ButtonBase(c.Key("cinema-resume-" + item.VodID)).Width(220).Padding(8, 10, 8, 10).
					Radius(10).Background(p.card).Border(1, p.hairline).AlignItems(ui.Center).Gap(10).FocusRing(false)
				if card.Hovered() {
					card.Background(p.hover)
				}
				card.Children(func() {
					ui.Box(c).Width(42).Height(56).Radius(6).Background(p.cardShade).Clip().Children(func() {
						if coverURL := cinemaPosterURL(a.cinema.endpoint, item.Cover); coverURL != "" {
							a.coverPosterFill(c, coverURL, 6)
						}
					})
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
						ui.Text(c, item.Title).FontSize(12.5).FontWeight(650).TextColor(p.text).MaxLines(1)
						min, sec := int(item.Seconds)/60, int(item.Seconds)%60
						progress := fmt.Sprintf("第 %d 集 · %02d:%02d", item.Episode, min, sec)
						if item.Category == "电影" && item.Episode <= 1 {
							progress = fmt.Sprintf("正片 · %02d:%02d", min, sec)
						}
						ui.Text(c, progress).FontSize(11.5).TextColor(p.accent).MaxLines(1)
					})
				})
				if card.Clicked() {
					a.selectCinema(vcp.VodItem{
						ID:       item.VodID,
						Title:    item.Title,
						Cover:    item.Cover,
						Category: item.Category,
						Year:     item.Year,
						Remarks:  item.Remarks,
					})
				}
			}
		})
	})
}

func (a *app) cinemaCard(c *ui.Context, item vcp.VodItem, rankNum int) {
	p := a.pal
	card := ui.ButtonBase(c).Label(item.Title).AlignItems(ui.Stretch).
		MinWidth(0).Radius(10).FocusRing(false)
	card.OnClick(func() { a.selectCinema(item) })
	hovered := card.Hovered()

	card.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(7).Children(func() {
			// 1. 海报封套 (2:3 黄金海报纵横比)
			ui.Box(c.Key("poster-wrap")).Height(240).Radius(10).Clip().Background(p.cardShade).Children(func() {
				a.coverPosterFill(c, cinemaPosterURL(a.cinema.endpoint, item.Cover), 10)

				// 顶部状态栏：左上角榜单名次 + 右上角评分/徽章
				ui.Row(c.Key("poster-top-bar")).FillWidth().AlignItems(ui.Start).Justify(ui.SpaceBetween).Padding(6).Children(func() {
					// 榜单前三名徽标
					if rankNum > 0 && rankNum <= 3 {
						rankBg := ui.RGB(212, 168, 83)
						rankLabel := fmt.Sprintf("TOP %d", rankNum)
						switch rankNum {
						case 1:
							rankBg = ui.RGB(239, 68, 68) // 冠军红
						case 2:
							rankBg = ui.RGB(249, 115, 22) // 亚军橙
						case 3:
							rankBg = ui.RGB(234, 179, 8) // 季军金
						}
						ui.Box(c.Key("rank-badge")).Padding(2, 6, 2, 6).Radius(5).Background(rankBg).Children(func() {
							ui.Text(c, rankLabel).FontSize(12).FontWeight(800).TextColor(ui.RGB(255, 255, 255))
						})
					} else {
						ui.Spacer(c)
					}

					// 右上角评分或高光徽章
					score := item.Score
					if score == "" && item.WeightedScore > 0 {
						score = fmt.Sprintf("%.1f", item.WeightedScore)
					}
					if score != "" {
						ui.Box(c.Key("score-badge")).Padding(2, 6, 2, 6).Radius(5).
							Background(ui.RGBA(0, 0, 0, 160)).Children(func() {
							ui.Text(c, "★ "+score).FontSize(12).FontWeight(750).TextColor(ui.RGB(251, 191, 36))
						})
					} else if item.Badge != "" {
						ui.Box(c.Key("item-badge")).Padding(2, 6, 2, 6).Radius(5).
							Background(p.accent.Alpha(0.85)).Children(func() {
							ui.Text(c, item.Badge).FontSize(12).FontWeight(700).TextColor(p.onAccent)
						})
					}
				})

				// 底部清晰度或更新备注条
				remarks := item.Remarks
				if remarks == "" && item.Category != "" {
					remarks = item.Category
				}
				if remarks != "" {
					ui.Row(c.Key("poster-bottom-bar")).FillWidth().Justify(ui.End).Padding(6).Children(func() {
						ui.Box(c.Key("remarks-badge")).Padding(2, 6, 2, 6).Radius(4).
							Background(ui.RGBA(15, 15, 18, 180)).Children(func() {
							ui.Text(c, remarks).FontSize(12).FontWeight(600).TextColor(ui.RGB(255, 255, 255))
						})
					})
				}

				// 悬浮居中高亮播放圆钮
				if hovered {
					ui.Box(c.Key("hover-play-btn")).Fill().Center().
						Background(ui.RGBA(0, 0, 0, 60)).Children(func() {
						ui.Box(c).Size(46, 46).Radius(23).Background(p.accent).Center().Children(func() {
							ui.Icon(c, iconPlay).Size(18, 18).TextColor(p.onAccent)
						})
					})
				}
			})

			// 2. 标题
			titleColor := p.text
			if hovered {
				titleColor = p.accent
			}
			ui.Text(c, item.Title).FontSize(13.5).FontWeight(700).TextColor(titleColor).MaxLines(1)

			// 3. 详细元数据（题材标签 / 分类 · 年代）
			metaParts := []string{}
			if item.Category != "" {
				metaParts = append(metaParts, item.Category)
			}
			if item.Year != "" {
				metaParts = append(metaParts, item.Year)
			}
			if len(item.Tags) > 0 {
				metaParts = append(metaParts, strings.Join(item.Tags[:min(2, len(item.Tags))], " "))
			}
			meta := strings.Join(metaParts, " · ")
			if meta != "" {
				ui.Text(c, meta).FontSize(12).TextColor(p.muted).MaxLines(1)
			}
		})
	})
}

// cinemaLiveCard renders a live TV channel card with logo, program and status.
func (a *app) cinemaLiveCard(c *ui.Context, ch vcp.LiveChannelItem) {
	p := a.pal
	card := ui.ButtonBase(c).Label(ch.Title).FillWidth().Height(78).Padding(10, 12, 10, 12).
		Radius(10).Background(p.card).Border(1, p.hairline).FocusRing(false)
	if card.Hovered() {
		card.Background(p.hover).Border(1, p.accent.Alpha(0.5))
	}
	card.OnClick(func() { a.selectCinemaLive(ch) })

	card.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
			// 台标 / 图标
			ui.Box(c.Key("tv-logo")).Size(48, 48).Radius(8).Background(p.cardShade).Clip().Center().Children(func() {
				if ch.LogoURL != "" {
					a.coverPosterFill(c, ch.LogoURL, 8)
				} else {
					ui.Icon(c, iconTv).Size(22, 22).TextColor(p.accent)
				}
			})

			// 频道名称与当前节目
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, ch.Title).FontSize(14).FontWeight(700).TextColor(p.text).MaxLines(1)
					if ch.Category != "" {
						ui.Box(c).Padding(1, 5, 1, 5).Radius(4).Background(p.hover).Children(func() {
							ui.Text(c, ch.Category).FontSize(12).TextColor(p.muted)
						})
					}
				})

				program := ch.CurrentProgram
				if program == "" {
					program = "高清电视直播中 · 即点即看"
				}
				ui.Text(c, program).FontSize(12).TextColor(p.muted).MaxLines(1)
			})

			// 绿色直播中状态指示
			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Background(ui.RGB(34, 197, 94))
				ui.Text(c, "直播").FontSize(12).FontWeight(650).TextColor(ui.RGB(34, 197, 94))
			})
		})
	})
}

func (a *app) cinemaPlayerPage(c *ui.Context) {
	s, p := &a.cinema, a.pal
	top, bottom := a.insets(c)
	ui.Column(c.Key("cinema-detail")).Grow(1).MinHeight(0).Gap(10).
		Padding(top+pageGap, pagePad, bottom+16, pagePad).Children(func() {
		ui.Row(c.Key("cinema-detail-header")).AlignItems(ui.Center).Gap(12).Children(func() {
			a.cinemaButton(c.Key("cinema-back"), "返回片单", false).OnClick(func() { a.closeCinemaDetail() })
			ui.Text(c, s.selected.Title).FontSize(19).FontWeight(700).TextColor(p.text).SingleLine()
			if s.detail != nil {
				currEpLabel := fmt.Sprintf("第 %d 集", s.episode)
				if s.episode == 1 && (s.detail.Category == "电影" || s.detail.Category == "电视直播") {
					if s.detail.Category == "电视直播" {
						currEpLabel = "实时直播"
					} else {
						currEpLabel = "正片"
					}
				}
				ui.Box(c.Key("cinema-ep-badge")).Padding(3, 8, 3, 8).Radius(6).Background(ui.RGBA(34, 197, 94, 30)).Children(func() {
					ui.Text(c, currEpLabel).FontSize(12).FontWeight(600).TextColor(ui.RGB(34, 197, 94))
				})
			}
			ui.Row(c.Key("cinema-shortcuts-hint")).Grow(1).Justify(ui.End).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "快捷键: [空格] 播/暂 · [←/→] 步进 · [长按] 2.0x · [V] 比例 · [F] 全屏").FontSize(12).TextColor(p.muted)
			})
			a.cinemaButton(c.Key("cinema-fs-btn"), "⛶ 全屏播放", false).OnClick(func() {
				a.setCinemaFullscreen(true)
			})
		})
		if s.detailBusy {
			ui.Text(c, "正在读取选集和播放线路…").TextColor(p.muted)
			return
		}
		if s.detail == nil {
			a.cinemaMessage(c.Key("cinema-detail-error"), s.status, "重试", func() { a.selectCinema(*s.selected) })
			return
		}

		_, height := c.Size()
		videoHeight := max(180, height-top-bottom-pageGap-115)
		ui.Row(c.Key("cinema-player-layout")).AlignItems(ui.Start).Gap(14).Children(func() {
			ui.Column(c.Key("cinema-left")).Grow(1).MinWidth(0).MinHeight(0).Gap(8).Children(func() {
				ui.Box(c.Key("cinema-video")).Height(videoHeight).Radius(9).Clip().Background(ui.RGB(16, 16, 20)).Children(func() {
					if a.cinemaMPV != nil && s.token != "" {
						a.cinemaMPVStage(c)
					} else if s.web != nil && !s.web.IsDestroyed() {
						ui.WebView(c, s.web).Fill()
					}
				})
				if s.slowPrompt && len(s.detail.Sources) > 1 {
					if next := s.nextLine(); next >= 0 {
						a.cinemaMessage(c.Key("cinema-slow-prompt"), "当前线路缓冲较慢，可切换更快线路", "一键换线", func() {
							s.slowPrompt = false
							s.lineLocked = true
							s.failed = make(map[int]bool)
							a.playCinemaLine(next)
						})
					}
				}
				if s.status != "" {
					var retry func()
					if s.line >= 0 {
						retry = func() {
							s.failed = make(map[int]bool)
							a.playCinemaLine(s.line)
						}
					}
					a.cinemaMessage(c.Key("cinema-play-status"), s.status, "重试线路", retry)
				}
			})
			ui.Scroll(c.Key("cinema-sidebar")).Width(240).Shrink(0).Height(videoHeight).Padding(4, 4, 4, 6).Children(func() {
				ui.Text(c, "播放线路").FontWeight(700).TextColor(p.text).Margin(0, 0, 7, 0)
				for i, line := range s.detail.Sources {
					name := line.Name
					if name == "" {
						name = fmt.Sprintf("线路 %d", i+1)
					}
					a.cinemaButton(c.Key(fmt.Sprintf("cinema-line-%d", i)), name, i == s.line).
						Disabled(s.stream(i, s.episode) == "").Margin(0, 0, 5, 0).OnClick(func() {
						if s.stream(i, s.episode) != "" && i != s.line {
							s.failed = make(map[int]bool)
							s.lineLocked = true
							s.slowPrompt = false
							a.playCinemaLine(i)
						}
					})
				}
				if s.detail.Category != "电视直播" {
					introSec, outroSec := s.skipConfig()
					ui.Text(c, "跳过片头 / 片尾").FontWeight(700).TextColor(p.text).Margin(10, 0, 6, 0)
					ui.Row(c.Key("cinema-skip-intro-row")).Gap(4).Wrap().Children(func() {
						for _, sec := range []int{0, 60, 90, 120} {
							sec := sec
							lbl := "片头关"
							if sec > 0 {
								lbl = fmt.Sprintf("%ds", sec)
							}
							a.cinemaButton(c.Key(fmt.Sprintf("cinema-intro-%d", sec)), lbl, introSec == sec).OnClick(func() {
								s.setSkipConfig(sec, outroSec)
								if sec > 0 {
									a.toast = fmt.Sprintf("已设置跳过片头 %ds", sec)
								} else {
									a.toast = "已关闭跳过片头"
								}
								a.redraw()
							})
						}
						a.cinemaButton(c.Key("cinema-intro-cur"), "设为当前", false).OnClick(func() {
							cur := int(s.position)
							s.setSkipConfig(cur, outroSec)
							a.toast = fmt.Sprintf("已将 %ds 设为本剧片头", cur)
							a.redraw()
						})
					})
					if len(s.episodes()) > 1 {
						ui.Row(c.Key("cinema-skip-outro-row")).Gap(4).Wrap().Margin(5, 0, 0, 0).Children(func() {
							for _, sec := range []int{0, 60, 90, 120} {
								sec := sec
								lbl := "片尾关"
								if sec > 0 {
									lbl = fmt.Sprintf("剩%ds", sec)
								}
								a.cinemaButton(c.Key(fmt.Sprintf("cinema-outro-%d", sec)), lbl, outroSec == sec).OnClick(func() {
									s.setSkipConfig(introSec, sec)
									if sec > 0 {
										a.toast = fmt.Sprintf("已设置提前 %ds 跳片尾", sec)
									} else {
										a.toast = "已关闭跳过片尾"
									}
									a.redraw()
								})
							}
						})
					}
				}
				ui.Text(c, "选集").FontWeight(700).TextColor(p.text).Margin(12, 0, 7, 0)
				ui.Grid(c.Key("cinema-episodes")).Columns(3).GapX(6).GapY(6).Children(func() {
					for _, episode := range s.episodes() {
						label := fmt.Sprintf("第 %d 集", episode.Number)
						if episode.Number == 1 && s.detail.Category == "电影" {
							label = "正片"
						} else if episode.Number == 1 && s.detail.Category == "电视直播" {
							label = "直播源"
						}
						a.cinemaButton(c.Key(fmt.Sprintf("cinema-episode-%d", episode.Number)), label, episode.Number == s.episode).
							OnClick(func() {
								if episode.Number != s.episode {
									a.selectCinemaEpisode(episode.Number, 0)
								}
							})
					}
				})
			})
		})
	})
}
