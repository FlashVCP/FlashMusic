package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

func formatClockSec(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	total := int(sec + 0.5)
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

type mpvStageOpts struct {
	keyPrefix    string
	mini         bool
	allowPiP     bool
	isFullscreen bool
	onPrev       func()
	onNext       func()
	onRetry      func(pos float64)
	onToggleFS   func()
}

func (a *app) dramaMPVStage(c *ui.Context, mini bool) {
	a.mpvStage(c, a.dramaMPV, &a.dramaScrub, mpvStageOpts{
		keyPrefix:    "drama",
		mini:         mini,
		allowPiP:     true,
		isFullscreen: a.win != nil && a.win.IsFullScreen(),
		onPrev:       a.dramaPrevEpisode,
		onNext:       a.dramaNextEpisode,
		onRetry: func(pos float64) {
			if drama := a.getActiveDrama(); drama != nil {
				a.playDramaFrom(drama, a.activeEpisodeIndex, pos)
			}
		},
		onToggleFS: func() {
			if a.win != nil {
				a.win.SetFullScreen(!a.win.IsFullScreen())
				a.redraw()
			}
		},
	})
}

func (a *app) cinemaMPVStage(c *ui.Context) {
	a.mpvStage(c, a.cinemaMPV, &a.cinemaScrub, mpvStageOpts{
		keyPrefix:    "cinema",
		mini:         false,
		allowPiP:     false,
		isFullscreen: a.cinema.fullscreen || (a.win != nil && a.win.IsFullScreen()),
		onPrev:       func() { a.stepCinemaEpisode(-1) },
		onNext:       func() { a.stepCinemaEpisode(1) },
		onRetry: func(_ float64) {
			if a.cinema.line >= 0 {
				a.cinema.failed = make(map[int]bool)
				a.playCinemaLine(a.cinema.line)
			}
		},
		onToggleFS: func() {
			a.setCinemaFullscreen(!(a.cinema.fullscreen || (a.win != nil && a.win.IsFullScreen())))
		},
	})
}

func (a *app) mpvStage(c *ui.Context, p *dramaMPVPlayer, scrub *scrubState, opts mpvStageOpts) {
	if p == nil {
		return
	}
	bmp, hasFrame := p.syncFrame()
	snap := p.snapshot()
	pal := a.pal

	ui.Box(c.Key(opts.keyPrefix+"-mpv-stage-root")).Fill().Background(ui.Hex("#000")).Clip().Children(func() {
		// 1. Native Texture Video Viewport (100% full area, overlay controls float on top)
		videoHost := ui.Box(c.Key(opts.keyPrefix+"-mpv-video-host")).Absolute().Fill().Background(ui.Hex("#000")).Clip()
		videoHost.HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputPointerMove:
				p.WakeControls()
			case ui.InputScroll:
				if !opts.mini && ev.DY != 0 {
					if time.Since(a.dramaWheelAt) >= 260*time.Millisecond {
						a.dramaWheelAt = time.Now()
						if ev.DY < 0 && opts.onPrev != nil {
							opts.onPrev()
						} else if ev.DY > 0 && opts.onNext != nil {
							opts.onNext()
						}
						return true
					}
				}
			}
			return false
		})

		videoHost.Children(func() {
			if bmp != nil && hasFrame && !snap.loading && snap.errorMsg == "" {
				fit := ui.Contain
				if snap.coverFill {
					fit = ui.Cover
				}
				ui.Image(c.Key(opts.keyPrefix+"-mpv-video-frame"), bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(fit)
			}

			if !opts.mini && !snap.loading && snap.errorMsg == "" {
				hit := ui.ButtonBase(c.Key(opts.keyPrefix+"-mpv-surface-hit")).Absolute().Fill().
					Background(ui.RGBA(0, 0, 0, 0)).FocusRing(false)
				if hit.Clicked() {
					now := time.Now()
					if !a.dramaClickAt.IsZero() && now.Sub(a.dramaClickAt) < 280*time.Millisecond {
						a.dramaClickAt = time.Time{}
						if opts.onToggleFS != nil {
							opts.onToggleFS()
						}
					} else {
						a.dramaClickAt = now
						p.TogglePause()
					}
				}
			}

			if snap.loading || (!hasFrame && snap.errorMsg == "") {
				msg := snap.loadingMsg
				if msg == "" {
					msg = "正在缓存"
				}
				ui.Box(c.Key(opts.keyPrefix+"-mpv-loading-mask")).Absolute().Fill().
					Background(ui.RGBA(0, 0, 0, 0.78)).Center().Children(func() {
					ui.Column(c).Center().Gap(12).Children(func() {
						ui.Spinner(c).Size(34, 34).TextColor(pal.accent).Label(msg)
						ui.Text(c, msg).FontSize(13).FontWeight(600).TextColor(ui.RGBA(255, 255, 255, 0.88))
					})
				})
			} else if snap.errorMsg != "" {
				ui.Box(c.Key(opts.keyPrefix+"-mpv-error-mask")).Absolute().Fill().
					Background(ui.RGBA(0, 0, 0, 0.88)).Center().Children(func() {
					ui.Column(c).Center().Gap(12).Children(func() {
						ui.Text(c, "暂时无法播放").FontSize(16).FontWeight(700).TextColor(white)
						ui.Text(c, snap.errorMsg).FontSize(12.5).TextColor(ui.RGBA(255, 255, 255, 0.75))
						retryBtn := ui.ButtonBase(c.Key(opts.keyPrefix+"-mpv-retry-btn")).Height(32).PaddingX(16).Radius(16).
							Background(pal.accent).Center().FocusRing(false)
						retryBtn.Children(func() {
							ui.Text(c, "重试").FontSize(12.5).FontWeight(600).TextColor(pal.onAccent)
						})
						if retryBtn.Clicked() && opts.onRetry != nil {
							opts.onRetry(snap.position)
						}
					})
				})
			} else if snap.stalled {
				ui.Box(c.Key(opts.keyPrefix+"-mpv-stall-pill")).Absolute().Fill().Center().Children(func() {
					ui.Box(c).Padding(10, 18, 10, 18).Radius(20).Background(ui.RGBA(0, 0, 0, 0.72)).
						Border(1, ui.RGBA(255, 255, 255, 0.14)).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
							ui.Spinner(c).Size(20, 20).TextColor(pal.accent).Label("正在缓存")
							ui.Text(c, "正在缓存").FontSize(12.5).FontWeight(600).TextColor(white)
						})
					})
				})
			}
		})

		// 2. Floating Overlay Control Bar (auto-hides when idle in playback, wakes on mouse move)
		showControls := !opts.mini && (snap.controlsVisible || snap.paused || snap.openMenu != "" || scrub.held)
		if showControls {
			a.mpvControlBar(c, p, snap, scrub, opts)
		}
	})
}

