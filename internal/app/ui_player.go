package app

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/player"
)

// scrubState is a progress bar's own: the value dragged, while it is, and
// the levels of the music its smoke follows.
type scrubState struct {
	v float64
	// held is set while the pointer pressed on the bar is down, wherever
	// it has gone since: Pressed is false off the bar, which is thin.
	held   bool
	active bool // dragged since the last frame, to seek once let go
	level  barState
}

func secs(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// scrubber shows how far the track is, and seeks where it is dragged or
// clicked: the bar thickens under the pointer, and its knob shows. With a
// smoke color, the bar is a comet while music plays: what has played is a
// streak brightening to the playhead, which glows and trails smoke that
// rises and fades, thicker as the music is louder.
func (a *app) scrubber(c *ui.Context, st *scrubState, track, fill ui.Color, height float32, smoke ui.Color) ui.Element {
	pl := a.pl
	dur := pl.Duration().Seconds()
	if !st.active && !st.held {
		st.v = pl.Position().Seconds()
	}
	s := ui.SliderBase(c, &st.v, 0, max(dur, 1)).Height(height).FocusRing(false).Label("播放进度").Cursor(ui.CursorPointer)
	// The press and its release come to the bar wherever the pointer is,
	// and go on to the slider, which follows the pointer.
	s.HandleInput(func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputPointerDown:
			st.held = ev.Button == 0
		case ui.InputPointerUp:
			st.held = false
		}
		return false
	})
	pressed := st.held
	switch {
	case pressed:
		st.active = true
	case st.active:
		// Let go: there, but not right at the end, which would end the
		// song as it begins to play.
		st.active = false
		pl.Seek(secs(min(st.v, max(0, dur-1))))
	case s.Changed():
		pl.Seek(secs(min(st.v, max(0, dur-1))))
	}
	hot := s.Hovered() || pressed
	thick := float32(4)
	if hot {
		thick = 6
	}
	thick = s.AnimateTo("thick", thick, ui.Snappy)
	knob := float32(0)
	if hot {
		knob = 1
	}
	knob = s.AnimateTo("knob", knob, ui.Snappy)
	// The smoke settles away as the music pauses, and while dragging.
	smoking := float32(0)
	if smoke.A > 0 && a.settings.Smoke && pl.Playing() && !pl.Loading() && !st.active {
		smoking = 1
	}
	smoking = s.AnimateTo("smoke", smoking, ui.Animation{Duration: 600 * time.Millisecond})
	s.Draw(func(p *ui.Painter, r ui.Rect) {
		at := st.v
		if !st.active {
			at = pl.Position().Seconds()
		}
		frac := float32(0)
		if dur > 0 {
			frac = float32(min(1, max(0, at/dur)))
		}
		y := r.Y + (r.H-thick)/2
		head, cy := r.X+r.W*frac, r.Y+r.H/2
		p.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: thick}, track, thick/2)
		// What has downloaded, a shade lighter.
		if got, ok := pl.Downloaded(); ok && float32(got) < 1 {
			p.Fill(ui.Rect{X: r.X, Y: y, W: r.W * float32(got), H: thick}, track, thick/2)
		}
		played := ui.Rect{X: r.X, Y: y, W: max(thick, head-r.X), H: thick}
		if smoking > 0.01 {
			// A streak of light, brightest at the head.
			p.FillGradient(played, ui.LinearGradient{Angle: 90, Oklab: true,
				From: fill.Mix(smoke, smoking).Alpha(0.3), To: fill.Mix(smoke, 0.8*smoking)}, thick/2)
			lv, live := pl.Levels()
			st.level.step(p.Now(), lv, live)
			bass := st.level.group(0, 6)
			drawSmoke(p, head, cy, p.Now(), bass, smoke, smoking)
			// The glow of the head, swelling with the bass, and its core.
			glow := 9 + 8*bass
			p.Shadow(ui.Rect{X: head, Y: cy}, 0, 0, 0, glow, 2.5+2.5*bass, smoke.Alpha(0.95*smoking))
			core := thick * (1 + 0.25*bass)
			p.Fill(ui.Rect{X: head - core/2, Y: cy - core/2, W: core, H: core}, white.Mix(smoke, 0.15).Alpha(smoking), core/2)
		} else {
			p.Fill(played, fill, thick/2)
		}
		if knob > 0.01 {
			k := 12 * knob
			p.Shadow(ui.Rect{X: head - k/2, Y: r.Y + (r.H-k)/2, W: k, H: k}, k/2, 0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.3))
			p.Fill(ui.Rect{X: head - k/2, Y: r.Y + (r.H-k)/2, W: k, H: k}, fill, k/2)
		}
		switch {
		case smoking > 0.01 && (pl.Playing() || smoking < 1):
			// The smoke drifts slowly, under a point a frame at 30 frames
			// a second, which show it smooth for a quarter of what a 120 Hz
			// display would draw.
			p.After(time.Second / 30)
		case pl.Playing() && !st.active && dur > 0:
			// Again when the fill has moved a pixel of the screen, which
			// takes a good part of a second, rather than every frame.
			perPixel := dur / float64(r.W*p.Scale())
			p.After(max(16*time.Millisecond, secs(perPixel)))
		}
	})
	return s
}

