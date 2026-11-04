package app

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"strings"
)

var stationBackground = ui.Hex("#10131d")
var stationCard = ui.Hex("#171b28")
var stationGreen = ui.Hex("#059669")
var stationText = ui.Hex("#f3f4f6")
var stationMuted = ui.Hex("#9ca3af")

// Station is native and metadata-only, never the old embedded player.
func (a *app) stationCatalogPage(c *ui.Context) {
	a.ensureStationCatalog()
	vm := a.stationCatalog
	top, bottom := a.insets(c)
	ui.Scroll(c.Key("station-catalog-scroll")).TrackScroll(&a.pageScroll).Grow(1).Background(stationBackground).Padding(top+pageGap, pagePad-8, bottom+32, pagePad-8).Children(func() {
		ui.Column(c.Key("station-catalog")).Gap(14).Children(func() {
			ui.Text(c, "微短剧场").FontSize(24).FontWeight(700).TextColor(stationText)
			ui.Text(c, "发现好故事 · 播放尚未授权").FontSize(13).TextColor(stationMuted)
			ui.Row(c.Key("station-search-row")).Gap(10).AlignItems(ui.Center).Children(func() {
				input := ui.TextInputBase(c.Key("station-search"), &vm.searchDraft).Placeholder("搜索全目录剧名与简介").Label("Station 搜索").Grow(1).FontSize(14).TextColor(stationText).Background(stationCard).Radius(12).Padding(10, 14)
				submit := pillButton(c.Key("station-search-submit"), nil, "搜索", stationGreen, stationText).Label("Station 搜索提交")
				if input.Submitted() || submit.Clicked() {
					vm.search = strings.TrimSpace(vm.searchDraft)
					a.loadStationCatalog(1)
				}
			})
			a.stationFilterRow(c, "分类", vm.facets.Categories, vm.category, func(value string) { vm.category = value; a.loadStationCatalog(1) })
			a.stationFilterRow(c, "标签", vm.facets.Tags, vm.tag, func(value string) { vm.tag = value; a.loadStationCatalog(1) })
			ui.Row(c.Key("station-sorts")).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "排序").FontSize(12).TextColor(stationMuted)
				for _, sort := range []struct{ id, label string }{{"recent", "最近收录"}, {"featured", "运营精选榜"}, {"title", "剧名排序"}} {
					bg := stationCard
					if vm.sort == sort.id {
						bg = stationGreen
					}
					if pillButton(c.Key("station-sort-"+sort.id), nil, sort.label, bg, stationText).Label("Station 排序 " + sort.id).Clicked() {
						vm.sort = sort.id
						a.loadStationCatalog(1)
					}
				}
			})
			if vm.facetsLoading {
				ui.Text(c, "分类与标签加载中…").FontSize(12).TextColor(stationMuted)
			}
			if vm.facetsErr != "" {
				ui.Text(c, vm.facetsErr).FontSize(12).TextColor(stationMuted)
				if pillButton(c.Key("station-facets-retry"), nil, "重试分类与标签", stationCard, stationText).Label("Station 分类重试").Clicked() {
					a.loadStationFacets()
				}
			}
			ui.Row(c.Key("station-pagination")).Gap(12).AlignItems(ui.Center).Children(func() {
				if pillButton(c.Key("station-prev"), nil, "上一页", stationCard, stationText).Label("Station 上一页").Clicked() && !vm.loading && vm.page > 1 {
					a.loadStationCatalog(vm.page - 1)
				}
				ui.Text(c, fmt.Sprintf("第 %d 页 · 共 %d 部", vm.page, vm.total)).FontSize(12).TextColor(stationMuted)
				if pillButton(c.Key("station-next"), nil, "下一页", stationCard, stationText).Label("Station 下一页").Clicked() && !vm.loading && int64(vm.page)*int64(vm.pageSize) < vm.total {
					a.loadStationCatalog(vm.page + 1)
				}
			})
			if vm.loading {
				ui.Text(c, "正在加载目录…").FontSize(13).TextColor(stationMuted)
			}
			if vm.err != "" {
				ui.Text(c, vm.err).FontSize(13).TextColor(stationMuted)
				if pillButton(c.Key("station-retry"), nil, "重试", stationGreen, stationText).Label("Station 重试").Clicked() && !vm.loading {
					a.loadStationCatalog(vm.page)
				}
			}
			if !vm.loading && vm.err == "" && len(vm.items) == 0 {
				ui.Text(c, "暂无符合条件的剧集，试试其他分类、标签或关键词。").FontSize(13).TextColor(stationMuted)
			}
			if vm.selectedID != "" {
				a.stationDramaDetail(c)
			}
			ui.Grid(c.Key("station-metadata-grid")).Columns(a.columns(c, 160)).GapX(18).GapY(20).Children(func() {
				for index, item := range vm.items {
					card := ui.Column(c.Key("station-drama-" + item.CloudDramaID)).Gap(8).Padding(10).Radius(12).Background(stationCard).AlignItems(ui.Stretch)
					card.Children(func() {
						ui.Box(c).Height(224).Radius(8).Clip().Children(func() { a.coverPosterFill(c, stationPosterURL(item.CoverURL), 8) })
						title := ui.ButtonBase(c.Key("station-title-" + item.CloudDramaID)).Label(item.Title).AlignItems(ui.Start).FocusRing(false)
						title.Children(func() { ui.Text(c, item.Title).FontSize(14).FontWeight(600).TextColor(stationText).MaxLines(2) })
						if title.Clicked() {
							a.selectStationDrama(item)
						}
						ui.Text(c, fmt.Sprintf("%s · %d 集", item.Category, item.TotalEpisodes)).FontSize(12).TextColor(stationMuted)
						ui.Text(c, item.Description).FontSize(12).TextColor(stationMuted).MaxLines(2)
						ui.Row(c).Wrap().Gap(5).Children(func() {
							for _, tag := range item.Tags {
								ui.Box(c).Padding(3, 7).Radius(999).Background(stationBackground).Children(func() { ui.Text(c, tag).FontSize(10).TextColor(stationGreen) })
							}
						})
						ui.Row(c).Wrap().Gap(8).Children(func() {
							if pillButton(c.Key("station-card-play-"+item.CloudDramaID), nil, "播放", stationGreen, stationText).Label("Station 卡片播放 " + item.CloudDramaID).Clicked() {
								a.selectStationDrama(item)
								vm.notice = "播放尚未授权，正式播放服务未接入；未发起播放请求。"
							}
							if pillButton(c.Key("station-card-episodes-"+item.CloudDramaID), nil, "选集", stationBackground, stationText).Label("Station 卡片选集 " + item.CloudDramaID).Clicked() {
								a.selectStationDrama(item)
							}
						})
						if vm.sort == "featured" {
							ui.Text(c, fmt.Sprintf("精选 #%d", (vm.page-1)*vm.pageSize+index+1)).FontSize(12).TextColor(stationGreen)
						}
					})
				}
			})
		})
	})
}

