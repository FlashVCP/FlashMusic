package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
)

var algerCategories = []string{
	"每日推荐", "综艺", "流行", "怀旧", "清晨", "华语", "影视原声", "摇滚",
	"夜晚", "清新", "欧美", "ACG", "民谣", "学习", "浪漫", "儿童",
	"日语", "工作", "校园", "电子", "粤语", "游戏", "午休", "伤感",
	"治愈", "驾车", "运动", "古典", "古风", "轻音乐",
}

func formatPlayCount(count int64) string {
	switch {
	case count >= 100000000:
		return fmt.Sprintf("%.1f亿", float64(count)/100000000)
	case count >= 10000:
		return fmt.Sprintf("%.1f万", float64(count)/10000)
	default:
		return fmt.Sprintf("%d", count)
	}
}

// loadCategoryPlaylists fetches and caches playlists of a specific category tag.
func (a *app) loadCategoryPlaylists(cat string) {
	if a.catPlaylists == nil {
		a.catPlaylists = make(map[string][]netease.Playlist)
	}
	if a.catHasMore == nil {
		a.catHasMore = make(map[string]bool)
	}
	if len(a.catPlaylists[cat]) > 0 {
		return
	}
	a.catLoading = true
	go func() {
		var list []netease.Playlist
		var more bool
		var err error
		if cat == "每日推荐" {
			list, err = netease.FeaturedPlaylists(40)
		} else {
			list, more, err = netease.PlaylistsByCat(cat, "hot", 40, 0)
		}
		a.post(func() {
			a.catLoading = false
			if err == nil && len(list) > 0 {
				a.catPlaylists[cat] = list
				a.catHasMore[cat] = more
			}
		})
	}()
}

func (a *app) loadMoreCategoryPlaylists(cat string) {
	if a.catLoading || cat == "每日推荐" {
		return
	}
	if a.catHasMore != nil && !a.catHasMore[cat] {
		return
	}
	offset := len(a.catPlaylists[cat])
	a.catLoading = true
	go func() {
		list, more, err := netease.PlaylistsByCat(cat, "hot", 40, offset)
		a.post(func() {
			a.catLoading = false
			if err != nil {
				return
			}
			existing := a.catPlaylists[cat]
			seen := make(map[int64]bool, len(existing))
			for _, pl := range existing {
				seen[pl.ID] = true
			}
			for _, pl := range list {
				if !seen[pl.ID] {
					seen[pl.ID] = true
					existing = append(existing, pl)
				}
			}
			a.catPlaylists[cat] = existing
			a.catHasMore[cat] = more && len(list) > 0
		})
	}()
}

