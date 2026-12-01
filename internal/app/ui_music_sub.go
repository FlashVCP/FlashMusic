package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/vcp"
)

type musicSubState struct {
	sleepStations  []radioStation
	sleepPlaylists []netease.Playlist
	sleepHasMore   bool
	sleepMoreBusy  bool
	sleepLoading   bool
	sleepLoaded    bool

	knowledgePodcasts []netease.Podcast
	knowledgeStations []radioStation
	knowledgeHasMore  bool
	knowledgeMoreBusy bool
	knowledgeLoading  bool
	knowledgeLoaded   bool

	liveRooms     []biliLiveRoom
	livePlaylists []netease.Playlist
	livePlCat     string
	livePlHasMore bool
	livePlBusy    bool
	liveLoading   bool
	liveLoaded    bool
}

func (a *app) ensureSleepRelax() {
	s := &a.musicSub
	if s.sleepLoaded || s.sleepLoading {
		return
	}
	s.sleepLoading = true
	win := a.win
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		stations, _ := fetchRadioStations(ctx, "tag=nature", 0)
		if len(stations) > 8 {
			stations = stations[:8]
		}
		playlists, more, _ := netease.PlaylistsByCat("轻音乐", "hot", 18, 0)
		if win == nil || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			a.musicSub.sleepLoading = false
			a.musicSub.sleepLoaded = true
			a.musicSub.sleepStations = stations
			a.musicSub.sleepPlaylists = playlists
			a.musicSub.sleepHasMore = more && len(playlists) > 0
		})
	}()
}

func (a *app) loadMoreSleepPlaylists() {
	s := &a.musicSub
	if s.sleepMoreBusy || !s.sleepHasMore {
		return
	}
	s.sleepMoreBusy = true
	offset := len(s.sleepPlaylists)
	win := a.win
	go func() {
		playlists, more, err := netease.PlaylistsByCat("轻音乐", "hot", 18, offset)
		if win == nil || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			a.musicSub.sleepMoreBusy = false
			if err != nil {
				return
			}
			a.musicSub.sleepPlaylists = appendUniquePlaylists(a.musicSub.sleepPlaylists, playlists)
			a.musicSub.sleepHasMore = more && len(playlists) > 0
		})
	}()
}

func (a *app) ensureKnowledge() {
	s := &a.musicSub
	if s.knowledgeLoaded || s.knowledgeLoading {
		return
	}
	s.knowledgeLoading = true
	win := a.win
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		pods, more, _ := netease.HotPodcasts(18, 0)
		if len(pods) == 0 {
			pods, _ = netease.RecommendedPodcasts()
		}
		stations, _ := fetchRadioStations(ctx, "tag=news", 0)
		if len(stations) > 8 {
			stations = stations[:8]
		}
		if win == nil || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			a.musicSub.knowledgeLoading = false
			a.musicSub.knowledgeLoaded = true
			a.musicSub.knowledgePodcasts = pods
			a.musicSub.knowledgeHasMore = more && len(pods) > 0
			a.musicSub.knowledgeStations = stations
		})
	}()
}

func (a *app) loadMoreKnowledgePodcasts() {
	s := &a.musicSub
	if s.knowledgeMoreBusy || !s.knowledgeHasMore {
		return
	}
	s.knowledgeMoreBusy = true
	offset := len(s.knowledgePodcasts)
	win := a.win
	go func() {
		pods, more, err := netease.HotPodcasts(18, offset)
		if win == nil || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			a.musicSub.knowledgeMoreBusy = false
			if err != nil {
				return
			}
			seen := make(map[int64]bool, len(a.musicSub.knowledgePodcasts))
			for _, p := range a.musicSub.knowledgePodcasts {
				seen[p.ID] = true
			}
			for _, p := range pods {
				if !seen[p.ID] {
					seen[p.ID] = true
					a.musicSub.knowledgePodcasts = append(a.musicSub.knowledgePodcasts, p)
				}
			}
			a.musicSub.knowledgeHasMore = more && len(pods) > 0
		})
	}()
}

