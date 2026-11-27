package app

import (
	"testing"

	"netease-music-mygo/internal/vcp"
)

func TestCinemaCategoriesAndRankBoards(t *testing.T) {
	// 验证与手机端同步的一级大分类
	expectedCats := []string{"全部", "电影", "电视剧", "动漫", "纪录片", "电视直播"}
	if len(cinemaCategories) != len(expectedCats) {
		t.Fatalf("expected %d categories, got %d", len(expectedCats), len(cinemaCategories))
	}
	for i, cat := range expectedCats {
		if cinemaCategories[i] != cat {
			t.Errorf("category %d: expected %s, got %s", i, cat, cinemaCategories[i])
		}
	}

	// 验证电影榜单
	movieBoards := rankBoardsForCategory("电影")
	if len(movieBoards) != 5 {
		t.Fatalf("expected 5 movie rank boards, got %d", len(movieBoards))
	}
	if movieBoards[0].ID != "hot" || movieBoards[1].ID != "top_rated" {
		t.Errorf("unexpected movie boards: %+v", movieBoards)
	}

	// 验证电视剧榜单
	tvBoards := rankBoardsForCategory("电视剧")
	if len(tvBoards) != 5 {
		t.Fatalf("expected 5 tv rank boards, got %d", len(tvBoards))
	}

	// 验证题材子标签
	movieSubTags := subTagsForCategory("电影")
	if len(movieSubTags) < 10 || movieSubTags[0] != "全部" {
		t.Errorf("unexpected movie subTags: %+v", movieSubTags)
	}
}

func TestCinemaFilterAndRankBoardSorting(t *testing.T) {
	s := &cinemaState{
		endpoint: "https://station.example.com",
		rawPool: []vcp.VodItem{
			{
				ID:            "vod-1",
				Title:         "星际穿越",
				Category:      "电影",
				Score:         "9.4",
				WeightedScore: 9.4,
				Tags:          []string{"科幻", "冒险"},
				Remarks:       "4K超清",
				Badge:         "4K",
				HotScore:      800,
			},
			{
				ID:            "vod-2",
				Title:         "流浪地球2",
				Category:      "电影",
				Score:         "8.3",
				WeightedScore: 8.3,
				Tags:          []string{"科幻", "国产"},
				Lang:          "华语",
				HotScore:      950,
			},
			{
				ID:            "vod-3",
				Title:         "狂飙",
				Category:      "电视剧",
				Score:         "8.8",
				WeightedScore: 8.8,
				Tags:          []string{"剧情", "犯罪"},
				HotScore:      900,
			},
		},
	}

	// 1. 过滤：只选电影分类
	s.category = "电影"
	s.rankBoard = "hot"
	s.subTag = "全部"
	s.applyFilterAndSort()
	if len(s.list) != 2 {
		t.Fatalf("expected 2 movies, got %d", len(s.list))
	}
	// 热播飙升榜：流浪地球2 HotScore 950 > 星际穿越 800
	if s.list[0].ID != "vod-2" {
		t.Errorf("expected vod-2 to be first in hot board, got %s", s.list[0].ID)
	}

	// 2. 影史TOP高分榜：星际穿越 9.4 > 流浪地球2 8.3
	s.rankBoard = "top_rated"
	s.applyFilterAndSort()
	if len(s.list) != 2 || s.list[0].ID != "vod-1" {
		t.Errorf("expected vod-1 to be first in top_rated board, got %s", s.list[0].ID)
	}

	// 3. 4K极速专线榜：星际穿越带有4K标签
	s.rankBoard = "speed_4k"
	s.applyFilterAndSort()
	if len(s.list) != 2 || s.list[0].ID != "vod-1" {
		t.Errorf("expected vod-1 to be first in speed_4k board, got %s", s.list[0].ID)
	}

	// 4. 华语口碑榜：流浪地球2具有华语/国产属性
	s.rankBoard = "chinese"
	s.applyFilterAndSort()
	if len(s.list) != 2 || s.list[0].ID != "vod-2" {
		t.Errorf("expected vod-2 to be first in chinese board, got %s", s.list[0].ID)
	}

	// 5. 题材子标签过滤：只看犯罪
	s.category = "全部"
	s.subTag = "犯罪"
	s.applyFilterAndSort()
	if len(s.list) != 1 || s.list[0].ID != "vod-3" {
		t.Errorf("expected only vod-3 for subTag 犯罪, got %d items", len(s.list))
	}

	// 6. 搜索测试：即使当前 subTag 是"犯罪"，输入"星际"依然能无视 subTag 限制精准搜出"星际穿越"
	s.query = "星际"
	s.applyFilterAndSort()
	if len(s.list) != 1 || s.list[0].ID != "vod-1" {
		t.Fatalf("expected vod-1 found by query '星际', got %d items", len(s.list))
	}
}

func TestCinemaLiveFiltering(t *testing.T) {
	s := &cinemaState{
		category: "电视直播",
		liveChannels: []vcp.LiveChannelItem{
			{ChannelID: "cctv1", Title: "CCTV-1 综合", Category: "央视频道", CurrentProgram: "新闻联播"},
			{ChannelID: "hunan", Title: "湖南卫视", Category: "省级卫视", CurrentProgram: "快乐大本营"},
			{ChannelID: "cctv5", Title: "CCTV-5 体育", Category: "央视频道", CurrentProgram: "天下足球"},
		},
	}

	// 过滤央视频道
	s.subTag = "央视频道"
	s.applyFilterAndSort()
	if len(s.filteredLive) != 2 {
		t.Fatalf("expected 2 cctv channels, got %d", len(s.filteredLive))
	}

	// 搜索关键词
	s.subTag = "全部"
	s.query = "湖南"
	s.applyFilterAndSort()
	if len(s.filteredLive) != 1 || s.filteredLive[0].ChannelID != "hunan" {
		t.Fatalf("expected hunan channel, got %v", s.filteredLive)
	}
}
