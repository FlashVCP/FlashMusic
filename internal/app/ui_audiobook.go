package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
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
			a.post(func() { a.audiobookLoading = false })
			return
		}
		req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")

		resp, err := client.Do(req)
		if err != nil {
			a.post(func() { a.audiobookLoading = false })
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
			a.post(func() {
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
			a.post(func() { a.audiobookLoading = false })
		}
	}()
}

func (a *app) playAudiobook(book AudiobookItem, chIdx int) {
	a.recordReadingHistory(book)
	a.audiobookActiveBook = &book
	a.audiobookDrawerOpen = true
	a.currentChapterIdx = chIdx

	go func() {
		client := &http.Client{Timeout: 8 * time.Second}
		// 1. 获取章节目录
		chaptersURL := fmt.Sprintf("https://open.flashvcp.org/api/v1/station/audiobooks/%s/chapters", book.BookID)
		req, _ := http.NewRequest("GET", chaptersURL, nil)
		req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")
		resp, err := client.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()

		var cRes struct {
			Code int `json:"code"`
			Data struct {
				Chapters []AudiobookChapter `json:"chapters"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&cRes); err != nil || len(cRes.Data.Chapters) == 0 {
			return
		}

		chapters := cRes.Data.Chapters
		if chIdx < 0 || chIdx >= len(chapters) {
			chIdx = 0
		}
		targetCh := chapters[chIdx]

		// 2. 请求当前章节播放意图 play-intent
		intentURL := fmt.Sprintf("https://open.flashvcp.org/api/v1/station/audiobooks/%s/chapters/%s/play-intent", book.BookID, targetCh.ItemID)
		iReq, _ := http.NewRequest("POST", intentURL, nil)
		iReq.Header.Set("Content-Type", "application/json")
		iReq.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")
		iResp, iErr := client.Do(iReq)
		if iErr != nil {
			return
		}
		defer iResp.Body.Close()

		var iRes struct {
			Code int `json:"code"`
			Data struct {
				PlayURL string `json:"playUrl"`
			} `json:"data"`
		}
		if err := json.NewDecoder(iResp.Body).Decode(&iRes); err != nil || iRes.Data.PlayURL == "" {
			return
		}

		playURL := iRes.Data.PlayURL

		a.post(func() {
			a.audiobookChapters = chapters
			a.audiobookActiveChapter = &targetCh
			a.currentChapterIdx = chIdx
			a.audiobookSegmentIdx = chIdx / 50

			// 构造虚拟曲目并直接起播！
			h := int64(0)
			for _, r := range targetCh.ItemID {
				h = h*31 + int64(r)
			}
			if h > 0 {
				h = -h
			}

			track := netease.Track{
				ID:              h,
				Name:            targetCh.Title,
				Artists:         []netease.Artist{{Name: book.Author + " (演播)"}},
				Album:           netease.Album{Name: "《" + book.Title + "》", PicURL: book.CoverURL},
				Duration:        300000,
				DirectStreamURL: playURL,
			}
			a.pl.PlaySingle(track)
			a.toast = fmt.Sprintf("正在播放《%s》%s", book.Title, targetCh.Title)
		})
	}()
}

// audiobookPage renders the intelligent audiobook library.
func (a *app) audiobookPage(c *ui.Context) {
	top, bottom := a.insets(c)
	p := a.pal

	if a.audiobookCategory == "" {
		a.audiobookCategory = "全部"
	}

	ui.Row(c.Key("ab-layout")).Fill().Children(func() {
		// 左侧主内容区
		ui.Scroll(c.Key("audiobook-page")).TrackScroll(&a.pageScroll).Grow(1).Padding(top+pageGap, pagePad, bottom+48, pagePad).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
			a.startMark(c)
			defer a.endMark(c)

			// 1. Sleek Header
			ui.Row(c.Key("ab-header")).AlignItems(ui.Center).Gap(14).Margin(0, 0, 16, 0).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, iconHeadset).Size(22, 22).TextColor(navColorAudio)
					ui.Text(c, "智能听书").FontSize(20).FontWeight(700).TextColor(p.text)
				})

				ui.Box(c).Padding(3, 8, 3, 8).Radius(6).Background(navColorAudio.Alpha(0.12)).
					Border(1, navColorAudio.Alpha(0.25)).Children(func() {
					ui.Text(c, "📻 点击卡片立即起播 · 选集演播 · 智能书架").FontSize(11).FontWeight(600).TextColor(navColorAudio)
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

			// 2. Categories
			cats := []string{"全部", "玄幻修真", "都市日常", "悬疑脑洞", "豪门言情", "东方仙侠", "科幻末世"}
			ui.Row(c.Key("ab-cats")).AlignItems(ui.Center).Gap(8).Margin(0, 0, 20, 0).Children(func() {
				for _, cat := range cats {
					name := cat
					active := a.audiobookCategory == name
					btn := pillButton(c.Key("ab-cat-"+name), nil, name, p.hover, p.text)
					if active {
						btn.Background(navColorAudio).TextColor(p.onAccent).Border(1, navColorAudio)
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

		// 右侧选集演播抽屉 (宽度 330px)
		if a.audiobookDrawerOpen && a.audiobookActiveBook != nil {
			a.audiobookDrawer(c, top, bottom)
		}
	})
}

// audiobookDrawer renders the right-hand chapter selector drawer.
func (a *app) audiobookDrawer(c *ui.Context, top, bottom float32) {
	p := a.pal
	book := a.audiobookActiveBook

	ui.Box(c.Key("ab-drawer")).Width(330).Background(p.card).Border(1, p.hairline).Children(func() {
		ui.Column(c).Fill().Padding(top+14, 16, bottom+48, 16).Gap(12).Children(func() {
			// 抽屉头部
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Icon(c, iconHeadset).Size(16, 16).TextColor(navColorAudio)
					ui.Text(c, "正在演播").FontSize(14.5).FontWeight(700).TextColor(p.text)
				})
				closeBtn := iconButton(c.Key("close-ab-drawer"), iconX, 14, p.muted, "关闭选集")
				if closeBtn.Clicked() {
					a.audiobookDrawerOpen = false
				}
			})

			// 书籍概览卡片
			ui.Row(c).Padding(10, 10, 10, 10).Radius(8).Background(p.cardShade).Gap(12).Children(func() {
				if book.CoverURL != "" {
					ui.Box(c).Width(48).Height(64).Radius(5).Background(p.press).Children(func() {
						art := a.art.get(book.CoverURL, false)
						if art != nil && art.bmp != nil {
							artImage(c, art.bmp, 5, 1)
						}
					})
				}
				ui.Column(c).Grow(1).Justify(ui.Center).Gap(3).Children(func() {
					ui.Text(c, book.Title).FontSize(13.5).FontWeight(700).TextColor(p.text).MaxLines(1)
					ui.Text(c, "演播："+book.Author).FontSize(12).TextColor(p.muted).MaxLines(1)
					ui.Text(c, fmt.Sprintf("共 %d 回 · 连载中", max(len(a.audiobookChapters), 100))).FontSize(11).TextColor(p.faint)
				})
			})

			// 选集表头与快速分段
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Margin(4, 0, 4, 0).Children(func() {
				ui.Text(c, fmt.Sprintf("章节选集 (%d)", len(a.audiobookChapters))).FontSize(13).FontWeight(650).TextColor(p.text)
				ui.Text(c, "点击即刻换集").FontSize(11).TextColor(p.faint)
			})

			// 超长章节快速分段选择器 (1-50集, 51-100集...)
			if len(a.audiobookChapters) > 50 {
				segCount := (len(a.audiobookChapters) + 49) / 50
				ui.ScrollHorizontal(c.Key("ab-seg-scroll")).Height(32).Margin(0, 0, 4, 0).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						for s := 0; s < segCount; s++ {
							segIdx := s
							startNum := segIdx*50 + 1
							endNum := min((segIdx+1)*50, len(a.audiobookChapters))
							label := fmt.Sprintf("%d-%d集", startNum, endNum)
							active := a.audiobookSegmentIdx == segIdx

							btn := ui.ButtonBase(c.Key(fmt.Sprintf("seg-btn-%d", segIdx))).Height(26).PaddingX(8).
								Radius(13).FocusRing(false).AlignItems(ui.Center).Justify(ui.Center)
							bg := p.cardShade
							borderCol := p.hairline
							textCol := p.muted
							if active {
								bg = navColorAudio.Alpha(0.15)
								borderCol = navColorAudio
								textCol = navColorAudio
							} else if btn.Hovered() {
								bg = p.hover
							}
							btn.Background(bg).Border(1, borderCol)
							btn.Children(func() {
								ui.Text(c, label).FontSize(11).FontWeight(600).TextColor(textCol)
							})
							if btn.Clicked() {
								a.audiobookSegmentIdx = segIdx
							}
						}
					})
				})
			}

			// 章节列表
			if len(a.audiobookChapters) == 0 {
				ui.Column(c).Fill().Center().Gap(8).Children(func() {
					ui.Text(c, "正在加载章节目录...").FontSize(12.5).TextColor(p.muted)
				})
			} else {
				startIdx := a.audiobookSegmentIdx * 50
				if startIdx >= len(a.audiobookChapters) {
					startIdx = 0
				}
				endIdx := min(startIdx+50, len(a.audiobookChapters))
				curSlice := a.audiobookChapters[startIdx:endIdx]

				ui.Scroll(c.Key(fmt.Sprintf("ab-ch-scroll-%d", a.audiobookSegmentIdx))).Grow(1).Gap(4).Children(func() {
					for idx, ch := range curSlice {
						chIndex := startIdx + idx
						chapter := ch
						isCurrent := a.currentChapterIdx == chIndex

						btn := ui.ButtonBase(c.Key(fmt.Sprintf("ch-btn-%d", chIndex))).Height(36).PaddingX(10).
							Radius(6).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false)

						chBg := ui.Transparent
						chTextCol := p.text
						if isCurrent {
							chBg = navColorAudio.Alpha(0.12)
							chTextCol = navColorAudio
						} else if btn.Hovered() {
							chBg = p.hover
						}
						btn.Background(chBg)

						btn.Children(func() {
							if isCurrent {
								ui.Icon(c, iconPlay).Size(12, 12).TextColor(navColorAudio)
								ui.Box(c).Width(6)
							}
							ui.Text(c, chapter.Title).FontSize(12.5).FontWeight(500).TextColor(chTextCol).MaxLines(1).Grow(1)
						})

						if btn.Clicked() {
							a.playAudiobook(*a.audiobookActiveBook, chIndex)
						}
					}
				})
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
		a.playAudiobook(book, 0)
	}
}
