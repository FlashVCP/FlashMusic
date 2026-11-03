package app

import (
	"os"
	"strings"

	"netease-music-mygo/internal/vcp"
)

const stationCatalogPageSize = 20

type stationCatalogLoader func(string, int, int, string) ([]vcp.StationCatalogDramaItem, int64, error)

// stationCatalogViewModel deliberately does not share numeric IDs or playback
// state with the legacy theater. All mutations happen on the UI thread.
type stationCatalogViewModel struct {
	page, pageSize    int
	total             int64
	loading           bool
	err               string
	lastReqGeneration uint64
	items             []vcp.StationCatalogDramaItem
	selectedID        string
	notice            string
	operatorID        string
	loader            stationCatalogLoader
}

func stationCatalogEnabled() bool { return os.Getenv("FLASHMUSIC_STATION_CATALOG") == "1" }

func newStationCatalog() *stationCatalogViewModel {
	return &stationCatalogViewModel{
		page: 1, pageSize: stationCatalogPageSize,
		operatorID: strings.TrimSpace(os.Getenv("FLASHMUSIC_STATION_OPERATOR_ID")),
		// Keep the existing wrapper's HTTPS origin/redirect/tenant validation.
		loader: vcp.FetchStationCatalogDramas,
	}
}

func (a *app) ensureStationCatalog() {
	if a.stationCatalog == nil {
		a.stationCatalog = newStationCatalog()
		a.loadStationCatalog(1)
	}
}

func (a *app) loadStationCatalog(page int) {
	if !stationCatalogEnabled() || page < 1 || page > 1000000 {
		return
	}
	if a.stationCatalog == nil {
		a.stationCatalog = newStationCatalog()
	}
	vm := a.stationCatalog
	vm.lastReqGeneration++
	generation := vm.lastReqGeneration
	vm.page, vm.pageSize = page, stationCatalogPageSize
	vm.items, vm.selectedID, vm.notice, vm.err = nil, "", "", ""
	vm.loading = false
	if vm.operatorID == "" {
		vm.total = 0
		vm.err = "请配置 FLASHMUSIC_STATION_OPERATOR_ID 后重启；未请求目录。"
		return
	}
	vm.loading = true
	operator, loader := vm.operatorID, vm.loader
	go func() {
		items, total, err := loader(operator, page, stationCatalogPageSize, "")
		a.post(func() {
			if a.stationCatalog != vm || vm.lastReqGeneration != generation {
				return
			}
			vm.loading = false
			if err != nil {
				vm.total = 0
				vm.err = "Station 目录加载失败；未回退旧目录。"
				return
			}
			vm.items, vm.total = items, total
		})
	}()
}
