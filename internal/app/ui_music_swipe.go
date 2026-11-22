package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
)

// loadMusicSwipe ensures playback has started when entering swipe mode.
func (a *app) loadMusicSwipe() {
	if a.pl.Current() == nil {
		if len(a.serverChartTracks) > 0 {
			a.pl.PlayQueue(a.serverChartTracks, 0)
		} else if len(a.daily) > 0 {
			a.pl.PlayQueue(a.daily, 0)
		} else {
			a.loadHome()
		}
	}
}

// musicSwipePage renders the Algerian/Apple-Music style immersive lyric & visual stage.
func (a *app) musicSwipePage(c *ui.Context) {
	p := a.pal
	w, h := c.Size()
	tr := a.pl.Current()

	// If no song is loaded yet, render ambient inviting screen
	if tr == nil {
		ui.Box(c.Key("swipe-empty")).Fill().Center().Background(p.bg).Children(func() {
			ui.Column(c).AlignItems(ui.Center).Gap(16).Children(func() {
				ui.Icon(c, iconMusicWave).Size(48, 48).TextColor(navColorSwipe)
				ui.Text(c, "沉浸刷歌 · Alger 大屏歌词流").FontSize(22).FontWeight(700).TextColor(p.text)
				ui.Text(c, "全屏沉浸歌词瀑布流 · 母带黑胶大屏挂机神器 · 官方华语热榜直通").FontSize(13.5).TextColor(p.muted)
				btn := ui.ButtonBase(c.Key("start-swipe")).Height(40).PaddingX(24).Radius(20).
					Background(navColorSwipe).AlignItems(ui.Center).Justify(ui.Center)
				btn.Children(func() {
					ui.Text(c, "🎵 立即开始心动刷歌").FontSize(14).FontWeight(600).TextColor(p.onAccent)
				})
				if btn.Clicked() {
					if len(a.serverChartTracks) > 0 {
						a.pl.PlayQueue(a.serverChartTracks, 0)
					} else if len(a.daily) > 0 {
						a.pl.PlayQueue(a.daily, 0)
					} else {
						a.loadHome()
					}
				}
			})
		})
		return
	}

	// 记录到最近播放资产
	a.recordTrackHistory(*tr)

	// Alger-style dynamic ambient background (tinted with cover vibe)
	ui.Box(c.Key("swipe-stage")).Fill().Background(p.bg).Children(func() {
		// 1. Top Immersive Bar (极简浮动顶栏)
		ui.Row(c.Key("swipe-top-bar")).Absolute().Top(14).Left(20).Right(20).Height(40).
			AlignItems(ui.Center).Gap(12).Children(func() {
			backBtn := iconButton(c.Key("swipe-back"), iconBack, 20, p.muted, "返回上一页")
			if backBtn.Clicked() {
				a.back()
			}

			ui.Text(c, "沉浸刷歌").FontSize(15).FontWeight(700).TextColor(p.text)

			// 专线专属徽章 (一号专线 / 二号专线 / 4000万库 / 极速专线)
			a.renderLineBadge(c, tr)

			ui.Spacer(c)

			// 挂机模式提示
			ui.Box(c).Padding(3, 10, 3, 10).Radius(12).Background(p.card).Border(1, p.hairline).Children(func() {
				ui.Text(c, "✨ Alger 大屏挂机模式已激活").FontSize(11.5).TextColor(p.faint)
			})

			// 全屏切换
			fsBtn := iconButton(c.Key("swipe-fs"), iconAspectRatio, 18, p.muted, "全屏切换")
			if fsBtn.Clicked() && a.win != nil {
				a.win.ToggleFullScreen()
			}
		})

		// 2. Main Visual Body (左右两栏对称或自适应大屏布局)
		contentTop := float32(64)
		contentBottom := float32(96)
		ui.Box(c.Key("swipe-body")).Absolute().Top(contentTop).Bottom(contentBottom).Left(36).Right(36).Children(func() {
			ui.Row(c).Fill().AlignItems(ui.Center).Gap(40).Children(func() {
				// 左栏：旋转黑胶唱片 / 专辑艺术大卡片 + 歌曲信息 + 核心控制
				ui.Column(c.Key("left-deck")).Width(min(w*0.42, 420)).AlignItems(ui.Center).Justify(ui.Center).Gap(24).Children(func() {
					// 封面展示
					artSize := float32(min(w*0.35, 340))
					ui.Box(c.Key("cover-disc")).Size(artSize, artSize).Radius(artSize/2).
						Background(p.card).Border(3, p.accent.Alpha(0.2)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						art := a.art.get(netease.Sized(tr.Album.PicURL, 600), true)
						if art != nil && art.bmp != nil {
							artImage(c, art.bmp, artSize/2, 1)
						} else {
							ui.Icon(c, iconNote).Size(64, 64).TextColor(p.muted)
						}
					})

					// 歌名与歌手
					ui.Column(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, tr.Name).FontSize(22).FontWeight(700).TextColor(p.text).SingleLine()
						a.artistLinks(c, tr, p.muted, p.text).FontSize(14).SingleLine()
					})

					// 快捷控制胶囊 (上一首 · 播放/暂停 · 刷下一首 · 喜欢)
					ui.Row(c.Key("swipe-quick-ctrl")).AlignItems(ui.Center).Gap(18).Children(func() {
						prevBtn := iconButton(c.Key("swipe-prev"), iconPrev, 24, p.text, "上一首")
						if prevBtn.Clicked() {
							a.pl.Prev()
						}

						playIcon := iconPlay
						if a.pl.Playing() {
							playIcon = iconPause
						}
						playBtn := ui.ButtonBase(c.Key("swipe-play-toggle")).Size(52, 52).Radius(26).
							Background(p.accent).AlignItems(ui.Center).Justify(ui.Center)
						playBtn.Children(func() {
							ui.Icon(c, playIcon).Size(26, 26).TextColor(p.onAccent)
						})
						if playBtn.Clicked() {
							a.pl.TogglePlay()
						}

						nextBtn := ui.ButtonBase(c.Key("swipe-next-song")).Height(42).PaddingX(18).Radius(21).
							Background(p.card).Border(1, p.accent.Alpha(0.4)).AlignItems(ui.Center).Gap(8)
						nextBtn.Children(func() {
							ui.Icon(c, iconNext).Size(18, 18).TextColor(p.accent)
							ui.Text(c, "刷下一首").FontSize(13.5).FontWeight(600).TextColor(p.accent)
						})
						if nextBtn.Clicked() {
							a.pl.Next()
						}

						// 红心喜欢
						liked := a.isLiked(tr)
						likeIcon := iconHeart
						likeColor := p.muted
						if liked {
							likeIcon = iconHeartFill
							likeColor = ui.RGB(255, 64, 96)
						}
						likeBtn := iconButton(c.Key("swipe-like"), likeIcon, 22, likeColor, "喜欢这首歌")
						if likeBtn.Clicked() {
							a.toggleLike(tr)
						}
					})
				})

				// 右栏：AlgerMusicPlayer 标志性大屏流体歌词瀑布流
				ui.Column(c.Key("right-lyrics")).Grow(1).FillHeight().Children(func() {
					a.renderSwipeLyricsStream(c, tr, h)
				})
			})
		})

		// 3. Bottom Immersive Player Bar (全屏沉浸流体播放条)
		ui.Box(c.Key("swipe-bottom-bar")).Absolute().Bottom(0).Left(0).Right(0).Height(84).
			Background(p.bg.Alpha(0.95)).Border(1, p.hairline).Padding(12, 32, 12, 32).Children(func() {
			ui.Column(c).Fill().Justify(ui.Center).Gap(6).Children(func() {
				// 进度细线与时间
				curSec := a.pl.Position().Seconds()
				durSec := a.pl.Duration().Seconds()
				ratio := float32(0)
				if durSec > 0 {
					ratio = float32(curSec / durSec)
					if ratio > 1 {
						ratio = 1
					}
				}

				ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Text(c, formatDuration(a.pl.Position())).FontSize(11.5).TextColor(p.faint)

					// 进度条轨道
					barWidth := float32(w - 240)
					if barWidth < 100 {
						barWidth = 100
					}
					fillWidth := barWidth * ratio
					ui.Box(c.Key("swipe-progress-track")).Width(barWidth).Height(5).Radius(2.5).Background(p.card).Children(func() {
						ui.Box(c).FillHeight().Width(fillWidth).Radius(2.5).Background(p.accent)
					})

					ui.Text(c, formatDuration(a.pl.Duration())).FontSize(11.5).TextColor(p.faint)
				})

				// 底部信息摘要
				ui.Row(c).AlignItems(ui.Center).Gap(14).Children(func() {
					ui.Text(c, fmt.Sprintf("当前播放队列共 %d 首", len(a.pl.Queue()))).FontSize(11.5).TextColor(p.faint)
					ui.Spacer(c)
					ui.Text(c, "按 Space 暂停/播放 · ←/→ 快退快进 · ↑/↓ 切歌").FontSize(11).TextColor(p.faint)
				})
			})
		})
	})
}

