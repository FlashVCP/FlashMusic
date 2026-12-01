package app

import (
	"github.com/egoist/mygo/ui"
)

// playlistDrawer renders the floating right-side current playback queue drawer
// inspired by AlgerMusicPlayer's PlayingListDrawer.
func (a *app) playlistDrawer(c *ui.Context) {
	if !a.playlistDrawerOpen {
		return
	}
	p := a.pal
	pl := a.pl
	queue := pl.Queue()
	cur := pl.Current()

	// Transparent full-window click-away overlay
	overlay := ui.ButtonBase(c.Key("pl-drawer-overlay")).Absolute().Fill().FocusRing(false).Label("关闭播放列表")
	if overlay.Clicked() {
		a.playlistDrawerOpen = false
		return
	}

	_, bottom := a.insets(c)
	// Floating right drawer panel positioned above player bar
	panel := ui.Column(c.Key("pl-drawer-panel")).Absolute().Top(14).Right(14).Bottom(bottom+14).Width(392).
		Radius(16).Background(p.card).Border(1, p.hairline.Alpha(0.6)).
		Shadow(0, 12, 36, 0, ui.RGBA(0, 0, 0, 0.22)).
		AlignItems(ui.Stretch).Clip()

	panel.Children(func() {
		// 1. Header bar
		ui.Row(c.Key("pl-drawer-header")).Shrink(0).Padding(16, 18, 12, 18).
			AlignItems(ui.Center).Justify(ui.SpaceBetween).Border(0, p.hairline).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "播放列表").FontSize(17).FontWeight(800).TextColor(p.text)
				ui.Box(c).Size(6, 6).Radius(3).Background(p.accent)
				if len(queue) > 0 {
					ui.Textf(c, "%d", len(queue)).FontSize(12).FontWeight(600).TextColor(p.muted)
				}
			})
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				if len(queue) > 0 {
					if iconButton(c.Key("pl-drawer-clear"), iconTrash, 16, p.muted, "清空播放列表").Clicked() {
						pl.ClearQueue()
						a.playlistDrawerOpen = false
					}
				}
				if iconButton(c.Key("pl-drawer-close"), iconX, 17, p.muted, "关闭").Clicked() {
					a.playlistDrawerOpen = false
				}
			})
		})

		// Subtle divider
		ui.Box(c).Height(1).FillWidth().Shrink(0).Background(p.hairline.Alpha(0.5))

		// 2. Scrollable queue list
		if len(queue) == 0 {
			ui.Column(c.Key("pl-drawer-empty")).Grow(1).Center().Gap(10).Children(func() {
				ui.Icon(c, iconNote).Size(36, 36).TextColor(p.faint)
				ui.Text(c, "播放列表为空").FontSize(13.5).FontWeight(600).TextColor(p.muted)
			})
			return
		}

		ui.Scroll(c.Key("pl-drawer-scroll")).TrackScroll(&a.playlistDrawerScroll).Grow(1).FillWidth().MinHeight(0).
			Padding(8, 10, 12, 10).Clip().AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Stretch).Gap(4).Children(func() {
				for i := range queue {
					tr := &queue[i]
					isCur := cur != nil && tr.ID == cur.ID
					rowBtn := ui.ButtonBase(c.Key(i)).FillWidth().Padding(8, 10).Radius(12).
						AlignItems(ui.Center).Gap(10).FocusRing(false).Label(tr.Name)
					if isCur {
						rowBtn.Background(p.accent.Alpha(0.08))
					} else if rowBtn.Hovered() {
						rowBtn.Background(p.hover)
					}

					rowBtn.Children(func() {
						// Cover 40x40
						ui.Box(c).Size(40, 40).Radius(8).Shrink(0).Clip().Children(func() {
							a.coverFill(c, tr.Album.PicURL, 100, 8)
						})

						// Title & Artist
						ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
							titleColor := p.text
							if isCur {
								titleColor = p.accent
							}
							ui.Text(c, tr.Name).FontSize(13.5).FontWeight(600).TextColor(titleColor).SingleLine()
							artistStr := trackArtistNames(tr)
							if artistStr == "" {
								artistStr = "未知歌手"
							}
							ui.Text(c, artistStr).FontSize(11.5).TextColor(p.muted).SingleLine()
						})

						// Pill action group: [ Heart | Play/Pause ]
						ui.Row(c).AlignItems(ui.Center).Gap(4).Padding(3, 5).Radius(16).
							Background(p.hover).Shrink(0).Children(func() {
							a.likeButton(c.Key("like"), tr, 14, p.muted)
							playBtn := ui.ButtonBase(c.Key("play")).Size(26, 26).Radius(13).Center().FocusRing(false)
							if isCur && pl.Playing() {
								playBtn.Background(p.accent).Label("暂停")
								playBtn.Children(func() {
									ui.Icon(c, iconPause).Size(12, 12).TextColor(p.onAccent)
								})
							} else {
								playBtn.Label("播放")
								playBtn.Children(func() {
									ui.Icon(c, iconPlay).Size(12, 12).TextColor(p.text)
								})
							}
							if playBtn.Clicked() {
								if isCur {
									pl.TogglePlay()
								} else {
									pl.Jump(i)
								}
							}
						})

						// Delete item button
						delBtn := iconButton(c.Key("del"), iconTrash, 14, p.faint, "从播放列表移除")
						if delBtn.Clicked() {
							pl.RemoveAt(i)
						}
					})

					if rowBtn.Clicked() {
						if isCur {
							pl.TogglePlay()
						} else {
							pl.Jump(i)
						}
					}
				}
			})
		})
	})
}
