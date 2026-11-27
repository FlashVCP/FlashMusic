package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/vcp"
)

// loadMusicMtv fetches the MV list from the backend API.
func (a *app) loadMusicMtv() {
	a.mtvLoading = true
	area := a.mtvArea
	if area == "" {
		area = "全部"
	}

	go func() {
		client := &http.Client{Timeout: 8 * time.Second}
		apiURL := fmt.Sprintf("https://open.flashvcp.org/api/music/mvs?area=%s&page=1&limit=36", url.QueryEscape(area))
		req, err := http.NewRequest("GET", apiURL, nil)
		if err != nil {
			a.post(func() { a.mtvLoading = false })
			return
		}
		req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")

		resp, err := client.Do(req)
		if err != nil {
			a.post(func() { a.mtvLoading = false })
			return
		}
		defer resp.Body.Close()

		var result struct {
			Code int `json:"code"`
			Data struct {
				Mvs []MTVItem `json:"mvs"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err == nil && len(result.Data.Mvs) > 0 {
			a.post(func() {
				a.mtvList = result.Data.Mvs
				a.mtvLoading = false
			})
		} else {
			a.post(func() { a.mtvLoading = false })
		}
	}()
}

// playMtvIntent requests the direct playback stream and opens the video view.
func (a *app) playMtvIntent(mv MTVItem) {
	if a.pl != nil {
		a.pl.Pause()
	}
	a.mtvCurrentMv = &mv
	a.mtvPlaying = true

	for idx, it := range a.mtvList {
		if it.MvID == mv.MvID {
			a.mtvActiveIndex = idx
			break
		}
	}

	go func() {
		client := &http.Client{Timeout: 8 * time.Second}
		apiURL := fmt.Sprintf("https://open.flashvcp.org/api/music/mv-play-intent?mvId=%s", url.QueryEscape(mv.MvID))
		req, err := http.NewRequest("GET", apiURL, nil)
		if err != nil {
			return
		}
		req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")

		resp, err := client.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()

		var result struct {
			Code int `json:"code"`
			Data struct {
				URL     string `json:"url"`
				PlayURL string `json:"playUrl"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err == nil {
			streamURL := result.Data.URL
			if streamURL == "" {
				streamURL = result.Data.PlayURL
			}
			if streamURL != "" {
				a.post(func() {
					playerURL := fmt.Sprintf("%s/player/mtv?src=%s&title=%s&artist=%s&cover=%s",
						vcp.GetLocalStreamServer().GetBaseURL(),
						url.QueryEscape(streamURL),
						url.QueryEscape(mv.Title),
						url.QueryEscape(mv.Artist),
						url.QueryEscape(mv.CoverURL),
					)
					a.playVideo(playerURL)
				})
			}
		}
	}()
}

// playNextMtv seamlessly advances to the next MV in the current playlist/grid.
func (a *app) playNextMtv() {
	if len(a.mtvList) == 0 {
		return
	}
	nextIdx := a.mtvActiveIndex + 1
	if nextIdx >= len(a.mtvList) {
		nextIdx = 0 // 循环连播
	}
	a.mtvActiveIndex = nextIdx
	mv := a.mtvList[nextIdx]
	a.toast = fmt.Sprintf("自动播放下一个 MTV：《%s》", mv.Title)
	a.playMtvIntent(mv)
	a.redraw()
}

// musicMtvPage renders the music MTV section.
func (a *app) musicMtvPage(c *ui.Context) {
	top, bottom := a.insets(c)
	p := a.pal

	if a.mtvPlaying {
		a.mtvPlayerView(c, top, bottom)
		return
	}

	if a.mtvArea == "" {
		a.mtvArea = "全部"
	}

	ui.Scroll(c.Key("mtv-page")).TrackScroll(&a.pageScroll).Grow(1).Padding(top+pageGap, pagePad, bottom+48, pagePad).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		// 1. Sleek Header
		ui.Row(c.Key("mtv-header")).AlignItems(ui.Center).Gap(14).Margin(0, 0, 16, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Icon(c, iconFilm).Size(22, 22).TextColor(p.accent)
				ui.Text(c, "音乐 MTV").FontSize(20).FontWeight(700).TextColor(p.text)
			})

			ui.Box(c).Padding(3, 8, 3, 8).Radius(6).Background(p.accent.Alpha(0.12)).
				Border(1, p.accent.Alpha(0.25)).Children(func() {
				ui.Text(c, "🎬 超清 MV · 原声大碟舞台 · 现场 Live").FontSize(11).FontWeight(600).TextColor(p.accent)
			})

			ui.Spacer(c)

			// 搜索框
			searchBox := ui.Row(c.Key("mtv-search")).Height(32).PaddingX(12).Gap(8).Radius(16).
				AlignItems(ui.Center).Width(240).Background(p.card).Border(1, p.hairline)
			searchBox.Children(func() {
				ui.Icon(c, iconSearch).Size(14, 14).TextColor(p.faint)
				ui.TextInput(c.Key("mtv-query-in"), &a.mtvQuery).Placeholder("搜索 MV、歌手...").FontSize(12.5).Grow(1)
				if a.mtvQuery != "" {
					if iconButton(c.Key("clear-mtv-q"), iconX, 12, p.muted, "清除").Size(16, 16).Clicked() {
						a.mtvQuery = ""
					}
				}
			})
		})

		// 2. Area Filter Chips (全部 · 华语 · 欧美 · 韩国 · 日本 · 原声现场)
		areas := []string{"全部", "华语", "欧美", "韩国", "日本", "原声现场"}
		ui.Row(c.Key("mtv-areas")).AlignItems(ui.Center).Gap(8).Margin(0, 0, 20, 0).Children(func() {
			for _, area := range areas {
				name := area
				active := a.mtvArea == name
				btn := pillButton(c.Key("mtv-area-"+name), nil, name, p.hover, p.text)
				if active {
					btn.Background(p.accent).TextColor(p.onAccent).Border(1, p.accent)
				} else {
					btn.Background(p.card).TextColor(p.muted).Border(1, p.hairline)
				}
				if btn.Clicked() {
					a.mtvArea = name
					a.loadMusicMtv()
				}
			}
		})

		// 3. MTV Grid Cards
		if a.mtvLoading && len(a.mtvList) == 0 {
			ui.Column(c).Fill().Center().Padding(60, 0, 60, 0).Gap(12).Children(func() {
				ui.Text(c, "正在加载超清音乐 MTV 列表...").FontSize(14).TextColor(p.muted)
			})
			return
		}

		cols := max(2, a.columns(c, 240))
		ui.Grid(c.Key("mtv-grid")).Columns(cols).GapX(18).GapY(24).Children(func() {
			for _, item := range a.mtvList {
				mv := item
				a.mtvCard(c, mv)
			}
		})
	})
}

