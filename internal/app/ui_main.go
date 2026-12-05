package app

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/vcp"
)

const sidebarWidth = 232

func (a *app) view(c *ui.Context) {
	t := *c.Theme()
	a.pal = paletteFor(&t)
	p := a.pal
	t.Accent, t.AccentText = p.accent, p.onAccent
	t.Selection = p.accent.Alpha(0.3)
	c.SetTheme(&t)

	a.shortcuts(c)

	if c.Vibrancy() {
		c.Root().Background(ui.Transparent)
	}
	root := ui.Box(c).Fill()
	if a.route.page != pageCinema && !c.Focused(a.searchBox) && !a.showingNodeService() {
		// Space plays and pauses wherever the focus is, as in Music. On
		// the container around everything, it comes before a button the
		// pointer focused, which would take Space as a click; on the
		// window, it would come after.
		root.OnShortcut(0, ui.KeySpace, a.handleSpace)
		// And where nothing has the focus, as once Now Playing covers the
		// button that had it.
		c.OnShortcut(0, ui.KeySpace, a.handleSpace)
	}
	npOpen, npSettled := a.npState(c)
	root.Children(func() {
		// 全屏沉浸播放：当处于视频/短剧/影院全屏模式时，画面铺满整个屏幕，并配备右上角安全退出全屏通道
		winFull := a.win != nil && a.win.IsFullScreen()
		isCinemaMPVFullscreen := a.route.page == pageCinema && a.cinema.selected != nil && a.cinemaMPV != nil && a.cinema.token != "" && (a.cinema.fullscreen || winFull)
		isLiveMPVFullscreen := a.route.page == pageLive && a.live.selected != nil && a.cinemaMPV != nil && a.live.token != "" && (a.cinema.fullscreen || winFull)
		isCinemaFullscreen := a.route.page == pageCinema && a.cinema.selected != nil && a.cinema.web != nil && !a.cinema.web.IsDestroyed() && (a.cinema.fullscreen || winFull)
		isStationFullscreen := winFull && a.stationCatalog != nil && a.stationCatalog.playbackReady && a.stationWeb != nil && !a.stationWeb.IsDestroyed()
		isDramaMPVFullscreen := winFull && a.dramaPlaying && a.dramaMPV != nil
		isVideoFullscreen := winFull && (a.dramaPlaying || a.svPlaying || a.mtvPlaying) && a.videoWeb != nil && !a.videoWeb.IsDestroyed()

		if isDramaMPVFullscreen {
			ui.Box(c.Key("fullscreen-mpv-container")).Fill().Background(ui.Hex("#000")).Children(func() {
				a.dramaMPVStage(c, false)
			})
			return
		}
		if isCinemaMPVFullscreen {
			ui.Box(c.Key("fullscreen-cinema-mpv-container")).Fill().Background(ui.Hex("#000")).Children(func() {
				a.cinemaMPVStage(c)
			})
			return
		}
		if isLiveMPVFullscreen {
			ui.Box(c.Key("fullscreen-live-mpv-container")).Fill().Background(ui.Hex("#000")).Children(func() {
				a.liveMPVStage(c)
			})
			return
		}

		if isCinemaFullscreen || isStationFullscreen || isVideoFullscreen {
			var activeWeb *mygo.WebView
			isCinema := false
			if isCinemaFullscreen {
				activeWeb = a.cinema.web
				isCinema = true
			} else if isStationFullscreen {
				activeWeb = a.stationWeb
			} else {
				activeWeb = a.videoWeb
			}
			if activeWeb != nil {
				ui.Box(c.Key("fullscreen-immersion-container")).Fill().Background(ui.Hex("#000")).Children(func() {
					ui.WebView(c, activeWeb).Fill()

					// 悬浮在右上角的常驻半透明退出全屏微胶囊（确保任何情况下均具备 100% 可用的退出通道）
					exitBtn := ui.ButtonBase(c.Key("floating-exit-fullscreen-btn")).Absolute().Top(14).Right(18).
						Height(32).PaddingX(12).Radius(16).Background(ui.RGBA(15, 18, 25, 0.75)).
						Border(1, ui.RGBA(255, 255, 255, 0.22)).AlignItems(ui.Center).Gap(6).FocusRing(false)
					exitBtn.Children(func() {
						ui.Text(c, "✕ 退出全屏 (ESC)").FontSize(12).FontWeight(600).TextColor(ui.Hex("#f1f5f9"))
					})
					if exitBtn.Clicked() {
						if isCinema {
							a.setCinemaFullscreen(false)
						}
						if a.win != nil && a.win.IsFullScreen() {
							a.win.SetFullScreen(false)
						}
						a.redraw()
					}
				})
				return
			}
		}

		// 挂载听书与随心小说 CENC 朗读音频引擎后台 WebView，确保 Windows 下音频输出平稳不被宿主挂起
		if a.audiobookWeb != nil && !a.audiobookWeb.IsDestroyed() {
			ui.Box(c.Key("ab-engine-web-host")).Absolute().Left(0).Top(0).Size(1, 1).Opacity(0.001).Clip().Children(func() {
				ui.WebView(c, a.audiobookWeb).Fill()
			})
		}

		page := ui.Row(c).Fill().AlignItems(ui.Stretch)
		page.Children(func() {
			if npOpen && npSettled {
				// Covered by Now Playing: not built, which would cost each
				// of its frames as much again as the stage itself. Where
				// it is scrolled is the app's (pageScroll, navScroll,
				// trackList), so it shows again as it was.
				return
			}
			side := ui.Column(c).Width(sidebarWidth).AlignSelf(ui.Stretch).MinHeight(0)
			if !c.Vibrancy() {
				side.Background(p.sidebar)
			}
			side.Children(func() {
				a.sidebar(c)
			})
			// Keyed, so that a popover of the sidebar opening or closing
			// keeps what the page and its bars hold, their edges' fades.
			ui.Box(c.Key("main")).Grow(1).Shrink(1).MinWidth(0).MinHeight(0).FillWidth().Clip().Background(p.bg).BorderWidth(0, 0, 0, 1).BorderColor(p.hairline).Children(func() {
				a.content(c)
				// The bars float over the page, which scrolls under them:
				// positioned, they paint over it.
				if !a.hideTopBar() {
					a.pageTop(c)
				}
				if !a.hidePlayerBar() {
					a.playerBar(c)
				}
			})
		})
		a.nowPlayingLayer(c, npOpen, npSettled)
		a.dramaFloatingMiniPlayer(c)
		a.playlistDrawer(c)
	})
	a.unifiedLoginModal(c)
	a.unifiedIdentityModal(c)
	a.firstRunIdentityModal(c)
	a.closeAppConfirmModal(c)
	a.playlistNameDialog(c)
	a.deletePlaylistDialog(c)
	a.songPropertiesDialog(c)
	if a.toast != "" {
		c.Toast(a.toast)
		a.toast = ""
	}
	a.syncWindows()
}

