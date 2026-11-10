package app

import (
	"context"
	"github.com/egoist/mygo/ui"
	"os"
	"strings"

	"netease-music-mygo/internal/vcp"
)

const stationCatalogPageSize = 20

type stationCatalogLoader func(string, int, int, string) ([]vcp.StationCatalogDramaItem, int64, error)

// stationCatalogViewModel deliberately does not share numeric IDs or playback
// state with the legacy theater. All mutations happen on the UI thread.
type stationCatalogViewModel struct {
	page, pageSize                           int
	total                                    int64
	loading                                  bool
	err                                      string
	lastReqGeneration                        uint64
	items                                    []vcp.StationCatalogDramaItem
	selectedID                               string
	notice                                   string
	operatorID                               string
	loader                                   stationCatalogLoader
	queryLoader                              func(string, vcp.StationCatalogQuery) ([]vcp.StationCatalogDramaItem, int64, error)
	category, tag, search, sort, searchDraft string

	tagsExpanded                             bool

	facets                                   vcp.StationCatalogFacets
	facetsLoader                             func(string) (vcp.StationCatalogFacets, error)
	facetsGeneration                         uint64
	facetsLoading                            bool
	facetsErr                                string
	selected                                 vcp.StationCatalogDramaItem
	selectedEpisodeID                        string
	episodes                                 []vcp.StationCatalogEpisodeItem
	episodeLoader                            func(string, string) ([]vcp.StationCatalogEpisodeItem, error)
	episodesGeneration                       uint64
	episodesLoading                          bool
	episodesErr                              string
	playbackGeneration                       uint64
	playbackLoading                          bool
	playbackCancel                           context.CancelFunc
	guest                                    vcp.GuestSessionCredential
	guestValid                               bool
	playbackAction                           string
	preparation                              *vcp.GuestPreparationResult
	originPlayback                           *vcp.NativeOriginPlayback
	playbackReady                            bool
	playbackMetrics                          stationOriginMetrics
	authorizeOrigin                          func(context.Context, vcp.GuestSessionCredential, vcp.OriginSelector) (*vcp.NativeOriginPlayback, error)
	createGuest                              func(context.Context, string) (vcp.GuestSessionCredential, error)
	resolveGuest                             func(context.Context, string, string) (vcp.GuestSessionInfo, error)
	prepareGuest                             func(context.Context, string, string, string, string, string, string, bool) (*vcp.GuestPreparationResult, error)
}

// Station is the only short-drama entry point. The legacy numeric-ID theater is retired.
func stationCatalogEnabled() bool { return true }

func newStationCatalog() *stationCatalogViewModel {
	operator := os.Getenv("FLASHMUSIC_STATION_OPERATOR_ID")
	if operator == "" {
		// This deployment selector scopes metadata only; it is not audience authorization.
		operator = "op-admin-root"
	}
	vm := &stationCatalogViewModel{
		page: 1, pageSize: stationCatalogPageSize,
		operatorID: strings.TrimSpace(operator),
		// Keep the existing wrapper's HTTPS origin/redirect/tenant validation.
		queryLoader:     vcp.FetchStationCatalogQuery,
		facetsLoader:    vcp.FetchStationCatalogFacets,
		episodeLoader:   vcp.FetchStationDramaEpisodes,
		sort:            "recent",
		authorizeOrigin: authorizeStationOrigin,
	}
	vm.createGuest = func(ctx context.Context, operator string) (vcp.GuestSessionCredential, error) {
		adapter, err := stationPlaybackAdapter()
		if err != nil {
			return vcp.GuestSessionCredential{}, err
		}
		return adapter.CreateGuestSession(ctx, operator)
	}
	vm.resolveGuest = func(ctx context.Context, operator, token string) (vcp.GuestSessionInfo, error) {
		adapter, err := stationPlaybackAdapter()
		if err != nil {
			return vcp.GuestSessionInfo{}, err
		}
		return adapter.ResolveGuestSession(ctx, operator, token)
	}
	vm.prepareGuest = func(ctx context.Context, operator, token, drama, episode, action, codec string, hevc bool) (*vcp.GuestPreparationResult, error) {
		adapter, err := stationPlaybackAdapter()
		if err != nil {
			return nil, err
		}
		return adapter.RequestGuestPreparation(ctx, operator, token, drama, episode, action, codec, hevc)
	}
	return vm
}

