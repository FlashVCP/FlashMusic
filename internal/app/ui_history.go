package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/vcp"
)

// historyPage renders the unified "Recent Plays & Reads" asset dashboard (Music, Drama, Cinema, Reading).
func (a *app) historyPage(c *ui.Context) {
	top, bottom := a.insets(c)
	p := a.pal

	// 自动尝试与云端最近播放同步 (若已登录)
	if a.profile != nil && a.profile.UserID > 0 && !a.syncingHistory {
		a.syncCloudRecentPlays(false)
	}

	// 确保院线影视状态就绪以读取最新进度
	a.ensureCinema()

	// 统计各资产数量
	scope := currentDramaScope()
	dramaCount := 0
	for key, record := range a.dramaLibrary.records {
		if record != nil && strings.HasPrefix(key, scope+"|") && !record.WatchedAt.IsZero() {
			dramaCount++
		}
	}
	cinemaCount := len(a.cinema.historyList())

	ui.Scroll(c.Key("history-page")).TrackScroll(&a.pageScroll).Grow(1).FillWidth().
		Padding(top+pageGap, pagePad, bottom+48, pagePad).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		// 1. Header with Title & Status
		ui.Row(c.Key("hist-header")).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Margin(0, 0, 18, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Icon(c, iconClock).Size(24, 24).TextColor(p.accent)
				ui.Text(c, "最近播放 / 最近阅读").FontSize(22).FontWeight(800).TextColor(p.text)

				// 实时资产同步指示胶囊
				if a.profile != nil && a.profile.UserID > 0 {
					syncPill := ui.ButtonBase(c.Key("sync-pill")).Height(26).PaddingX(8).Radius(6).
						Background(p.accent.Alpha(0.12)).Border(0.8, p.accent.Alpha(0.3)).AlignItems(ui.Center).FocusRing(false)
					syncPill.Children(func() {
						label := "⚡ 云端已同步全设备资产"
						if a.syncingHistory {
							label = "⏳ 正在同步云端记录…"
						}
						ui.Text(c, label).FontSize(11).FontWeight(600).TextColor(p.accent)
					})
					if syncPill.Clicked() {
						a.syncCloudRecentPlays(true)
					}
				} else {
					loginTip := ui.ButtonBase(c.Key("login-tip-pill")).Height(26).PaddingX(8).Radius(6).
						Background(p.hover).Border(0.8, p.hairline).AlignItems(ui.Center).FocusRing(false)
					loginTip.Children(func() {
						ui.Text(c, "📱 本地已记录 · 点击登录同步手机端").FontSize(11).FontWeight(600).TextColor(p.muted)
					})
					if loginTip.Clicked() {
						a.openLogin()
					}
				}
			})

			// 右侧操作栏 (同步刷新 + 清空历史)
			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				if a.profile != nil && a.profile.UserID > 0 && a.historyTab == 0 {
					syncBtn := pillButton(c.Key("hist-sync-btn"), iconBroadcast, "同步云端", p.hover, p.muted)
					if syncBtn.Clicked() {
						a.syncCloudRecentPlays(true)
					}
				}
				hasItems := false
				switch a.historyTab {
				case 0:
					hasItems = len(a.recentPlayHistory) > 0
				case 1:
					hasItems = dramaCount > 0
				case 2:
					hasItems = cinemaCount > 0
				case 3:
					hasItems = len(a.recentReadingHistory) > 0
				}
				if hasItems {
					clearBtn := pillButton(c.Key("hist-clear"), iconTrash, "清空历史", p.hover, p.muted)
					if clearBtn.Clicked() {
						switch a.historyTab {
						case 0:
							a.recentPlayHistory = nil
							a.saveRecentHistory()
							a.toast = "已清空最近听歌历史"
						case 1:
							for key, record := range a.dramaLibrary.records {
								if record != nil && strings.HasPrefix(key, scope+"|") && !record.WatchedAt.IsZero() {
									a.dramaLibrary.removeHistory(scope, record.Drama.ID)
								}
							}
							a.flushDramaLibrary()
							a.toast = "已清空短剧观看历史"
						case 2:
							a.cinema.clearRecords()
							a.toast = "已清空院线影视历史"
						case 3:
							a.recentReadingHistory = nil
							a.saveRecentHistory()
							a.toast = "已清空阅读与听书历史"
						}
						a.redraw()
					}
				}
			})
		})

		// 2. Segmented Tabs (音乐单曲 / 微短剧场 / 院线影视 / 阅读与听书) + 快捷播放
		ui.Row(c.Key("hist-tabs")).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Margin(0, 0, 18, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				tabs := []struct {
					idx   int
					icon  *ui.SVG
					label string
				}{
					{0, iconNote, fmt.Sprintf("最近听歌 (%d)", len(a.recentPlayHistory))},
					{1, iconClapperboard, fmt.Sprintf("微短剧 (%d)", dramaCount)},
					{2, iconTv, fmt.Sprintf("院线影视 (%d)", cinemaCount)},
					{3, iconBookOpen, fmt.Sprintf("阅读与听书 (%d)", len(a.recentReadingHistory))},
				}
				for _, tab := range tabs {
					t := tab
					btn := pillButton(c.Key(fmt.Sprintf("tab-hist-%d", t.idx)), t.icon, t.label, p.hover, p.text)
					if a.historyTab == t.idx {
						btn.Background(p.accent).TextColor(p.onAccent).Border(1, p.accent)
					} else {
						btn.Background(p.card).TextColor(p.muted).Border(1, p.hairline)
					}
					if btn.Clicked() {
						a.historyTab = t.idx
						a.redraw()
					}
				}
			})

			// 音乐 Tab: 快速播放全部 & 随机播放按钮
			if a.historyTab == 0 && len(a.recentPlayHistory) > 0 {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					playAllBtn := pillButton(c.Key("play-all-hist"), iconPlay, "播放全部", p.accent, p.onAccent)
					if playAllBtn.Clicked() {
						if a.pl.Shuffle() {
							a.pl.ToggleShuffle()
						}
						a.pl.PlayQueue(a.recentPlayHistory, 0)
					}
					shuffleBtn := pillButton(c.Key("shuffle-hist"), iconShuffle, "随机播放", p.card, p.text).Border(1, p.hairline)
					if shuffleBtn.Clicked() {
						if !a.pl.Shuffle() {
							a.pl.ToggleShuffle()
						}
						a.pl.PlayQueue(a.recentPlayHistory, 0)
					}
				})
			}
		})

		// 3. Tab Content
		switch a.historyTab {
		case 0:
			a.renderMusicHistory(c)
		case 1:
			a.renderDramaHistory(c)
		case 2:
			a.renderCinemaHistory(c)
		case 3:
			a.renderReadingHistory(c)
		}
	})
}