func (a *app) ensureMusicLive() {
	s := &a.musicSub
	if s.liveLoaded || s.liveLoading {
		return
	}
	s.liveLoading = true
	win := a.win
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		rooms, _ := fetchBiliLiveRooms(ctx, 5, 190, 1)
		if len(rooms) > 8 {
			rooms = rooms[:8]
		}
		cat := "现场"
		playlists, more, _ := netease.PlaylistsByCat(cat, "hot", 18, 0)
		if len(playlists) == 0 {
			cat = "摇滚"
			playlists, more, _ = netease.PlaylistsByCat(cat, "hot", 18, 0)
		}
		if win == nil || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			a.musicSub.liveLoading = false
			a.musicSub.liveLoaded = true
			a.musicSub.liveRooms = rooms
			a.musicSub.livePlaylists = playlists
			a.musicSub.livePlCat = cat
			a.musicSub.livePlHasMore = more && len(playlists) > 0
		})
	}()
}

func (a *app) loadMoreMusicLivePlaylists() {
	s := &a.musicSub
	if s.livePlBusy || !s.livePlHasMore || s.livePlCat == "" {
		return
	}
	s.livePlBusy = true
	offset := len(s.livePlaylists)
	cat := s.livePlCat
	win := a.win
	go func() {
		playlists, more, err := netease.PlaylistsByCat(cat, "hot", 18, offset)
		if win == nil || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			a.musicSub.livePlBusy = false
			if err != nil {
				return
			}
			a.musicSub.livePlaylists = appendUniquePlaylists(a.musicSub.livePlaylists, playlists)
			a.musicSub.livePlHasMore = more && len(playlists) > 0
		})
	}()
}

func appendUniquePlaylists(dst, src []netease.Playlist) []netease.Playlist {
	seen := make(map[int64]bool, len(dst))
	for _, pl := range dst {
		seen[pl.ID] = true
	}
	for _, pl := range src {
		if !seen[pl.ID] {
			seen[pl.ID] = true
			dst = append(dst, pl)
		}
	}
	return dst
}

func (a *app) renderInlineRadioBanner(c *ui.Context) {
	s := &a.radio
	if s.playing == nil {
		return
	}
	p := a.pal
	st := s.playing
	ui.Box(c.Key("music-sub-radio-banner")).Radius(12).Background(p.card).Border(1, p.accent.Alpha(0.45)).
		Padding(14, 16, 14, 16).Margin(0, 0, 18, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Box(c).Size(44, 44).Radius(10).Background(p.accent.Alpha(0.14)).Clip().Center().Children(func() {
				if st.Favicon != "" {
					a.rawCoverFill(c, st.Favicon, 10)
				} else {
					ui.Icon(c, iconHeadset).Size(20, 20).TextColor(p.accent)
				}
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Box(c).Padding(2, 6).Radius(4).Background(ui.Hex("#10b981")).Children(func() {
						ui.Text(c, "实时音频流").FontSize(10.5).FontWeight(800).TextColor(white)
					})
					ui.Text(c, st.Name).FontSize(14).FontWeight(700).TextColor(p.text).SingleLine().Shrink(1).MinWidth(0)
				})
				ui.Text(c, s.status).FontSize(12).TextColor(p.muted).SingleLine()
			})
			toggleLabel := "暂停"
			toggleIcon := iconPause
			if s.paused {
				toggleLabel = "继续"
				toggleIcon = iconPlay
			}
			if pillButton(c.Key("sub-radio-toggle"), toggleIcon, toggleLabel, p.accent, p.onAccent).Clicked() && a.cinemaMPV != nil {
				a.cinemaMPV.TogglePause()
			}
			if pillButton(c.Key("sub-radio-stop"), nil, "停止", p.hover, p.text).Border(1, p.hairline).Clicked() {
				a.stopRadio()
			}
		})
	})
}

