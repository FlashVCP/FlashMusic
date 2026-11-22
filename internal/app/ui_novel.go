package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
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
			a.post(func() { a.novelLoading = false })
			return
		}
		req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")

		resp, err := client.Do(req)
		if err != nil {
			a.post(func() { a.novelLoading = false })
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
			a.post(func() {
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
			a.post(func() { a.novelLoading = false })
		}
	}()
}

func (a *app) openNovelReader(book NovelItem, chIdx int) {
	a.recordReadingHistory(AudiobookItem{
		BookID:   book.BookID,
		Title:    book.Title,
		Author:   book.Author,
		Category: book.Category,
		CoverURL: book.CoverURL,
		Kind:     "novel",
	})
	a.novelActiveBook = &book
	a.novelReaderOpen = true

	go func() {
		client := &http.Client{Timeout: 8 * time.Second}
		// 1. 获取目录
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

		// 2. 获取章节正文与 TTS 听书音频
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
				PlayURL    string   `json:"playUrl"`
				Content    string   `json:"content"`
				Paragraphs []string `json:"paragraphs"`
			} `json:"data"`
		}
		if err := json.NewDecoder(iResp.Body).Decode(&iRes); err != nil {
			return
		}

		paragraphs := iRes.Data.Paragraphs
		if len(paragraphs) == 0 && iRes.Data.Content != "" {
			for _, line := range strings.Split(iRes.Data.Content, "\n") {
				trim := strings.TrimSpace(line)
				if trim != "" {
					paragraphs = append(paragraphs, trim)
				}
			}
		}

		playURL := iRes.Data.PlayURL

		a.post(func() {
			a.novelChapters = chapters
			a.novelActiveChapter = &targetCh
			a.novelParagraphs = paragraphs
			a.novelReaderContent = iRes.Data.Content
			if targetCh.PlayURL == "" && playURL != "" {
				targetCh.PlayURL = playURL
			}
		})
	}()
}

