package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"netease-music-mygo/internal/vcp"
)

const (
	syncKeySinceMs = "drama_sync_since_ms"
	syncKeyCursor  = "drama_sync_cursor"
)

var dramaSyncOnce sync.Once

// StartBackgroundDramaCatalogSync 启动桌面端后台静默短剧全量/增量同步协程
func StartBackgroundDramaCatalogSync() {
	dramaSyncOnce.Do(func() {
		go func() {
			// 延迟 20 秒启动，让路给首屏 UI 与音频初始化
			time.Sleep(20 * time.Second)
			runDramaCatalogSyncCycle()

			ticker := time.NewTicker(4 * time.Hour)
			defer ticker.Stop()
			for range ticker.C {
				runDramaCatalogSyncCycle()
			}
		}()
	})
}

func runDramaCatalogSyncCycle() {
	endpoint := strings.TrimSpace(vcp.GetStationEndpoint())
	if endpoint == "" {
		return
	}
	operator := vcp.StationOperatorID()
	db := GetLocalMediaDB()
	if db == nil {
		return
	}

	sinceMs, _ := strconv.ParseInt(db.GetSyncState(syncKeySinceMs), 10, 64)
	cursor, _ := strconv.Atoi(db.GetSyncState(syncKeyCursor))

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	_, _ = syncDramaCatalogOnce(ctx, db, endpoint, operator, sinceMs, cursor, 1000, 600*time.Millisecond)
}

type dramaSyncFetcher func(ctx context.Context, endpoint, operatorID string, sinceMs int64, cursor, limit int) (*vcp.DramaSyncResult, error)

func syncDramaCatalogOnce(
	ctx context.Context,
	db *LocalMediaDB,
	endpoint, operator string,
	sinceMs int64,
	cursor int,
	batchLimit int,
	batchPause time.Duration,
	customFetcher ...dramaSyncFetcher,
) (int, error) {
	if batchLimit <= 0 {
		batchLimit = 1000
	}
	fetcher := vcp.FetchStationDramaSync
	if len(customFetcher) > 0 && customFetcher[0] != nil {
		fetcher = customFetcher[0]
	}
	totalSynced := 0
	var maxServerTimeMs int64

	for {
		if ctx.Err() != nil {
			return totalSynced, ctx.Err()
		}
		res, err := fetcher(ctx, endpoint, operator, sinceMs, cursor, batchLimit)
		if err != nil {
			return totalSynced, err
		}
		if res.ServerTimeMs > maxServerTimeMs {
			maxServerTimeMs = res.ServerTimeMs
		}

		if len(res.RemovedUIIDs) > 0 {
			_ = db.DeleteDramasByIDs(res.RemovedUIIDs)
		}
		if len(res.Items) > 0 {
			if err := db.SaveDramasBatch(res.Items, "", ""); err != nil {
				return totalSynced, err
			}
			totalSynced += len(res.Items)
		}

		if !res.HasMore {
			if maxServerTimeMs > sinceMs {
				_ = db.SetSyncState(syncKeySinceMs, fmt.Sprintf("%d", maxServerTimeMs))
			}
			_ = db.SetSyncState(syncKeyCursor, "0")
			break
		}

		cursor = res.NextCursor
		if sinceMs <= 0 {
			// 全量同步阶段记录断点游标，下次重启无缝续传
			_ = db.SetSyncState(syncKeyCursor, fmt.Sprintf("%d", cursor))
		}
		if batchPause > 0 {
			select {
			case <-ctx.Done():
				return totalSynced, ctx.Err()
			case <-time.After(batchPause):
			}
		}
	}
	return totalSynced, nil
}
