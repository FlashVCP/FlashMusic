package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/vcp"
)

// dramasPage is the main view for 视界中心 -> 微短剧场.
func (a *app) dramasPage(c *ui.Context) {
	a.prewarmDramaTheater()
	top, bottom := a.insets(c)

	if a.activeDramaTab == 1 {
		// 剧场播放模式：固定沉浸式影院舞台与右侧抽屉，不进行全页垂直滚动
		ui.Column(c.Key("dramas-theater-page")).Fill().Padding(top+pageGap, pagePad-8, bottom+32, pagePad-8).Children(func() {
			a.startMark(c)
			defer a.endMark(c)
			a.dramasHeaderBar(c)
			a.dramaTheater(c)
		})
		return
	}

	// 精选大厅与追剧历史：采用丝滑全页面滚动容器，容纳大剧目海报流
	ui.Scroll(c.Key("dramas-scroll-page")).TrackScroll(&a.pageScroll).Grow(1).
		Padding(top+pageGap, pagePad-8, bottom+32, pagePad-8).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)
		a.dramasHeaderBar(c)
		switch a.activeDramaTab {
		case 2:
			a.dramasHistory(c)
		case dramaRankingsTab:
			a.dramasRankings(c)
		default:
			a.dramasHall(c)
		}
	})
}

// dramasHeaderBar renders the unified top navigation for 微短剧场.
func (a *app) dramasHeaderBar(c *ui.Context) {
	p := a.pal
	ui.Row(c.Key("dramas-header")).AlignItems(ui.Center).Gap(14).Margin(0, 0, 18, 0).Children(func() {
		// Title & Icon
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Icon(c, iconClapperboard).Size(22, 22).TextColor(p.accent)
			ui.Text(c, "微短剧场").FontSize(20).FontWeight(700).TextColor(p.text)
		})

		tabs := []struct {
			name string
			idx  int
		}{
			{"剧库", 0},
			{"排行榜", dramaRankingsTab},
			{"追剧历史", 2},
		}
		ui.Row(c.Key("dramas-tabs")).Gap(6).Children(func() {
			for _, tab := range tabs {
				tabIdx := tab.idx
				tabName := tab.name
				active := a.activeDramaTab == tabIdx
				btn := ui.ButtonBase(c.Key("tab-" + tabName)).Height(30).PaddingX(14).Radius(999).
					AlignItems(ui.Center).FocusRing(false).Label(tabName)
				if active {
					btn.Background(p.accent).TextColor(p.onAccent)
				} else {
					btn.Background(p.card).TextColor(p.muted).Border(1, p.hairline)
					if btn.Hovered() {
						btn.Background(p.hover).TextColor(p.text)
					}
				}
				btn.Children(func() {
					weight := 500
					if active {
						weight = 700
					}
					ui.Text(c, tabName).FontSize(12.5).FontWeight(weight)
				})
				if btn.Clicked() {
					if tabIdx == dramaRankingsTab && a.activeDramaTab != dramaRankingsTab {
						a.dramaHallRequest = dramaHallQuery{}
					}
					a.activeDramaTab = tabIdx
					if tabIdx != 1 && a.dramaPlaying {
						a.stopVideo()
					}
					if tabIdx == 1 && a.pl != nil && a.pl.Playing() {
						a.pl.TogglePlay()
					}
					a.redraw()
				}
			}
		})

		ui.Spacer(c)
		if a.activeDramaID != 0 && a.activeDramaTab != 1 {
			if pillButton(c.Key("return-to-drama-playback"), nil, "回到播放", p.card, p.text).Label("回到播放").Clicked() {
				a.activeDramaTab = 1
				if drama := a.getActiveDrama(); drama != nil {
					a.openDrama(drama)
				}
				a.redraw()
			}
		}
		if a.activeDramaTab != 0 {
			return
		}

		placeholder := "搜索站内剧目"
		if a.dramaExtendedSearch {
			placeholder = "输入关键词搜索" + extendedDramaSearchSource
		}
		searchField := ui.Row(c.Key("drama-search-box")).Height(32).PaddingX(12).Gap(8).Radius(16).
			AlignItems(ui.Center).Grow(1).MinWidth(120).MaxWidth(240).Background(p.card).Border(1, p.hairline)
		searchField.Children(func() {
			ui.Icon(c, iconSearch).Size(14, 14).TextColor(p.faint)
			ui.TextInputBase(c.Key("drama-query"), &a.dramaQuery).
				Placeholder(placeholder).FontSize(12.5).Label("搜索剧目").
				Grow(1).MinWidth(0)

			if a.dramaQuery != "" {
				if iconButton(c.Key("clear-dq"), iconX, 12, p.muted, "清除").Size(16, 16).Clicked() {
					a.dramaQuery = ""
				}
			}
		})
		if a.activeDramaTab == 0 {
			label := "扩展搜索"
			if a.dramaExtendedSearch {
				label = "返回站内搜索"
			}
			if pillButton(c.Key("drama-search-mode"), nil, label, p.card, p.text).Border(1, p.hairline).Label(label).Clicked() {
				a.dramaExtendedSearch = !a.dramaExtendedSearch
				a.redraw()
			}
		}
	})
}

func (a *app) dramasRankings(c *ui.Context) {
	p := a.pal
	q := a.currentDramaHallQuery()
	a.updateDramaHallQuery(q)
	a.dramaMu.Lock()
	items, info := a.dramaLoadedItems, a.dramaRankingInfo
	isLoading, failed := a.dramaLoading, a.dramaLoadFailed
	a.dramaMu.Unlock()

	ui.Column(c.Key("official-rankings")).Gap(14).Children(func() {
		ui.Row(c.Key("official-ranking-categories")).Gap(8).Wrap().Children(func() {
			for _, category := range []string{"全部", "漫剧", "真人剧", "AI剧"} {
				bg, fg := p.card, p.text
				if category == q.category {
					bg, fg = p.accent, p.onAccent
				}
				if pillButton(c.Key("official-category-"+category), nil, category, bg, fg).Label(category).Clicked() {
					a.dramaRankingCategory = category
					a.dramaBoard = q.board
					if !vcp.IsTheaterRankingBoard(a.dramaBoard, category) {
						a.dramaBoard = "hot"
					}
					a.redraw()
				}
			}
		})
		ui.Row(c.Key("official-ranking-boards")).Gap(8).Wrap().Children(func() {
			for _, board := range vcp.TheaterRankingBoards(q.category) {
				bg, fg := p.card, p.text
				if board.ID == q.board {
					bg, fg = p.accent, p.onAccent
				}
				if pillButton(c.Key("official-board-"+board.ID), nil, board.Name, bg, fg).Label(board.Name).Clicked() {
					a.dramaBoard = board.ID
					a.redraw()
				}
			}
		})
		if info != nil {
			updated := "红果更新于 " + info.OfficialUpdatedAt
			if info.OfficialUpdatedAt == "" {
				updated = "同步于 " + info.UpdatedAt.In(time.FixedZone("CST", 8*60*60)).Format("2006-01-02 15:04")
			}
			ui.Text(c, fmt.Sprintf("本榜 %d 部 · %s", len(items), updated)).FontSize(12).TextColor(p.muted)
		}
		if failed || (info != nil && info.Stale) {
			ui.Row(c.Key("official-ranking-error")).AlignItems(ui.Center).Gap(10).Children(func() {
				message := "暂时取不到红果官方榜单"
				if info != nil {
					message = "刷新失败，显示上次官方榜单"
				}
				ui.Text(c, message).FontSize(13).TextColor(p.muted)
				if pillButton(c.Key("official-ranking-retry"), nil, "重试", p.card, p.text).Label("重试").Clicked() {
					a.dramaHallRequest = dramaHallQuery{}
					a.redraw()
				}
			})
		}
		if info == nil && isLoading {
			ui.Text(c, "正在加载红果官方榜单…").FontSize(13).TextColor(p.muted)
		}
		if info != nil && len(items) == 0 {
			ui.Text(c, "暂无该分类榜单数据").FontSize(13).TextColor(p.muted)
		}
		if len(items) > 0 {
			ui.Grid(c.Key("official-ranking-grid")).Columns(a.columns(c, 190)).GapX(18).GapY(28).Children(func() {
				for _, drama := range items {
					a.dramaCard(c, drama)
				}
			})
		}
	})
}