// novelPage renders the modern online novel bookshelf and reader.
func (a *app) novelPage(c *ui.Context) {
	top, bottom := a.insets(c)
	p := a.pal

	// 若进入沉浸式阅读器
	if a.novelReaderOpen && a.novelActiveBook != nil {
		a.novelReaderView(c, top, bottom)
		return
	}

	if a.novelCategory == "" {
		a.novelCategory = "📚 我的书架"
	}

	ui.Scroll(c.Key("novel-page")).TrackScroll(&a.pageScroll).Grow(1).Padding(top+4, pagePad, bottom+48, pagePad).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		// 1. Header (紧凑贴顶，消灭空白)
		ui.Row(c.Key("novel-header")).AlignItems(ui.Center).Gap(12).Margin(0, 0, 12, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Icon(c, iconBookOpen).Size(20, 20).TextColor(navColorNovel)
				ui.Text(c, "随心小说").FontSize(18).FontWeight(750).TextColor(p.text)
			})

			ui.Box(c).Padding(2, 8, 2, 8).Radius(6).Background(navColorNovel.Alpha(0.12)).
				Border(1, navColorNovel.Alpha(0.25)).Children(func() {
				ui.Text(c, "📖 沉浸阅读 · 随心听书 · 追更书架").FontSize(11).FontWeight(600).TextColor(navColorNovel)
			})

			ui.Spacer(c)

			// 搜索框
			searchBox := ui.Row(c.Key("novel-search")).Height(30).PaddingX(12).Gap(8).Radius(15).
				AlignItems(ui.Center).Width(220).Background(p.card).Border(1, p.hairline)
			searchBox.Children(func() {
				ui.Icon(c, iconSearch).Size(13, 13).TextColor(p.faint)
				ui.TextInput(c.Key("novel-query-in"), &a.novelQuery).Placeholder("搜索小说、作者...").FontSize(12).Grow(1)
				if a.novelQuery != "" {
					if iconButton(c.Key("clear-novel-q"), iconX, 11, p.muted, "清除").Size(16, 16).Clicked() {
						a.novelQuery = ""
					}
				}
			})
		})

		// 2. Categories (第1项固定为显性的【📚 我的书架】)
		shelfCount := 0
		for _, b := range a.bookshelfItems {
			if b.Type == "novel" {
				shelfCount++
			}
		}
		shelfLabel := fmt.Sprintf("📚 我的书架 (%d)", shelfCount)

		cats := []string{shelfLabel, "全部", "东方仙侠", "玄幻脑洞", "都市日常", "悬疑脑洞", "科幻末世", "传统玄幻"}
		ui.ScrollHorizontal(c.Key("novel-cats-scroll")).Height(34).Margin(0, 0, 14, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				for _, cat := range cats {
					name := cat
					active := a.novelCategory == name || (strings.HasPrefix(name, "📚 我的书架") && strings.HasPrefix(a.novelCategory, "📚 我的书架"))
					btn := pillButton(c.Key("novel-cat-"+name), nil, name, p.hover, p.text)
					if active {
						btn.Background(navColorNovel).TextColor(p.onAccent).Border(1, navColorNovel)
					} else {
						btn.Background(p.card).TextColor(p.muted).Border(1, p.hairline)
					}
					if btn.Clicked() {
						a.novelCategory = name
						if !strings.HasPrefix(name, "📚 我的书架") {
							a.loadNovel()
						}
					}
				}
			})
		})

		// 3. Bookshelf View or Mall View
		isShelfMode := strings.HasPrefix(a.novelCategory, "📚 我的书架")
		if isShelfMode {
			var myNovels []BookshelfItem
			for _, b := range a.bookshelfItems {
				if b.Type == "novel" {
					myNovels = append(myNovels, b)
				}
			}
			if len(myNovels) == 0 {
				ui.Column(c).Fill().Center().Padding(60, 0, 60, 0).Gap(12).Children(func() {
					ui.Icon(c, iconBookOpen).Size(48, 48).TextColor(p.faint)
					ui.Text(c, "书架还是空的").FontSize(15).FontWeight(600).TextColor(p.muted)
					ui.Text(c, "在上方分类中挑选小说，点击卡片阅读或点右上角书签即可加入追更书架").FontSize(12.5).TextColor(p.faint)
				})
			} else {
				cols := max(2, a.columns(c, 290))
				ui.Grid(c.Key("shelf-novel-grid")).Columns(cols).GapX(18).GapY(20).Children(func() {
					for _, item := range myNovels {
						book := item
						a.novelShelfCard(c, book)
					}
				})
			}
			return
		}

		// 4. Loading
		if a.novelLoading && len(a.novelItems) == 0 {
			ui.Column(c).Fill().Center().Padding(60, 0, 60, 0).Gap(12).Children(func() {
				ui.Text(c, "正在同步随心小说书城...").FontSize(14).TextColor(p.muted)
			})
			return
		}

		// 5. Mall Bookshelf Grid
		cols := max(2, a.columns(c, 290))
		ui.Grid(c.Key("novel-grid")).Columns(cols).GapX(18).GapY(20).Children(func() {
			for _, item := range a.novelItems {
				book := item
				a.novelCard(c, book)
			}
		})
	})
}