func (a *app) shortcuts(c *ui.Context) {
	// 短剧影院专属盲切快捷键 (Space暂停/播放, ←/→快退快进5秒, ↑/↓切集, F/双击全屏)
	if a.route.page != pageCinema && (a.dramaPlaying || (a.route.page == pageDramas && a.activeDramaTab == 1)) {
		c.OnShortcut(0, ui.KeySpace, a.toggleDramaPlay)
		c.OnShortcut(0, ui.KeyLeft, func() { a.dramaSeekRel(-5) })
		c.OnShortcut(0, ui.KeyRight, func() { a.dramaSeekRel(5) })
		c.OnShortcut(0, ui.KeyUp, a.dramaPrevEpisode)
		c.OnShortcut(0, ui.KeyDown, a.dramaNextEpisode)
		c.OnShortcut(0, ui.KeyF, func() {
			if a.win != nil {
				a.win.ToggleFullScreen()
				a.redraw()
			}
		})
	} else if a.route.page == pageCinema && a.cinemaMPV != nil && a.cinema.token != "" {
		c.OnShortcut(0, ui.KeySpace, a.cinemaMPV.TogglePause)
		c.OnShortcut(0, ui.KeyLeft, func() { a.cinemaMPV.SeekRelative(-5) })
		c.OnShortcut(0, ui.KeyRight, func() { a.cinemaMPV.SeekRelative(5) })
		c.OnShortcut(0, ui.KeyF, func() {
			a.setCinemaFullscreen(!(a.cinema.fullscreen || (a.win != nil && a.win.IsFullScreen())))
		})
	} else if a.route.page == pageDramas && a.stationCatalog != nil && a.stationCatalog.playbackReady {
		c.OnShortcut(0, ui.KeySpace, a.stationPauseResume)
		c.OnShortcut(0, ui.KeyLeft, func() { a.stationMediaCommand("seek", a.stationCatalog.playbackMetrics.CurrentTime-5) })
		c.OnShortcut(0, ui.KeyRight, func() { a.stationMediaCommand("seek", a.stationCatalog.playbackMetrics.CurrentTime+5) })
	}
	// The side buttons of a mouse, the keys of keyboards that have them
	// and swipes between pages, and the keys of Music.
	c.OnShortcut(0, ui.KeyBack, a.back)
	c.OnShortcut(0, ui.KeyForward, a.goForward)
	c.OnShortcut(ui.Cmd, ui.KeyBracketLeft, a.back)
	c.OnShortcut(ui.Cmd, ui.KeyBracketRight, a.goForward)
	c.OnShortcut(ui.Cmd, ui.KeyF, func() {
		a.nowPlaying = false
		a.searchBox.Focus(c)
	})
	if a.win != nil && a.win.IsFullScreen() {
		c.OnShortcut(0, ui.KeyEscape, func() {
			if a.route.page == pageCinema && a.cinema.fullscreen {
				a.setCinemaFullscreen(false)
				return
			}
			a.win.SetFullScreen(false)
			a.redraw()
		})
	}
	if a.mtvPlaying {
		c.OnShortcut(0, ui.KeyEscape, func() {
			a.stopVideo()
			a.mtvPlaying = false
		})
	}
	if a.nowPlaying {
		c.OnShortcut(0, ui.KeyEscape, func() { a.nowPlaying = false })
		// ⌘ and a number choose Now Playing's tab of that place.
		if a.pl.Current() != nil {
			for i, t := range a.npTabs() {
				c.OnShortcut(ui.Cmd, ui.Key1+ui.Key(i), func() { a.choosePane(t.pane) })
			}
		}
	}
}

// go opens a page, remembering the one before for the back button, and
// closes Now Playing over it, though it is the page open.
func (a *app) open(r route) {
	a.nowPlaying = false
	if r == a.route {
		return
	}
	// 多任务协同：离开剧场切到音乐、搜索、歌单页面时，短剧不杀进程，无缝自动降级为右下角画中画 (PiP) 模式
	if a.dramaPlaying {
		a.dramaMiniPiP = true
	} else if a.svPlaying {
		a.stopVideo()
	}
	if r.page != pageMusicMtv && a.mtvPlaying {
		a.mtvPlaying = false
		a.stopVideo()
	}
	a.history, a.forward = append(a.history, a.route), nil
	a.show(r)
}

// show shows the page of r.
func (a *app) show(r route) {
	if a.route.page == pageCinema && r.page != pageCinema {
		a.leaveCinema()
	}
	if a.route.page == pageDramas && r.page != pageDramas && !a.dramaPlaying {
		a.cancelStationPlayback()
	}
	a.route = r
	if r.page == pageSearch {
		a.query, a.searched = r.query, r
	}
	a.load(r)
}