// dramasHall displays the curated short drama catalog grid with multi-tier taxonomy from the station master.
func (a *app) dramasHall(c *ui.Context) {
	p := a.pal
	tax := vcp.GetDramaTaxonomy()
	if a.dramaType == "" {
		a.dramaType = "全部"
	}
	q := a.currentDramaHallQuery()
	a.updateDramaHallQuery(q)
	cleanQuery := q.search

	a.dramaMu.Lock()
	displayList := make([]*vcp.DramaItem, len(a.dramaLoadedItems))
	copy(displayList, a.dramaLoadedItems)
	isLoading, loadFailed := a.dramaLoading, a.dramaLoadFailed
	dramaTotalCount := a.dramaTotalCount
	a.dramaMu.Unlock()
	isFiltered := cleanQuery != "" || q.tag != "" || q.category != "" || a.dramaType == "演员"

	ui.Column(c.Key("hall-view")).Gap(14).Children(func() {
		if q.extended {
			ui.Text(c, "扩展搜索 · "+extendedDramaSearchSource).FontSize(13).TextColor(p.muted)
		} else {
			ui.Row(c.Key("type-bar")).AlignItems(ui.Center).Gap(20).Padding(0, 4, 4, 4).Children(func() {
				for _, dt := range tax.Types {
					typeName := dt
					active := a.dramaType == typeName
					btn := ui.ButtonBase(c.Key("type-" + typeName)).Height(32).PaddingX(6).
						AlignItems(ui.Center).FocusRing(false)

					textColor := p.muted
					weight := 500
					size := float32(14)
					if active {
						textColor = p.text
						weight = 700
						size = 15.5
					} else if btn.Hovered() {
						textColor = p.text
					}
					btn.Children(func() {
						ui.Column(c).AlignItems(ui.Center).Gap(4).Children(func() {
							ui.Text(c, typeName).FontSize(size).FontWeight(weight).TextColor(textColor)
							if active {
								ui.Box(c).Width(24).Height(3).Radius(1.5).Background(p.accent)
							} else {
								ui.Box(c).Height(3)
							}
						})
					})
					if btn.Clicked() {
						a.dramaType = typeName
						a.redraw()
					}
				}
			})

			ui.Row(c.Key("drama-library-count")).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				totalFmt := formatNumber(dramaTotalCount)
				countLabel := fmt.Sprintf("共 %s 部短剧", totalFmt)
				if isFiltered {
					countLabel = fmt.Sprintf("呈现 %d / %s 部短剧", len(displayList), totalFmt)
				}
				if !isLoading && !loadFailed {
					ui.Text(c, countLabel).FontSize(12).TextColor(p.faint)
				}
			})

			if q.board == "" {
				if !isFiltered {
					a.renderDramaContinueWatchingBar(c)
				}
				// Tier 3: Genre Pills (热门题材：全部题材 | ⚔️ 战神 | 🚀 逆袭 | 🏙️ 都市 | ❤️ 爱情 | 💡 脑洞 | 🔮 玄幻 | 💎 豪门 | ✨ 奇幻 | 👑 总裁 | ⚙️ 系统 | ⛺ 末世 | 🤣 搞笑)
				ui.Row(c.Key("genre-pills")).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
					ui.Text(c, "热门题材:").FontSize(12).FontWeight(600).TextColor(p.muted)
					activeCleanCat := vcp.CleanTaxonomyGenre(a.dramaCategory)

					for _, cat := range tax.Genres {
						catName := cat
						cleanCat := vcp.CleanTaxonomyGenre(catName)
						isActive := (activeCleanCat == "" && cleanCat == "") || (cleanCat != "" && cleanCat == activeCleanCat)

						btn := ui.ButtonBase(c.Key("cat-" + catName)).Height(28).PaddingX(12).Radius(14).
							AlignItems(ui.Center).FocusRing(false).Label(catName)
						if isActive {
							btn.Background(p.accent).TextColor(p.onAccent)
						} else {
							btn.Background(p.card).TextColor(p.text.Alpha(0.88)).Border(1, p.hairline)
							if btn.Hovered() {
								btn.Background(p.hover).TextColor(p.text)
							}
						}
						btn.Children(func() {
							ui.Text(c, catName).FontSize(12).FontWeight(map[bool]int{true: 700, false: 500}[isActive])
						})
						if btn.Clicked() {
							if cleanCat == "" {
								a.dramaCategory = ""
							} else {
								a.dramaCategory = catName
							}
							a.redraw()
						}
					}
				})

			}
			// Actor Special Banner (when on "演员" tab)
			if a.dramaType == "演员" {
				ui.Row(c.Key("actor-special-banner")).Fill().Padding(10, 14, 10, 14).Radius(8).
					Background(p.accent.Alpha(0.08)).Border(1, p.accent.Alpha(0.25)).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "🎭 热门主演专区：汇聚全网顶流短剧男女主演领衔作品，点击剧集可一览演员全集系列").FontSize(12.5).TextColor(p.accent)
				})
			}

		}
		if !q.extended && q.board == "" && !isFiltered && len(displayList) > 0 {
			hero := displayList[0]
			a.dramaHeroBanner(c, hero)
		}

		if loadFailed && (len(displayList) == 0 || q.extended) {
			ui.Row(c.Key("drama-load-error")).AlignItems(ui.Center).Gap(10).Children(func() {
				message := "站点暂时无法加载剧目"
				if q.extended {
					message = "全站搜索暂时不可用"
				}
				ui.Text(c, message).FontSize(13).TextColor(p.muted)
				if pillButton(c.Key("drama-retry"), nil, "重试", p.card, p.text).Label("重试").Clicked() {
					a.dramaHallRequest = dramaHallQuery{}
					a.redraw()
				}
			})
			if len(displayList) == 0 {
				return
			}
		}
		// Drama Cards Grid (Responsive multi-column standard grid)
		if len(displayList) == 0 {
			ui.Box(c).Height(200).Center().Children(func() {
				if isLoading {
					message := "正在加载站内剧目…"
					if q.extended {
						message = "正在搜索" + extendedDramaSearchSource + "…"
					}
					ui.Text(c, message).FontSize(14).TextColor(p.muted)
				} else {
					ui.Column(c).Center().Gap(10).Children(func() {
						emptyMsg := "未找到符合条件的剧目，换个关键词或分类试试吧"
						switch {
						case q.extended && cleanQuery == "":
							emptyMsg = "输入关键词，搜索" + extendedDramaSearchSource
						case cleanQuery != "":
							emptyMsg = fmt.Sprintf("未找到“%s”相关剧目", cleanQuery)
						case q.board != "":
							emptyMsg = "暂无该分类榜单数据"
						}
						ui.Text(c, emptyMsg).FontSize(14).TextColor(p.muted)
						if isFiltered && !q.extended {
							resetBtn := pillButton(c.Key("reset-search-filter"), iconX, "清除筛选", p.hover, p.text).Border(1, p.hairline)
							if resetBtn.Clicked() {
								a.dramaQuery = ""
								a.dramaType = "全部"
								a.dramaCategory = ""
								a.redraw()
							}
						}
					})
				}
			})
			return
		}

		cols := a.columns(c, 190)
		ui.Grid(c.Key("drama-grid")).Columns(cols).GapX(18).GapY(28).Children(func() {
			for _, item := range displayList {
				drama := item
				a.dramaCard(c, drama)
			}
		})

		// Infinite Pagination / Load More Bar
		if q.board == "" && len(displayList) < dramaTotalCount {
			ui.Row(c.Key("load-more-row")).Fill().Center().Padding(18, 0, 30, 0).Children(func() {
				btnText := fmt.Sprintf("加载更多短剧 (已载入 %d / 共 %s 部)", len(displayList), formatNumber(dramaTotalCount))
				if isLoading {
					btnText = "正在从云端货架加载中..."
				}
				btn := ui.ButtonBase(c.Key("btn-load-more")).Height(38).PaddingX(24).Radius(999).
					Background(p.card).Border(1, p.hairline).FocusRing(false).Label("加载更多")
				if btn.Hovered() {
					btn.Background(p.hover)
				}
				btn.Children(func() {
					ui.Text(c, btnText).FontSize(13).FontWeight(600).TextColor(p.text)
				})
				if btn.Clicked() && !isLoading {
					a.dramaMu.Lock()
					a.dramaLoading = true
					seq := a.dramaQuerySeq
					nextPage := a.dramaPage + 1
					a.dramaMu.Unlock()
					go a.fetchDramaHallPage(context.Background(), seq, q, nextPage)
				}
			})
		} else if q.board == "" && len(displayList) > 0 {
			ui.Row(c.Key("all-loaded-row")).Fill().Center().Padding(18, 0, 30, 0).Children(func() {
				ui.Text(c, fmt.Sprintf("已全部呈现 %s 部短剧", formatNumber(max(dramaTotalCount, len(displayList))))).FontSize(12).TextColor(p.faint)
			})
		}
	})
}