// novelShelfCard renders an item in user's personal bookshelf.
func (a *app) novelShelfCard(c *ui.Context, book BookshelfItem) {
	p := a.pal
	card := ui.ButtonBase(c.Key("shelf-card-" + book.BookID)).Padding(0, 0, 0, 0).Radius(10).Background(p.card).Border(1, p.hairline).
		FocusRing(false).Role(ui.RoleButton).Label(book.Title)

	card.Children(func() {
		ui.Column(c).Padding(12, 12, 12, 12).Gap(10).Children(func() {
			ui.Row(c).Gap(14).Children(func() {
				// Cover (3:4 ratio, 92x122)
				ui.Box(c).Width(92).Height(122).Radius(6).Background(p.cardShade).
					AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					if book.CoverURL != "" {
						art := a.art.get(book.CoverURL, false)
						if art != nil && art.bmp != nil {
							artImage(c, art.bmp, 6, 1)
						}
					}
					// 书签微标
					ui.Box(c).Absolute().Top(6).Right(6).Padding(2, 5, 2, 5).Radius(4).
						Background(navColorNovel).Children(func() {
						ui.Text(c, "在书架").FontSize(9).FontWeight(700).TextColor(p.onAccent)
					})
				})

				// Right Info
				ui.Column(c).Grow(1).Gap(6).Children(func() {
					ui.Text(c, book.Title).FontSize(14.5).FontWeight(700).TextColor(p.text).MaxLines(1)
					ui.Text(c, "作者："+book.Author).FontSize(12).TextColor(p.muted).SingleLine()

					// 上次阅读进度
					progText := "未读"
					if book.LastChapter != "" {
						progText = "已读至 " + book.LastChapter
					}
					ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(navColorNovel.Alpha(0.12)).Children(func() {
						ui.Text(c, progText).FontSize(11).FontWeight(600).TextColor(navColorNovel).MaxLines(1)
					})

					ui.Spacer(c)

					// 续读按钮
					readBtn := ui.ButtonBase(c.Key("continue-read-" + book.BookID)).Height(28).PaddingX(12).Radius(14).
						Background(navColorNovel).AlignItems(ui.Center).Justify(ui.Center).FocusRing(false)
					readBtn.Children(func() {
						ui.Text(c, "📖 继续阅读").FontSize(11.5).FontWeight(600).TextColor(p.onAccent)
					})
					if readBtn.Clicked() {
						item := NovelItem{BookID: book.BookID, Title: book.Title, Author: book.Author, CoverURL: book.CoverURL, Category: book.Category}
						a.openNovelReader(item, book.LastIndex)
					}
				})
			})
		})
	})

	if card.Clicked() {
		item := NovelItem{BookID: book.BookID, Title: book.Title, Author: book.Author, CoverURL: book.CoverURL, Category: book.Category}
		a.openNovelReader(item, book.LastIndex)
	}
}