// load loads what the page of r shows, unless it has.
func (a *app) load(r route) {
	switch r.page {
	case pageHome:
		if len(a.serverCharts) == 0 && !a.homeLoading {
			a.loadHome()
		} else {
			a.freshenHome()
		}
	case pagePlaylist:
		a.loadPlaylist(r.id, false)
	case pageSearch:
		a.loadSearch(r, false)
	case pageArtist:
		a.loadArtist(r.id)
	case pageAlbum:
		a.loadAlbum(r.id)
	case pageUser:
		a.loadUser(r.id)
	case pagePodcast:
		a.loadPodcast(r.id)
	case pagePodcasts:
		a.loadPodcastTab()
	case pageLocal:
		if len(a.localTracks) == 0 && !a.localScanning {
			a.scanLocalDirs()
		}
	case pageMusicSwipe:
		if a.searchCat == "" {
			a.searchCat = "每日推荐"
		}
		if len(a.catPlaylists[a.searchCat]) == 0 && !a.catLoading {
			a.loadCategoryPlaylists(a.searchCat)
		}
	case pageCinema:
		if a.cinema.endpoint == vcp.GetStationEndpoint() {
			a.loadCinema(1, false)
		} else {
			a.ensureCinema()
		}
	case pageMusicMtv:
		if len(a.mtvList) == 0 && !a.mtvLoading {
			a.loadMusicMtv()
		}
	case pageAudiobook:
		if a.audiobookCategory == "" {
			a.audiobookCategory = "全部"
		}
		if len(a.audiobookItems) == 0 && !a.audiobookLoading {
			a.loadAudiobook()
		}
	case pageNovel:
		if a.novelCategory == "" {
			a.novelCategory = "全部"
		}
		if len(a.novelItems) == 0 && !a.novelLoading {
			a.loadNovel()
		}
	case pageNodeBoard:
		a.nodeTab = 0
	case pageNodeStorage, pageNodeEarnings:
		a.nodeTab = 1
	}
}

// back goes to the page before, as the back button of a mouse does, or
// closes Now Playing, which covers the pages.
func (a *app) back() {
	if a.nowPlaying {
		a.nowPlaying = false
		return
	}
	if len(a.history) == 0 {
		return
	}
	a.forward = append(a.forward, a.route)
	r := a.history[len(a.history)-1]
	a.history = a.history[:len(a.history)-1]
	a.show(r)
}

// goForward goes to the page back left, as the forward button of a mouse
// does.
func (a *app) goForward() {
	if len(a.forward) == 0 {
		return
	}
	a.history = append(a.history, a.route)
	r := a.forward[len(a.forward)-1]
	a.forward = a.forward[:len(a.forward)-1]
	a.nowPlaying = false
	a.show(r)
}

var (
	navColorHall    = ui.RGB(16, 185, 129)  // 翡翠绿 (Emerald) - 音乐大馆
	navColorSwipe   = ui.RGB(139, 92, 246)  // 潮酷紫 (Purple) - 沉浸刷歌
	navColorMtv     = ui.RGB(6, 182, 212)   // 影视动感青 (Cyan) - 音乐 MTV
	navColorAudio   = ui.RGB(245, 158, 11)  // 琥珀暖金 (Amber) - 智能听书
	navColorNovel   = ui.RGB(16, 149, 107)  // 文墨雅致翠 (Jade) - 随心小说

	navColorHeart   = ui.RGB(239, 68, 68)   // 炽热心跳红 (Red) - 我喜欢的音乐
	navColorHistory = ui.RGB(2, 132, 199)   // 时光琉璃青 (Sky) - 最近播放 / 最近阅读
	navColorLocal   = ui.RGB(100, 116, 139) // 沉静冷钢灰 (Slate) - 本地音乐

	navColorVod     = ui.RGB(236, 72, 153)  // 极光粉紫 (Pink) - 视界中心
	navColorNode    = ui.RGB(20, 184, 166)  // 科技青 (Teal) - 边缘节点
)

func (a *app) sidebar(c *ui.Context) {
	// 侧边栏顶部高度与主界面顶栏高度对齐，为左上角提供舒适的窗口拖拽手柄
	top := float32(14)
	if c.TitleBar().Left > 0 {
		top = topBar(c) + 4
	}
	// Where nothing in it takes the press, the sidebar moves the window, as
	// the title bar it reaches up into would.
	ui.Column(c).Fill().Padding(top, 14, 14, 14).Gap(4).DragWindow().Children(func() {
		// 用户头像与身份卡入口（紧贴顶部）
		a.sidebarUserHeader(c)

		ui.Scroll(c.Key("nav")).TrackScroll(&a.navScroll).Grow(1).MinHeight(0).Margin(0, -6).Padding(0, 6).Gap(3).Children(func() {
			// 专区 1: 音乐视界 (MUSIC) - 全面深度对齐手机端 5 大频道 + 音乐二级栏目
			a.navSectionHeader(c, "音乐视界", "MUSIC", navColorHall)
			a.musicHallNavGroup(c)
			a.navItem(c, iconDisc, "精选歌单", route{page: pageMusicSwipe}, navColorSwipe)
			a.navItem(c, iconFilm, "音乐 MTV", route{page: pageMusicMtv}, navColorMtv)
			a.navItem(c, iconHeadset, "智能听书", route{page: pageAudiobook}, navColorAudio)
			a.navItem(c, iconBookOpen, "随心小说", route{page: pageNovel}, navColorNovel)
			if a.searched.query != "" {
				a.navItem(c, iconSearch, "搜索："+a.searched.query, a.searched, navColorHall)
			}

			// 专区 2: 我的资产 (MY LIBRARY) - 云端与本地资产统一归集
			a.navSectionHeader(c, "我的资产", "MY LIBRARY", navColorHeart)
			a.navItem(c, iconHeartFill, "我喜欢的音乐", route{page: pageFavorites}, navColorHeart)
			a.navItem(c, iconClock, "最近播放 / 最近阅读", route{page: pageHistory}, navColorHistory)
			a.localNavGroup(c)
			a.myPlaylists(c, "自建歌单", a.mine, true, &a.mineCollapsed)
			a.myPlaylists(c, "收藏歌单", a.saved, false, &a.savedCollapsed)

			// 专区 3: 视界中心 (Video & Live)
			a.navSectionHeader(c, "视界中心", "VOD·LIVE", navColorVod)
			a.navItem(c, iconClapperboard, "微短剧场", route{page: pageDramas}, navColorVod)
			a.navItem(c, iconBroadcast, "高清直播", route{page: pageLive}, navColorVod)
			a.navItem(c, iconMic, "全球电台", route{page: pageVoiceRoom}, navColorVod)
			a.navItem(c, iconTv, "影视大厅", route{page: pageCinema}, navColorVod)

			// 专区 4: 共享加速 (EDGE)
			a.navSectionHeader(c, "共享加速", "EDGE", navColorNode)
			a.navItem(c, iconServer, "节点工作台", route{page: pageNodeBoard}, navColorNode)
			a.navItem(c, iconFolder, "空间与收益", route{page: pageNodeStorage}, navColorNode)
		})

		// What plays, as a card at the foot of the sidebar, over who listens.
		if tr := a.pl.Current(); tr != nil && !a.hidePlayerBar() {
			a.sidebarNowPlaying(c, tr)
		}
		a.accountRow(c)
	})
}

