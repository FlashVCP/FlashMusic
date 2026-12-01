package app

import (
	"context"
	"net/url"
	"strings"
	"time"

	"netease-music-mygo/internal/vcp"
)

const dramaHallPageSize = 30
const dramaRankingsTab = 3

const extendedDramaSearchSource = "全站剧库"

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
	if a.activeDramaTab == dramaRankingsTab {
		q.search, q.extended = "", false
		q.category = a.dramaRankingCategory
		if q.category == "" {
			q.category = "全部"
		}
		q.board = a.dramaBoard
		if !vcp.IsTheaterRankingBoard(q.board, q.category) {
			q.board = "hot"
		}
		return q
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
	if q.category == "AI剧" {
		q.category = "AI 剧"
	}
	return q
}

func (q dramaHallQuery) snapshotKey() string {
	prefix := "station-theater?"
	if q.board != "" {
		prefix = "station-official-rankings-v1?"
	}
	return prefix + (url.Values{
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
	a.dramaRankingInfo = nil
	a.dramaLoading, a.dramaLoadFailed = load, false
	a.dramaMu.Unlock()
	if !load {
		return
	}
	// 优先从纯 Go 嵌入式 SQLite 数据库瞬间取出微短剧目 (0ms 秒开)
	var cachedIDs []int64
	if a.win != nil {
		db := GetLocalMediaDB()
		if cached := db.QueryDramas(q.category, q.tag, q.board, q.search, 30); len(cached) > 0 {
			for _, it := range cached {
				if it != nil && it.ID > 0 {
					cachedIDs = append(cachedIDs, it.ID)
				}
			}
			a.dramaMu.Lock()
			a.dramaLoadedItems = cached
			if a.dramaTotalCount == 0 {
				a.dramaTotalCount = len(cached)
			}
			a.dramaMu.Unlock()
		} else if q.search == "" {
			if snapshot, ok, _ := vcp.LoadDramaCatalogSnapshot(q.snapshotKey()); ok {
				a.dramaMu.Lock()
				a.dramaLoadedItems, a.dramaTotalCount = snapshot.Items, snapshot.Total
				a.dramaRankingInfo = snapshot.Ranking
				a.dramaMu.Unlock()
			}
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.dramaSearchCancel = cancel
	run := func() {
		defer cancel()
		a.fetchDramaHallPage(ctx, seq, q, 1, cachedIDs)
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

func (a *app) fetchDramaHallPage(ctx context.Context, seq uint64, q dramaHallQuery, page int, localCachedIDs ...[]int64) {
	result, err := vcp.FetchStationTheaterPage(ctx, q.endpoint, q.operator, vcp.StationCatalogQuery{
		Page: page, PageSize: dramaHallPageSize, Category: q.category, Tag: q.tag, Search: q.search,
	}, q.board)
	a.dramaMu.Lock()
	if seq != a.dramaQuerySeq || q.endpoint != vcp.GetStationEndpoint() || q.operator != vcp.StationOperatorID() {
		a.dramaMu.Unlock()
		return
	}
	a.dramaLoading = false
	a.dramaLoadFailed = err != nil
	if err == nil {
		if result.Ranking != nil && result.Ranking.Stale && a.dramaRankingInfo != nil &&
			result.Ranking.UpdatedAt.Before(a.dramaRankingInfo.UpdatedAt) {
			current := *a.dramaRankingInfo
			current.Stale = true
			a.dramaRankingInfo = &current
			a.dramaMu.Unlock()
			a.redraw()
			return
		}
		a.dramaPage, a.dramaTotalCount = page, result.Total
		if page == 1 {
			a.dramaLoadedItems = result.Items
			a.dramaRankingInfo = result.Ranking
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
		// 增量持久化至纯 Go 嵌入式 SQLite 数据库，并在搜索完整返回时清理已下架过期缓存
		var staleIDs []int64
		if page == 1 && q.search != "" && len(localCachedIDs) > 0 && len(localCachedIDs[0]) > 0 && len(result.Items) < dramaHallPageSize {
			liveSet := make(map[int64]bool, len(result.Items))
			for _, it := range result.Items {
				if it != nil {
					liveSet[it.ID] = true
				}
			}
			for _, cid := range localCachedIDs[0] {
				if !liveSet[cid] {
					staleIDs = append(staleIDs, cid)
				}
			}
		}
		go func(items []*vcp.DramaItem, board, category string, toDelete []int64) {
			db := GetLocalMediaDB()
			if len(toDelete) > 0 {
				_ = db.DeleteDramasByIDs(toDelete)
			}
			_ = db.SaveDramasBatch(items, board, category)
		}(result.Items, q.board, q.category, staleIDs)
	}
	a.dramaMu.Unlock()
	a.redraw()
}
