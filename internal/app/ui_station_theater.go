package app



import (

	"fmt"

	"github.com/egoist/mygo/ui"

)



// stationTheater restores the original native theater shell, not its retired player.

// Station string IDs remain the only identities and no render/click initializes a WebView.

func (a *app) stationTheater(c *ui.Context) {

	p, vm := a.pal, a.stationCatalog

	top, bottom := a.insets(c)

	ui.Scroll(c.Key("station-theater-scroll")).TrackScroll(&a.pageScroll).Grow(1).Background(p.bg).Children(func() {

		ui.Column(c.Key("theater-view")).Padding(top+pageGap, pagePad-8, bottom+32, pagePad-8).Gap(14).Children(func() {

			ui.Row(c.Key("theater-bar")).AlignItems(ui.Center).Gap(12).Children(func() {

				if pillButton(c.Key("th-back"), iconBack, "返回剧场大厅", p.hover, p.text).Border(1, p.hairline).Label("Station 返回目录").Clicked() {

					a.closeStationTheater()

				}

				ui.Text(c, fmt.Sprintf("《%s》", vm.selected.Title)).FontSize(17).FontWeight(700).TextColor(p.text)

				ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(p.press).Children(func() { ui.Text(c, a.stationEpisodeCaption()).FontSize(11.5).FontWeight(600).TextColor(p.accent) })

				ui.Spacer(c)

				modeLabel, modeBadge := "PC 宽屏影院 (默认)", "16:9"

				if !a.dramaWidescreenMode {

					modeLabel, modeBadge = "9:16 沉浸竖屏", "手机微窗"

				}

				ratio := ui.ButtonBase(c.Key("toggle-aspect")).Label("Station 画幅切换").Height(30).PaddingX(10).Radius(15).Background(p.card).Border(1, p.hairline).AlignItems(ui.Center).Gap(6).FocusRing(false)

				ratio.Children(func() {

					ui.Icon(c, iconAspectRatio).Size(14, 14).TextColor(p.accent)

					ui.Text(c, modeLabel).FontSize(12).FontWeight(600).TextColor(p.text)

					ui.Box(c).Padding(1, 4, 1, 4).Radius(3).Background(p.press).Children(func() { ui.Text(c, modeBadge).FontSize(10).TextColor(p.accent) })

				})

				if ratio.Clicked() {

					a.dramaWidescreenMode = !a.dramaWidescreenMode

				}

				expandLabel := "影院放大"

				if a.dramaTheaterExpanded {

					expandLabel = "还原双栏"

				}

				expand := ui.ButtonBase(c.Key("toggle-theater-expand")).Label("Station 影院放大").Height(30).PaddingX(10).Radius(15).Background(p.card).Border(1, p.hairline).AlignItems(ui.Center).Gap(6).FocusRing(false)

				expand.Children(func() { ui.Text(c, expandLabel).FontSize(12).FontWeight(600).TextColor(p.text) })

				if expand.Clicked() {

					a.dramaTheaterExpanded = !a.dramaTheaterExpanded

				}

			})

			ui.Row(c.Key("theater-body")).AlignItems(ui.Start).Gap(18).Children(func() {

				ui.Column(c.Key("ws-left-stage")).Grow(1).Gap(12).Children(func() {

					if a.dramaWidescreenMode {

						a.stationTheaterStage(c, true)

					} else {

						ui.Row(c).Justify(ui.Center).Children(func() { a.stationTheaterStage(c, false) })

					}

					ui.Box(c.Key("ws-control-bar")).Height(42).Radius(8).Background(p.card).Border(1, p.hairline).PaddingX(12).AlignItems(ui.Center).Children(func() {

						ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {

							if pillButton(c.Key("bar-prev"), iconPrev, "上一集", p.hover, p.text).Border(1, p.hairline).Label("Station 上一集").Clicked() {

								a.stepStationEpisode(-1)

							}

							playLabel, playIcon := "播放", iconPlay

							if vm.playbackLoading {

								playLabel = "准备中..."

							} else if vm.playbackReady && vm.playbackMetrics.State == "playing" {

								playLabel, playIcon = "暂停", iconPause

							}

							if pillButton(c.Key("bar-play-toggle"), playIcon, playLabel, p.accent, p.onAccent).Label("Station 播放").Clicked() {

								a.startStationPlayback()

							}

							if pillButton(c.Key("bar-next"), iconNext, "下一集", p.hover, p.text).Border(1, p.hairline).Label("Station 下一集").Clicked() {

								a.stepStationEpisode(1)

							}

							ui.Text(c, a.stationEpisodeCaption()).FontSize(12).FontWeight(600).TextColor(p.text)

							ui.Spacer(c)

						})

					})

					ui.Box(c.Key("drama-meta-card")).Radius(10).Background(p.card).Border(1, p.hairline).Padding(14, 18, 14, 18).Children(func() {

						ui.Column(c).Gap(8).Children(func() {

							ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {

								ui.Text(c, vm.selected.Title).FontSize(16).FontWeight(700).TextColor(p.text)

								if vm.selected.Category != "" {

									ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(p.hover).Children(func() { ui.Text(c, vm.selected.Category).FontSize(11).TextColor(p.accent) })

								}

								for _, tag := range vm.selected.Tags {

									ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(p.bg).Border(1, p.hairline).Children(func() { ui.Text(c, tag).FontSize(10.5).TextColor(p.muted) })

								}

							})

							ui.Text(c, vm.selected.Description).FontSize(12.5).TextColor(p.muted).MaxLines(3)

							ui.Text(c, vm.notice).FontSize(12).TextColor(p.muted)

						})

					})

				})

				if !a.dramaTheaterExpanded {

					a.stationEpisodeDrawer(c)

				}

			})

		})

	})

}