// Smoke from the playhead: wisps shed one after another, each drifting
// back along the bar and rising, growing and fading over its life. Where a
// wisp is follows from the time alone, so nothing is kept between frames.
const (
	smokeLife  = 1.4 // seconds
	smokeWisps = 36  // alive at once, at most
)

// drawSmoke draws the smoke of a playhead at (x, y) at now, thicker as
// loud (0 to 1) is higher, at opacity shown.
func drawSmoke(p *ui.Painter, x, y float32, now time.Time, loud float32, color ui.Color, shown float32) {
	t := float64(now.UnixMilli()) / 1000
	interval := smokeLife / smokeWisps
	first := math.Floor(t / interval)
	for j := range smokeWisps {
		k := first - float64(j)
		age := float32(t - k*interval)
		if age < 0 || age > smokeLife {
			continue
		}
		// A wisp of its own: how fast it drifts and rises, how it curls,
		// how large it grows. Quiet music sheds fewer of them.
		r := func(o float64) float32 { return lineRandom(k, o) }
		if r(5) > 0.6+0.4*loud {
			continue
		}
		f := age / smokeLife
		wx := x - age*(12+22*r(1))
		wy := y - age*(12+18*r(2)) + float32(math.Sin(float64(age)*(2.5+2*float64(r(3)))+float64(r(4))*2*math.Pi))*6*f
		size := 3 + f*(12+10*r(4))
		alpha := 0.5 * float32(math.Pow(float64(1-f), 1.4)) * shown * (0.75 + 0.5*loud)
		p.Shadow(ui.Rect{X: wx, Y: wy}, 0, 0, 0, size, size*0.45, color.Alpha(alpha))
	}
}

// tickTimes redraws the view as the next second of the track begins, for
// the times shown.
func (a *app) tickTimes(c *ui.Context) {
	if a.pl.Playing() && a.pl.Ready() {
		pos := a.pl.Position()
		c.After(time.Second - pos%time.Second + 10*time.Millisecond)
		a.pl.CheckLookaheadPreload()
	}
}

// volumeButton is the speaker, which opens the volume in a popover above
// it, as an AppKit popover: a native slider standing up, the volume in
// percent over it. The wheel over the speaker turns it up and down
// without opening it.
func (a *app) volumeButton(c *ui.Context, color ui.Color) {
	b := iconButton(c.Key("volume-button"), volumeIcon(a.volume), 16, color, "音量")
	if b.Clicked() {
		a.volumeOpen = !a.volumeOpen
	}
	b.HandleInput(func(ev ui.InputEvent) bool { return a.scrollVolume(ev) })
	pop := popoverColors(a.pal.dark)
	ui.PopoverBase(c.Key("volume-popover"), b, &a.volumeOpen, func(panel ui.Element) {
		const arrow = 7
		panel.AttachTo(b, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, arrow+3, 0).Width(52).Padding(11, 0, 12, 0).
			Radius(12).Background(pop.fill).Border(0.5, pop.edge).Shadow(0, 8, 24, -4, ui.RGBA(0, 0, 0, 0.2)).
			AlignItems(ui.Center).Gap(8).Label("音量")
		panel.Draw(func(p *ui.Painter, r ui.Rect) {
			// The arrow pointing at the speaker, its sides edged as the
			// panel is, over the panel's border.
			cx, foot := r.X+r.W/2, r.Y+r.H
			tip := (&ui.Path{}).MoveTo(cx-arrow-1, foot-0.75).LineTo(cx-1.2, foot+arrow-1.2).
				QuadTo(cx, foot+arrow, cx+1.2, foot+arrow-1.2).LineTo(cx+arrow+1, foot-0.75).Close()
			p.FillPath(tip, pop.fill)
			edge := (&ui.Path{}).MoveTo(cx-arrow-1, foot).LineTo(cx-1.2, foot+arrow-1.2).
				QuadTo(cx, foot+arrow, cx+1.2, foot+arrow-1.2).LineTo(cx+arrow+1, foot)
			p.StrokePath(edge, 0.5, pop.edge)
		})
		ui.Textf(c, "%d%%", int(a.volume*100+0.5)).FontSize(12).FontWeight(500).FontFeatures("tnum").TextColor(a.pal.muted)
		a.nativeVolumeSlider(c, pop)
	})
}

