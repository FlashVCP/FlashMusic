package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/vcp"
)

type audiobookRankBoardItem struct {
	ID    string
	Label string
}

func rankBoardsForAudiobook() []audiobookRankBoardItem {
	return []audiobookRankBoardItem{
		{"hot", "🔥 全网热播榜"},
		{"top_rated", "🏆 9.5+高分口碑榜"},
		{"finished", "⚡ 完结畅读榜"},
		{"master", "🎙️ 名家演播榜"},
	}
}

func subTagsForAudiobook(category string) []string {
	switch category {
	case "玄幻修真":
		return []string{"全部", "系统流", "仙侠修真", "异界穿越", "无敌宗门", "逆天吞噬", "神魔争霸"}
	case "都市日常":
		return []string{"全部", "赘婿战神", "神医下山", "都市打脸", "神豪首富", "鉴宝风云", "透视保镖"}
	case "悬疑脑洞":
		return []string{"全部", "盗墓探险", "民间异事", "法医密室", "灵异复苏", "刑侦破案", "无限惊悚"}
	case "豪门言情":
		return []string{"全部", "甜宠爽文", "豪门婚恋", "穿越嫡女", "重返青葱", "双向奔赴", "萌宝助攻"}
	case "东方仙侠":
		return []string{"全部", "剑道无敌", "长生久视", "洪荒封神", "凡人逆袭", "上古神话", "掌门宗师"}
	case "科幻末世":
		return []string{"全部", "末日天灾", "星际文明", "赛博朋克", "机甲星海", "时空穿梭", "全球进化"}
	default:
		return []string{"全部", "热播推荐", "高分精选", "百万完结", "系统爽文", "悬疑惊悚", "历史架空", "名著传记"}
	}
}

// loadAudiobook fetches audiobook listings from the unified Station Audiobook Gateway.
func (a *app) loadAudiobook() {
	a.audiobookOffset = 0
	a.loadAudiobookPage(false)
}

func (a *app) loadAudiobookMore() {
	if a.audiobookLoading {
		return
	}
	a.audiobookOffset += 48
	a.loadAudiobookPage(true)
}

func (a *app) loadAudiobookPage(isAppend bool) {
	cat := a.audiobookCategory
	subTag := a.audiobookSubTag
	rankBoard := a.audiobookRankBoard
	if rankBoard == "" {
		rankBoard = "hot"
	}
	query := a.audiobookQuery
	offset := a.audiobookOffset

	db := GetLocalMediaDB()

	// 首页优先从本地嵌入式 SQLite 数据库瞬间取出已有数据 (0ms 秒开)
	if !isAppend {
		cached := db.QueryAudiobooks(cat, subTag, rankBoard, query, 48)
		if len(cached) > 0 {
			a.audiobookItems = cached
			a.audiobookLoading = false
			a.audiobookHasMore = true
			a.redraw()
		} else {
			a.audiobookLoading = true
		}
	} else {
		a.audiobookLoading = true
		a.redraw()
	}

	board := "recommend"
	switch rankBoard {
	case "top_rated":
		board = "high_score"
	case "finished":
		board = "finished"
	case "master":
		board = "reputation"
	}

	searchCat := cat
	if subTag != "" && subTag != "全部" {
		searchCat = subTag
	}

	// 后台发起分页加载
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		items, hasMore, err := vcp.FetchAudiobookFeed(ctx, "listen", board, offset, 48, query, searchCat)
		if err != nil {
			a.post(func() {
				a.audiobookLoading = false
				a.redraw()
			})
			return
		}

		var converted []AudiobookItem
		for _, it := range items {
			converted = append(converted, AudiobookItem{
				BookID:      it.BookID,
				Title:       it.Title,
				Author:      it.Author,
				Category:    it.Category,
				Score:       it.Score,
				Abstract:    it.Abstract,
				CoverURL:    it.CoverURL,
				ReadCount:   it.ReadCount,
				ListenCount: it.ListenCount,
				WordCount:   it.WordCount,
				IsFinished:  it.IsFinished,
				Tags:        it.Tags,
				Kind:        it.Kind,
			})
		}

		// 异步增量写入本地 SQLite 数据库
		_ = db.SaveAudiobooksBatch(converted)

		a.post(func() {
			if isAppend {
				// 追加翻页
				a.audiobookItems = append(a.audiobookItems, converted...)
			} else {
				a.audiobookItems = converted
			}
			a.audiobookHasMore = hasMore && len(converted) > 0
			a.audiobookLoading = false
			a.redraw()
		})
	}()
}