// resolveDramaCoverURL prioritizes the official CDN cover URL directly from metadata.
func resolveDramaCoverURL(drama *vcp.DramaItem) string {
	if drama == nil {
		return ""
	}
	if drama.CoverURL != "" && (strings.HasPrefix(drama.CoverURL, "http://") || strings.HasPrefix(drama.CoverURL, "https://")) {
		return drama.CoverURL
	}
	if drama.CloudDramaID != "" && drama.LocalCoverPath == "" {
		return cachedDramaCoverPrefix + strconv.FormatInt(drama.ID, 10)
	}
	return fmt.Sprintf("flashmusic://drama-cover/%d", drama.ID)
}

func dramaCatalogEpisodeLabel(drama *vcp.DramaItem) string {
	if drama.AwaitingRelease {
		return "待上线"
	}
	if drama.EpisodeCount > 0 {
		return fmt.Sprintf("%d 集", drama.EpisodeCount)
	}
	return ""
}

// dramaHeroBanner renders a high-impact horizontal billboard for the top featured drama.
func (a *app) dramaHeroBanner(c *ui.Context, hero *vcp.DramaItem) {
	if hero != nil && a.win != nil {
		a.dramaMu.Lock()
		shouldPrewarm := hero.ID != 0 && a.dramaHeroPrewarmedID != hero.ID
		if shouldPrewarm {
			a.dramaHeroPrewarmedID = hero.ID
		}
		a.dramaMu.Unlock()
		if shouldPrewarm {
			go a.triggerSilentDramaPrewarm(hero, 0)
		}
	}
	p := a.pal
	card := ui.Box(c.Key("hero-banner")).Height(210).Radius(14).
		Background(p.card).Border(1, p.hairline).Padding(16, 20, 16, 20).Margin(0, 0, 10, 0)

	card.Children(func() {
		ui.Row(c).Fill().AlignItems(ui.Center).Gap(20).Children(func() {
			// Cover Poster (Vertical 3:4.2) - 直接调用官方 CDN 高清封面
			coverURL := resolveDramaCoverURL(hero)
			a.coverPoster(c, coverURL, 130, 182, 10)

			// Info
			ui.Column(c).Grow(1).Gap(8).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					if hero.Category != "" {
						ui.Box(c).Padding(3, 8, 3, 8).Radius(4).Background(p.hover).Children(func() {
							ui.Text(c, hero.Category).FontSize(12).TextColor(p.text)
						})
					}
					if label := dramaCatalogEpisodeLabel(hero); label != "" {
						ui.Box(c).Padding(3, 8, 3, 8).Radius(4).Background(p.bg).Border(1, p.hairline).Children(func() {
							ui.Text(c, label).FontSize(12).TextColor(p.muted)
						})
					}
					ui.Box(c).Padding(3, 8, 3, 8).Radius(4).Background(p.press).Children(func() {
						ui.Text(c, hero.Origin.OriginLabel()).FontSize(12).FontWeight(600).TextColor(p.accent)
					})
				})

				ui.Text(c, hero.Title).FontSize(23).FontWeight(700).TextColor(p.text)
				desc := hero.Description
				if len([]rune(desc)) > 110 {
					desc = string([]rune(desc)[:110]) + "..."
				}
				ui.Text(c, desc).FontSize(12.5).TextColor(p.muted).LineHeight(1.4)

				ui.Row(c).AlignItems(ui.Center).Gap(12).Margin(4, 0, 0, 0).Children(func() {
					playBtn := pillButton(c.Key("hero-play"), iconPlay, "立即播放（PC 宽屏剧场）", p.accent, p.onAccent)
					if playBtn.Clicked() {
						a.dramaWidescreenMode = true
						a.openDrama(hero)
						a.redraw()
					}

					p916Btn := pillButton(c.Key("hero-916"), iconAspectRatio, "📱 9:16 竖屏模式", p.hover, p.text).
						Border(1, p.hairline)
					if p916Btn.Clicked() {
						a.dramaWidescreenMode = false
						a.openDrama(hero)
						a.redraw()
					}
				})
			})
		})
	})
}

// dramaCard renders a single poster card with cover, episode badge, title, and play count.
func (a *app) dramaCard(c *ui.Context, drama *vcp.DramaItem) {
	p := a.pal
	card := ui.ButtonBase(c.Key(fmt.Sprintf("drama-%d", drama.ID))).
		Column().Gap(8).AlignItems(ui.Stretch).Justify(ui.Start).FocusRing(false).Label(drama.Title)

	hovered := card.Hovered() && !drama.AwaitingRelease
	if hovered {
		a.scheduleHoverDramaPrewarm(drama)
	}

	card.Children(func() {
		// Poster Container: 3:4.2 (0.714 AspectRatio)
		art := ui.Box(c).AspectRatio(0.714).Radius(10).Clip()
		lift := ui.Pose{}
		if hovered {
			lift = ui.Pose{Y: -4}
			art.Shadow(0, 14, 28, -4, p.cardShade)
		} else {
			art.Shadow(0, 2, 8, -2, p.cardShade)
		}
		art.AnimatePose(lift, ui.Snappy)

		art.Children(func() {
			// 直接调用官方 CDN 高清封面
			coverURL := resolveDramaCoverURL(drama)
			a.coverPosterFill(c, coverURL, 10)

			// Top Badges
			ui.Row(c).Absolute().Top(7).Left(7).Right(7).AlignItems(ui.Center).Children(func() {
				if drama.RankingPosition > 0 {
					ui.Box(c).Padding(2, 6).Radius(5).Background(ui.RGBA(0, 0, 0, 0.72)).Children(func() {
						ui.Text(c, fmt.Sprintf("第 %d 名", drama.RankingPosition)).FontSize(12).FontWeight(600).TextColor(white)
					})
				}
				ui.Spacer(c)
				if label := dramaCatalogEpisodeLabel(drama); label != "" {
					ui.Box(c).Padding(2, 6).Radius(5).Background(ui.RGBA(0, 0, 0, 0.72)).Children(func() {
						ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(white)
					})
				}
			})

			// Center Glowing Play Button on Hover
			playBtn := ui.Box(c).Absolute().Fill().Center()
			playPose := ui.Pose{Fade: 0, Scale: 0.8}
			if hovered {
				playPose = ui.Pose{Fade: 1, Scale: 1.08}
			}
			playBtn.AnimatePose(playPose, ui.Snappy)
			playBtn.Children(func() {
				ui.Box(c).Size(44, 44).Radius(22).Background(p.accent).Center().
					Shadow(0, 4, 16, 0, p.accent.Alpha(0.6)).Children(func() {
					ui.Icon(c, iconPlay).Size(18, 18).TextColor(p.onAccent).Margin(0, 0, 0, 2)
				})
			})

			// Bottom 3-stop Gradient Overlay with Playcount & Origin
			ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height(40).
				LinearGradient(ui.LinearGradient{
					Angle: 180,
					Stops: []ui.GradientStop{
						{Color: ui.RGBA(0, 0, 0, 0), At: 0},
						{Color: ui.RGBA(0, 0, 0, 0.55), At: 0.45},
						{Color: ui.RGBA(0, 0, 0, 0.88), At: 1},
					},
				}).Padding(0, 8, 6, 8).AlignItems(ui.End).Children(func() {
				if drama.RankingPosition > 0 {
					return
				}
				ui.Row(c).Fill().AlignItems(ui.Center).Children(func() {
					if drama.PlayCount > 0 {
						ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
							ui.Icon(c, iconPlay).Size(10, 10).TextColor(white.Alpha(0.9))
							ui.Text(c, formatViews(drama.PlayCount)).FontSize(12).FontWeight(600).TextColor(white)
						})
					}
					ui.Spacer(c)
					ui.Text(c, drama.Origin.OriginLabel()).FontSize(12).FontWeight(500).TextColor(white.Alpha(0.75))
				})
			})
		})

		// Title (13.5px font-weight 600, hover highlight with p.accent)
		titleCol := p.text
		if hovered {
			titleCol = p.accent
		}
		ui.Text(c, drama.Title).FontSize(13.5).FontWeight(600).TextColor(titleCol).MaxLines(1)

		// Metadata Sub-row: Category Pill + Description/Tag
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			if drama.Category != "" {
				ui.Box(c).Padding(1, 5).Radius(4).Background(p.hover).Children(func() {
					ui.Text(c, drama.Category).FontSize(12).FontWeight(600).TextColor(p.accent)
				})
			}
			desc := drama.Description
			if len(drama.Tags) > 0 && drama.Tags[0] != "" {
				desc = drama.Tags[0]
			}
			if desc != "" {
				ui.Text(c, desc).FontSize(12).TextColor(p.muted).SingleLine().Grow(1).Shrink(1)
			}
		})
	})

	if card.Clicked() && !drama.AwaitingRelease {
		a.openDrama(drama)
		a.redraw()
	}
}