func (a *app) mpvControlBar(c *ui.Context, p *dramaMPVPlayer, snap dramaMPVSnapshot, st *scrubState, opts mpvStageOpts) {
	pal := a.pal

	bar := ui.Box(c.Key(opts.keyPrefix+"-mpv-bottom-controls")).Absolute().Left(0).Right(0).Bottom(0).
		Padding(26, 14, 10, 14).
		LinearGradient(ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(0, 0, 0, 0), At: 0},
				{Color: ui.RGBA(0, 0, 0, 0.85), At: 1},
			},
		})
	p.SetControlsHover(bar.Hovered())
	bar.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerMove {
			p.SetControlsHover(true)
		}
		return false
	})
	bar.Children(func() {
		ui.Column(c).Gap(6).Children(func() {
			// Inline submenu strip (opens cleanly above toolbar row, never occluded by HWND)
			if snap.openMenu != "" {
				ui.Row(c.Key("mpv-inline-menu")).AlignItems(ui.Center).Justify(ui.End).Gap(6).
					Padding(2, 0, 4, 0).Children(func() {
					switch snap.openMenu {
					case "speed":
						ui.Text(c, "倍速:").FontSize(11).TextColor(ui.RGBA(255, 255, 255, 0.55))
						for _, spd := range []float64{0.75, 1.0, 1.25, 1.5, 2.0, 3.0} {
							active := snap.speed == spd
							btn := ui.ButtonBase(c.Key(fmt.Sprintf("spd-%.2f", spd))).Height(24).PaddingX(9).Radius(6).
								Background(ternaryColor(active, pal.accent, ui.RGBA(255, 255, 255, 0.08))).
								Center().FocusRing(false)
							btn.Children(func() {
								ui.Text(c, fmt.Sprintf("%.2gx", spd)).FontSize(11.5).
									FontWeight(ternaryWeight(active, 700, 500)).
									TextColor(ternaryColor(active, pal.onAccent, white))
							})
							if btn.Clicked() {
								p.SetSpeed(spd)
							}
						}
					case "quality":
						ui.Text(c, "清晰度:").FontSize(11).TextColor(ui.RGBA(255, 255, 255, 0.55))
						for _, q := range snap.qualities {
							active := snap.quality == q
							btn := ui.ButtonBase(c.Key("q-" + q)).Height(24).PaddingX(9).Radius(6).
								Background(ternaryColor(active, pal.accent, ui.RGBA(255, 255, 255, 0.08))).
								Center().FocusRing(false)
							btn.Children(func() {
								ui.Text(c, q).FontSize(11.5).
									FontWeight(ternaryWeight(active, 700, 500)).
									TextColor(ternaryColor(active, pal.onAccent, white))
							})
							if btn.Clicked() {
								p.SetQuality(q)
							}
						}
					case "sleep":
						ui.Text(c, "定时:").FontSize(11).TextColor(ui.RGBA(255, 255, 255, 0.55))
						opts := []struct {
							label string
							mins  int
							endEp bool
						}{
							{"关闭", 0, false},
							{"播完本集", 0, true},
							{"15分", 15, false},
							{"30分", 30, false},
							{"60分", 60, false},
						}
						for idx, opt := range opts {
							btn := ui.ButtonBase(c.Key(fmt.Sprintf("sleep-%d", idx))).Height(24).PaddingX(9).Radius(6).
								Background(ui.RGBA(255, 255, 255, 0.08)).Center().FocusRing(false)
							btn.Children(func() {
								ui.Text(c, opt.label).FontSize(11.5).TextColor(white)
							})
							if btn.Clicked() {
								p.SetSleepMode(opt.mins, opt.endEp)
							}
						}
					}
				})
			}

			// Progress Slider
			dur := max(snap.duration, 1.0)
			if !st.active && !st.held {
				st.v = snap.position
			}
			slider := ui.SliderBase(c.Key(opts.keyPrefix+"-mpv-progress-slider"), &st.v, 0, dur).
				Height(14).FocusRing(false).Label("播放进度").Cursor(ui.CursorPointer)
			slider.HandleInput(func(ev ui.InputEvent) bool {
				switch ev.Kind {
				case ui.InputPointerDown:
					st.held = ev.Button == 0
				case ui.InputPointerUp:
					st.held = false
				}
				return false
			})
			switch {
			case st.held:
				st.active = true
			case st.active:
				st.active = false
				p.SeekAbsolute(min(st.v, max(0, dur-0.5)))
			case slider.Changed():
				p.SeekAbsolute(min(st.v, max(0, dur-0.5)))
			}

			hot := slider.Hovered() || st.held
			thick := float32(4)
			if hot {
				thick = 6
			}
			thick = slider.AnimateTo("thick", thick, ui.Snappy)
			knob := float32(0)
			if hot {
				knob = 1
			}
			knob = slider.AnimateTo("knob", knob, ui.Snappy)
			slider.Draw(func(painter *ui.Painter, r ui.Rect) {
				frac := float32(0)
				if dur > 0 {
					frac = float32(max(0, min(1, st.v/dur)))
				}
				y := r.Y + (r.H-thick)/2
				head := r.X + r.W*frac
				painter.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: thick}, ui.RGBA(255, 255, 255, 0.22), thick/2)
				if frac > 0 {
					painter.Fill(ui.Rect{X: r.X, Y: y, W: max(thick, head-r.X), H: thick}, pal.accent, thick/2)
				}
				if knob > 0.02 {
					kr := float32(6) * knob
					painter.Fill(ui.Rect{X: head - kr, Y: r.Y + r.H/2 - kr, W: kr * 2, H: kr * 2}, white, kr)
				}
			})

			// Bottom Toolbar Row (matching user's reference layout)
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				prevBtn := ui.ButtonBase(c.Key(opts.keyPrefix+"-mpv-prev-ep")).Size(28, 28).Radius(6).
					Background(ui.RGBA(255, 255, 255, 0.08)).Center().FocusRing(false)
				prevBtn.Children(func() { ui.Icon(c, iconPrev).Size(13, 13).TextColor(white) })
				if prevBtn.Clicked() && opts.onPrev != nil {
					opts.onPrev()
				}

				playBtn := ui.ButtonBase(c.Key(opts.keyPrefix+"-mpv-toggle-play")).Size(30, 30).Radius(15).
					Background(pal.accent).Center().FocusRing(false)
				playBtn.Children(func() {
					ic := iconPause
					if snap.paused {
						ic = iconPlay
					}
					ui.Icon(c, ic).Size(14, 14).TextColor(pal.onAccent)
				})
				if playBtn.Clicked() {
					p.TogglePause()
				}

				nextBtn := ui.ButtonBase(c.Key(opts.keyPrefix+"-mpv-next-ep")).Size(28, 28).Radius(6).
					Background(ui.RGBA(255, 255, 255, 0.08)).Center().FocusRing(false)
				nextBtn.Children(func() { ui.Icon(c, iconNext).Size(13, 13).TextColor(white) })
				if nextBtn.Clicked() && opts.onNext != nil {
					opts.onNext()
				}

				ui.Text(c, fmt.Sprintf("%s / %s", formatClockSec(snap.position), formatClockSec(snap.duration))).
					FontSize(12).TextColor(ui.RGBA(255, 255, 255, 0.85))

				if snap.stalled {
					ui.Text(c, "· 缓冲中").FontSize(11).TextColor(pal.accent)
				}

				ui.Spacer(c)

				qLabel := snap.quality
				if qLabel == "" {
					qLabel = "自动"
				}
				qBtn := ui.ButtonBase(c.Key("mpv-quality-btn")).Height(26).PaddingX(8).Radius(6).
					Background(ui.RGBA(255, 255, 255, 0.08)).Center().FocusRing(false)
				qBtn.Children(func() { ui.Text(c, qLabel).FontSize(11.5).TextColor(white) })
				if qBtn.Clicked() && len(snap.qualities) > 0 {
					p.mu.Lock()
					if p.openMenu == "quality" {
						p.openMenu = ""
					} else {
						p.openMenu = "quality"
					}
					p.mu.Unlock()
					p.requestRedraw()
				}

				spdBtn := ui.ButtonBase(c.Key("mpv-speed-btn")).Height(26).PaddingX(8).Radius(6).
					Background(ui.RGBA(255, 255, 255, 0.08)).Center().FocusRing(false)
				spdBtn.Children(func() { ui.Text(c, fmt.Sprintf("%.2gx", snap.speed)).FontSize(11.5).TextColor(white) })
				if spdBtn.Clicked() {
					p.mu.Lock()
					if p.openMenu == "speed" {
						p.openMenu = ""
					} else {
						p.openMenu = "speed"
					}
					p.mu.Unlock()
					p.requestRedraw()
				}

				fitLabel := "适应"
				if snap.coverFill {
					fitLabel = "铺满"
				}
				fitBtn := ui.ButtonBase(c.Key("mpv-fit-btn")).Height(26).PaddingX(8).Radius(6).
					Background(ui.RGBA(255, 255, 255, 0.08)).Center().FocusRing(false)
				fitBtn.Children(func() { ui.Text(c, fitLabel).FontSize(11.5).TextColor(white) })
				if fitBtn.Clicked() {
					p.ToggleCoverFill()
				}

				sleepText := "定时"
				if snap.sleepLabel != "" {
					sleepText = snap.sleepLabel
				}
				sleepBtn := ui.ButtonBase(c.Key("mpv-sleep-btn")).Height(26).PaddingX(8).Radius(6).
					Background(ternaryColor(snap.sleepLabel != "", pal.accent.Alpha(0.24), ui.RGBA(255, 255, 255, 0.08))).
					Center().FocusRing(false)
				sleepBtn.Children(func() {
					ui.Text(c, sleepText).FontSize(11.5).TextColor(ternaryColor(snap.sleepLabel != "", pal.accent, white))
				})
				if sleepBtn.Clicked() {
					p.mu.Lock()
					if p.openMenu == "sleep" {
						p.openMenu = ""
					} else {
						p.openMenu = "sleep"
					}
					p.mu.Unlock()
					p.requestRedraw()
				}

				muteBtn := ui.ButtonBase(c.Key(opts.keyPrefix+"-mpv-mute-btn")).Size(28, 26).Radius(6).
					Background(ui.RGBA(255, 255, 255, 0.08)).Center().FocusRing(false)
				muteBtn.Children(func() {
					ic := iconVolume
					if snap.muted {
						ic = iconMute
					}
					ui.Icon(c, ic).Size(14, 14).TextColor(white)
				})
				if muteBtn.Clicked() {
					p.ToggleMute()
				}

				if a.videoDownloads == nil {
					a.videoDownloads = newVideoDownloadManager(
						func() {
							if a.win != nil {
								a.win.Update(func() { a.redraw() })
							}
						},
						func(msg string) {
							if a.win != nil {
								a.win.Update(func() {
									a.toast = "下载失败: " + msg
									a.redraw()
								})
							}
						},
					)
				}
				dlStatus := a.videoDownloads.Status(snap.downloadKey)
				dlLabel := "下载"
				dlBg := ui.RGBA(255, 255, 255, 0.08)
				dlColor := white
				if dlStatus.Done || snap.isLocal {
					dlLabel = "本地✓"
					dlBg = ui.RGBA(34, 197, 94, 0.20)
					dlColor = ui.Hex("#4ade80")
				} else if dlStatus.Active {
					if dlStatus.Progress >= 0 {
						dlLabel = fmt.Sprintf("%d%%", dlStatus.Progress)
					} else {
						dlLabel = fmt.Sprintf("%.1fMB", dlStatus.MB)
					}
					dlBg = pal.accent.Alpha(0.24)
					dlColor = pal.accent
				}
				dlBtn := ui.ButtonBase(c.Key(opts.keyPrefix+"-mpv-dl-btn")).Height(26).PaddingX(8).Radius(6).
					Background(dlBg).Center().FocusRing(false)
				dlBtn.Children(func() { ui.Text(c, dlLabel).FontSize(11.5).TextColor(dlColor) })
				if dlBtn.Clicked() {
					if dlStatus.Done || snap.isLocal {
						a.toast = "已离线缓存到本地，下次播放直接秒开"
						a.redraw()
					} else if snap.streamURL != "" && snap.downloadKey != "" {
						a.videoDownloads.Toggle(snap.downloadKey, snap.streamURL)
					}
				}

				if opts.allowPiP {
					pipBtn := ui.ButtonBase(c.Key(opts.keyPrefix+"-mpv-pip-btn")).Height(26).PaddingX(8).Radius(6).
						Background(ui.RGBA(255, 255, 255, 0.08)).Center().FocusRing(false)
					pipBtn.Children(func() { ui.Text(c, "小窗").FontSize(11.5).TextColor(white) })
					if pipBtn.Clicked() {
						if a.win != nil && a.win.IsFullScreen() {
							a.win.SetFullScreen(false)
						}
						a.activeDramaTab = 0
						a.dramaMiniPiP = true
						a.redraw()
					}
				}

				fsLabel := "全屏"
				if opts.isFullscreen {
					fsLabel = "退出"
				}
				fsBtn := ui.ButtonBase(c.Key(opts.keyPrefix+"-mpv-fs-btn")).Height(26).PaddingX(8).Radius(6).
					Background(ui.RGBA(255, 255, 255, 0.08)).Center().FocusRing(false)
				fsBtn.Children(func() { ui.Text(c, fsLabel).FontSize(11.5).TextColor(white) })
				if fsBtn.Clicked() && opts.onToggleFS != nil {
					opts.onToggleFS()
				}
			})
		})
	})
}

func ternaryColor(cond bool, a, b ui.Color) ui.Color {
	if cond {
		return a
	}
	return b
}

func ternaryWeight(cond bool, a, b int) int {
	if cond {
		return a
	}
	return b
}
