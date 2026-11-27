package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/netease"
)

func TestHistoryPersistenceAndRendering(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()

	// 1. Record plays
	tr1 := netease.Track{ID: 1001, Name: "春风十里", Duration: 240000, Artists: []netease.Artist{{ID: 1, Name: "鹿先森乐队"}}}
	tr2 := netease.Track{ID: 1002, Name: "理想三旬", Duration: 220000, Artists: []netease.Artist{{ID: 2, Name: "陈鸿宇"}}}
	a.recordTrackHistory(tr1)
	a.recordTrackHistory(tr2)

	if len(a.recentPlayHistory) != 2 || a.recentPlayHistory[0].ID != 1002 {
		t.Fatalf("expected tr2 to be top of history, got: %+v", a.recentPlayHistory)
	}

	// 2. Record read
	b1 := AudiobookItem{BookID: "b101", Title: "雪中悍刀行", Author: "烽火戏诸侯", Category: "仙侠武侠"}
	a.recordReadingHistory(b1)
	if len(a.recentReadingHistory) != 1 || a.recentReadingHistory[0].BookID != "b101" {
		t.Fatalf("expected b1 in read history")
	}

	// 3. Render historyPage
	a.route = route{page: pageHistory}
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	// Check header & tab
	if _, ok := tt.Find("最近播放 / 最近阅读"); !ok {
		t.Errorf("history title not found")
	}
	if _, ok := tt.Find("理想三旬"); !ok {
		t.Errorf("track '理想三旬' should be displayed")
	}
	if _, ok := tt.Find("春风十里"); !ok {
		t.Errorf("track '春风十里' should be displayed")
	}

	// 4. Test Removal
	a.removeTrackFromHistory(1001)
	if len(a.recentPlayHistory) != 1 || a.recentPlayHistory[0].ID != 1002 {
		t.Errorf("expected tr1 removed from history")
	}
	tt.Frame()

	// 5. Switch to Reading tab (tab 3: 0:music, 1:drama, 2:cinema, 3:reading)
	a.historyTab = 3
	tt.Frame()
	if _, ok := tt.Find("雪中悍刀行"); !ok {
		t.Errorf("book '雪中悍刀行' should be rendered in reading tab")
	}
}