// renderMusicHistory renders the played songs list with full metadata and controls.
func (a *app) renderMusicHistory(c *ui.Context) {
	p := a.pal
	cur := a.pl.Current()

	if len(a.recentPlayHistory) == 0 {
		// 现代化空状态引导卡片 (消灭大白屏，增加快捷探索好歌入口)
		ui.Column(c.Key("empty-music-hist")).FillWidth().Center().Padding(60, 20, 60, 20).Gap(16).Children(func() {
			ui.Box(c).Size(68, 68).Radius(34).Background(p.accent.Alpha(0.1)).Center().Children(func() {
				ui.Icon(c, iconClock).Size(34, 34).TextColor(p.accent)
			})
			ui.Text(c, "暂无最近播放的音乐记录").FontSize(17).FontWeight(700).TextColor(p.text)
			ui.Text(c, "在 FlashMusic 播放任意歌曲，或登录网易云即可自动实时同步全设备收听资产").
				FontSize(13).TextColor(p.muted)

			ui.Row(c).Gap(12).Margin(8, 0, 0, 0).Children(func() {
				btnHall := pillButton(c.Key("btn-go-hall"), iconHome, "⚡ 音乐大馆发现好歌", p.accent, p.onAccent)
				if btnHall.Clicked() {
					a.open(route{page: pageHome})
				}
				btnSwipe := pillButton(c.Key("btn-go-swipe"), iconDisc, "精选歌单推荐", p.card, p.text).Border(1, p.hairline)
				if btnSwipe.Clicked() {
					a.open(route{page: pageMusicSwipe})
				}
				if a.profile == nil || a.profile.UserID == 0 {
					btnLogin := pillButton(c.Key("btn-hist-login"), iconBroadcast, "扫码登录同步手机端", p.card, p.text).Border(1, p.hairline)
					if btnLogin.Clicked() {
						a.openLogin()
					}
				}
			})
		})

		// 底部贴心展示「精选推荐歌曲」，避免冷清大白屏
		if len(a.serverChartTracks) > 0 {
			ui.Column(c.Key("rec-tracks-section")).FillWidth().Margin(24, 0, 0, 0).Gap(10).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, "猜你喜欢 · 热门精选歌曲").FontSize(15).FontWeight(750).TextColor(p.text)
					ui.Text(c, "专线音轨 · 即点即播").FontSize(12).TextColor(p.muted)
				})
				previewList := a.serverChartTracks
				if len(previewList) > 6 {
					previewList = previewList[:6]
				}
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					for idx, tr := range previewList {
						songIdx := idx
						track := tr
						row := ui.ButtonBase(c.Key(fmt.Sprintf("rec-tr-%d-%d", songIdx, track.ID))).
							FillWidth().Height(52).Padding(0, 12, 0, 14).Radius(8).AlignItems(ui.Center).FocusRing(false)
						if row.Hovered() {
							row.Background(p.hover)
						}
						row.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
								ui.Textf(c, "%02d", songIdx+1).FontSize(12).FontFeatures("tnum").TextColor(p.faint).Width(24)
								ui.Box(c).Size(36, 36).Radius(6).Background(p.cardShade).Clip().Children(func() {
									if track.Album.PicURL != "" {
										a.coverFill(c, track.Album.PicURL, 100, 6)
									}
								})
								ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
									ui.Text(c, track.Name).FontSize(13).FontWeight(600).TextColor(p.text).MaxLines(1)
									ui.Text(c, track.ArtistNames()).FontSize(11.5).TextColor(p.muted).SingleLine()
								})
								ui.Box(c).Padding(1, 4, 1, 4).Radius(3).Background(ui.RGB(212, 168, 83).Alpha(0.15)).Children(func() {
									ui.Text(c, "SQ 320K").FontSize(8.5).FontWeight(700).TextColor(ui.RGB(226, 184, 102))
								})
								ui.Icon(c, iconPlay).Size(14, 14).TextColor(p.accent).Margin(0, 0, 0, 6)
							})
						})
						if row.Clicked() {
							a.pl.PlayQueue(a.serverChartTracks, songIdx)
						}
					}
				})
			})
		}
		return
	}

	// 歌曲历史列表 (100% 满宽现代条目排布)
	ui.Column(c.Key("music-hist-list")).FillWidth().AlignItems(ui.Stretch).Gap(4).Children(func() {
		for i, track := range a.recentPlayHistory {
			idx := i
			tr := track
			playing := cur != nil && cur.ID == tr.ID

			row := ui.ButtonBase(c.Key(fmt.Sprintf("hist-tr-%d-%d", tr.ID, idx))).
				FillWidth().Height(56).Padding(0, 12, 0, 14).Radius(8).AlignItems(ui.Center).FocusRing(false).Label(tr.Name)
			hovered := row.Hovered()

			bg := ui.Transparent
			switch {
			case playing:
				bg = p.accent.Alpha(0.08)
			case hovered:
				bg = p.hover
			}
			row.Background(row.AnimateColor("bg", bg, ui.Animation{Duration: 100}))

			row.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
					// 1. 序号 / 正在播放波形 / 悬浮播放图标 (固定宽 28)
					ui.Box(c).Width(28).Center().Children(func() {
						switch {
						case playing:
							a.nowPlayingBars(c)
						case hovered && tr.Playable():
							ui.Icon(c, iconPlay).Size(14, 14).TextColor(p.accent)
						default:
							ui.Textf(c, "%02d", idx+1).FontSize(12.5).FontFeatures("tnum").TextColor(p.faint)
						}
					})

					// 2. 40x40 圆角小封面
					ui.Box(c).Size(40, 40).Radius(6).Background(p.cardShade).Clip().Children(func() {
						coverURL := tr.Album.PicURL
						if coverURL != "" {
							a.coverFill(c, coverURL, 120, 6)
						}
					})

					// 3. 歌名与歌手两行居中排布 (弹性占满剩余空间)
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
							// 音质徽标
							badgeText := "标准"
							badgeBg := ui.RGB(140, 140, 150).Alpha(0.12)
							badgeBorder := ui.RGB(140, 140, 150).Alpha(0.4)
							badgeFg := p.muted

							if (tr.Privilege != nil && tr.Privilege.Pl >= 999000) || tr.ID >= 1000000000000000 {
								badgeText = "无损 SQ"
								badgeBg = ui.RGB(212, 168, 83).Alpha(0.15)
								badgeBorder = ui.RGB(212, 168, 83).Alpha(0.6)
								badgeFg = ui.RGB(226, 184, 102)
							} else if tr.Privilege != nil && tr.Privilege.Pl >= 320000 || tr.Fee == 1 {
								badgeText = "HQ"
								badgeBg = ui.RGB(147, 112, 219).Alpha(0.15)
								badgeBorder = ui.RGB(147, 112, 219).Alpha(0.6)
								badgeFg = ui.RGB(176, 142, 248)
							}
							ui.Box(c).Padding(1, 4, 1, 4).Radius(3).Background(badgeBg).Border(0.8, badgeBorder).Children(func() {
								ui.Text(c, badgeText).FontSize(8.5).FontWeight(700).TextColor(badgeFg)
							})

							if !tr.Playable() {
								ui.Text(c, "VIP").FontSize(9).FontWeight(800).TextColor(p.accent).Padding(0, 4).Radius(3).Border(1, p.accent.Alpha(0.6))
							}
							a.artistLinks(c, &tr, p.muted, p.text).FontSize(12).SingleLine().Shrink(1).MinWidth(0)
							if tr.Album.Name != "" {
								ui.Text(c, "· "+tr.Album.Name).FontSize(11.5).TextColor(p.faint).SingleLine().Shrink(1).MinWidth(0)
							}
						})
					})

					// 4. 歌曲时长 (固定宽 50px，靠右)
					if tr.Duration > 0 {
						durMin := tr.Duration / 60000
						durSec := (tr.Duration % 60000) / 1000
						ui.Text(c, fmt.Sprintf("%02d:%02d", durMin, durSec)).FontSize(12).TextColor(p.faint).Width(50)
					}

					// 5. 右侧快捷操作按钮组 (爱心 + 播放 + 从历史删除)
					ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
						// 爱心收藏圆钮
						isLiked := a.isLiked(&tr)
						heartIcon := iconHeart
						heartColor := p.muted
						if isLiked {
							heartIcon = iconHeartFill
							heartColor = ui.RGB(235, 75, 75)
						}
						heartBtn := ui.ButtonBase(c.Key(fmt.Sprintf("hist-fav-%d", tr.ID))).Size(32, 32).Radius(16).
							Background(p.hover.Alpha(0.6)).Center().FocusRing(false).Role(ui.RoleButton).Label("喜欢")
						heartBtn.Children(func() {
							ui.Icon(c, heartIcon).Size(15, 15).TextColor(heartColor)
						})
						if heartBtn.Clicked() {
							a.toggleLike(&tr)
						}

						// 播放圆钮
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
						playCircle := ui.ButtonBase(c.Key(fmt.Sprintf("hist-play-%d", tr.ID))).Size(32, 32).Radius(16).
							Background(playBg).Center().FocusRing(false).Role(ui.RoleButton).Label("播放")
						playCircle.Children(func() {
							ui.Icon(c, playIcon).Size(14, 14).TextColor(playIconColor)
						})
						if playCircle.Clicked() {
							if playing {
								a.pl.TogglePlay()
							} else {
								a.pl.PlayQueue(a.recentPlayHistory, idx)
							}
						}

						// 从历史记录移除 (✕)
						delBtn := ui.ButtonBase(c.Key(fmt.Sprintf("hist-del-%d", tr.ID))).Size(32, 32).Radius(16).
							Background(p.hover.Alpha(0.6)).Center().FocusRing(false).Role(ui.RoleButton).Label("从历史移除")
						delBtn.Children(func() {
							ui.Icon(c, iconX).Size(12, 12).TextColor(p.muted)
						})
						if delBtn.Clicked() {
							a.removeTrackFromHistory(tr.ID)
						}
					})
				})
			})

			if row.Clicked() {
				a.pl.PlayQueue(a.recentPlayHistory, idx)
			}
			if row.RightClicked() {
				a.songMenuTrack = &tr
				a.songMenuOpen = true
			}
		}
	})
}

