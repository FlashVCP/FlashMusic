package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
)

var (
	iconLyricMinus  = strokeIcon(`<path d="M5 12h14"/>`)
	iconLyricSun    = strokeIcon(`<circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/>`)
	iconLyricMoon   = strokeIcon(`<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>`)
	iconLyricPallet = strokeIcon(`<circle cx="13.5" cy="6.5" r=".5" fill="currentColor"/><circle cx="17.5" cy="10.5" r=".5" fill="currentColor"/><circle cx="8.5" cy="7.5" r=".5" fill="currentColor"/><circle cx="6.5" cy="12.5" r=".5" fill="currentColor"/><path d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10c.926 0 1.648-.746 1.648-1.688 0-.437-.18-.835-.437-1.125-.29-.289-.438-.652-.438-1.125a1.64 1.64 0 0 1 1.668-1.668h1.996c3.051 0 5.555-2.503 5.555-5.554C21.965 6.012 17.461 2 12 2z"/>`)
	iconLyricLock   = strokeIcon(`<rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>`)
	iconLyricUnlock = strokeIcon(`<rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 9.9-1"/>`)
	iconLyricLines    = strokeIcon(`<path d="M3 6h18"/><path d="M3 12h18"/><path d="M3 18h18"/>`)
	iconDesktopLyric  = strokeIcon(`<path d="M12.5 4.2a4.5 4.5 0 0 1 3.7 2"/><path d="M12 4v8.2a2.6 2.6 0 1 1-2.6-2.6c.4 0 .8.1 1.2.3"/><path d="M16.9 6.6A7.5 7.5 0 1 1 8 5.2"/><path d="M14.8 11.4a3.2 3.2 0 1 1-5.6 1.2"/>`)
)

type lyricColorPreset struct {
	hex   string
	color ui.Color
	label string
}

var lyricColorPresets = []lyricColorPreset{
	{hex: "#FF4842", color: ui.RGB(255, 72, 66), label: "珊瑚红"},
	{hex: "#1ED760", color: ui.RGB(30, 215, 96), label: "翠绿"},
	{hex: "#F5A623", color: ui.RGB(245, 166, 35), label: "琥珀金"},
	{hex: "#38BDF8", color: ui.RGB(56, 189, 248), label: "晴空蓝"},
	{hex: "#A78BFA", color: ui.RGB(167, 139, 250), label: "星云紫"},
}

func (a *app) desktopLyricHighlightColor() ui.Color {
	for _, p := range lyricColorPresets {
		if strings.EqualFold(p.hex, a.settings.DesktopLyricColor) {
			return p.color
		}
	}
	return ui.RGB(255, 72, 66)
}

func (a *app) desktopLyricSize() float32 {
	if a.settings.DesktopLyricFontSize < 18 {
		return 26
	}
	if a.settings.DesktopLyricFontSize > 42 {
		return 42
	}
	return a.settings.DesktopLyricFontSize
}

func (a *app) desktopLyricLineCount() int {
	switch a.settings.DesktopLyricLines {
	case 1, 2, 3:
		return a.settings.DesktopLyricLines
	default:
		return 3
	}
}

func (a *app) toggleDesktopLyric() {
	if a.desktopLyricWin != nil {
		a.closeDesktopLyric()
		return
	}
	a.openDesktopLyric()
}

func (a *app) openDesktopLyric() {
	if a.desktopLyricWin != nil {
		a.desktopLyricWin.Show()
		a.redraw()
		return
	}
	a.settings.DesktopLyricOpen = true
	a.settings.save()
	a.desktopLyricPaletteOpen = false
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:         "FlashMusic 桌面歌词",
		Width:         780,
		Height:        196,
		MinWidth:      420,
		MinHeight:     120,
		Frameless:     true,
		Transparent:   true,
		AlwaysOnTop:   true,
		SkipTaskbar:   true,
		DisableShadow: true,
		Panel:         true,
		StateKey:      "desktop-lyric",
		Content:       ui.View(a.desktopLyricView),
	})
	a.desktopLyricWin = win
	if a.settings.DesktopLyricLock {
		win.SetIgnoreMouseEvents(true)
		a.startDesktopLyricLockWatch()
	}
	win.OnClosed(func() {
		a.stopDesktopLyricLockWatch()
		a.desktopLyricWin = nil
		a.desktopLyricPaletteOpen = false
		a.desktopLyricLockHover = false
		if !a.quitting {
			a.settings.DesktopLyricOpen = false
			a.settings.save()
		}
		a.redraw()
	})
	a.redraw()
}

func (a *app) closeDesktopLyric() {
	a.stopDesktopLyricLockWatch()
	w := a.desktopLyricWin
	a.desktopLyricWin = nil
	a.desktopLyricPaletteOpen = false
	a.desktopLyricLockHover = false
	a.settings.DesktopLyricOpen = false
	a.settings.save()
	if w != nil {
		w.Close()
	}
	a.redraw()
}

