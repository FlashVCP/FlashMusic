package app



import (

	"fmt"

	"github.com/egoist/mygo/ui"

	"strings"

)



// Station is native and metadata-only, never the old embedded player.

func (a *app) stationCatalogPage(c *ui.Context) {

	a.ensureStationCatalog()

	vm := a.stationCatalog

	top, bottom := a.insets(c)

	ui.Scroll(c.Key("station-catalog-scroll")).TrackScroll(&a.pageScroll).Grow(1).Background(a.pal.bg).Padding(top+pageGap, pagePad-8, bottom+32, pagePad-8).Children(func() {

		ui.Column(c.Key("station-catalog")).Gap(14).Children(func() {

			ui.Text(c, "微短剧场").FontSize(24).FontWeight(700).TextColor(a.pal.text)

			ui.Text(c, "发现好故事 · 沉浸短剧视界").FontSize(13).TextColor(a.pal.muted)

			ui.Row(c.Key("station-search-row")).Gap(10).AlignItems(ui.Center).Children(func() {

				input := ui.TextInputBase(c.Key("station-search"), &vm.searchDraft).Placeholder("搜索全目录剧名与简介").Label("Station 搜索").Grow(1).FontSize(14).TextColor(a.pal.text).Background(a.pal.card).Radius(12).Padding(10, 14)

				submit := pillButton(c.Key("station-search-submit"), nil, "搜索", a.pal.accent, a.pal.onAccent).Label("Station 搜索提交")

				if input.Submitted() || submit.Clicked() {

					vm.search = strings.TrimSpace(vm.searchDraft)

					a.loadStationCatalog(1)

				}

			})

			a.stationFilterRow(c, "分类", vm.facets.Categories, vm.category, func(value string) { vm.category = value; a.loadStationCatalog(1) })

			a.stationFilterRow(c, "标签", vm.facets.Tags, vm.tag, func(value string) { vm.tag = value; a.loadStationCatalog(1) })

			ui.Row(c.Key("station-sorts")).Gap(8).AlignItems(ui.Center).Children(func() {

				ui.Text(c, "排序").FontSize(12).TextColor(a.pal.muted)

				for _, sort := range []struct{ id, label string }{{"recent", "最近收录"}, {"featured", "运营精选榜"}, {"title", "剧名排序"}} {

					bg, fg := a.pal.card, a.pal.text

					if vm.sort == sort.id {

						bg, fg = a.pal.accent, a.pal.onAccent

					}

					if pillButton(c.Key("station-sort-"+sort.id), nil, sort.label, bg, fg).Label("Station 排序 " + sort.id).Clicked() {

						vm.sort = sort.id

						a.loadStationCatalog(1)

					}

				}

			})

			if vm.facetsLoading {

				ui.Text(c, "分类与标签加载中…").FontSize(12).TextColor(a.pal.muted)

			}

			if vm.facetsErr != "" {

				ui.Text(c, vm.facetsErr).FontSize(12).TextColor(a.pal.muted)

				if pillButton(c.Key("station-facets-retry"), nil, "重试分类与标签", a.pal.card, a.pal.text).Label("Station 分类重试").Clicked() {

					a.loadStationFacets()

				}

			}

			ui.Row(c.Key("station-pagination")).Gap(12).AlignItems(ui.Center).Children(func() {

				if pillButton(c.Key("station-prev"), nil, "上一页", a.pal.card, a.pal.text).Label("Station 上一页").Clicked() && !vm.loading && vm.page > 1 {

					a.loadStationCatalog(vm.page - 1)

				}

				ui.Text(c, fmt.Sprintf("第 %d 页 · 共 %d 部", vm.page, vm.total)).FontSize(12).TextColor(a.pal.muted)

				if pillButton(c.Key("station-next"), nil, "下一页", a.pal.card, a.pal.text).Label("Station 下一页").Clicked() && !vm.loading && int64(vm.page)*int64(vm.pageSize) < vm.total {

					a.loadStationCatalog(vm.page + 1)

				}

			})

			if vm.loading {

				ui.Text(c, "正在加载目录…").FontSize(13).TextColor(a.pal.muted)

			}

			if vm.err != "" {

				ui.Text(c, vm.err).FontSize(13).TextColor(a.pal.muted)

				if pillButton(c.Key("station-retry"), nil, "重试", a.pal.accent, a.pal.onAccent).Label("Station 重试").Clicked() && !vm.loading {

					a.loadStationCatalog(vm.page)

				}

			}

			if !vm.loading && vm.err == "" && len(vm.items) == 0 {

				ui.Text(c, "暂无符合条件的剧集，试试其他分类、标签或关键词。").FontSize(13).TextColor(a.pal.muted)

			}

			ui.Grid(c.Key("station-metadata-grid")).Columns(a.columns(c, 160)).GapX(18).GapY(20).Children(func() {

				for index, item := range vm.items {

					card := ui.Column(c.Key("station-drama-" + item.CloudDramaID)).Gap(8).Padding(10).Radius(12).Background(a.pal.card).AlignItems(ui.Stretch)

					card.Children(func() {

						ui.Box(c).Height(224).Radius(8).Clip().Children(func() { a.coverPosterFill(c, stationPosterURL(item.CoverURL), 8) })

						title := ui.ButtonBase(c.Key("station-title-" + item.CloudDramaID)).Label(item.Title).AlignItems(ui.Start).FocusRing(false)

						title.Children(func() { ui.Text(c, item.Title).FontSize(14).FontWeight(600).TextColor(a.pal.text).MaxLines(2) })

						if title.Clicked() {

							a.selectStationDrama(item)

						}

						ui.Text(c, fmt.Sprintf("%s · %d 集", item.Category, item.TotalEpisodes)).FontSize(12).TextColor(a.pal.muted)

						ui.Text(c, item.Description).FontSize(12).TextColor(a.pal.muted).MaxLines(2)

						ui.Row(c).Wrap().Gap(5).Children(func() {

							for _, tag := range item.Tags {

								ui.Box(c).Padding(3, 7).Radius(999).Background(a.pal.bg).Children(func() { ui.Text(c, tag).FontSize(12).TextColor(a.pal.accent) })

							}

						})

						ui.Row(c).Wrap().Gap(8).Children(func() {

							if pillButton(c.Key("station-card-play-"+item.CloudDramaID), nil, "播放", a.pal.accent, a.pal.onAccent).Label("Station 卡片播放 " + item.CloudDramaID).Clicked() {

								a.selectStationDrama(item)

								a.startStationPlayback()

								vm.notice = "已选择剧目，正在载入播放..."

							}

							if pillButton(c.Key("station-card-episodes-"+item.CloudDramaID), nil, "选集", a.pal.bg, a.pal.text).Label("Station 卡片选集 " + item.CloudDramaID).Clicked() {

								a.selectStationDrama(item)

							}

						})

						if vm.sort == "featured" {

							ui.Text(c, fmt.Sprintf("精选 #%d", (vm.page-1)*vm.pageSize+index+1)).FontSize(12).TextColor(a.pal.accent)

						}

					})

				}

			})

		})

	})

}



