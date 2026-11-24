package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/vcp"
)

var cinemaCategories = []string{"全部", "电影", "电视剧", "动漫", "纪录片"}

func (a *app) cinemaPage(c *ui.Context) {
	a.ensureCinema()
	if a.cinema.selected != nil {
		a.cinemaPlayerPage(c)
		return
	}
	s := &a.cinema
	p := a.pal
	top, bottom := a.insets(c)
	ui.Scroll(c.Key("cinema-library")).TrackScroll(&a.pageScroll).Grow(1).
		Padding(top+pageGap, pagePad, bottom+24, pagePad).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		ui.Row(c.Key("cinema-header")).Gap(12).AlignItems(ui.Center).Margin(0, 0, 14, 0).Children(func() {
			ui.Icon(c, iconTv).Size(22, 22).TextColor(p.accent)
			ui.Text(c, "院线影视").FontSize(22).FontWeight(700).TextColor(p.text)
			ui.Spacer(c)
			ui.TextInputBase(c.Key("cinema-query"), &s.query).
				Placeholder("搜索片名或简介").Label("搜索影视").
				Width(250).Height(34).PaddingX(10).Radius(8).Background(p.card).Border(1, p.hairline).
				OnChange(func() { a.filterCinema(true) }).OnSubmit(func() { a.filterCinema(false) })
			if s.query != "" {
				a.cinemaButton(c.Key("cinema-clear"), "清除", false).OnClick(func() {
					s.query = ""
					a.filterCinema(false)
				})
			}
		})
		ui.Row(c.Key("cinema-categories")).Gap(8).AlignItems(ui.Center).Margin(0, 0, 12, 0).Children(func() {
			for _, category := range cinemaCategories {
				a.cinemaButton(c.Key(category), category, s.category == category).OnClick(func() {
					if s.category != category {
						s.category = category
						a.filterCinema(false)
					}
				})
			}
			ui.Spacer(c)
			if s.total > 0 {
				ui.Textf(c, "共 %d 部", s.total).FontSize(12).TextColor(p.muted)
			}
		})
		if s.catalogErrorPage != 0 {
			a.cinemaMessage(c.Key("cinema-catalog-error"), "连接站点失败", "重试", func() {
				a.loadCinema(s.catalogErrorPage, false)
			})
		} else if s.catalogBusy {
			ui.Text(c, "正在加载…").TextColor(p.muted).Margin(0, 0, 10, 0)
		} else if len(s.list) == 0 {
			ui.Text(c, "没有找到符合条件的影视").TextColor(p.muted)
		}
		ui.Grid(c.Key("cinema-grid")).Columns(a.columns(c, 170)).GapX(16).GapY(20).Children(func() {
			for _, item := range s.list {
				a.cinemaCard(c.Key(item.ID), item)
			}
		})
		if s.page > 0 && s.page*cinemaPageSize < s.total && s.catalogErrorPage == 0 {
			a.cinemaButton(c.Key("cinema-more"), "加载更多", false).Disabled(s.catalogBusy).
				Margin(16, 0, 0, 0).OnClick(func() { a.loadCinema(s.page+1, false) })
		}
	})
}

func (a *app) filterCinema(debounce bool) {
	a.cinema.list, a.cinema.page, a.cinema.total = nil, 0, 0
	a.loadCinema(1, debounce)
}

func (a *app) cinemaButton(c *ui.Context, label string, active bool) ui.Element {
	p := a.pal
	btn := ui.ButtonBase(c).Label(label).Height(32).PaddingX(10).Radius(7).Center()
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

func (a *app) cinemaCard(c *ui.Context, item vcp.VodItem) {
	p := a.pal
	card := ui.ButtonBase(c).Label(item.Title).AlignItems(ui.Stretch).
		MinWidth(0).Gap(6).Radius(9)
	card.OnClick(func() { a.selectCinema(item) })
	if card.Hovered() {
		card.Background(p.hover)
	}
	card.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
			ui.Box(c.Key("poster")).Height(184).Radius(9).Clip().Background(p.card).Children(func() {
				a.coverPosterFill(c, cinemaPosterURL(a.cinema.endpoint, item.Cover), 9)
			})
			ui.Text(c, item.Title).FontWeight(650).TextColor(p.text).SingleLine()
			meta := strings.Trim(strings.Join([]string{item.Category, item.Year, item.Remarks}, " · "), " ·")
			if meta != "" {
				ui.Text(c, meta).FontSize(11.5).TextColor(p.muted).SingleLine()
			}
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
					if s.web != nil && !s.web.IsDestroyed() {
						ui.WebView(c, s.web).Fill()
					}
				})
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
							a.playCinemaLine(i)
						}
					})
				}
				ui.Text(c, "选集").FontWeight(700).TextColor(p.text).Margin(12, 0, 7, 0)
				ui.Grid(c.Key("cinema-episodes")).Columns(3).GapX(6).GapY(6).Children(func() {
					for _, episode := range s.episodes() {
						label := fmt.Sprintf("第 %d 集", episode.Number)
						if episode.Number == 1 && s.detail.Category == "电影" {
							label = "正片"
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