// renderReadingHistory renders recent audiobooks and novels with continue reading & removal options.
func (a *app) renderReadingHistory(c *ui.Context) {
	p := a.pal

	if len(a.recentReadingHistory) == 0 {
		// 优雅空状态卡片
		ui.Column(c.Key("empty-read-hist")).FillWidth().Center().Padding(60, 20, 60, 20).Gap(16).Children(func() {
			ui.Box(c).Size(68, 68).Radius(34).Background(p.accent.Alpha(0.1)).Center().Children(func() {
				ui.Icon(c, iconBookOpen).Size(34, 34).TextColor(p.accent)
			})
			ui.Text(c, "暂无阅读或听书记录").FontSize(17).FontWeight(700).TextColor(p.text)
			ui.Text(c, "前往【智能听书】聆听海量好书，或前往【随心小说】开启沉浸式阅读").FontSize(13).TextColor(p.muted)

			ui.Row(c).Gap(12).Margin(8, 0, 0, 0).Children(func() {
				btnAudio := pillButton(c.Key("btn-go-audio"), iconHeadset, "🎧 前往智能听书", p.accent, p.onAccent)
				if btnAudio.Clicked() {
					a.open(route{page: pageAudiobook})
				}
				btnNovel := pillButton(c.Key("btn-go-novel"), iconBookOpen, "📖 前往随心小说", p.card, p.text).Border(1, p.hairline)
				if btnNovel.Clicked() {
					a.open(route{page: pageNovel})
				}
			})
		})
		return
	}

	cols := max(2, a.columns(c, 240))
	ui.Grid(c.Key("read-hist-grid")).FillWidth().Columns(cols).GapX(18).GapY(24).Children(func() {
		for _, item := range a.recentReadingHistory {
			book := item
			card := ui.ButtonBase(c.Key("read-card-" + book.BookID)).FillWidth().Radius(10).Background(p.card).
				Border(1, p.hairline).Padding(12).AlignItems(ui.Start).FocusRing(false)
			if card.Hovered() {
				card.Background(p.hover).Shadow(0, 4, 12, 0, p.cardShade)
			}
			card.Children(func() {
				ui.Row(c).FillWidth().Gap(12).Children(func() {
					// 封面
					ui.Box(c).Width(64).Height(86).Radius(6).Background(p.cardShade).Clip().Children(func() {
						if book.CoverURL != "" {
							a.coverPosterFill(c, book.CoverURL, 6)
						}
					})
					// 元数据
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, book.Title).FontSize(14).FontWeight(700).TextColor(p.text).MaxLines(1)
						author := book.Author
						if author == "" {
							author = "未知作者"
						}
						ui.Text(c, author).FontSize(12).TextColor(p.muted).MaxLines(1)
						sub := fmt.Sprintf("上次看到: %s", book.Category)
						if book.WordCount > 0 {
							sub = fmt.Sprintf("共 %d 字", book.WordCount)
						}
						ui.Text(c, sub).FontSize(11.5).TextColor(p.faint).MaxLines(1)

						ui.Row(c).Gap(6).Margin(4, 0, 0, 0).Children(func() {
							delBtn := pillButton(c.Key("del-read-"+book.BookID), iconX, "移除", p.card, p.muted).Border(0.8, p.hairline)
							if delBtn.Clicked() {
								a.removeReadingFromHistory(book.BookID)
							}
						})
					})
				})
			})
			if card.Clicked() {
				if book.WordCount > 0 {
					a.open(route{page: pageNovel})
				} else {
					a.audiobookActiveBook = &book
					a.audiobookDrawerOpen = true
					a.open(route{page: pageAudiobook})
				}
			}
		}
	})
}