func (a *app) renderStationStrip(c *ui.Context, keyPrefix string, stations []radioStation) {
	p := a.pal
	cols := a.columns(c, 300)
	ui.Grid(c.Key(keyPrefix+"-grid")).Columns(cols).GapX(14).GapY(12).Children(func() {
		for _, st := range stations {
			station := st
			isPlaying := a.radio.playing != nil && a.radio.playing.StationUUID == station.StationUUID
			card := ui.ButtonBase(c.Key(keyPrefix+"-"+station.StationUUID)).Padding(12).Radius(10).
				Background(p.card).Border(1, p.hairline).FocusRing(false).Label(station.Name)
			if isPlaying {
				card.Border(1.5, p.accent).Background(p.accent.Alpha(0.06))
			} else if card.Hovered() {
				card.Background(p.hover).Border(1, p.accent.Alpha(0.45))
			}
			card.Children(func() {
				ui.Row(c).Fill().AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Box(c).Size(40, 40).Radius(8).Background(p.hover).Clip().Center().Children(func() {
						if station.Favicon != "" {
							a.rawCoverFill(c, station.Favicon, 8)
						} else {
							ui.Icon(c, iconHeadset).Size(18, 18).TextColor(p.accent)
						}
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Text(c, station.Name).FontSize(13.5).FontWeight(700).TextColor(p.text).SingleLine()
						meta := strings.TrimSpace(station.Country)
						if station.Tags != "" {
							if meta != "" {
								meta += " · " + station.Tags
							} else {
								meta = station.Tags
							}
						}
						if meta == "" {
							meta = "24H 实时流"
						}
						ui.Text(c, meta).FontSize(11.5).TextColor(p.muted).SingleLine()
					})
					lbl := "收听"
					if isPlaying {
						lbl = "播放中"
					}
					ui.Box(c).Padding(3, 8, 3, 8).Radius(999).Background(p.accent.Alpha(0.12)).Children(func() {
						ui.Text(c, lbl).FontSize(11).FontWeight(700).TextColor(p.accent)
					})
				})
			})
			if card.Clicked() {
				a.playRadioStation(station)
			}
		}
	})
}

func (a *app) renderPlaylistGrid(c *ui.Context, keyPrefix string, list []netease.Playlist) {
	p := a.pal
	cols := max(4, a.columns(c, 160))
	ui.Grid(c.Key(keyPrefix+"-pl-grid")).Columns(cols).GapX(16).GapY(20).Children(func() {
		for _, item := range list {
			pl := item
			card := ui.ButtonBase(c.Key(fmt.Sprintf("%s-pl-%d", keyPrefix, pl.ID))).Column().Gap(8).AlignItems(ui.Stretch).Justify(ui.Start).Radius(10).FocusRing(false).Label(pl.Name)
			hovered := card.Hovered()
			card.Children(func() {
				art := ui.Box(c).AspectRatio(1).Radius(10).Clip()
				if hovered {
					art.Shadow(0, 10, 20, -4, p.cardShade).Border(1.5, p.accent.Alpha(0.5))
				} else {
					art.Shadow(0, 2, 8, -2, p.cardShade).Border(1, p.hairline)
				}
				art.Children(func() {
					a.coverFill(c, pl.Cover(), 360, 10)
					if pl.PlayCount > 0 {
						ui.Box(c).Absolute().Top(6).Right(6).Padding(2, 6).Radius(999).Background(ui.RGBA(0, 0, 0, 0.62)).Children(func() {
							ui.Text(c, formatPlayCount(int64(pl.PlayCount))).FontSize(11).FontWeight(600).TextColor(white)
						})
					}
				})
				ui.Text(c, pl.Name).FontSize(13).FontWeight(600).TextColor(p.text).MaxLines(2).LineHeight(1.35)
			})
			if card.Clicked() {
				a.open(route{page: pagePlaylist, id: pl.ID})
			}
		}
	})
}