// popover holds the colors of a popover as AppKit draws them.
type popover struct {
	fill, edge, track, knob ui.Color
}

func popoverColors(dark bool) popover {
	if dark {
		return popover{fill: ui.Hex("#2b2b2e"), edge: ui.RGBA(255, 255, 255, 0.14), track: ui.RGBA(255, 255, 255, 0.16), knob: ui.Hex("#ececec")}
	}
	return popover{fill: ui.Hex("#f6f6f6"), edge: ui.RGBA(0, 0, 0, 0.12), track: ui.RGBA(0, 0, 0, 0.12), knob: ui.Hex("#ffffff")}
}

// nativeVolumeSlider is a vertical slider as AppKit draws one: a thin
// track, filled with the accent from the foot to a round knob.
func (a *app) nativeVolumeSlider(c *ui.Context, pop popover) {
	const knob, track = 20, 4
	s := ui.SliderBase(c.Key("volume"), &a.volume, 0, 1).Vertical().Size(knob+8, 124).PaddingY(knob / 2).
		Step(0.01).AutoFocus().FocusRing(false).Label("音量")
	if s.Changed() {
		a.pl.SetVolume(a.volume)
	}
	s.HandleInput(func(ev ui.InputEvent) bool { return a.scrollVolume(ev) })
	pressed := s.Pressed()
	v := float32(a.volume)
	accent := a.pal.accent
	s.Draw(func(p *ui.Painter, r ui.Rect) {
		top, foot := r.Y+knob/2, r.Y+r.H-knob/2
		x := r.X + (r.W-track)/2
		y := foot - (foot-top)*v
		p.Fill(ui.Rect{X: x, Y: top - track/2, W: track, H: foot - top + track}, pop.track, track/2)
		p.Fill(ui.Rect{X: x, Y: y, W: track, H: foot - y + track/2}, accent, track/2)
		k := ui.Rect{X: r.X + (r.W-knob)/2, Y: y - knob/2, W: knob, H: knob}
		p.Shadow(k, knob/2, 0, 0.5, 1.5, 0, ui.RGBA(0, 0, 0, 0.3))
		p.Shadow(k, knob/2, 0, 1, 4, 0, ui.RGBA(0, 0, 0, 0.12))
		fill := pop.knob
		if pressed {
			fill = fill.Mix(ui.RGB(0, 0, 0), 0.06)
		}
		p.Fill(k, fill, knob/2)
		p.Stroke(k, ui.RGBA(0, 0, 0, 0.08), knob/2, 0.5)
	})
}

// scrollVolume turns the volume up as the wheel or the fingers scroll up.
func (a *app) scrollVolume(ev ui.InputEvent) bool {
	if ev.Kind != ui.InputScroll {
		return false
	}
	a.volume = min(1, max(0, a.volume-float64(ev.DY)/400))
	a.pl.SetVolume(a.volume)
	return true
}

// volumeIcon is the speaker for volume v: silent, or with one or two waves.
func volumeIcon(v float64) *ui.SVG {
	switch {
	case v == 0:
		return iconMute
	case v < 0.4:
		return iconVolumeLow
	default:
		return iconVolume
	}
}