// renderDramaHistory renders recent watched short drama episodes with resume playback and removal options.
func (a *app) renderDramaHistory(c *ui.Context) {
	p := a.pal
	scope := currentDramaScope()

	var records []*dramaLibraryRecord
	for key, record := range a.dramaLibrary.records {
		if record != nil && strings.HasPrefix(key, scope+"|") && !record.WatchedAt.IsZero() {
			records = append(records, record)
		}
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].WatchedAt.After(records[j].WatchedAt)
	})

	if len(records) == 0 {
		ui.Column(c.Key("empty-drama-hist")).FillWidth().Center().Padding(60, 20, 60, 20).Gap(16).Children(func() {
			ui.Box(c).Size(68, 68).Radius(34).Background(p.accent.Alpha(0.1)).Center().Children(func() {
				ui.Icon(c, iconClapperboard).Size(34, 34).TextColor(p.accent)
			})
			ui.Text(c, "暂无微短剧观看记录").FontSize(17).FontWeight(700).TextColor(p.text)
			ui.Text(c, "前往【微短剧场】发现海量热门爽剧、反转短剧，开启畅快刷剧体验").FontSize(13).TextColor(p.muted)

			ui.Row(c).Gap(12).Margin(8, 0, 0, 0).Children(func() {
				btnDrama := pillButton(c.Key("btn-go-drama"), iconClapperboard, "🎬 前往微短剧场", p.accent, p.onAccent)
				if btnDrama.Clicked() {
					a.open(route{page: pageDramas})
				}
			})
		})
		return
	}

	cols := max(2, a.columns(c, 280))
	ui.Grid(c.Key("drama-hist-grid")).FillWidth().Columns(cols).GapX(18).GapY(20).Children(func() {
		for _, rec := range records {
			record := rec
			drama := record.Drama
			card := ui.ButtonBase(c.Key(fmt.Sprintf("drama-hist-card-%d", drama.ID))).
				FillWidth().Radius(10).Background(p.card).Border(1, p.hairline).Padding(12).AlignItems(ui.Start).FocusRing(false)
			if card.Hovered() {
				card.Background(p.hover).Shadow(0, 4, 12, 0, p.cardShade)
			}
			card.Children(func() {
				ui.Row(c).FillWidth().Gap(12).Children(func() {
					// 封面海报
					ui.Box(c).Width(64).Height(86).Radius(6).Background(p.cardShade).Clip().Children(func() {
						coverURL := resolveDramaCoverURL(&drama)
						if coverURL != "" {
							a.coverPosterFill(c, coverURL, 6)
						}
					})
					// 元数据与操作
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, drama.Title).FontSize(14).FontWeight(700).TextColor(p.text).MaxLines(1)
						meta := drama.Category
						if drama.EpisodeCount > 0 {
							if meta != "" {
								meta += fmt.Sprintf(" · 共 %d 集", drama.EpisodeCount)
							} else {
								meta = fmt.Sprintf("共 %d 集", drama.EpisodeCount)
							}
						}
						if meta != "" {
							ui.Text(c, meta).FontSize(12).TextColor(p.muted).MaxLines(1)
						}

						minute, second := int(record.Second)/60, int(record.Second)%60
						progress := fmt.Sprintf("看到第 %d 集 · %02d:%02d", record.EpisodeIndex+1, minute, second)
						if record.Completed {
							progress = fmt.Sprintf("第 %d 集已看完", record.EpisodeIndex+1)
						}
						ui.Text(c, progress).FontSize(11.5).TextColor(p.accent).MaxLines(1)

						ui.Row(c).Gap(6).Margin(4, 0, 0, 0).Children(func() {
							playBtn := pillButton(c.Key(fmt.Sprintf("play-drama-%d", drama.ID)), iconPlay, "继续观看", p.accent, p.onAccent)
							if playBtn.Clicked() {
								a.open(route{page: pageDramas})
								a.openDrama(&drama)
							}
							delBtn := pillButton(c.Key(fmt.Sprintf("del-drama-%d", drama.ID)), iconX, "移除", p.card, p.muted).Border(0.8, p.hairline)
							if delBtn.Clicked() {
								a.dramaLibrary.removeHistory(scope, drama.ID)
								a.flushDramaLibrary()
								a.redraw()
							}
						})
					})
				})
			})
			if card.Clicked() {
				a.open(route{page: pageDramas})
				a.openDrama(&drama)
			}
		}
	})
}

