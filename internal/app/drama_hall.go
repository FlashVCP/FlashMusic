package app

import (
	"context"
	"net/url"
	"strings"
	"time"

	"netease-music-mygo/internal/vcp"
)

const dramaHallPageSize = 30

// The extended search can use a separately supplied provider. The built-in
// search covers the desktop library and keeps working without that provider.
var extendedDramaSearch = (*app).searchDramaLibrary
var extendedDramaSearchSource = "本机剧库"

func (a *app) searchDramaLibrary(ctx context.Context, keyword string) ([]*vcp.DramaItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := vcp.FilterDramas("全部", keyword)
	return items, ctx.Err()
}

type dramaHallQuery struct {
	endpoint, operator string
	board, category    string
	tag, search        string
	extended           bool
}

func (a *app) currentDramaHallQuery() dramaHallQuery {
	q := dramaHallQuery{
		endpoint: vcp.GetStationEndpoint(), operator: vcp.StationOperatorID(),
		search: strings.TrimSpace(a.dramaQuery), extended: a.dramaExtendedSearch,
	}
	if q.extended {
		return q
	}
	q.tag = vcp.CleanTaxonomyGenre(a.dramaCategory)
	q.category = strings.TrimSpace(a.dramaType)
	switch q.category {
	case "全部", "演员":
		q.category = ""
	}
	if q.search == "" && q.tag == "" {
		q.board = a.dramaBoard
	}
	if q.category == "AI剧" && q.board == "" {
		q.category = "AI 剧"
	} else if q.category == "AI 剧" && q.board != "" {
		q.category = "AI剧"
	}
	return q
}

func (q dramaHallQuery) snapshotKey() string {
	return "station-theater?" + (url.Values{
		"endpoint": {q.endpoint}, "operator": {q.operator}, "board": {q.board},
		"category": {q.category}, "tag": {q.tag},
	}).Encode()
}

func (a *app) updateDramaHallQuery(q dramaHallQuery) {
	previous := a.dramaHallRequest
	if q == previous {
		return
	}
	a.dramaHallRequest = q
	if a.dramaSearchTimer != nil {
		a.dramaSearchTimer.Stop()
	}
	if a.dramaSearchCancel != nil {
		a.dramaSearchCancel()
	}
	load := !q.extended || q.search != ""
	a.dramaMu.Lock()
	a.dramaQuerySeq++
	seq := a.dramaQuerySeq
	a.dramaPage, a.dramaTotalCount, a.dramaLoadedItems = 1, 0, nil
	a.dramaLoading, a.dramaLoadFailed = load, false
	a.dramaMu.Unlock()
	if !load {
		return
	}
	if q.search == "" && a.win != nil {
		if snapshot, ok, _ := vcp.LoadDramaCatalogSnapshot(q.snapshotKey()); ok {
			a.dramaMu.Lock()
			a.dramaLoadedItems, a.dramaTotalCount = snapshot.Items, snapshot.Total
			a.dramaMu.Unlock()
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.dramaSearchCancel = cancel
	run := func() {
		defer cancel()
		a.fetchDramaHallPage(ctx, seq, q, 1)
	}
	previous.search, previous.board = "", ""
	filter := q
	filter.search, filter.board = "", ""
	if q.search != "" && previous == filter {
		a.dramaSearchTimer = time.AfterFunc(280*time.Millisecond, run)
	} else {
		go run()
	}
}

func (a *app) fetchDramaHallPage(ctx context.Context, seq uint64, q dramaHallQuery, page int) {
	var result *vcp.AudiencePageResult
	var err error
	if q.extended {
		var items []*vcp.DramaItem
		items, err = extendedDramaSearch(a, ctx, q.search)
		result = &vcp.AudiencePageResult{Items: items, Total: len(items)}
	} else {
		result, err = vcp.FetchStationTheaterPage(ctx, q.endpoint, q.operator, vcp.StationCatalogQuery{
			Page: page, PageSize: dramaHallPageSize, Category: q.category, Tag: q.tag, Search: q.search,
		}, q.board)
	}
	a.dramaMu.Lock()
	if seq != a.dramaQuerySeq || q.endpoint != vcp.GetStationEndpoint() || q.operator != vcp.StationOperatorID() {
		a.dramaMu.Unlock()
		return
	}
	a.dramaLoading = false
	a.dramaLoadFailed = err != nil
	if err == nil {
		a.dramaPage, a.dramaTotalCount = page, result.Total
		if page == 1 {
			a.dramaLoadedItems = result.Items
			if q.search == "" && a.win != nil {
				vcp.SaveDramaCatalogSnapshot(q.snapshotKey(), result)
			}
		} else {
			seen := make(map[int64]bool, len(a.dramaLoadedItems))
			for _, item := range a.dramaLoadedItems {
				seen[item.ID] = true
			}
			for _, item := range result.Items {
				if !seen[item.ID] {
					a.dramaLoadedItems = append(a.dramaLoadedItems, item)
				}
			}
		}
	}
	a.dramaMu.Unlock()
	a.redraw()
}
