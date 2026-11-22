package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
)

// historyPage renders the unified "Recent Plays & Reads" asset dashboard.
func (a *app) historyPage(c *ui.Context) {
	top, bottom := a.insets(c)
	p := a.pal

	ui.Scroll(c.Key("history-page")).TrackScroll(&a.pageScroll).Grow(1).Padding(top+pageGap, pagePad, bottom+48, pagePad).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		// 1. Header with Tab Switcher (最近播放音乐 vs 最近阅读听书)
		ui.Row(c.Key("hist-header")).AlignItems(ui.Center).Gap(14).Margin(0, 0, 16, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Icon(c, iconClock).Size(22, 22).TextColor(p.accent)
				ui.Text(c, "最近播放 / 最近阅读").FontSize(20).FontWeight(700).TextColor(p.text)
			})

			ui.Box(c).Padding(3, 8, 3, 8).Radius(6).Background(p.accent.Alpha(0.12)).
				Border(1, p.accent.Alpha(0.25)).Children(func() {
				ui.Text(c, "🕒 云端与本地全量资产实时同步").FontSize(11).FontWeight(600).TextColor(p.accent)
			})

			ui.Spacer(c)

			// 清空历史按钮
			clearBtn := pillButton(c.Key("hist-clear"), iconTrash, "清空资产历史", p.hover, p.muted)
			if clearBtn.Clicked() {
				if a.historyTab == 0 {
					a.recentPlayHistory = nil
				} else {
					a.recentReadingHistory = nil
				}
			}
		})

		// 2. Segmented Tabs
		ui.Row(c.Key("hist-tabs")).AlignItems(ui.Center).Gap(8).Margin(0, 0, 18, 0).Children(func() {
			btnMusic := pillButton(c.Key("tab-music-hist"), iconNote, fmt.Sprintf("最近听歌 (%d)", len(a.recentPlayHistory)), p.hover, p.text)
			if a.historyTab == 0 {
				btnMusic.Background(p.accent).TextColor(p.onAccent).Border(1, p.accent)
			} else {
				btnMusic.Background(p.card).TextColor(p.muted).Border(1, p.hairline)
			}
			if btnMusic.Clicked() {
				a.historyTab = 0
			}

			btnRead := pillButton(c.Key("tab-read-hist"), iconBookOpen, fmt.Sprintf("阅读与听书 (%d)", len(a.recentReadingHistory)), p.hover, p.text)
			if a.historyTab == 1 {
				btnRead.Background(p.accent).TextColor(p.onAccent).Border(1, p.accent)
			} else {
				btnRead.Background(p.card).TextColor(p.muted).Border(1, p.hairline)
			}
			if btnRead.Clicked() {
				a.historyTab = 1
			}

			if a.historyTab == 0 && len(a.recentPlayHistory) > 0 {
				ui.Spacer(c)
				playAllBtn := pillButton(c.Key("play-all-hist"), iconPlay, "播放全部", p.accent, p.onAccent)
				if playAllBtn.Clicked() {
					a.pl.PlayQueue(a.recentPlayHistory, 0)
				}
			}
		})

		// 3. Tab Content
		if a.historyTab == 0 {
			a.renderMusicHistory(c)
		} else {
			a.renderReadingHistory(c)
		}
	})
}

// renderMusicHistory renders the played songs list.
func (a *app) renderMusicHistory(c *ui.Context) {
	p := a.pal

	if len(a.recentPlayHistory) == 0 {
		ui.Column(c.Key("empty-music-hist")).Fill().Center().Padding(60, 0, 60, 0).Gap(12).Children(func() {
			ui.Icon(c, iconClock).Size(36, 36).TextColor(p.muted)
			ui.Text(c, "暂无最近播放的音乐，快去【音乐大馆】或【沉浸刷歌】发现好歌吧！").FontSize(14).TextColor(p.muted)
		})
		return
	}

	ui.Column(c.Key("music-hist-list")).Gap(4).Children(func() {
		for i, track := range a.recentPlayHistory {
			idx := i
			tr := track
			row := ui.ButtonBase(c.Key(fmt.Sprintf("tr-%d-%d", tr.ID, idx))).Height(46).PaddingX(12).Radius(8).
				AlignItems(ui.Center).Justify(ui.Start).FocusRing(false)

			bg := ui.Transparent
			if row.Hovered() {
				bg = p.hover
			}
			row.Background(bg)

			row.Children(func() {
				// 序号
				ui.Textf(c, "%02d", idx+1).FontSize(12).FontWeight(600).
					TextColor(p.faint).Width(28)

				// 封面小缩略图
				ui.Box(c).Size(32, 32).Radius(4).Background(p.cardShade).Children(func() {
					art := a.art.get(netease.Sized(tr.Album.PicURL, 100), true)
					if art != nil && art.bmp != nil {
						artImage(c, art.bmp, 4, 1)
					}
				})

				// 歌曲名与歌手
				ui.Column(c).Padding(0, 0, 0, 10).Grow(1).Gap(2).Children(func() {
					ui.Text(c, tr.Name).FontSize(13).FontWeight(600).TextColor(p.text).SingleLine()
					a.artistLinks(c, &tr, p.muted, p.text).FontSize(11.5).SingleLine()
				})

				// 专线专属徽章标识
				ui.Box(c).Padding(2, 6, 2, 6).Radius(4).Background(ui.RGB(230, 160, 20).Alpha(0.15)).Children(func() {
					ui.Text(c, "⚡ 专线母带").FontSize(10).FontWeight(600).TextColor(ui.RGB(245, 180, 30))
				})

				// 专辑名
				if tr.Album.Name != "" {
					ui.Text(c, tr.Album.Name).FontSize(12).TextColor(p.faint).
						Width(180).SingleLine().Margin(0, 0, 0, 16)
				}
			})

			if row.Clicked() {
				a.pl.PlayQueue(a.recentPlayHistory, idx)
			}
		}
	})
}

// renderReadingHistory renders recent audiobooks and novels.
func (a *app) renderReadingHistory(c *ui.Context) {
	p := a.pal

	if len(a.recentReadingHistory) == 0 {
		ui.Column(c.Key("empty-read-hist")).Fill().Center().Padding(60, 0, 60, 0).Gap(12).Children(func() {
			ui.Icon(c, iconBookOpen).Size(36, 36).TextColor(p.muted)
			ui.Text(c, "暂无阅读或听书历史，前往【智能听书】或【随心小说】开启品读！").FontSize(14).TextColor(p.muted)
		})
		return
	}

	cols := max(2, a.columns(c, 260))
	ui.Grid(c.Key("read-hist-grid")).Columns(cols).GapX(18).GapY(24).Children(func() {
		for _, item := range a.recentReadingHistory {
			book := item
			a.audiobookCard(c, book)
		}
	})
}