// dramaTheater renders the PC Widescreen (16:9) or optional 9:16 portrait video theater.
func (a *app) dramaTheater(c *ui.Context) {
	p := a.pal
	drama := a.getActiveDrama()
	if drama == nil {
		ui.Box(c).Height(200).Center().Children(func() {
			ui.Text(c, "暂无可播剧目，请返回剧库选择").FontSize(14).TextColor(p.muted)
		})
		return
	}

	totalEp := len(drama.Episodes)
	if totalEp == 0 {
		totalEp = drama.EpisodeCount
	}
	if a.activeEpisodeIndex < 0 || a.activeEpisodeIndex >= totalEp {
		a.activeEpisodeIndex = 0
	}
	currentEpNum := a.activeEpisodeIndex + 1

	ui.Column(c.Key("theater-view")).Fill().Gap(14).Children(func() {
		// Theater Top Navigation Toolbar
		ui.Row(c.Key("theater-bar")).AlignItems(ui.Center).Gap(12).Children(func() {
			backBtn := pillButton(c.Key("th-back"), iconBack, "返回剧库", p.hover, p.text).
				Label("返回剧库").
				Border(1, p.hairline)
			if backBtn.Clicked() {
				a.activeDramaTab = 0
				a.dramaMiniPiP = false
				a.stopVideo()
			}

			ui.Text(c, fmt.Sprintf("《%s》", drama.Title)).FontSize(17).FontWeight(700).TextColor(p.text)
			ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(p.press).Children(func() {
				label := fmt.Sprintf("第 %d 集", currentEpNum)
				if drama.EpisodeCount > 0 {
					label += fmt.Sprintf(" / 共 %d 集", drama.EpisodeCount)
				}
				ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(p.accent)
			})

			ui.Spacer(c)
			a.dramaFollowButton(c, drama)

			// 悬浮画中画微窗按钮
			pipBtn := ui.ButtonBase(c.Key("th-pip-btn")).Height(30).PaddingX(10).Radius(15).
				Background(p.card).Border(1, p.hairline).AlignItems(ui.Center).Gap(6).FocusRing(false)
			pipBtn.Children(func() {
				ui.Text(c, "🗗 悬浮微窗").FontSize(12).FontWeight(600).TextColor(p.text)
			})
			if pipBtn.Clicked() {
				a.activeDramaTab = 0
				if a.dramaPlaying {
					a.dramaMiniPiP = true
				}
				a.redraw()
			}

			// 画幅分段切换按钮 (16:9 PC宽屏 vs 9:16 手机微窗)
			ui.Row(c.Key("ratio-segmented-tabs")).Height(32).Radius(16).Background(p.press).
				Padding(2, 2, 2, 2).Gap(2).Children(func() {
				// 16:9 宽屏 Tab
				wsTab := ui.ButtonBase(c.Key("tab-ratio-16-9")).Height(28).PaddingX(10).Radius(14).
					AlignItems(ui.Center).Gap(4).FocusRing(false)
				if a.dramaWidescreenMode {
					wsTab.Background(p.card).TextColor(p.text).Shadow(0, 1, 4, 0, p.cardShade)
				} else {
					wsTab.Background(ui.RGBA(0, 0, 0, 0)).TextColor(p.muted)
				}
				wsTab.Children(func() {
					ui.Text(c, "🖥️ 16:9 宽屏剧场").FontSize(12).FontWeight(map[bool]int{true: 700, false: 500}[a.dramaWidescreenMode])
				})
				if wsTab.Clicked() {
					a.dramaWidescreenMode = true
				}

				// 9:16 竖屏 Tab
				ptTab := ui.ButtonBase(c.Key("tab-ratio-9-16")).Height(28).PaddingX(10).Radius(14).
					AlignItems(ui.Center).Gap(4).FocusRing(false)
				if !a.dramaWidescreenMode {
					ptTab.Background(p.card).TextColor(p.text).Shadow(0, 1, 4, 0, p.cardShade)
				} else {
					ptTab.Background(ui.RGBA(0, 0, 0, 0)).TextColor(p.muted)
				}
				ptTab.Children(func() {
					ui.Text(c, "📱 9:16 手机微窗").FontSize(12).FontWeight(map[bool]int{true: 700, false: 500}[!a.dramaWidescreenMode])
				})
				if ptTab.Clicked() {
					a.dramaWidescreenMode = false
				}
			})

			// 影院沉浸放大切换按钮 (放大 16:9 舞台并收起右侧抽屉，或还原双栏布局)
			expandLabel := "收起选集"
			if a.dramaTheaterExpanded {
				expandLabel = "展开选集"
			}
			expandBtn := ui.ButtonBase(c.Key("toggle-theater-expand")).Height(30).PaddingX(10).Radius(15).
				Background(p.card).Border(1, p.hairline).AlignItems(ui.Center).Gap(6).FocusRing(false).Label(expandLabel)
			expandBtn.Children(func() {
				ui.Text(c, expandLabel).FontSize(12).FontWeight(600).TextColor(p.text)
			})
			if expandBtn.Clicked() {
				a.dramaTheaterExpanded = !a.dramaTheaterExpanded
				if !a.dramaTheaterExpanded {
					a.revealDramaEpisode()
				}
			}

			// 全屏影院大按钮 (直接放大至全屏真沉浸)
			fsBtn := ui.ButtonBase(c.Key("th-fs-top")).Height(30).PaddingX(12).Radius(15).
				Background(p.accent).AlignItems(ui.Center).Gap(6).FocusRing(false)
			fsBtn.Children(func() {
				ui.Text(c, "⛶ 全屏播放").FontSize(12).FontWeight(700).TextColor(p.onAccent)
			})
			if fsBtn.Clicked() {
				if a.win != nil {
					a.win.ToggleFullScreen()
					a.redraw()
				}
			}
		})

		// Main Theater Body: Left Video Canvas + Right Episode Selector Drawer
		if a.dramaWidescreenMode {
			a.dramaWidescreenTheater(c, drama, currentEpNum, totalEp)
		} else {
			a.dramaPortraitTheater(c, drama, currentEpNum, totalEp)
		}
	})
}