// muteButton is the speaker, which mutes and unmutes.
func (a *app) muteButton(c *ui.Context, color ui.Color) {
	icon := iconVolume
	if a.volume == 0 {
		icon = iconMute
	}
	if iconButton(c.Key("mute"), icon, 16, color, "静音").Clicked() {
		if a.volume > 0 {
			a.mutedFrom, a.volume = a.volume, 0
		} else {
			a.volume = max(a.mutedFrom, 0.5)
		}
		a.pl.SetVolume(a.volume)
	}
}

// volumeSlider is a slim slider with the speaker before it, which mutes.
func (a *app) volumeSlider(c *ui.Context, color, track ui.Color, width float32) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		a.muteButton(c, color)
		s := ui.SliderBase(c.Key("volume"), &a.volume, 0, 1).Width(width).Height(16).FocusRing(false).Label("音量")
		if s.Changed() {
			a.pl.SetVolume(a.volume)
		}
		hot := s.Hovered() || s.Pressed()
		thick := float32(4)
		if hot {
			thick = 5
		}
		thick = s.AnimateTo("thick", thick, ui.Snappy)
		v := float32(a.volume)
		s.Draw(func(p *ui.Painter, r ui.Rect) {
			y := r.Y + (r.H-thick)/2
			p.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: thick}, track, thick/2)
			p.Fill(ui.Rect{X: r.X, Y: y, W: max(thick, r.W*v), H: thick}, color, thick/2)
		})
	})
}

// transport is the row of controls: shuffle, previous, play, next, repeat.
func (a *app) transport(c *ui.Context, color, dim, on ui.Color, size float32) {
	pl := a.pl
	ui.Row(c).Gap(size * 0.55).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		shuffle, shuffleTip := dim, "随机播放：关闭"
		if pl.Shuffle() {
			shuffle, shuffleTip = on, "随机播放：开启"
		}
		if iconButton(c.Key("shuffle"), iconShuffle, size*0.62, shuffle, shuffleTip).Clicked() {
			pl.ToggleShuffle()
		}
		if iconButton(c.Key("prev"), iconPrev, size*0.85, color, "上一首").Clicked() {
			pl.Prev()
		}
		// Modern circular glowing play button (FlashVCP Brand Style)
		playTip := "播放"
		if pl.Playing() {
			playTip = "暂停"
		}
		playBtn := ui.ButtonBase(c.Key("play")).Size(size*1.48, size*1.48).Radius(size*0.74).
			Background(on).Center().Shadow(0, 3, 10, 0, on.Alpha(0.32)).FocusRing(false).Label("播放/暂停").Tooltip(playTip)
		if playBtn.Hovered() {
			playBtn.Background(on.Alpha(0.85))
		}
		playBtn.Children(func() {
			pIcon := iconPlay
			if pl.Playing() {
				pIcon = iconPause
			}
			ui.Icon(c, pIcon).Size(size*0.7, size*0.7).TextColor(a.pal.onAccent)
		})
		if playBtn.Clicked() {
			if !pl.Playing() {
				a.stopOtherAudioSources("music")
			}
			pl.TogglePlay()
		}
		if iconButton(c.Key("next"), iconNext, size*0.85, color, "下一首").Clicked() {
			a.stopOtherAudioSources("music")
			pl.Next()
		}
		repeat, ricon, repeatTip := dim, iconRepeat, "顺序播放（不循环）"
		switch pl.Repeat() {
		case player.RepeatAll:
			repeat, repeatTip = on, "列表循环"
		case player.RepeatOne:
			repeat, ricon, repeatTip = on, iconRepeat1, "单曲循环"
		}
		if iconButton(c.Key("repeat"), ricon, size*0.62, repeat, repeatTip).Clicked() {
			pl.CycleRepeat()
		}
	})
}