// sleepRelaxPage renders 助眠解压 (Music sub-section).
func (a *app) sleepRelaxPage(c *ui.Context) {
	a.ensureSleepRelax()
	s := &a.musicSub
	top, bottom := a.insets(c)
	p := a.pal

	ui.Scroll(c.Key("sleep-relax-page")).TrackScroll(&a.pageScroll).Grow(1).
		Padding(top+pageGap, pagePad-8, bottom+32, pagePad-8).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		ui.Row(c.Key("sleep-header")).AlignItems(ui.Center).Gap(12).Margin(0, 0, 16, 0).Children(func() {
			ui.Icon(c, iconHeadset).Size(22, 22).TextColor(navColorHall)
			ui.Text(c, "助眠解压").FontSize(20).FontWeight(700).TextColor(p.text)
			ui.Box(c).Padding(2, 8).Radius(999).Background(navColorHall.Alpha(0.12)).Children(func() {
				ui.Text(c, "24H 环境白噪音 · 轻音乐与治愈冥想").FontSize(12).FontWeight(600).TextColor(navColorHall)
			})
			ui.Spacer(c)
			if pillButton(c.Key("sleep-refresh"), nil, "刷新", p.card, p.text).Border(1, p.hairline).Clicked() {
				s.sleepLoaded = false
				a.ensureSleepRelax()
			}
		})

		a.renderInlineRadioBanner(c)

		// Built-in zero-latency synthesized white noise presets
		type whiteNoisePreset struct {
			Scene string
			Title string
			Desc  string
		}
		presets := []whiteNoisePreset{
			{Scene: "rain", Title: "🌧️ 细雨滴落", Desc: "绵密雨声 · 遮蔽环境杂音"},
			{Scene: "thunder", Title: "⛈️ 雷雨交加", Desc: "远雷低鸣 · 沉浸安神入眠"},
			{Scene: "ocean", Title: "🌊 海浪潮汐", Desc: "舒缓海浪 · 深度放松助眠"},
			{Scene: "stream", Title: "🏞️ 溪流潺潺", Desc: "山涧清泉 · 灵动舒心解压"},
			{Scene: "wind", Title: "🌲 森林微风", Desc: "林间轻风 · 自然呼吸节奏"},
			{Scene: "night", Title: "🌙 夏夜虫鸣", Desc: "静谧晚风 · 轻柔蟋蟀声"},
			{Scene: "fire", Title: "🔥 深夜壁炉", Desc: "炭火微响 · 温暖陪伴入眠"},
			{Scene: "train", Title: "🚂 绿皮火车", Desc: "铁轨韵律 · 规律节奏催眠"},
			{Scene: "pink", Title: "🎧 粉红噪音", Desc: "均衡暖调 · 专注学习与睡眠"},
			{Scene: "brown", Title: "🪵 深棕暖噪", Desc: "低频沉稳 · 缓解焦虑耳鸣"},
		}
		ui.Text(c, "纯净白噪音（本地合成 · 秒开无延迟）").FontSize(15).FontWeight(700).TextColor(p.text).Margin(0, 0, 10, 0)
		wnCols := a.columns(c, 220)
		ui.Grid(c.Key("sleep-wn-grid")).Columns(wnCols).GapX(14).GapY(12).Children(func() {
			for _, wp := range presets {
				preset := wp
				uid := "wn-" + preset.Scene
				isPlaying := a.radio.playing != nil && a.radio.playing.StationUUID == uid
				card := ui.ButtonBase(c.Key("wn-"+preset.Scene)).Padding(12).Radius(10).
					Background(p.card).Border(1, p.hairline).FocusRing(false).Label(preset.Title)
				if isPlaying {
					card.Border(1.5, navColorHall).Background(navColorHall.Alpha(0.08))
				} else if card.Hovered() {
					card.Background(p.hover).Border(1, navColorHall.Alpha(0.45))
				}
				card.Children(func() {
					ui.Row(c).Fill().AlignItems(ui.Center).Gap(10).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
							ui.Text(c, preset.Title).FontSize(13.5).FontWeight(700).TextColor(p.text).SingleLine()
							ui.Text(c, preset.Desc).FontSize(11.5).TextColor(p.muted).SingleLine()
						})
						lbl := "播放"
						if isPlaying {
							lbl = "播放中"
						}
						ui.Box(c).Padding(3, 8, 3, 8).Radius(999).Background(navColorHall.Alpha(0.14)).Children(func() {
							ui.Text(c, lbl).FontSize(11).FontWeight(700).TextColor(navColorHall)
						})
					})
				})
				if card.Clicked() {
					if srv := vcp.GetLocalStreamServer(); srv != nil && srv.GetBaseURL() != "" {
						a.playRadioStation(radioStation{
							StationUUID: uid,
							Name:        preset.Title,
							URLResolved: srv.GetBaseURL() + "/stream/whitenoise?scene=" + preset.Scene,
							Country:     "本地纯净合成",
							Language:    "PCM 无损",
							Tags:        preset.Desc,
						})
					}
				}
			}
		})
		ui.Box(c).Height(22)

		if s.sleepLoading && !s.sleepLoaded {
			ui.Box(c).Padding(40, 0, 40, 0).Center().Children(func() {
				ui.Text(c, "正在加载自然白噪音电台与轻音乐歌单…").FontSize(13.5).TextColor(p.muted)
			})
			return
		}

		if len(s.sleepStations) > 0 {
			ui.Text(c, "24H 实时自然声 / 白噪音电台").FontSize(15).FontWeight(700).TextColor(p.text).Margin(0, 0, 10, 0)
			a.renderStationStrip(c, "sleep-st", s.sleepStations)
			ui.Box(c).Height(22)
		}

		if len(s.sleepPlaylists) > 0 {
			ui.Text(c, "轻音乐 · 晚安助眠精选歌单").FontSize(15).FontWeight(700).TextColor(p.text).Margin(0, 0, 12, 0)
			a.renderPlaylistGrid(c, "sleep", s.sleepPlaylists)
			if s.sleepHasMore {
				ui.Row(c).FillWidth().Center().Margin(20, 0, 0, 0).Children(func() {
					lbl := "加载更多歌单"
					if s.sleepMoreBusy {
						lbl = "正在加载…"
					}
					if pillButton(c.Key("sleep-load-more"), nil, lbl, p.card, p.text).Border(1, p.hairline).Clicked() && !s.sleepMoreBusy {
						a.loadMoreSleepPlaylists()
					}
				})
			}
		}
	})
}