// dramaWidescreenTheater implements the default desktop PC 16:9 theater layout with Cinema Glow ambiance.
func (a *app) dramaWidescreenTheater(c *ui.Context, drama *vcp.DramaItem, currentEpNum, totalEp int) {
	p := a.pal

	ui.Row(c.Key("widescreen-body")).Fill().AlignItems(ui.Start).Gap(18).Children(func() {
		// Left: 16:9 Stage Area (fills available width, or 100% full-width when expanded)
		ui.Column(c.Key("ws-left-stage")).Grow(1).Gap(12).Children(func() {
			// 16:9 Screen Box (纯净黑底影院舞台，对齐 guoapp 无多余阴影特效)
			screen := ui.Box(c.Key("screen-16-9")).AspectRatio(16.0/9.0).Radius(8).Clip().
				Background(ui.Hex("#000")).Border(1, p.hairline)

			screen.Children(func() {
				if a.dramaPlaying && a.dramaMPV != nil {
					a.dramaMPVStage(c, false)
				} else if a.dramaPlaying && a.videoWeb != nil {
					ui.WebView(c, a.videoWeb).Fill()
				} else {
					// 1. Standby full-bleed cover backdrop (100% 铺满整个 16:9 舞台) - 优先官方封面
					coverURL := resolveDramaCoverURL(drama)
					a.coverBackdrop(c, coverURL)

					// 2. Translucent dark overlay with floating glowing play button (浮在封面正中央)
					overlay := ui.ButtonBase(c.Key("stage-overlay-btn")).Absolute().Fill().
						Background(ui.RGBA(0, 0, 0, 0.42)).Center().FocusRing(false)
					overlay.Children(func() {
						ui.Column(c).Center().Gap(14).Children(func() {
							// Center Glowing Play Circle (大号发光播放按钮)
							playCircle := ui.Box(c).Size(72, 72).Radius(36).
								Background(p.accent).Center().Shadow(0, 6, 24, 0, p.accent.Alpha(0.65))
							playCircle.Children(func() {
								ui.Icon(c, iconPlay).Size(30, 30).TextColor(p.onAccent)
							})

							ui.Text(c, fmt.Sprintf("《%s》第 %d 集 · 待起播", drama.Title, currentEpNum)).
								FontSize(17).FontWeight(700).TextColor(white)
							ui.Text(c, "点击立即播放 (双击/F全屏 · 空格暂停 · 方向键快进切集)").
								FontSize(12).TextColor(ui.RGBA(255, 255, 255, 0.75))
						})
					})
					if overlay.Clicked() {
						a.openDrama(drama)
					}
				}
			})

			// Below Stage: Synopsis and Tags Card
			ui.Box(c.Key("drama-meta-card")).Radius(10).Background(p.card).
				Border(1, p.hairline).Padding(14, 18, 14, 18).Children(func() {
				ui.Column(c).Gap(8).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, drama.Title).FontSize(16).FontWeight(700).TextColor(p.text)
						if drama.Category != "" {
							ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(p.hover).Children(func() {
								ui.Text(c, drama.Category).FontSize(12).TextColor(p.accent)
							})
						}
						for _, t := range drama.Tags {
							ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(p.bg).Border(1, p.hairline).Children(func() {
								ui.Text(c, t).FontSize(12).TextColor(p.muted)
							})
						}
						ui.Spacer(c)
						ui.Text(c, fmt.Sprintf("🔥 热度 %s · 点赞 %s", formatViews(drama.PlayCount), formatViews(drama.LikeCount))).
							FontSize(12).TextColor(p.faint)
					})
					ui.Text(c, drama.Description).FontSize(12.5).TextColor(p.muted)
				})
			})
		})

		// Right: Episode Selection Drawer (width 350, hidden when theater is expanded)
		if !a.dramaTheaterExpanded {
			a.dramaEpisodeDrawer(c, drama, currentEpNum, totalEp, 350)
		}
	})
}

// dramaPortraitTheater implements the 9:16 mobile portrait preview mode.
func (a *app) dramaPortraitTheater(c *ui.Context, drama *vcp.DramaItem, currentEpNum, totalEp int) {
	p := a.pal

	ui.Row(c.Key("portrait-body")).Fill().AlignItems(ui.Start).Gap(24).Children(func() {
		// Left: Centered Phone Stage (Grow(1) 占满剩余舞台，正中呈现精美 9:16 手机画框)
		ui.Column(c.Key("p-left-stage")).Grow(1).AlignItems(ui.Center).Gap(14).Children(func() {
			// 9:16 竖屏影院画框 (纯净黑底，对齐 guoapp 无多余光晕阴影)
			phone := ui.Box(c.Key("phone-frame")).Width(315).Height(560).Radius(12).Clip().
				Background(ui.Hex("#000")).Border(1, p.hairline)

			phone.Children(func() {
				if a.dramaPlaying && a.dramaMPV != nil {
					a.dramaMPVStage(c, false)
				} else if a.dramaPlaying && a.videoWeb != nil {
					ui.WebView(c, a.videoWeb).Fill()
				} else {
					coverURL := resolveDramaCoverURL(drama)
					a.coverBackdrop(c, coverURL)

					// Translucent overlay with centered floating play button
					overlay := ui.ButtonBase(c.Key("p-stage-overlay-btn")).Absolute().Fill().
						Background(ui.RGBA(0, 0, 0, 0.42)).Center().FocusRing(false)
					overlay.Children(func() {
						ui.Column(c).Center().Gap(12).Children(func() {
							playCircle := ui.Box(c).Size(64, 64).Radius(32).
								Background(p.accent).Center().Shadow(0, 6, 20, 0, p.accent.Alpha(0.65))
							playCircle.Children(func() {
								ui.Icon(c, iconPlay).Size(26, 26).TextColor(p.onAccent)
							})
							ui.Text(c, fmt.Sprintf("第 %d 集", currentEpNum)).FontSize(15).FontWeight(600).TextColor(white)
							ui.Text(c, "9:16 沉浸竖屏 · 点击立即开播").FontSize(12).TextColor(ui.RGBA(255, 255, 255, 0.85))
						})
					})
					if overlay.Clicked() {
						a.openDrama(drama)
					}
				}
			})
		})

		// Right: Episode Selection Drawer (width 350)
		if !a.dramaTheaterExpanded {
			a.dramaEpisodeDrawer(c, drama, currentEpNum, totalEp, 350)
		}
	})
}