// musicSwipePage renders the Algerian style high-density featured playlist square.
func (a *app) musicSwipePage(c *ui.Context) {
	top, bottom := a.insets(c)
	p := a.pal

	if a.searchCat == "" {
		a.searchCat = "每日推荐"
	}
	if len(a.catPlaylists[a.searchCat]) == 0 && !a.catLoading {
		a.loadCategoryPlaylists(a.searchCat)
	}

	ui.Scroll(c.Key("featured-playlists-page")).TrackScroll(&a.pageScroll).Grow(1).
		Padding(top+4, pagePad, bottom+48, pagePad).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		// 1. Alger 风格分类横向极简胶囊栏 (紧贴顶栏, 零多余留白)
		ui.ScrollHorizontal(c.Key("alger-cats-scroll")).Height(34).Margin(0, 0, 16, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				for _, cat := range algerCategories {
					name := cat
					active := a.searchCat == name
					btn := pillButton(c.Key("cat-"+name), nil, name, p.hover, p.text)
					if active {
						// 每日推荐使用高饱和翡翠绿，其他使用活跃色彩
						btn.Background(navColorHall).TextColor(p.onAccent).Border(1, navColorHall)
					} else {
						btn.Background(p.card).TextColor(p.muted).Border(1, p.hairline)
					}
					if btn.Clicked() {
						a.searchCat = name
						a.loadCategoryPlaylists(name)
					}
				}
			})
		})

		// 2. 加载中状态
		list := a.catPlaylists[a.searchCat]
		if a.catLoading && len(list) == 0 {
			ui.Column(c).Fill().Center().Padding(80, 0, 80, 0).Gap(12).Children(func() {
				ui.Text(c, fmt.Sprintf("正在同步「%s」精选歌单...", a.searchCat)).FontSize(14).TextColor(p.muted)
			})
			return
		}

		if len(list) == 0 {
			// 兜底使用 featured 推荐
			if len(a.featured) > 0 {
				list = a.featured
			} else {
				ui.Column(c).Fill().Center().Padding(60, 0, 60, 0).Gap(12).Children(func() {
					ui.Text(c, "该分类暂未获取到歌单，点击刷新").FontSize(13).TextColor(p.muted)
					if ui.Button(c, "刷新").Clicked() {
						a.loadCategoryPlaylists(a.searchCat)
					}
				})
				return
			}
		}

		// 3. 歌单封面瀑布流 (7~9 列紧凑黑胶唱片墙, 100% 对齐 Alger Music 界面)
		cols := max(4, a.columns(c, 136))
		ui.Grid(c.Key("alger-playlist-grid")).Columns(cols).GapX(14).GapY(20).Children(func() {
			for _, plItem := range list {
				pl := plItem
				a.algerPlaylistCard(c, &pl)
			}
		})

		if a.searchCat != "每日推荐" && a.catHasMore[a.searchCat] {
			ui.Row(c).FillWidth().Center().Margin(22, 0, 0, 0).Children(func() {
				lbl := "加载更多歌单"
				if a.catLoading {
					lbl = "正在加载…"
				}
				btn := pillButton(c.Key("alger-load-more"), nil, lbl, p.card, p.text).Border(1, p.hairline)
				if btn.Clicked() && !a.catLoading {
					a.loadMoreCategoryPlaylists(a.searchCat)
				}
			})
		}
	})
}

// algerPlaylistCard renders a single high-density square cover playlist item.
func (a *app) algerPlaylistCard(c *ui.Context, pl *netease.Playlist) {
	p := a.pal
	card := ui.ButtonBase(c.Key(fmt.Sprintf("alger-pl-%d", pl.ID))).Radius(8).FocusRing(false).Label(pl.Name)
	hovered := card.Hovered()

	card.Children(func() {
		ui.Column(c).Gap(6).Children(func() {
			// 正方形圆角大封面 (1:1 比例)
			ui.Box(c).AspectRatio(1).Radius(8).Background(p.cardShade).Clip().Children(func() {
				coverURL := pl.Cover()
				if coverURL != "" {
					a.coverFill(c, coverURL, 280, 8)
				}

				// 播放量小徽标 (左上角浮动，如 3.2万)
				if pl.PlayCount > 0 {
					ui.Box(c).Absolute().Top(6).Left(6).Padding(2, 5, 2, 5).Radius(4).
						Background(ui.RGB(0, 0, 0).Alpha(0.6)).Children(func() {
						ui.Text(c, formatPlayCount(int64(pl.PlayCount))).FontSize(12).FontWeight(600).TextColor(ui.RGB(255, 255, 255))
					})
				}

				// Hover 时浮现白色圆底播放按钮 (完美对齐 Alger 图第 2 个卡片)
				if hovered {
					ui.Box(c).Fill().Background(ui.RGB(0, 0, 0).Alpha(0.25)).Center().Children(func() {
						playCircle := ui.Box(c).Size(40, 40).Radius(20).
							Background(ui.RGB(255, 255, 255).Alpha(0.92)).Center()
						playCircle.Children(func() {
							ui.Icon(c, iconPlay).Size(18, 18).TextColor(ui.RGB(20, 20, 20))
						})
					})
				}
			})

			// 歌单标题 (单行居中，字号 12px)
			titleCol := p.text
			if hovered {
				titleCol = navColorHall
			}
			ui.Text(c, pl.Name).FontSize(12).FontWeight(500).TextColor(titleCol).MaxLines(1).Center()
		})
	})

	if card.Clicked() {
		a.open(route{page: pagePlaylist, id: pl.ID})
	}
}