func (a *app) stationTheaterStage(c *ui.Context, wide bool) {

	p, vm := a.pal, a.stationCatalog

	screen := ui.Box(c.Key("station-stage")).AspectRatio(16.0/9.0).Radius(12).Clip().Background(ui.Hex("#000")).Border(1, p.hairline)

	circle, icon := float32(72), float32(30)

	if !wide {

		screen.AspectRatio(9.0/16.0).Width(315).Height(560).Radius(18).Border(1.5, p.accent.Alpha(.4))

		circle, icon = 64, 26

	}

	screen.Children(func() {

		if vm.playbackReady && a.stationWeb != nil {

			ui.WebView(c, a.stationWeb).Fill()

			return

		}

		a.coverBackdrop(c, stationPosterURL(vm.selected.CoverURL))

		overlay := ui.ButtonBase(c.Key("stage-overlay-btn")).Label("Station 舞台播放").Absolute().Fill().Background(ui.RGBA(0, 0, 0, .42)).Center().FocusRing(false)

		overlay.Children(func() {

			ui.Column(c).Center().Gap(14).Children(func() {

				ui.Box(c).Size(circle, circle).Radius(circle/2).Background(p.accent).Center().Shadow(0, 6, 24, 0, p.accent.Alpha(.65)).Children(func() { ui.Icon(c, iconPlay).Size(icon, icon).TextColor(p.onAccent) })

				ui.Text(c, a.stationEpisodeCaption()).FontSize(17).FontWeight(700).TextColor(white)

				statusText := "点击播放本集"

				if vm.playbackLoading {

					statusText = "正在请求片源与播放准备..."

				} else if vm.notice != "" {

					statusText = vm.notice

				}

				ui.Text(c, statusText).FontSize(12).TextColor(ui.RGBA(255, 255, 255, .85)).MaxLines(2)

			})

		})

		if overlay.Clicked() {

			a.startStationPlayback()

		}

	})

}



