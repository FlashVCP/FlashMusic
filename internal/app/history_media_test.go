package app

import (
	"testing"
	"time"

	"netease-music-mygo/internal/vcp"
)

func TestCinemaHistoryManagement(t *testing.T) {
	s := &cinemaState{
		endpoint: "https://station.example.com",
		records:  make(map[string]cinemaResume),
	}

	now := time.Now()
	// 添加两条影视记录
	rec1 := cinemaResume{
		VodID:     "vod-1",
		Title:     "流浪地球",
		Category:  "电影",
		Cover:     "https://img.example.com/vod1.jpg",
		Episode:   1,
		Seconds:   3600.5,
		WatchedAt: now.Add(-10 * time.Minute),
	}
	rec2 := cinemaResume{
		VodID:     "vod-2",
		Title:     "狂飙",
		Category:  "电视剧",
		Cover:     "https://img.example.com/vod2.jpg",
		Episode:   12,
		Seconds:   1200.0,
		WatchedAt: now,
	}

	key1 := cinemaScope(s.endpoint) + "/" + rec1.VodID
	key2 := cinemaScope(s.endpoint) + "/" + rec2.VodID
	s.records[key1] = rec1
	s.records[key2] = rec2

	list := s.historyList()
	if len(list) != 2 {
		t.Fatalf("expected 2 cinema history items, got %d", len(list))
	}
	// 验证倒序排序 (最新观看的在前面)
	if list[0].VodID != "vod-2" {
		t.Errorf("expected vod-2 to be first, got %s", list[0].VodID)
	}

	// 测试删除单条
	s.removeRecord("vod-1")
	listAfterDel := s.historyList()
	if len(listAfterDel) != 1 || listAfterDel[0].VodID != "vod-2" {
		t.Fatalf("expected 1 item with vod-2 after deletion, got %v", listAfterDel)
	}

	// 测试清空
	s.clearRecords()
	if len(s.historyList()) != 0 {
		t.Fatalf("expected 0 items after clearRecords, got %d", len(s.historyList()))
	}
}

func TestDramaHistoryResumePoint(t *testing.T) {
	lib := dramaLibrary{
		records: make(map[string]*dramaLibraryRecord),
	}
	scope := "test-scope"
	drama := &vcp.DramaItem{
		ID:           101,
		Title:        "绝世战神",
		EpisodeCount: 80,
	}

	now := time.Now()
	lib.checkpoint(scope, drama, 5, 88.5, false, now)

	rec := lib.lookup(scope, drama.ID)
	if rec == nil {
		t.Fatalf("expected record for drama 101, got nil")
	}
	if rec.EpisodeIndex != 5 || rec.Second != 88.5 {
		t.Errorf("unexpected checkpoint values: ep=%d, sec=%f", rec.EpisodeIndex, rec.Second)
	}

	// 移除历史
	lib.removeHistory(scope, drama.ID)
	recAfter := lib.lookup(scope, drama.ID)
	if recAfter != nil && !recAfter.WatchedAt.IsZero() {
		t.Errorf("expected watched history to be removed, got %v", recAfter)
	}
}