// novelReaderView renders the distraction-free immersive novel reader.
func (a *app) novelReaderView(c *ui.Context, top, bottom float32) {
	p := a.pal
	book := a.novelActiveBook

	// 记录阅读进度到书架
	if a.novelActiveChapter != nil {
		a.updateBookshelfRecord(BookshelfItem{
			BookID:      book.BookID,
			Title:       book.Title,
			Author:      book.Author,
			CoverURL:    book.CoverURL,
			Category:    book.Category,
			Type:        "novel",
			LastChapter: a.novelActiveChapter.Title,
			LastIndex:   a.currentChapterIdx,
			LastTime:    time.Now(),
		})
	}

	titleTop := topBar(c)

	ui.Column(c).Fill().Children(func() {
		// 顶部导航栏 (向下避让标题栏 titleTop，彻底解决顶到顶了)
		ui.Row(c.Key("reader-toolbar")).Height(48).Margin(titleTop, 0, 0, 0).PaddingX(20).
			Background(p.card).Border(1, p.hairline).AlignItems(ui.Center).Gap(14).Children(func() {
			backBtn := pillButton(c.Key("back-to-shelf"), iconBack, "返回书架", p.hover, p.text).FocusRing(false)
			if backBtn.Clicked() {
				a.novelReaderOpen = false
			}

			ui.Text(c, "《"+book.Title+"》").FontSize(14.5).FontWeight(700).TextColor(p.text)
			if a.novelActiveChapter != nil {
				ui.Text(c, "•  "+a.novelActiveChapter.Title).FontSize(13).FontWeight(600).TextColor(navColorNovel)
			}

			ui.Spacer(c)

			// 字号调节 A- / A+
			if a.novelFontSize <= 0 {
				a.novelFontSize = 16
			}
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				btnDec := ui.ButtonBase(c.Key("font-dec")).Height(28).PaddingX(8).Radius(6).
					Background(p.cardShade).Border(1, p.hairline).AlignItems(ui.Center).Justify(ui.Center).FocusRing(false)
				btnDec.Children(func() {
					ui.Text(c, "A-").FontSize(11).FontWeight(700).TextColor(p.text)
				})
				if btnDec.Clicked() && a.novelFontSize > 13 {
					a.novelFontSize--
				}

				ui.Text(c, fmt.Sprintf("%d", int(a.novelFontSize))).FontSize(12).FontWeight(600).TextColor(p.muted).Width(24).Center()

				btnInc := ui.ButtonBase(c.Key("font-inc")).Height(28).PaddingX(8).Radius(6).
					Background(p.cardShade).Border(1, p.hairline).AlignItems(ui.Center).Justify(ui.Center).FocusRing(false)
				btnInc.Children(func() {
					ui.Text(c, "A+").FontSize(12).FontWeight(700).TextColor(p.text)
				})
				if btnInc.Clicked() && a.novelFontSize < 24 {
					a.novelFontSize++
				}
			})

			// 护眼羊皮纸 / 暗夜模式切换
			themeBtn := ui.ButtonBase(c.Key("theme-toggle")).Height(28).PaddingX(10).Radius(6).
				Background(p.cardShade).Border(1, p.hairline).AlignItems(ui.Center).Gap(6).FocusRing(false)
			themeLabel := "📜 护眼羊皮纸"
			if a.novelParchmentTheme {
				themeLabel = "🌙 沉浸暗夜"
			}
			themeBtn.Children(func() {
				ui.Text(c, themeLabel).FontSize(11.5).FontWeight(600).TextColor(p.text)
			})
			if themeBtn.Clicked() {
				a.novelParchmentTheme = !a.novelParchmentTheme
			}

			// 核心操作：【🎧 AI 听书 / 立即朗读】按钮
			listenBtn := pillButton(c.Key("reader-listen-btn"), iconHeadset, "🎧 AI 听书 · 立即朗读", navColorAudio, p.onAccent).FocusRing(false)
			if listenBtn.Clicked() {
				if a.novelActiveChapter != nil && a.novelActiveChapter.PlayURL != "" {
					h := int64(0)
					for _, r := range a.novelActiveChapter.ItemID {
						h = h*31 + int64(r)
					}
					if h > 0 {
						h = -h
					}
					track := netease.Track{
						ID:              h,
						Name:            a.novelActiveChapter.Title,
						Artists:         []netease.Artist{{Name: book.Author + " (原著)"}},
						Album:           netease.Album{Name: "《" + book.Title + "》", PicURL: book.CoverURL},
						Duration:        300000,
						DirectStreamURL: a.novelActiveChapter.PlayURL,
					}
					a.pl.PlaySingle(track)
					a.toast = fmt.Sprintf("正在 AI 朗读《%s》%s", book.Title, a.novelActiveChapter.Title)
				} else {
					a.toast = "该章节正在生成 AI 朗读音源，请稍候"
				}
			}
		})

		// 决定阅读器配色
		cardBg := p.card
		textColor := p.text
		borderColor := p.hairline
		if a.novelParchmentTheme {
			cardBg = ui.RGB(246, 241, 230)
			textColor = ui.RGB(54, 43, 37)
			borderColor = ui.RGB(226, 216, 200)
		}

		// 正文阅读流 (居中最大宽度 780px，经典羊皮纸护眼风格)
		ui.Scroll(c.Key("novel-content-scroll")).Grow(1).Padding(24, pagePad, bottom+48, pagePad).Children(func() {
			ui.Column(c).Fill().AlignItems(ui.Center).Children(func() {
				ui.Box(c).Width(760).Padding(32, 40, 48, 40).Radius(12).Background(cardBg).Border(1, borderColor).Children(func() {
					ui.Column(c).Fill().Gap(18).Children(func() {
						// 章节标题
						chTitle := "正文加载中..."
						if a.novelActiveChapter != nil {
							chTitle = a.novelActiveChapter.Title
						}
						ui.Text(c, chTitle).FontSize(22).FontWeight(800).TextColor(textColor).Margin(0, 0, 12, 0)

						if len(a.novelParagraphs) == 0 {
							ui.Column(c).Fill().Center().Padding(60, 0, 60, 0).Gap(12).Children(func() {
								ui.Text(c, "正在同步云端小说章节正文...").FontSize(14).TextColor(p.muted)
							})
						} else {
							for idx, para := range a.novelParagraphs {
								text := "　　" + para
								ui.Text(c.Key(fmt.Sprintf("para-%d", idx)), text).
									FontSize(a.novelFontSize).FontWeight(400).TextColor(textColor.Alpha(0.92)).LineHeight(1.8)
							}
						}

						// 底部翻页栏
						ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Margin(36, 0, 0, 0).Padding(20, 0, 0, 0).
							Border(1, p.hairline).Children(func() {
							btnPrev := pillButton(c.Key("ch-prev"), iconBack, "上一章", p.cardShade, p.text).FocusRing(false)
							if btnPrev.Clicked() {
								if len(a.novelChapters) > 0 && a.novelActiveChapter != nil {
									for i, ch := range a.novelChapters {
										if ch.ItemID == a.novelActiveChapter.ItemID && i > 0 {
											a.openNovelReader(*a.novelActiveBook, i-1)
											break
										}
									}
								}
							}

							ui.Text(c, "本章完").FontSize(13).FontWeight(600).TextColor(p.faint)

							btnNext := pillButton(c.Key("ch-next"), iconForward, "下一章", navColorNovel, p.onAccent).FocusRing(false)
							if btnNext.Clicked() {
								if len(a.novelChapters) > 0 && a.novelActiveChapter != nil {
									for i, ch := range a.novelChapters {
										if ch.ItemID == a.novelActiveChapter.ItemID && i+1 < len(a.novelChapters) {
											a.openNovelReader(*a.novelActiveBook, i+1)
											break
										}
									}
								}
							}
						})
					})
				})
			})
		})
	})
}