// dramaEpisodeDrawer renders the right-hand episode selector drawer with clean single-row sliding pagination.
func (a *app) dramaEpisodeDrawer(c *ui.Context, drama *vcp.DramaItem, currentEpNum, totalEp int, width float32) {
	p := a.pal

	drawer := ui.Box(c.Key("ep-drawer")).Width(width).AlignSelf(ui.Stretch).MinHeight(0).Radius(12).
		Background(p.card).Border(1, p.hairline).Padding(14)

	drawer.Children(func() {
		ui.Column(c).Fill().Gap(10).Children(func() {
			// 1. Header: Drawer Tabs (正片选集 / 系列推荐) + Auto Next Toggle
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				tabs := []struct {
					label string
					idx   int
				}{
					{"正片选集", 0},
					{"系列剧", 1},
				}
				for _, tb := range tabs {
					t := tb
					active := a.dramaDrawerTab == t.idx
					tBtn := ui.ButtonBase(c.Key(fmt.Sprintf("drawer-tab-%d", t.idx))).Height(26).PaddingX(10).Radius(8).
						Center().FocusRing(false)
					if active {
						tBtn.Background(p.accent.Alpha(0.14)).Border(1, p.accent.Alpha(0.35))
					} else {
						tBtn.Background(p.bg).Border(1, p.hairline)
					}
					tBtn.Children(func() {
						col := p.muted
						w := 500
						if active {
							col = p.accent
							w = 600
						}
						ui.Text(c, t.label).FontSize(12.5).FontWeight(w).TextColor(col)
					})
					if tBtn.Clicked() {
						a.dramaDrawerTab = t.idx
						a.redraw()
					}
				}
				ui.Spacer(c)

				// Auto Next Toggle
				autoLabel := "⚡ 连播 开"
				autoBg := p.accent.Alpha(0.12)
				autoBorder := p.accent.Alpha(0.3)
				autoText := p.accent
				if !a.dramaAutoNext {
					autoLabel = "连播 关"
					autoBg = p.bg
					autoBorder = p.hairline
					autoText = p.faint
				}
				autoBtn := ui.ButtonBase(c.Key("toggle-auto-next")).Height(24).PaddingX(8).Radius(12).
					Background(autoBg).Border(1, autoBorder).Center().FocusRing(false)
				autoBtn.Children(func() {
					ui.Text(c, autoLabel).FontSize(11.5).FontWeight(500).TextColor(autoText)
				})
				if autoBtn.Clicked() {
					a.dramaAutoNext = !a.dramaAutoNext
				}
			})

			// 1.5 同系列多季快速切换胶囊条 (有多个季/部时常驻展示)
			if len(a.dramaSeasons) > 1 {
				ui.Row(c.Key("drawer-seasons-strip")).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
					for idx, sn := range a.dramaSeasons {
						season := sn
						label := season.SeasonLabel
						if label == "" {
							label = fmt.Sprintf("第%d部", idx+1)
						}
						sBtn := ui.ButtonBase(c.Key("season-pill-"+season.CloudDramaID)).Height(24).PaddingX(8).Radius(6).
							Center().FocusRing(false)
						if season.IsCurrent {
							sBtn.Background(p.accent).TextColor(p.onAccent)
						} else {
							sBtn.Background(p.bg).Border(1, p.hairline).TextColor(p.text)
							if sBtn.Hovered() {
								sBtn.Background(p.hover)
							}
						}
						sBtn.Children(func() {
							ui.Text(c, label).FontSize(11.5).FontWeight(500)
						})
						if sBtn.Clicked() && !season.IsCurrent {
							a.dramaDrawerTab = 0
							a.openDrama(season.ToDramaItem())
						}
					}
				})
			}

			if a.dramaDrawerTab == 1 {
				a.renderDramaSeriesDrawer(c, p)
				return
			}

			// 2. Single-Row Sliding Pagination Bar (大容量 80 集一组大分页)
			const pageSize = dramaEpisodeRangeSize
			totalRanges := (totalEp + pageSize - 1) / pageSize
			if a.dramaEpRangeStart < 0 || a.dramaEpRangeStart >= totalEp {
				a.dramaEpRangeStart = (a.activeEpisodeIndex / pageSize) * pageSize
				a.dramaDrawerScroll.Y = 0
			}
			curRangeIdx := a.dramaEpRangeStart / pageSize

			// 计算可见的 4 组滑动窗口
			const windowSize = 4
			winStart := curRangeIdx - 1
			if winStart < 0 {
				winStart = 0
			}
			if winStart+windowSize > totalRanges {
				winStart = max(0, totalRanges-windowSize)
			}
			winEnd := min(totalRanges, winStart+windowSize)

			ui.Box(c.Key("range-bar")).Height(32).Radius(8).Background(p.bg).
				Border(1, p.hairline).PaddingX(6).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Fill().AlignItems(ui.Center).Gap(4).Children(func() {
					// Prev Range Arrow [◀]
					prevRangeBtn := ui.ButtonBase(c.Key("range-prev")).Size(24, 24).Radius(4).Center().FocusRing(false)
					if curRangeIdx > 0 {
						prevRangeBtn.Background(p.card)
					} else {
						prevRangeBtn.Background(ui.Transparent)
					}
					prevRangeBtn.Children(func() {
						arrowColor := p.text
						if curRangeIdx == 0 {
							arrowColor = p.hairline
						}
						ui.Icon(c, iconPrev).Size(12, 12).TextColor(arrowColor)
					})
					if prevRangeBtn.Clicked() && curRangeIdx > 0 {
						a.dramaEpRangeStart = (curRangeIdx - 1) * pageSize
						a.dramaDrawerScroll.Y = 0
					}

					// 4 Sliding Range Tabs
					ui.Row(c.Key("range-pills")).Grow(1).AlignItems(ui.Center).Justify(ui.Center).Gap(6).Children(func() {
						for r := winStart; r < winEnd; r++ {
							rangeIdx := r
							rStart := rangeIdx * pageSize
							rEnd := min(rStart+pageSize, totalEp)
							isSelected := a.dramaEpRangeStart == rStart

							label := fmt.Sprintf("%d-%d", rStart+1, rEnd)
							tabBtn := ui.ButtonBase(c.Key(fmt.Sprintf("rtab-%d", rangeIdx))).
								Height(24).PaddingX(8).Radius(6).Center().FocusRing(false)

							tBg := ui.Transparent
							tText := p.muted
							tWeight := 500
							if isSelected {
								tBg = p.accent
								tText = p.onAccent
								tWeight = 700
							} else if tabBtn.Hovered() {
								tBg = p.hover
								tText = p.text
							}
							tabBtn.Background(tBg)
							tabBtn.Children(func() {
								ui.Text(c, label).FontSize(12).FontWeight(tWeight).TextColor(tText)
							})

							if tabBtn.Clicked() {
								a.dramaEpRangeStart = rStart
								a.dramaDrawerScroll.Y = 0
							}
						}
					})

					// Next Range Arrow [▶]
					nextRangeBtn := ui.ButtonBase(c.Key("range-next")).Size(24, 24).Radius(4).Center().FocusRing(false)
					if curRangeIdx < totalRanges-1 {
						nextRangeBtn.Background(p.card)
					} else {
						nextRangeBtn.Background(ui.Transparent)
					}
					nextRangeBtn.Children(func() {
						arrowColor := p.text
						if curRangeIdx >= totalRanges-1 {
							arrowColor = p.hairline
						}
						ui.Icon(c, iconNext).Size(12, 12).TextColor(arrowColor)
					})
					if nextRangeBtn.Clicked() && curRangeIdx < totalRanges-1 {
						a.dramaEpRangeStart = (curRangeIdx + 1) * pageSize
						a.dramaDrawerScroll.Y = 0
					}
				})
			})

			// 3. Sub-bar: Range Info & Current Episode Indicator
			startEp := a.dramaEpRangeStart
			endEp := min(startEp+pageSize, totalEp)
			ui.Row(c).AlignItems(ui.Center).Padding(0, 2, 0, 2).Children(func() {
				ui.Text(c, fmt.Sprintf("分集范围: 第 %d - %d 集", startEp+1, endEp)).
					FontSize(12).TextColor(p.faint)
				ui.Spacer(c)
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
						ui.Box(c).Size(4, 4).Radius(2).Background(ui.Hex("#10b981"))
						ui.Text(c, "已看").FontSize(12).TextColor(p.muted)
					})
					ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
						ui.Box(c).Size(6, 6).Radius(3).Background(p.accent)
						ui.Text(c, fmt.Sprintf("正在播放: 第 %d 集", currentEpNum)).
							FontSize(12).FontWeight(600).TextColor(p.accent)
					})
				})
			})

			// 4. 5-Column Clean Episode Matrix (5列精致方块)
			ui.Scroll(c.Key("episode-scroll")).Grow(1).MinHeight(0).TrackScroll(&a.dramaDrawerScroll).Children(func() {
				ui.Row(c.Key("ep-grid")).Wrap().Gap(6).Children(func() {
					for i := startEp; i < endEp; i++ {
						epIndex := i
						epNum := epIndex + 1
						isCurrent := epIndex == a.activeEpisodeIndex
						isWatched := a.isDramaEpisodeWatched(drama, epIndex)

						label := fmt.Sprintf("%d", epNum)
						btn := ui.ButtonBase(c.Key(fmt.Sprintf("ep-btn-%d", epNum))).
							Size(58, 36).Radius(6).Center().FocusRing(false).Label(fmt.Sprintf("第 %d 集", epNum))

						bg := p.bg
						borderColor := p.hairline
						textColor := p.text
						weight := 500
						if isCurrent {
							bg = p.accent
							borderColor = p.accent
							textColor = p.onAccent
							weight = 700
						} else if btn.Hovered() {
							bg = p.hover
							textColor = p.text
						}
						btn.Background(btn.AnimateColor("bg", bg, ui.Animation{Duration: 80 * time.Millisecond})).
							Border(1, borderColor)

						btn.Children(func() {
							ui.Row(c).AlignItems(ui.Center).Justify(ui.Center).Gap(3).Children(func() {
								if isCurrent {
									ui.Icon(c, iconPlay).Size(10, 10).TextColor(p.onAccent)
								}
								ui.Text(c, label).FontSize(13).FontWeight(weight).TextColor(textColor)
								if isWatched && !isCurrent {
									ui.Box(c).Size(4, 4).Radius(2).Background(ui.Hex("#10b981"))
								}
							})
						})

						if btn.Clicked() && (!isCurrent || !a.dramaPlaying) {
							if isCurrent {
								a.openDrama(drama)
							} else {
								a.startDramaEpisode(drama, epIndex)
							}
						}
					}
				})
			})
		})
	})
}