func (a *app) navSectionHeader(c *ui.Context, label string, tag string, tagColor ui.Color) {
	p := a.pal
	ui.Row(c.Key("sec-"+label)).AlignItems(ui.Center).Margin(16, 8, 5, 8).Gap(8).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(700).TextColor(p.text.Alpha(0.65))
		if tag != "" {
			ui.Box(c).Padding(1, 6, 1, 6).Radius(4).Background(tagColor.Alpha(0.12)).Border(0.8, tagColor.Alpha(0.3)).Children(func() {
				ui.Text(c, tag).FontSize(12).FontWeight(700).TextColor(tagColor)
			})
		}
	})
}

func (a *app) navItem(c *ui.Context, icon *ui.SVG, label string, r route, itemColor ui.Color) {
	p := a.pal
	selected := a.route.page == r.page && !a.nowPlaying
	b := ui.ButtonBase(c.Key(label)).Height(35).PaddingX(8).Gap(8).Radius(8).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false)
	
	bg := ui.Transparent
	border := ui.Transparent
	switch {
	case selected:
		bg = itemColor.Alpha(0.12)
		border = itemColor.Alpha(0.25)
	case b.Hovered():
		bg = itemColor.Alpha(0.06)
	}
	b.Background(b.AnimateColor("bg", bg, ui.Animation{Duration: 120 * time.Millisecond}))
	if selected {
		b.Border(1, border)
	}

	textColor := p.text
	iconColor := itemColor.Mix(p.text, 0.4)
	fontWeight := 500
	if selected {
		textColor = itemColor
		iconColor = itemColor
		fontWeight = 700
	}

	b.Children(func() {
		// 左侧高光垂直指示条 (Active Indicator)
		if selected {
			ui.Box(c).Width(3.5).Height(16).Radius(2).Background(itemColor)
		} else {
			ui.Box(c).Width(3.5).Height(16) // 透明占位，保证所有栏目图标对齐
		}

		ui.Icon(c, icon).Size(17, 17).TextColor(iconColor)
		ui.Text(c, label).FontSize(13.5).FontWeight(fontWeight).TextColor(textColor)
	})
	if b.Clicked() {
		a.open(r)
	}
}

func (a *app) musicHallNavGroup(c *ui.Context) {
	p := a.pal
	selectedParent := a.route.page == pageHome && !a.nowPlaying

	b := ui.ButtonBase(c.Key("nav-music-hall")).Height(35).PaddingX(8).Gap(8).Radius(8).
		AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Role(ui.RoleDisclosure).Label("音乐大馆")

	bg := ui.Transparent
	border := ui.Transparent
	if selectedParent {
		bg = navColorHall.Alpha(0.12)
		border = navColorHall.Alpha(0.25)
	} else if b.Hovered() {
		bg = navColorHall.Alpha(0.06)
	}
	b.Background(b.AnimateColor("bg", bg, ui.Animation{Duration: 120 * time.Millisecond}))
	if selectedParent {
		b.Border(1, border)
	}

	textColor := p.text
	iconColor := navColorHall.Mix(p.text, 0.4)
	fontWeight := 500
	if selectedParent {
		textColor = navColorHall
		iconColor = navColorHall
		fontWeight = 700
	}

	b.Children(func() {
		if selectedParent {
			ui.Box(c).Width(3.5).Height(16).Radius(2).Background(navColorHall)
		} else {
			ui.Box(c).Width(3.5).Height(16)
		}
		ui.Icon(c, iconHome).Size(17, 17).TextColor(iconColor)
		ui.Text(c, "音乐大馆").FontSize(13.5).FontWeight(fontWeight).TextColor(textColor).Grow(1)
		arrow := iconDown
		if a.musicSubCollapsed {
			arrow = iconForward
		}
		ui.Icon(c, arrow).Size(12, 12).TextColor(p.faint)
	})

	if b.Clicked() {
		if a.route.page != pageHome {
			a.open(route{page: pageHome})
		} else {
			a.musicSubCollapsed = !a.musicSubCollapsed
		}
	}

	if !a.musicSubCollapsed {
		type musicSubItem struct {
			r     route
			label string
			icon  *ui.SVG
		}
		items := []musicSubItem{
			{route{page: pageSleepRelax}, "助眠解压", iconHeadset},
			{route{page: pageKnowledge}, "知识百科", iconBookOpen},
			{route{page: pageMusicLive}, "音乐现场", iconSparkle},
		}
		for _, item := range items {
			subSelected := a.route.page == item.r.page && !a.nowPlaying
			sub := ui.ButtonBase(c.Key(fmt.Sprintf("nav-music-sub-%d", item.r.page))).Height(28).Padding(0, 10, 0, 26).Gap(8).
				Radius(7).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(item.label)

			subBg := ui.Transparent
			if subSelected {
				subBg = navColorHall.Alpha(0.10)
			} else if sub.Hovered() {
				subBg = p.hover
			}
			sub.Background(subBg)

			subText := p.muted
			subIcon := p.faint
			subWeight := 500
			if subSelected {
				subText = navColorHall
				subIcon = navColorHall
				subWeight = 700
			} else if sub.Hovered() {
				subText = p.text
				subIcon = p.muted
			}

			sub.Children(func() {
				ui.Icon(c, item.icon).Size(13, 13).TextColor(subIcon)
				ui.Text(c, item.label).FontSize(12.5).FontWeight(subWeight).TextColor(subText).SingleLine()
			})
			if sub.Clicked() {
				a.open(item.r)
			}
		}
	}
}