func (a *app) setDesktopLyricLock(locked bool) {
	a.settings.DesktopLyricLock = locked
	a.settings.save()
	a.desktopLyricLockHover = false
	if locked {
		a.desktopLyricPaletteOpen = false
		a.startDesktopLyricLockWatch()
	} else {
		a.stopDesktopLyricLockWatch()
	}
	if a.desktopLyricWin != nil {
		a.desktopLyricWin.SetIgnoreMouseEvents(locked)
		a.desktopLyricWin.Invalidate()
	}
	a.redraw()
}

func (a *app) startDesktopLyricLockWatch() {
	a.stopDesktopLyricLockWatch()
	stop := make(chan struct{})
	a.desktopLyricLockStop = stop
	go func() {
		ticker := time.NewTicker(70 * time.Millisecond)
		defer ticker.Stop()
		lastInside := false
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				inside := cursorOverDesktopLyric("FlashMusic 桌面歌词")
				if inside != lastInside {
					lastInside = inside
					a.post(func() {
						if a.desktopLyricWin == nil || !a.settings.DesktopLyricLock {
							return
						}
						a.desktopLyricLockHover = inside
						// Temporarily allow clicks when hovering in locked mode so user can click Unlock
						a.desktopLyricWin.SetIgnoreMouseEvents(!inside)
						a.desktopLyricWin.Invalidate()
					})
				}
			}
		}
	}()
}

func (a *app) stopDesktopLyricLockWatch() {
	if a.desktopLyricLockStop != nil {
		close(a.desktopLyricLockStop)
		a.desktopLyricLockStop = nil
	}
}