// renderLineBadge displays the exclusive VIP line branding on the swipe screen.
func (a *app) renderLineBadge(c *ui.Context, tr *netease.Track) {
	tag := "⚡ 一号专线 · FLAC"
	bg := ui.RGB(230, 160, 20).Alpha(0.18)
	fg := ui.RGB(245, 180, 30)

	if st := a.pl.Stream(); st != nil {
		switch {
		case st.Source == "go-qq":
			tag = "⚡ 二号专线 · FLAC"
			bg = ui.RGB(230, 160, 20).Alpha(0.18)
			fg = ui.RGB(245, 180, 30)
		case st.Source == "edge-cache":
			tag = "🚀 极速专线 · SQ"
			bg = ui.RGB(16, 185, 129).Alpha(0.18)
			fg = ui.RGB(52, 211, 153)
		case st.Source == "go-migu" || st.Source == "cold" || st.Source == "catalog":
			tag = "❄ 4000万库 · SQ"
			bg = ui.RGB(14, 165, 233).Alpha(0.18)
			fg = ui.RGB(56, 189, 248)
		}
	}

	ui.Box(c.Key("line-badge")).Padding(3, 8, 3, 8).Radius(6).Background(bg).Border(1, fg.Alpha(0.4)).Children(func() {
		ui.Text(c, tag).FontSize(11).FontWeight(700).TextColor(fg)
	})
}