// playerBar runs along the foot of the content: what plays, its controls
// and its progress, and the volume.
func (a *app) playerBar(c *ui.Context) {
	if a.pl != nil && a.pl.Playing() && a.radio.playing != nil {
		a.stopRadio()
	}
	if a.radio.playing != nil {
		a.radioPlayerBar(c)
		return
	}
	if a.audiobookPlaying && a.audiobookTrack != nil {
		a.audiobookPlayerBar(c)
		return
	}

	p := a.pal
	pl := a.pl
	tr := pl.Current()
	a.tickTimes(c)
	if a.picked.id != 0 && (tr == nil || tr.ID != a.picked.id || pl.Playing()) {
		// Played, or gone: it says what it is again.
		a.picked = pickedUp{}
	}
	// Clean adaptive frosted glass background bar with subtle border & light-aware shadow
	barShadow := ui.RGBA(0, 0, 0, 0.07)
	if p.dark {
		barShadow = ui.RGBA(0, 0, 0, 0.35)
	}
	ui.Box(c.Key("playerbar-bg")).Absolute().Left(0).Right(0).Bottom(0).Height(playerBarHeight).
		Background(p.card.Alpha(0.97)).Border(1, p.hairline.Alpha(0.55)).
		Shadow(0, -4, 16, 0, barShadow)

	const controls = 2*32 + 104 + 24 // lyrics, queue and inline volume slider
	ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).Height(playerBarHeight).PaddingX(24).Gap(20).AlignItems(ui.Center).Children(func() {
		// What plays.
		ui.Row(c).Grow(1).Basis(0).MinWidth(180).Children(func() {
			if tr == nil {
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(52, 52).Radius(10).Background(p.hover).Center().Children(func() {
						ui.Icon(c, iconNote).Size(18, 18).TextColor(p.faint)
					})
					ui.Text(c, "未在播放").FontSize(13).TextColor(p.muted)
				})
				return
			}
			info := ui.ButtonBase(c.Key("info")).Gap(12).AlignItems(ui.Center).FocusRing(false).Shrink(1).MinWidth(0).Label("打开正在播放")
			hovered := info.Hovered()
			coverShadow := ui.RGBA(0, 0, 0, 0.12)
			if p.dark {
				coverShadow = ui.RGBA(0, 0, 0, 0.4)
			}
			info.Children(func() {
				ui.Box(c).Size(52, 52).Radius(10).Clip().Border(1, p.hairline.Alpha(0.7)).
					Shadow(0, 2, 8, 0, coverShadow).Children(func() {
					a.cover(c, tr.Album.PicURL, 120, 52, 10)
					if hovered {
						ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(10).Center().
							Background(ui.RGBA(0, 0, 0, 0.42)).TextColor(white).Children(func() {
							ui.Icon(c, iconDown).Size(20, 20).Rotate(180)
						})
					}
				})
				ui.Column(c).Shrink(1).MinWidth(0).Gap(4).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, tr.Name).FontSize(14).FontWeight(650).SingleLine()
						
						// 动态专线与音质真实徽标
						badgeLabel := "SQ 320K"
						badgeBg, badgeBorder, badgeFg := qualityBadgeColors(p.dark, "sq")
						if st := pl.Stream(); st != nil {
							switch {
							case st.Source == "audiobook":
								badgeLabel = "📻 有声专线"
								badgeBg, badgeBorder, badgeFg = qualityBadgeColors(p.dark, "audiobook")
							case st.Level == "lossless" || st.Level == "hires" || st.Type == "flac":
								badgeLabel = "FLAC · VIP母带"
								badgeBg, badgeBorder, badgeFg = qualityBadgeColors(p.dark, "vip")
							case st.Source == "cold":
								badgeLabel = "SQ · 4000万冷库"
								badgeBg, badgeBorder, badgeFg = qualityBadgeColors(p.dark, "cold")
							case st.Source == "edge-cache":
								badgeLabel = "SQ · 极速专线"
								badgeBg, badgeBorder, badgeFg = qualityBadgeColors(p.dark, "sq")
							default:
								badgeLabel = "SQ 320K · 专线直通"
								badgeFg = p.accent
								badgeBg = p.accent.Alpha(0.12)
								badgeBorder = p.accent.Alpha(0.35)
							}
						}
						ui.Box(c).Padding(1, 5, 1, 5).Radius(5).Background(badgeBg).
							Border(0.8, badgeBorder).Children(func() {
							ui.Text(c, badgeLabel).FontSize(10.5).FontWeight(700).TextColor(badgeFg)
						})
					})
					// What it is waiting on shows in place of the artists.
					var sub string
					color := p.muted
					switch {
					case a.picked.id == tr.ID:
						sub = a.picked.heard
					case pl.Loading():
						sub = "正在缓冲…"
					case pl.Err() != "":
						sub, color = pl.Err(), p.accent
					}
					if sub == "" {
						a.artistLinks(c, tr, p.muted, p.text).FontSize(12).SingleLine()
					} else {
						ui.Text(c, sub).FontSize(12).TextColor(color).SingleLine()
					}
				})
			})
			if info.Clicked() {
				a.nowPlaying = true
				a.npPane = a.lyricsPaneChosen()
			}
			a.likeButton(c.Key("like"), tr, 16, p.muted).Margin(0, 0, 0, 4).Shrink(0)
		})

		// Controls over the progress.
		ui.Column(c).Width(460).Shrink(1).MinWidth(300).Gap(4).AlignItems(ui.Stretch).Children(func() {
			a.transport(c, p.text, p.muted, p.accent, 21)
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, clock(pl.Position())).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).Width(38).TextAlign(ui.End)
				a.scrubber(c.Key("bar-scrub"), &a.barScrub, p.press, p.text.Alpha(0.75), 14, p.accent).Grow(1)
				ui.Text(c, clock(pl.Duration())).FontSize(11.5).FontFeatures("tnum").TextColor(p.faint).Width(38)
			})
		})

		// Desktop Lyrics, floating Queue Drawer and inline volume slider.
		ui.Row(c).Grow(1).Basis(0).MinWidth(controls).Justify(ui.End).AlignItems(ui.Center).Gap(8).Children(func() {
			lyrColor := p.muted
			if a.desktopLyricWin != nil {
				lyrColor = p.accent
			}
			lyrLabel := "桌面歌词"
			if tr != nil && tr.ProgramID != 0 {
				lyrLabel = "节目简介"
			}
			if iconButton(c.Key("lyrics"), iconDesktopLyric, 17, lyrColor, lyrLabel).Clicked() {
				if tr != nil && tr.ProgramID != 0 {
					a.nowPlaying, a.npPane = true, a.lyricsPaneChosen()
				} else {
					a.toggleDesktopLyric()
				}
			}
			tbColor := p.muted
			if a.taskbarPlayerWin != nil {
				tbColor = p.accent
			}
			if iconButton(c.Key("taskbar-player"), iconTaskbarPlayer, 16, tbColor, "任务栏播放器").Clicked() {
				a.toggleTaskbarPlayer()
			}

			queueColor := p.muted
			if a.playlistDrawerOpen {
				queueColor = p.accent
			}
			if iconButton(c.Key("queue"), iconQueue, 16, queueColor, "播放列表").Clicked() {
				a.playlistDrawerOpen = !a.playlistDrawerOpen
			}
			a.volumeSlider(c, p.text.Alpha(0.75), p.press, 72)
		})
	})
}