// mtvCard renders an MTV gallery card.
func (a *app) mtvCard(c *ui.Context, mv MTVItem) {
	p := a.pal
	card := ui.ButtonBase(c.Key("card-" + mv.MvID)).Padding(0, 0, 0, 0).Radius(10).Background(p.card).Border(1, p.hairline).
		FocusRing(false).Role(ui.RoleButton).Label(mv.Title)

	card.Children(func() {
		ui.Column(c).Gap(8).Children(func() {
			// Cover / Thumbnail (16:9 ratio)
			ui.Box(c).FillWidth().Height(135).Radius(9).Background(p.cardShade).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				if mv.CoverURL != "" {
					art := a.art.get(mv.CoverURL, false)
					if art != nil && art.bmp != nil {
						artImage(c, art.bmp, 9, 1)
					}
				}
				// 播放按钮浮层
				ui.Box(c).Absolute().Center().Size(38, 38).Radius(19).
					Background(ui.RGB(0, 0, 0).Alpha(0.6)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Icon(c, iconPlay).Size(18, 18).TextColor(white)
				})

				// 时长角标
				if mv.DurationMs > 0 {
					durSec := mv.DurationMs / 1000
					timeTag := fmt.Sprintf("%02d:%02d", durSec/60, durSec%60)
					ui.Box(c).Absolute().Bottom(6).Right(6).Padding(2, 6, 2, 6).Radius(4).
						Background(ui.RGB(0, 0, 0).Alpha(0.75)).Children(func() {
						ui.Text(c, timeTag).FontSize(10.5).FontWeight(600).TextColor(white)
					})
				}
			})

			// 标题与歌手
			ui.Column(c).Padding(0, 10, 10, 10).Gap(3).Children(func() {
				ui.Text(c, mv.Title).FontSize(13.5).FontWeight(600).TextColor(p.text).SingleLine()
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, mv.Artist).FontSize(12).TextColor(p.muted).SingleLine()
					ui.Spacer(c)
					if mv.PlayCount > 0 {
						ui.Text(c, fmt.Sprintf("▶ %d", mv.PlayCount)).FontSize(11).TextColor(p.faint)
					}
				})
			})
		})
	})

	if card.Clicked() {
		a.playMtvIntent(mv)
	}
}

// mtvPlayerView renders the active MTV video player surface.
func (a *app) mtvPlayerView(c *ui.Context, top, bottom float32) {
	p := a.pal
	ui.Box(c.Key("mtv-player-container")).Fill().Background(ui.Hex("#000")).Children(func() {
		if a.videoWeb != nil && !a.videoWeb.IsDestroyed() {
			ui.WebView(c, a.videoWeb).Fill()
		} else {
			ui.Column(c).Fill().Center().Gap(14).Children(func() {
				ui.Icon(c, iconFilm).Size(48, 48).TextColor(p.accent)
				ui.Text(c, "⚡ 正在初始化超清音乐 MTV 播放器...").FontSize(15).FontWeight(600).TextColor(white)
			})
		}
	})
}