func (a *app) desktopLyricView(c *ui.Context) {
	c.Root().Background(ui.Transparent)
	light := a.settings.DesktopLyricTheme == "light"
	locked := a.settings.DesktopLyricLock

	root := ui.Box(c.Key("desktop-lyric-root")).Fill().Padding(6, 10, 6, 10)
	hovered := !locked && (root.Hovered() || a.desktopLyricPaletteOpen)

	root.Children(func() {
		panel := ui.Column(c.Key("desktop-lyric-panel")).Fill().Radius(14).Padding(10, 16, 12, 16).
			AlignItems(ui.Stretch).Justify(ui.SpaceBetween)
		if !locked {
			panel.DragWindow()
		}
		if hovered {
			if light {
				panel.Background(ui.RGBA(255, 255, 255, 0.94)).Border(1, ui.RGBA(0, 0, 0, 0.10)).
					Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.14))
			} else {
				panel.Background(ui.RGBA(20, 22, 28, 0.88)).Border(1, ui.RGBA(255, 255, 255, 0.16)).
					Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.38))
			}
		}

		panel.Children(func() {
			// 1. Top Control Bar (visible only on hover when unlocked; or floating unlock pill when locked & hovered)
			ctlColor := ui.RGB(255, 255, 255)
			ctlMuted := ui.RGBA(255, 255, 255, 0.84)
			if light {
				ctlColor = ui.RGB(24, 24, 28)
				ctlMuted = ui.RGBA(40, 44, 52, 0.85)
			}

			if locked && a.desktopLyricLockHover {
				ui.Row(c.Key("dl-locked-bar")).Height(28).Shrink(0).Center().Children(func() {
					unlockBtn := ui.ButtonBase(c.Key("dl-unlock-pill")).Height(26).PaddingX(12).Radius(13).
						Background(ui.RGBA(20, 22, 26, 0.78)).Border(1, ui.RGBA(255, 255, 255, 0.2)).
						AlignItems(ui.Center).Gap(6).FocusRing(false).Label("解锁桌面歌词")
					unlockBtn.Children(func() {
						ui.Icon(c, iconLyricLock).Size(13, 13).TextColor(ui.RGB(255, 255, 255))
						ui.Text(c, "已锁定 · 点击解锁").FontSize(12).FontWeight(600).TextColor(ui.RGB(255, 255, 255))
					})
					if unlockBtn.Clicked() {
						a.setDesktopLyricLock(false)
					}
				})
			}

			if !(locked && a.desktopLyricLockHover) {
				ctlRow := ui.Row(c.Key("dl-controls")).Height(28).Shrink(0).AlignItems(ui.Center).Justify(ui.SpaceBetween)
				if !hovered {
					ctlRow.Invisible()
				}
				ctlRow.Children(func() {
				// Left: Font size -/+ and current track title
				ui.Row(c).AlignItems(ui.Center).Gap(6).Grow(1).Basis(0).MinWidth(0).Children(func() {
					if iconButton(c.Key("dl-font-dec"), iconLyricMinus, 15, ctlColor, "减小字号").Clicked() {
						sz := a.desktopLyricSize() - 2
						if sz < 18 {
							sz = 18
						}
						a.settings.DesktopLyricFontSize = sz
						a.settings.save()
					}
					if iconButton(c.Key("dl-font-inc"), iconPlus, 15, ctlColor, "增大字号").Clicked() {
						sz := a.desktopLyricSize() + 2
						if sz > 42 {
							sz = 42
						}
						a.settings.DesktopLyricFontSize = sz
						a.settings.save()
					}
					title := "FlashMusic"
					if tr := a.pl.Current(); tr != nil && tr.Name != "" {
						title = tr.Name
					}
					ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(ctlMuted).SingleLine().Shrink(1).MinWidth(0)
				})

				// Center: Transport controls
				ui.Row(c).AlignItems(ui.Center).Gap(10).Shrink(0).Children(func() {
					if iconButton(c.Key("dl-prev"), iconPrev, 16, ctlColor, "上一首").Clicked() {
						a.pl.Prev()
					}
					playIcon := iconPlay
					if a.pl.Playing() {
						playIcon = iconPause
					}
					if iconButton(c.Key("dl-play"), playIcon, 18, ctlColor, "播放 / 暂停").Clicked() {
						a.pl.TogglePlay()
					}
					if iconButton(c.Key("dl-next"), iconNext, 16, ctlColor, "下一首").Clicked() {
						a.pl.Next()
					}
				})

				// Right: Theme, palette, line mode, lock, close
				ui.Row(c).AlignItems(ui.Center).Gap(6).Grow(1).Basis(0).Justify(ui.End).Children(func() {
					themeIcon := iconLyricMoon
					if light {
						themeIcon = iconLyricSun
					}
					if iconButton(c.Key("dl-theme"), themeIcon, 15, ctlColor, "切换浅色/深色控制栏").Clicked() {
						if light {
							a.settings.DesktopLyricTheme = "dark"
						} else {
							a.settings.DesktopLyricTheme = "light"
						}
						a.settings.save()
					}
					palColor := ctlColor
					if a.desktopLyricPaletteOpen {
						palColor = a.desktopLyricHighlightColor()
					}
					if iconButton(c.Key("dl-palette"), iconLyricPallet, 15, palColor, "选择高亮色").Clicked() {
						a.desktopLyricPaletteOpen = !a.desktopLyricPaletteOpen
					}
					if iconButton(c.Key("dl-lines"), iconLyricLines, 15, ctlColor, "切换行数 (1/2/3 行)").Clicked() {
						next := a.desktopLyricLineCount()%3 + 1
						a.settings.DesktopLyricLines = next
						a.settings.save()
					}
					if iconButton(c.Key("dl-lock"), iconLyricUnlock, 15, ctlColor, "锁定歌词 (鼠标穿透)").Clicked() {
						a.setDesktopLyricLock(true)
					}
					if iconButton(c.Key("dl-close"), iconX, 16, ctlColor, "关闭桌面歌词").Clicked() {
						a.closeDesktopLyric()
					}
				})
			})
			}

			// Optional Palette Swatch Strip
			if hovered && a.desktopLyricPaletteOpen {
				ui.Row(c.Key("dl-palette-strip")).AlignItems(ui.Center).Justify(ui.End).Gap(8).Margin(4, 0, 2, 0).Children(func() {
					ui.Text(c, "歌词高亮色:").FontSize(11.5).TextColor(ctlMuted)
					for _, preset := range lyricColorPresets {
						active := strings.EqualFold(preset.hex, a.settings.DesktopLyricColor)
						sw := ui.ButtonBase(c.Key("dl-swatch-"+preset.hex)).Size(18, 18).Radius(9).Background(preset.color).FocusRing(false).Label(preset.label)
						if active {
							sw.Border(2, ui.RGB(255, 255, 255))
						}
						if sw.Clicked() {
							a.settings.DesktopLyricColor = preset.hex
							a.desktopLyricPaletteOpen = false
							a.settings.save()
						}
					}
				})
			}

			// 2. Centered Lyric Lines (1/2/3 lines with karaoke highlight & dark outline)
			ui.Column(c.Key("dl-lyrics-area")).Grow(1).MinHeight(0).Center().Gap(4).Children(func() {
				a.renderDesktopLyricLines(c)
			})
		})
	})
}

