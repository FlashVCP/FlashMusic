package app

import (
	"testing"

	"netease-music-mygo/internal/netease"
)

func TestMusicChannelsAndLibrary(t *testing.T) {
	a := &app{}

	// 1. 验证 isMusicPage 覆盖 5 大频道与资产
	musicPages := []pageKind{
		pageHome,
		pageDaily,
		pageCharts,
		pagePlaylist,
		pageSearch,
		pageMusicSwipe,
		pageMusicMtv,
		pageAudiobook,
		pageNovel,
		pageHistory,
	}
	for _, p := range musicPages {
		a.route = route{page: p}
		if !a.isMusicPage() {
			t.Errorf("expected page %v to be recognized as music page", p)
		}
	}

	// 2. 验证沉浸刷歌与 MTV 页面隐藏常规播放条
	a.route = route{page: pageMusicSwipe}
	if !a.hidePlayerBar() {
		t.Errorf("pageMusicSwipe should hide player bar")
	}

	a.route = route{page: pageMusicMtv}
	if !a.hidePlayerBar() {
		t.Errorf("pageMusicMtv should hide player bar")
	}

	a.route = route{page: pageHome}
	if a.hidePlayerBar() {
		t.Errorf("pageHome should NOT hide player bar")
	}

	// 3. 验证播放历史记录排重与置顶
	tr1 := netease.Track{ID: 101, Name: "Song 1"}
	tr2 := netease.Track{ID: 102, Name: "Song 2"}
	a.recordTrackHistory(tr1)
	a.recordTrackHistory(tr2)
	a.recordTrackHistory(tr1) // 再次播放 tr1，应该移到最前

	if len(a.recentPlayHistory) != 2 {
		t.Fatalf("expected 2 history items, got %d", len(a.recentPlayHistory))
	}
	if a.recentPlayHistory[0].ID != 101 || a.recentPlayHistory[1].ID != 102 {
		t.Errorf("unexpected play history order: %+v", a.recentPlayHistory)
	}

	// 4. 验证阅读听书历史记录排重与置顶
	b1 := AudiobookItem{BookID: "b101", Title: "Book 1"}
	b2 := AudiobookItem{BookID: "b102", Title: "Book 2"}
	a.recordReadingHistory(b1)
	a.recordReadingHistory(b2)
	a.recordReadingHistory(b1)

	if len(a.recentReadingHistory) != 2 {
		t.Fatalf("expected 2 reading history items, got %d", len(a.recentReadingHistory))
	}
	if a.recentReadingHistory[0].BookID != "b101" {
		t.Errorf("unexpected reading history head: %+v", a.recentReadingHistory[0])
	}

	// 5. 验证我喜欢的音乐歌单 ID 获取
	if a.myFavoritesId() != 0 {
		t.Errorf("expected 0 for empty mine list, got %d", a.myFavoritesId())
	}
	a.mine = []netease.Playlist{{ID: 8888, Name: "我喜欢的音乐"}}
	if a.myFavoritesId() != 8888 {
		t.Errorf("expected 8888, got %d", a.myFavoritesId())
	}
}