// audiobookPlayerBar renders the dedicated audiobook & novel playback bar at the bottom.
func (a *app) audiobookPlayerBar(c *ui.Context) {
	p := a.pal
	ab := a.audiobookTrack
	if ab == nil {
		return
	}

	ui.Box(c.Key("playerbar-bg")).Absolute().Left(0).Right(0).Bottom(0).Height(playerBarHeight).
		Background(p.card.Alpha(0.96)).Border(1, p.hairline.Alpha(0.35)).
		Shadow(0, -6, 24, 0, ui.RGBA(0, 0, 0, 0.35))

	const controls = 3*32 + 2*4
	ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).Height(playerBarHeight).PaddingX(24).Gap(20).AlignItems(ui.Center).Children(func() {
		// 1. 左侧书目与章节信息
		ui.Row(c).Grow(1).Basis(0).MinWidth(150).Children(func() {
			info := ui.ButtonBase(c.Key("ab-info")).Gap(12).AlignItems(ui.Center).FocusRing(false).Shrink(1).MinWidth(0).Label("查看书本详情")
			info.Children(func() {
				ui.Box(c).Size(50, 50).Radius(10).Clip().Border(1, ui.RGBA(255, 255, 255, 0.12)).
					Shadow(0, 4, 12, 0, ui.RGBA(0, 0, 0, 0.4)).Children(func() {
					a.cover(c, ab.CoverURL, 120, 50, 10)
				})
				ui.Column(c).Shrink(1).MinWidth(0).Gap(3).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, ab.ChapterTitle).FontSize(13.5).FontWeight(600).SingleLine()

						badgeText := "📻 有声专线"
						badgeColor := ui.RGB(245, 158, 11)
						if ab.Type == "novel" {
							badgeText = "🎧 智能朗读"
							badgeColor = ui.RGB(34, 197, 94)
						}
						ui.Box(c).Padding(1, 5, 1, 5).Radius(4).Background(badgeColor.Alpha(0.15)).
							Border(0.8, badgeColor.Alpha(0.4)).Children(func() {
							ui.Text(c, badgeText).FontSize(12).FontWeight(750).TextColor(badgeColor)
						})
					})
					sub := fmt.Sprintf("《%s》 · %s", ab.BookTitle, ab.Author)
					ui.Text(c, sub).FontSize(12).TextColor(p.muted).SingleLine()
				})
			})
			if info.Clicked() {
				if ab.Type == "audiobook" {
					a.audiobookDrawerOpen = !a.audiobookDrawerOpen
				} else if ab.Type == "novel" {
					if a.novelActiveBook != nil && a.novelActiveChapter != nil {
						a.openNovelReader(*a.novelActiveBook, a.novelActiveChapter.Index)
					}
				}
			}
		})

		// 2. 中间播控与进度条
		ui.Column(c).Width(440).Shrink(1).MinWidth(300).Gap(0).AlignItems(ui.Stretch).Children(func() {
			// Transport Buttons: 上一集 | 播放/暂停 | 下一集
			ui.Row(c).Height(32).Justify(ui.Center).AlignItems(ui.Center).Gap(16).Children(func() {
				if iconButton(c.Key("ab-prev"), iconPrev, 18, p.muted, "上一集").Clicked() {
					a.audiobookPrevChapter()
				}

				// Play / Pause Button
				pIcon := iconPause
				if a.audiobookIsPaused {
					pIcon = iconPlay
				}
				btn := ui.ButtonBase(c.Key("ab-toggle")).Size(34, 34).Radius(17).Background(p.accent).
					AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label("播放/暂停")
				btn.Children(func() {
					ui.Icon(c, pIcon).Size(16, 16).TextColor(white)
				})
				if btn.Clicked() {
					a.toggleAudiobookPlay()
				}

				if iconButton(c.Key("ab-next"), iconNext, 18, p.muted, "下一集").Clicked() {
					a.audiobookNextChapter()
				}
			})

			// Scrubber Slider
			curSec := a.audiobookCurrentSec
			durSec := max(a.audiobookDurationSec, 1)
			ui.Row(c).Gap(10).AlignItems(ui.Center).Margin(-2, 0, 0, 0).Children(func() {
				ui.Text(c, clock(secs(curSec))).FontSize(12).FontFeatures("tnum").TextColor(p.faint).Width(34).TextAlign(ui.End)

				// Slider
				val := curSec
				s := ui.SliderBase(c.Key("ab-scrub"), &val, 0, durSec).Height(14).FocusRing(false).Label("进度")
				if s.Changed() {
					a.seekAudiobook(val)
				}
				s.Grow(1)
				s.Draw(func(painter *ui.Painter, r ui.Rect) {
					thick := float32(4)
					frac := float32(min(1, max(0, curSec/durSec)))
					y := r.Y + (r.H-thick)/2
					painter.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: thick}, p.press, thick/2)
					painter.Fill(ui.Rect{X: r.X, Y: y, W: r.W * frac, H: thick}, p.accent, thick/2)
					knobX := r.X + r.W*frac
					knobY := r.Y + r.H/2
					painter.Fill(ui.Rect{X: knobX - 4, Y: knobY - 4, W: 8, H: 8}, white, 4)
				})

				ui.Text(c, clock(secs(durSec))).FontSize(12).FontFeatures("tnum").TextColor(p.faint).Width(34)
			})
		})

		// 3. 右侧音量与关闭
		ui.Row(c).Grow(1).Basis(0).MinWidth(controls).Justify(ui.End).AlignItems(ui.Center).Gap(10).Children(func() {
			a.volumeButton(c, p.text.Alpha(0.75))
			if iconButton(c.Key("ab-close"), iconCross, 16, p.muted, "退出播放").Clicked() {
				a.stopAudiobook()
			}
		})
	})
}

