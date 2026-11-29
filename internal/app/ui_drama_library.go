package app

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/vcp"
)

func (a *app) dramaFollowButton(c *ui.Context, drama *vcp.DramaItem) {
	p := a.pal
	scope := currentDramaScope()
	record := a.dramaLibrary.lookup(scope, drama.ID)
	label, bg, fg := "加入追剧", p.hover, p.text
	if record != nil && !record.FollowedAt.IsZero() {
		label, bg, fg = "取消追剧", p.accent.Alpha(0.14), p.accent
	}
	// A record only renders once in the current view.
	if pillButton(c.Key(fmt.Sprintf("follow-drama-%d", drama.ID)), nil, label, bg, fg).Label(label).Clicked() {
		a.dramaLibrary.toggleFollow(scope, drama, time.Now())
		a.flushDramaLibrary()
		a.redraw()
	}
}

func (a *app) dramasHistory(c *ui.Context) {
	p := a.pal
	scope := currentDramaScope()
	following := a.dramaFollowingView
	records := make([]*dramaLibraryRecord, 0, len(a.dramaLibrary.records))
	for key, record := range a.dramaLibrary.records {
		if record != nil && strings.HasPrefix(key, scope+"|") &&
			(following && !record.FollowedAt.IsZero() || !following && !record.WatchedAt.IsZero()) {
			records = append(records, record)
		}
	}
	sort.Slice(records, func(i, j int) bool {
		if following {
			return records[i].FollowedAt.After(records[j].FollowedAt)
		}
		return records[i].WatchedAt.After(records[j].WatchedAt)
	})
	ui.Column(c.Key("theater-library")).Gap(14).Children(func() {
		ui.Row(c.Key("theater-library-tabs")).Gap(8).Children(func() {
			for _, tab := range []struct {
				label     string
				following bool
			}{{"我在追", true}, {"观看记录", false}} {
				bg, fg := p.card, p.text
				if tab.following == following {
					bg, fg = p.accent, p.onAccent
				}
				if pillButton(c.Key(tab.label), nil, tab.label, bg, fg).Label(tab.label).Clicked() {
					a.dramaFollowingView = tab.following
					a.redraw()
				}
			}
		})
		if len(records) == 0 {
			message := "暂无观看记录"
			if following {
				message = "还没有加入追剧的剧目"
			}
			ui.Text(c, message).Padding(12).FontSize(14).TextColor(p.muted)
			return
		}
		now := time.Now()
		group := ""
		for _, record := range records {
			if !following {
				nextGroup := dramaHistoryGroup(record.WatchedAt, now)
				if group != nextGroup {
					group = nextGroup
					ui.Text(c, group).FontSize(14).FontWeight(700).TextColor(p.text)
				}
			}
			a.dramaLibraryRow(c, scope, record, following)
		}
	})
}

func dramaHistoryGroup(watched, now time.Time) string {
	day := watched.In(now.Location()).Format(time.DateOnly)
	switch day {
	case now.Format(time.DateOnly):
		return "今天"
	case now.AddDate(0, 0, -1).Format(time.DateOnly):
		return "昨天"
	default:
		return "更早"
	}
}

func (a *app) dramaLibraryRow(c *ui.Context, scope string, record *dramaLibraryRecord, following bool) {
	p := a.pal
	drama := record.Drama
	ui.Row(c.Key(fmt.Sprintf("theater-record-%d", drama.ID))).AlignItems(ui.Center).Gap(12).
		Padding(8, 12, 8, 12).Radius(10).Background(p.card).Children(func() {
		coverURL := resolveDramaCoverURL(&drama)
		a.coverPoster(c, coverURL, 42, 58, 5)
		ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
			ui.Text(c, drama.Title).FontSize(14).FontWeight(700).TextColor(p.text).MaxLines(1)
			if !record.WatchedAt.IsZero() {
				minute, second := int(record.Second)/60, int(record.Second)%60
				progress := fmt.Sprintf("第 %d 集 · %02d:%02d", record.EpisodeIndex+1, minute, second)
				if record.Completed {
					progress = fmt.Sprintf("第 %d 集已看完", record.EpisodeIndex+1)
				}
				ui.Text(c, progress).FontSize(12).TextColor(p.muted)
			}
		})
		playLabel := "播放"
		if !record.WatchedAt.IsZero() {
			playLabel = "继续观看"
		}
		if pillButton(c.Key("play-record"), iconPlay, playLabel, p.accent, p.onAccent).Label(playLabel + " " + drama.Title).Clicked() {
			a.openDrama(&drama)
		}
		if following {
			a.dramaFollowButton(c, &drama)
		} else if pillButton(c.Key("remove-record"), iconTrash, "删除记录", p.hover, p.muted).Label("删除记录 " + drama.Title).Clicked() {
			a.dramaLibrary.removeHistory(scope, drama.ID)
			a.flushDramaLibrary()
			a.redraw()
		}
	})
}

func (a *app) renderDramaContinueWatchingBar(c *ui.Context) {
	if a.dramaLibrary.records == nil && a.dramaLibrary.path == "" {
		a.dramaLibrary = loadDramaLibrary(dramaLibraryPath())
	}
	scope := currentDramaScope()
	records := make([]*dramaLibraryRecord, 0, len(a.dramaLibrary.records))
	for key, record := range a.dramaLibrary.records {
		if record != nil && strings.HasPrefix(key, scope+"|") && !record.WatchedAt.IsZero() {
			records = append(records, record)
		}
	}
	if len(records) == 0 {
		return
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].WatchedAt.After(records[j].WatchedAt)
	})
	if len(records) > 5 {
		records = records[:5]
	}
	p := a.pal
	ui.Column(c.Key("drama-continue-bar")).FillWidth().Gap(8).Margin(0, 0, 12, 0).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Icon(c, iconPlay).Size(15, 15).TextColor(p.accent)
			ui.Text(c, "继续观看").FontSize(14).FontWeight(700).TextColor(p.text)
			ui.Text(c, "跨端云同步").FontSize(11).TextColor(p.faint)
		})
		ui.Row(c.Key("drama-continue-cards")).Gap(12).Wrap().Children(func() {
			for _, rec := range records {
				record := rec
				drama := record.Drama
				card := ui.ButtonBase(c.Key(fmt.Sprintf("drama-resume-%d", drama.ID))).Width(220).Padding(8, 10, 8, 10).
					Radius(10).Background(p.card).Border(1, p.hairline).AlignItems(ui.Center).Gap(10).FocusRing(false)
				if card.Hovered() {
					card.Background(p.hover)
				}
				card.Children(func() {
					ui.Box(c).Width(42).Height(56).Radius(6).Background(p.cardShade).Clip().Children(func() {
						if coverURL := resolveDramaCoverURL(&drama); coverURL != "" {
							a.coverPosterFill(c, coverURL, 6)
						}
					})
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
						ui.Text(c, drama.Title).FontSize(12.5).FontWeight(650).TextColor(p.text).MaxLines(1)
						min, sec := int(record.Second)/60, int(record.Second)%60
						progress := fmt.Sprintf("看到第 %d 集 · %02d:%02d", record.EpisodeIndex+1, min, sec)
						if record.Completed {
							progress = fmt.Sprintf("第 %d 集已看完", record.EpisodeIndex+1)
						}
						ui.Text(c, progress).FontSize(11.5).TextColor(p.accent).MaxLines(1)
					})
				})
				if card.Clicked() {
					a.openDrama(&drama)
				}
			}
		})
	})
}
