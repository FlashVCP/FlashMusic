package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/egoist/mygo/ui"
)

// loadNovel fetches novel listings from the backend.
func (a *app) loadNovel() {
	a.novelLoading = true
	board := "recommend"
	cat := a.novelCategory

	go func() {
		client := &http.Client{Timeout: 8 * time.Second}
		apiURL := fmt.Sprintf("https://open.flashvcp.org/api/v1/station/audiobooks?kind=novel&offset=0&limit=24&board=%s", url.QueryEscape(board))
		req, err := http.NewRequest("GET", apiURL, nil)
		if err != nil {
			a.postUI(func() { a.novelLoading = false })
			return
		}
		req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")

		resp, err := client.Do(req)
		if err != nil {
			a.postUI(func() { a.novelLoading = false })
			return
		}
		defer resp.Body.Close()

		var result struct {
			Code int `json:"code"`
			Data struct {
				Items []NovelItem `json:"items"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err == nil && len(result.Data.Items) > 0 {
			a.postUI(func() {
				if cat != "" && cat != "全部" {
					var filtered []NovelItem
					for _, it := range result.Data.Items {
						if it.Category == cat {
							filtered = append(filtered, it)
						}
					}
					if len(filtered) > 0 {
						a.novelItems = filtered
					} else {
						a.novelItems = result.Data.Items
					}
				} else {
					a.novelItems = result.Data.Items
				}
				a.novelLoading = false
			})
		} else {
			a.postUI(func() { a.novelLoading = false })
		}
	}()
}

// novelPage renders the modern online novel bookshelf and reader.
func (a *app) novelPage(c *ui.Context) {
	top, bottom := a.insets(c)
	p := a.pal

	if a.novelCategory == "" {
		a.novelCategory = "全部"
	}

	ui.Scroll(c.Key("novel-page")).TrackScroll(&a.pageScroll).Grow(1).Padding(top+pageGap, pagePad, bottom+48, pagePad).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		// 1. Header
		ui.Row(c.Key("novel-header")).AlignItems(ui.Center).Gap(14).Margin(0, 0, 16, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Icon(c, iconBookOpen).Size(22, 22).TextColor(p.accent)
				ui.Text(c, "随心小说").FontSize(20).FontWeight(700).TextColor(p.text)
			})

			ui.Box(c).Padding(3, 8, 3, 8).Radius(6).Background(p.accent.Alpha(0.12)).
				Border(1, p.accent.Alpha(0.25)).Children(func() {
				ui.Text(c, "📖 网文电子书 · 追更书架 · 最近阅读").FontSize(11).FontWeight(600).TextColor(p.accent)
			})

			ui.Spacer(c)

			// 搜索框
			searchBox := ui.Row(c.Key("novel-search")).Height(32).PaddingX(12).Gap(8).Radius(16).
				AlignItems(ui.Center).Width(240).Background(p.card).Border(1, p.hairline)
			searchBox.Children(func() {
				ui.Icon(c, iconSearch).Size(14, 14).TextColor(p.faint)
				ui.TextInput(c.Key("novel-query-in"), &a.novelQuery).Placeholder("搜索小说、作者...").FontSize(12.5).Grow(1)
				if a.novelQuery != "" {
					if iconButton(c.Key("clear-novel-q"), iconX, 12, p.muted, "清除").Size(16, 16).Clicked() {
						a.novelQuery = ""
					}
				}
			})
		})

		// 2. Categories
		cats := []string{"全部", "东方仙侠", "玄幻脑洞", "都市日常", "悬疑脑洞", "科幻末世", "传统玄幻"}
		ui.Row(c.Key("novel-cats")).AlignItems(ui.Center).Gap(8).Margin(0, 0, 20, 0).Children(func() {
			for _, cat := range cats {
				name := cat
				active := a.novelCategory == name
				btn := pillButton(c.Key("novel-cat-"+name), nil, name, p.hover, p.text)
				if active {
					btn.Background(p.accent).TextColor(p.onAccent).Border(1, p.accent)
				} else {
					btn.Background(p.card).TextColor(p.muted).Border(1, p.hairline)
				}
				if btn.Clicked() {
					a.novelCategory = name
					a.loadNovel()
				}
			}
		})

		// 3. Loading
		if a.novelLoading && len(a.novelItems) == 0 {
			ui.Column(c).Fill().Center().Padding(60, 0, 60, 0).Gap(12).Children(func() {
				ui.Text(c, "正在同步随心小说书城...").FontSize(14).TextColor(p.muted)
			})
			return
		}

		// 4. Bookshelf Grid
		cols := max(2, a.columns(c, 260))
		ui.Grid(c.Key("novel-grid")).Columns(cols).GapX(18).GapY(24).Children(func() {
			for _, item := range a.novelItems {
				book := item
				a.novelCard(c, book)
			}
		})
	})
}

// novelCard renders an ebook novel card.
func (a *app) novelCard(c *ui.Context, book NovelItem) {
	p := a.pal
	card := ui.ButtonBase(c.Key("card-" + book.BookID)).Padding(0, 0, 0, 0).Radius(10).Background(p.card).Border(1, p.hairline).
		FocusRing(false).Role(ui.RoleButton).Label(book.Title)

	card.Children(func() {
		ui.Column(c).Padding(12, 12, 12, 12).Gap(10).Children(func() {
			ui.Row(c).Gap(12).Children(func() {
				// Cover (3:4 ratio)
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
						statusText := "连载中"
						if book.IsFinished {
							statusText = "已完结"
						}
						ui.Box(c).Padding(1, 4, 1, 4).Radius(4).Background(p.press).Children(func() {
							ui.Text(c, statusText).FontSize(10.5).TextColor(p.accent)
						})
						ui.Box(c).Padding(1, 4, 1, 4).Radius(4).Background(p.press).Children(func() {
							ui.Text(c, book.Category).FontSize(10.5).TextColor(p.accent)
						})
					})

					if book.WordCount > 0 {
						ui.Text(c, fmt.Sprintf("📝 %d 万字", book.WordCount/10000)).FontSize(11).TextColor(p.faint)
					}
				})
			})

			// 摘要
			if book.Abstract != "" {
				ui.Text(c, book.Abstract).FontSize(11.5).TextColor(p.faint).MaxLines(2)
			}
		})
	})

	if card.Clicked() {
		// 转换并记录至资产
		a.recordReadingHistory(AudiobookItem{
			BookID:   book.BookID,
			Title:    book.Title,
			Author:   book.Author,
			Category: book.Category,
			CoverURL: book.CoverURL,
			Kind:     "novel",
		})
		a.toast = fmt.Sprintf("已将《%s》加入您的追更书架", book.Title)
	}
}