func (a *app) ensureStationCatalog() {
	if a.stationCatalog == nil {
		a.stationCatalog = newStationCatalog()
		a.loadStationCatalog(1)
		a.loadStationFacets()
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
	a.cancelStationPlayback()
	a.pageScroll = ui.ScrollState{}
	vm.lastReqGeneration++
	generation := vm.lastReqGeneration
	vm.page, vm.pageSize = page, stationCatalogPageSize
	vm.items, vm.selectedID, vm.notice, vm.err = nil, "", "", ""
	vm.episodesGeneration++
	vm.episodes, vm.selectedEpisodeID, vm.episodesErr, vm.episodesLoading = nil, "", "", false
	vm.loading = false
	if vm.operatorID == "" {
		vm.total = 0
		vm.err = "请配置 FLASHMUSIC_STATION_OPERATOR_ID 后重启；未请求目录。"
		return
	}
	vm.loading = true
	operator, loader, queryLoader := vm.operatorID, vm.loader, vm.queryLoader
	query := vcp.StationCatalogQuery{Page: page, PageSize: stationCatalogPageSize, Category: vm.category, Tag: vm.tag, Search: vm.search, Sort: vm.sort}
	go func() {
		var items []vcp.StationCatalogDramaItem
		var total int64
		var err error
		if loader != nil {
			items, total, err = loader(operator, page, stationCatalogPageSize, query.Category)
		} else {
			items, total, err = queryLoader(operator, query)
		}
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

func (a *app) loadStationFacets() {
	vm := a.stationCatalog
	if vm == nil || vm.operatorID == "" || vm.facetsLoader == nil {
		return
	}
	vm.facetsGeneration++
	generation, operator, loader := vm.facetsGeneration, vm.operatorID, vm.facetsLoader
	vm.facetsLoading, vm.facetsErr = true, ""
	go func() {
		facets, err := loader(operator)
		a.post(func() {
			if a.stationCatalog != vm || vm.facetsGeneration != generation {
				return
			}
			vm.facetsLoading = false
			if err != nil {
				vm.facetsErr = "分类与标签暂不可用，可重试。"
				return
			}
			vm.facets, vm.facetsErr = facets, ""
		})
	}()
}

func (a *app) selectStationDrama(item vcp.StationCatalogDramaItem) {
	a.cancelStationPlayback()
	a.pageScroll = ui.ScrollState{}
	vm := a.stationCatalog
	vm.selected, vm.selectedID = item, item.CloudDramaID
	a.dramaWidescreenMode, a.dramaTheaterExpanded, a.dramaEpRangeStart = true, false, 0
	vm.notice = "播放尚未授权，当前仅提供详情与选集元数据。"
	a.loadStationEpisodes()
}

func (a *app) loadStationEpisodes() {
	vm := a.stationCatalog
	vm.episodesGeneration++
	generation, id, operator, loader := vm.episodesGeneration, vm.selectedID, vm.operatorID, vm.episodeLoader
	vm.episodes, vm.selectedEpisodeID, vm.episodesErr = nil, "", ""
	vm.episodesLoading = false
	if id == "" || operator == "" || loader == nil {
		return
	}
	vm.episodesLoading = true
	go func() {
		items, err := loader(operator, id)
		a.post(func() {
			if a.stationCatalog != vm || vm.episodesGeneration != generation || vm.selectedID != id {
				return
			}
			vm.episodesLoading = false
			if err != nil {
				vm.episodesErr = "选集服务暂不可用，未生成剧集；请稍后重试。"
				return
			}
			vm.episodes = items
			if vm.selectedEpisodeID == "" && len(items) > 0 {
				targetEp := a.getStationCurrentEpisodeNumber()
				for i, ep := range items {
					if ep.EpisodeNumber == targetEp {
						vm.selectedEpisodeID = ep.EpisodeID
						a.dramaEpRangeStart = (i / 80) * 80
						break
					}
				}
				if vm.selectedEpisodeID == "" {
					vm.selectedEpisodeID = items[0].EpisodeID
					a.dramaEpRangeStart = 0
				}
			}
		})
	}()
}

// Returning invalidates any in-flight episode work without reloading the catalog.
func (a *app) closeStationTheater() {
	a.cancelStationPlayback()
	vm := a.stationCatalog
	vm.episodesGeneration++
	vm.selectedID, vm.selectedEpisodeID, vm.episodesErr, vm.notice = "", "", "", ""
	vm.selected = vcp.StationCatalogDramaItem{}
	vm.episodes, vm.episodesLoading = nil, false
	a.pageScroll = ui.ScrollState{}
}