func (a *app) renderDesktopLyricLines(c *ui.Context) {
	tr := a.pl.Current()
	fontSize := a.desktopLyricSize()
	hiColor := a.desktopLyricHighlightColor()
	baseWhite := ui.RGB(255, 255, 255)
	dimWhite := ui.RGBA(245, 245, 248, 0.88)

	if tr == nil {
		outlinedLyricText(c, "dl-idle", "FlashMusic 桌面歌词", fontSize, 700, dimWhite)
		return
	}

	lines, loaded := a.pl.Lyrics()
	if !loaded {
		outlinedLyricText(c, "dl-loading", tr.Name+" - 加载歌词中…", fontSize*0.82, 600, dimWhite)
		return
	}
	if len(lines) == 0 {
		outlinedLyricText(c, "dl-pure", tr.Name+" · 纯音乐，请欣赏", fontSize*0.84, 600, dimWhite)
		return
	}

	pos := a.pl.Position()
	cur := lyrics.Index(lines, pos)
	if a.pl.Playing() && cur+1 < len(lines) {
		c.After(lines[cur+1].At - pos + 20*time.Millisecond)
	}

	lineMode := a.desktopLyricLineCount()
	prevIdx := cur - 1
	nextIdx := cur + 1

	// Line 1 (Previous line in 3-line mode)
	if lineMode == 3 && prevIdx >= 0 && prevIdx < len(lines) {
		outlinedLyricText(c, "dl-prev-line", lines[prevIdx].Text, fontSize*0.84, 700, dimWhite)
	}

	// Current active line (with word-by-word karaoke coloring)
	if cur >= 0 && cur < len(lines) {
		curLine := lines[cur]
		a.renderDesktopActiveLine(c, curLine, pos, fontSize, hiColor, baseWhite)
		if a.pl.Playing() && len(curLine.Words) > 0 {
			c.After(40 * time.Millisecond)
		}
	} else if len(lines) > 0 {
		outlinedLyricText(c, "dl-wait", lines[0].Text, fontSize*0.92, 700, dimWhite)
	}

	// Next line (in 2-line and 3-line mode)
	if lineMode >= 2 && nextIdx >= 0 && nextIdx < len(lines) {
		outlinedLyricText(c, "dl-next-line", lines[nextIdx].Text, fontSize*0.84, 700, dimWhite)
	}
}

func (a *app) renderDesktopActiveLine(c *ui.Context, l lyrics.Line, pos time.Duration, size float32, hiColor, unlitColor ui.Color) {
	shadowColor := ui.RGBA(0, 0, 0, 0.85)
	ui.Box(c.Key("dl-active-wrap")).FillWidth().Center().Children(func() {
		if len(l.Words) > 0 {
			// Pixel-identical shadow layer strictly aligned via Fill().Center()
			ui.Box(c.Key("dl-active-shadow")).Absolute().Fill().Center().Translate(0, 1.5).Children(func() {
				ui.RichText(c.Key("dl-active-words-shadow")).FontSize(size).FontWeight(800).SingleLine().Children(func() {
					for wi, wd := range l.Words {
						ui.Text(c.Key(wi), wd.Text).TextColor(shadowColor)
					}
				})
			})
			ui.RichText(c.Key("dl-active-words")).FontSize(size).FontWeight(800).SingleLine().Children(func() {
				for wi, wd := range l.Words {
					dur := max(0.04, (wd.End - wd.Start).Seconds())
					p := clamp01(float32((pos - wd.Start).Seconds() / dur))
					col := unlitColor
					if p >= 0.55 {
						col = hiColor
					} else if p > 0.05 {
						col = lerpLyricColor(unlitColor, hiColor, p/0.55)
					}
					ui.Text(c.Key(wi), wd.Text).TextColor(col)
				}
			})
		} else {
			ui.Box(c.Key("dl-active-solid-shadow")).Absolute().Fill().Center().Translate(0, 1.5).Children(func() {
				ui.Text(c, l.Text).FontSize(size).FontWeight(800).TextColor(shadowColor).SingleLine()
			})
			ui.Text(c.Key("dl-active-solid"), l.Text).FontSize(size).FontWeight(800).TextColor(hiColor).SingleLine()
		}
	})
}

func outlinedLyricText(c *ui.Context, keyName string, txt string, size float32, weight int, color ui.Color) {
	shadow := ui.RGBA(0, 0, 0, 0.82)
	ui.Box(c.Key(keyName)).FillWidth().Center().Children(func() {
		ui.Box(c.Key("shadow")).Absolute().Fill().Center().Translate(0, 1.5).Children(func() {
			ui.Text(c, txt).FontSize(size).FontWeight(weight).TextColor(shadow).SingleLine()
		})
		ui.Text(c, txt).FontSize(size).FontWeight(weight).TextColor(color).SingleLine()
	})
}

func lerpLyricColor(a, b ui.Color, t float32) ui.Color {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return ui.Color{
		R: uint8(float32(a.R) + (float32(b.R)-float32(a.R))*t),
		G: uint8(float32(a.G) + (float32(b.G)-float32(a.G))*t),
		B: uint8(float32(a.B) + (float32(b.B)-float32(a.B))*t),
		A: uint8(float32(a.A) + (float32(b.A)-float32(a.A))*t),
	}
}