func (a *app) renderDramaSeriesDrawer(c *ui.Context, p palette) {
	if a.dramaSeasonsLoading && len(a.dramaSeasons) == 0 && len(a.dramaRelated) == 0 {
		ui.Column(c.Key("series-loading")).Grow(1).Center().Children(func() {
			ui.Text(c, "正在加载系列剧与同题材推荐...").FontSize(12).TextColor(p.muted)
		})
		return
	}
	if len(a.dramaSeasons) == 0 && len(a.dramaRelated) == 0 {
		ui.Column(c.Key("series-empty")).Grow(1).Center().Children(func() {
			ui.Text(c, "暂无同系列或相关剧集").FontSize(12).TextColor(p.faint)
		})
		return
	}
	ui.Scroll(c.Key("series-drawer-scroll")).Grow(1).Gap(10).Children(func() {
		if len(a.dramaSeasons) > 0 {
			ui.Text(c, fmt.Sprintf("全系列选部 (%d)", len(a.dramaSeasons))).FontSize(12).FontWeight(600).TextColor(p.muted)
			for idx, sn := range a.dramaSeasons {
				a.renderDramaSeasonRow(c, p, "season", idx, sn)
			}
		}
		if len(a.dramaRelated) > 0 {
			ui.Text(c, "同类热剧推荐").FontSize(12).FontWeight(600).TextColor(p.muted).Margin(6, 0, 0, 0)
			for idx, rel := range a.dramaRelated {
				a.renderDramaSeasonRow(c, p, "related", idx, rel)
			}
		}
	})
}

func (a *app) renderDramaSeasonRow(c *ui.Context, p palette, kind string, idx int, item vcp.DramaSeasonItem) {
	row := ui.ButtonBase(c.Key(fmt.Sprintf("%s-row-%d-%s", kind, idx, item.CloudDramaID))).
		FillWidth().Padding(8, 10, 8, 10).Radius(8).Gap(10).AlignItems(ui.Center).FocusRing(false)
	if item.IsCurrent {
		row.Background(p.accent.Alpha(0.12)).Border(1, p.accent.Alpha(0.35))
	} else {
		row.Background(p.bg).Border(1, p.hairline)
		if row.Hovered() {
			row.Background(p.hover)
		}
	}
	row.Children(func() {
		ui.Box(c).Width(40).Height(54).Radius(5).Background(p.cardShade).Clip().Children(func() {
			if item.CoverURL != "" {
				a.coverPosterFill(c, item.CoverURL, 5)
			}
		})
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
			titleCol := p.text
			if item.IsCurrent {
				titleCol = p.accent
			}
			ui.Text(c, item.Title).FontSize(12.5).FontWeight(600).TextColor(titleCol).MaxLines(1)
			meta := ""
			if item.SeasonLabel != "" {
				meta = item.SeasonLabel
			}
			if item.TotalEpisodes > 0 {
				if meta != "" {
					meta += " · "
				}
				meta += fmt.Sprintf("共%d集", item.TotalEpisodes)
			}
			if item.HeatText != "" {
				if meta != "" {
					meta += " · "
				}
				meta += item.HeatText
			}
			if meta != "" {
				ui.Text(c, meta).FontSize(11).TextColor(p.muted).MaxLines(1)
			}
		})
	})
	if row.Clicked() && !item.IsCurrent {
		a.dramaDrawerTab = 0
		a.openDrama(item.ToDramaItem())
	}
}

func formatViews(count int64) string {
	if count >= 10000 {
		return fmt.Sprintf("%.1f万", float64(count)/10000.0)
	}
	return fmt.Sprintf("%d", count)
}

// getActiveDrama returns the active DramaItem by searching registered cache, loaded list, or fallback.
func (a *app) getActiveDrama() *vcp.DramaItem {
	drama := vcp.GetDrama(a.activeDramaID)
	if drama == nil {
		for _, it := range a.dramaLoadedItems {
			if it != nil && it.ID == a.activeDramaID {
				drama = it
				vcp.SaveDrama(it)
				break
			}
		}
	}
	if drama == nil {
		all := vcp.GetDramas()
		if len(all) > 0 {
			drama = all[0]
			a.activeDramaID = drama.ID
		}
	}
	return drama
}

// prewarmDramaTheater warms up rule engine, loopback HTTP server, WebView2 runtime and anonymous device registration
// in the background upon software startup and when entering 微短剧场 so drama clicks skip cold-start latency.
func (a *app) prewarmDramaTheater() {
	if a.win == nil || !a.dramaPrewarmStarted.CompareAndSwap(false, true) {
		return
	}
	StartBackgroundDramaCatalogSync()
	go func() {
		vcp.GetRuleManager()
		srv := vcp.GetLocalStreamServer()
		prewarmURL := srv.GetBaseURL() + "/client/prewarm"
		a.searchWebMu.Lock()
		defer a.searchWebMu.Unlock()
		if a.win == nil {
			a.dramaPrewarmStarted.Store(false)
			return
		}
		if a.searchWeb == nil || a.searchWeb.IsDestroyed() {
			w, err := a.win.NewWebView(mygo.WebViewOptions{
				URL: prewarmURL,
				Page: mygo.PageOptions{
					TrustedOrigins: []string{"*"},
				},
			})
			if err == nil {
				a.searchWeb = w
			} else {
				a.dramaPrewarmStarted.Store(false)
			}
		}
	}()
}

// scheduleHoverDramaPrewarm debounces card hover (90ms) and silently warms episode 1
// stream URLs + 2 MiB head data so clicking plays near-instantly.
func (a *app) scheduleHoverDramaPrewarm(drama *vcp.DramaItem) {
	if a.win == nil || drama == nil || drama.ID == 0 {
		return
	}
	a.dramaMu.Lock()
	if a.dramaHoverID == drama.ID {
		a.dramaMu.Unlock()
		return
	}
	a.dramaHoverID = drama.ID
	if a.dramaHoverTimer != nil {
		a.dramaHoverTimer.Stop()
	}
	target := drama
	a.dramaHoverTimer = time.AfterFunc(90*time.Millisecond, func() {
		a.triggerSilentDramaPrewarm(target, 0)
	})
	a.dramaMu.Unlock()
}