// renderSwipeLyricsStream renders smooth flowing dynamic lyrics.
func (a *app) renderSwipeLyricsStream(c *ui.Context, tr *netease.Track, screenH float32) {
	p := a.pal
	lines, _ := a.pl.Lyrics()

	if len(lines) == 0 {
		ui.Column(c.Key("empty-lyrics")).Fill().Center().Gap(10).Children(func() {
			ui.Icon(c, iconLyrics).Size(32, 32).TextColor(p.muted)
			ui.Text(c, "纯音乐，请静心聆听").FontSize(16).TextColor(p.muted)
		})
		return
	}

	pos := a.pl.Position()
	curIdx := lyrics.Index(lines, pos)

	// 动态显示当前行及上下文歌词，实现 Alger 大屏沉浸滚动效果
	ui.Scroll(c.Key("swipe-lyrics-scroll")).Grow(1).Padding(30, 20, 40, 20).Gap(18).Children(func() {
		for i, line := range lines {
			active := i == curIdx
			near := i >= curIdx-2 && i <= curIdx+2

			color := p.faint.Alpha(0.35)
			size := float32(16)
			weight := 500
			if active {
				color = p.text
				size = 23
				weight = 700
			} else if near {
				color = p.muted
				size = 18
				weight = 600
			}

			lineText := line.Text
			if lineText == "" {
				lineText = "♪"
			}

			row := ui.Row(c.Key(fmt.Sprintf("lyr-%d", i))).Padding(4, 8, 4, 8).Radius(8)
			if active {
				row.Background(p.accent.Alpha(0.08))
			}
			row.Children(func() {
				ui.Text(c, lineText).FontSize(size).FontWeight(weight).TextColor(color)
			})

			// 点击歌词精准跳转进度
			if row.Clicked() {
				a.pl.Seek(line.At)
			}
		}
	})
}

func formatDuration(d time.Duration) string {
	m := int(d.Minutes())
	s := int(d.Seconds()) % 60
	return fmt.Sprintf("%02d:%02d", m, s)
}
