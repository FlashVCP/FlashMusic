package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"netease-music-mygo/internal/vcp"
)

func TestSyncDramaCatalogOnce_FullAndDeltaWithRemovals(t *testing.T) {
	db := GetLocalMediaDB()
	if db == nil {
		t.Fatal("LocalMediaDB is nil")
	}

	var mode string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		since := q.Get("since")
		cursor := q.Get("cursor")

		w.Header().Set("Content-Type", "application/json")
		if since == "0" && cursor == "0" {
			mode = "full-page-1"
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"mode":        "full",
					"totalActive": 2,
					"items": []map[string]any{
						{"cloudDramaId": "drama-7700000000000000101", "title": "同步测试剧A", "category": "都市", "totalEpisodes": 60},
					},
					"removedIds":   []string{},
					"nextCursor":   1,
					"hasMore":      true,
					"serverTimeMs": 1700000001000,
				},
			})
			return
		}
		if since == "0" && cursor == "1" {
			mode = "full-page-2"
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"mode":        "full",
					"totalActive": 2,
					"items": []map[string]any{
						{"cloudDramaId": "drama-7700000000000000102", "title": "同步测试剧B", "category": "古装", "totalEpisodes": 80},
					},
					"removedIds":   []string{},
					"nextCursor":   2,
					"hasMore":      false,
					"serverTimeMs": 1700000002000,
				},
			})
			return
		}
		mode = "delta"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"mode":        "delta",
				"totalActive": 1,
				"items":       []map[string]any{},
				"removedIds":  []string{"7700000000000000101"},
				"nextCursor":  0,
				"hasMore":     false,
				"serverTimeMs": 1700000005000,
			},
		})
	}))
	defer srv.Close()

	testFetcher := func(ctx context.Context, ep, op string, since int64, cur, lim int) (*vcp.DramaSyncResult, error) {
		return vcp.FetchStationDramaSyncWithOptions(ctx, ep, srv.URL, srv.Client(), op, since, cur, lim)
	}

	// 1. 首次全量分批同步 2 页
	n, err := syncDramaCatalogOnce(context.Background(), db, srv.URL, "op-test", 0, 0, 1, 0, testFetcher)
	if err != nil {
		t.Fatalf("full sync failed: %v", err)
	}
	if n != 2 || mode != "full-page-2" {
		t.Fatalf("expected 2 synced items, got n=%d mode=%s", n, mode)
	}
	if got := db.GetSyncState(syncKeySinceMs); got != "1700000002000" {
		t.Fatalf("expected since=1700000002000, got %s", got)
	}

	// 验证 A、B 均已入本地 SQLite
	if res := db.QueryDramas("", "", "", "同步测试剧A", 10); len(res) != 1 {
		t.Fatalf("expected 同步测试剧A in SQLite, got %d", len(res))
	}

	// 2. 增量同步：剧 A 在官网下架，通过 removedIds 自动删除
	_, err = syncDramaCatalogOnce(context.Background(), db, srv.URL, "op-test", 1700000002000, 0, 1000, 0, testFetcher)
	if err != nil {
		t.Fatalf("delta sync failed: %v", err)
	}
	if res := db.QueryDramas("", "", "", "同步测试剧A", 10); len(res) != 0 {
		t.Fatalf("expected 同步测试剧A removed from SQLite, got %d", len(res))
	}
	if res := db.QueryDramas("", "", "", "同步测试剧B", 10); len(res) != 1 {
		t.Fatalf("expected 同步测试剧B kept in SQLite, got %d", len(res))
	}
	// 清理测试条目
	var cleanupIDs []int64
	for _, it := range db.QueryDramas("", "", "", "同步测试剧B", 10) {
		cleanupIDs = append(cleanupIDs, it.ID)
	}
	_ = db.DeleteDramasByIDs(cleanupIDs)
	_ = db.SetSyncState(syncKeySinceMs, "0")
	_ = db.SetSyncState(syncKeyCursor, "0")
	_ = vcp.OriginCloud
}