// knowledgePage renders 知识百科 (Music sub-section).
func (a *app) knowledgePage(c *ui.Context) {
	a.ensureKnowledge()
	s := &a.musicSub
	top, bottom := a.insets(c)
	p := a.pal

	ui.Scroll(c.Key("knowledge-page")).TrackScroll(&a.pageScroll).Grow(1).
		Padding(top+pageGap, pagePad-8, bottom+32, pagePad-8).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		ui.Row(c.Key("knowledge-header")).AlignItems(ui.Center).Gap(12).Margin(0, 0, 16, 0).Children(func() {
			ui.Icon(c, iconBookOpen).Size(22, 22).TextColor(navColorHall)
			ui.Text(c, "知识百科").FontSize(20).FontWeight(700).TextColor(p.text)
			ui.Box(c).Padding(2, 8).Radius(999).Background(navColorHall.Alpha(0.12)).Children(func() {
				ui.Text(c, "有声专栏 · 深度播客与新闻资讯台").FontSize(12).FontWeight(600).TextColor(navColorHall)
			})
			ui.Spacer(c)
			if pillButton(c.Key("knowledge-refresh"), nil, "刷新", p.card, p.text).Border(1, p.hairline).Clicked() {
				s.knowledgeLoaded = false
				a.ensureKnowledge()
			}
		})

		a.renderInlineRadioBanner(c)

		if s.knowledgeLoading && !s.knowledgeLoaded {
			ui.Box(c).Padding(40, 0, 40, 0).Center().Children(func() {
				ui.Text(c, "正在加载知识播客与资讯电台…").FontSize(13.5).TextColor(p.muted)
			})
			return
		}

		if len(s.knowledgePodcasts) > 0 {
			ui.Text(c, "精选知识与人文播客").FontSize(15).FontWeight(700).TextColor(p.text).Margin(0, 0, 12, 0)
			cols := max(4, a.columns(c, 160))
			ui.Grid(c.Key("knowledge-pod-grid")).Columns(cols).GapX(16).GapY(20).Children(func() {
				for _, item := range s.knowledgePodcasts {
					pod := item
					card := ui.ButtonBase(c.Key(fmt.Sprintf("k-pod-%d", pod.ID))).Column().Gap(8).AlignItems(ui.Stretch).Justify(ui.Start).Radius(10).FocusRing(false).Label(pod.Name)
					hovered := card.Hovered()
					card.Children(func() {
						art := ui.Box(c).AspectRatio(1).Radius(10).Clip()
						if hovered {
							art.Shadow(0, 10, 20, -4, p.cardShade).Border(1.5, p.accent.Alpha(0.5))
						} else {
							art.Shadow(0, 2, 8, -2, p.cardShade).Border(1, p.hairline)
						}
						art.Children(func() {
							a.coverFill(c, pod.PicURL, 360, 10)
							if pod.Category != "" {
								ui.Box(c).Absolute().Top(6).Left(6).Padding(2, 6).Radius(4).Background(ui.RGBA(0, 0, 0, 0.65)).Children(func() {
									ui.Text(c, pod.Category).FontSize(10.5).FontWeight(600).TextColor(white)
								})
							}
						})
						ui.Text(c, pod.Name).FontSize(13).FontWeight(600).TextColor(p.text).MaxLines(2).LineHeight(1.35)
						if pod.DJ.Nickname != "" {
							ui.Text(c, pod.DJ.Nickname).FontSize(11.5).TextColor(p.muted).SingleLine().Margin(-5, 0, 0, 0)
						}
					})
					if card.Clicked() {
						a.open(route{page: pagePodcast, id: pod.ID})
					}
				}
			})
			if s.knowledgeHasMore {
				ui.Row(c).FillWidth().Center().Margin(20, 0, 0, 0).Children(func() {
					lbl := "加载更多播客"
					if s.knowledgeMoreBusy {
						lbl = "正在加载…"
					}
					if pillButton(c.Key("know-load-more"), nil, lbl, p.card, p.text).Border(1, p.hairline).Clicked() && !s.knowledgeMoreBusy {
						a.loadMoreKnowledgePodcasts()
					}
				})
			}
			ui.Box(c).Height(22)
		}

		if len(s.knowledgeStations) > 0 {
			ui.Text(c, "实时新闻与谈话资讯电台").FontSize(15).FontWeight(700).TextColor(p.text).Margin(0, 0, 10, 0)
			a.renderStationStrip(c, "know-st", s.knowledgeStations)
		}
	})
}