func (a *app) localNavGroup(c *ui.Context) {
	p := a.pal
	selectedParent := a.route.page == pageLocal && !a.nowPlaying

	b := ui.ButtonBase(c.Key("nav-local-music")).Height(35).PaddingX(8).Gap(8).Radius(8).
		AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Role(ui.RoleDisclosure).Label("本地音乐")

	bg := ui.Transparent
	border := ui.Transparent
	if selectedParent {
		bg = navColorLocal.Alpha(0.12)
		border = navColorLocal.Alpha(0.25)
	} else if b.Hovered() {
		bg = navColorLocal.Alpha(0.06)
	}
	b.Background(b.AnimateColor("bg", bg, ui.Animation{Duration: 120 * time.Millisecond}))
	if selectedParent {
		b.Border(1, border)
	}

	textColor := p.text
	iconColor := navColorLocal.Mix(p.text, 0.4)
	fontWeight := 500
	if selectedParent {
		textColor = navColorLocal
		iconColor = navColorLocal
		fontWeight = 700
	}

	b.Children(func() {
		if selectedParent {
			ui.Box(c).Width(3.5).Height(16).Radius(2).Background(navColorLocal)
		} else {
			ui.Box(c).Width(3.5).Height(16)
		}

		ui.Icon(c, iconFolder).Size(17, 17).TextColor(iconColor)
		ui.Text(c, "本地音乐").FontSize(13.5).FontWeight(fontWeight).TextColor(textColor).Grow(1)
		arrow := iconDown
		if a.localCollapsed {
			arrow = iconForward
		}
		ui.Icon(c, arrow).Size(12, 12).TextColor(p.faint)
	})

	if b.Clicked() {
		if a.route.page != pageLocal {
			a.open(route{page: pageLocal})
		} else {
			a.localCollapsed = !a.localCollapsed
		}
	}

	if !a.localCollapsed {
		type subItem struct {
			tab   int
			label string
			icon  *ui.SVG
		}
		subItems := []subItem{
			{0, "全部单曲", iconNote},
			{4, "最新添加", iconDaily},
			{2, "按歌手", iconUser},
			{1, "按专辑", iconNote},
			{3, "按文件夹", iconFolder},
		}

		for _, item := range subItems {
			subKey := fmt.Sprintf("nav-local-tab-%d", item.tab)
			subSelected := selectedParent && a.localTab == item.tab && a.localFilterType == ""
			sub := ui.ButtonBase(c.Key(subKey)).Height(28).Padding(0, 10, 0, 26).Gap(8).
				Radius(7).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(item.label)

			subBg := ui.Transparent
			if subSelected {
				subBg = p.press
			} else if sub.Hovered() {
				subBg = p.hover
			}
			sub.Background(sub.AnimateColor("bg", subBg, ui.Animation{Duration: 120 * time.Millisecond}))
			subTextColor := p.muted
			subIconColor := p.faint
			if subSelected {
				subTextColor = p.text
				subIconColor = p.accent
			}

			sub.Children(func() {
				ui.Icon(c, item.icon).Size(13, 13).TextColor(subIconColor)
				ui.Text(c, item.label).FontSize(12.5).FontWeight(500).TextColor(subTextColor)
			})

			if sub.Clicked() {
				a.localTab = item.tab
				a.localFilterType = ""
				a.localFilterName = ""
				a.localFilterSongs = nil
				if a.route.page != pageLocal {
					a.open(route{page: pageLocal})
				}
			}
		}
	}
}

func (a *app) sidebarNowPlaying(c *ui.Context, tr *netease.Track) {
	p := a.pal
	card := ui.ButtonBase(c.Key("np-card")).Gap(10).Padding(8).Radius(12).AlignItems(ui.Center).FocusRing(false).Label("正在播放")
	bg := p.hover
	if card.Hovered() {
		bg = p.press
	}
	card.Background(card.AnimateColor("bg", bg, ui.Animation{Duration: 120 * time.Millisecond}))
	card.Children(func() {
		a.cover(c, tr.Album.PicURL, 96, 40, 6).Shadow(0, 2, 6, 0, p.cardShade)
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, tr.Name).FontSize(12.5).FontWeight(600).SingleLine()
			a.artistLinks(c, tr, p.muted, p.text).FontSize(12).SingleLine()
		})
	})
	if card.Clicked() {
		a.nowPlaying = true
	}
}

// playerBarHeight is the height of the player along the foot of the pages.
const playerBarHeight = 84

// pageGap is the room between the bar over a page and its content.
const (
	pageGap        = 12
	musicBarHeight = float32(48)
)

func (a *app) isMusicPage() bool {
	switch a.route.page {
	case pageHome, pageDaily, pageCharts, pagePlaylist, pageSearch, pageFM, pageArtist, pageAlbum, pageUser, pagePodcast, pagePodcasts, pageLocal, pageMusicSwipe, pageMusicMtv, pageHistory, pageAudiobook, pageNovel:
		return true
	default:
		return false
	}
}

// insets returns the room the bars over a page take at its top and its
// bottom: pages pad their content by it, and scroll under the bars.
func (a *app) insets(c *ui.Context) (top, bottom float32) {
	if a.hideTopBar() {
		top = 0
	} else {
		top = topBar(c)
		if runtime.GOOS == "darwin" {
			top += topEdgePad
		}
	}
	if a.hidePlayerBar() {
		return top, 0
	}
	return top, playerBarHeight
}

// hideTopBar reports whether the top global search bar should be suppressed,
// e.g., when the user is playing MTV or video content, allowing full-screen immersion.
func (a *app) hideTopBar() bool {
	if a.mtvPlaying {
		return true
	}
	if a.win != nil && a.win.IsFullScreen() && (a.dramaPlaying || a.svPlaying || a.mtvPlaying) {
		return true
	}
	return false
}

// hidePlayerBar reports whether the bottom music player bar should be suppressed,
// e.g., when the user is inside the Short Drama theater or playing video content,
// preventing visual clutter and confusion between music and video controls.
func (a *app) hidePlayerBar() bool {
	// 在音乐大馆、精选歌单、我喜欢的音乐、最近播放、听书、小说、歌单等核心音乐页面，底栏播控条绝对常驻浮现
	if a.route.page == pageHome || a.route.page == pageFavorites || a.route.page == pageHistory ||
		a.route.page == pagePlaylist || a.route.page == pageAlbum || a.route.page == pageArtist ||
		a.route.page == pageCharts || a.route.page == pageAudiobook || a.route.page == pageNovel {
		return false
	}
	// 在全屏视频、短视频、短剧场、沉浸刷歌、MTV、或视频直播/影视播放中自动隐藏底部音乐状态条
	if a.route.page == pageShortVideos || a.route.page == pageDramas || a.route.page == pageMusicMtv || a.route.page == pageMusicSwipe {
		return true
	}
	if a.dramaPlaying || a.svPlaying || a.mtvPlaying {
		return true
	}
	if a.route.page == pageLive && (a.live.selected != nil || a.live.token != "") {
		return true
	}
	if a.route.page == pageCinema && (a.cinema.selected != nil || a.cinema.token != "") {
		return true
	}
	return false
}

