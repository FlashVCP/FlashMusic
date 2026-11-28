package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

// dramaFloatingMiniPlayer renders the floating Picture-in-Picture (PiP) mini player at the bottom right.
// It activates when the user leaves the theater playback tab (e.g. returns to the hall to browse) while video is playing.
func (a *app) dramaFloatingMiniPlayer(c *ui.Context) {
	if !a.dramaMiniPiP || !a.dramaPlaying || (a.dramaMPV == nil && a.videoWeb == nil) || a.activeDramaTab == 1 {
		return
	}

	p := a.pal
	drama := a.getActiveDrama()
	dramaTitle := "微短剧"
	if drama != nil && drama.Title != "" {
		dramaTitle = drama.Title
	}
	currentEpNum := a.activeEpisodeIndex + 1

	// 悬浮画中画卡片 (9:16 黄金微窗比例，宽 225，高 400)
	pipBox := ui.Box(c.Key("drama-floating-pip")).Absolute().Right(24).Bottom(24).
		Width(225).Height(400).Radius(12).Clip().
		Background(ui.Hex("#0b0b0e")).Border(2, p.accent.Alpha(0.75)).
		Shadow(0, 16, 40, 0, ui.RGBA(0, 0, 0, 0.75))

	pipBox.Children(func() {
		if a.dramaMPV != nil {
			ui.Column(c).Fill().Children(func() {
				// 顶部常驻极简操作胶囊
				ui.Row(c.Key("pip-top-bar")).Height(34).
					Padding(2, 8, 2, 8).AlignItems(ui.Center).Gap(6).
					Background(ui.RGBA(15, 23, 42, 0.94)).Children(func() {
					ui.Text(c, fmt.Sprintf("《%s》第%d集", dramaTitle, currentEpNum)).
						FontSize(12).FontWeight(600).TextColor(white).MaxLines(1)
					ui.Spacer(c)
					restoreBtn := ui.ButtonBase(c.Key("pip-restore-btn")).Height(24).PaddingX(8).Radius(12).
						Background(p.accent).AlignItems(ui.Center).FocusRing(false)
					restoreBtn.Children(func() {
						ui.Text(c, "⛶ 还原").FontSize(12).FontWeight(700).TextColor(p.onAccent)
					})
					if restoreBtn.Clicked() {
						a.dramaMiniPiP = false
						a.activeDramaTab = 1
						a.revealDramaEpisode()
						a.redraw()
					}
					closeBtn := ui.ButtonBase(c.Key("pip-close-btn")).Size(22, 22).Radius(11).
						Background(ui.RGBA(255, 255, 255, 0.18)).Center().FocusRing(false)
					closeBtn.Children(func() {
						ui.Text(c, "✕").FontSize(12).FontWeight(700).TextColor(white)
					})
					if closeBtn.Clicked() {
						a.dramaMiniPiP = false
						a.stopVideo()
					}
				})

				// 中间纯视频区
				ui.Box(c.Key("pip-mpv-area")).Grow(1).Background(ui.Hex("#000")).Children(func() {
					a.dramaMPVStage(c, true)
				})

				// 底部快捷播控条
				ui.Row(c.Key("pip-bottom-bar")).Height(38).
					Padding(2, 10, 2, 10).AlignItems(ui.Center).Justify(ui.Center).Gap(12).
					Background(ui.RGBA(15, 23, 42, 0.94)).Children(func() {
					prevBtn := ui.ButtonBase(c.Key("pip-prev-btn")).Size(26, 26).Radius(13).
						Background(ui.RGBA(255, 255, 255, 0.15)).Center().FocusRing(false)
					prevBtn.Children(func() { ui.Icon(c, iconPrev).Size(12, 12).TextColor(white) })
					if prevBtn.Clicked() {
						a.dramaPrevEpisode()
					}

					snap := a.dramaMPV.snapshot()
					playIcon := iconPause
					if snap.paused {
						playIcon = iconPlay
					}
					playBtn := ui.ButtonBase(c.Key("pip-play-btn")).Size(30, 30).Radius(15).
						Background(p.accent).Center().FocusRing(false)
					playBtn.Children(func() { ui.Icon(c, playIcon).Size(14, 14).TextColor(p.onAccent) })
					if playBtn.Clicked() {
						a.toggleDramaPlay()
					}

					nextBtn := ui.ButtonBase(c.Key("pip-next-btn")).Size(26, 26).Radius(13).
						Background(ui.RGBA(255, 255, 255, 0.15)).Center().FocusRing(false)
					nextBtn.Children(func() { ui.Icon(c, iconNext).Size(12, 12).TextColor(white) })
					if nextBtn.Clicked() {
						a.dramaNextEpisode()
					}
				})
			})
			return
		}

		// 底层：WebView2 降级模式
		ui.WebView(c, a.videoWeb).Fill()

		// 顶部常驻/悬浮极简操作胶囊
		ui.Row(c.Key("pip-top-bar")).Absolute().Top(0).Left(0).Right(0).Height(34).
			Padding(2, 8, 2, 8).AlignItems(ui.Center).Gap(6).
			Background(ui.RGBA(15, 23, 42, 0.88)).Children(func() {
			// 左侧：剧名与集数微标
			ui.Text(c, fmt.Sprintf("《%s》第%d集", dramaTitle, currentEpNum)).
				FontSize(12).FontWeight(600).TextColor(white).MaxLines(1)

			ui.Spacer(c)

			// 还原回大屏影院
			restoreBtn := ui.ButtonBase(c.Key("pip-restore-btn")).Height(24).PaddingX(8).Radius(12).
				Background(p.accent).AlignItems(ui.Center).FocusRing(false)
			restoreBtn.Children(func() {
				ui.Text(c, "⛶ 还原").FontSize(12).FontWeight(700).TextColor(p.onAccent)
			})
			if restoreBtn.Clicked() {
				a.dramaMiniPiP = false
				a.activeDramaTab = 1
				a.revealDramaEpisode()
				a.redraw()
			}

			// 关闭小窗彻底停播
			closeBtn := ui.ButtonBase(c.Key("pip-close-btn")).Size(22, 22).Radius(11).
				Background(ui.RGBA(255, 255, 255, 0.18)).Center().FocusRing(false)
			closeBtn.Children(func() {
				ui.Text(c, "✕").FontSize(12).FontWeight(700).TextColor(white)
			})
			if closeBtn.Clicked() {
				a.dramaMiniPiP = false
				a.stopVideo()
			}
		})

		// 底部悬浮快捷播控条 (上一集 | 播放/暂停 | 下一集)
		ui.Row(c.Key("pip-bottom-bar")).Absolute().Bottom(0).Left(0).Right(0).Height(38).
			Padding(2, 10, 2, 10).AlignItems(ui.Center).Justify(ui.Center).Gap(12).
			Background(ui.RGBA(15, 23, 42, 0.82)).Children(func() {
			// 上一集
			prevBtn := ui.ButtonBase(c.Key("pip-prev-btn")).Size(26, 26).Radius(13).
				Background(ui.RGBA(255, 255, 255, 0.15)).Center().FocusRing(false)
			prevBtn.Children(func() {
				ui.Icon(c, iconPrev).Size(12, 12).TextColor(white)
			})
			if prevBtn.Clicked() {
				a.dramaPrevEpisode()
			}

			// 播放 / 暂停
			playIcon := iconPlay
			if a.dramaPlaying {
				playIcon = iconPause
			}
			playBtn := ui.ButtonBase(c.Key("pip-play-btn")).Size(30, 30).Radius(15).
				Background(p.accent).Center().Shadow(0, 2, 8, 0, p.accent.Alpha(0.6)).FocusRing(false)
			playBtn.Children(func() {
				ui.Icon(c, playIcon).Size(14, 14).TextColor(p.onAccent)
			})
			if playBtn.Clicked() {
				a.toggleDramaPlay()
			}

			// 下一集
			nextBtn := ui.ButtonBase(c.Key("pip-next-btn")).Size(26, 26).Radius(13).
				Background(ui.RGBA(255, 255, 255, 0.15)).Center().FocusRing(false)
			nextBtn.Children(func() {
				ui.Icon(c, iconNext).Size(12, 12).TextColor(white)
			})
			if nextBtn.Clicked() {
				a.dramaNextEpisode()
			}
		})
	})
}