// radioPlayerBar renders white noise & global radio playback in the unified bottom player bar.
func (a *app) radioPlayerBar(c *ui.Context) {
	p := a.pal
	st := a.radio.playing
	if st == nil {
		return
	}

	barShadow := ui.RGBA(0, 0, 0, 0.07)
	if p.dark {
		barShadow = ui.RGBA(0, 0, 0, 0.35)
	}
	ui.Box(c.Key("playerbar-bg")).Absolute().Left(0).Right(0).Bottom(0).Height(playerBarHeight).
		Background(p.card.Alpha(0.97)).Border(1, p.hairline.Alpha(0.55)).
		Shadow(0, -4, 16, 0, barShadow)

	const controls = 2*32 + 104 + 24
	ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).Height(playerBarHeight).PaddingX(24).Gap(20).AlignItems(ui.Center).Children(func() {
		// 1. 左侧：电台/白噪音封面、名称、实时徽标与状态
		ui.Row(c).Grow(1).Basis(0).MinWidth(180).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(52, 52).Radius(10).Background(p.accent.Alpha(0.12)).Clip().Center().
				Border(1, p.hairline.Alpha(0.7)).Children(func() {
				if st.Favicon != "" {
					a.rawCoverFill(c, st.Favicon, 10)
				} else {
					ui.Icon(c, iconHeadset).Size(22, 22).TextColor(p.accent)
				}
			})
			ui.Column(c).Shrink(1).MinWidth(0).Gap(4).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, st.Name).FontSize(14).FontWeight(650).SingleLine().Shrink(1).MinWidth(0)
					badgeLabel := "LIVE RADIO"
					if strings.HasPrefix(st.StationUUID, "wn-") {
						badgeLabel = "纯净白噪音"
					}
					sqBg, sqBorder, sqFg := qualityBadgeColors(p.dark, "sq")
					ui.Box(c).Padding(1, 5, 1, 5).Radius(5).Background(sqBg).Border(0.8, sqBorder).Children(func() {
						ui.Text(c, badgeLabel).FontSize(10.5).FontWeight(700).TextColor(sqFg)
					})
				})
				subParts := []string{}
				if a.radio.status != "" {
					subParts = append(subParts, a.radio.status)
				}
				if st.Country != "" {
					subParts = append(subParts, st.Country)
				}
				if st.Bitrate > 0 {
					subParts = append(subParts, fmt.Sprintf("%dK %s", st.Bitrate, st.Codec))
				}
				if len(subParts) == 0 {
					subParts = append(subParts, "24H 实时音频流")
				}
				ui.Text(c, strings.Join(subParts, " · ")).FontSize(12).TextColor(p.muted).SingleLine()
			})
		})

		// 2. 中间：统一暂停/继续按钮 + 实时流说明
		ui.Column(c).Grow(1.25).Basis(0).MaxWidth(560).AlignItems(ui.Center).Gap(5).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
				playIcon := iconPause
				playLabel := "暂停"
				if a.radio.paused {
					playIcon = iconPlay
					playLabel = "继续"
				}
				playBtn := ui.ButtonBase(c.Key("radio-bar-play")).Size(38, 38).Radius(19).Center().
					Background(p.accent).TextColor(p.onAccent).FocusRing(false).Label(playLabel)
				playBtn.Children(func() {
					ui.Icon(c, playIcon).Size(15, 15)
				})
				if playBtn.Clicked() && a.cinemaMPV != nil {
					if a.radio.paused {
						a.stopOtherAudioSources("radio")
					}
					a.cinemaMPV.TogglePause()
				}
			})
			ui.Text(c, "24H 实时音频流 · 无进度限制").FontSize(11.5).TextColor(p.faint)
		})

		// 3. 右侧：音量滑块与退出按钮（退出后恢复歌曲播放栏）
		ui.Row(c).Grow(1).Basis(0).MinWidth(controls).Justify(ui.End).AlignItems(ui.Center).Gap(10).Children(func() {
			a.volumeSlider(c, p.text.Alpha(0.75), p.press, 72)
			if iconButton(c.Key("radio-bar-close"), iconCross, 16, p.muted, "停止电台/白噪音").Clicked() {
				a.stopRadio()
			}
		})
	})
}