// renderCinemaHistory renders recent watched cinema and movie items with resume playback and removal options.
func (a *app) renderCinemaHistory(c *ui.Context) {
	p := a.pal
	records := a.cinema.historyList()

	if len(records) == 0 {
		ui.Column(c.Key("empty-cinema-hist")).FillWidth().Center().Padding(60, 20, 60, 20).Gap(16).Children(func() {
			ui.Box(c).Size(68, 68).Radius(34).Background(p.accent.Alpha(0.1)).Center().Children(func() {
				ui.Icon(c, iconTv).Size(34, 34).TextColor(p.accent)
			})
			ui.Text(c, "暂无院线影视观看记录").FontSize(17).FontWeight(700).TextColor(p.text)
			ui.Text(c, "前往【院线影视】探索海量超清电影、热门电视剧、动漫与高分纪录片").FontSize(13).TextColor(p.muted)

			ui.Row(c).Gap(12).Margin(8, 0, 0, 0).Children(func() {
				btnCinema := pillButton(c.Key("btn-go-cinema"), iconTv, "📺 前往院线影视", p.accent, p.onAccent)
				if btnCinema.Clicked() {
					a.open(route{page: pageCinema})
				}
			})
		})
		return
	}

	cols := max(2, a.columns(c, 280))
	ui.Grid(c.Key("cinema-hist-grid")).FillWidth().Columns(cols).GapX(18).GapY(20).Children(func() {
		for _, rec := range records {
			item := rec
			card := ui.ButtonBase(c.Key("cinema-hist-card-" + item.VodID)).
				FillWidth().Radius(10).Background(p.card).Border(1, p.hairline).Padding(12).AlignItems(ui.Start).FocusRing(false)
			if card.Hovered() {
				card.Background(p.hover).Shadow(0, 4, 12, 0, p.cardShade)
			}
			card.Children(func() {
				ui.Row(c).FillWidth().Gap(12).Children(func() {
					// 封面海报
					ui.Box(c).Width(64).Height(86).Radius(6).Background(p.cardShade).Clip().Children(func() {
						coverURL := cinemaPosterURL(a.cinema.endpoint, item.Cover)
						if coverURL != "" {
							a.coverPosterFill(c, coverURL, 6)
						}
					})
					// 元数据与操作
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, item.Title).FontSize(14).FontWeight(700).TextColor(p.text).MaxLines(1)
						meta := strings.Trim(strings.Join([]string{item.Category, item.Year, item.Remarks}, " · "), " ·")
						if meta != "" {
							ui.Text(c, meta).FontSize(12).TextColor(p.muted).MaxLines(1)
						}

						min, sec := int(item.Seconds)/60, int(item.Seconds)%60
						var progress string
						if item.Category == "电影" && item.Episode <= 1 {
							progress = fmt.Sprintf("正片 · 已看至 %02d:%02d", min, sec)
						} else {
							progress = fmt.Sprintf("第 %d 集 · %02d:%02d", item.Episode, min, sec)
						}
						ui.Text(c, progress).FontSize(11.5).TextColor(p.accent).MaxLines(1)

						ui.Row(c).Gap(6).Margin(4, 0, 0, 0).Children(func() {
							playBtn := pillButton(c.Key("play-cinema-"+item.VodID), iconPlay, "继续观影", p.accent, p.onAccent)
							if playBtn.Clicked() {
								vod := vcp.VodItem{
									ID:       item.VodID,
									Title:    item.Title,
									Cover:    item.Cover,
									Category: item.Category,
									Year:     item.Year,
									Remarks:  item.Remarks,
								}
								a.open(route{page: pageCinema})
								a.selectCinema(vod)
							}
							delBtn := pillButton(c.Key("del-cinema-"+item.VodID), iconX, "移除", p.card, p.muted).Border(0.8, p.hairline)
							if delBtn.Clicked() {
								a.cinema.removeRecord(item.VodID)
								a.redraw()
							}
						})
					})
				})
			})
			if card.Clicked() {
				vod := vcp.VodItem{
					ID:       item.VodID,
					Title:    item.Title,
					Cover:    item.Cover,
					Category: item.Category,
					Year:     item.Year,
					Remarks:  item.Remarks,
				}
				a.open(route{page: pageCinema})
				a.selectCinema(vod)
			}
		}
	})
}