// novelCard renders an ebook novel card with upgraded cover and bookshelf action.
func (a *app) novelCard(c *ui.Context, book NovelItem) {
	p := a.pal
	isFav := a.isBookshelfFavorite(book.BookID)
	lastCh, lastIdx, hasProg := a.getBookshelfProgress(book.BookID)

	card := ui.ButtonBase(c.Key("card-" + book.BookID)).Padding(0, 0, 0, 0).Radius(10).Background(p.card).Border(1, p.hairline).
		FocusRing(false).Role(ui.RoleButton).Label(book.Title)

	card.Children(func() {
		ui.Column(c).Padding(12, 12, 12, 12).Gap(10).Children(func() {
			ui.Row(c).Gap(14).Children(func() {
				// Cover (3:4 ratio, 92x122)
				ui.Box(c).Width(92).Height(122).Radius(6).Background(p.cardShade).
					AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					if book.CoverURL != "" {
						art := a.art.get(book.CoverURL, false)
						if art != nil && art.bmp != nil {
							artImage(c, art.bmp, 6, 1)
						}
					}
					// 追更书架微标 / 加入书架按钮
					favBg := ui.RGB(0, 0, 0).Alpha(0.65)
					favText := "+ 书架"
					favCol := ui.RGB(255, 255, 255)
					if isFav {
						favBg = navColorNovel
						favText = "已入架"
						favCol = p.onAccent
					}
					favBtn := ui.ButtonBase(c.Key("fav-btn-" + book.BookID)).Absolute().Top(6).Right(6).
						Padding(2, 6, 2, 6).Radius(4).Background(favBg).FocusRing(false)
					favBtn.Children(func() {
						ui.Text(c, favText).FontSize(9).FontWeight(700).TextColor(favCol)
					})
					if favBtn.Clicked() {
						item := BookshelfItem{
							BookID:   book.BookID,
							Title:    book.Title,
							Author:   book.Author,
							CoverURL: book.CoverURL,
							Category: book.Category,
							Type:     "novel",
						}
						added := a.toggleBookshelfFavorite(item)
						if added {
							a.toast = "已加入追更书架"
						} else {
							a.toast = "已从书架移除"
						}
					}
				})

				// Right Info
				ui.Column(c).Grow(1).Gap(4).Children(func() {
					ui.Text(c, book.Title).FontSize(14).FontWeight(700).TextColor(p.text).MaxLines(1)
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

					// 上次阅读进度
					if hasProg {
						ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(navColorNovel.Alpha(0.12)).Children(func() {
							ui.Text(c, "上次读至 "+lastCh).FontSize(10.5).FontWeight(600).TextColor(navColorNovel).MaxLines(1)
						})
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
		startIdx := 0
		if hasProg {
			startIdx = lastIdx
		}
		a.openNovelReader(book, startIdx)
	}
}