func (a *app) stationEpisodeDrawer(c *ui.Context) {

	p, vm := a.pal, a.stationCatalog

	// Only server-returned episodes are selectable; total metadata never creates buttons.

	const pageSize = 80

	total := len(vm.episodes)

	if a.dramaEpRangeStart < 0 || a.dramaEpRangeStart >= total {

		a.dramaEpRangeStart = 0

	}

	current := a.dramaEpRangeStart / pageSize

	totalRanges := (total + pageSize - 1) / pageSize

	winStart := max(0, current-1)

	if winStart+4 > totalRanges {

		winStart = max(0, totalRanges-4)

	}

	ui.Box(c.Key("ep-drawer")).Width(350).Radius(12).Background(p.card).Border(1, p.hairline).Padding(14).Children(func() {

		ui.Column(c).Gap(10).Children(func() {

			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {

				ui.Icon(c, iconClapperboard).Size(16, 16).TextColor(p.accent)

				ui.Text(c, "正片选集").FontSize(14).FontWeight(700).TextColor(p.text)

				ui.Text(c, fmt.Sprintf("(共%d集)", vm.selected.TotalEpisodes)).FontSize(12).TextColor(p.muted)

			})

			ui.Box(c.Key("range-bar")).Height(32).Radius(8).Background(p.bg).Border(1, p.hairline).PaddingX(6).AlignItems(ui.Center).Children(func() {

				ui.Row(c).Fill().AlignItems(ui.Center).Gap(4).Children(func() {

					prev := ui.ButtonBase(c.Key("range-prev")).Label("Station 上一分区").Size(24, 24).Radius(4).Center().FocusRing(false)

					prev.Children(func() { ui.Icon(c, iconPrev).Size(12, 12).TextColor(p.muted) })

					if prev.Clicked() && current > 0 {

						a.dramaEpRangeStart = (current - 1) * pageSize

					}

					ui.Row(c.Key("range-pills")).Grow(1).AlignItems(ui.Center).Justify(ui.Center).Gap(6).Children(func() {

						for r := winStart; r < min(totalRanges, winStart+4); r++ {

							start, end := r*pageSize, min((r+1)*pageSize, total)

							label := fmt.Sprintf("%d-%d", vm.episodes[start].EpisodeNumber, vm.episodes[end-1].EpisodeNumber)

							bg, fg := ui.Transparent, p.muted

							if start == a.dramaEpRangeStart {

								bg, fg = p.accent, p.onAccent

							}

							tab := ui.ButtonBase(c.Key(fmt.Sprintf("rtab-%d", r))).Label("Station 分区 " + label).Height(24).PaddingX(8).Radius(6).Background(bg).Center().FocusRing(false)

							tab.Children(func() { ui.Text(c, label).FontSize(11).FontWeight(600).TextColor(fg) })

							if tab.Clicked() {

								a.dramaEpRangeStart = start

							}

						}

					})

					next := ui.ButtonBase(c.Key("range-next")).Label("Station 下一分区").Size(24, 24).Radius(4).Center().FocusRing(false)

					next.Children(func() { ui.Icon(c, iconNext).Size(12, 12).TextColor(p.muted) })

					if next.Clicked() && current < totalRanges-1 {

						a.dramaEpRangeStart = (current + 1) * pageSize

					}

				})

			})

			if vm.episodesLoading {

				ui.Text(c, "正在加载选集…").FontSize(12).TextColor(p.muted)

			}

			if vm.episodesErr != "" {

				ui.Text(c, vm.episodesErr).FontSize(12).TextColor(p.muted)

				ui.Row(c).Children(func() {

					if pillButton(c.Key("station-episodes-retry"), nil, "重试选集", p.hover, p.text).Border(1, p.hairline).Label("Station 选集重试").Clicked() {

						a.loadStationEpisodes()

					}

				})

			} else if !vm.episodesLoading && total == 0 {

				ui.Text(c, "暂无可用选集。总集数不代表已获授权或可播放。").FontSize(12).TextColor(p.muted)

			}

			start, end := a.dramaEpRangeStart, min(a.dramaEpRangeStart+pageSize, total)

			if total > 0 {

				ui.Text(c, fmt.Sprintf("分集范围: 第 %d - %d 集", vm.episodes[start].EpisodeNumber, vm.episodes[end-1].EpisodeNumber)).FontSize(11).TextColor(p.faint)

				ui.Grid(c.Key("ep-grid")).Columns(5).GapX(6).GapY(6).Children(func() {

					for _, episode := range vm.episodes[start:end] {

						bg, border, fg := p.bg, p.hairline, p.text

						if episode.EpisodeID == vm.selectedEpisodeID {

							bg, border, fg = p.accent, p.accent, p.onAccent

						}

						btn := ui.ButtonBase(c.Key("station-episode-"+episode.EpisodeID)).Label("Station 剧集 "+episode.EpisodeID).Size(58, 36).Radius(6).Center().Background(bg).Border(1, border).FocusRing(false)

						btn.Children(func() {

							ui.Text(c, fmt.Sprintf("%d", episode.EpisodeNumber)).FontSize(13).FontWeight(600).TextColor(fg)

						})

						if btn.Clicked() {

							a.selectStationEpisode(episode.EpisodeID)

						}

					}

				})

			}

		})

	})

}



func (a *app) stationEpisodeCaption() string {

	vm := a.stationCatalog

	if vm == nil {

		return ""

	}

	targetEp := a.getStationCurrentEpisodeNumber()

	tot := vm.selected.TotalEpisodes

	if tot < targetEp {

		tot = targetEp

	}

	return fmt.Sprintf("已选第 %d 集 / 共 %d 集", targetEp, tot)

}



func (a *app) stepStationEpisode(delta int) {

	vm := a.stationCatalog

	for i, ep := range vm.episodes {

		if ep.EpisodeID == vm.selectedEpisodeID {

			next := i + delta

			if next >= 0 && next < len(vm.episodes) {

				a.selectStationEpisode(vm.episodes[next].EpisodeID)

				a.dramaEpRangeStart = (next / 80) * 80

			}

			return

		}

	}

	if delta > 0 && len(vm.episodes) > 0 {

		a.selectStationEpisode(vm.episodes[0].EpisodeID)

		a.dramaEpRangeStart = 0

	}

}