func (a *app) stationFilterRow(c *ui.Context, label string, values []string, selected string, choose func(string)) {
	ui.Column(c.Key("station-filter-" + label)).Gap(6).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(stationMuted)
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			for _, value := range append([]string{""}, values...) {
				text := value
				if text == "" {
					text = "全部"
				}
				bg := stationCard
				if value == selected {
					bg = stationGreen
				}
				if pillButton(c.Key("station-filter-"+label+"-"+value), nil, text, bg, stationText).Label("Station " + label + " " + text).Clicked() {
					choose(value)
				}
			}
		})
	})
}

func (a *app) stationDramaDetail(c *ui.Context) {
	vm := a.stationCatalog
	ui.Column(c.Key("station-detail")).Padding(18).Gap(10).Radius(14).Background(stationCard).Children(func() {
		ui.Row(c).Gap(16).AlignItems(ui.Start).Children(func() {
			ui.Box(c).Size(106, 154).Radius(8).Clip().Children(func() { a.coverPosterFill(c, stationPosterURL(vm.selected.CoverURL), 8) })
			ui.Column(c).Grow(1).Gap(8).Children(func() {
				ui.Text(c, vm.selected.Title).FontSize(20).FontWeight(700).TextColor(stationText)
				ui.Text(c, fmt.Sprintf("%s · %d 集", vm.selected.Category, vm.selected.TotalEpisodes)).FontSize(12).TextColor(stationMuted)
				ui.Text(c, strings.Join(vm.selected.Tags, " · ")).FontSize(12).TextColor(stationGreen)
				ui.Text(c, vm.selected.Description).FontSize(13).TextColor(stationMuted).MaxLines(4)
			})
		})
		ui.Text(c, "选集").FontSize(14).FontWeight(600).TextColor(stationText)
		if vm.episodesLoading {
			ui.Text(c, "正在加载选集…").FontSize(12).TextColor(stationMuted)
		}
		if vm.episodesErr != "" {
			ui.Text(c, vm.episodesErr).FontSize(12).TextColor(stationMuted)
			if pillButton(c.Key("station-episodes-retry"), nil, "重试选集", stationGreen, stationText).Label("Station 选集重试").Clicked() {
				a.loadStationEpisodes()
			}
		} else if !vm.episodesLoading && len(vm.episodes) == 0 {
			ui.Text(c, "暂无可用选集。总集数不代表已获授权或可播放。").FontSize(12).TextColor(stationMuted)
		}
		ui.Grid(c.Key("station-episodes")).Columns(a.columns(c, 110)).GapX(8).GapY(8).Children(func() {
			for _, episode := range vm.episodes {
				bg := stationBackground
				if episode.EpisodeID == vm.selectedEpisodeID {
					bg = stationGreen
				}
				if pillButton(c.Key("station-episode-"+episode.EpisodeID), nil, fmt.Sprintf("第 %d 集", episode.EpisodeNumber), bg, stationText).Label("Station 剧集 " + episode.EpisodeID).Clicked() {
					vm.selectedEpisodeID = episode.EpisodeID
				}
			}
		})
		if pillButton(c.Key("station-play"), nil, "播放 · 尚未授权", stationGreen, stationText).Label("Station 播放").Clicked() {
			vm.notice = "播放尚未授权，正式播放服务未接入；未发起播放请求。"
		}
		ui.Text(c, vm.notice).FontSize(12).TextColor(stationMuted)
		if pillButton(c.Key("station-close-detail"), nil, "关闭详情", stationBackground, stationText).Label("Station 关闭详情").Clicked() {
			vm.selectedID = ""
			vm.episodesGeneration++
			vm.episodes = nil
			vm.episodesLoading = false
		}
	})
}