// handleSpace toggles play/pause for the active media context (drama video in theater mode, or music).
func (a *app) handleSpace() {
	if a.route.page == pageDramas && (a.activeDramaTab == 1 || a.dramaPlaying) {
		a.toggleDramaPlay()
		return
	}
	if a.route.page == pageDramas {
		if a.stationCatalog != nil && a.stationCatalog.playbackReady {
			a.startStationPlayback()
		}
		return // Space never initiates an unauthenticated media preparation.
	}
	if a.route.page == pageShortVideos && a.svPlaying {
		return
	}
	if a.audiobookPlaying {
		a.toggleAudiobookPlay()
		return
	}
	if a.route.page == pageLive && a.live.selected != nil && a.cinemaMPV != nil {
		if a.live.paused {
			a.stopOtherAudioSources("live")
		}
		a.cinemaMPV.TogglePause()
		return
	}
	if a.radio.playing != nil && a.cinemaMPV != nil {
		if a.radio.paused {
			a.stopOtherAudioSources("radio")
		}
		a.cinemaMPV.TogglePause()
		return
	}
	a.pl.TogglePlay()
}

// topEdgePad is the room the edge over a page leaves below the strip, on
// macOS.
const topEdgePad = 6

// buttonsHeight is the height of the window buttons off macOS, which fill
// the edge over a page.
const buttonsHeight = topBarHeight + topEdgePad

// topBar returns the height of the strip along the top of the window, as
// tall as the window buttons and the room above and below them, which
// what sits in it centers on.
func topBar(c *ui.Context) float32 {
	if runtime.GOOS != "darwin" {
		// The whole edge, which the buttons fill: what sits in the strip
		// centers on their glyphs.
		return buttonsHeight
	}
	return max(c.TitleBar().Height, topBarHeight)
}

// topBarHeight is the least height of the strip along the top.
const topBarHeight = 40

// startMark marks where a page's content starts, first in what scrolls:
// once it has moved up, content is under the bar at the top.
func (a *app) startMark(c *ui.Context) {
	b := ui.Box(c.Key("start-mark")).Height(0).Bounds()
	if b.W > 0 {
		top, _ := a.insets(c)
		a.underTop = b.Y < top+pageGap-0.5
	}
}

// endMark marks where a page's content ends, last in what scrolls: while it
// is below the top of the player, content is under the player.
func (a *app) endMark(c *ui.Context) {
	b := ui.Box(c.Key("end-mark")).Height(0).Bounds()
	if b.W > 0 {
		_, h := c.Size()
		_, bottom := a.insets(c)
		a.underBottom = b.Y > h-bottom+0.5
	}
}

// edgeShown returns how much of a scroll edge shows over el: fully while
// content is under its bar, and none at rest, as AppKit shows its edges.
func edgeShown(el ui.Element, under bool) float32 {
	target := float32(0)
	if under {
		target = 1
	}
	return el.AnimateTo("shown", target, ui.Animation{Duration: 180 * time.Millisecond})
}

// pageTop is the title bar strip along the top of the window, frosting what scrolls under
// it and providing the window dragging surface.
func (a *app) pageTop(c *ui.Context) {
	top := topBar(c)
	p := a.pal

	// 1. 全局窗口全宽底层拖拽把手 (无论页面滚动状态如何，顶层整条始终具备稳固的拖拽移动能力)
	ui.Box(c.Key("top-window-drag-layer")).Absolute().Top(0).Left(0).Right(0).Height(top).DragWindow()

	// 2. 内容上滚时的毛玻璃半透明层
	edge := ui.Box(c.Key("top-edge")).Absolute().Top(0).Left(0).Right(0).Height(top).DragWindow().
		Material(glass.ScrollEdge{Hard: true, Background: p.bg})
	edge.Opacity(edgeShown(edge, a.underTop))

	// 3. 顶栏操作区：左侧前进后退 + 居中精致搜索小胶囊 + 搜索框右侧全域拖拽把手
	rightPad := float32(16)
	if c.TitleBar().Right > rightPad {
		rightPad = c.TitleBar().Right
	}
	ui.Row(c.Key("top-bar-row")).Absolute().Top(0).Left(16).Right(rightPad).Height(top).AlignItems(ui.Center).Gap(14).DragWindow().Children(func() {
		// 返回与前进按钮
		ui.Row(c.Key("top-nav-btns")).AlignItems(ui.Center).Gap(4).Children(func() {
			back := iconButton(c.Key("back"), iconBack, 17, a.pal.muted, "返回").Disabled(len(a.history) == 0)
			if len(a.history) == 0 {
				back.Opacity(0.35)
			}
			if back.Clicked() {
				a.back()
			}
			if len(a.forward) > 0 {
				if iconButton(c.Key("forward"), iconForward, 17, a.pal.muted, "前进").Clicked() {
					a.goForward()
				}
			}
		})

		// 沉浸小说阅读模式或全屏歌词模式下不展示搜索胶囊
		if a.novelReaderOpen || a.nowPlaying {
			ui.Box(c.Key("top-drag-filler")).Grow(1).Height(top).DragWindow()
			return
		}

		// Alger 风格精致小胶囊搜索框 (宽 280px, 高 28px)
		focused := c.Focused(a.topSearchBox)
		searchBg := p.card
		borderColor := p.hairline
		if focused {
			searchBg = p.bg
			borderColor = p.accent
		}

		searchWrap := ui.Row(c.Key("compact-search-wrap")).Width(280).Height(28).Padding(0, 10, 0, 10).
			Gap(8).Radius(14).Background(searchBg).Border(1, borderColor).AlignItems(ui.Center)
		if focused {
			searchWrap.Shadow(0, 0, 0, 2, p.accent.Alpha(0.2))
		}
		searchWrap.Children(func() {
			iconCol := p.muted
			if focused {
				iconCol = p.accent
			}
			ui.Icon(c, iconSearch).Size(13, 13).TextColor(iconCol)

			placeholder := "搜索音乐、歌手、歌单..."
			if len(a.hotSearches) > 0 && a.hotSearches[0].SearchWord != "" {
				placeholder = a.hotSearches[0].SearchWord
			}

			in := ui.TextInputBase(c.Key("compact-search-input"), &a.query).
				Placeholder(placeholder).
				FontSize(12).Label("搜索").Grow(1).MinWidth(0)
			in.Bind(&a.topSearchBox)
			if in.Submitted() {
				val := strings.TrimSpace(a.query)
				if val == "" && placeholder != "搜索音乐、歌手、歌单..." {
					val = placeholder
					a.query = val
				}
				a.search(val)
			}

			if a.query != "" {
				if iconButton(c.Key("compact-search-clear"), iconX, 10, p.muted, "清空").Size(16, 16).Clicked() {
					a.query = ""
					a.search("")
				}
			}
		})

		// 4. 关键：搜索框右侧直到系统窗口控制按钮的所有宽广空白区域（全域拖拽手柄）
		ui.Box(c.Key("top-bar-drag-spacer")).Grow(1).Height(top).DragWindow()
	})
}