func (a *app) playAudiobook(book AudiobookItem, chIdx int) {
	// 立即暂停背景音乐播放并切换底栏接管，杜绝混音与串台
	if a.pl != nil {
		a.pl.Pause()
	}
	a.audiobookPlaying = true
	a.audiobookTrack = &AudiobookPlaybackInfo{
		BookID:       book.BookID,
		BookTitle:    book.Title,
		Author:       book.Author,
		CoverURL:     book.CoverURL,
		ChapterTitle: "正在加载演播章节...",
		Type:         "audiobook",
	}
	a.recordReadingHistory(book)
	a.audiobookActiveBook = &book
	a.audiobookDrawerOpen = true
	a.currentChapterIdx = chIdx
	a.redraw()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		// 1. 获取章节目录 (通过统一站长源头网关)
		chapters, _, err := vcp.FetchAudiobookChapters(ctx, book.BookID)
		if err != nil || len(chapters) == 0 {
			a.post(func() {
				a.toast = "获取听书章节目录失败，该书可能已更新或下架"
			})
			return
		}

		var cList []AudiobookChapter
		for _, ch := range chapters {
			cList = append(cList, AudiobookChapter{
				ItemID:   ch.ItemID,
				Index:    ch.ChapterNumber - 1,
				Title:    ch.Title,
				Duration: int(ch.DurationSeconds),
			})
		}

		if chIdx < 0 || chIdx >= len(cList) {
			chIdx = 0
		}
		targetCh := cList[chIdx]

		// 2. 请求当前章节播放意图与真实解密秘钥
		intent, iErr := vcp.FetchAudiobookPlayIntent(ctx, book.BookID, targetCh.ItemID, 0)
		if iErr != nil || intent == nil || intent.PlayURL == "" {
			a.post(func() {
				a.toast = "请求听书音频流失败，请重试"
			})
			return
		}

		playURL := intent.PlayURL
		keyHex := intent.Encryption.KeyHex
		backupURL := intent.CdnFallbackURL

		a.post(func() {
			targetCh.PlayURL = playURL
			targetCh.KeyHex = keyHex
			targetCh.BackupURL = backupURL

			a.audiobookChapters = cList
			a.audiobookActiveChapter = &targetCh
			a.currentChapterIdx = chIdx
			a.audiobookSegmentIdx = chIdx / 50

			// 自动保存收听进度到追更书架
			a.updateBookshelfRecord(BookshelfItem{
				BookID:      book.BookID,
				Title:       book.Title,
				Author:      book.Author,
				CoverURL:    book.CoverURL,
				Category:    book.Category,
				Type:        "audiobook",
				LastChapter: targetCh.Title,
				LastIndex:   chIdx,
				LastTime:    time.Now(),
			})

			// 通过专属 CENC 解密通道及 HTML5 媒体引擎起播
			a.playAudiobookTrack(AudiobookPlaybackInfo{
				BookID:       book.BookID,
				BookTitle:    book.Title,
				Author:       book.Author,
				CoverURL:     book.CoverURL,
				ChapterID:    targetCh.ItemID,
				ChapterTitle: targetCh.Title,
				ChapterIndex: chIdx,
				Type:         "audiobook",
				PlayURL:      playURL,
				KeyHex:       keyHex,
				BackupURL:    backupURL,
			}, 0)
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

	ui.Row(c.Key("ab-layout")).Fill().AlignItems(ui.Stretch).Children(func() {
		// 左侧主内容区
		ui.Scroll(c.Key("audiobook-page")).TrackScroll(&a.pageScroll).Grow(1).Padding(top+pageGap, pagePad, bottom+48, pagePad).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
			a.startMark(c)
			defer a.endMark(c)

			// 1. Sleek Header (紧凑贴顶，彻底消灭大空白)
			ui.Row(c.Key("ab-header")).AlignItems(ui.Center).Gap(12).Margin(0, 0, 14, 0).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, iconHeadset).Size(20, 20).TextColor(navColorAudio)
					ui.Text(c, "智能听书").FontSize(18).FontWeight(750).TextColor(p.text)
				})

				ui.Box(c).Padding(2, 8, 2, 8).Radius(6).Background(navColorAudio.Alpha(0.12)).
					Border(1, navColorAudio.Alpha(0.25)).Children(func() {
					ui.Text(c, "📻 点击卡片立即起播 · 选集演播 · 追更书架").FontSize(12).FontWeight(600).TextColor(navColorAudio)
				})

				ui.Spacer(c)

				// 搜索框 (支持红果听书全网直连检索)
				searchBox := ui.Row(c.Key("ab-search")).Height(30).PaddingX(12).Gap(8).Radius(15).
					AlignItems(ui.Center).Width(250).Background(p.card).Border(1, p.hairline)
				searchBox.Children(func() {
					ui.Icon(c, iconSearch).Size(13, 13).TextColor(p.faint)
					input := ui.TextInput(c.Key("ab-query-in"), &a.audiobookQuery).Placeholder("搜索有声书、评书相声…").FontSize(12).Grow(1)
					if input.Submitted() {
						a.loadAudiobook()
					}
					if a.audiobookQuery != "" {
						if iconButton(c.Key("clear-ab-q"), iconX, 11, p.muted, "清除").Size(16, 16).Clicked() {
							a.audiobookQuery = ""
							a.loadAudiobook()
						}
					}
				})
			})

			// 2. Categories (第1项固定为显性的【📚 我的书架】)
			shelfCount := 0
			for _, b := range a.bookshelfItems {
				if b.Type == "audiobook" {
					shelfCount++
				}
			}
			shelfLabel := fmt.Sprintf("📚 我的书架 (%d)", shelfCount)

			cats := []string{"全部", "玄幻修真", "都市日常", "悬疑脑洞", "豪门言情", "东方仙侠", "科幻末世", shelfLabel}
			ui.ScrollHorizontal(c.Key("ab-cats-scroll")).Height(34).Margin(0, 0, 14, 0).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					for _, cat := range cats {
						name := cat
						active := a.audiobookCategory == name || (strings.HasPrefix(name, "📚 我的书架") && strings.HasPrefix(a.audiobookCategory, "📚 我的书架"))
						btn := pillButton(c.Key("ab-cat-"+name), nil, name, p.hover, p.text)
						if active {
							btn.Background(navColorAudio).TextColor(p.onAccent).Border(1, navColorAudio)
						} else {
							btn.Background(p.card).TextColor(p.muted).Border(1, p.hairline)
						}
						if btn.Clicked() {
							a.audiobookCategory = name
							a.audiobookSubTag = "全部"
							if !strings.HasPrefix(name, "📚 我的书架") {
								a.loadAudiobook()
							}
						}
					}
				})
			})

			// 2.5 特色排行榜胶囊栏与三级题材细分流派
			isShelfMode := strings.HasPrefix(a.audiobookCategory, "📚 我的书架")
			if !isShelfMode {
				rankBoards := rankBoardsForAudiobook()
				ui.Row(c.Key("ab-rank-boards")).Gap(8).AlignItems(ui.Center).Margin(0, 0, 10, 0).Children(func() {
					currentBoard := a.audiobookRankBoard
					if currentBoard == "" {
						currentBoard = "hot"
					}
					for _, board := range rankBoards {
						b := board
						isSel := currentBoard == b.ID
						btn := ui.ButtonBase(c.Key("ab-board-"+b.ID)).Label(b.Label).Height(28).PaddingX(10).Radius(6).Center().FocusRing(false)
						bg, fg := ui.Transparent, p.muted
						borderCol := p.hairline
						if isSel {
							bg = navColorAudio.Alpha(0.14)
							fg = navColorAudio
							borderCol = navColorAudio.Alpha(0.4)
						} else if btn.Hovered() {
							bg = p.hover
							fg = p.text
						}
						btn.Background(bg).Border(0.8, borderCol).TextColor(fg).Children(func() {
							ui.Text(c, b.Label).FontSize(12).FontWeight(600)
						})
						if btn.Clicked() {
							if a.audiobookRankBoard != b.ID {
								a.audiobookRankBoard = b.ID
								a.loadAudiobook()
							}
						}
					}
				})

				subTags := subTagsForAudiobook(a.audiobookCategory)
				if len(subTags) > 0 {
					ui.Row(c.Key("ab-sub-tags")).Gap(6).AlignItems(ui.Center).Margin(0, 0, 14, 0).Children(func() {
						ui.Text(c, "题材流派:").FontSize(12).TextColor(p.faint).Margin(0, 4, 0, 0)
						currentSub := a.audiobookSubTag
						if currentSub == "" {
							currentSub = "全部"
						}
						for _, tag := range subTags {
							tg := tag
							isSel := currentSub == tg || (currentSub == "" && tg == "全部")
							pill := ui.ButtonBase(c.Key("ab-sub-"+tg)).Label(tg).Height(26).PaddingX(9).Radius(5).Center().FocusRing(false)
							bg, fg := p.card, p.muted
							if isSel {
								bg = navColorAudio
								fg = p.onAccent
							} else if pill.Hovered() {
								bg = p.hover
								fg = p.text
							}
							pill.Background(bg).TextColor(fg).Children(func() {
								ui.Text(c, tg).FontSize(12)
							})
							if pill.Clicked() {
								if a.audiobookSubTag != tg {
									a.audiobookSubTag = tg
									a.loadAudiobook()
								}
							}
						}
					})
				}
			}
			if isShelfMode {
				var myBooks []BookshelfItem
				for _, b := range a.bookshelfItems {
					if b.Type == "audiobook" {
						myBooks = append(myBooks, b)
					}
				}
				if len(myBooks) == 0 {
					ui.Column(c).AlignItems(ui.Center).Padding(60, 0, 60, 0).Gap(14).Children(func() {
						ui.Icon(c, iconHeadset).Size(48, 48).TextColor(p.faint)
						ui.Text(c, "书架还是空的").FontSize(15).FontWeight(600).TextColor(p.muted)
						ui.Text(c, "在上方分类中挑选有声书，点击卡片起播或点右上角书签即可加入追更书架").FontSize(12.5).TextColor(p.faint)
					})
				} else {
					cols := max(2, a.columns(c, 290))
					ui.Grid(c.Key("shelf-ab-grid")).Columns(cols).GapX(18).GapY(20).Children(func() {
						for _, item := range myBooks {
							book := item
							a.audiobookShelfCard(c, book)
						}
					})
				}
				return
			}

			// 4. Loading state
			if a.audiobookLoading && len(a.audiobookItems) == 0 {
				ui.Column(c).Fill().Center().Padding(60, 0, 60, 0).Gap(12).Children(func() {
					ui.Text(c, "正在检索智能有声书库...").FontSize(14).TextColor(p.muted)
				})
				return
			}

			// 5. Audiobook Shelf Grid
			cols := max(2, a.columns(c, 290))
			ui.Grid(c.Key("ab-grid")).Columns(cols).GapX(18).GapY(20).Children(func() {
				for _, item := range a.audiobookItems {
					book := item
					a.audiobookCard(c, book)
				}
			})

			// 6. 底部分页与“加载更多有声书”控制器
			if !isShelfMode && len(a.audiobookItems) > 0 {
				ui.Row(c.Key("ab-pagination")).FillWidth().Center().Margin(24, 0, 16, 0).Children(func() {
					if a.audiobookLoading {
						ui.Text(c, "正在载入下一页有声书…").FontSize(13).TextColor(p.muted)
					} else if a.audiobookHasMore {
						btn := ui.ButtonBase(c.Key("btn-more-ab")).Height(36).PaddingX(24).Radius(8).Center().FocusRing(false)
						bg, fg := p.card, p.text
						if btn.Hovered() {
							bg = p.hover
						}
						btn.Background(bg).Border(1, p.hairline).TextColor(fg).Children(func() {
							ui.Text(c, "📖 加载更多有声书 (第 "+fmt.Sprint(a.audiobookOffset/48+2)+" 页)").FontSize(13).FontWeight(600)
						}).OnClick(func() {
							a.loadAudiobookMore()
						})
					} else {
						ui.Text(c, "已显示全部有声书目").FontSize(12.5).TextColor(p.faint)
					}
				})
			}
		})

		// 右侧选集演播抽屉 (宽度 330px)
		if a.audiobookDrawerOpen && a.audiobookActiveBook != nil {
			a.audiobookDrawer(c, top, bottom)
		}
	})
}

