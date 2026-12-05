package app

import (
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
)

const (
	taskbarPlayerWindowTitle = "FlashMusic 任务栏播放器"
	taskbarPlayerWidthDip    = 316
	taskbarPlayerHeightDip   = 44
)

var iconTaskbarPlayer = strokeIcon(`<rect width="20" height="8" x="2" y="13" rx="2"/><path d="M6 17h4"/><path d="M14 17h4"/><path d="M5 9V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v4"/>`)

func (a *app) toggleTaskbarPlayer() {
	if a.taskbarPlayerWin != nil {
		a.closeTaskbarPlayer()
		return
	}
	a.openTaskbarPlayer()
}

func (a *app) openTaskbarPlayer() {
	if runtime.GOOS != "windows" {
		return
	}
	if a.taskbarPlayerWin != nil {
		a.taskbarPlayerWin.ShowInactive()
		syncTaskbarPlayerPosition(taskbarPlayerWindowTitle, taskbarPlayerWidthDip)
		a.redraw()
		return
	}
	openVal := true
	a.settings.TaskbarPlayerOpen = &openVal
	a.settings.save()
	x, y, w, h, ok := computeTaskbarSlotDipRect(taskbarPlayerWidthDip)
	if !ok {
		w = taskbarPlayerWidthDip
		h = taskbarPlayerHeightDip
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:         taskbarPlayerWindowTitle,
		X:             x,
		Y:             y,
		Width:         w,
		Height:        h,
		Frameless:     true,
		Transparent:   true,
		AlwaysOnTop:   true,
		SkipTaskbar:   true,
		DisableShadow: true,
		Panel:         true,
		StateKey:      "taskbar-player",
		Content:       ui.View(a.taskbarPlayerView),
	})
	a.taskbarPlayerWin = win
	syncTaskbarPlayerPosition(taskbarPlayerWindowTitle, taskbarPlayerWidthDip)
	a.startTaskbarAnchorWatch()
	win.OnClosed(func() {
		a.stopTaskbarAnchorWatch()
		a.taskbarPlayerWin = nil
		if !a.quitting {
			closedVal := false
			a.settings.TaskbarPlayerOpen = &closedVal
			a.settings.save()
		}
		a.redraw()
	})
	a.redraw()
}

func (a *app) closeTaskbarPlayer() {
	a.stopTaskbarAnchorWatch()
	w := a.taskbarPlayerWin
	a.taskbarPlayerWin = nil
	closedVal := false
	a.settings.TaskbarPlayerOpen = &closedVal
	a.settings.save()
	if w != nil {
		w.Close()
	}
	a.redraw()
}

func (a *app) startTaskbarAnchorWatch() {
	a.stopTaskbarAnchorWatch()
	stop := make(chan struct{})
	a.taskbarAnchorStop = stop
	go func() {
		ticker := time.NewTicker(300 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if a.taskbarPlayerWin == nil || a.quitting {
					return
				}
				syncTaskbarPlayerPosition(taskbarPlayerWindowTitle, taskbarPlayerWidthDip)
			}
		}
	}()
}

func (a *app) stopTaskbarAnchorWatch() {
	if a.taskbarAnchorStop != nil {
		close(a.taskbarAnchorStop)
		a.taskbarAnchorStop = nil
	}
}

func (a *app) taskbarCurrentLyricText() string {
	tr := a.pl.Current()
	if tr == nil {
		return "点击播放音乐"
	}
	lines, loaded := a.pl.Lyrics()
	if !loaded || len(lines) == 0 {
		if art := strings.TrimSpace(tr.ArtistNames()); art != "" {
			return art
		}
		return "正在播放"
	}
	pos := a.pl.Position()
	cur := lyrics.Index(lines, pos)
	if cur >= 0 && cur < len(lines) {
		if txt := strings.TrimSpace(lines[cur].Text); txt != "" {
			return txt
		}
	}
	if txt := strings.TrimSpace(lines[0].Text); txt != "" {
		return txt
	}
	return tr.ArtistNames()
}

func (a *app) taskbarPlayerView(c *ui.Context) {
	c.Root().Background(ui.Transparent)
	tr := a.pl.Current()
	if tr != nil && a.pl.Playing() {
		lines, loaded := a.pl.Lyrics()
		if loaded && len(lines) > 0 {
			pos := a.pl.Position()
			cur := lyrics.Index(lines, pos)
			if cur+1 < len(lines) {
				wait := lines[cur+1].At - pos + 30*time.Millisecond
				if wait > 0 && wait < 5*time.Second {
					c.After(wait)
				}
			}
		}
	}

	fgPrimary := ui.RGB(248, 250, 252)
	fgMuted := ui.RGBA(226, 232, 240, 0.78)
	bg := ui.RGBA(28, 32, 40, 0.88)

	bar := ui.Row(c.Key("tb-player-bar")).Fill().Radius(8).Padding(0, 8, 0, 6).
		Background(bg).Border(0.6, ui.RGBA(255, 255, 255, 0.12)).
		AlignItems(ui.Center).Gap(8)

	bar.Children(func() {
		// Left: Cover + Title/Lyric (click to focus main window)
		infoBtn := ui.ButtonBase(c.Key("tb-info")).Grow(1).Basis(0).MinWidth(0).
			AlignItems(ui.Center).Gap(7).FocusRing(false).Label("打开主窗口")
		infoBtn.Children(func() {
			if tr != nil {
				ui.Box(c).Size(28, 28).Radius(5).Clip().Shrink(0).Children(func() {
					a.cover(c, tr.Album.PicURL, 120, 28, 5)
				})
				titleLine := tr.Name
				if art := strings.TrimSpace(tr.ArtistNames()); art != "" {
					titleLine = tr.Name + " - " + art
				}
				lyricLine := a.taskbarCurrentLyricText()
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
					ui.Text(c, titleLine).FontSize(11.5).FontWeight(600).TextColor(fgPrimary).SingleLine()
					ui.Text(c, lyricLine).FontSize(10.5).TextColor(fgMuted).SingleLine()
				})
			} else {
				ui.Box(c).Size(28, 28).Radius(5).Background(ui.RGBA(255, 255, 255, 0.08)).Center().Shrink(0).Children(func() {
					ui.Icon(c, iconNote).Size(14, 14).TextColor(fgMuted)
				})
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
					ui.Text(c, "FlashMusic").FontSize(11.5).FontWeight(600).TextColor(fgPrimary).SingleLine()
					ui.Text(c, "未在播放").FontSize(10.5).TextColor(fgMuted).SingleLine()
				})
			}
		})
		if infoBtn.Clicked() {
			a.showMain()
		}

		// Right: Prev, Play/Pause, Next, Like
		ui.Row(c).AlignItems(ui.Center).Gap(2).Shrink(0).Children(func() {
			if iconButton(c.Key("tb-prev"), iconPrev, 14, fgPrimary, "上一首").Clicked() {
				a.pl.Prev()
			}
			playIcon := iconPlay
			if a.pl.Playing() {
				playIcon = iconPause
			}
			if iconButton(c.Key("tb-play"), playIcon, 16, fgPrimary, "播放 / 暂停").Clicked() {
				a.pl.TogglePlay()
			}
			if iconButton(c.Key("tb-next"), iconNext, 14, fgPrimary, "下一首").Clicked() {
				a.pl.Next()
			}
			if tr != nil {
				a.likeButton(c.Key("tb-like"), tr, 14, fgMuted)
			} else {
				ui.Icon(c, iconHeart).Size(14, 14).TextColor(fgMuted.Alpha(0.45)).Margin(0, 4, 0, 4)
			}
		})
	})
}