func (a *app) content(c *ui.Context) {
	// A new page starts at its top. Not as it is opened: a control in a
	// list, as a page's tabs in its header, opens it as the list builds.
	if a.scrolled != a.route {
		a.trackList, a.pageScroll, a.scrolled = ui.ListState{}, ui.ScrollState{}, a.route
	}
	// Pages mark where their content is, as they scroll.
	a.underTop, a.underBottom = false, false
	switch a.route.page {
	case pageHome:
		a.homePage(c)
	case pageDaily:
		a.dailyPage(c)
	case pageCharts:
		a.chartsPage(c)
	case pagePlaylist:
		a.playlistPage(c)
	case pageSearch:
		a.searchPage(c)
	case pageFM:
		a.fmPage(c)
	case pageArtist:
		a.artistPage(c)
	case pageAlbum:
		a.albumPage(c)
	case pageUser:
		a.userPage(c)
	case pagePodcast:
		a.podcastPage(c)
	case pagePodcasts:
		a.podcastsPage(c)
	case pageLocal:
		a.localPage(c)
	case pageMusicSwipe:
		a.musicSwipePage(c)
	case pageMusicMtv:
		a.musicMtvPage(c)
	case pageAudiobook:
		a.audiobookPage(c)
	case pageNovel:
		a.novelPage(c)
	case pageHistory:
		a.historyPage(c)
	case pageFavorites:
		a.favoritesPage(c)
	case pageSleepRelax:
		a.sleepRelaxPage(c)
	case pageKnowledge:
		a.knowledgePage(c)
	case pageMusicLive:
		a.musicLivePage(c)
	// 视界中心 (Video & Live)
	case pageDramas:
		a.dramasPage(c)
	case pageShortVideos:
		a.shortVideosPage(c)
	case pageLive:
		a.livePage(c)
	case pageVoiceRoom:
		a.voiceRoomPage(c)
	case pageCinema:
		a.cinemaPage(c)
	// 边缘节点 (Cloud Node)
	case pageNodeBoard:
		a.nodeBoardPage(c)
	case pageNodeStorage:
		a.nodeStoragePage(c)
	case pageNodeEarnings:
		a.nodeEarningsPage(c)
	}
}

// centered shows a message, with a retry button if retry is set: what a
// page shows in place of what failed to load.
func (a *app) centered(c *ui.Context, err string, retry func()) {
	top, bottom := a.insets(c)
	ui.Column(c).Grow(1).Padding(top, 0, bottom, 0).Center().Gap(12).Children(func() {
		ui.Text(c, err).TextColor(a.pal.muted).FontSize(13)
		if retry != nil && ui.Button(c, "重试").Clicked() {
			retry()
		}
	})
}

// Loading what the pages show.

func musicTrackToTrack(mt vcp.MusicTrack) netease.Track {
	var id int64
	if n, err := strconv.ParseInt(mt.TrackID, 10, 64); err == nil && n > 0 {
		id = n
	} else {
		h := int64(0)
		for _, ch := range mt.TrackID {
			h = h*31 + int64(ch)
		}
		if h < 0 {
			h = -h
		}
		id = h
	}
	return netease.Track{
		ID:       id,
		Name:     mt.Title,
		Artists:  []netease.Artist{{Name: mt.Artist}},
		Album:    netease.Album{Name: mt.Album, PicURL: mt.CoverURL},
		Duration: mt.DurationMs,
	}
}

//go:embed recommend_seed.json
var embeddedRecommendSeedJSON []byte

func loadEmbeddedRecommendSeed() []netease.Track {
	var raw []vcp.MusicTrack
	if err := json.Unmarshal(embeddedRecommendSeedJSON, &raw); err != nil || len(raw) == 0 {
		return nil
	}
	out := make([]netease.Track, 0, len(raw))
	for _, mt := range raw {
		out = append(out, musicTrackToTrack(mt))
	}
	return out
}

func (a *app) activeNodeAddress() string {
	if a.nodeService != nil && a.nodeService.activeIdentity != nil {
		return strings.TrimSpace(a.nodeService.activeIdentity.Address)
	}
	return ""
}

