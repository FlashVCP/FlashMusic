package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

// stationCatalogPage is metadata-only: no legacy taxonomy, theater or history.
func (a *app) stationCatalogPage(c *ui.Context) {
	a.ensureStationCatalog()
	vm, p := a.stationCatalog, a.pal
	top, bottom := a.insets(c)
	ui.Scroll(c.Key("station-catalog-scroll")).TrackScroll(&a.pageScroll).Grow(1).
		Padding(top+pageGap, pagePad-8, bottom+32, pagePad-8).Children(func() {
		ui.Column(c.Key("station-catalog")).Gap(14).Children(func() {
			ui.Text(c, "微短剧场 · Station 目录").FontSize(20).FontWeight(700).TextColor(p.text)
			ui.Text(c, "仅提供目录元数据，尚未接入正式播放服务，不可播放。").FontSize(13).TextColor(p.muted)
			ui.Row(c.Key("station-pagination")).Gap(12).AlignItems(ui.Center).Children(func() {
				prev := pillButton(c.Key("station-prev"), nil, "上一页", p.card, p.text).Label("Station 上一页")
				if prev.Clicked() && !vm.loading && vm.page > 1 {
					a.loadStationCatalog(vm.page - 1)
				}
				ui.Text(c, fmt.Sprintf("第 %d 页 · 每页 %d 部 · 共 %d 部", vm.page, vm.pageSize, vm.total)).FontSize(12).TextColor(p.muted)
				next := pillButton(c.Key("station-next"), nil, "下一页", p.card, p.text).Label("Station 下一页")
				if next.Clicked() && !vm.loading && int64(vm.page)*int64(vm.pageSize) < vm.total {
					a.loadStationCatalog(vm.page + 1)
				}
			})
			if vm.loading {
				ui.Text(c, "正在加载 Station 目录…").FontSize(13).TextColor(p.muted)
			}
			if vm.err != "" {
				ui.Text(c, vm.err).FontSize(13).TextColor(p.muted)
				if pillButton(c.Key("station-retry"), nil, "重试", p.card, p.text).Label("Station 重试").Clicked() && !vm.loading {
					a.loadStationCatalog(vm.page)
				}
			}
			if vm.notice != "" {
				ui.Text(c, vm.notice).FontSize(13).TextColor(p.muted)
			}
			ui.Grid(c.Key("station-metadata-grid")).Columns(a.columns(c, 190)).GapX(18).GapY(18).Children(func() {
				for _, item := range vm.items {
					card := ui.ButtonBase(c.Key("station-drama-"+item.CloudDramaID)).Column().Gap(8).
						Padding(14).Radius(10).Background(p.card).Border(1, p.hairline).
						AlignItems(ui.Stretch).FocusRing(false).Label(item.Title)
					card.Children(func() {
						ui.Text(c, item.Title).FontSize(14).FontWeight(600).TextColor(p.text)
						ui.Text(c, item.Category).FontSize(12).TextColor(p.muted)
						ui.Text(c, fmt.Sprintf("%d 集 · %s", item.TotalEpisodes, item.Status)).FontSize(12).TextColor(p.muted)
						ui.Text(c, "仅元数据 · 不可播放").FontSize(12).TextColor(p.muted)
					})
					if card.Clicked() {
						vm.selectedID = item.CloudDramaID
						vm.notice = item.Title + "：仅有元数据，正式播放服务未接入，不可播放。"
					}
				}
			})
		})
	})
}
