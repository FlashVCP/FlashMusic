package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/egoist/mygo/ui"
)

// loadAudiobook fetches audiobook listings from the backend.
func (a *app) loadAudiobook() {
	a.audiobookLoading = true
	board := "recommend"
	cat := a.audiobookCategory

	go func() {
		client := &http.Client{Timeout: 8 * time.Second}
		apiURL := fmt.Sprintf("https://open.flashvcp.org/api/v1/station/audiobooks?kind=listen&offset=0&limit=24&board=%s", url.QueryEscape(board))
		req, err := http.NewRequest("GET", apiURL, nil)
		if err != nil {
			a.postUI(func() { a.audiobookLoading = false })
			return
		}
		req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")

		resp, err := client.Do(req)
		if err != nil {
			a.postUI(func() { a.audiobookLoading = false })
			return
		}
		defer resp.Body.Close()

		var result struct {
			Code int `json:"code"`
			Data struct {
				Items []AudiobookItem `json:"items"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err == nil && len(result.Data.Items) > 0 {
			a.postUI(func() {
				if cat != "" && cat != "全部" {
					var filtered []AudiobookItem
					for _, it := range result.Data.Items {
						if it.Category == cat {
							filtered = append(filtered, it)
						}
					}
					if len(filtered) > 0 {
						a.audiobookItems = filtered
					} else {
						a.audiobookItems = result.Data.Items
					}
				} else {
					a.audiobookItems = result.Data.Items
				}
				a.audiobookLoading = false
			})
		} else {
			a.postUI(func() { a.audiobookLoading = false })
		}
	}()
}

// audiobookPage renders the intelligent audiobook library.
func (a *app) audiobookPage(c *ui.Context) {
	top, bottom := a.insets(c)
	p := a.pal

	if a.audiobookCategory == "" {
		a.audiobookCategory = "全部"
	}

	ui.Scroll(c.Key("audiobook-page")).TrackScroll(&a.pageScroll).Grow(1).Padding(top+pageGap, pagePad, bottom+48, pagePad).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		// 1. Sleek Header
		ui.Row(c.Key("ab-header")).AlignItems(ui.Center).Gap(14).Margin(0, 0, 16, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Icon(c, iconHeadset).Size(22, 22).TextColor(p.accent)
				ui.Text(c, "智能听书").FontSize(20).FontWeight(700).TextColor(p.text)
			})

			ui.Box(c).Padding(3, 8, 3, 8).Radius(6).Background(p.accent.Alpha(0.12)).
				Border(1, p.accent.Alpha(0.25)).Children(func() {
				ui.Text(c, "📻 有声小说 · 相声评书 · 经典广播剧 · 智能书架").FontSize(11).FontWeight(600).TextColor(p.accent)
			})

			ui.Spacer(c)

			// 搜索框
			searchBox := ui.Row(c.Key("ab-search")).Height(32).PaddingX(12).Gap(8).Radius(16).
				AlignItems(ui.Center).Width(240).Background(p.card).Border(1, p.hairline)
			searchBox.Children(func() {
				ui.Icon(c, iconSearch).Size(14, 14).TextColor(p.faint)
				ui.TextInput(c.Key("ab-query-in"), &a.audiobookQuery).Placeholder("搜索小说、评书相声...").FontSize(12.5).Grow(1)
				if a.audiobookQuery != "" {
					if iconButton(c.Key("clear-ab-q"), iconX, 12, p.muted, "清除").Size(16, 16).Clicked() {
						a.audiobookQuery = ""
					}
				}
			})
		})

		// 2. Categories (全部 · 玄幻仙侠 · 都市日常 · 悬疑脑洞 · 豪门总裁 · 评书相声)
		cats := []string{"全部", "玄幻修真", "都市日常", "悬疑脑洞", "豪门言情", "东方仙侠", "科幻末世"}
		ui.Row(c.Key("ab-cats")).AlignItems(ui.Center).Gap(8).Margin(0, 0, 20, 0).Children(func() {
			for _, cat := range cats {
				name := cat
				active := a.audiobookCategory == name
				btn := pillButton(c.Key("ab-cat-"+name), nil, name, p.hover, p.text)
				if active {
					btn.Background(p.accent).TextColor(p.onAccent).Border(1, p.accent)
				} else {
					btn.Background(p.card).TextColor(p.muted).Border(1, p.hairline)
				}
				if btn.Clicked() {
					a.audiobookCategory = name
					a.loadAudiobook()
				}
			}
		})

		// 3. Loading state
		if a.audiobookLoading && len(a.audiobookItems) == 0 {
			ui.Column(c).Fill().Center().Padding(60, 0, 60, 0).Gap(12).Children(func() {
				ui.Text(c, "正在检索智能有声书库...").FontSize(14).TextColor(p.muted)
			})
			return
		}

		// 4. Audiobook Shelf Grid
		cols := max(2, a.columns(c, 260))
		ui.Grid(c.Key("ab-grid")).Columns(cols).GapX(18).GapY(24).Children(func() {
			for _, item := range a.audiobookItems {
				book := item
				a.audiobookCard(c, book)
			}
		})
	})
}

// audiobookCard renders a single audiobook shelf item.
func (a *app) audiobookCard(c *ui.Context, book AudiobookItem) {
	p := a.pal
	card := ui.ButtonBase(c.Key("card-" + book.BookID)).Padding(0, 0, 0, 0).Radius(10).Background(p.card).Border(1, p.hairline).
		FocusRing(false).Role(ui.RoleButton).Label(book.Title)

	card.Children(func() {
		ui.Column(c).Padding(12, 12, 12, 12).Gap(10).Children(func() {
			ui.Row(c).Gap(12).Children(func() {
				// Cover Image (vertical book cover 3:4)
				ui.Box(c).Width(72).Height(96).Radius(6).Background(p.cardShade).
					AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					if book.CoverURL != "" {
						art := a.art.get(book.CoverURL, false)
						if art != nil && art.bmp != nil {
							artImage(c, art.bmp, 6, 1)
						}
					}
				})

				// Right Info
				ui.Column(c).Grow(1).Gap(4).Children(func() {
					ui.Text(c, book.Title).FontSize(14).FontWeight(650).TextColor(p.text).MaxLines(2)
					ui.Text(c, "作者："+book.Author).FontSize(12).TextColor(p.muted).SingleLine()

					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						if book.Score != "" {
							ui.Box(c).Padding(1, 4, 1, 4).Radius(4).Background(ui.RGB(255, 160, 20).Alpha(0.2)).Children(func() {
								ui.Text(c, "★ "+book.Score).FontSize(10.5).FontWeight(700).TextColor(ui.RGB(255, 170, 30))
							})
						}
						ui.Box(c).Padding(1, 4, 1, 4).Radius(4).Background(p.press).Children(func() {
							ui.Text(c, book.Category).FontSize(10.5).TextColor(p.accent)
						})
					})

					if book.ListenCount > 0 {
						ui.Text(c, fmt.Sprintf("🎧 %d 人在听", book.ListenCount)).FontSize(11).TextColor(p.faint)
					}
				})
			})

			// 简介截取
			if book.Abstract != "" {
				ui.Text(c, book.Abstract).FontSize(11.5).TextColor(p.faint).MaxLines(2)
			}
		})
	})

	if card.Clicked() {
		// 记录到阅读/听书资产
		a.recordReadingHistory(book)
		a.toast = fmt.Sprintf("已将《%s》载入当前播放书架", book.Title)
	}
}