// audiobookShelfCard renders an item in user's personal audiobook shelf.
func (a *app) audiobookShelfCard(c *ui.Context, book BookshelfItem) {
	p := a.pal
	card := ui.ButtonBase(c.Key("shelf-ab-card-" + book.BookID)).Padding(0, 0, 0, 0).Radius(10).Background(p.card).Border(1, p.hairline).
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
					// 书架微标
					ui.Box(c).Absolute().Top(6).Right(6).Padding(2, 5, 2, 5).Radius(4).
						Background(navColorAudio).Children(func() {
						ui.Text(c, "在书架").FontSize(12).FontWeight(700).TextColor(p.onAccent)
					})
				})

				// Right Info
				ui.Column(c).Grow(1).Gap(6).Children(func() {
					ui.Text(c, book.Title).FontSize(14.5).FontWeight(700).TextColor(p.text).MaxLines(1)
					ui.Text(c, "演播："+book.Author).FontSize(12).TextColor(p.muted).SingleLine()

					// 上次收听进度
					progText := "未收听"
					if book.LastChapter != "" {
						progText = "已听到 " + book.LastChapter
					}
					ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(navColorAudio.Alpha(0.12)).Children(func() {
						ui.Text(c, progText).FontSize(12).FontWeight(600).TextColor(navColorAudio).MaxLines(1)
					})

					ui.Spacer(c)

					// 续播按钮
					playBtn := ui.ButtonBase(c.Key("continue-play-" + book.BookID)).Height(28).PaddingX(12).Radius(14).
						Background(navColorAudio).AlignItems(ui.Center).Justify(ui.Center).FocusRing(false)
					playBtn.Children(func() {
						ui.Text(c, "▶ 继续收听").FontSize(12).FontWeight(600).TextColor(p.onAccent)
					})
					if playBtn.Clicked() {
						item := AudiobookItem{BookID: book.BookID, Title: book.Title, Author: book.Author, CoverURL: book.CoverURL, Category: book.Category}
						a.playAudiobook(item, book.LastIndex)
					}
				})
			})
		})
	})

	if card.Clicked() {
		item := AudiobookItem{BookID: book.BookID, Title: book.Title, Author: book.Author, CoverURL: book.CoverURL, Category: book.Category}
		a.playAudiobook(item, book.LastIndex)
	}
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
					ui.Text(c, fmt.Sprintf("共 %d 回 · 连载中", max(len(a.audiobookChapters), 100))).FontSize(12).TextColor(p.faint)
				})
			})

			// 选集表头与快速分段
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Margin(4, 0, 4, 0).Children(func() {
				ui.Text(c, fmt.Sprintf("章节选集 (%d)", len(a.audiobookChapters))).FontSize(13).FontWeight(650).TextColor(p.text)
				ui.Text(c, "点击即刻换集").FontSize(12).TextColor(p.faint)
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
								ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(textCol)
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

// audiobookCard renders a single audiobook shelf item with upgraded cover & bookmarking.
func (a *app) audiobookCard(c *ui.Context, book AudiobookItem) {
	p := a.pal
	isFav := a.isBookshelfFavorite(book.BookID)
	lastCh, lastIdx, hasProg := a.getBookshelfProgress(book.BookID)

	card := ui.ButtonBase(c.Key("card-" + book.BookID)).Padding(0, 0, 0, 0).Radius(10).Background(p.card).Border(1, p.hairline).
		FocusRing(false).Role(ui.RoleButton).Label(book.Title)

	card.Children(func() {
		ui.Column(c).Padding(12, 12, 12, 12).Gap(10).Children(func() {
			ui.Row(c).Gap(14).Children(func() {
				// Cover Image (vertical book cover 3:4, 92x122)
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
						favBg = navColorAudio
						favText = "已入架"
						favCol = p.onAccent
					}
					favBtn := ui.ButtonBase(c.Key("ab-fav-btn-" + book.BookID)).Absolute().Top(6).Right(6).
						Padding(2, 6, 2, 6).Radius(4).Background(favBg).FocusRing(false)
					favBtn.Children(func() {
						ui.Text(c, favText).FontSize(12).FontWeight(700).TextColor(favCol)
					})
					if favBtn.Clicked() {
						item := BookshelfItem{
							BookID:   book.BookID,
							Title:    book.Title,
							Author:   book.Author,
							CoverURL: book.CoverURL,
							Category: book.Category,
							Type:     "audiobook",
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
						if book.Score != "" {
							ui.Box(c).Padding(1, 4, 1, 4).Radius(4).Background(ui.RGB(255, 160, 20).Alpha(0.2)).Children(func() {
								ui.Text(c, "★ "+book.Score).FontSize(12).FontWeight(700).TextColor(ui.RGB(255, 170, 30))
							})
						}
						ui.Box(c).Padding(1, 4, 1, 4).Radius(4).Background(p.press).Children(func() {
							ui.Text(c, book.Category).FontSize(12).TextColor(p.accent)
						})
					})

					if book.ListenCount > 0 {
						ui.Text(c, fmt.Sprintf("🎧 %d 人在听", book.ListenCount)).FontSize(12).TextColor(p.faint)
					}

					// 上次收听进度
					if hasProg {
						ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(navColorAudio.Alpha(0.12)).Children(func() {
							ui.Text(c, "上次听到 "+lastCh).FontSize(12).FontWeight(600).TextColor(navColorAudio).MaxLines(1)
						})
					}
				})
			})

			// 简介截取
			if book.Abstract != "" {
				ui.Text(c, book.Abstract).FontSize(12).TextColor(p.faint).MaxLines(2)
			}
		})
	})

	if card.Clicked() {
		startIdx := 0
		if hasProg {
			startIdx = lastIdx
		}
		a.playAudiobook(book, startIdx)
	}
}