func (a *app) triggerSilentDramaPrewarm(drama *vcp.DramaItem, epIndex int) {
	if a.win == nil || drama == nil {
		return
	}
	targetID := vcp.ResolveDramaEmbedID(drama)
	if targetID == "" {
		return
	}
	vcp.SaveDrama(drama)
	srv := vcp.GetLocalStreamServer()
	if !srv.RequestDramaPrewarm(targetID, drama.Title, epIndex+1) {
		return
	}

	idJSON, _ := json.Marshal(targetID)
	titleJSON, _ := json.Marshal(strings.Trim(drama.Title, "[]"))
	script := fmt.Sprintf(`(function(){if(typeof window.__fmPreloadDrama==='function'){window.__fmPreloadDrama(%s,%d,%s);return 'ok';}return 'missing';})()`,
		string(idJSON), epIndex+1, string(titleJSON))

	a.searchWebMu.Lock()
	w := a.searchWeb
	a.searchWebMu.Unlock()
	if w == nil || w.IsDestroyed() || w.Page() == nil {
		return
	}
	res, err := w.Page().Eval(script)
	if err == nil && strings.Contains(fmt.Sprint(res), "missing") {
		_ = w.Page().LoadURL(srv.GetBaseURL() + "/client/prewarm")
	}
}

// startDramaEpisode starts an explicitly selected episode from the beginning.
func (a *app) startDramaEpisode(drama *vcp.DramaItem, epIndex int) {
	a.playDramaFrom(drama, epIndex, 0)
}

// playNextDramaEpisode advances playback to the next episode of the active drama and updates UI.
func (a *app) playNextDramaEpisode() {
	now := time.Now()
	if !a.dramaLastAdvance.IsZero() && now.Sub(a.dramaLastAdvance) < 200*time.Millisecond {
		return
	}
	a.dramaLastAdvance = now
	drama := a.getActiveDrama()
	if drama == nil {
		return
	}
	totalEp := len(drama.Episodes)
	if totalEp == 0 {
		totalEp = drama.EpisodeCount
	}
	if a.activeEpisodeIndex < totalEp-1 {
		a.startDramaEpisode(drama, a.activeEpisodeIndex+1)
		a.redraw()
	}
}

// toggleDramaPlay toggles video play/pause for the active short drama.
func (a *app) toggleDramaPlay() {
	if a.dramaPlaying && a.dramaMPV != nil {
		if a.dramaMPV.snapshot().paused {
			a.stopOtherAudioSources("drama")
		}
		a.dramaMPV.TogglePause()
		return
	}
	if a.dramaPlaying && a.videoWeb != nil && !a.videoWeb.IsDestroyed() && a.videoWeb.Page() != nil {
		a.stopOtherAudioSources("drama")
		_, _ = a.videoWeb.Page().Eval(`window.togglePlay && window.togglePlay()`)
		return
	}
	drama := a.getActiveDrama()
	if drama != nil {
		a.openDrama(drama)
	}
}

// formatNumber formats an integer with comma thousands separators (e.g. 23546 -> "23,546").
func formatNumber(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	s := strconv.Itoa(n)
	var res []byte
	l := len(s)
	for i := 0; i < l; i++ {
		if i > 0 && (l-i)%3 == 0 {
			res = append(res, ',')
		}
		res = append(res, s[i])
	}
	return string(res)
}

// dramaPrevEpisode switches to the previous episode via keyboard or controls.
func (a *app) dramaPrevEpisode() {
	if a.activeEpisodeIndex > 0 {
		drama := a.getActiveDrama()
		if drama != nil {
			a.startDramaEpisode(drama, a.activeEpisodeIndex-1)
			a.toast = fmt.Sprintf("上一集：第 %d 集", a.activeEpisodeIndex+1)
			a.redraw()
		}
	}
}

// dramaNextEpisode switches to the next episode via keyboard or controls.
func (a *app) dramaNextEpisode() {
	drama := a.getActiveDrama()
	if drama != nil {
		total := len(drama.Episodes)
		if total == 0 {
			total = drama.EpisodeCount
		}
		if a.activeEpisodeIndex < total-1 {
			a.startDramaEpisode(drama, a.activeEpisodeIndex+1)
			a.toast = fmt.Sprintf("下一集：第 %d 集", a.activeEpisodeIndex+1)
			a.redraw()
		}
	}
}

// dramaSeekRel seeks relative seconds forward (+) or backward (-) in the current short drama.
func (a *app) dramaSeekRel(deltaSec float64) {
	if a.dramaPlaying && a.dramaMPV != nil {
		a.dramaMPV.SeekRelative(deltaSec)
		if deltaSec > 0 {
			a.toast = fmt.Sprintf("快进 +%d 秒", int(deltaSec))
		} else {
			a.toast = fmt.Sprintf("快退 %d 秒", int(-deltaSec))
		}
		a.redraw()
		return
	}
	if a.videoWeb != nil && a.videoWeb.Page() != nil {
		script := fmt.Sprintf(`(function(){
			var v = document.querySelector('video');
			if(v){
				v.currentTime = Math.max(0, Math.min(v.duration || 99999, v.currentTime + (%f)));
			}
		})()`, deltaSec)
		_, _ = a.videoWeb.Page().Eval(script)
		if deltaSec > 0 {
			a.toast = fmt.Sprintf("快进 +%d 秒", int(deltaSec))
		} else {
			a.toast = fmt.Sprintf("快退 %d 秒", int(-deltaSec))
		}
		a.redraw()
	}
}

func watchedEpisodesPath() (string, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "watched_episodes.json"), nil
}

func dramaWatchKey(d *vcp.DramaItem) string {
	if d == nil {
		return ""
	}
	if d.ID != 0 {
		return strconv.FormatInt(d.ID, 10)
	}
	return strings.TrimSpace(d.Title)
}

func (a *app) loadWatchedDramaEpisodes() {
	if a.dramaWatchedEps == nil {
		a.dramaWatchedEps = make(map[string]map[int]bool)
	}
	path, err := watchedEpisodesPath()
	if err != nil {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var raw map[string][]int
	if err := json.Unmarshal(data, &raw); err != nil {
		return
	}
	for k, eps := range raw {
		set := make(map[int]bool, len(eps))
		for _, ep := range eps {
			if ep >= 0 {
				set[ep] = true
			}
		}
		a.dramaWatchedEps[k] = set
	}
}

func (a *app) saveWatchedDramaEpisodes() {
	if len(a.dramaWatchedEps) == 0 {
		return
	}
	path, err := watchedEpisodesPath()
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	out := make(map[string][]int, len(a.dramaWatchedEps))
	for k, set := range a.dramaWatchedEps {
		if len(set) == 0 {
			continue
		}
		eps := make([]int, 0, len(set))
		for ep, watched := range set {
			if watched && ep >= 0 {
				eps = append(eps, ep)
			}
		}
		sort.Ints(eps)
		out[k] = eps
	}
	b, err := json.Marshal(out)
	if err != nil {
		return
	}
	if os.WriteFile(path+".part", b, 0o600) == nil {
		_ = os.Rename(path+".part", path)
	}
}

func (a *app) markDramaEpisodeWatched(d *vcp.DramaItem, epIndex int) {
	if epIndex < 0 {
		return
	}
	key := dramaWatchKey(d)
	if key == "" {
		return
	}
	if a.dramaWatchedEps == nil {
		a.dramaWatchedEps = make(map[string]map[int]bool)
	}
	if a.dramaWatchedEps[key] == nil {
		a.dramaWatchedEps[key] = make(map[int]bool)
	}
	if a.dramaWatchedEps[key][epIndex] {
		return
	}
	a.dramaWatchedEps[key][epIndex] = true
	a.saveWatchedDramaEpisodes()
}

func (a *app) isDramaEpisodeWatched(d *vcp.DramaItem, epIndex int) bool {
	if epIndex < 0 || a.dramaWatchedEps == nil {
		return false
	}
	key := dramaWatchKey(d)
	if key == "" {
		return false
	}
	return a.dramaWatchedEps[key][epIndex]
}