// musicLivePage renders 音乐现场 (Music sub-section).
func (a *app) musicLivePage(c *ui.Context) {
	a.ensureMusicLive()
	s := &a.musicSub
	top, bottom := a.insets(c)
	p := a.pal

	ui.Scroll(c.Key("music-live-page")).TrackScroll(&a.pageScroll).Grow(1).
		Padding(top+pageGap, pagePad-8, bottom+32, pagePad-8).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		ui.Row(c.Key("music-live-header")).AlignItems(ui.Center).Gap(12).Margin(0, 0, 16, 0).Children(func() {
			ui.Icon(c, iconSparkle).Size(22, 22).TextColor(navColorHall)
			ui.Text(c, "音乐现场").FontSize(20).FontWeight(700).TextColor(p.text)
			ui.Box(c).Padding(2, 8).Radius(999).Background(navColorHall.Alpha(0.12)).Children(func() {
				ui.Text(c, "Livehouse · 实时唱见与演唱会精选").FontSize(12).FontWeight(600).TextColor(navColorHall)
			})
			ui.Spacer(c)
			if pillButton(c.Key("music-live-mtv-btn"), iconFilm, "原声现场 MV", p.accent, p.onAccent).Clicked() {
				a.mtvArea = "原声现场"
				a.open(route{page: pageMusicMtv})
			}
			if pillButton(c.Key("music-live-refresh"), nil, "刷新", p.card, p.text).Border(1, p.hairline).Clicked() {
				s.liveLoaded = false
				a.ensureMusicLive()
			}
		})

		if s.liveLoading && !s.liveLoaded {
			ui.Box(c).Padding(40, 0, 40, 0).Center().Children(func() {
				ui.Text(c, "正在加载实时音乐现场与演唱会歌单…").FontSize(13.5).TextColor(p.muted)
			})
			return
		}

		if len(s.liveRooms) > 0 {
			ui.Text(c, "实时音乐唱见直播现场").FontSize(15).FontWeight(700).TextColor(p.text).Margin(0, 0, 10, 0)
			cols := a.columns(c, 240)
			ui.Grid(c.Key("music-live-rooms")).Columns(cols).GapX(16).GapY(18).Children(func() {
				for _, rm := range s.liveRooms {
					room := rm
					card := ui.ButtonBase(c.Key(fmt.Sprintf("ml-room-%d", room.RoomID))).Column().Gap(7).AlignItems(ui.Stretch).Justify(ui.Start).Radius(10).FocusRing(false).Label(room.Title)
					hovered := card.Hovered()
					card.Children(func() {
						art := ui.Box(c).AspectRatio(16.0 / 9.0).Radius(10).Clip()
						if hovered {
							art.Shadow(0, 10, 20, -4, p.cardShade).Border(1.5, p.accent.Alpha(0.55))
						} else {
							art.Shadow(0, 2, 8, -2, p.cardShade).Border(1, p.hairline)
						}
						art.Children(func() {
							a.rawCoverFill(c, room.bestCover(), 10)
							ui.Row(c).Absolute().Top(6).Left(6).Right(6).AlignItems(ui.Center).Children(func() {
								ui.Box(c).Padding(2, 6).Radius(4).Background(ui.RGBA(239, 68, 68, 0.88)).Children(func() {
									ui.Text(c, "LIVE").FontSize(10.5).FontWeight(800).TextColor(white)
								})
								ui.Spacer(c)
								ui.Box(c).Padding(2, 6).Radius(4).Background(ui.RGBA(0, 0, 0, 0.65)).Children(func() {
									ui.Text(c, formatOnlineCount(room.Online)).FontSize(10.5).FontWeight(600).TextColor(white)
								})
							})
						})
						ui.Text(c, room.Title).FontSize(13).FontWeight(600).TextColor(p.text).SingleLine()
						ui.Text(c, room.Uname).FontSize(11.5).TextColor(p.muted).SingleLine().Margin(-4, 0, 0, 0)
					})
					if card.Clicked() {
						a.open(route{page: pageLive})
						a.selectLiveRoom(room)
					}
				}
			})
			ui.Box(c).Height(22)
		}

		if len(s.livePlaylists) > 0 {
			ui.Text(c, "演唱会与 Live 现场精选歌单").FontSize(15).FontWeight(700).TextColor(p.text).Margin(0, 0, 12, 0)
			a.renderPlaylistGrid(c, "ml", s.livePlaylists)
			if s.livePlHasMore {
				ui.Row(c).FillWidth().Center().Margin(20, 0, 0, 0).Children(func() {
					lbl := "加载更多歌单"
					if s.livePlBusy {
						lbl = "正在加载…"
					}
					if pillButton(c.Key("ml-load-more"), nil, lbl, p.card, p.text).Border(1, p.hairline).Clicked() && !s.livePlBusy {
						a.loadMoreMusicLivePlaylists()
					}
				})
			}
		}
	})
}