func (a *app) loadHome() {
	a.homeLoading, a.homeErr = true, ""
	if len(a.recommendTracks) == 0 {
		if seed := loadEmbeddedRecommendSeed(); len(seed) > 0 {
			a.recommendTracks = seed
		}
	}
	if a.listeningModeCategory == "" {
		a.listeningModeCategory = "全部"
	}
	at := time.Now()
	signedIn := a.profile != nil
	didAddr := a.activeNodeAddress()

	// 并发拉取网关 DID 个性推荐流与 32 场景听歌频道
	go func() {
		slot, recTracks, errRec := vcp.FetchRecommendFeed(didAddr, 30)
		modes, errModes := vcp.FetchListeningModes()
		a.post(func() {
			if errRec == nil && len(recTracks) > 0 {
				converted := make([]netease.Track, 0, len(recTracks))
				for _, rt := range recTracks {
					converted = append(converted, musicTrackToTrack(rt))
				}
				a.recommendTracks = converted
				a.recommendTimeSlot = slot
			}
			if errModes == nil && len(modes) > 0 {
				a.listeningModes = modes
			}
		})
	}()

	// 并发异步拉取精选歌单、每日歌曲与推荐歌单，保证音乐馆内容丰富完整
	go func() {
		featured, _ := netease.FeaturedPlaylists(30)
		charts, _ := netease.Charts()
		daily, _ := netease.DailySongs()
		var rec []netease.Playlist
		if signedIn {
			rec, _ = netease.RecommendedPlaylists()
		}
		a.post(func() {
			if len(featured) > 0 {
				a.featured = featured
			}
			if len(charts) > 0 {
				a.charts = charts
			}
			if len(daily) > 0 {
				a.daily = daily
			}
			if len(rec) > 0 {
				a.recPlaylists = rec
			}
		})
	}()

	// 并发拉取服务端统一网关 16 大官方权威大榜与精选专线音轨
	go func() {
		charts, err := vcp.FetchCharts()
		if err != nil || len(charts) == 0 {
			log.Printf("❌ [MusicGateway] FetchCharts error: %v", err)
			a.post(func() {
				a.homeLoading = false
				if len(a.featured) == 0 && len(a.serverCharts) == 0 {
					a.homeErr = "无法连接服务端音乐网关，请检查网络"
				}
			})
			return
		}

		activeID := a.activeServerChartID
		if activeID == "" {
			activeID = charts[0].ID
		}

		log.Printf("⚡ [MusicGateway] Loading chart tracks for %s (fetched %d charts)", activeID, len(charts))
		sTracks, errTracks := vcp.FetchChartTracks(activeID, 1, 50)
		var converted []netease.Track
		if errTracks == nil {
			for _, st := range sTracks {
				converted = append(converted, musicTrackToTrack(st))
			}
		} else {
			log.Printf("❌ [MusicGateway] FetchChartTracks error: %v", errTracks)
		}

		log.Printf("⚡ [MusicGateway] Successfully loaded %d tracks for %s", len(converted), activeID)
		a.post(func() {
			a.homeLoading = false
			a.serverCharts = charts
			a.activeServerChartID = activeID
			a.serverChartTracks = converted
			a.homeAt = at
		})
	}()
}

func (a *app) refreshRecommendFeed(autoPlay bool) {
	if a.recommendLoading {
		return
	}
	a.recommendLoading = true
	didAddr := a.activeNodeAddress()
	go func() {
		slot, recTracks, err := vcp.FetchRecommendFeed(didAddr, 30)
		a.post(func() {
			a.recommendLoading = false
			if err != nil || len(recTracks) == 0 {
				return
			}
			converted := make([]netease.Track, 0, len(recTracks))
			for _, rt := range recTracks {
				converted = append(converted, musicTrackToTrack(rt))
			}
			a.recommendTracks = converted
			a.recommendTimeSlot = slot
			if autoPlay && len(converted) > 0 {
				a.pl.PlayQueue(converted, 0)
			}
		})
	}()
}

func (a *app) playListeningMode(mode vcp.ListeningMode) {
	if a.listeningModeLoading {
		return
	}
	a.activeListeningModeID = mode.ID
	a.listeningModeLoading = true
	a.toast = "正在打开「" + mode.Title + "」频道..."
	go func() {
		tracks, err := vcp.FetchModeTracks(mode.ID, true, 40)
		a.post(func() {
			a.listeningModeLoading = false
			if err != nil || len(tracks) == 0 {
				a.toast = "加载「" + mode.Title + "」频道失败"
				return
			}
			converted := make([]netease.Track, 0, len(tracks))
			for _, mt := range tracks {
				converted = append(converted, musicTrackToTrack(mt))
			}
			a.pl.PlayQueue(converted, 0)
			a.toast = fmt.Sprintf("正在播放「%s」(%d 首)", mode.Title, len(converted))
		})
	}()
}

func (a *app) selectServerChart(chartID string) {
	if a.activeServerChartID == chartID && len(a.serverChartTracks) > 0 {
		return
	}
	a.activeServerChartID = chartID
	a.serverChartLoading = true
	go func() {
		sTracks, err := vcp.FetchChartTracks(chartID, 1, 50)
		var converted []netease.Track
		if err == nil {
			for _, st := range sTracks {
				converted = append(converted, musicTrackToTrack(st))
			}
		}
		a.post(func() {
			a.serverChartLoading = false
			a.serverChartTracks = converted
		})
	}()
}

// freshenHome loads the home page again once NetEase has picked the day's
// songs anew since it last did: the app may stay open overnight.
func (a *app) freshenHome() {
	if !a.homeLoading && !a.homeAt.IsZero() && dailyRenewed(a.homeAt, time.Now()) {
		a.loadHome()
	}
}

// beijing is NetEase's time, without daylight saving.
var beijing = time.FixedZone("CST", 8*60*60)

// dailyRenewed reports whether NetEase has picked new daily songs between
// loaded and now. It does at 6:00, Beijing time.
func dailyRenewed(loaded, now time.Time) bool {
	b := now.In(beijing)
	six := time.Date(b.Year(), b.Month(), b.Day(), 6, 0, 0, 0, beijing)
	if b.Before(six) {
		six = six.AddDate(0, 0, -1)
	}
	return loaded.Before(six)
}

func (a *app) loadPlaylist(id int64, thenPlay bool) {
	if pl := a.playlists[id]; pl != nil {
		if thenPlay {
			a.pl.PlayQueue(pl.Tracks, firstPlayable(pl.Tracks))
		}
		return
	}
	if a.loadingPl[id] {
		return
	}
	a.loadingPl[id] = true
	delete(a.plErr, id)
	go func() {
		pl, err := netease.PlaylistDetail(id)
		a.post(func() {
			delete(a.loadingPl, id)
			if err != nil {
				a.plErr[id] = "歌单加载失败"
				return
			}
			a.playlists[id] = pl
			if thenPlay {
				a.pl.PlayQueue(pl.Tracks, firstPlayable(pl.Tracks))
			}
		})
	}()
}

func firstPlayable(tracks []netease.Track) int {
	for i := range tracks {
		if tracks[i].Playable() {
			return i
		}
	}
	return 0
}