func (a *app) stationFilterRow(c *ui.Context, label string, values []string, selected string, choose func(string)) {

	vm := a.stationCatalog

	ui.Column(c.Key("station-filter-" + label)).Gap(6).Children(func() {

		ui.Row(c.Key("station-filter-header-" + label)).AlignItems(ui.Center).Gap(10).Children(func() {

			ui.Text(c, label).FontSize(12).TextColor(a.pal.muted)

			if label == "标签" && len(values) > 18 {

				toggleText := fmt.Sprintf("展开更多题材 (%d) ▼", len(values))

				if vm != nil && vm.tagsExpanded {

					toggleText = "收起题材 ▲"

				}

				if pillButton(c.Key("station-tags-toggle"), nil, toggleText, a.pal.hover, a.pal.accent).Label("Station 标签折叠切换").Clicked() {

					if vm != nil {

						vm.tagsExpanded = !vm.tagsExpanded

					}

				}

			}

		})

		displayValues := values

		if label == "标签" && (vm == nil || !vm.tagsExpanded) && len(values) > 18 {

			collapsed := make([]string, 0, 19)

			hasSelected := false

			limit := 18

			for i := 0; i < limit && i < len(values); i++ {

				collapsed = append(collapsed, values[i])

				if values[i] == selected {

					hasSelected = true

				}

			}

			if selected != "" && !hasSelected {

				collapsed = append(collapsed, selected)

			}

			displayValues = collapsed

		}

		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {

			for _, value := range append([]string{""}, displayValues...) {

				text := value

				if text == "" {

					text = "全部"

				}

				bg, fg := a.pal.card, a.pal.text

				if value == selected {

					bg, fg = a.pal.accent, a.pal.onAccent

				}

				if pillButton(c.Key("station-filter-"+label+"-"+value), nil, text, bg, fg).Label("Station " + label + " " + text).Clicked() {

					choose(value)

				}

			}

		})

	})

}

